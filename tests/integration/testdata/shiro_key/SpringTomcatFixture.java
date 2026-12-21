package fixture.springtomcat;

import fixture.support.PluginRuntime;
import org.apache.catalina.Context;
import org.apache.catalina.startup.Tomcat;
import org.apache.shiro.SecurityUtils;
import org.apache.shiro.UnavailableSecurityManagerException;
import org.apache.shiro.mgt.AbstractRememberMeManager;
import org.apache.shiro.web.env.DefaultWebEnvironment;
import org.apache.shiro.web.env.EnvironmentLoader;
import org.apache.shiro.web.mgt.CookieRememberMeManager;
import org.apache.shiro.web.mgt.DefaultWebSecurityManager;
import org.apache.shiro.web.util.WebUtils;
import org.springframework.beans.factory.support.RootBeanDefinition;
import org.springframework.web.context.WebApplicationContext;
import org.springframework.web.context.request.RequestContextHolder;
import org.springframework.web.context.request.ServletWebRequest;
import org.springframework.web.context.support.GenericWebApplicationContext;

import @SERVLET_API@.ServletContext;
import @SERVLET_API@.ServletException;
import @SERVLET_API@.http.HttpServlet;
import @SERVLET_API@.http.HttpServletRequest;
import @SERVLET_API@.http.HttpServletResponse;
import java.io.File;
import java.io.IOException;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;

public final class SpringTomcatFixture {

    private static volatile Throwable requestThreadFailure;
    private static volatile DefaultWebEnvironment activeEnvironment;
    private static final CountDownLatch HOLD_ENTERED = new CountDownLatch(1);
    private static final CountDownLatch HOLD_RELEASED = new CountDownLatch(1);

    private SpringTomcatFixture() {
    }

    public static void main(String[] args) {
        int exitCode = 0;
        try {
            if (args.length < 3) {
                throw new IllegalArgumentException("usage: SpringTomcatFixture <mode> <plugin-class> <work-dir>");
            }
            run(args[0], args[1], Paths.get(args[2]).toAbsolutePath());
            System.out.println("SHIRO_KEY_FIXTURE_OK " + args[0]);
        } catch (Throwable failure) {
            System.err.println(PluginRuntime.describe(failure));
            exitCode = 1;
        }
        System.exit(exitCode);
    }

    private static void run(String mode, String pluginPath, Path workDir) throws Exception {
        if ("spring_root".equals(mode)) {
            runSpringRoot(pluginPath, workDir);
            return;
        }
        if ("spring_request".equals(mode)) {
            runSpringRequest(pluginPath, workDir);
            return;
        }
        if ("tomcat".equals(mode)) {
            runTomcat(pluginPath, workDir);
            return;
        }
        throw new IllegalArgumentException("unsupported mode: " + mode);
    }

    private static Tomcat newTomcat(Path workDir) throws IOException {
        Path base = workDir.resolve("tomcat");
        Files.createDirectories(base);
        Tomcat tomcat = new Tomcat();
        tomcat.setBaseDir(base.toString());
        tomcat.setPort(0);
        tomcat.getConnector();
        return tomcat;
    }

    private static void runSpringRoot(String pluginPath, Path workDir) throws Exception {
        Tomcat tomcat = newTomcat(workDir);
        Path docBase = workDir.resolve("docbase");
        Files.createDirectories(docBase);
        Context context = tomcat.addContext("", docBase.toString());
        tomcat.start();
        GenericWebApplicationContext application = new GenericWebApplicationContext();
        application.setServletContext(context.getServletContext());
        registerShiroBeans(application);
        application.refresh();
        context.getServletContext().setAttribute(
            WebApplicationContext.ROOT_WEB_APPLICATION_CONTEXT_ATTRIBUTE, application);
        CookieRememberMeManager rememberMeManager =
            application.getBean("rememberMeManager", CookieRememberMeManager.class);
        DefaultWebSecurityManager securityManager =
            application.getBean("webSecurityManager", DefaultWebSecurityManager.class);
        wireShiro(securityManager, rememberMeManager, PluginRuntime.pattern(0x10, 16));
        try {
            requireSecurityUtilsUnbound("spring_root must not bind SecurityUtils");
            PluginRuntime.require(WebUtils.getWebEnvironment(context.getServletContext()) == null,
                "spring_root must not expose a Shiro WebEnvironment");
            Object plugin = PluginRuntime.loadPlugin(pluginPath);
            assertSpringResolver(plugin);
            PluginRuntime.runKeyScenario(plugin, new ShiroKeyReader(rememberMeManager));
        } finally {
            context.getServletContext().removeAttribute(
                WebApplicationContext.ROOT_WEB_APPLICATION_CONTEXT_ATTRIBUTE);
            if (application.isActive()) {
                application.close();
            }
            tomcat.stop();
            tomcat.destroy();
        }
    }

