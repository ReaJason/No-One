package com.noone.javagen.adapter;

import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.web.server.ServerWebExchange;
import reactor.core.publisher.Mono;

public class NoOneSpringWebFluxHandlerMethodAdapter extends NoOneWebFluxAdapterBase {

    public NoOneSpringWebFluxHandlerMethodAdapter() {
        super();
    }

    public Mono<ResponseEntity<byte[]>> invoke(ServerWebExchange exchange) {
        if (!matchesTrafficWebFlux(exchange)) {
            return Mono.just(ResponseEntity.status(HttpStatus.NOT_FOUND).<byte[]>build());
        }
        return handleNnepWebFluxEntity(exchange);
    }
}
