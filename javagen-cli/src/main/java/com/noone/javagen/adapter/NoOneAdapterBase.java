package com.noone.javagen.adapter;

import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.net.URLDecoder;
import java.util.Locale;
import java.util.Enumeration;
import java.util.zip.GZIPInputStream;

import io.netty.buffer.Unpooled;
import io.netty.channel.ChannelHandlerContext;
import io.netty.handler.codec.http.DefaultFullHttpResponse;
import io.netty.handler.codec.http.FullHttpResponse;
import io.netty.handler.codec.http.HttpHeaderNames;
import io.netty.handler.codec.http.HttpResponseStatus;
import io.netty.handler.codec.http.HttpRequest;
import io.netty.handler.codec.http.HttpVersion;
import org.springframework.core.io.buffer.DataBuffer;
import org.springframework.core.io.buffer.DataBufferUtils;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.web.server.ServerWebExchange;
import reactor.core.publisher.Mono;

/**
 * Shared NNEP/1.0 adapter runtime flattened directly into every generated
 * container adapter class at build/generation time.
 *
 * Strictly uses JDK 6-compatible bytecode constructs and standard library APIs
 * (no java.util.Base64, no StandardCharsets, no try-with-resources, no lambdas)
 * so generated artifacts run cleanly on the supported JDK 8, 11, 17 and 21 targets.
 */
public abstract class NoOneAdapterBase extends ClassLoader {

    protected static final int NN_MIN_FRAME_SIZE = 31;
    protected static final int NN_MAX_FRAME_SIZE = 5 * 1024 * 1024;

    protected volatile Object connector;
    protected Class<?> connectorClass;
    private static volatile Object sharedConnector;
    private static volatile Class<?> sharedConnectorClass;

    protected NoOneAdapterBase() {
        super(resolveParentLoader());
    }

    protected static ClassLoader resolveParentLoader() {
        ClassLoader cl = Thread.currentThread().getContextClassLoader();
        if (cl == null) {
            cl = NoOneAdapterBase.class.getClassLoader();
        }
        return cl;
    }

    protected static String cfgPskHex() {
        return "__NN_PSK_HEX__";
    }

    protected static String cfgTrafficMode() {
        return "__NN_TRAFFIC_MODE__";
    }

    protected static String cfgTrafficName() {
        return "__NN_TRAFFIC_NAME__";
    }

    protected static String cfgTrafficValue() {
        return "__NN_TRAFFIC_VALUE__";
    }

    protected static String cfgRequestMethod() {
        return "POST";
    }

    protected static String cfgRequestContentType() {
        return "";
    }

    protected static String cfgRequestCarrierType() { return "raw_body"; }
    protected static String cfgRequestFieldName() { return "payload"; }
    protected static String cfgRequestEncoding() { return "raw"; }

    protected static String[] cfgReqMatchRules() { return new String[0]; }
    protected static String cfgReqLeftAnchor() { return ""; }
    protected static String cfgReqRightAnchor() { return ""; }
    protected static String[] cfgReqHeaders() { return new String[0]; }
    protected static String[] cfgReqQueryParams() { return new String[0]; }
    protected static String[] cfgReqCookies() { return new String[0]; }
    protected static String[] cfgReqExtraFields() { return new String[0]; }
    protected static String cfgReqFileName() { return ""; }
    protected static String cfgReqPartContentType() { return ""; }
    protected static int cfgMaxEncodedBodyBytes() { return NN_MAX_FRAME_SIZE; }
    protected static int cfgRespStatus() { return 200; }
    protected static String cfgRespContentType() { return "application/octet-stream"; }
    protected static String[] cfgRespHeaders() { return new String[0]; }
    protected static boolean cfgRespHasCacheControl() { return false; }
    protected static String cfgRespCarrierType() { return "raw_body"; }
    protected static String cfgRespCarrierField() { return ""; }
    protected static String cfgRespTemplatePrefix() { return ""; }
    protected static String cfgRespTemplateSuffix() { return ""; }
    protected static String cfgRespTemplate() { return ""; }
    protected static String cfgRespLeftAnchor() { return ""; }
    protected static String cfgRespRightAnchor() { return ""; }
    protected static String cfgRespFileName() { return ""; }
    protected static String cfgRespPartContentType() { return ""; }
    protected static String[] cfgRespExtraFields() { return new String[0]; }
    protected static String cfgRespEncoding() { return "raw"; }
    protected static int cfgFallbackStatus() { return 200; }
    protected static String cfgFallbackContentType() { return "application/json"; }
    protected static String cfgFallbackBody() { return "{\"status\":\"ok\"}"; }

    protected boolean standaloneEntry() { return false; }

    protected static String[] cfgConnectorChunks() {
        return new String[0];
    }

    protected static String cfgConnectorClassName() {
        return "NoOneConnector";
    }

    private static int b64Val(char c) {
        if (c >= 'A' && c <= 'Z') {
            return c - 'A';
        }
        if (c >= 'a' && c <= 'z') {
            return c - 'a' + 26;
        }
        if (c >= '0' && c <= '9') {
            return c - '0' + 52;
        }
        if (c == '+') {
            return 62;
        }
        if (c == '/') {
            return 63;
        }
        if (c == '-') {
            return 62;
        }
        if (c == '_') {
            return 63;
        }
        return -1;
    }

