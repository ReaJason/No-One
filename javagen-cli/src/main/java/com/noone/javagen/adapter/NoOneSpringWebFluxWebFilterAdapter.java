package com.noone.javagen.adapter;

import org.springframework.web.server.ServerWebExchange;
import org.springframework.web.server.WebFilter;
import org.springframework.web.server.WebFilterChain;
import reactor.core.publisher.Mono;

public class NoOneSpringWebFluxWebFilterAdapter extends NoOneWebFluxAdapterBase implements WebFilter {

    public NoOneSpringWebFluxWebFilterAdapter() {
        super();
    }

    @Override
    public Mono<Void> filter(ServerWebExchange exchange, WebFilterChain chain) {
        if (!matchesTrafficWebFlux(exchange)) {
            return chain.filter(exchange);
        }
        return handleNnepWebFlux(exchange);
    }
}
