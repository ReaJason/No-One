import org.apache.catalina.Context;
import org.apache.catalina.Wrapper;
import org.apache.catalina.startup.Tomcat;
import org.springframework.context.annotation.AnnotationConfigUtils;
import org.springframework.context.annotation.Configuration;
import org.springframework.context.support.GenericApplicationContext;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestMethod;
import org.springframework.web.bind.annotation.ResponseBody;
import org.springframework.stereotype.Controller;
import org.springframework.web.context.support.GenericWebApplicationContext;
import org.springframework.web.servlet.DispatcherServlet;
import org.springframework.web.servlet.handler.BeanNameUrlHandlerMapping;
import org.springframework.web.servlet.mvc.method.annotation.RequestMappingHandlerAdapter;
import org.springframework.web.servlet.mvc.method.annotation.RequestMappingHandlerMapping;
import org.springframework.web.servlet.mvc.HttpRequestHandlerAdapter;
import org.springframework.web.servlet.mvc.SimpleControllerHandlerAdapter;
import org.springframework.beans.factory.support.RootBeanDefinition;

import @SERVLET_API@.ServletContext;
import @SERVLET_API@.http.HttpServlet;
import @SERVLET_API@.http.HttpServletRequest;
import @SERVLET_API@.http.HttpServletResponse;
import java.io.File;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Paths;

public class SpringMvcFixture {
    private static GenericWebApplicationContext application;

    @Configuration
    public static class FixtureConfiguration {
        @Controller
        public static class BusinessController {
            @RequestMapping(value = "/noone", method = RequestMethod.POST)
            @ResponseBody
            public String noone() {
                return "{\"business_ok\":true}";
            }
        }
    }

    public static void main(String[] args) throws Exception {
        Tomcat tomcat = new Tomcat();
        tomcat.setPort(8080);
        tomcat.getConnector();
        Context context = tomcat.addContext("", new File(".").getAbsolutePath());
        Tomcat.addServlet(context, "business", new HttpServlet() {
            @Override
            protected void service(HttpServletRequest req, HttpServletResponse resp) throws IOException {
                resp.setContentType("application/json");
                resp.getWriter().print("{\"business_ok\":true}");
            }
        });
        context.addServletMappingDecoded("/business", "business");
        application = new GenericWebApplicationContext();
        application.setDisplayName("nooneSpringMvc");
        application.setServletContext(context.getServletContext());
        GenericApplicationContext parent = new GenericApplicationContext();
        parent.refresh();
        application.setParent(parent);
        AnnotationConfigUtils.registerAnnotationConfigProcessors(application);
        application.registerBeanDefinition("fixtureConfiguration", new RootBeanDefinition(FixtureConfiguration.class));
        application.registerBeanDefinition("requestMappingHandlerMapping", new RootBeanDefinition(RequestMappingHandlerMapping.class));
        application.registerBeanDefinition("requestMappingHandlerAdapter", new RootBeanDefinition(RequestMappingHandlerAdapter.class));
        application.registerBeanDefinition("httpRequestHandlerAdapter", new RootBeanDefinition(HttpRequestHandlerAdapter.class));
        application.registerBeanDefinition("simpleControllerHandlerAdapter", new RootBeanDefinition(SimpleControllerHandlerAdapter.class));
        RootBeanDefinition beanNameMapping = new RootBeanDefinition(BeanNameUrlHandlerMapping.class);
        beanNameMapping.getPropertyValues().add("order", -1);
        application.registerBeanDefinition("beanNameUrlHandlerMapping", beanNameMapping);

        Wrapper dispatcher = Tomcat.addServlet(context, "spring", new DispatcherServlet(application));
        dispatcher.setLoadOnStartup(1);
        context.addServletMappingDecoded("/", "spring");
        Tomcat.addServlet(context, "inject", new HttpServlet() {
            @Override
            protected void doGet(HttpServletRequest req, HttpServletResponse resp) throws IOException {
                try {
                    final byte[] bytes = Files.readAllBytes(Paths.get("/tmp/noone-spring-injector.class"));
                    Class<?> type = new ClassLoader(Thread.currentThread().getContextClassLoader()) {
                        Class<?> define() { return defineClass(null, bytes, 0, bytes.length); }
                    }.define();
                    Object injector = type.getDeclaredConstructor().newInstance();
                    resp.getWriter().print(String.valueOf(injector));
                } catch (Throwable error) {
                    error.printStackTrace(resp.getWriter());
                    resp.setStatus(500);
                }
            }
        });
        context.addServletMappingDecoded("/inject", "inject");
        context.addServletContainerInitializer(new @SERVLET_API@.ServletContainerInitializer() {
            @Override
            public void onStartup(java.util.Set<Class<?>> classes, ServletContext servletContext) {
                new org.springframework.web.context.ContextLoaderListener(application)
                        .contextInitialized(new @SERVLET_API@.ServletContextEvent(servletContext));
            }
        }, null);
        tomcat.start();
        tomcat.getServer().await();
    }
}
