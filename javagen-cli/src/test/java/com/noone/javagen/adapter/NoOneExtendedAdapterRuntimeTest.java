package com.noone.javagen.adapter;

import com.noone.javagen.Main;
import com.noone.javagen.NoOneConnectorToolConfig;
import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;
import org.apache.tomcat.util.descriptor.web.FilterDef;
import org.apache.tomcat.util.descriptor.web.FilterMap;
import org.eclipse.jetty.server.HttpConfiguration;
import org.eclipse.jetty.server.HttpConnectionFactory;
import org.eclipse.jetty.server.Request;
import org.eclipse.jetty.server.Server;
import org.eclipse.jetty.server.ServerConnector;
import org.eclipse.jetty.server.handler.AbstractHandler;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;

import javax.servlet.Filter;
import javax.servlet.FilterChain;
import javax.servlet.FilterConfig;
import javax.servlet.ServletException;
import javax.servlet.ServletRequest;
import javax.servlet.ServletResponse;
import javax.servlet.http.HttpServlet;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.Base64;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneExtendedAdapterRuntimeTest {

    private static final byte[] PSK = new byte[32];
    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) (0x60 + i);
    }
    private static final String PSK_HEX = hex(PSK);
    private static final byte[] DOWNSTREAM = "DOWNSTREAM".getBytes(StandardCharsets.UTF_8);

    private AutoCloseable server;
    private String baseURL;

    @AfterEach
    void stopServer() throws Exception {
        if (server != null) server.close();
    }

    @Test
    @Timeout(30)
    void jettyCustomizerControlsRequestBoundary() throws Exception {
        String className = "test.jetty.CustomizerShell";
        MemShellResult result = generate("Jetty", ShellType.CUSTOMIZER, className, "/*", "POST");
        BytesLoader loader = new BytesLoader(getClass().getClassLoader());
        Object shell = loader.defineShell(result.getShellBytes()).getConstructor().newInstance();

        Server jetty = new Server();
        ServerConnector connector = new ServerConnector(jetty);
        HttpConfiguration httpConfig = new HttpConfiguration();
        connector.addConnectionFactory(new HttpConnectionFactory(httpConfig));
        jetty.addConnector(connector);
        AtomicInteger downstreamCalls = new AtomicInteger();
        httpConfig.addCustomizer((HttpConfiguration.Customizer) shell);
        jetty.setHandler(new AbstractHandler() {
            @Override
            public void handle(String target, Request baseRequest, HttpServletRequest request,
                               HttpServletResponse response) throws IOException {
                downstreamCalls.incrementAndGet();
                response.setStatus(200);
                response.setContentType("text/plain");
                response.getOutputStream().write(DOWNSTREAM);
                baseRequest.setHandled(true);
            }
        });
        jetty.start();
        server = jetty::stop;
        baseURL = "http://127.0.0.1:" + connector.getLocalPort();

        Response handled = http("POST", "/", "secret", new byte[]{1, 2, 3});
        assertEquals(400, handled.status);
        assertEquals(0, handled.body.length);
        assertEquals(0, downstreamCalls.get());

        Response passThrough = http("POST", "/", "wrong", new byte[]{1, 2, 3});
        assertEquals(200, passThrough.status);
        assertArrayEquals(DOWNSTREAM, passThrough.body);
        assertEquals(1, downstreamCalls.get());
    }

    @Test
    @Timeout(30)
    void tomcatAgentAdapterHandlesRequestsFromInjectedFilter() throws Exception {
        String className = "test.tomcat.AgentShell";
        MemShellResult result = generate("Tomcat", ShellType.AGENT_FILTER_CHAIN, className, "/*", "POST");
        BytesLoader loader = new BytesLoader(getClass().getClassLoader());
        Object shell = loader.defineShell(result.getShellBytes()).getConstructor().newInstance();
        AtomicInteger downstreamCalls = new AtomicInteger();

        org.apache.catalina.startup.Tomcat tomcat = new org.apache.catalina.startup.Tomcat();
        tomcat.setPort(0);
        org.apache.catalina.Context context = tomcat.addContext("", null);
        context.setParentClassLoader(loader);
        org.apache.catalina.startup.Tomcat.addServlet(context, "downstream",
                new DownstreamServlet(downstreamCalls));
        context.addServletMappingDecoded("/*", "downstream");
        installFilter(context, "agent", new DelegatingFilter(shell));
        tomcat.start();
        server = () -> { tomcat.stop(); tomcat.destroy(); };
        baseURL = "http://127.0.0.1:" + tomcat.getConnector().getLocalPort();

        Response handled = http("POST", "/", "secret", new byte[]{1, 2, 3});
        assertEquals(400, handled.status);
        assertEquals(0, handled.body.length);
        assertEquals(0, downstreamCalls.get());

        Response passThrough = http("POST", "/", "wrong", new byte[]{1, 2, 3});
        assertEquals(200, passThrough.status);
        assertArrayEquals(DOWNSTREAM, passThrough.body);
        assertEquals(1, downstreamCalls.get());
    }

    @Test
    @Timeout(30)
    void tomcatUpgradeProtocolHandlesMatchingUpgradeRequest() throws Exception {
        String className = "test.tomcat.UpgradeShell";
        MemShellResult result = generate("Tomcat", ShellType.UPGRADE, className, "/*", "POST");
        BytesLoader loader = new BytesLoader(getClass().getClassLoader());
        Object shell = loader.defineShell(result.getShellBytes()).getConstructor().newInstance();

        org.apache.catalina.startup.Tomcat tomcat = new org.apache.catalina.startup.Tomcat();
        tomcat.setPort(0);
        org.apache.catalina.Context context = tomcat.addContext("", null);
        context.setParentClassLoader(loader);
        org.apache.catalina.startup.Tomcat.addServlet(context, "downstream",
                new DownstreamServlet(new AtomicInteger()));
        context.addServletMappingDecoded("/*", "downstream");
        tomcat.getConnector();
        upgradeProtocols(tomcat.getConnector()).put(className, shell);
        tomcat.start();
        server = () -> { tomcat.stop(); tomcat.destroy(); };
        int port = tomcat.getConnector().getLocalPort();

        try (Socket socket = new Socket()) {
            socket.connect(new InetSocketAddress("127.0.0.1", port), 3000);
            socket.setSoTimeout(5000);
            String request = "POST / HTTP/1.1\r\n"
                    + "Host: 127.0.0.1\r\n"
                    + "Connection: Upgrade\r\n"
                    + "Upgrade: " + className + "\r\n"
                    + "X-Gate: secret\r\n"
                    + "Content-Length: 3\r\n"
                    + "\r\n"
                    + "abc";
            socket.getOutputStream().write(request.getBytes(StandardCharsets.ISO_8859_1));
            socket.getOutputStream().flush();
            String response = readHeaders(socket.getInputStream());
            assertTrue(response.startsWith("HTTP/1.1 400"), response);
        }
    }

    @Test
    @Timeout(30)
    void rawWebSocketAdapterServesNnepFrame() throws Exception {
        String className = "test.tomcat.RawWsShell";
        MemShellResult result = generate("Tomcat", ShellType.RAW_WEBSOCKET, className, "/ws", "GET");
        assertNotNull(result.getHelperBytes());
        BytesLoader loader = new BytesLoader(getClass().getClassLoader());
        loader.register(result.getHelperClassName(), result.getHelperBytes());
        Object shell = loader.defineShell(result.getShellBytes()).getConstructor().newInstance();

        org.apache.catalina.startup.Tomcat tomcat = new org.apache.catalina.startup.Tomcat();
        tomcat.setPort(0);
        org.apache.catalina.Context context = tomcat.addContext("", null);
        context.setParentClassLoader(loader);
        org.apache.catalina.startup.Tomcat.addServlet(context, "downstream",
                new DownstreamServlet(new AtomicInteger()));
        context.addServletMappingDecoded("/*", "downstream");
        installFilter(context, "rawws", (Filter) shell);
        tomcat.start();
        server = () -> { tomcat.stop(); tomcat.destroy(); };
        int port = tomcat.getConnector().getLocalPort();

        try (Socket socket = new Socket()) {
            socket.connect(new InetSocketAddress("127.0.0.1", port), 3000);
            socket.setSoTimeout(5000);
            String handshake = "GET /ws HTTP/1.1\r\n"
                    + "Host: 127.0.0.1:" + port + "\r\n"
                    + "Upgrade: websocket\r\n"
                    + "Connection: Upgrade\r\n"
                    + "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"
                    + "Sec-WebSocket-Version: 13\r\n"
                    + "X-Gate: secret\r\n"
                    + "\r\n";
            OutputStream out = socket.getOutputStream();
            out.write(handshake.getBytes(StandardCharsets.ISO_8859_1));
            out.flush();
            String responseHeaders = readHeaders(socket.getInputStream());
            assertTrue(responseHeaders.startsWith("HTTP/1.1 101"), responseHeaders);

            byte[] frame = packFrame((int) (System.currentTimeMillis() / 1000L));
            sendClientFrame(out, 0x2, frame);
            Frame pong = readServerFrame(socket.getInputStream());
            assertEquals(0x2, pong.opcode);
            Map<String, String> payload = unpackResponse(pong.payload);
            assertEquals("ok", payload.get("status"));
            assertEquals("1", payload.get("pong"));

            sendClientFrame(out, 0x8, new byte[0]);
        }
    }

    private static void installFilter(org.apache.catalina.Context context, String name, Filter filter) {
        FilterDef definition = new FilterDef();
        definition.setFilterName(name);
        definition.setFilter(filter);
        context.addFilterDef(definition);
        FilterMap mapping = new FilterMap();
        mapping.setFilterName(name);
        mapping.addURLPattern("/*");
        context.addFilterMap(mapping);
    }

    @SuppressWarnings("unchecked")
    private static Map<String, Object> upgradeProtocols(org.apache.catalina.connector.Connector connector)
            throws Exception {
        java.lang.reflect.Field handlerField = org.apache.catalina.connector.Connector.class
                .getDeclaredField("protocolHandler");
        handlerField.setAccessible(true);
        Object handler = handlerField.get(connector);
        Class<?> type = handler.getClass();
        while (type != null) {
            for (java.lang.reflect.Field field : type.getDeclaredFields()) {
                if ("httpUpgradeProtocols".equals(field.getName())) {
                    field.setAccessible(true);
                    return (Map<String, Object>) field.get(handler);
                }
            }
            type = type.getSuperclass();
        }
        throw new IllegalStateException("httpUpgradeProtocols field not found");
    }

    private static MemShellResult generate(String server, String shellType, String className,
                                           String urlPattern, String requestMethod) throws Exception {
        ShellConfig config = ShellConfig.builder().server(server).shellTool("NoOne")
                .shellType(shellType).targetJreVersion(52).jakarta(false).build();
        InjectorConfig injector = InjectorConfig.builder().shellClassName(className)
                .injectorClassName(className + "Injector").urlPattern(urlPattern).build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setShellClassName(className);
        tool.setPskHex(PSK_HEX);
        tool.setTrafficMode("header");
        tool.setTrafficName("X-Gate");
        tool.setTrafficValue("secret");
        tool.setRequestMethod(requestMethod);
        byte[] connector;
        try (InputStream in = Main.class.getResourceAsStream("/META-INF/noone/NoOneConnector.class")) {
            assertNotNull(in);
            connector = in.readAllBytes();
        }
        tool.setConnectorBase64(Base64.getEncoder().encodeToString(connector));
        return Main.generateConnector(config, injector, tool);
    }

    private Response http(String method, String path, String gate, byte[] body) throws IOException {
        HttpURLConnection connection = (HttpURLConnection) new URL(baseURL + path).openConnection();
        connection.setConnectTimeout(3000);
        connection.setReadTimeout(5000);
        connection.setRequestMethod(method);
        if (gate != null) connection.setRequestProperty("X-Gate", gate);
        if (body != null) {
            connection.setDoOutput(true);
            connection.setFixedLengthStreamingMode(body.length);
            connection.getOutputStream().write(body);
        }
        int status = connection.getResponseCode();
        InputStream in = status >= 400 ? connection.getErrorStream() : connection.getInputStream();
        byte[] responseBody = in == null ? new byte[0] : in.readAllBytes();
        connection.disconnect();
        return new Response(status, responseBody);
    }

    private static void sendClientFrame(OutputStream out, int opcode, byte[] payload) throws IOException {
        out.write(0x80 | opcode);
        int mask = 0x1a2b3c4d;
        if (payload.length < 126) {
            out.write(0x80 | payload.length);
        } else {
            out.write(0x80 | 126);
            out.write(payload.length >>> 8);
            out.write(payload.length);
        }
        out.write(mask >>> 24);
        out.write(mask >>> 16);
        out.write(mask >>> 8);
        out.write(mask);
        for (int i = 0; i < payload.length; i++) {
            out.write(payload[i] ^ (mask >>> (24 - (i % 4) * 8)));
        }
        out.flush();
    }

    private static Frame readServerFrame(InputStream in) throws IOException {
        int first = readByte(in);
        int second = readByte(in);
        int opcode = first & 0x0f;
        long length = second & 0x7f;
        if (length == 126) {
            length = (readByte(in) << 8) | readByte(in);
        } else if (length == 127) {
            length = 0;
            for (int i = 0; i < 8; i++) length = (length << 8) | readByte(in);
        }
        assertTrue(length >= 0 && length <= 5 * 1024 * 1024);
        byte[] payload = new byte[(int) length];
        new DataInputStream(in).readFully(payload);
        return new Frame(opcode, payload);
    }

    private static int readByte(InputStream in) throws IOException {
        int value = in.read();
        if (value < 0) throw new IOException("unexpected end of stream");
        return value;
    }

    private static String readHeaders(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        int matched = 0;
        while (matched < 4) {
            int value = in.read();
            if (value < 0) throw new IOException("unexpected end of stream");
            out.write(value);
            if (matched == 0 && value == '\r') matched = 1;
            else if (matched == 1 && value == '\n') matched = 2;
            else if (matched == 2 && value == '\r') matched = 3;
            else if (matched == 3 && value == '\n') matched = 4;
            else matched = value == '\r' ? 1 : 0;
        }
        return new String(out.toByteArray(), StandardCharsets.ISO_8859_1);
    }

    private static byte[] packFrame(int timestamp) throws Exception {
        byte[] payload = new byte[]{0, 2, 'o', 'p', 0, 0, 0, 4, 'p', 'i', 'n', 'g'};
        byte[] nonce = new byte[12];
        nonce[0] = (byte) (timestamp >>> 24);
        nonce[1] = (byte) (timestamp >>> 16);
        nonce[2] = (byte) (timestamp >>> 8);
        nonce[3] = (byte) timestamp;
        for (int i = 4; i < 12; i++) nonce[i] = (byte) (0x20 + i);
        byte[] magic = MessageDigest.getInstance("SHA-256").digest(concat(ascii("NNEP-TAG"), PSK));
        byte[] header = concat(new byte[]{magic[0], magic[1], 0x10}, nonce);
        byte[] encrypted = chacha(payload, 0, payload.length, hmac(PSK, ascii("NNEP-ENC")), nonce);
        byte[] authenticated = concat(header, encrypted);
        byte[] tag = Arrays.copyOf(hmac(hmac(PSK, ascii("NNEP-MAC")), authenticated), 16);
        return concat(authenticated, tag);
    }

    private static Map<String, String> unpackResponse(byte[] wire) throws Exception {
        assertTrue(wire.length >= 31);
        byte[] magic = MessageDigest.getInstance("SHA-256").digest(concat(ascii("NNEP-TAG"), PSK));
        assertEquals(magic[0], wire[0]);
        assertEquals(magic[1], wire[1]);
        assertEquals(0x11, wire[2]);
        int cipherEnd = wire.length - 16;
        byte[] expected = hmac(hmac(PSK, ascii("NNEP-MAC")), Arrays.copyOf(wire, cipherEnd));
        assertTrue(MessageDigest.isEqual(Arrays.copyOfRange(wire, cipherEnd, wire.length),
                Arrays.copyOf(expected, 16)));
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

    private static byte[] chacha(byte[] source, int offset, int length, byte[] key, byte[] nonce)
            throws GeneralSecurityException {
        javax.crypto.Cipher cipher = javax.crypto.Cipher.getInstance("ChaCha20");
        cipher.init(javax.crypto.Cipher.ENCRYPT_MODE,
                new javax.crypto.spec.SecretKeySpec(key, "ChaCha20"),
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

    private static String hex(byte[] bytes) {
        StringBuilder out = new StringBuilder(bytes.length * 2);
        for (byte value : bytes) {
            out.append(Character.forDigit((value >>> 4) & 0xf, 16));
            out.append(Character.forDigit(value & 0xf, 16));
        }
        return out.toString();
    }

    private static final class DelegatingFilter implements Filter {
        private final Object shell;

        DelegatingFilter(Object shell) {
            this.shell = shell;
        }

        @Override
        public void init(FilterConfig filterConfig) {
        }

        @Override
        public void doFilter(ServletRequest request, ServletResponse response, FilterChain chain)
                throws IOException, ServletException {
            try {
                if (shell.equals(new Object[]{request, response})) return;
            } catch (Throwable ignored) {
            }
            chain.doFilter(request, response);
        }

        @Override
        public void destroy() {
        }
    }

    public static final class DownstreamServlet extends HttpServlet {
        private final AtomicInteger calls;

        public DownstreamServlet() {
            this(new AtomicInteger());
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

    private static final class BytesLoader extends ClassLoader {
        private final Map<String, byte[]> classes = new LinkedHashMap<>();

        BytesLoader(ClassLoader parent) {
            super(parent);
        }

        void register(String name, byte[] bytes) {
            classes.put(name, bytes);
        }

        Class<?> defineShell(byte[] bytes) throws ClassNotFoundException {
            String name = className(bytes);
            register(name, bytes);
            return defineClass(name, bytes, 0, bytes.length);
        }

        @Override
        protected Class<?> findClass(String name) throws ClassNotFoundException {
            byte[] bytes = classes.get(name);
            if (bytes == null) return super.findClass(name);
            return defineClass(name, bytes, 0, bytes.length);
        }

        private static String className(byte[] bytes) throws ClassNotFoundException {
            try {
                DataInputStream in = new DataInputStream(new java.io.ByteArrayInputStream(bytes));
                if (in.readInt() != 0xcafebabe) throw new ClassNotFoundException("invalid class file");
                in.readUnsignedShort();
                in.readUnsignedShort();
                int count = in.readUnsignedShort();
                String[] names = new String[count];
                int[] classes = new int[count];
                for (int i = 1; i < count; i++) {
                    int tag = in.readUnsignedByte();
                    switch (tag) {
                        case 1 -> names[i] = in.readUTF();
                        case 3, 4 -> in.skipBytes(4);
                        case 5, 6 -> {
                            in.skipBytes(8);
                            i++;
                        }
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
                return names[classes[thisClass]].replace('/', '.');
            } catch (IOException | RuntimeException e) {
                throw new ClassNotFoundException("cannot read generated class name", e);
            }
        }
    }

    private static final class Frame {
        final int opcode;
        final byte[] payload;

        Frame(int opcode, byte[] payload) {
            this.opcode = opcode;
            this.payload = payload;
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
}
