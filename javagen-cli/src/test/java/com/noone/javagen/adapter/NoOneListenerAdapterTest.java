package com.noone.javagen.adapter;

import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;
import com.noone.javagen.ClassNameRandomizer;
import com.noone.javagen.Main;
import com.noone.javagen.Nnep2TestVectors;
import com.noone.javagen.NoOneConnectorToolConfig;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Timeout;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;

import javax.servlet.ServletContextListener;
import javax.servlet.http.HttpServlet;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.lang.reflect.Method;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.Base64;
import java.util.HashMap;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneListenerAdapterTest {
    private static final byte[] PSK = new byte[32];
    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) (0x40 + i);
    }
    private static final String PSK_HEX = hex(PSK);
    private static final byte[] SITE_BASE_ID = siteBaseId();
    private static final int FIXTURE_TIMESTAMP = 1796800000;
    private static final byte[] DOWNSTREAM = "DOWNSTREAM-MUST-NOT-APPEAR".getBytes(StandardCharsets.UTF_8);

    private AutoCloseable server;
    private String baseURL;
    private ServletContextListener runningListener;

    @AfterEach
    void stopServer() throws Exception {
        if (server != null) server.close();
    }

    @ParameterizedTest
    @ValueSource(strings = {"tomcat", "jetty", "undertow"})
    @Timeout(20)
    void generatedListenerControlsTheRequestBoundary(String container) throws Exception {
        byte[] connector = NoOneConnectorSourceFixture.compileCurrentConnector();
        Class<?> directConnector = new ByteCodeLoader(getClass().getClassLoader(), connector).define(connector);
        Object direct = directConnector.getConstructor(byte[].class, byte[].class, int.class)
                .newInstance(PSK, SITE_BASE_ID, 0);
        byte[][] directHolder = new byte[1][];
        assertTrue(direct.equals(new Object[]{"frame", pingRequest(), directHolder, Integer.valueOf(FIXTURE_TIMESTAMP)}));
        assertEquals("1", String.valueOf(unpackResponse(directHolder[0]).get("pong")));
        byte[] listenerBytes = generatedListener(container, true);
        Class<?> generatedClass = new ByteCodeLoader(getClass().getClassLoader(), listenerBytes).define(listenerBytes);
        Object generated = generatedClass.getConstructor().newInstance();
        java.lang.reflect.Method configMethod = generatedClass.getDeclaredMethod("cfgPskHex");
        configMethod.setAccessible(true);
        assertEquals(PSK_HEX, configMethod.invoke(null));
        java.lang.reflect.Method connectorMethod = generatedClass.getDeclaredMethod("getConnector");
        connectorMethod.setAccessible(true);
        assertEquals(null, connectorMethod.invoke(generated));
        start(container, listenerBytes);
        String sampledName = ClassNameRandomizer.sampleConnectorClassName();
        byte[] renamed = ClassNameRandomizer.renameClass(connector, sampledName);
        byte[] compressed = NoOneBootstrapFixture.gzip(renamed);
        Response stage = request("POST", "/", "secret", NoOneBootstrapFixture.stageFrame(
                PSK, SITE_BASE_ID, renamed, sampledName, new byte[]{1, 2, 3, 4, 5, 6, 7, 8},
                0, 1, compressed, compressed.length, true));
        assertEquals(200, stage.status);
        assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 3, 1, 0, 0},
                NoOneBootstrapFixture.decryptResponse(stage.body, PSK, SITE_BASE_ID));
        Object generatedConnector = NoOneBootstrapFixture.connector(runningListener);
        assertEquals(sampledName, generatedConnector.getClass().getName());
        byte[][] generatedHolder = new byte[1][];
        assertTrue(generatedConnector.equals(new Object[]{"frame", pingRequest(), generatedHolder, Integer.valueOf(FIXTURE_TIMESTAMP)}));
        assertEquals("1", String.valueOf(unpackResponse(generatedHolder[0]).get("pong")));
        Method responseHook = generatedClass.getDeclaredMethod("getResponseFromRequest", Object.class);
        assertArrayEquals(new Class<?>[]{Exception.class}, responseHook.getExceptionTypes());

        Response pong = request("POST", "/?x=1", "secret", httpPingRequest());
        assertEquals(200, pong.status, latin1(pong.body));
        Map<String, Object> payload = unpackResponse(pong.body);
        assertEquals("ok", String.valueOf(payload.get("status")));
        assertEquals("1", String.valueOf(payload.get("pong")));

        Response get = request("GET", "/ordinary", "secret", null);
        assertEquals(200, get.status);
        assertArrayEquals(DOWNSTREAM, get.body);

        Response unmatched = request("POST", "/ordinary", "wrong", new byte[]{1, 2, 3});
        assertEquals(200, unmatched.status);
        assertArrayEquals(DOWNSTREAM, unmatched.body);

        Response shortFrame = request("POST", "/", "secret", new byte[]{1, 2, 3});
        assertEquals(400, shortFrame.status);
        assertEquals(0, shortFrame.body.length);

        byte[] invalid = httpPingRequest();
        invalid[invalid.length - 1] ^= 1;
        Response rejected = request("POST", "/", "secret", invalid);
        assertEquals(403, rejected.status);
        assertEquals(0, rejected.body.length);
    }

    @org.junit.jupiter.api.Test
    @Timeout(20)
    void generatedListenerLoadsAgainstServlet25() throws Exception {
        byte[] bytes = generatedListener("tomcat", true);
        assertNoServlet30ConstantPoolReferences(bytes);
        URL servletApi = ServletContextListener.class.getProtectionDomain().getCodeSource().getLocation();
        ClassLoader platform = ClassLoader.getPlatformClassLoader();
        ClassLoader servlet25 = new URLClassLoader(new URL[]{servletApi}, platform) {
            @Override
            protected Class<?> findClass(String name) throws ClassNotFoundException {
                if (isServlet30OrNewer(name)) {
                    throw new ClassNotFoundException("Blocked Servlet 3.0+ API class: " + name);
                }
                return super.findClass(name);
            }
        };
        Class<?> generated = new ByteCodeLoader(servlet25, bytes).define(bytes);
        Object listener = generated.getConstructor().newInstance();
        assertInstanceOf(servlet25.loadClass("javax.servlet.ServletContextListener"), listener);
        assertInstanceOf(servlet25.loadClass("javax.servlet.ServletRequestListener"), listener);
        assertEquals(2, generated.getInterfaces().length);
        assertTrue(!java.lang.reflect.InvocationHandler.class.isAssignableFrom(generated));
        assertArrayEquals(new Class<?>[]{Exception.class},
                generated.getDeclaredMethod("getResponseFromRequest", Object.class).getExceptionTypes());
    }

    private static boolean isServlet30OrNewer(String name) {
        return name.startsWith("javax.servlet.annotation.")
                || name.startsWith("javax.servlet.descriptor.")
                || name.equals("javax.servlet.AsyncContext")
                || name.equals("javax.servlet.AsyncEvent")
                || name.equals("javax.servlet.AsyncListener")
                || name.equals("javax.servlet.DispatcherType")
                || name.equals("javax.servlet.FilterRegistration")
                || name.startsWith("javax.servlet.FilterRegistration$")
                || name.equals("javax.servlet.HttpConstraintElement")
                || name.equals("javax.servlet.HttpMethodConstraintElement")
                || name.equals("javax.servlet.MultipartConfigElement")
                || name.equals("javax.servlet.ReadListener")
                || name.equals("javax.servlet.Registration")
                || name.startsWith("javax.servlet.Registration$")
                || name.equals("javax.servlet.ServletContainerInitializer")
                || name.equals("javax.servlet.ServletRegistration")
                || name.startsWith("javax.servlet.ServletRegistration$")
                || name.equals("javax.servlet.ServletSecurityElement")
                || name.equals("javax.servlet.SessionCookieConfig")
                || name.equals("javax.servlet.SessionTrackingMode")
                || name.equals("javax.servlet.WriteListener")
                || name.equals("javax.servlet.http.HttpUpgradeHandler")
                || name.equals("javax.servlet.http.Part")
                || name.equals("javax.servlet.http.WebConnection");
    }

    private static void assertNoServlet30ConstantPoolReferences(byte[] bytes) {
        org.objectweb.asm.ClassReader reader = new org.objectweb.asm.ClassReader(bytes);
        for (int index = 1; index < reader.getItemCount(); index++) {
            int offset = reader.getItem(index);
            if (offset <= 0 || (bytes[offset - 1] & 0xff) != 1) continue;
            int length = reader.readUnsignedShort(offset);
            String value = new String(bytes, offset + 2, length, StandardCharsets.UTF_8);
            assertTrue(!value.contains("javax/servlet/Filter")
                            && !value.contains("javax/servlet/DispatcherType")
                            && !value.contains("javax/servlet/ServletRegistration")
                            && !value.contains("java/util/EnumSet"),
                    "Servlet 3.0 constant pool reference: " + value);
        }
    }

    @ParameterizedTest
    @ValueSource(strings = {"tomcat", "jetty", "undertow"})
    @Timeout(20)
    void connectorLoadFailureReturnsBootstrapDigestError(String container) throws Exception {
        start(container, generatedListener(container, true));
        byte[] invalid = new byte[]{(byte) 0xca, (byte) 0xfe, (byte) 0xba, (byte) 0xbe};
        String className = ClassNameRandomizer.sampleConnectorClassName();
        Response response = request("POST", "/", "secret", NoOneBootstrapFixture.stageFrame(
                PSK, SITE_BASE_ID, invalid, className, new byte[]{2, 3, 4, 5, 6, 7, 8, 9},
                0, 1, invalid, invalid.length, false));
        assertEquals(200, response.status);
        assertEquals("load_failed", NoOneBootstrapFixture.error(response.body, PSK, SITE_BASE_ID));
    }

    private byte[] generatedListener(String container, boolean validConnector) throws Exception {
        String server = container.equals("tomcat") ? "Tomcat" : container.equals("jetty") ? "Jetty" : "Undertow";
        String className = "test." + container + "." + (validConnector ? "Listener" : "BrokenListener");
        ShellConfig config = ShellConfig.builder().server(server).shellTool("NoOne")
                .shellType(ShellType.LISTENER).targetJreVersion(52).jakarta(false).build();
        InjectorConfig injector = InjectorConfig.builder().shellClassName(className)
                .injectorClassName(className + "Injector").urlPattern("/*").build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setShellClassName(className);
        tool.setPskHex(PSK_HEX);
        tool.setSiteBaseIdHex(hex(SITE_BASE_ID));
        tool.setTrafficMode("header");
        tool.setTrafficName("X-Gate");
        tool.setTrafficValue("secret");
        byte[] connector;
        if (validConnector) {
            connector = NoOneConnectorSourceFixture.compileCurrentConnector();
        } else {
            connector = new byte[]{(byte) 0xca, (byte) 0xfe, (byte) 0xba, (byte) 0xbe};
        }
        MemShellResult result = Main.generateConnector(config, injector, tool);
        return result.getShellBytes();
    }

    private void start(String container, byte[] bytes) throws Exception {
        ByteCodeLoader loader = new ByteCodeLoader(getClass().getClassLoader(), bytes);
        Class<?> generated = loader.define(bytes);
        ServletContextListener listener = (ServletContextListener) generated.getConstructor().newInstance();
        runningListener = listener;
        if (container.equals("tomcat")) startTomcat(loader, listener);
        else if (container.equals("jetty")) startJetty(loader, listener);
        else startUndertow(loader, listener);
    }

    private void startTomcat(ClassLoader loader, ServletContextListener listener) throws Exception {
        org.apache.catalina.startup.Tomcat tomcat = new org.apache.catalina.startup.Tomcat();
        tomcat.setPort(0);
        org.apache.catalina.Context context = tomcat.addContext("", null);
        context.setParentClassLoader(loader);
        ((org.apache.catalina.core.StandardContext) context).addApplicationListener(listener.getClass().getName());
        org.apache.catalina.startup.Tomcat.addServlet(context, "downstream", new DownstreamServlet());
        context.addServletMappingDecoded("/*", "downstream");
        tomcat.start();
        assertTrue(((org.apache.catalina.core.StandardContext) context).getState().isAvailable());
        assertTrue(context.getServletContext().getFilterRegistrations().isEmpty());
        server = () -> { tomcat.stop(); tomcat.destroy(); };
        baseURL = "http://127.0.0.1:" + tomcat.getConnector().getLocalPort();
    }

    private void startJetty(ClassLoader loader, ServletContextListener listener) throws Exception {
        org.eclipse.jetty.server.Server jetty = new org.eclipse.jetty.server.Server(0);
        org.eclipse.jetty.servlet.ServletContextHandler context = new org.eclipse.jetty.servlet.ServletContextHandler();
        context.setClassLoader(loader);
        context.addEventListener(listener);
        context.addServlet(new org.eclipse.jetty.servlet.ServletHolder(new DownstreamServlet()), "/*");
        jetty.setHandler(context);
        jetty.start();
        server = jetty::stop;
        baseURL = "http://127.0.0.1:" + ((org.eclipse.jetty.server.ServerConnector) jetty.getConnectors()[0]).getLocalPort();
    }

    private void startUndertow(ClassLoader loader, ServletContextListener listener) throws Exception {
        io.undertow.servlet.api.DeploymentInfo deployment = io.undertow.servlet.Servlets.deployment()
                .setClassLoader(loader).setContextPath("").setDeploymentName("test")
                .addListener(io.undertow.servlet.Servlets.listener(listener.getClass()))
                .addServlet(io.undertow.servlet.Servlets.servlet("downstream", DownstreamServlet.class,
                        new io.undertow.servlet.util.ImmediateInstanceFactory<>(
                                new DownstreamServlet()))
                        .addMapping("/*"));
        io.undertow.servlet.api.DeploymentManager manager = io.undertow.servlet.Servlets.defaultContainer().addDeployment(deployment);
        manager.deploy();
        io.undertow.Undertow undertow = io.undertow.Undertow.builder().addHttpListener(0, "127.0.0.1")
                .setHandler(manager.start()).build();
        undertow.start();
        server = () -> { undertow.stop(); manager.stop(); manager.undeploy(); };
        baseURL = "http://127.0.0.1:" + ((java.net.InetSocketAddress) undertow.getListenerInfo().get(0).getAddress()).getPort();
    }

    private Response request(String method, String path, String gate, byte[] body) throws IOException {
        HttpURLConnection conn = (HttpURLConnection) new URL(baseURL + path).openConnection();
        conn.setConnectTimeout(3000);
        conn.setReadTimeout(5000);
        conn.setRequestMethod(method);
        if (gate != null) conn.setRequestProperty("X-Gate", gate);
        if (body != null) {
            conn.setDoOutput(true);
            conn.setFixedLengthStreamingMode(body.length);
            conn.getOutputStream().write(body);
        }
        int status = conn.getResponseCode();
        InputStream in = status >= 400 ? conn.getErrorStream() : conn.getInputStream();
        byte[] responseBody = in == null ? new byte[0] : in.readAllBytes();
        conn.disconnect();
        return new Response(status, responseBody);
    }

    public static final class DownstreamServlet extends HttpServlet {
        @Override
        protected void service(HttpServletRequest req, HttpServletResponse resp) throws IOException {
            resp.getOutputStream().write(DOWNSTREAM);
        }
    }

    private static final class ByteCodeLoader extends ClassLoader {
        private final byte[] bytes;

        ByteCodeLoader(ClassLoader parent) {
            this(parent, null);
        }

        ByteCodeLoader(ClassLoader parent, byte[] bytes) {
            super(parent);
            this.bytes = bytes;
        }

        Class<?> define(byte[] classBytes) throws ClassNotFoundException {
            Class<?> loaded = findLoadedClass(className(classBytes));
            return loaded != null ? loaded : defineClass(null, classBytes, 0, classBytes.length);
        }

        @Override
        protected Class<?> findClass(String name) throws ClassNotFoundException {
            if (bytes != null && name.equals(className(bytes))) {
                return defineClass(name, bytes, 0, bytes.length);
            }
            return super.findClass(name);
        }

        private static String className(byte[] bytes) throws ClassNotFoundException {
            try {
                java.io.DataInputStream in = new java.io.DataInputStream(new java.io.ByteArrayInputStream(bytes));
                if (in.readInt() != 0xcafebabe) throw new ClassNotFoundException("invalid class file");
                in.readUnsignedShort();
                in.readUnsignedShort();
                int count = in.readUnsignedShort();
                int[] classes = new int[count];
                String[] names = new String[count];
                for (int i = 1; i < count; i++) {
                    int tag = in.readUnsignedByte();
                    switch (tag) {
                        case 1 -> names[i] = in.readUTF();
                        case 3, 4 -> in.skipBytes(4);
                        case 5, 6 -> { in.skipBytes(8); i++; }
                        case 7, 8, 16, 19, 20 -> {
                            int value = in.readUnsignedShort();
                            if (tag == 7) classes[i] = value;
                        }
                        case 9, 10, 11, 12, 17, 18 -> in.skipBytes(4);
                        case 15 -> in.skipBytes(3);
                        default -> throw new ClassNotFoundException("unsupported class constant");
                    }
                }
                in.skipBytes(2);
                int thisClass = in.readUnsignedShort();
                in.skipBytes(2);
                int classNameIndex = classes[thisClass];
                return names[classNameIndex].replace('/', '.');
            } catch (IOException | RuntimeException e) {
                throw new ClassNotFoundException("cannot read generated class name", e);
            }
        }
    }

    private static final class Response {
        final int status;
        final byte[] body;

        Response(int status, byte[] body) {
            this.status = status;
            this.body = body;
        }
    }

    private static byte[] siteBaseId() {
        try {
            return Nnep2TestVectors.defaultSiteBaseId(PSK);
        } catch (GeneralSecurityException e) {
            throw new ExceptionInInitializerError(e);
        }
    }

    private static byte[] pingRequest() throws Exception {
        return Nnep2TestVectors.pingRequest(PSK, SITE_BASE_ID, FIXTURE_TIMESTAMP);
    }

    private static byte[] httpPingRequest() throws Exception {
        return Nnep2TestVectors.pingRequest(PSK, SITE_BASE_ID, (int) (System.currentTimeMillis() / 1000L));
    }

    private static Map<String, Object> unpackResponse(byte[] wire) throws Exception {
        return Nnep2TestVectors.unpackResponse(wire, PSK, SITE_BASE_ID);
    }

    private static String latin1(byte[] value) {
        return new String(value, StandardCharsets.ISO_8859_1);
    }

    private static String hex(byte[] bytes) {
        StringBuilder out = new StringBuilder(bytes.length * 2);
        for (byte value : bytes) out.append(Character.forDigit((value >>> 4) & 0xf, 16))
                .append(Character.forDigit(value & 0xf, 16));
        return out.toString();
    }
}