    private static void runSpringRequest(String pluginPath, Path workDir) throws Exception {
        Tomcat tomcat = newTomcat(workDir);
        Path docBase = workDir.resolve("docbase");
        Files.createDirectories(docBase);
        Context context = tomcat.addContext("", docBase.toString());
        Tomcat.addServlet(context, "springRequest", new SpringRequestServlet(pluginPath));
        context.addServletMappingDecoded("/spring-request", "springRequest");
        tomcat.start();
        try {
            requireSecurityUtilsUnbound("spring_request must start without SecurityUtils binding");
            PluginRuntime.require(WebUtils.getWebEnvironment(context.getServletContext()) == null,
                "spring_request must not expose a Shiro WebEnvironment");
            String body = PluginRuntime.httpGet(baseUrl(tomcat) + "/spring-request", 60000);
            PluginRuntime.require("ok".equals(body), "spring request returned unexpected body: " + body);
            if (requestThreadFailure != null) {
                throw new AssertionError("spring request thread failed", requestThreadFailure);
            }
        } finally {
            tomcat.stop();
            tomcat.destroy();
        }
    }

    private static void runTomcat(String pluginPath, Path workDir) throws Exception {
        Tomcat tomcat = newTomcat(workDir);
        Path docBase = workDir.resolve("docbase");
        Files.createDirectories(docBase);
        Context context = tomcat.addContext("", docBase.toString());
        Tomcat.addServlet(context, "hold", new HoldServlet());
        context.addServletMappingDecoded("/hold", "hold");
        tomcat.start();
        final String url = baseUrl(tomcat) + "/hold";
        final AtomicReference<Throwable> requestFailure = new AtomicReference<Throwable>();
        Thread requestThread = new Thread(new Runnable() {
            public void run() {
                try {
                    PluginRuntime.httpGet(url, 60000);
                } catch (Throwable failure) {
                    requestFailure.set(failure);
                }
            }
        }, "fixture-http-request");
        requestThread.setDaemon(true);
        requestThread.start();
        try {
            PluginRuntime.require(HOLD_ENTERED.await(30, TimeUnit.SECONDS),
                "Tomcat hold request did not enter servlet");
            requireSecurityUtilsUnbound("tomcat mode must not bind SecurityUtils");
            PluginRuntime.require(WebUtils.getWebEnvironment(context.getServletContext()) != null,
                "tomcat mode must expose Shiro WebEnvironment through ServletContext");
            Object plugin = PluginRuntime.loadPlugin(pluginPath);
            assertTomcatResolver(plugin);
            DefaultWebEnvironment environment = activeEnvironment;
            PluginRuntime.require(environment != null, "active Tomcat environment is missing");
            Object securityManager = environment.getWebSecurityManager();
            PluginRuntime.require(securityManager instanceof DefaultWebSecurityManager,
                "Tomcat environment lacks DefaultWebSecurityManager");
            AbstractRememberMeManager rememberMeManager = (AbstractRememberMeManager)
                ((DefaultWebSecurityManager) securityManager).getRememberMeManager();
            PluginRuntime.require(rememberMeManager instanceof CookieRememberMeManager,
                "Tomcat environment lacks CookieRememberMeManager");
            PluginRuntime.runKeyScenario(plugin, new ShiroKeyReader((CookieRememberMeManager) rememberMeManager));
        } finally {
            HOLD_RELEASED.countDown();
            requestThread.join(10000L);
            tomcat.stop();
            tomcat.destroy();
        }
        if (requestFailure.get() != null) {
            throw new AssertionError("Tomcat hold request failed", requestFailure.get());
        }
    }

    private static void assertTomcatResolver(Object plugin) throws Exception {
        Class<?> pluginType = plugin.getClass();
        java.lang.reflect.Method threadsMethod = pluginType.getDeclaredMethod("candidateThreads");
        java.lang.reflect.Method loadersMethod = pluginType.getDeclaredMethod(
            "candidateClassLoaders", java.util.List.class, StringBuffer.class);
        java.lang.reflect.Method resolveMethod = pluginType.getDeclaredMethod(
            "resolveFromTomcat", java.util.List.class, java.util.List.class, StringBuffer.class);
        threadsMethod.setAccessible(true);
        loadersMethod.setAccessible(true);
        resolveMethod.setAccessible(true);
        java.util.List threads = (java.util.List) threadsMethod.invoke(null);
        java.util.List loaders = (java.util.List) loadersMethod.invoke(null, threads, new StringBuffer());
        Object[] resolved = (Object[]) resolveMethod.invoke(null, loaders, threads, new StringBuffer());
        PluginRuntime.require(resolved != null, "resolveFromTomcat did not find the active environment");
        String path = String.valueOf(resolved[2]);
        PluginRuntime.require("tomcat_web_environment".equals(path)
                || "tomcat_thread_context".equals(path)
                || "shiro_web_environment".equals(path),
            "resolveFromTomcat returned unexpected source: " + path);
        assertTomcatThreadChain(pluginType, threads);
    }

