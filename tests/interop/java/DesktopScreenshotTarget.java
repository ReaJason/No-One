import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.net.InetSocketAddress;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.nio.file.StandardOpenOption;
import java.util.Base64;
import java.util.Locale;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.atomic.AtomicInteger;

public final class DesktopScreenshotTarget {
    private static final int MAX_REQUEST_BYTES = 2 * 1024 * 1024;

    private static final class ConnectorLoader extends ClassLoader {
        private ConnectorLoader() {
            super(DesktopScreenshotTarget.class.getClassLoader());
        }

        private Class<?> defineConnector(byte[] bytecode) {
            return defineClass("NoOneConnector", bytecode, 0, bytecode.length);
        }
    }

    private static byte[] readAllBytes(File file) throws IOException {
        FileInputStream input = new FileInputStream(file);
        try {
            ByteArrayOutputStream output = new ByteArrayOutputStream();
            byte[] buffer = new byte[8192];
            int read;
            while ((read = input.read(buffer)) != -1) {
                output.write(buffer, 0, read);
            }
            return output.toByteArray();
        } finally {
            input.close();
        }
    }

    private static byte[] readRequestBody(InputStream input) throws IOException {
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        byte[] buffer = new byte[8192];
        int total = 0;
        int read;
        while ((read = input.read(buffer)) != -1) {
            total += read;
            if (total > MAX_REQUEST_BYTES) {
                throw new IOException("request body exceeds " + MAX_REQUEST_BYTES + " bytes");
            }
            output.write(buffer, 0, read);
        }
        return output.toByteArray();
    }

    private static byte[] hexDecode(String value) {
        if (value == null || value.length() != 64) {
            throw new IllegalArgumentException("PSK must be 64 hex characters");
        }
        byte[] output = new byte[value.length() / 2];
        for (int index = 0; index < output.length; index++) {
            int high = Character.digit(value.charAt(index * 2), 16);
            int low = Character.digit(value.charAt(index * 2 + 1), 16);
            if (high < 0 || low < 0) {
                throw new IllegalArgumentException("PSK contains non-hex characters");
            }
            output[index] = (byte) ((high << 4) | low);
        }
        return output;
    }

    private static String hexEncode(byte[] value) {
        StringBuilder output = new StringBuilder(value.length * 2);
        for (byte item : value) {
            int current = item & 0xff;
            output.append(Character.forDigit((current >>> 4) & 0x0f, 16));
            output.append(Character.forDigit(current & 0x0f, 16));
        }
        return output.toString();
    }

    private static String encodeWire(byte[] wire, String encoding) {
        String normalized = encoding == null ? "" : encoding.trim().toLowerCase(Locale.ROOT);
        if ("raw".equals(normalized)) {
            return new String(wire, StandardCharsets.ISO_8859_1);
        }
        if ("base64url".equals(normalized)) {
            return Base64.getUrlEncoder().withoutPadding().encodeToString(wire);
        }
        if ("hex".equals(normalized)) {
            return hexEncode(wire);
        }
        throw new IllegalArgumentException("unsupported response encoding: " + encoding);
    }

    private static void validateResponseConfig(
            String carrier,
            String encoding,
            String fieldName,
            String contentType) {
        String normalizedCarrier = carrier.trim().toLowerCase(Locale.ROOT);
        String normalizedEncoding = encoding.trim().toLowerCase(Locale.ROOT);
        if (!"raw_body".equals(normalizedCarrier)
                && !"header".equals(normalizedCarrier)
                && !"cookie".equals(normalizedCarrier)) {
            throw new IllegalArgumentException("unsupported response carrier: " + carrier);
        }
        if (!"raw".equals(normalizedEncoding)
                && !"base64url".equals(normalizedEncoding)
                && !"hex".equals(normalizedEncoding)) {
            throw new IllegalArgumentException("unsupported response encoding: " + encoding);
        }
        if ("raw_body".equals(normalizedCarrier)) {
            return;
        }
        if ("raw".equals(normalizedEncoding)) {
            throw new IllegalArgumentException("non-body response carriers require base64url or hex");
        }
        if (fieldName == null || fieldName.trim().isEmpty()) {
            throw new IllegalArgumentException("non-body response carriers require a field name");
        }
        if (fieldName.indexOf('\r') >= 0 || fieldName.indexOf('\n') >= 0) {
            throw new IllegalArgumentException("response field name contains invalid characters");
        }
        if ("cookie".equals(normalizedCarrier)
                && (fieldName.indexOf(';') >= 0
                || fieldName.indexOf('=') >= 0
                || fieldName.indexOf(' ') >= 0
                || fieldName.indexOf('\t') >= 0)) {
            throw new IllegalArgumentException("cookie response field name contains invalid characters");
        }
        if (contentType != null
                && (contentType.indexOf('\r') >= 0 || contentType.indexOf('\n') >= 0)) {
            throw new IllegalArgumentException("response content type contains invalid characters");
        }
    }

