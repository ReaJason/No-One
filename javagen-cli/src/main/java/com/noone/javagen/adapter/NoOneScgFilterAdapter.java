package com.noone.javagen.adapter;

import org.springframework.web.server.ServerWebExchange;

public class NoOneScgFilterAdapter extends NoOneWebFluxAdapterBase {

    public NoOneScgFilterAdapter() {
        super();
    }

    @Override
    public boolean equals(Object value) {
        if (bridgeCommand(value)) return true;
        if (!(value instanceof Object[])) return false;
        Object[] args = (Object[]) value;
        if (args.length < 3 || !"scg_filter".equals(args[0])) return false;
        if (!(args[1] instanceof ServerWebExchange) || !(args[2] instanceof Object[])) return false;
        ServerWebExchange exchange = (ServerWebExchange) args[1];
        Object[] monoHolder = (Object[]) args[2];
        if (!matchesTrafficWebFlux(exchange)) return false;
        monoHolder[0] = handleNnepWebFlux(exchange);
        return true;
    }
}
