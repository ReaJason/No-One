package com.noone.javagen.adapter;

import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;
import com.noone.javagen.Main;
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
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.Base64;
import java.util.HashMap;
import java.util.Map;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneListenerAdapterTest {
    private static final byte[] PSK = new byte[32];
    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) (0x40 + i);
    }
    private static final String PSK_HEX = hex(PSK);
    private static final int FIXTURE_TIMESTAMP = 1796800000;
    private static final byte[] DOWNSTREAM = "DOWNSTREAM-MUST-NOT-APPEAR".getBytes(StandardCharsets.UTF_8);

    private AutoCloseable server;
    private String baseURL;
    private final AtomicInteger downstreamCalls = new AtomicInteger();

    @AfterEach
    void stopServer() throws Exception {
        if (server != null) server.close();
    }

    @ParameterizedTest
    @ValueSource(strings = {"tomcat", "jetty", "undertow"})
    @Timeout(20)
    void generatedListenerControlsTheRequestBoundary(String container) throws Exception {
        byte[] connector = Files.readAllBytes(Path.of("../internal/assets/dist/NoOneConnector.class"));
        Class<?> directConnector = new ByteCodeLoader(getClass().getClassLoader(), connector).define(connector);
        Object direct = directConnector.getConstructor(byte[].class).newInstance((Object) PSK);
        byte[][] directHolder = new byte[1][];
        assertTrue(direct.equals(new Object[]{pingRequest(), directHolder, Integer.valueOf(FIXTURE_TIMESTAMP)}));
        assertEquals("1", unpackResponse(directHolder[0]).get("pong"));
        byte[] listenerBytes = generatedListener(container, true);
        Class<?> generatedClass = new ByteCodeLoader(getClass().getClassLoader(), listenerBytes).define(listenerBytes);
        Object generated = generatedClass.getConstructor().newInstance();
        java.lang.reflect.Method configMethod = generatedClass.getDeclaredMethod("cfgPskHex");
        configMethod.setAccessible(true);
        assertEquals(PSK_HEX, configMethod.invoke(null));
        java.lang.reflect.Method bytesMethod = generatedClass.getDeclaredMethod("loadConnectorBytes");
        bytesMethod.setAccessible(true);
        byte[] embeddedConnector = (byte[]) bytesMethod.invoke(null);
        assertArrayEquals(MessageDigest.getInstance("SHA-256").digest(connector),
                MessageDigest.getInstance("SHA-256").digest(embeddedConnector));
        java.lang.reflect.Method connectorMethod = generatedClass.getDeclaredMethod("getConnector");
        connectorMethod.setAccessible(true);
        Object generatedConnector = connectorMethod.invoke(generated);
        byte[][] generatedHolder = new byte[1][];
        assertTrue(generatedConnector.equals(new Object[]{pingRequest(), generatedHolder, Integer.valueOf(FIXTURE_TIMESTAMP)}));
        start(container, listenerBytes);

        Response pong = request("POST", "/?x=1", "secret", httpPingRequest());
        assertEquals(200, pong.status, latin1(pong.body));
        Map<String, String> payload = unpackResponse(pong.body);
        assertEquals("ok", payload.get("status"));
        assertEquals("1", payload.get("pong"));
        assertEquals(0, downstreamCalls.get());

        Response get = request("GET", "/ordinary", "secret", null);
        assertEquals(200, get.status);
        assertArrayEquals(DOWNSTREAM, get.body);

        Response unmatched = request("POST", "/ordinary", "wrong", new byte[]{1, 2, 3});
        assertEquals(200, unmatched.status);
        assertArrayEquals(DOWNSTREAM, unmatched.body);
        assertEquals(2, downstreamCalls.get());

        Response shortFrame = request("POST", "/", "secret", new byte[]{1, 2, 3});
        assertEquals(400, shortFrame.status);
        assertEquals(0, shortFrame.body.length);

        byte[] invalid = httpPingRequest();
        invalid[invalid.length - 1] ^= 1;
        Response rejected = request("POST", "/", "secret", invalid);
        assertEquals(403, rejected.status);
        assertEquals(0, rejected.body.length);
        assertEquals(2, downstreamCalls.get());
    }

    @ParameterizedTest
    @ValueSource(strings = {"tomcat", "jetty", "undertow"})
    @Timeout(20)
    void connectorInitializationFailureReturns500(String container) throws Exception {
        start(container, generatedListener(container, false));
        Response response = request("POST", "/", "secret", httpPingRequest());
        assertEquals(500, response.status);
        assertEquals(0, response.body.length, latin1(response.body));
        assertEquals(0, downstreamCalls.get());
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
        tool.setTrafficMode("header");
        tool.setTrafficName("X-Gate");
        tool.setTrafficValue("secret");
        byte[] connector;
        if (validConnector) {
            try (InputStream in = Main.class.getResourceAsStream("/META-INF/noone/NoOneConnector.class")) {
                connector = in.readAllBytes();
            }
        } else {
            connector = new byte[]{(byte) 0xca, (byte) 0xfe, (byte) 0xba, (byte) 0xbe};
        }
        tool.setConnectorBase64(Base64.getEncoder().encodeToString(connector));
        MemShellResult result = Main.generateConnector(config, injector, tool);
        return result.getShellBytes();
    }

    private void start(String container, byte[] bytes) throws Exception {
        ByteCodeLoader loader = new ByteCodeLoader(getClass().getClassLoader(), bytes);
        Class<?> generated = loader.define(bytes);
        ServletContextListener listener = (ServletContextListener) generated.getConstructor().newInstance();
        downstreamCalls.set(0);
        DownstreamServlet.SHARED_CALLS.set(0);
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
        org.apache.catalina.startup.Tomcat.addServlet(context, "downstream", new DownstreamServlet(downstreamCalls));
        context.addServletMappingDecoded("/*", "downstream");
        tomcat.start();
        assertTrue(((org.apache.catalina.core.StandardContext) context).getState().isAvailable());
        assertTrue(context.getServletContext().getFilterRegistrations().containsKey(listener.getClass().getName()));
        server = () -> { tomcat.stop(); tomcat.destroy(); };
        baseURL = "http://127.0.0.1:" + tomcat.getConnector().getLocalPort();
    }

    private void startJetty(ClassLoader loader, ServletContextListener listener) throws Exception {
        org.eclipse.jetty.server.Server jetty = new org.eclipse.jetty.server.Server(0);
        org.eclipse.jetty.servlet.ServletContextHandler context = new org.eclipse.jetty.servlet.ServletContextHandler();
        context.setClassLoader(loader);
        context.addEventListener(listener);
        context.addServlet(new org.eclipse.jetty.servlet.ServletHolder(new DownstreamServlet(downstreamCalls)), "/*");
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
                                new DownstreamServlet(downstreamCalls)))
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
        private static final AtomicInteger SHARED_CALLS = new AtomicInteger();
        private final AtomicInteger calls;

        public DownstreamServlet() {
            this(SHARED_CALLS);
        }

        DownstreamServlet(AtomicInteger calls) {
            this.calls = calls;
        }

        @Override
        protected void service(HttpServletRequest req, HttpServletResponse resp) throws IOException {
            calls.incrementAndGet();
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

    private static byte[] pingRequest() throws Exception {
        byte[] frame = packFrame(FIXTURE_TIMESTAMP);
        assertArrayEquals(Files.readAllBytes(Path.of("src/test/resources/nnep-ping.bin")), frame);
        return frame;
    }

    private static byte[] httpPingRequest() throws Exception {
        return packFrame((int) (System.currentTimeMillis() / 1000L));
    }

    private static Map<String, String> unpackResponse(byte[] wire) throws Exception {
        assertTrue(wire.length >= 31);
        byte[] magic = MessageDigest.getInstance("SHA-256").digest(concat(ascii("NNEP-TAG"), PSK));
        assertEquals(magic[0], wire[0]);
        assertEquals(magic[1], wire[1]);
        assertEquals(0x11, wire[2]);
        int cipherEnd = wire.length - 16;
        byte[] expected = hmac(hmac(PSK, ascii("NNEP-MAC")), Arrays.copyOf(wire, cipherEnd));
        assertTrue(MessageDigest.isEqual(Arrays.copyOfRange(wire, cipherEnd, wire.length), Arrays.copyOf(expected, 16)));
        byte[] nonce = Arrays.copyOfRange(wire, 3, 15);
        byte[] plain = chacha(wire, 15, cipherEnd - 15, hmac(PSK, ascii("NNEP-ENC")), nonce);
        Map<String, String> result = new HashMap<>();
        int offset = 0;
        while (offset < plain.length) {
            int keyLength = readUnsignedShort(plain, offset);
            offset += 2;
            String key = new String(plain, offset, keyLength, StandardCharsets.UTF_8);
            offset += keyLength;
            int valueLength = readInt(plain, offset);
            offset += 4;
            assertTrue(valueLength >= 0 && offset + valueLength <= plain.length);
            result.put(key, new String(plain, offset, valueLength, StandardCharsets.UTF_8));
            offset += valueLength;
        }
        assertEquals(offset, plain.length);
        return result;
    }

    private static byte[] packFrame(int timestamp) throws Exception {
        byte[] payload = new byte[]{0, 2, 'o', 'p', 0, 0, 0, 4, 'p', 'i', 'n', 'g'};
        byte[] nonce = new byte[12];
        nonce[0] = (byte) (timestamp >>> 24);
        nonce[1] = (byte) (timestamp >>> 16);
        nonce[2] = (byte) (timestamp >>> 8);
        nonce[3] = (byte) timestamp;
        for (int i = 4; i < 12; i++) nonce[i] = (byte) (0x10 + i);
        byte[] magic = MessageDigest.getInstance("SHA-256").digest(concat(ascii("NNEP-TAG"), PSK));
        byte[] header = new byte[]{magic[0], magic[1], 0x10};
        header = concat(header, nonce);
        byte[] encrypted = chacha(payload, 0, payload.length, hmac(PSK, ascii("NNEP-ENC")), nonce);
        byte[] authenticated = concat(header, encrypted);
        byte[] tag = Arrays.copyOf(hmac(hmac(PSK, ascii("NNEP-MAC")), authenticated), 16);
        return concat(authenticated, tag);
    }

    private static byte[] chacha(byte[] source, int offset, int length, byte[] key, byte[] nonce) throws GeneralSecurityException {
        javax.crypto.Cipher cipher = javax.crypto.Cipher.getInstance("ChaCha20");
        cipher.init(javax.crypto.Cipher.ENCRYPT_MODE, new javax.crypto.spec.SecretKeySpec(key, "ChaCha20"),
                new javax.crypto.spec.ChaCha20ParameterSpec(nonce, 1));
        return cipher.doFinal(source, offset, length);
    }

    private static byte[] hmac(byte[] key, byte[] data) throws GeneralSecurityException {
        javax.crypto.Mac mac = javax.crypto.Mac.getInstance("HmacSHA256");
        mac.init(new javax.crypto.spec.SecretKeySpec(key, "HmacSHA256"));
        return mac.doFinal(data);
    }

    private static byte[] concat(byte[]... parts) {
        int length = 0;
        for (byte[] part : parts) length += part.length;
        byte[] result = new byte[length];
        int offset = 0;
        for (byte[] part : parts) {
            System.arraycopy(part, 0, result, offset, part.length);
            offset += part.length;
        }
        return result;
    }

    private static int readUnsignedShort(byte[] data, int offset) {
        return ((data[offset] & 0xff) << 8) | (data[offset + 1] & 0xff);
    }

    private static int readInt(byte[] data, int offset) {
        return ((data[offset] & 0xff) << 24) | ((data[offset + 1] & 0xff) << 16)
                | ((data[offset + 2] & 0xff) << 8) | (data[offset + 3] & 0xff);
    }

    private static byte[] ascii(String value) {
        return value.getBytes(StandardCharsets.US_ASCII);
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
