package com.noone.javagen.adapter;

import org.springframework.http.HttpHeaders;
import org.springframework.http.ResponseEntity;
import org.springframework.web.reactive.function.server.HandlerFunction;
import org.springframework.web.reactive.function.server.ServerRequest;
import org.springframework.web.reactive.function.server.ServerResponse;
import org.springframework.web.server.ServerWebExchange;
import reactor.core.publisher.Mono;

import java.util.List;

public class NoOneSpringWebFluxHandlerFunctionAdapter extends NoOneAdapterBase
        implements HandlerFunction<ServerResponse> {

    public NoOneSpringWebFluxHandlerFunctionAdapter() {
        super();
    }

    @Override
    public Mono<ServerResponse> handle(ServerRequest request) {
        ServerWebExchange exchange = request.exchange();
        if (!matchesTrafficWebFlux(exchange)) {
            return ServerResponse.notFound().build();
        }
        return handleNnepWebFluxEntity(exchange).flatMap(this::toServerResponse);
    }

    private Mono<ServerResponse> toServerResponse(ResponseEntity<byte[]> entity) {
        ServerResponse.BodyBuilder builder = ServerResponse.status(entity.getStatusCode());
        HttpHeaders headers = entity.getHeaders();
        if (headers != null) {
            for (String name : headers.keySet()) {
                List<String> values = headers.get(name);
                if (values != null && !values.isEmpty()) {
                    builder.header(name, values.toArray(new String[values.size()]));
                }
            }
        }
        byte[] body = entity.getBody();
        return builder.bodyValue(body == null ? new byte[0] : body);
    }
}