    private static boolean classPresent(String name) {
        try {
            Class.forName(name, false, DesktopScreenshotTarget.class.getClassLoader());
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean runtimeHeadless() {
        try {
            Class<?> type = Class.forName("java.awt.GraphicsEnvironment");
            Method method = type.getMethod("isHeadless", new Class[0]);
            Object value = method.invoke(null, new Object[0]);
            return value instanceof Boolean && ((Boolean) value).booleanValue();
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String jsonEscape(String value) {
        if (value == null) return "";
        StringBuilder output = new StringBuilder();
        for (int index = 0; index < value.length(); index++) {
            char ch = value.charAt(index);
            switch (ch) {
                case '\\': output.append("\\\\"); break;
                case '"': output.append("\\\""); break;
                case '\n': output.append("\\n"); break;
                case '\r': output.append("\\r"); break;
                case '\t': output.append("\\t"); break;
                default:
                    if (ch < 0x20) {
                        output.append("\\u");
                        String hex = Integer.toHexString(ch);
                        for (int pad = hex.length(); pad < 4; pad++) output.append('0');
                        output.append(hex);
                    } else {
                        output.append(ch);
                    }
            }
        }
        return output.toString();
    }

    private static String jsonValue(String value) {
        return "\"" + jsonEscape(value) + "\"";
    }

    private static void publishReady(
            File readyFile,
            String url,
            int port,
            boolean desktopModulePresent,
            boolean headlessProperty,
            boolean headlessRuntime,
            String connectorPath,
            String pluginPath,
            String responseCarrier,
            String responseEncoding,
            String responseField,
            String responseContentType) throws IOException {
        String json = "{\n"
                + "  \"url\": " + jsonValue(url) + ",\n"
                + "  \"port\": " + port + ",\n"
                + "  \"jvm_version\": " + jsonValue(System.getProperty("java.version", "")) + ",\n"
                + "  \"os_name\": " + jsonValue(System.getProperty("os.name", "")) + ",\n"
                + "  \"os_arch\": " + jsonValue(System.getProperty("os.arch", "")) + ",\n"
                + "  \"headless_property\": " + headlessProperty + ",\n"
                + "  \"headless_runtime\": " + headlessRuntime + ",\n"
                + "  \"headless\": " + (headlessProperty || headlessRuntime) + ",\n"
                + "  \"desktop_module_present\": " + desktopModulePresent + ",\n"
                + "  \"display\": " + jsonValue(System.getenv("DISPLAY")) + ",\n"
                + "  \"wayland_display\": " + jsonValue(System.getenv("WAYLAND_DISPLAY")) + ",\n"
                + "  \"connector_path\": " + jsonValue(connectorPath) + ",\n"
                + "  \"plugin_path\": " + jsonValue(pluginPath) + ",\n"
                + "  \"response_carrier\": " + jsonValue(responseCarrier) + ",\n"
                + "  \"response_encoding\": " + jsonValue(responseEncoding) + ",\n"
                + "  \"response_field\": " + jsonValue(responseField) + ",\n"
                + "  \"response_content_type\": " + jsonValue(responseContentType) + "\n"
                + "}\n";
        Path target = readyFile.toPath();
        Path temporary = target.resolveSibling(target.getFileName().toString() + ".tmp");
        Files.write(
                temporary,
                json.getBytes(StandardCharsets.UTF_8),
                StandardOpenOption.CREATE,
                StandardOpenOption.TRUNCATE_EXISTING,
                StandardOpenOption.WRITE);
        Files.move(
                temporary,
                target,
                StandardCopyOption.ATOMIC_MOVE,
                StandardCopyOption.REPLACE_EXISTING);
    }

    private static HttpHandler createHandler(
            final Object connector,
            final Method handleInboundFrame,
            final Object requestLock,
            final String responseCarrier,
            final String responseEncoding,
            final String responseField,
            final String responseContentType,
            final AtomicInteger frameCount) {
        return new HttpHandler() {
            public void handle(HttpExchange exchange) throws IOException {
                URI uri = exchange.getRequestURI();
                if (!"POST".equals(exchange.getRequestMethod()) || !"/nnep".equals(uri.getPath())) {
                    sendText(exchange, 404, "not found");
                    return;
                }
                frameCount.incrementAndGet();
                try {
                    byte[] wire = readRequestBody(exchange.getRequestBody());
                    byte[] response;
                    synchronized (requestLock) {
                        int now = (int) (System.currentTimeMillis() / 1000L);
                        response = (byte[]) handleInboundFrame.invoke(
                                connector,
                                new Object[]{wire, Integer.valueOf(now)});
                    }
                    if (response == null) {
                        sendText(exchange, 422, "invalid NNEP frame");
                        return;
                    }
                    sendWireResponse(
                            exchange,
                            response,
                            responseCarrier,
                            responseEncoding,
                            responseField,
                            responseContentType);
                } catch (InvocationTargetException error) {
                    Throwable cause = error.getTargetException();
                    sendText(exchange, 500, cause == null ? error.toString() : cause.toString());
                } catch (Throwable error) {
                    sendText(exchange, 500, error.toString());
                } finally {
                    exchange.close();
                }
            }
        };
    }

    private static HttpHandler createStatsHandler(final AtomicInteger frameCount) {
        return new HttpHandler() {
            public void handle(HttpExchange exchange) throws IOException {
                if (!"GET".equals(exchange.getRequestMethod()) || !"/stats".equals(exchange.getRequestURI().getPath())) {
                    sendText(exchange, 404, "not found");
                    return;
                }
                try {
                    byte[] body = ("{\"frames\":" + frameCount.get() + "}")
                            .getBytes(StandardCharsets.UTF_8);
                    exchange.getResponseHeaders().set("Content-Type", "application/json");
                    exchange.sendResponseHeaders(200, body.length);
                    OutputStream output = exchange.getResponseBody();
                    try {
                        output.write(body);
                    } finally {
                        output.close();
                    }
                } finally {
                    exchange.close();
                }
            }
        };
    }

    private static void sendWireResponse(
            HttpExchange exchange,
            byte[] response,
            String responseCarrier,
            String responseEncoding,
            String responseField,
            String responseContentType) throws IOException {
        String contentType = responseContentType == null || responseContentType.trim().isEmpty()
                ? "application/octet-stream"
                : responseContentType;
        exchange.getResponseHeaders().set("Content-Type", contentType);
        if ("raw_body".equals(responseCarrier)) {
            exchange.sendResponseHeaders(200, response.length);
            OutputStream output = exchange.getResponseBody();
            try {
                output.write(response);
            } finally {
                output.close();
            }
            return;
        }
        String encoded = encodeWire(response, responseEncoding);
        if ("header".equals(responseCarrier)) {
            exchange.getResponseHeaders().set(responseField, encoded);
        } else {
            exchange.getResponseHeaders().add(
                    "Set-Cookie",
                    responseField + "=" + encoded + "; Path=/");
        }
        exchange.sendResponseHeaders(200, -1);
    }

    private static void sendText(HttpExchange exchange, int status, String text) throws IOException {
        byte[] bytes = text.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().set("Content-Type", "text/plain; charset=utf-8");
        exchange.sendResponseHeaders(status, bytes.length);
        OutputStream output = exchange.getResponseBody();
        try {
            output.write(bytes);
        } finally {
            output.close();
        }
    }

    public static void main(String[] args) throws Exception {
        if (args.length != 4 && args.length != 8) {
            System.err.println(
                    "Usage: DesktopScreenshotTarget <connector.class> <plugin.class> <psk-hex> <ready-file>"
                            + " [raw_body|header|cookie] [raw|base64url|hex] [field-name] [content-type]");
            System.exit(2);
        }
        String connectorPath = args[0];
        String pluginPath = args[1];
        byte[] psk = hexDecode(args[2]);
        File readyFile = new File(args[3]).getAbsoluteFile();
        String responseCarrier = args.length == 8
                ? args[4].trim().toLowerCase(Locale.ROOT)
                : "raw_body";
        String responseEncoding = args.length == 8
                ? args[5].trim().toLowerCase(Locale.ROOT)
                : "raw";
        String responseField = args.length == 8 ? args[6].trim() : "";
        String responseContentType = args.length == 8
                ? args[7].trim()
                : "application/octet-stream";
        validateResponseConfig(
                responseCarrier,
                responseEncoding,
                responseField,
                responseContentType);
        File readyParent = readyFile.getParentFile();
        if (readyParent != null && !readyParent.isDirectory() && !readyParent.mkdirs()) {
            throw new IOException("cannot create ready directory: " + readyParent);
        }

        Class<?> connectorClass = new ConnectorLoader().defineConnector(readAllBytes(new File(connectorPath)));
        Object connector = connectorClass
                .getConstructor(new Class[]{byte[].class})
                .newInstance(new Object[]{psk});
        Method handleInboundFrame = connectorClass.getMethod(
                "handleInboundFrame", new Class[]{byte[].class, Integer.TYPE});
        Object requestLock = new Object();
        final AtomicInteger frameCount = new AtomicInteger(0);

        final HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/nnep",
                createHandler(
                        connector,
                        handleInboundFrame,
                        requestLock,
                        responseCarrier,
                        responseEncoding,
                        responseField,
                        responseContentType,
                        frameCount));
        server.createContext("/stats", createStatsHandler(frameCount));
        server.setExecutor(null);
        server.start();

        int port = server.getAddress().getPort();
        String url = "http://127.0.0.1:" + port + "/nnep";
        boolean headlessProperty = "true".equalsIgnoreCase(
                System.getProperty("java.awt.headless", ""));
        boolean headlessRuntime = runtimeHeadless();
        boolean desktopModulePresent = classPresent("java.awt.GraphicsEnvironment")
                && classPresent("java.awt.Robot")
                && classPresent("javax.imageio.ImageIO");
        publishReady(
                readyFile,
                url,
                port,
                desktopModulePresent,
                headlessProperty,
                headlessRuntime,
                connectorPath,
                pluginPath,
                responseCarrier,
                responseEncoding,
                responseField,
                responseContentType);
        new CountDownLatch(1).await();
    }
}
