package com.noone.javagen.adapter;

import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Iterator;
import java.util.Map;

public class NoOneDubboFilterAdapter extends NoOneAdapterBase {

    private static final String FRAME_ATTACHMENT = "__nnep_frame";
    private static final String HEADER_ATTACHMENT_PREFIX = "__nnep_header_";
    private static volatile Object[] cachedAtt;

    public NoOneDubboFilterAdapter() {
        super();
    }

    @Override
    public boolean equals(Object value) {
        if (bootstrapConnectorCommand(value)) return true;
        if (!(value instanceof Object[])) return false;
        Object[] args = (Object[]) value;
        if (args.length >= 3 && "dubbo_bridge".equals(args[0])) {
            Object[] outputHolder = args[2] instanceof Object[] ? (Object[]) args[2] : null;
            return args[1] != null && outputHolder != null && outputHolder.length > 0
                    && handleBridgeInvocation(args[1], outputHolder);
        }
        if (args.length < 4 || !"dubbo".equals(args[0])) return false;
        Object invocation = args[2];
        Object[] resultHolder = (args[3] instanceof Object[]) ? (Object[]) args[3] : null;
        if (invocation == null || resultHolder == null || resultHolder.length == 0) return false;
        return handleDubboInvocation(invocation, resultHolder);
    }

    private byte[] dispatchDubboWire(Object invocation) {
        try {
            Map attachments = extractAttachments(invocation);
            if (!matchesDubboTraffic(attachments)) {
                return null;
            }
            byte[] wire = extractDubboWire(invocation, attachments);
            if (wire == null || wire.length < NN_MIN_FRAME_SIZE) {
                return null;
            }
            byte[][] response = new byte[1][];
            Object connector = getConnector();
            if (connector == null || (wire[3] & 0x20) != 0) {
                response[0] = handleBootstrapFrame(wire, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
            } else {
                connector.equals(new Object[]{"frame", wire, response,
                        Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
            }
            return response[0];
        } catch (Throwable ignored) {
            return null;
        }
    }

    private boolean handleDubboInvocation(Object invocation, Object[] resultHolder) {
        try {
            byte[] response = dispatchDubboWire(invocation);
            if (response == null) {
                return false;
            }
            Object encodedResp = encodeDubboResponse(response);
            Object rpcResult = buildDubboResult(invocation, encodedResp);
            if (rpcResult == null) {
                return false;
            }
            resultHolder[0] = rpcResult;
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private boolean handleBridgeInvocation(Object invocation, Object[] outputHolder) {
        byte[] response = dispatchDubboWire(invocation);
        if (response == null) {
            return false;
        }
        outputHolder[0] = response;
        return true;
    }

    private static Map extractAttachments(Object invocation) {
        if (invocation == null) {
            return null;
        }
        Class invType = invocation.getClass();
        Object[] snap = cachedAtt;
        Method method;
        if (snap != null && snap[0] == invType) {
            method = (Method) snap[1];
        } else {
            method = resolveAttachmentMethod(invType);
            cachedAtt = new Object[]{invType, method};
        }
        if (method == null) {
            return null;
        }
        try {
            Object value = method.invoke(invocation, new Object[0]);
            return value instanceof Map ? (Map) value : null;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Method resolveAttachmentMethod(Class invType) {
        try {
            return invType.getMethod("getObjectAttachments", new Class[0]);
        } catch (Throwable ignored) {
        }
        try {
            return invType.getMethod("getAttachments", new Class[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private boolean matchesDubboTraffic(Map attachments) {
        return matchesMapTraffic(logicalDubboHeaders(attachments));
    }

    private byte[] extractDubboWire(Object invocation, Map attachments) {
        Object frame = lookupMapIgnoreCase(attachments, FRAME_ATTACHMENT);
        if (frame != null) {
            return decodeAttachmentBytes(frame);
        }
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

    private static byte[] decodeAttachmentBytes(Object raw) {
        if (raw instanceof byte[]) {
            return (byte[]) raw;
        }
        if (raw instanceof String) {
            return decodeBase64(((String) raw).trim());
        }
        return null;
    }

    private static Map logicalDubboHeaders(Map attachments) {
        if (attachments == null || attachments.isEmpty()) {
            return attachments;
        }
        Map headers = null;
        Iterator entries = attachments.entrySet().iterator();
        while (entries.hasNext()) {
            Map.Entry entry = (Map.Entry) entries.next();
            String key = entry.getKey() == null ? "" : String.valueOf(entry.getKey());
            if (!key.startsWith(HEADER_ATTACHMENT_PREFIX)) {
                continue;
            }
            byte[] rawName = decodeBase64Url(key.substring(HEADER_ATTACHMENT_PREFIX.length()));
            if (rawName == null || rawName.length == 0) {
                continue;
            }
            if (headers == null) {
                headers = new HashMap();
            }
            headers.put(new String(rawName, StandardCharsets.UTF_8), entry.getValue());
        }
        return headers == null ? attachments : headers;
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
