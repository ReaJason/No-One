package com.noone.javagen.adapter;

import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Iterator;
import java.util.Map;

public class NoOneDubboServiceAdapter extends NoOneAdapterBase {

    private static final String FRAME_ATTACHMENT = "__nnep_frame";
    private static final String HEADER_ATTACHMENT_PREFIX = "__nnep_header_";
    private static volatile Object[] cachedAtt;

    public NoOneDubboServiceAdapter() {
        super();
    }

    @Override
    public boolean equals(Object value) {
        if (bootstrapConnectorCommand(value)) return true;
        if (!(value instanceof Object[])) return false;
        Object[] args = (Object[]) value;
        if (args.length >= 3 && "dubbo_bridge".equals(args[0])) {
            Object invocation = args[1];
            Object[] outputHolder = args[2] instanceof Object[] ? (Object[]) args[2] : null;
            return invocation != null && outputHolder != null && outputHolder.length > 0
                    && handleBridgeInvocation(invocation, outputHolder);
        }
        if (args.length < 4 || !"dubbo_service".equals(args[0])) return false;
        Object invocation = args[1];
        if (!(args[2] instanceof Class)) return false;
        Object[] outputHolder = args[3] instanceof Object[] ? (Object[]) args[3] : null;
        if (invocation == null || outputHolder == null || outputHolder.length == 0) return false;
        return handleServiceInvocation(invocation, (Class) args[2], outputHolder);
    }

    private byte[] dispatchDubboWire(Object invocation) {
        try {
            Map attachments = extractAttachments(invocation);
            if (!matchesDubboTraffic(attachments)) {
                return null;
            }
            byte[] wire = extractWire(invocation, attachments);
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

    private boolean handleBridgeInvocation(Object invocation, Object[] outputHolder) {
        byte[] response = dispatchDubboWire(invocation);
        if (response == null) {
            return false;
        }
        outputHolder[0] = response;
        return true;
    }

    private boolean handleServiceInvocation(Object invocation, Class returnType, Object[] outputHolder) {
        byte[] response = dispatchDubboWire(invocation);
        if (response == null) {
            return false;
        }
        try {
            outputHolder[0] = new Object[]{Boolean.TRUE, convertResponse(response, returnType)};
            return true;
        } catch (Throwable ignored) {
            return false;
        }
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

    private byte[] extractWire(Object invocation, Map attachments) {
        Object frame = lookupMapIgnoreCase(attachments, FRAME_ATTACHMENT);
        if (frame != null) {
            return decodeAttachmentBytes(frame);
        }
        String field = cfgRequestFieldName;
        if (field == null || field.length() == 0) field = "payload";
        Object raw = lookupMapIgnoreCase(attachments, field);
        if (raw == null) {
            try {
                Method method = invocation.getClass().getMethod("getArguments", new Class[0]);
                Object values = method.invoke(invocation, new Object[0]);
                if (values instanceof Object[]) {
                    Object[] arguments = (Object[]) values;
                    for (int i = 0; i < arguments.length; i++) {
                        if (arguments[i] instanceof byte[] || arguments[i] instanceof String) {
                            raw = arguments[i];
                            break;
                        }
                    }
                }
            } catch (Throwable ignored) {
            }
        }
        if (raw instanceof byte[]) {
            return (byte[]) raw;
        }
        if (raw instanceof String) {
            String text = ((String) raw).trim();
            byte[] decoded = decodeBase64(text);
            if (decoded != null && decoded.length >= NN_MIN_FRAME_SIZE) return decoded;
            decoded = decodeBase64Url(text);
            if (decoded != null && decoded.length >= NN_MIN_FRAME_SIZE) return decoded;
            decoded = decodeHex(text, text.length() / 2);
            if (decoded != null && decoded.length >= NN_MIN_FRAME_SIZE) return decoded;
        }
        return null;
    }

    private boolean matchesDubboTraffic(Map attachments) {
        return matchesMapTraffic(logicalDubboHeaders(attachments));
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

    private Object convertResponse(byte[] raw, Class returnType) {
        if (returnType == null || returnType == Void.TYPE || returnType == Void.class) {
            return null;
        }
        if (returnType == byte[].class || returnType.isAssignableFrom(byte[].class)) {
            return raw;
        }
        if (returnType == String.class || returnType.isAssignableFrom(String.class)) {
            return encodeString(raw);
        }
        if (returnType == Boolean.TYPE || returnType == Boolean.class) {
            return Boolean.valueOf(raw.length > 0 && raw[0] != 0);
        }
        if (returnType == Byte.TYPE || returnType == Byte.class) {
            return Byte.valueOf(raw.length > 0 ? raw[0] : 0);
        }
        if (returnType == Short.TYPE || returnType == Short.class) {
            return Short.valueOf(raw.length >= 2 ? (short) readInt(raw, 0, 2) : 0);
        }
        if (returnType == Integer.TYPE || returnType == Integer.class) {
            return Integer.valueOf(raw.length >= 4 ? readInt(raw, 0, 4) : 0);
        }
        if (returnType == Long.TYPE || returnType == Long.class) {
            return Long.valueOf(raw.length >= 8 ? readLong(raw, 0) : 0L);
        }
        if (returnType == Float.TYPE || returnType == Float.class) {
            return Float.valueOf(raw.length >= 4 ? Float.intBitsToFloat(readInt(raw, 0, 4)) : 0.0F);
        }
        if (returnType == Double.TYPE || returnType == Double.class) {
            return Double.valueOf(raw.length >= 8 ? Double.longBitsToDouble(readLong(raw, 0)) : 0.0D);
        }
        if (returnType == Character.TYPE || returnType == Character.class) {
            return Character.valueOf(raw.length > 0 ? (char) (raw[0] & 0xff) : '\0');
        }
        if (returnType == Number.class) {
            return Integer.valueOf(raw.length >= 4 ? readInt(raw, 0, 4) : 0);
        }
        return null;
    }

    private String encodeString(byte[] raw) {
        String encoding = cfgRespEncoding();
        if ("base64url".equals(encoding)) return encodeBase64UrlStr(raw);
        if ("hex".equals(encoding)) return encodeHexStr(raw);
        return encodeBase64Str(raw);
    }

    private static int readInt(byte[] data, int offset, int length) {
        int value = 0;
        for (int i = 0; i < length; i++) {
            value = (value << 8) | (data[offset + i] & 0xff);
        }
        return value;
    }

    private static long readLong(byte[] data, int offset) {
        long value = 0L;
        for (int i = 0; i < 8; i++) {
            value = (value << 8) | (data[offset + i] & 0xffL);
        }
        return value;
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
