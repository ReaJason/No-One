import org.springframework.cloud.gateway.filter.GatewayFilterChain;
import org.springframework.cloud.gateway.filter.GlobalFilter;
import org.springframework.cloud.gateway.handler.FilteringWebHandler;
import org.springframework.cloud.gateway.route.Route;
import org.springframework.cloud.gateway.support.ServerWebExchangeUtils;
import org.springframework.http.server.reactive.HttpHandler;
import org.springframework.web.server.ServerWebExchange;
import org.springframework.web.server.WebHandler;
import org.springframework.web.server.adapter.WebHttpHandlerBuilder;
import org.springframework.boot.web.server.WebServer;
import reactor.core.publisher.Mono;

import java.lang.reflect.Constructor;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.Collections;
import java.util.List;
import java.util.Map;

public final class ScgFixture {
    public static void main(String[] args) throws Exception {
        GlobalFilter terminal = new GlobalFilter() {
            @Override
            public Mono<Void> filter(ServerWebExchange exchange, GatewayFilterChain chain) {
                byte[] body = "scg-baseline".getBytes(StandardCharsets.UTF_8);
                exchange.getResponse().getHeaders().setContentLength(body.length);
                return exchange.getResponse().writeWith(Mono.just(
                        exchange.getResponse().bufferFactory().wrap(body)));
            }
        };
        FilteringWebHandler filtering = newFilteringWebHandler(terminal);
        WebHandler routes = new RouteHandler(filtering);
        HttpHandler httpHandler = WebHttpHandlerBuilder.webHandler(routes).build();
        final WebServer server = newNettyWebServer(8080, httpHandler);
        server.start();
        MatrixHttp.start(new MatrixHttp.Handler() {
            @Override
            public byte[] handle(String path, Map<String, String> headers, byte[] body) throws Exception {
                if ("/business".equals(path)) {
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/verify".equals(path)) {
                    HttpURLConnection connection = (HttpURLConnection) new URL("http://127.0.0.1:8080/gw").openConnection();
                    connection.setConnectTimeout(5000);
                    connection.setReadTimeout(5000);
                    int status = connection.getResponseCode();
                    java.io.ByteArrayOutputStream out = new java.io.ByteArrayOutputStream();
                    java.io.InputStream input = status >= 400 ? connection.getErrorStream() : connection.getInputStream();
                    byte[] buffer = new byte[1024];
                    int count;
                    while (input != null && (count = input.read(buffer)) >= 0) {
                        out.write(buffer, 0, count);
                    }
                    String value = new String(out.toByteArray(), StandardCharsets.UTF_8);
                    if (status != 200 || !"scg-baseline".equals(value)) {
                        throw new IllegalStateException("SCG baseline failed: status=" + status + " body=" + value);
                    }
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                return null;
            }
        });
    }

    private static FilteringWebHandler newFilteringWebHandler(GlobalFilter filter) throws Exception {
        try {
            Constructor<?> constructor = FilteringWebHandler.class.getConstructor(List.class);
            return (FilteringWebHandler) constructor.newInstance(Collections.singletonList(filter));
        } catch (NoSuchMethodException ignored) {
            Constructor<?> constructor = FilteringWebHandler.class.getConstructor(List.class, boolean.class);
            return (FilteringWebHandler) constructor.newInstance(Collections.singletonList(filter), Boolean.FALSE);
        }
    }

    private static WebServer newNettyWebServer(int port, HttpHandler handler) throws Exception {
        Class<?> factoryType;
        try {
            factoryType = Class.forName("org.springframework.boot.reactor.netty.NettyReactiveWebServerFactory");
        } catch (ClassNotFoundException ignored) {
            factoryType = Class.forName("org.springframework.boot.web.embedded.netty.NettyReactiveWebServerFactory");
        }
        Object factory = factoryType.getConstructor(int.class).newInstance(Integer.valueOf(port));
        return (WebServer) factoryType.getMethod("getWebServer", HttpHandler.class).invoke(factory, handler);
    }

    private static final class RouteHandler implements WebHandler {
        private final FilteringWebHandler delegate;
        private final Route route;

        RouteHandler(FilteringWebHandler delegate) {
            this.delegate = delegate;
            this.route = Route.async()
                    .id("noone-route")
                    .uri("http://127.0.0.1:80")
                    .predicate(exchange -> true)
                    .build();
        }

        @Override
        public Mono<Void> handle(ServerWebExchange exchange) {
            exchange.getAttributes().put(ServerWebExchangeUtils.GATEWAY_ROUTE_ATTR, route);
            return delegate.handle(exchange);
        }
    }
}
