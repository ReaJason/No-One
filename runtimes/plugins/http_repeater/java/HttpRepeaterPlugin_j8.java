import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.ProtocolException;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.security.cert.X509Certificate;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Hashtable;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.zip.GZIPOutputStream;
import javax.net.ssl.HostnameVerifier;
import javax.net.ssl.SNIHostName;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLParameters;
import javax.net.ssl.SSLSession;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;
import javax.net.ssl.TrustManager;
import javax.net.ssl.X509TrustManager;

@SuppressWarnings({"rawtypes", "unchecked"})
public final class HttpRepeaterPlugin_j8 implements X509TrustManager, HostnameVerifier {

    private static final int MAX_LINE_BYTES = 16384;
    private static final int MAX_HEADER_BYTES = 131072;

    public void checkClientTrusted(X509Certificate[] chain, String authType) {}
    public void checkServerTrusted(X509Certificate[] chain, String authType) {}
    public X509Certificate[] getAcceptedIssuers() { return new X509Certificate[0]; }
    public boolean verify(String hostname, SSLSession session) { return true; }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if ("exec".equals(action) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runRequest((Map) ctx[1], (Map) ctx[2], !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private void runRequest(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String method = argStr(args, "m", "GET").trim().toUpperCase(Locale.ROOT);
        if (!isValidMethod(method)) {
            setErr(out, nativeTypes, "invalid_method", "unsupported HTTP method: " + method);
            return;
        }
        String rawUrl = argStr(args, "u", "").trim();
        if (rawUrl.isEmpty()) {
            setErr(out, nativeTypes, "invalid_url", "url is required");
            return;
        }

        int timeoutMs = clamp(argInt(args, "t", 10000), 500, 25000);
        boolean followRedirects = "1".equals(argStr(args, "r", "0").trim());
        boolean insecureTls = !"0".equals(argStr(args, "k", "1").trim());
        int maxBody = clamp(argInt(args, "mx", 2097152), 1024, 4194304);
        List<String[]> reqHeaders = parseHeaders(argStr(args, "h", ""));
        byte[] reqBody = argBytes(args, "b");

        long deadline = t0 + timeoutMs;
        String currentUrl = rawUrl;
        String currentMethod = method;
        byte[] currentBody = reqBody;

        try {
            int redirects = 0;
            while (true) {
                URI uri;
                try {
                    uri = new URI(currentUrl);
                } catch (Throwable ue) {
                    setErr(out, nativeTypes, "invalid_url", "invalid URL: " + ue.getMessage());
                    return;
                }
                String scheme = uri.getScheme() != null ? uri.getScheme().toLowerCase(Locale.ROOT) : "";
                if (!"http".equals(scheme) && !"https".equals(scheme)) {
                    setErr(out, nativeTypes, "invalid_url", "unsupported URL scheme: " + scheme);
                    return;
                }
                String host = uri.getHost();
                if (host == null || host.isEmpty()) {
                    setErr(out, nativeTypes, "invalid_url", "URL host is required");
                    return;
                }
                int port = uri.getPort() > 0 ? uri.getPort() : ("https".equals(scheme) ? 443 : 80);

                int remMs = (int) (deadline - System.currentTimeMillis());
                if (remMs <= 0) {
                    setErr(out, nativeTypes, "timeout", "request timed out");
                    return;
                }

                Object[] resp = executeOnce(scheme, host, port, uri, currentMethod, reqHeaders, currentBody, deadline, insecureTls, maxBody);
                int statusCode = (Integer) resp[0];
                String statusText = (String) resp[1];
                String protoVer = (String) resp[2];
                String respHeaders = (String) resp[3];
                byte[] respBody = (byte[]) resp[4];
                boolean truncated = (Boolean) resp[5];
                String location = (String) resp[6];

                if (followRedirects && isRedirectStatus(statusCode) && location != null && !location.isEmpty() && redirects < 10) {
                    currentUrl = uri.resolve(location.trim()).toString();
                    if (statusCode == 303 || ((statusCode == 301 || statusCode == 302) && "POST".equals(currentMethod))) {
                        currentMethod = "GET";
                        currentBody = new byte[0];
                    }
                    redirects++;
                    continue;
                }

                int origSize = respBody.length;
                byte[] wireBody = respBody;
                String zipFlag = "";
                if (respBody.length > 512) {
                    byte[] gz = gzipBytes(respBody);
                    if (gz != null && gz.length < respBody.length) {
                        wireBody = gz;
                        zipFlag = "g";
                    }
                }

                putStr(out, nativeTypes, "ok", "1");
                putStr(out, nativeTypes, "sc", String.valueOf(statusCode));
                putStr(out, nativeTypes, "st", statusText);
                putStr(out, nativeTypes, "pv", protoVer);
                putStr(out, nativeTypes, "rh", respHeaders);
                out.put("rb", wireBody);
                putStr(out, nativeTypes, "z", zipFlag);
                putStr(out, nativeTypes, "sz", String.valueOf(origSize));
                putStr(out, nativeTypes, "tr", truncated ? "1" : "0");
                putStr(out, nativeTypes, "ms", String.valueOf(System.currentTimeMillis() - t0));
                putStr(out, nativeTypes, "b", "socket_j8");
                putStr(out, nativeTypes, "fu", currentUrl);
                return;
            }
        } catch (ProtocolException pe) {
            setErr(out, nativeTypes, "decode_failed", String.valueOf(pe.getMessage()));
        } catch (SocketTimeoutException te) {
            setErr(out, nativeTypes, "timeout", "request timed out: " + te.getMessage());
        } catch (Throwable t) {
            String name = t.getClass().getSimpleName();
            String code = (name.contains("SSL") || name.contains("Cert")) ? "tls_failed" : "request_failed";
            setErr(out, nativeTypes, code, name + ": " + t.getMessage());
        }
    }

    private static int remainingTimeoutMs(long deadline) throws SocketTimeoutException {
        long rem = deadline - System.currentTimeMillis();
        if (rem <= 0L) throw new SocketTimeoutException("request timed out");
        return rem > Integer.MAX_VALUE ? Integer.MAX_VALUE : (int) rem;
    }

    private Object[] executeOnce(
        String scheme, String host, int port, URI uri,
        String method, List<String[]> headers, byte[] body,
        long deadline, boolean insecureTls, int maxBody
    ) throws Exception {
        String rawHost = (host.startsWith("[") && host.endsWith("]")) ? host.substring(1, host.length() - 1) : host;
        try (Socket sock = openSocket(scheme, rawHost, port, deadline, insecureTls)) {
            String target = uri.getRawPath();
            if (target == null || target.isEmpty()) target = "/";
            if (uri.getRawQuery() != null && !uri.getRawQuery().isEmpty()) {
                target = target + "?" + uri.getRawQuery();
            }

            boolean hasHost = false, hasConn = false, hasLen = false, hasTE = false;
            for (String[] kv : headers) {
                String lk = kv[0].toLowerCase(Locale.ROOT);
                if ("host".equals(lk)) hasHost = true;
                else if ("connection".equals(lk)) hasConn = true;
                else if ("content-length".equals(lk)) hasLen = true;
                else if ("transfer-encoding".equals(lk)) hasTE = true;
            }

            StringBuilder reqHead = new StringBuilder(256);
            reqHead.append(method).append(' ').append(target).append(" HTTP/1.1\r\n");
            if (!hasHost) {
                boolean defPort = ("http".equals(scheme) && port == 80) || ("https".equals(scheme) && port == 443);
                reqHead.append("Host: ").append(host);
                if (!defPort) reqHead.append(':').append(port);
                reqHead.append("\r\n");
            }
            if (!hasConn) reqHead.append("Connection: close\r\n");
            if (!hasLen && !hasTE && (body.length > 0 || "POST".equals(method) || "PUT".equals(method) || "PATCH".equals(method))) {
                reqHead.append("Content-Length: ").append(body.length).append("\r\n");
            }
            for (String[] kv : headers) {
                if ("content-length".equalsIgnoreCase(kv[0]) && body.length > 0) {
                    reqHead.append(kv[0]).append(": ").append(body.length).append("\r\n");
                } else {
                    reqHead.append(kv[0]).append(": ").append(kv[1]).append("\r\n");
                }
            }
            reqHead.append("\r\n");

            OutputStream os = sock.getOutputStream();
            os.write(reqHead.toString().getBytes(StandardCharsets.ISO_8859_1));
            if (body.length > 0) os.write(body);
            os.flush();

            BufferedInputStream bis = new BufferedInputStream(sock.getInputStream(), 8192);
            String protoVer = "HTTP/1.1";
            int statusCode = 0;
            String statusText = "";
            StringBuilder respHeadersBuf = new StringBuilder(512);
            long contentLength = -1L;
            boolean chunked = false;
            String location = null;

            while (true) {
                String statusLine = readLine(bis, sock, deadline);
                if (statusLine == null) throw new ProtocolException("empty HTTP response");
                int sp1 = statusLine.indexOf(' ');
                if (sp1 <= 0) throw new ProtocolException("invalid HTTP status line: " + statusLine);
                protoVer = statusLine.substring(0, sp1).trim();
                if (!protoVer.startsWith("HTTP/")) throw new ProtocolException("invalid HTTP protocol version: " + statusLine);
                String rest = statusLine.substring(sp1 + 1).trim();
                int sp2 = rest.indexOf(' ');
                String codeStr;
                if (sp2 > 0) {
                    codeStr = rest.substring(0, sp2);
                    statusText = rest.substring(sp2 + 1).trim();
                } else {
                    codeStr = rest;
                    statusText = "";
                }
                try {
                    statusCode = Integer.parseInt(codeStr.trim());
                } catch (NumberFormatException nfe) {
                    throw new ProtocolException("invalid HTTP status code: " + statusLine);
                }
                if (statusCode < 100 || statusCode > 599) {
                    throw new ProtocolException("HTTP status code out of range: " + statusCode);
                }
                respHeadersBuf.setLength(0);
                contentLength = -1L;
                chunked = false;
                location = null;
                String line;
                boolean endedHeaders = false;
                int totalHeaderBytes = 0;
                while ((line = readLine(bis, sock, deadline)) != null) {
                    if (line.isEmpty()) {
                        endedHeaders = true;
                        break;
                    }
                    totalHeaderBytes += line.length() + 2;
                    if (totalHeaderBytes > MAX_HEADER_BYTES) {
                        throw new ProtocolException("HTTP response headers exceed maximum size");
                    }
                    int colon = line.indexOf(':');
                    if (colon <= 0) throw new ProtocolException("malformed HTTP response header: " + line);
                    String hkRaw = line.substring(0, colon).trim();
                    if (hkRaw.isEmpty()) throw new ProtocolException("empty HTTP response header name: " + line);
                    respHeadersBuf.append(line).append("\r\n");
                    String hk = hkRaw.toLowerCase(Locale.ROOT);
                    String hv = line.substring(colon + 1).trim();
                    if ("content-length".equals(hk)) {
                        try {
                            long parsedLen = Long.parseLong(hv);
                            if (parsedLen < 0L) throw new ProtocolException("negative Content-Length header: " + hv);
                            contentLength = parsedLen;
                        } catch (NumberFormatException nfe) {
                            throw new ProtocolException("invalid Content-Length header: " + hv);
                        }
                    } else if ("transfer-encoding".equals(hk) && hv.toLowerCase(Locale.ROOT).contains("chunked")) {
                        chunked = true;
                    } else if ("location".equals(hk) && location == null) {
                        location = hv;
                    }
                }
                if (!endedHeaders) throw new ProtocolException("unexpected EOF reading HTTP response headers");
                if (statusCode >= 100 && statusCode < 200 && statusCode != 101) continue;
                break;
            }

            boolean truncated = false;
            byte[] respBody;
            if ("HEAD".equals(method) || (statusCode >= 100 && statusCode < 200) || statusCode == 204 || statusCode == 304) {
                respBody = new byte[0];
            } else if (chunked) {
                Object[] r = readChunkedBody(bis, sock, deadline, maxBody);
                respBody = (byte[]) r[0];
                truncated = (Boolean) r[1];
            } else if (contentLength >= 0L) {
                int toRead = contentLength > (long) maxBody ? maxBody : (int) contentLength;
                truncated = contentLength > (long) maxBody;
                respBody = readFixedBody(bis, sock, deadline, toRead);
            } else {
                Object[] r = readUntilEOF(bis, sock, deadline, maxBody);
                respBody = (byte[]) r[0];
                truncated = (Boolean) r[1];
            }

            return new Object[]{statusCode, statusText, protoVer, respHeadersBuf.toString(), respBody, truncated, location};
        }
    }

    private Socket openSocket(String scheme, String rawHost, int port, long deadline, boolean insecureTls) throws Exception {
        Socket plain = new Socket();
        boolean transferred = false;
        try {
            plain.connect(new InetSocketAddress(rawHost, port), remainingTimeoutMs(deadline));
            plain.setSoTimeout(remainingTimeoutMs(deadline));
            if (!"https".equals(scheme)) {
                transferred = true;
                return plain;
            }
            SSLSocketFactory factory;
            if (insecureTls) {
                SSLContext sc = SSLContext.getInstance("TLS");
                sc.init(null, new TrustManager[]{this}, new SecureRandom());
                factory = sc.getSocketFactory();
            } else {
                factory = (SSLSocketFactory) SSLSocketFactory.getDefault();
            }
            SSLSocket ssl = (SSLSocket) factory.createSocket(plain, rawHost, port, true);
            try {
                ssl.setSoTimeout(remainingTimeoutMs(deadline));
                SSLParameters params = ssl.getSSLParameters();
                if (isDomainHost(rawHost)) {
                    params.setServerNames(Collections.singletonList(new SNIHostName(rawHost)));
                }
                if (!insecureTls) {
                    params.setEndpointIdentificationAlgorithm("HTTPS");
                }
                ssl.setSSLParameters(params);
                ssl.startHandshake();
                transferred = true;
                return ssl;
            } catch (Throwable t) {
                try { ssl.close(); } catch (Throwable ignored) {}
                throw t;
            }
        } finally {
            if (!transferred) {
                try { plain.close(); } catch (Throwable ignored) {}
            }
        }
    }

    private static boolean isDomainHost(String host) {
        if (host.indexOf(':') >= 0) return false;
        for (int i = 0; i < host.length(); i++) {
            char c = host.charAt(i);
            if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) return true;
        }
        return false;
    }

    private static String readLine(InputStream in, Socket sock, long deadline) throws IOException {
        ByteArrayOutputStream buf = new ByteArrayOutputStream(128);
        int b;
        int len = 0;
        boolean any = false;
        sock.setSoTimeout(remainingTimeoutMs(deadline));
        while ((b = in.read()) != -1) {
            any = true;
            if (b == '\n') break;
            if (b != '\r') {
                if (++len > MAX_LINE_BYTES) {
                    throw new ProtocolException("HTTP line exceeds maximum length");
                }
                buf.write(b);
            }
            if ((len & 255) == 0) {
                sock.setSoTimeout(remainingTimeoutMs(deadline));
            }
        }
        return any ? new String(buf.toByteArray(), StandardCharsets.ISO_8859_1) : null;
    }

    private static byte[] readFixedBody(InputStream in, Socket sock, long deadline, int length) throws IOException {
        if (length <= 0) return new byte[0];
        ByteArrayOutputStream out = new ByteArrayOutputStream(Math.min(length, 65536));
        byte[] tmp = new byte[8192];
        int rem = length;
        while (rem > 0) {
            sock.setSoTimeout(remainingTimeoutMs(deadline));
            int n = in.read(tmp, 0, Math.min(rem, tmp.length));
            if (n < 0) throw new ProtocolException("unexpected EOF reading response body");
            out.write(tmp, 0, n);
            rem -= n;
        }
        return out.toByteArray();
    }

    private static Object[] readUntilEOF(InputStream in, Socket sock, long deadline, int maxBody) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream(4096);
        byte[] tmp = new byte[8192];
        boolean truncated = false;
        int total = 0;
        while (true) {
            sock.setSoTimeout(remainingTimeoutMs(deadline));
            int n = in.read(tmp);
            if (n == -1) break;
            if (total + n > maxBody) {
                int allow = maxBody - total;
                if (allow > 0) out.write(tmp, 0, allow);
                truncated = true;
                break;
            }
            out.write(tmp, 0, n);
            total += n;
        }
        return new Object[]{out.toByteArray(), truncated};
    }