    private static void assertSpringResolver(Object plugin) throws Exception {
        Class<?> pluginType = plugin.getClass();
        java.lang.reflect.Method threadsMethod = pluginType.getDeclaredMethod("candidateThreads");
        java.lang.reflect.Method loadersMethod = pluginType.getDeclaredMethod(
            "candidateClassLoaders", java.util.List.class, StringBuffer.class);
        java.lang.reflect.Method resolveMethod = pluginType.getDeclaredMethod(
            "resolveFromSpring", java.util.List.class, java.util.List.class, StringBuffer.class);
        threadsMethod.setAccessible(true);
        loadersMethod.setAccessible(true);
        resolveMethod.setAccessible(true);
        java.util.List threads = (java.util.List) threadsMethod.invoke(null);
        java.util.List loaders = (java.util.List) loadersMethod.invoke(null, threads, new StringBuffer());
        StringBuffer failures = new StringBuffer();
        Object[] resolved = (Object[]) resolveMethod.invoke(null, loaders, threads, failures);
        PluginRuntime.require(resolved != null,
            "resolveFromSpring did not find the active WebApplicationContext: " + failures
                + "; " + springResolverDiagnostics(pluginType, loaders, threads));
        PluginRuntime.require("spring_web_application_context".equals(String.valueOf(resolved[2])),
            "resolveFromSpring returned unexpected source: " + resolved[2]);
    }

    private static String springResolverDiagnostics(Class<?> pluginType, java.util.List loaders,
                                                    java.util.List threads) throws Exception {
        java.lang.reflect.Method rootsMethod = pluginType.getDeclaredMethod(
            "tomcatStaticRoots", java.util.List.class);
        rootsMethod.setAccessible(true);
        java.util.List staticRoots = (java.util.List) rootsMethod.invoke(null, loaders);
        int accessibleTargets = 0;
        try {
            java.lang.reflect.Field target = Thread.class.getDeclaredField("target");
            target.setAccessible(true);
            for (int i = 0; i < threads.size(); i++) {
                Object value = target.get(threads.get(i));
                if (value != null) accessibleTargets++;
            }
        } catch (Throwable ignored) {
        }
        StringBuffer loadersText = new StringBuffer();
        for (int i = 0; i < loaders.size(); i++) {
            if (i > 0) loadersText.append(",");
            loadersText.append(((ClassLoader) loaders.get(i)).getClass().getName());
        }
        return "tomcatStaticRoots=" + staticRoots.size()
            + ", accessibleThreadTargets=" + accessibleTargets
            + ", threads=" + threads.size()
            + ", loaders=" + loadersText;
    }

    private static void assertTomcatThreadChain(Class<?> pluginType, java.util.List threads) throws Exception {
        boolean targetAccessible = false;
        try {
            java.lang.reflect.Field target = Thread.class.getDeclaredField("target");
            target.setAccessible(true);
            targetAccessible = true;
        } catch (Throwable ignored) {
        }
        if (!targetAccessible) {
            return;
        }
        java.lang.reflect.Method traceMethod = pluginType.getDeclaredMethod(
            "traceTomcatThread", Thread.class, java.util.List.class);
        traceMethod.setAccessible(true);
        java.util.List roots = new java.util.ArrayList();
        for (int i = 0; i < threads.size(); i++) {
            Object value = threads.get(i);
            if (!(value instanceof Thread)) continue;
            Thread thread = (Thread) value;
            if (thread.getName().toLowerCase(java.util.Locale.ENGLISH).indexOf("http") < 0) continue;
            traceMethod.invoke(null, thread, roots);
        }
        boolean foundRequest = false;
        for (int i = 0; i < roots.size(); i++) {
            Object root = roots.get(i);
            if (root != null && root.getClass().getName().indexOf("org.apache.catalina.connector.Request") >= 0) {
                foundRequest = true;
                break;
            }
        }
        PluginRuntime.require(foundRequest,
            "Tomcat thread target chain did not reach an active Catalina Request");
    }

    private static void registerShiroBeans(GenericWebApplicationContext application) {
        application.registerBeanDefinition(
            "rememberMeManager", new RootBeanDefinition(CookieRememberMeManager.class));
        application.registerBeanDefinition(
            "webSecurityManager", new RootBeanDefinition(DefaultWebSecurityManager.class));
    }