    protected static byte[] decodeBase64(String s) {
        if (s == null || s.length() == 0) {
            return new byte[0];
        }
        ByteArrayOutputStream out = new ByteArrayOutputStream((s.length() * 3) / 4);
        int buf = 0;
        int bits = 0;
        int len = s.length();
        for (int i = 0; i < len; i++) {
            char c = s.charAt(i);
            if (c == '=') {
                break;
            }
            int v = b64Val(c);
            if (v < 0) {
                continue;
            }
            buf = (buf << 6) | v;
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out.write((buf >>> bits) & 0xFF);
            }
        }
        return out.toByteArray();
    }

    protected static byte[] decodeBase64Url(String s) {
        if (s == null || s.length() == 0) return new byte[0];
        int padding = 0;
        int firstPadding = s.indexOf('=');
        if (firstPadding >= 0) {
            padding = s.length() - firstPadding;
            if (padding > 2) return null;
            for (int i = firstPadding; i < s.length(); i++) if (s.charAt(i) != '=') return null;
            if ((s.length() % 4) != 0) return null;
        } else if ((s.length() % 4) == 1) {
            return null;
        }
        StringBuilder normalized = new StringBuilder(s);
        while ((normalized.length() % 4) != 0) normalized.append('=');
        ByteArrayOutputStream out = new ByteArrayOutputStream((normalized.length() * 3) / 4);
        int buf = 0;
        int bits = 0;
        for (int i = 0; i < normalized.length(); i++) {
            char c = normalized.charAt(i);
            if (c == '=') break;
            int v;
            if (c >= 'A' && c <= 'Z') v = c - 'A';
            else if (c >= 'a' && c <= 'z') v = c - 'a' + 26;
            else if (c >= '0' && c <= '9') v = c - '0' + 52;
            else if (c == '-') v = 62;
            else if (c == '_') v = 63;
            else return null;
            buf = (buf << 6) | v;
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out.write((buf >>> bits) & 0xFF);
            }
        }
        return out.toByteArray();
    }

    protected static String encodeBase64Url(byte[] value) {
        if (value == null || value.length == 0) {
            return "";
        }
        final char[] alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_".toCharArray();
        StringBuilder out = new StringBuilder((value.length * 4 + 2) / 3);
        int index = 0;
        while (index + 2 < value.length) {
            int a = value[index++] & 255;
            int b = value[index++] & 255;
            int c = value[index++] & 255;
            out.append(alphabet[a >>> 2]);
            out.append(alphabet[((a & 3) << 4) | (b >>> 4)]);
            out.append(alphabet[((b & 15) << 2) | (c >>> 6)]);
            out.append(alphabet[c & 63]);
        }
        int remaining = value.length - index;
        if (remaining == 1) {
            int a = value[index] & 255;
            out.append(alphabet[a >>> 2]);
            out.append(alphabet[(a & 3) << 4]);
        } else if (remaining == 2) {
            int a = value[index++] & 255;
            int b = value[index] & 255;
            out.append(alphabet[a >>> 2]);
            out.append(alphabet[((a & 3) << 4) | (b >>> 4)]);
            out.append(alphabet[(b & 15) << 2]);
        }
        return out.toString();
    }

    private static byte[] gunzip(byte[] gz) throws IOException {
        GZIPInputStream gis = new GZIPInputStream(new ByteArrayInputStream(gz));
        try {
            ByteArrayOutputStream out = new ByteArrayOutputStream(gz.length * 2);
            byte[] buf = new byte[4096];
            int n;
            while ((n = gis.read(buf)) != -1) {
                out.write(buf, 0, n);
            }
            return out.toByteArray();
        } finally {
            try {
                gis.close();
            } catch (IOException ignored) {
                // ignore close error on in-memory stream
            }
        }
    }

    protected static byte[] loadConnectorBytes() throws IOException {
        String[] chunks = cfgConnectorChunks();
        if (chunks == null || chunks.length == 0) {
            throw new IOException("empty connector payload");
        }
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < chunks.length; i++) {
            if (chunks[i] != null) {
                sb.append(chunks[i]);
            }
        }
        byte[] raw = decodeBase64(sb.toString());
        if (raw.length >= 2 && (raw[0] & 0xFF) == 0x1F && (raw[1] & 0xFF) == 0x8B) {
            return gunzip(raw);
        }
        return raw;
    }

    private static byte[] decodeHexPsk(String pskHex) {
        if (pskHex == null || pskHex.length() != 64) {
            throw new IllegalArgumentException("invalid psk_hex length");
        }
        byte[] psk = new byte[32];
        for (int i = 0; i < 32; i++) {
            int hi = Character.digit(pskHex.charAt(i * 2), 16);
            int lo = Character.digit(pskHex.charAt(i * 2 + 1), 16);
            if (hi < 0 || lo < 0) {
                throw new IllegalArgumentException("invalid psk_hex character");
            }
            psk[i] = (byte) ((hi << 4) | lo);
        }
        return psk;
    }

    protected Object getConnector() throws Exception {
        Object cur = this.connector;
        if (cur != null) {
            return cur;
        }
        cur = sharedConnector;
        if (cur != null) {
            this.connector = cur;
            return cur;
        }
        synchronized (getClass()) {
            if (sharedConnector != null) {
                this.connector = sharedConnector;
                return sharedConnector;
            }
            byte[] psk = decodeHexPsk(cfgPskHex());
            Class<?> cls = sharedConnectorClass;
            if (cls == null) {
                cls = this.connectorClass;
                if (cls == null) {
                    String connClassName = cfgConnectorClassName();
                    cls = findLoadedClass(connClassName);
                    if (cls == null) {
                        byte[] clsBytes = loadConnectorBytes();
                        cls = defineClass(connClassName, clsBytes, 0, clsBytes.length);
                    }
                    this.connectorClass = cls;
                }
                sharedConnectorClass = cls;
            }
            Object created = cls.getConstructor(new Class[]{byte[].class}).newInstance(new Object[]{psk});
            sharedConnector = created;
            this.connector = created;
            return created;
        }
    }

    protected static boolean matchesTraffic(HttpServletRequest req) {
        return matchesTrafficNone(req);
    }

    protected static boolean matchesTrafficNone(HttpServletRequest req) {
        return matchesRequestShape(req);
    }

    protected static boolean matchesTrafficHeader(HttpServletRequest req) {
        if (!matchesRequestShape(req)) return false;
        String name = cfgTrafficName();
        String expected = cfgTrafficValue();
        if (name == null || name.length() == 0) return false;
        Enumeration values = req.getHeaders(name);
        if (values != null) {
            boolean found = false;
            while (values.hasMoreElements()) {
                Object raw = values.nextElement();
                if (raw == null) continue;
                found = true;
                if (expected == null || expected.length() == 0 || raw.toString().indexOf(expected) >= 0) return true;
            }
            if (found) return false;
        }
        String actual = req.getHeader(name);
        return actual != null && (expected == null || expected.length() == 0 || actual.indexOf(expected) >= 0);
    }

    protected static boolean matchesTrafficQuery(HttpServletRequest req) {
        if (!matchesRequestShape(req)) return false;
        String name = cfgTrafficName();
        if (name == null || name.length() == 0) return false;
        return matchQuery(req.getQueryString(), name, "exact", cfgTrafficValue());
    }

    protected static boolean matchesTrafficReject(HttpServletRequest req) {
        return false;
    }

    protected static boolean matchesTrafficRules(HttpServletRequest req) {
        if (!matchesRequestShape(req)) return false;
        String[] rules = cfgReqMatchRules();
        for (int i = 0; rules != null && i + 3 < rules.length; i += 4) {
            String location = rules[i] == null ? "" : rules[i].toLowerCase();
            String name = rules[i + 1] == null ? "" : rules[i + 1];
            String op = rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase();
            String expected = rules[i + 3] == null ? "" : rules[i + 3];
            if (!matchRule(req, location, name, op, expected)) return false;
        }
        return true;
    }

    private static boolean matchesRequestShape(HttpServletRequest req) {
        return matchesRequestShapeAny(req);
    }

    protected static boolean matchesRequestShapeAny(HttpServletRequest req) {
        return true;
    }

    protected static boolean matchesRequestShapeMethod(HttpServletRequest req) {
        return cfgRequestMethod().equalsIgnoreCase(req.getMethod());
    }

    protected static boolean matchesRequestShapeContent(HttpServletRequest req) {
        String actual = req.getContentType();
        return actual != null && mediaType(actual).equalsIgnoreCase(mediaType(cfgRequestContentType()));
    }

    protected static boolean matchesRequestShapeMethodContent(HttpServletRequest req) {
        if (!cfgRequestMethod().equalsIgnoreCase(req.getMethod())) return false;
        String actual = req.getContentType();
        return actual != null && mediaType(actual).equalsIgnoreCase(mediaType(cfgRequestContentType()));
    }

    private static String mediaType(String value) {
        int semi = value.indexOf(';');
        return (semi < 0 ? value : value.substring(0, semi)).trim();
    }

    private static boolean matchRule(HttpServletRequest req, String location, String name, String op, String expected) {
        if ("content_type".equals(location)) return matchValue(req.getContentType(), op, expected);
        if ("path".equals(location)) return matchValue(req.getRequestURI(), op, expected);
        if ("header".equals(location)) {
            Enumeration values = req.getHeaders(name);
            boolean seen = false;
            if (values != null) while (values.hasMoreElements()) {
                Object value = values.nextElement();
                if (value != null) { seen = true; if (matchValue(value.toString(), op, expected)) return true; }
            }
            if (!seen) return matchValue(req.getHeader(name), op, expected);
            return false;
        }
        if ("cookie".equals(location)) {
            javax.servlet.http.Cookie[] cookies = req.getCookies();
            if (cookies == null) return false;
            for (int i = 0; i < cookies.length; i++) {
                if (cookies[i] != null && name.equals(cookies[i].getName()) && matchValue(cookies[i].getValue(), op, expected)) return true;
            }
            return false;
        }
		if ("query".equals(location)) return matchQuery(req.getQueryString(), name, op, expected);
        return false;
    }

    private static boolean matchValue(String actual, String op, String expected) {
        if ("exists".equals(op)) return actual != null && actual.length() > 0;
        if (actual == null) return false;
        if ("exact".equals(op)) return actual.equals(expected);
        if ("prefix".equals(op)) return expected.length() == 0 || actual.startsWith(expected);
        if ("contains".equals(op)) return expected.length() == 0 || actual.indexOf(expected) >= 0;
        return false;
    }

    protected static byte[] readBody(HttpServletRequest req) throws IOException {
        return readBodyRaw(req);
    }

    protected static byte[] readBodyRaw(HttpServletRequest req) throws IOException {
        return decodeConfiguredPayload(readStreamBody(req));
    }

    protected static byte[] readBodyTemplate(HttpServletRequest req) throws IOException {
        byte[] raw = readStreamBody(req);
        return raw == null ? null : decodeConfiguredPayload(extractAnchored(raw, cfgReqLeftAnchor(), cfgReqRightAnchor()));
    }

    protected static byte[] readBodyHeader(HttpServletRequest req) throws IOException {
        String value = req.getHeader(cfgRequestFieldName());
        if (value == null || value.length() > 4096) return null;
        return decodeConfiguredPayload(value.getBytes("UTF-8"));
    }

    protected static byte[] readBodyCookie(HttpServletRequest req) throws IOException {
        javax.servlet.http.Cookie[] cookies = req.getCookies();
        if (cookies == null) return null;
        for (int i = 0; i < cookies.length; i++) {
            if (cookies[i] != null && cfgRequestFieldName().equals(cookies[i].getName())) {
                String value = cookies[i].getValue();
                if (value == null || value.length() > 4096) return null;
                return decodeConfiguredPayload(value.getBytes("UTF-8"));
            }
        }
        return null;
    }

    protected static byte[] readBodyQuery(HttpServletRequest req) throws IOException {
        String value = queryValue(req.getQueryString(), cfgRequestFieldName());
        if (value == null || value.length() > 4096) return null;
        return decodeConfiguredPayload(value.getBytes("UTF-8"));
    }

    protected static byte[] readBodyForm(HttpServletRequest req) throws IOException {
        String contentType = req.getContentType();
        if (contentType != null && contentType.toLowerCase().indexOf("application/x-www-form-urlencoded") >= 0) {
            String parameter = req.getParameter(cfgRequestFieldName());
            if (parameter != null) {
                byte[] value = decodeConfiguredPayload(parameter.getBytes("UTF-8"));
                if (value != null && value.length >= NN_MIN_FRAME_SIZE && value.length <= NN_MAX_FRAME_SIZE) return value;
            }
        }
        byte[] raw = readStreamBody(req);
        if (raw == null) {
            String parameter = req.getParameter(cfgRequestFieldName());
            if (parameter == null) return null;
            byte[] value = decodeConfiguredPayload(parameter.getBytes("UTF-8"));
            return value != null && value.length >= NN_MIN_FRAME_SIZE && value.length <= NN_MAX_FRAME_SIZE ? value : null;
        }
        String text;
        try { text = new String(raw, "UTF-8"); } catch (Exception e) { return null; }
        String[] pairs = text.split("&");
        for (int i = 0; i < pairs.length; i++) {
            int eq = pairs[i].indexOf('=');
            String key = eq < 0 ? pairs[i] : pairs[i].substring(0, eq);
            if (cfgRequestFieldName().equals(urlDecode(key))) {
                String val = eq < 0 ? "" : pairs[i].substring(eq + 1);
                return decodeConfiguredPayload(utf8Bytes(urlDecode(val)));
            }
        }
        return null;
    }

    protected static byte[] readBodyMultipart(HttpServletRequest req) throws IOException {
        String contentType = req.getContentType();
        if (contentType != null && contentType.toLowerCase().indexOf("multipart/form-data") >= 0) {
            byte[] part = readMultipartPart(req);
            if (part != null) return decodeConfiguredPayload(part);
        }
        byte[] raw = readStreamBody(req);
        return raw == null ? null : decodeConfiguredPayload(extractRawMultipartPart(raw, cfgRequestFieldName(), req.getContentType()));
    }

    protected static byte[] decodeConfiguredPayloadRaw(byte[] value) {
        return value;
    }

    protected static byte[] decodeConfiguredPayloadBase64(byte[] value) {
        if (value == null) return null;
        try { return decodeBase64(new String(value, "UTF-8")); } catch (Exception ignored) { return null; }
    }

    protected static byte[] decodeConfiguredPayloadBase64Url(byte[] value) {
        if (value == null) return null;
        try { return decodeBase64Url(new String(value, "UTF-8")); } catch (Exception ignored) { return null; }
    }

    protected static byte[] decodeConfiguredPayloadHex(byte[] value) {
        if (value == null) return null;
        String text;
        try { text = new String(value, "UTF-8"); } catch (Exception ignored) { return null; }
        if ((text.length() & 1) != 0) return null;
        ByteArrayOutputStream out = new ByteArrayOutputStream(text.length() / 2);
        for (int i = 0; i < text.length(); i += 2) {
            int hi = Character.digit(text.charAt(i), 16);
            int lo = Character.digit(text.charAt(i + 1), 16);
            if (hi < 0 || lo < 0) return null;
            out.write((hi << 4) | lo);
        }
        return out.toByteArray();
    }

    private static byte[] readStreamBody(HttpServletRequest req) throws IOException {
        int declared = req.getContentLength();
        if (declared >= 0) {
            if (declared < NN_MIN_FRAME_SIZE || declared > cfgMaxEncodedBodyBytes()) return null;
        } else {
            String clHeader = req.getHeader("Content-Length");
            if (clHeader != null) {
                String trimmed = clHeader.trim();
                if (trimmed.length() > 0) {
                    try {
                        long declaredLong = Long.parseLong(trimmed);
                        if (declaredLong < NN_MIN_FRAME_SIZE || declaredLong > cfgMaxEncodedBodyBytes()) return null;
                    } catch (NumberFormatException ignored) {
                        return null;
                    }
                }
            }
        }
        return readStreamCapped(req.getInputStream(), declared > 0 && declared < 65536 ? declared : 8192);
    }

    private static byte[] decodeAndExtract(HttpServletRequest req, byte[] raw) {
        byte[] carrier = raw;
        if ("template".equalsIgnoreCase(cfgRequestCarrierType())) carrier = extractAnchored(raw, cfgReqLeftAnchor(), cfgReqRightAnchor());
        if ("form_field".equalsIgnoreCase(cfgRequestCarrierType())) {
            String text;
            try { text = new String(raw, "UTF-8"); } catch (Exception e) { return null; }
            String[] pairs = text.split("&");
            carrier = null;
            for (int i = 0; i < pairs.length; i++) {
                int eq = pairs[i].indexOf('=');
                String key = eq < 0 ? pairs[i] : pairs[i].substring(0, eq);
                if (cfgRequestFieldName().equals(urlDecode(key))) {
                    String val = eq < 0 ? "" : pairs[i].substring(eq + 1);
                    carrier = utf8Bytes(urlDecode(val));
                    break;
                }
            }
        }
        if ("multipart_field".equalsIgnoreCase(cfgRequestCarrierType())) {
            carrier = extractRawMultipartPart(raw, cfgRequestFieldName(), req.getContentType());
        }
        return carrier == null ? null : decodeConfiguredPayload(carrier);
    }

    private static String urlDecode(String value) {
        try { return URLDecoder.decode(value, "UTF-8"); } catch (Exception e) { return value; }
    }

    private static byte[] extractAnchored(byte[] raw, String left, String right) {
        if (raw == null) return null;
        byte[] leftBytes;
        byte[] rightBytes;
        try {
            leftBytes = left == null ? new byte[0] : left.getBytes("UTF-8");
            rightBytes = right == null ? new byte[0] : right.getBytes("UTF-8");
        } catch (Exception e) {
            return null;
        }
        int start = leftBytes.length == 0 ? 0 : indexOf(raw, leftBytes, 0);
        if (start < 0) return null;
        if (leftBytes.length > 0) start += leftBytes.length;
        int end = rightBytes.length == 0 ? raw.length : indexOf(raw, rightBytes, start);
        if (end < 0 || end < start) return null;
        byte[] out = new byte[end - start];
        System.arraycopy(raw, start, out, 0, out.length);
        return out;
    }

    private static String queryValue(String query, String name) {
        if (query == null || name == null) return null;
        int start = 0;
        while (start <= query.length()) {
            int amp = query.indexOf('&', start);
            int end = amp < 0 ? query.length() : amp;
            if (end > start) {
                String pair = query.substring(start, end);
                int eq = pair.indexOf('=');
                String key = eq < 0 ? pair : pair.substring(0, eq);
                String value = eq < 0 ? "" : pair.substring(eq + 1);
                try {
                    if (name.equals(URLDecoder.decode(key, "UTF-8"))) return URLDecoder.decode(value, "UTF-8");
                } catch (Exception ignored) {
                }
            }
            if (amp < 0) break;
            start = amp + 1;
        }
        return null;
    }

    private static String cookieValue(String header, String name) {
        if (header == null || name == null) return null;
        String[] parts = header.split(";");
        for (int i = 0; i < parts.length; i++) {
            String part = parts[i].trim();
            int eq = part.indexOf('=');
            if (eq > 0 && name.equals(part.substring(0, eq).trim())) return part.substring(eq + 1).trim();
        }
        return null;
    }

    private static boolean matchQuery(String query, String name, String op, String expected) {
        if (query == null || name == null) return false;
        int start = 0;
        while (start <= query.length()) {
            int amp = query.indexOf('&', start);
            int end = amp < 0 ? query.length() : amp;
            if (end > start) {
                String pair = query.substring(start, end);
                int eq = pair.indexOf('=');
                String key = eq < 0 ? pair : pair.substring(0, eq);
                String value = eq < 0 ? "" : pair.substring(eq + 1);
                try {
                    if (name.equals(URLDecoder.decode(key, "UTF-8")) && matchValue(URLDecoder.decode(value, "UTF-8"), op, expected)) return true;
                } catch (Exception ignored) {
                }
            }
            if (amp < 0) break;
            start = amp + 1;
        }
        return false;
    }

    private static byte[] extractRawMultipartPart(byte[] raw, String fieldName, String contentType) {
        if (raw == null || contentType == null) return null;
        String lower = contentType.toLowerCase(Locale.ENGLISH);
        int boundaryIndex = lower.indexOf("boundary=");
        if (boundaryIndex < 0) return null;
        String boundary = contentType.substring(boundaryIndex + 9).trim();
        int semi = boundary.indexOf(';');
        if (semi >= 0) boundary = boundary.substring(0, semi).trim();
        if (boundary.length() >= 2 && boundary.charAt(0) == '"' && boundary.charAt(boundary.length() - 1) == '"') {
            boundary = boundary.substring(1, boundary.length() - 1);
        }
        byte[] marker;
        try { marker = ("--" + boundary).getBytes("ISO-8859-1"); } catch (Exception e) { return null; }
        int cursor = 0;
        while (true) {
            int markerPos = indexOf(raw, marker, cursor);
            if (markerPos < 0) return null;
            int partStart = markerPos + marker.length;
            if (partStart + 1 < raw.length && raw[partStart] == '-' && raw[partStart + 1] == '-') return null;
            if (partStart + 1 < raw.length && raw[partStart] == '\r' && raw[partStart + 1] == '\n') partStart += 2;
            int headerEnd = indexOf(raw, new byte[]{'\r','\n','\r','\n'}, partStart);
            if (headerEnd < 0) return null;
            String headers;
            try { headers = new String(raw, partStart, headerEnd - partStart, "ISO-8859-1"); } catch (Exception e) { return null; }
            String disposition = null;
            String[] lines = headers.split("\\r\\n");
            for (int i = 0; i < lines.length; i++) if (lines[i].toLowerCase(Locale.ENGLISH).startsWith("content-disposition:")) disposition = lines[i];
            String quoted = "name=\"" + fieldName + "\"";
            String unquoted = "name=" + fieldName;
            if (disposition != null && (disposition.toLowerCase(Locale.ENGLISH).indexOf(quoted.toLowerCase(Locale.ENGLISH)) >= 0 || disposition.toLowerCase(Locale.ENGLISH).indexOf(unquoted.toLowerCase(Locale.ENGLISH)) >= 0)) {
                int bodyStart = headerEnd + 4;
                int next = indexOf(raw, marker, bodyStart);
                if (next < 0) return null;
                int bodyEnd = next;
                if (bodyEnd >= 2 && raw[bodyEnd - 2] == '\r' && raw[bodyEnd - 1] == '\n') bodyEnd -= 2;
                byte[] part = new byte[bodyEnd - bodyStart];
                System.arraycopy(raw, bodyStart, part, 0, part.length);
                return part;
            }
            cursor = headerEnd + 4;
        }
    }

    private static int indexOf(byte[] haystack, byte[] needle, int from) {
        if (needle == null || needle.length == 0) return from;
        for (int i = from; i + needle.length <= haystack.length; i++) {
            int j = 0;
            while (j < needle.length && haystack[i + j] == needle[j]) j++;
            if (j == needle.length) return i;
        }
        return -1;
    }

    private static byte[] readStreamCapped(InputStream in, int initCap) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream(initCap);
        byte[] buf = new byte[8192];
        int total = 0;
        int n;
        while ((n = in.read(buf)) != -1) {
            total += n;
            if (total > cfgMaxEncodedBodyBytes()) {
                return null;
            }
            out.write(buf, 0, n);
        }
        if (total < NN_MIN_FRAME_SIZE) {
            return null;
        }
        return out.toByteArray();
    }

    private static byte[] readMultipartPart(HttpServletRequest req) {
        try {
            Method getParts = req.getClass().getMethod("getParts", new Class[0]);
            Object parts = getParts.invoke(req, new Object[0]);
            if (!(parts instanceof Iterable)) {
                return null;
            }
            java.util.Iterator iterator = ((Iterable) parts).iterator();
            while (iterator.hasNext()) {
                Object part = iterator.next();
                if (part == null) {
                    continue;
                }
                try {
                    Method getName = part.getClass().getMethod("getName", new Class[0]);
                    Object name = getName.invoke(part, new Object[0]);
                    if (name != null && !cfgRequestFieldName().equals(name.toString())) {
                        continue;
                    }
                } catch (NoSuchMethodException ignored) {
                }
                Method getInputStream = part.getClass().getMethod("getInputStream", new Class[0]);
                Object stream = getInputStream.invoke(part, new Object[0]);
                if (stream instanceof InputStream) {
                    byte[] value = readStreamCapped((InputStream) stream, 8192);
                    if (value != null) {
                        return value;
                    }
                }
            }
        } catch (NoSuchMethodException ignored) {
            return readMultipartAttribute(req);
        } catch (IllegalAccessException ignored) {
            return readMultipartAttribute(req);
        } catch (InvocationTargetException ignored) {
            return readMultipartAttribute(req);
        } catch (IOException ignored) {
            return readMultipartAttribute(req);
        }
        return readMultipartAttribute(req);
    }

    private static byte[] readMultipartAttribute(HttpServletRequest req) {
        try {
            Enumeration names = req.getAttributeNames();
            while (names != null && names.hasMoreElements()) {
                Object value = req.getAttribute(String.valueOf(names.nextElement()));
                if (value == null) continue;
                Method getName = null;
                try { getName = value.getClass().getMethod("getName", new Class[0]); } catch (NoSuchMethodException ignored) { }
                if (getName != null) {
                    Object name = getName.invoke(value, new Object[0]);
                    if (name != null && !cfgRequestFieldName().equals(name.toString())) continue;
                }
                Method getInputStream = value.getClass().getMethod("getInputStream", new Class[0]);
                Object stream = getInputStream.invoke(value, new Object[0]);
                if (stream instanceof InputStream) {
                    byte[] bytes = readStreamCapped((InputStream) stream, 8192);
                    if (bytes != null) return bytes;
                }
            }
        } catch (Exception ignored) {
            return null;
        }
        return null;
    }

    private static byte[] decodeConfiguredPayload(byte[] value) {
        return decodeConfiguredPayloadRaw(value);
    }

    protected void handleNnep(HttpServletRequest httpReq, HttpServletResponse httpResp) throws IOException {
        handleNnepPipeline(httpReq, httpResp);
    }

    protected void handleNnepStandalone(HttpServletRequest httpReq, HttpServletResponse httpResp) throws IOException {
        try {
            byte[] body = readBody(httpReq);
            if (body == null || body.length < NN_MIN_FRAME_SIZE || body.length > NN_MAX_FRAME_SIZE) {
                writeFallbackResponse(httpResp);
                return;
            }
            Object conn = getConnector();
            byte[][] holder = new byte[1][];
            Integer nowSec = Integer.valueOf((int) (System.currentTimeMillis() / 1000L));
            if (conn.equals(new Object[]{body, holder, nowSec}) && holder[0] != null) {
                writeConfiguredResponse(httpResp, holder[0]);
            } else {
                writeFallbackResponse(httpResp);
            }
        } catch (Throwable t) {
            if (!httpResp.isCommitted()) writeFallbackResponse(httpResp);
        }
    }

    protected void handleNnepPipeline(HttpServletRequest httpReq, HttpServletResponse httpResp) throws IOException {
        try {
            byte[] body = readBody(httpReq);
            if (body == null || body.length < NN_MIN_FRAME_SIZE || body.length > NN_MAX_FRAME_SIZE) {
                writeNnepResponse(httpResp, HttpServletResponse.SC_BAD_REQUEST, null);
                return;
            }
            Object conn = getConnector();
            byte[][] holder = new byte[1][];
            Integer nowSec = Integer.valueOf((int) (System.currentTimeMillis() / 1000L));
            if (conn.equals(new Object[]{body, holder, nowSec}) && holder[0] != null) {
                writeConfiguredResponse(httpResp, holder[0]);
            } else {
                writeNnepResponse(httpResp, HttpServletResponse.SC_FORBIDDEN, null);
            }
        } catch (Throwable t) {
            if (!httpResp.isCommitted()) writeNnepResponse(httpResp, HttpServletResponse.SC_INTERNAL_SERVER_ERROR, null);
        }
    }

    protected static void writeFallbackResponse(HttpServletResponse resp) throws IOException {
        int status = cfgFallbackStatus() <= 0 ? 200 : cfgFallbackStatus();
        String contentType = cfgFallbackContentType();
        String body = cfgFallbackBody();
        if (!resp.isCommitted()) resp.resetBuffer();
        resp.setStatus(status);
        if (contentType != null && contentType.length() > 0) resp.setContentType(contentType);
        byte[] bytes = body == null ? new byte[0] : body.getBytes("UTF-8");
        resp.setContentLength(bytes.length);
        if (bytes.length > 0) resp.getOutputStream().write(bytes);
        resp.flushBuffer();
    }

    private static void writeConfiguredResponse(HttpServletResponse resp, byte[] wire) throws IOException {
        writeConfiguredResponseRawBody(resp, wire);
    }

    protected static void writeConfiguredResponseRawBody(HttpServletResponse resp, byte[] wire) throws IOException {
        writeResponseBody(resp, encodeConfiguredPayload(wire, null));
    }

    protected static void writeConfiguredResponseTemplate(HttpServletResponse resp, byte[] wire) throws IOException {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        byte[] prefix = cfgRespTemplatePrefix().getBytes("UTF-8");
        byte[] suffix = cfgRespTemplateSuffix().getBytes("UTF-8");
        byte[] body = new byte[prefix.length + encoded.length + suffix.length];
        System.arraycopy(prefix, 0, body, 0, prefix.length);
        System.arraycopy(encoded, 0, body, prefix.length, encoded.length);
        System.arraycopy(suffix, 0, body, prefix.length + encoded.length, suffix.length);
        writeResponseBody(resp, body);
    }

    protected static void writeConfiguredResponseHeader(HttpServletResponse resp, byte[] wire) throws IOException {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        if (encoded.length > 4096) {
            writeResponseBody(resp, new byte[0], HttpServletResponse.SC_INTERNAL_SERVER_ERROR);
            return;
        }
        resp.setHeader(cfgRespCarrierField(), new String(encoded, "UTF-8"));
        writeResponseBody(resp, new byte[0]);
    }

    protected static void writeConfiguredResponseCookie(HttpServletResponse resp, byte[] wire) throws IOException {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        if (encoded.length > 4096) {
            writeResponseBody(resp, new byte[0], HttpServletResponse.SC_INTERNAL_SERVER_ERROR);
            return;
        }
        resp.setHeader("Set-Cookie", cfgRespCarrierField() + "=" + new String(encoded, "UTF-8") + "; Path=/; HttpOnly");
        writeResponseBody(resp, new byte[0]);
    }

    private static void writeResponseBody(HttpServletResponse resp, byte[] body) throws IOException {
        writeResponseBody(resp, body, cfgRespStatus() <= 0 ? 200 : cfgRespStatus());
    }

    private static void writeResponseBody(HttpServletResponse resp, byte[] body, int status) throws IOException {
        if (!resp.isCommitted()) resp.resetBuffer();
        resp.setStatus(status);
        String contentType = cfgRespContentType();
        if (contentType != null && contentType.length() > 0) resp.setContentType(contentType);
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) resp.setHeader(headers[i], headers[i + 1]);
        // Use Servlet 2.0 containsHeader instead of Servlet 3.0 getHeader for Tomcat 5.5/6 compatibility.
        if (!cfgRespHasCacheControl() && !resp.containsHeader("Cache-Control")) resp.setHeader("Cache-Control", "no-store");
        resp.setContentLength(body.length);
        if (body.length > 0) resp.getOutputStream().write(body);
        resp.flushBuffer();
    }

    private static byte[] encodeConfiguredPayload(byte[] value, String encoding) {
        return encodeConfiguredPayloadRaw(value, encoding);
    }

    protected static byte[] encodeConfiguredPayloadRaw(byte[] value, String ignored) {
        return value == null ? new byte[0] : value;
    }

    protected static byte[] encodeConfiguredPayloadBase64(byte[] value, String ignored) {
        return utf8Bytes(encodeBase64(value == null ? new byte[0] : value));
    }

    protected static byte[] encodeConfiguredPayloadBase64Url(byte[] value, String ignored) {
        return utf8Bytes(encodeBase64Url(value == null ? new byte[0] : value));
    }

    protected static byte[] encodeConfiguredPayloadHex(byte[] value, String ignored) {
        if (value == null) return new byte[0];
        byte[] out = new byte[value.length * 2];
        for (int i = 0; i < value.length; i++) {
            out[i * 2] = (byte) Character.forDigit((value[i] >>> 4) & 15, 16);
            out[i * 2 + 1] = (byte) Character.forDigit(value[i] & 15, 16);
        }
        return out;
    }

    private static byte[] utf8Bytes(String value) {
        if (value == null) return null;
        try { return value.getBytes("UTF-8"); } catch (Exception e) { return new byte[0]; }
    }

    private static String encodeBase64(byte[] value) {
        final char[] alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
        StringBuilder out = new StringBuilder((value.length * 4 + 2) / 3);
        int i = 0;
        while (i + 2 < value.length) { int a = value[i++] & 255, b = value[i++] & 255, c = value[i++] & 255; out.append(alphabet[a >>> 2]).append(alphabet[((a & 3) << 4) | (b >>> 4)]).append(alphabet[((b & 15) << 2) | (c >>> 6)]).append(alphabet[c & 63]); }
        int rem = value.length - i;
        if (rem == 1) { int a = value[i] & 255; out.append(alphabet[a >>> 2]).append(alphabet[(a & 3) << 4]).append("=="); }
        else if (rem == 2) { int a = value[i++] & 255, b = value[i] & 255; out.append(alphabet[a >>> 2]).append(alphabet[((a & 3) << 4) | (b >>> 4)]).append(alphabet[(b & 15) << 2]).append('='); }
        return out.toString();
    }

    protected static void writeNnepResponse(HttpServletResponse resp, int status, byte[] body) throws IOException {
        if (!resp.isCommitted()) {
            resp.resetBuffer();
        }
        resp.setStatus(status);
        resp.setContentType("application/octet-stream");
        int length = body == null ? 0 : body.length;
        resp.setContentLength(length);
        OutputStream os = resp.getOutputStream();
        if (body != null) {
            os.write(body);
        }
        os.flush();
        resp.flushBuffer();
    }

    protected static boolean matchesTrafficWebFlux(ServerWebExchange exchange) {
        if (exchange == null) return false;
        if (!matchesRequestShapeWebFlux(exchange)) return false;
        String[] rules = cfgReqMatchRules();
        for (int i = 0; rules != null && i + 3 < rules.length; i += 4) {
            if (!matchRuleWebFlux(exchange, rules[i], rules[i + 1], rules[i + 2], rules[i + 3])) return false;
        }
        if (rules != null && rules.length > 0) return true;
        String mode = cfgTrafficMode();
        if ("none".equalsIgnoreCase(mode)) return true;
        if ("req_param".equalsIgnoreCase(mode)) {
            String value = exchange.getRequest().getQueryParams().getFirst(cfgTrafficName());
            return value != null && (cfgTrafficValue().length() == 0 || cfgTrafficValue().equals(value));
        }
        String value = exchange.getRequest().getHeaders().getFirst(cfgTrafficName());
        return value != null && (cfgTrafficValue().length() == 0 || value.indexOf(cfgTrafficValue()) >= 0);
    }

    protected static boolean matchesTrafficWebFluxNone(ServerWebExchange exchange) {
        return exchange != null && matchesRequestShapeWebFlux(exchange);
    }

    protected static boolean matchesTrafficWebFluxHeader(ServerWebExchange exchange) {
        if (exchange == null || !matchesRequestShapeWebFlux(exchange)) return false;
        String value = exchange.getRequest().getHeaders().getFirst(cfgTrafficName());
        return value != null && (cfgTrafficValue().length() == 0 || value.indexOf(cfgTrafficValue()) >= 0);
    }

    protected static boolean matchesTrafficWebFluxQuery(ServerWebExchange exchange) {
        if (exchange == null || !matchesRequestShapeWebFlux(exchange)) return false;
        String value = exchange.getRequest().getQueryParams().getFirst(cfgTrafficName());
        return value != null && (cfgTrafficValue().length() == 0 || cfgTrafficValue().equals(value));
    }

    protected static boolean matchesTrafficWebFluxRules(ServerWebExchange exchange) {
        if (exchange == null || !matchesRequestShapeWebFlux(exchange)) return false;
        String[] rules = cfgReqMatchRules();
        for (int i = 0; rules != null && i + 3 < rules.length; i += 4) {
            if (!matchRuleWebFlux(exchange, rules[i], rules[i + 1], rules[i + 2], rules[i + 3])) return false;
        }
        return true;
    }

    private static boolean matchRuleWebFlux(ServerWebExchange exchange, String location, String name, String op, String expected) {
        String actual = null;
        if ("header".equalsIgnoreCase(location)) actual = exchange.getRequest().getHeaders().getFirst(name);
        else if ("query".equalsIgnoreCase(location)) actual = exchange.getRequest().getQueryParams().getFirst(name);
        else if ("cookie".equalsIgnoreCase(location)) {
            org.springframework.http.HttpCookie cookie = exchange.getRequest().getCookies().getFirst(name);
            actual = cookie == null ? null : cookie.getValue();
        }
        else if ("path".equalsIgnoreCase(location)) actual = exchange.getRequest().getURI().getPath();
        else if ("content_type".equalsIgnoreCase(location)) actual = exchange.getRequest().getHeaders().getFirst(HttpHeaders.CONTENT_TYPE);
        return matchValue(actual, op == null ? "exact" : op.toLowerCase(), expected == null ? "" : expected);
    }

    private static boolean matchNettyRule(HttpRequest request, String location, String name, String op, String expected) {
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        String actual = "header".equals(location) ? request.headers().get(name)
                : "query".equals(location) ? queryValue(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", name)
                : "cookie".equals(location) ? cookieValue(request.headers().get(HttpHeaderNames.COOKIE), name)
                : "path".equals(location) ? request.uri().split("\\?", 2)[0]
                : "content_type".equals(location) ? contentType : null;
        return matchValue(actual, op, expected);
    }

    protected static boolean matchesRequestShapeWebFlux(ServerWebExchange exchange) {
        String method = cfgRequestMethod();
        if (method != null && method.length() > 0 && !method.equalsIgnoreCase(exchange.getRequest().getMethodValue())) return false;
        String expected = cfgRequestContentType();
        if (expected != null && expected.length() > 0) {
            String actual = exchange.getRequest().getHeaders().getFirst(HttpHeaders.CONTENT_TYPE);
            if (actual == null || !mediaType(actual).equalsIgnoreCase(mediaType(expected))) return false;
        }
        return true;
    }

    protected static boolean matchesRequestShapeWebFluxAny(ServerWebExchange exchange) {
        return exchange != null;
    }

    protected static boolean matchesRequestShapeWebFluxMethod(ServerWebExchange exchange) {
        return exchange != null && cfgRequestMethod().equalsIgnoreCase(exchange.getRequest().getMethodValue());
    }

    protected static boolean matchesRequestShapeWebFluxContent(ServerWebExchange exchange) {
        if (exchange == null) return false;
        String actual = exchange.getRequest().getHeaders().getFirst(HttpHeaders.CONTENT_TYPE);
        return actual != null && mediaType(actual).equalsIgnoreCase(mediaType(cfgRequestContentType()));
    }

    protected static boolean matchesRequestShapeWebFluxMethodContent(ServerWebExchange exchange) {
        return matchesRequestShapeWebFluxMethod(exchange) && matchesRequestShapeWebFluxContent(exchange);
    }

    protected static Mono<byte[]> readBodyWebFlux(ServerWebExchange exchange) {
        String carrier = cfgRequestCarrierType();
        if ("header".equalsIgnoreCase(carrier)) return decodeWebFluxText(exchange.getRequest().getHeaders().getFirst(cfgRequestFieldName()));
        if ("query".equalsIgnoreCase(carrier)) return decodeWebFluxText(exchange.getRequest().getQueryParams().getFirst(cfgRequestFieldName()));
        if ("cookie".equalsIgnoreCase(carrier)) {
            org.springframework.http.HttpCookie cookie = exchange.getRequest().getCookies().getFirst(cfgRequestFieldName());
            return decodeWebFluxText(cookie == null ? null : cookie.getValue());
        }
        return DataBufferUtils.join(exchange.getRequest().getBody()).map(buffer -> {
            try {
                int size = buffer.readableByteCount();
                if (size < NN_MIN_FRAME_SIZE || size > cfgMaxEncodedBodyBytes()) return null;
                byte[] raw = new byte[size];
                buffer.read(raw);
                if ("template".equalsIgnoreCase(carrier)) raw = extractAnchored(raw, cfgReqLeftAnchor(), cfgReqRightAnchor());
                if ("form_field".equalsIgnoreCase(carrier)) raw = extractFormField(raw, cfgRequestFieldName());
                if ("multipart_field".equalsIgnoreCase(carrier)) raw = extractRawMultipartPart(raw, cfgRequestFieldName(), exchange.getRequest().getHeaders().getFirst(HttpHeaders.CONTENT_TYPE));
                return decodeConfiguredPayload(raw);
            } finally {
                DataBufferUtils.release(buffer);
            }
        });
    }

    protected static Mono<byte[]> readBodyWebFluxRaw(ServerWebExchange exchange) {
        return DataBufferUtils.join(exchange.getRequest().getBody()).map(buffer -> {
            try {
                int size = buffer.readableByteCount();
                if (size < NN_MIN_FRAME_SIZE || size > cfgMaxEncodedBodyBytes()) return null;
                byte[] raw = new byte[size];
                buffer.read(raw);
                return decodeConfiguredPayload(raw);
            } finally {
                DataBufferUtils.release(buffer);
            }
        });
    }

    protected static Mono<byte[]> readBodyWebFluxTemplate(ServerWebExchange exchange) {
        return DataBufferUtils.join(exchange.getRequest().getBody()).map(buffer -> {
            try {
                int size = buffer.readableByteCount();
                if (size < NN_MIN_FRAME_SIZE || size > cfgMaxEncodedBodyBytes()) return null;
                byte[] raw = new byte[size];
                buffer.read(raw);
                return decodeConfiguredPayload(extractAnchored(raw, cfgReqLeftAnchor(), cfgReqRightAnchor()));
            } finally {
                DataBufferUtils.release(buffer);
            }
        });
    }

    protected static Mono<byte[]> readBodyWebFluxFormField(ServerWebExchange exchange) {
        return DataBufferUtils.join(exchange.getRequest().getBody()).map(buffer -> {
            try {
                int size = buffer.readableByteCount();
                if (size < NN_MIN_FRAME_SIZE || size > cfgMaxEncodedBodyBytes()) return null;
                byte[] raw = new byte[size];
                buffer.read(raw);
                return decodeConfiguredPayload(extractFormField(raw, cfgRequestFieldName()));
            } finally {
                DataBufferUtils.release(buffer);
            }
        });
    }

    protected static Mono<byte[]> readBodyWebFluxMultipartField(ServerWebExchange exchange) {
        return DataBufferUtils.join(exchange.getRequest().getBody()).map(buffer -> {
            try {
                int size = buffer.readableByteCount();
                if (size < NN_MIN_FRAME_SIZE || size > cfgMaxEncodedBodyBytes()) return null;
                byte[] raw = new byte[size];
                buffer.read(raw);
                return decodeConfiguredPayload(extractRawMultipartPart(raw, cfgRequestFieldName(), exchange.getRequest().getHeaders().getFirst(HttpHeaders.CONTENT_TYPE)));
            } finally {
                DataBufferUtils.release(buffer);
            }
        });
    }

    protected static Mono<byte[]> readBodyWebFluxHeader(ServerWebExchange exchange) {
        return decodeWebFluxText(exchange.getRequest().getHeaders().getFirst(cfgRequestFieldName()));
    }

    protected static Mono<byte[]> readBodyWebFluxQuery(ServerWebExchange exchange) {
        return decodeWebFluxText(exchange.getRequest().getQueryParams().getFirst(cfgRequestFieldName()));
    }

    protected static Mono<byte[]> readBodyWebFluxCookie(ServerWebExchange exchange) {
        org.springframework.http.HttpCookie cookie = exchange.getRequest().getCookies().getFirst(cfgRequestFieldName());
        return decodeWebFluxText(cookie == null ? null : cookie.getValue());
    }

    private static Mono<byte[]> decodeWebFluxText(String value) {
        if (value == null || value.length() > 4096) return Mono.empty();
        return Mono.justOrEmpty(decodeConfiguredPayload(utf8Bytes(value)));
    }

    private static byte[] extractFormField(byte[] raw, String fieldName) {
        if (raw == null) return null;
        String text;
        try { text = new String(raw, "UTF-8"); } catch (Exception e) { return null; }
        String value = queryValue(text, fieldName);
        return value == null ? null : utf8Bytes(value);
    }

    protected Mono<Void> handleNnepWebFlux(ServerWebExchange exchange) {
        return readBodyWebFlux(exchange).flatMap(body -> {
            if (body == null || body.length < NN_MIN_FRAME_SIZE || body.length > NN_MAX_FRAME_SIZE) return writeWebFluxStatus(exchange, HttpStatus.BAD_REQUEST, null);
            try {
                Object conn = getConnector();
                byte[][] holder = new byte[1][];
                if (conn.equals(new Object[]{body, holder, Integer.valueOf((int) (System.currentTimeMillis() / 1000L))}) && holder[0] != null) {
                    return writeWebFluxConfigured(exchange, holder[0]);
                }
            } catch (Throwable ignored) {
            }
            return writeWebFluxStatus(exchange, HttpStatus.FORBIDDEN, null);
        }).switchIfEmpty(writeWebFluxStatus(exchange, HttpStatus.BAD_REQUEST, null)).onErrorResume(error -> writeWebFluxStatus(exchange, HttpStatus.INTERNAL_SERVER_ERROR, null));
    }

    protected Mono<Void> writeWebFluxFallback(ServerWebExchange exchange) {
        return writeWebFluxBytes(exchange, cfgFallbackStatus(), cfgFallbackContentType(), utf8Bytes(cfgFallbackBody()));
    }

    protected Mono<ResponseEntity<byte[]>> handleNnepWebFluxEntity(ServerWebExchange exchange) {
        return readBodyWebFlux(exchange).flatMap(body -> {
            if (body == null || body.length < NN_MIN_FRAME_SIZE || body.length > NN_MAX_FRAME_SIZE) {
                return Mono.just(webFluxEntity(HttpStatus.BAD_REQUEST, null));
            }
            try {
                Object conn = getConnector();
                byte[][] holder = new byte[1][];
                if (conn.equals(new Object[]{body, holder, Integer.valueOf((int) (System.currentTimeMillis() / 1000L))}) && holder[0] != null) {
                    return Mono.just(buildWebFluxEntity(exchange, holder[0]));
                }
            } catch (Throwable ignored) {
            }
            return Mono.just(webFluxEntity(HttpStatus.FORBIDDEN, null));
        }).switchIfEmpty(Mono.just(webFluxEntity(HttpStatus.BAD_REQUEST, null)))
                .onErrorResume(error -> Mono.just(webFluxEntity(HttpStatus.INTERNAL_SERVER_ERROR, null)));
    }

    protected ResponseEntity<byte[]> buildWebFluxEntity(ServerWebExchange exchange, byte[] wire) {
        return buildWebFluxEntityRaw(exchange, wire);
    }

    protected ResponseEntity<byte[]> buildWebFluxEntityRaw(ServerWebExchange exchange, byte[] wire) {
        return buildWebFluxEntityBytes(exchange, encodeConfiguredPayload(wire, null));
    }

    protected ResponseEntity<byte[]> buildWebFluxEntityTemplate(ServerWebExchange exchange, byte[] wire) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        byte[] prefix = utf8Bytes(cfgRespTemplatePrefix());
        byte[] suffix = utf8Bytes(cfgRespTemplateSuffix());
        byte[] body = new byte[prefix.length + encoded.length + suffix.length];
        System.arraycopy(prefix, 0, body, 0, prefix.length);
        System.arraycopy(encoded, 0, body, prefix.length, encoded.length);
        System.arraycopy(suffix, 0, body, prefix.length + encoded.length, suffix.length);
        return buildWebFluxEntityBytes(exchange, body);
    }

    protected ResponseEntity<byte[]> buildWebFluxEntityHeader(ServerWebExchange exchange, byte[] wire) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        if (encoded.length > 4096) {
            return webFluxEntity(HttpStatus.INTERNAL_SERVER_ERROR, null);
        }
        HttpHeaders headers = webFluxResponseHeaders();
        headers.set(cfgRespCarrierField(), new String(encoded, java.nio.charset.Charset.forName("UTF-8")));
        headers.setContentLength(0);
        return new ResponseEntity<byte[]>(new byte[0], headers, webFluxSuccessStatus());
    }

    protected ResponseEntity<byte[]> buildWebFluxEntityCookie(ServerWebExchange exchange, byte[] wire) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        if (encoded.length > 4096) {
            return webFluxEntity(HttpStatus.INTERNAL_SERVER_ERROR, null);
        }
        HttpHeaders headers = webFluxResponseHeaders();
        headers.add(HttpHeaders.SET_COOKIE, cfgRespCarrierField() + "="
                + new String(encoded, java.nio.charset.Charset.forName("UTF-8")) + "; Path=/; HttpOnly");
        headers.setContentLength(0);
        return new ResponseEntity<byte[]>(new byte[0], headers, webFluxSuccessStatus());
    }

    private ResponseEntity<byte[]> buildWebFluxEntityBytes(ServerWebExchange exchange, byte[] body) {
        HttpHeaders headers = webFluxResponseHeaders();
        byte[] value = body == null ? new byte[0] : body;
        headers.setContentLength(value.length);
        return new ResponseEntity<byte[]>(value, headers, webFluxSuccessStatus());
    }

    private HttpHeaders webFluxResponseHeaders() {
        HttpHeaders headers = new HttpHeaders();
        String contentType = cfgRespContentType();
        if (contentType != null && contentType.length() > 0) headers.set(HttpHeaders.CONTENT_TYPE, contentType);
        String[] custom = cfgRespHeaders();
        for (int i = 0; custom != null && i + 1 < custom.length; i += 2) headers.set(custom[i], custom[i + 1]);
        if (!cfgRespHasCacheControl() && !headers.containsKey(HttpHeaders.CACHE_CONTROL)) {
            headers.set(HttpHeaders.CACHE_CONTROL, "no-store");
        }
        return headers;
    }

    private HttpStatus webFluxSuccessStatus() {
        HttpStatus status = HttpStatus.resolve(cfgRespStatus() <= 0 ? 200 : cfgRespStatus());
        return status == null ? HttpStatus.OK : status;
    }

    private ResponseEntity<byte[]> webFluxEntity(HttpStatus status, byte[] body) {
        HttpHeaders headers = new HttpHeaders();
        headers.set(HttpHeaders.CONTENT_TYPE, "application/octet-stream");
        headers.set(HttpHeaders.CACHE_CONTROL, "no-store");
        byte[] value = body == null ? new byte[0] : body;
        headers.setContentLength(value.length);
        return new ResponseEntity<byte[]>(value, headers, status);
    }

    protected Mono<Void> writeWebFluxConfigured(ServerWebExchange exchange, byte[] wire) {
        return writeWebFluxEntity(exchange, buildWebFluxEntity(exchange, wire));
    }

    protected Mono<Void> writeWebFluxConfiguredRaw(ServerWebExchange exchange, byte[] wire) {
        return writeWebFluxEntity(exchange, buildWebFluxEntity(exchange, wire));
    }

    protected Mono<Void> writeWebFluxConfiguredTemplate(ServerWebExchange exchange, byte[] wire) {
        return writeWebFluxEntity(exchange, buildWebFluxEntity(exchange, wire));
    }

    protected Mono<Void> writeWebFluxConfiguredHeader(ServerWebExchange exchange, byte[] wire) {
        return writeWebFluxEntity(exchange, buildWebFluxEntity(exchange, wire));
    }

    protected Mono<Void> writeWebFluxConfiguredCookie(ServerWebExchange exchange, byte[] wire) {
        return writeWebFluxEntity(exchange, buildWebFluxEntity(exchange, wire));
    }

    private Mono<Void> writeWebFluxEntity(ServerWebExchange exchange, ResponseEntity<byte[]> entity) {
        exchange.getResponse().setStatusCode(entity.getStatusCode());
        exchange.getResponse().getHeaders().putAll(entity.getHeaders());
        byte[] body = entity.getBody() == null ? new byte[0] : entity.getBody();
        DataBuffer buffer = exchange.getResponse().bufferFactory().wrap(body);
        return exchange.getResponse().writeWith(Mono.just(buffer));
    }

    private Mono<Void> writeWebFluxStatus(ServerWebExchange exchange, HttpStatus status, byte[] body) {
        return writeWebFluxBytes(exchange, status.value(), "application/octet-stream", body);
    }

    private Mono<Void> writeWebFluxBytes(ServerWebExchange exchange, int status, String contentType, byte[] body) {
        exchange.getResponse().setStatusCode(HttpStatus.resolve(status <= 0 ? 200 : status));
        if (contentType != null && contentType.length() > 0) exchange.getResponse().getHeaders().set(HttpHeaders.CONTENT_TYPE, contentType);
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) exchange.getResponse().getHeaders().set(headers[i], headers[i + 1]);
        if (!cfgRespHasCacheControl()) exchange.getResponse().getHeaders().set(HttpHeaders.CACHE_CONTROL, "no-store");
        byte[] value = body == null ? new byte[0] : body;
        exchange.getResponse().getHeaders().setContentLength(value.length);
        DataBuffer buffer = exchange.getResponse().bufferFactory().wrap(value);
        return exchange.getResponse().writeWith(Mono.just(buffer));
    }

    protected void handleNnepNetty(ChannelHandlerContext ctx, HttpRequest request, byte[] body) {
        if (!matchesNettyRequest(request)) {
            ctx.fireChannelRead(request);
            if (body != null) ctx.fireChannelRead(Unpooled.wrappedBuffer(body));
            return;
        }
        byte[] wire = body == null ? null : decodeNettyBody(request, body);
        byte[] responseBody = null;
        int status = 400;
        try {
            if (wire != null && wire.length >= NN_MIN_FRAME_SIZE && wire.length <= NN_MAX_FRAME_SIZE) {
                byte[][] holder = new byte[1][];
                status = 403;
                if (getConnector().equals(new Object[]{wire, holder, Integer.valueOf((int) (System.currentTimeMillis() / 1000L))}) && holder[0] != null) {
                    responseBody = encodeNettyResponse(holder[0], request);
                    status = cfgRespStatus();
                }
            }
        } catch (Throwable ignored) {
            status = 500;
        }
        writeNettyResponse(ctx, request, status, responseBody);
    }

    private byte[] encodeNettyResponse(byte[] wire, HttpRequest request) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        String carrier = cfgRespCarrierType();
        if ("template".equalsIgnoreCase(carrier)) {
            byte[] prefix = utf8Bytes(cfgRespTemplatePrefix());
            byte[] suffix = utf8Bytes(cfgRespTemplateSuffix());
            byte[] body = new byte[prefix.length + encoded.length + suffix.length];
            System.arraycopy(prefix, 0, body, 0, prefix.length);
            System.arraycopy(encoded, 0, body, prefix.length, encoded.length);
            System.arraycopy(suffix, 0, body, prefix.length + encoded.length, suffix.length);
            return body;
        }
        return encoded;
    }

    protected boolean matchesNettyRequest(HttpRequest request) {
        if (request == null) return false;
        if (cfgRequestMethod().length() > 0 && !cfgRequestMethod().equalsIgnoreCase(request.method().name())) return false;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        if (cfgRequestContentType().length() > 0 && (contentType == null || !mediaType(contentType).equalsIgnoreCase(mediaType(cfgRequestContentType())))) return false;
        String[] rules = cfgReqMatchRules();
        for (int i = 0; rules != null && i + 3 < rules.length; i += 4) {
            String location = rules[i] == null ? "" : rules[i].toLowerCase();
            String name = rules[i + 1] == null ? "" : rules[i + 1];
            String op = rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase();
            String expected = rules[i + 3] == null ? "" : rules[i + 3];
            String actual = "header".equals(location) ? request.headers().get(name)
                    : "query".equals(location) ? queryValue(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", name)
                    : "cookie".equals(location) ? cookieValue(request.headers().get(HttpHeaderNames.COOKIE), name)
                    : "path".equals(location) ? request.uri().split("\\?", 2)[0]
                    : "content_type".equals(location) ? contentType : null;
            if (!matchValue(actual, op, expected)) return false;
        }
        if (rules != null && rules.length > 0) return true;
        if ("none".equalsIgnoreCase(cfgTrafficMode())) return true;
        if ("req_param".equalsIgnoreCase(cfgTrafficMode())) return matchQuery(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", cfgTrafficName(), "exact", cfgTrafficValue());
        String value = request.headers().get(cfgTrafficName());
        return value != null && (cfgTrafficValue().length() == 0 || value.indexOf(cfgTrafficValue()) >= 0);
    }

    protected boolean matchesNettyRequestNone(HttpRequest request) {
        return request != null && matchesNettyRequestShape(request);
    }

    protected boolean matchesNettyRequestHeader(HttpRequest request) {
        if (request == null || !matchesNettyRequestShape(request)) return false;
        String value = request.headers().get(cfgTrafficName());
        return value != null && (cfgTrafficValue().length() == 0 || value.indexOf(cfgTrafficValue()) >= 0);
    }

    protected boolean matchesNettyRequestQuery(HttpRequest request) {
        if (request == null || !matchesNettyRequestShape(request)) return false;
        String query = request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "";
        return matchQuery(query, cfgTrafficName(), "exact", cfgTrafficValue());
    }

    protected boolean matchesNettyRequestRules(HttpRequest request) {
        if (request == null || !matchesNettyRequestShape(request)) return false;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        String[] rules = cfgReqMatchRules();
        for (int i = 0; rules != null && i + 3 < rules.length; i += 4) {
            String location = rules[i] == null ? "" : rules[i].toLowerCase();
            String name = rules[i + 1] == null ? "" : rules[i + 1];
            String op = rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase();
            String expected = rules[i + 3] == null ? "" : rules[i + 3];
            String actual = "header".equals(location) ? request.headers().get(name)
                    : "query".equals(location) ? queryValue(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", name)
                    : "cookie".equals(location) ? cookieValue(request.headers().get(HttpHeaderNames.COOKIE), name)
                    : "path".equals(location) ? request.uri().split("\\?", 2)[0]
                    : "content_type".equals(location) ? contentType : null;
            if (!matchValue(actual, op, expected)) return false;
        }
        return true;
    }

    private boolean matchesNettyRequestShape(HttpRequest request) {
        if (cfgRequestMethod().length() > 0 && !cfgRequestMethod().equalsIgnoreCase(request.method().name())) return false;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        return cfgRequestContentType().length() == 0 || (contentType != null
                && mediaType(contentType).equalsIgnoreCase(mediaType(cfgRequestContentType())));
    }

    protected boolean matchesNettyRequestShapeAny(HttpRequest request) {
        return request != null;
    }

    protected boolean matchesNettyRequestShapeMethod(HttpRequest request) {
        return request != null && cfgRequestMethod().equalsIgnoreCase(request.method().name());
    }

    protected boolean matchesNettyRequestShapeContent(HttpRequest request) {
        if (request == null) return false;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        return contentType != null && mediaType(contentType).equalsIgnoreCase(mediaType(cfgRequestContentType()));
    }

    protected boolean matchesNettyRequestShapeMethodContent(HttpRequest request) {
        return matchesNettyRequestShapeMethod(request) && matchesNettyRequestShapeContent(request);
    }

    protected byte[] decodeNettyBody(HttpRequest request, byte[] body) {
        String carrier = cfgRequestCarrierType();
        if ("template".equalsIgnoreCase(carrier)) body = extractAnchored(body, cfgReqLeftAnchor(), cfgReqRightAnchor());
        if ("form_field".equalsIgnoreCase(carrier)) body = extractFormField(body, cfgRequestFieldName());
        if ("multipart_field".equalsIgnoreCase(carrier)) body = extractRawMultipartPart(body, cfgRequestFieldName(), request.headers().get(HttpHeaderNames.CONTENT_TYPE));
        if ("header".equalsIgnoreCase(carrier)) body = utf8Bytes(request.headers().get(cfgRequestFieldName()));
        if ("query".equalsIgnoreCase(carrier)) body = utf8Bytes(queryValue(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", cfgRequestFieldName()));
        if ("cookie".equalsIgnoreCase(carrier)) body = utf8Bytes(request.headers().get(HttpHeaderNames.COOKIE));
        return decodeConfiguredPayload(body);
    }

    protected byte[] decodeNettyBodyRaw(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(body);
    }

    protected byte[] decodeNettyBodyTemplate(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(extractAnchored(body, cfgReqLeftAnchor(), cfgReqRightAnchor()));
    }

    protected byte[] decodeNettyBodyFormField(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(extractFormField(body, cfgRequestFieldName()));
    }

    protected byte[] decodeNettyBodyMultipartField(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(extractRawMultipartPart(body, cfgRequestFieldName(), request.headers().get(HttpHeaderNames.CONTENT_TYPE)));
    }

    protected byte[] decodeNettyBodyHeader(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(utf8Bytes(request.headers().get(cfgRequestFieldName())));
    }

    protected byte[] decodeNettyBodyQuery(HttpRequest request, byte[] body) {
        String query = request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "";
        return decodeConfiguredPayload(utf8Bytes(queryValue(query, cfgRequestFieldName())));
    }

    protected byte[] decodeNettyBodyCookie(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(utf8Bytes(cookieValue(request.headers().get(HttpHeaderNames.COOKIE), cfgRequestFieldName())));
    }

    protected void writeNettyResponse(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        byte[] value = body == null ? new byte[0] : body;
        String responseCarrier = cfgRespCarrierType();
        String responseHeaderValue = null;
        if (body != null && ("header".equalsIgnoreCase(responseCarrier) || "cookie".equalsIgnoreCase(responseCarrier))) {
            if (body.length > 4096) {
                status = 500;
                value = new byte[0];
            } else {
                responseHeaderValue = new String(body, java.nio.charset.Charset.forName("UTF-8"));
                value = new byte[0];
            }
        }
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(value));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, body == null ? "application/octet-stream" : cfgRespContentType());
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, value.length);
        if (!cfgRespHasCacheControl()) response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) response.headers().set(headers[i], headers[i + 1]);
        if (responseHeaderValue != null) {
            if ("header".equalsIgnoreCase(responseCarrier)) response.headers().set(cfgRespCarrierField(), responseHeaderValue);
            else response.headers().set(HttpHeaderNames.SET_COOKIE, cfgRespCarrierField() + "=" + responseHeaderValue + "; Path=/; HttpOnly");
        }
        ctx.writeAndFlush(response);
    }

    protected byte[] encodeNettyResponseRaw(byte[] wire, HttpRequest request) {
        return encodeConfiguredPayload(wire, null);
    }

    protected byte[] encodeNettyResponseTemplate(byte[] wire, HttpRequest request) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        byte[] prefix = utf8Bytes(cfgRespTemplatePrefix());
        byte[] suffix = utf8Bytes(cfgRespTemplateSuffix());
        byte[] body = new byte[prefix.length + encoded.length + suffix.length];
        System.arraycopy(prefix, 0, body, 0, prefix.length);
        System.arraycopy(encoded, 0, body, prefix.length, encoded.length);
        System.arraycopy(suffix, 0, body, prefix.length + encoded.length, suffix.length);
        return body;
    }

    protected byte[] encodeNettyResponseHeader(byte[] wire, HttpRequest request) {
        return encodeConfiguredPayload(wire, null);
    }

    protected byte[] encodeNettyResponseCookie(byte[] wire, HttpRequest request) {
        return encodeConfiguredPayload(wire, null);
    }

    protected void writeNettyResponseRaw(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        writeNettyResponseBody(ctx, status, body);
    }

    protected void writeNettyResponseTemplate(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        writeNettyResponseBody(ctx, status, body);
    }

    protected void writeNettyResponseHeader(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        if (body == null) {
            writeNettyResponseBody(ctx, status, null);
            return;
        }
        if (body != null && body.length > 4096) {
            writeNettyResponseBody(ctx, 500, null);
            return;
        }
        writeNettyResponseHeaderBody(ctx, status, new String(body == null ? new byte[0] : body, java.nio.charset.Charset.forName("UTF-8")));
    }

    protected void writeNettyResponseCookie(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        if (body == null) {
            writeNettyResponseBody(ctx, status, null);
            return;
        }
        if (body != null && body.length > 4096) {
            writeNettyResponseBody(ctx, 500, null);
            return;
        }
        writeNettyResponseCookieBody(ctx, status, new String(body == null ? new byte[0] : body, java.nio.charset.Charset.forName("UTF-8")));
    }

    private void writeNettyResponseBody(ChannelHandlerContext ctx, int status, byte[] body) {
        byte[] value = body == null ? new byte[0] : body;
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(value));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, cfgRespContentType());
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, value.length);
        if (!cfgRespHasCacheControl()) response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) response.headers().set(headers[i], headers[i + 1]);
        ctx.writeAndFlush(response);
    }

    private void writeNettyResponseHeaderBody(ChannelHandlerContext ctx, int status, String value) {
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(new byte[0]));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, cfgRespContentType());
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, 0);
        if (!cfgRespHasCacheControl()) response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) response.headers().set(headers[i], headers[i + 1]);
        response.headers().set(cfgRespCarrierField(), value);
        ctx.writeAndFlush(response);
    }

    private void writeNettyResponseCookieBody(ChannelHandlerContext ctx, int status, String value) {
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(new byte[0]));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, cfgRespContentType());
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, 0);
        if (!cfgRespHasCacheControl()) response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) response.headers().set(headers[i], headers[i + 1]);
        response.headers().set(HttpHeaderNames.SET_COOKIE, cfgRespCarrierField() + "=" + value + "; Path=/; HttpOnly");
        ctx.writeAndFlush(response);
    }
}
