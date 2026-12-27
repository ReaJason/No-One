package com.noone.javagen.adapter;

import java.util.Map;

public class NoOneGrpcAdapter extends NoOneAdapterBase {

    public NoOneGrpcAdapter() {
        super();
    }

    @Override
    public boolean equals(Object value) {
        if (bootstrapConnectorCommand(value)) return true;
        if (!(value instanceof Object[])) return false;
        Object[] args = (Object[]) value;
        if (args.length < 4) return false;
        if ("grpc_match".equals(args[0])) {
            Map headers = args[1] instanceof Map ? (Map) args[1] : null;
            return matchesGrpcTraffic(headers);
        }
        if (!"grpc_call".equals(args[0])) return false;
        Map headers = args[1] instanceof Map ? (Map) args[1] : null;
        byte[] raw = args[2] instanceof byte[] ? (byte[]) args[2] : null;
        Object[] out = args[3] instanceof Object[] ? (Object[]) args[3] : null;
        if (raw == null || out == null || out.length == 0) return false;
        if (!matchesGrpcTraffic(headers)) return false;
        byte[] wire = decodeGrpcWire(raw);
        if (wire == null || wire.length < NN_MIN_FRAME_SIZE) return false;
        byte[][] holder = new byte[1][];
        try {
            Object conn = getConnector();
            if (conn == null || (wire[3] & 0x20) != 0) {
                holder[0] = handleBootstrapFrame(wire, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
            } else {
                conn.equals(new Object[]{"frame", wire, holder,
                        Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
            }
        } catch (Exception ignored) {
            return false;
        }
        if (holder[0] == null) return false;
        out[0] = holder[0];
        return true;
    }

    private boolean matchesGrpcTraffic(Map headers) {
        return matchesMapTraffic(headers);
    }

    private static byte[] decodeGrpcWire(byte[] raw) {
        if (raw.length >= NN_MIN_FRAME_SIZE) {
            return raw;
        }
        return null;
    }
}
