import com.sun.net.httpserver.Headers;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.file.Files;
import java.nio.file.Paths;
import java.util.LinkedHashMap;
import java.util.Map;

public final class MatrixHttp {
    public interface Handler {
        byte[] handle(String path, Map<String, String> headers, byte[] body) throws Exception;
    }

    private static volatile String injectorResult = "not-injected";

    public static void start(Handler handler) throws IOException {
        HttpServer server = HttpServer.create(new InetSocketAddress("0.0.0.0", 18080), 0);
        server.createContext("/", exchange -> serve(exchange, handler));
        server.start();
    }

    public static String loadInjector() throws Exception {
        byte[] bytes = Files.readAllBytes(Paths.get("/tmp/noone-extended-injector.class"));
        ClassLoader parent = Thread.currentThread().getContextClassLoader();
        Class<?> type = new ClassLoader(parent) {
            Class<?> define() {
                return defineClass(null, bytes, 0, bytes.length);
            }
        }.define();
        Object injector = type.getDeclaredConstructor().newInstance();
        injectorResult = String.valueOf(injector);
        return injectorResult;
    }

    public static String injectedResult() {
        return injectorResult;
    }

    private static void serve(HttpExchange exchange, Handler handler) throws IOException {
        byte[] response = new byte[0];
        int status = 200;
        try {
            if ("/inject".equals(exchange.getRequestURI().getPath())) {
                response = loadInjector().getBytes("UTF-8");
            } else {
                byte[] body = readAll(exchange.getRequestBody());
                Map<String, String> headers = copyHeaders(exchange.getRequestHeaders());
                byte[] out = handler.handle(exchange.getRequestURI().getPath(), headers, body);
                response = out == null ? new byte[0] : out;
                status = out == null ? 404 : 200;
            }
        } catch (Throwable error) {
            status = 500;
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            error.printStackTrace(new java.io.PrintStream(out, true, "UTF-8"));
            response = out.toByteArray();
        }
        exchange.getResponseHeaders().set("Content-Type", "application/octet-stream");
        exchange.sendResponseHeaders(status, response.length);
        try (OutputStream out = exchange.getResponseBody()) {
            out.write(response);
        }
    }

    private static Map<String, String> copyHeaders(Headers source) {
        Map<String, String> headers = new LinkedHashMap<String, String>();
        for (Map.Entry<String, java.util.List<String>> entry : source.entrySet()) {
            if (!entry.getValue().isEmpty()) {
                headers.put(entry.getKey(), entry.getValue().get(0));
            }
        }
        return headers;
    }

    private static byte[] readAll(InputStream input) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buffer = new byte[8192];
        int count;
        while ((count = input.read(buffer)) >= 0) {
            out.write(buffer, 0, count);
        }
        return out.toByteArray();
    }
}
