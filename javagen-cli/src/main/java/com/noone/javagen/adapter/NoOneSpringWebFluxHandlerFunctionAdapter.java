package com.noone.javagen.adapter;

import org.springframework.web.reactive.function.server.HandlerFunction;
import org.springframework.web.reactive.function.server.ServerRequest;
import org.springframework.web.reactive.function.server.ServerResponse;
import org.springframework.web.server.ServerWebExchange;
import reactor.core.publisher.Mono;

public class NoOneSpringWebFluxHandlerFunctionAdapter extends NoOneWebFluxAdapterBase
        implements HandlerFunction<ServerResponse> {

    public NoOneSpringWebFluxHandlerFunctionAdapter() {
        super();
    }

    @Override
    public Mono<ServerResponse> handle(ServerRequest request) {
        ServerWebExchange exchange = (ServerWebExchange) reflect(request, request.getClass(), "exchange", new Object[0]);
        if (!matchesTrafficWebFlux(exchange)) {
            return ServerResponse.notFound().build();
        }
        return handleNnepWebFlux(exchange).then(Mono.<ServerResponse>empty());
    }
}
