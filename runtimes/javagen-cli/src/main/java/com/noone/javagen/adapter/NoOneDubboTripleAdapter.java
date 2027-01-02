package com.noone.javagen.adapter;

import java.util.Map;

public class NoOneDubboTripleAdapter extends NoOneAdapterBase {

    public NoOneDubboTripleAdapter() {
        super();
    }

    @Override
    public boolean equals(Object value) {
        if (bootstrapConnectorCommand(value)) return true;
        if (!(value instanceof Object[])) return false;
        Object[] args = (Object[]) value;
        if (args.length < 4 || !"triple".equals(args[0])) return false;
        Map headers = args[1] instanceof Map ? (Map) args[1] : null;
        byte[] raw = args[2] instanceof byte[] ? (byte[]) args[2] : null;
        Object[] out = args[3] instanceof Object[] ? (Object[]) args[3] : null;
        if (raw == null || out == null || out.length == 0) return false;
        if (!matchesTripleHeaders(headers)) return false;
        byte[] wire = decodeWire(raw);
        if (wire == null || wire.length < NN_MIN_FRAME_SIZE) return false;
        byte[][] holder = new byte[1][];
        if (!invokeUnary(wire, holder) || holder[0] == null) return false;
        out[0] = holder[0];
        return true;
    }

    private boolean matchesTripleHeaders(Map headers) {
        return matchesMapTraffic(headers);
    }

    private static byte[] decodeWire(byte[] raw) {
        if (raw.length >= NN_MIN_FRAME_SIZE) {
            return raw;
        }
        return null;
    }
}