    private static Object[] readChunkedBody(InputStream in, Socket sock, long deadline, int maxBody) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream(4096);
        byte[] tmp = new byte[8192];
        boolean truncated = false;
        int total = 0;
        while (true) {
            String sizeLine = readLine(in, sock, deadline);
            if (sizeLine == null) throw new ProtocolException("unexpected EOF reading chunk size");
            int semi = sizeLine.indexOf(';');
            if (semi >= 0) sizeLine = sizeLine.substring(0, semi);
            sizeLine = sizeLine.trim();
            if (sizeLine.isEmpty()) throw new ProtocolException("invalid empty chunk size");
            int chunkSize;
            try {
                chunkSize = Integer.parseInt(sizeLine, 16);
            } catch (NumberFormatException e) {
                throw new ProtocolException("invalid chunk size: " + sizeLine);
            }
            if (chunkSize < 0) throw new ProtocolException("negative chunk size: " + sizeLine);
            if (chunkSize == 0) {
                int trailerBytes = 0;
                while (true) {
                    String trailer = readLine(in, sock, deadline);
                    if (trailer == null) throw new ProtocolException("unexpected EOF reading chunked trailer");
                    if (trailer.isEmpty()) break;
                    trailerBytes += trailer.length() + 2;
                    if (trailerBytes > MAX_HEADER_BYTES) {
                        throw new ProtocolException("HTTP chunked trailers exceed maximum size");
                    }
                }
                break;
            }
            int rem = chunkSize;
            while (rem > 0) {
                sock.setSoTimeout(remainingTimeoutMs(deadline));
                int n = in.read(tmp, 0, Math.min(rem, tmp.length));
                if (n < 0) throw new ProtocolException("unexpected EOF reading chunk body");
                rem -= n;
                if (total + n > maxBody) {
                    int allow = maxBody - total;
                    if (allow > 0) out.write(tmp, 0, allow);
                    total = maxBody;
                    truncated = true;
                    break;
                }
                out.write(tmp, 0, n);
                total += n;
            }
            if (truncated) break;
            String term = readLine(in, sock, deadline);
            if (term == null) throw new ProtocolException("unexpected EOF after chunk body");
            if (!term.isEmpty()) throw new ProtocolException("invalid chunk terminator");
        }
        return new Object[]{out.toByteArray(), truncated};
    }

    private static List<String[]> parseHeaders(String raw) {
        List<String[]> out = new ArrayList<String[]>();
        if (raw == null || raw.isEmpty()) return out;
        for (String line : raw.split("\r?\n")) {
            int colon = line.indexOf(':');
            if (colon <= 0) continue;
            String k = line.substring(0, colon).trim();
            String v = line.substring(colon + 1).trim();
            if (!k.isEmpty() && k.indexOf('\r') < 0 && k.indexOf('\n') < 0 && v.indexOf('\r') < 0 && v.indexOf('\n') < 0) {
                out.add(new String[]{k, v});
            }
        }
        return out;
    }

    private static byte[] gzipBytes(byte[] src) {
        try (ByteArrayOutputStream baos = new ByteArrayOutputStream(src.length / 2)) {
            try (GZIPOutputStream gz = new GZIPOutputStream(baos)) {
                gz.write(src);
            }
            return baos.toByteArray();
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static boolean isValidMethod(String m) {
        return "GET".equals(m) || "POST".equals(m) || "PUT".equals(m) || "DELETE".equals(m)
            || "PATCH".equals(m) || "HEAD".equals(m) || "OPTIONS".equals(m);
    }

    private static boolean isRedirectStatus(int s) {
        return s == 301 || s == 302 || s == 303 || s == 307 || s == 308;
    }

    private static int clamp(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

    private static String argStr(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            return b.length == 0 ? def : new String(b, StandardCharsets.UTF_8);
        }
        String s = String.valueOf(v);
        return s.isEmpty() ? def : s;
    }

    private static byte[] argBytes(Map args, String key) {
        Object v = args.get(key);
        if (v == null) return new byte[0];
        if (v instanceof byte[]) return (byte[]) v;
        return String.valueOf(v).getBytes(StandardCharsets.UTF_8);
    }

    private static int argInt(Map args, String key, int def) {
        Object v = args.get(key);
        if (v instanceof Number) return ((Number) v).intValue();
        String s = argStr(args, key, "").trim();
        if (s.isEmpty()) return def;
        try { return Integer.parseInt(s); } catch (Throwable e) { return def; }
    }

    private static void putStr(Map out, boolean nativeTypes, String key, String val) {
        out.put(key, nativeTypes ? val : val.getBytes(StandardCharsets.UTF_8));
    }

    private static void setErr(Map out, boolean nativeTypes, String code, String msg) {
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "error_code", code);
        putStr(out, nativeTypes, "error_message", msg != null ? msg : code);
    }
}