    private static void wireShiro(DefaultWebSecurityManager securityManager,
                                  CookieRememberMeManager rememberMeManager, byte[] initialKey) {
        rememberMeManager.setEncryptionCipherKey((byte[]) initialKey.clone());
        rememberMeManager.setDecryptionCipherKey((byte[]) initialKey.clone());
        securityManager.setRememberMeManager(rememberMeManager);
    }

    private static void requireSecurityUtilsUnbound(String message) {
        try {
            PluginRuntime.require(SecurityUtils.getSecurityManager() == null, message);
        } catch (UnavailableSecurityManagerException expected) {
        }
    }

    private static String baseUrl(Tomcat tomcat) {
        return "http://127.0.0.1:" + tomcat.getConnector().getLocalPort();
    }

    private static final class ShiroKeyReader implements PluginRuntime.KeyReader {
        private final CookieRememberMeManager rememberMeManager;

        ShiroKeyReader(CookieRememberMeManager rememberMeManager) {
            this.rememberMeManager = rememberMeManager;
        }

        public byte[] encryption() {
            return rememberMeManager.getEncryptionCipherKey();
        }

        public byte[] decryption() {
            return rememberMeManager.getDecryptionCipherKey();
        }
    }

    private static final class SpringRequestServlet extends HttpServlet {
        private final String pluginPath;

        SpringRequestServlet(String pluginPath) {
            this.pluginPath = pluginPath;
        }

        protected void service(HttpServletRequest request, HttpServletResponse response)
                throws ServletException, IOException {
            requestThreadFailure = null;
            request.setCharacterEncoding(StandardCharsets.UTF_8.name());
            GenericWebApplicationContext application = new GenericWebApplicationContext();
            application.setServletContext(request.getServletContext());
            registerShiroBeans(application);
            try {
                application.refresh();
                CookieRememberMeManager rememberMeManager =
                    application.getBean("rememberMeManager", CookieRememberMeManager.class);
                DefaultWebSecurityManager securityManager =
                    application.getBean("webSecurityManager", DefaultWebSecurityManager.class);
                wireShiro(securityManager, rememberMeManager, PluginRuntime.pattern(0x10, 16));
                request.getServletContext().setAttribute(
                    WebApplicationContext.ROOT_WEB_APPLICATION_CONTEXT_ATTRIBUTE, application);
                RequestContextHolder.setRequestAttributes(new ServletWebRequest(request, response));
                Object plugin = PluginRuntime.loadPlugin(pluginPath);
                assertSpringResolver(plugin);
                PluginRuntime.runKeyScenario(plugin, new ShiroKeyReader(rememberMeManager));
                response.setContentType("text/plain;charset=UTF-8");
                response.getWriter().print("ok");
            } catch (Throwable failure) {
                requestThreadFailure = failure;
                throw new ServletException(failure);
            } finally {
                RequestContextHolder.resetRequestAttributes();
                request.getServletContext().removeAttribute(
                    WebApplicationContext.ROOT_WEB_APPLICATION_CONTEXT_ATTRIBUTE);
                if (application.isActive()) {
                    application.close();
                }
            }
        }
    }

    private static final class HoldServlet extends HttpServlet {
        protected void service(HttpServletRequest request, HttpServletResponse response)
                throws ServletException, IOException {
            DefaultWebSecurityManager securityManager = new DefaultWebSecurityManager();
            CookieRememberMeManager rememberMeManager = new CookieRememberMeManager();
            wireShiro(securityManager, rememberMeManager, PluginRuntime.pattern(0x10, 16));
            DefaultWebEnvironment environment = new DefaultWebEnvironment();
            environment.setWebSecurityManager(securityManager);
            environment.setServletContext(request.getServletContext());
            activeEnvironment = environment;
            ServletContext servletContext = request.getServletContext();
            servletContext.setAttribute(EnvironmentLoader.ENVIRONMENT_ATTRIBUTE_KEY, environment);
            HOLD_ENTERED.countDown();
            try {
                if (!HOLD_RELEASED.await(60, TimeUnit.SECONDS)) {
                    throw new ServletException("Timed out waiting for Tomcat fixture release");
                }
                response.getWriter().print("ok");
            } catch (InterruptedException interrupted) {
                Thread.currentThread().interrupt();
                throw new ServletException(interrupted);
            } finally {
                activeEnvironment = null;
                if (servletContext.getAttribute(EnvironmentLoader.ENVIRONMENT_ATTRIBUTE_KEY) == environment) {
                    servletContext.removeAttribute(EnvironmentLoader.ENVIRONMENT_ATTRIBUTE_KEY);
                }
            }
        }
    }
}
