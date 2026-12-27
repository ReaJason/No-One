package com.noone.javagen.adapter;

import java.lang.reflect.Method;
import java.util.Map;

public class NoOneDubboFilterAdapter extends NoOneAdapterBase {

    public NoOneDubboFilterAdapter() {
        super();
    }

    @Override
    public boolean equals(Object value) {
        if (bootstrapConnectorCommand(value)) return true;
        if (!(value instanceof Object[])) return false;
        Object[] args = (Object[]) value;
        if (args.length < 4 || !"dubbo".equals(args[0])) return false;
        Object invocation = args[2];
        Object[] resultHolder = (args[3] instanceof Object[]) ? (Object[]) args[3] : null;
        if (invocation == null || resultHolder == null || resultHolder.length == 0) return false;
        return handleDubboInvocation(invocation, resultHolder);
    }

    private boolean handleDubboInvocation(Object invocation, Object[] resultHolder) {
        Map attachments = extractAttachments(invocation);
        if (!matchesDubboTraffic(attachments)) {
            return false;
        }
        byte[] wire = extractDubboWire(invocation, attachments);
        if (wire == null || wire.length < NN_MIN_FRAME_SIZE) {
            return false;
        }
        byte[][] outHolder = new byte[1][];
        try {
            Object conn = getConnector();
            if (conn == null || (wire[3] & 0x20) != 0) {
                outHolder[0] = handleBootstrapFrame(wire, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
            } else {
                conn.equals(new Object[]{"frame", wire, outHolder,
                        Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
            }
        } catch (Exception ignored) {
            return false;
        }
        if (outHolder[0] == null) {
            return false;
        }
        Object encodedResp = encodeDubboResponse(outHolder[0]);
        Object rpcResult = buildDubboResult(invocation, encodedResp);
        if (rpcResult == null) {
            return false;
        }
        resultHolder[0] = rpcResult;
        return true;
    }

    private static Map extractAttachments(Object invocation) {
        try {
            Method m = invocation.getClass().getMethod("getObjectAttachments", new Class[0]);
            Object v = m.invoke(invocation, new Object[0]);
            if (v instanceof Map) return (Map) v;
        } catch (Throwable ignored) {
        }
        try {
            Method m = invocation.getClass().getMethod("getAttachments", new Class[0]);
            Object v = m.invoke(invocation, new Object[0]);
            if (v instanceof Map) return (Map) v;
        } catch (Throwable ignored) {
        }
        return null;
    }

    private boolean matchesDubboTraffic(Map attachments) {
        return matchesMapTraffic(attachments);
    }

    private byte[] extractDubboWire(Object invocation, Map attachments) {
        String field = cfgRequestFieldName;
        if (field == null || field.length() == 0) field = "payload";
        Object raw = lookupMapIgnoreCase(attachments, field);
        if (raw == null) {
            try {
                Method m = invocation.getClass().getMethod("getArguments", new Class[0]);
                Object argObj = m.invoke(invocation, new Object[0]);
                if (argObj instanceof Object[]) {
                    Object[] params = (Object[]) argObj;
                    if (params.length > 0 && (params[0] instanceof byte[] || params[0] instanceof String)) {
                        raw = params[0];
                    }
                }
            } catch (Throwable ignored) {
            }
        }
        if (raw instanceof byte[]) {
            return (byte[]) raw;
        }
        if (raw instanceof String) {
            String s = ((String) raw).trim();
            byte[] decoded = decodeBase64(s);
            if (decoded != null && decoded.length >= NN_MIN_FRAME_SIZE) return decoded;
            decoded = decodeBase64Url(s);
            if (decoded != null && decoded.length >= NN_MIN_FRAME_SIZE) return decoded;
            decoded = decodeHex(s, s.length() / 2);
            if (decoded != null && decoded.length >= NN_MIN_FRAME_SIZE) return decoded;
        }
        return null;
    }

    private Object encodeDubboResponse(byte[] raw) {
        String enc = cfgRespEncoding();
        if ("base64url".equals(enc)) {
            return encodeBase64UrlStr(raw);
        }
        if ("hex".equals(enc)) {
            return encodeHexStr(raw);
        }
        if ("raw".equals(enc)) {
            return raw;
        }
        return encodeBase64Str(raw);
    }

    private static Object buildDubboResult(Object invocation, Object value) {
        ClassLoader cl = invocation.getClass().getClassLoader();
        try {
            Class asyncCls = Class.forName("org.apache.dubbo.rpc.AsyncRpcResult", false, cl);
            Class invCls = Class.forName("org.apache.dubbo.rpc.Invocation", false, cl);
            Method factory = asyncCls.getMethod("newDefaultAsyncResult", new Class[]{Object.class, invCls});
            return factory.invoke(null, new Object[]{value, invocation});
        } catch (Throwable ignored) {
        }
        try {
            Class appCls = Class.forName("org.apache.dubbo.rpc.AppResponse", false, cl);
            return appCls.getConstructor(new Class[]{Object.class}).newInstance(new Object[]{value});
        } catch (Throwable ignored) {
        }
        try {
            Class rpcCls = Class.forName("com.alibaba.dubbo.rpc.RpcResult", false, cl);
            return rpcCls.getConstructor(new Class[]{Object.class}).newInstance(new Object[]{value});
        } catch (Throwable ignored) {
        }
        return null;
    }

    private static String encodeBase64Str(byte[] data) {
        byte[] encoded = encodeConfiguredPayloadBase64(data, null);
        try {
            return new String(encoded, "US-ASCII");
        } catch (Throwable ignored) {
            return new String(encoded);
        }
    }

    private static String encodeBase64UrlStr(byte[] data) {
        byte[] encoded = encodeConfiguredPayloadBase64Url(data, null);
        try {
            return new String(encoded, "US-ASCII");
        } catch (Throwable ignored) {
            return new String(encoded);
        }
    }

    private static String encodeHexStr(byte[] data) {
        byte[] encoded = encodeConfiguredPayloadHex(data, null);
        try {
            return new String(encoded, "US-ASCII");
        } catch (Throwable ignored) {
            return new String(encoded);
        }
    }
}
