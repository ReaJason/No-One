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
import java.security.SecureRandom;
import java.security.cert.X509Certificate;
import java.util.ArrayList;
import java.util.Hashtable;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.zip.GZIPOutputStream;
import javax.net.ssl.HostnameVerifier;
import javax.net.ssl.HttpsURLConnection;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLPeerUnverifiedException;
import javax.net.ssl.SSLSession;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;
import javax.net.ssl.TrustManager;
import javax.net.ssl.X509TrustManager;

/**
 * NoOne HTTP Repeater Plugin (net.http_repeater v1.0.0) for Java 5+ (bytecode 49.0).
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO lambdas.
 * Uses direct HTTP/1.1 Socket/SSLSocket transport for full method (including PATCH) and header fidelity.
 */
public final class HttpRepeaterPlugin implements X509TrustManager, HostnameVerifier {

    private static final int DEF_TIMEOUT_MS = 10000;
    private static final int MIN_TIMEOUT_MS = 500;
    private static final int MAX_TIMEOUT_MS = 25000;
    private static final int DEF_MAX_BODY = 2097152;
    private static final int MAX_MAX_BODY = 4194304;
    private static final int MAX_REDIRECTS = 10;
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
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runRequest((Map) ctx[1], (Map) ctx[2], !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private void runRequest(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String method = argStr(args, "m", "GET").trim().toUpperCase(Locale.ENGLISH);
        if (!isValidMethod(method)) {
            setErr(out, nativeTypes, "invalid_method", "unsupported HTTP method: " + method);
            return;
        }
        String rawUrl = argStr(args, "u", "").trim();
        if (rawUrl.length() == 0) {
            setErr(out, nativeTypes, "invalid_url", "url is required");
            return;
        }

        int timeoutMs = clamp(argInt(args, "t", DEF_TIMEOUT_MS), MIN_TIMEOUT_MS, MAX_TIMEOUT_MS);
        boolean followRedirects = "1".equals(argStr(args, "r", "0").trim());
        boolean insecureTls = !"0".equals(argStr(args, "k", "1").trim());
        int maxBody = clamp(argInt(args, "mx", DEF_MAX_BODY), 1024, MAX_MAX_BODY);
        List reqHeaders = parseHeaders(argStr(args, "h", ""));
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
                    setErr(out, nativeTypes, "invalid_url", "invalid URL: " + String.valueOf(ue.getMessage()));
                    return;
                }
                String scheme = uri.getScheme() != null ? uri.getScheme().toLowerCase(Locale.ENGLISH) : "";
                if (!"http".equals(scheme) && !"https".equals(scheme)) {
                    setErr(out, nativeTypes, "invalid_url", "unsupported URL scheme: " + scheme);
                    return;
                }
                String host = uri.getHost();
                if (host == null || host.length() == 0) {
                    setErr(out, nativeTypes, "invalid_url", "URL host is required");
                    return;
                }
                int port = uri.getPort();
                if (port <= 0) port = "https".equals(scheme) ? 443 : 80;

                int remMs = (int) (deadline - System.currentTimeMillis());
                if (remMs <= 0) {
                    setErr(out, nativeTypes, "timeout", "request timed out");
                    return;
                }

                Object[] resp = executeOnce(scheme, host, port, uri, currentMethod, reqHeaders, currentBody, deadline, insecureTls, maxBody);
                int statusCode = ((Integer) resp[0]).intValue();
                String statusText = (String) resp[1];
                String protoVer = (String) resp[2];
                String respHeaders = (String) resp[3];
                byte[] respBody = (byte[]) resp[4];
                boolean truncated = ((Boolean) resp[5]).booleanValue();
                String location = (String) resp[6];

                if (followRedirects && isRedirectStatus(statusCode) && location != null && location.length() > 0 && redirects < MAX_REDIRECTS) {
                    URI nextUri = uri.resolve(location.trim());
                    currentUrl = nextUri.toString();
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
                putStr(out, nativeTypes, "b", "socket");
                putStr(out, nativeTypes, "fu", currentUrl);
                return;
            }
        } catch (ProtocolException pe) {
            setErr(out, nativeTypes, "decode_failed", String.valueOf(pe.getMessage()));
        } catch (SocketTimeoutException te) {
            setErr(out, nativeTypes, "timeout", "request timed out: " + String.valueOf(te.getMessage()));
        } catch (Throwable t) {
            String name = t.getClass().getSimpleName();
            String code = (name.indexOf("SSL") >= 0 || name.indexOf("Cert") >= 0) ? "tls_failed" : "request_failed";
            setErr(out, nativeTypes, code, name + ": " + String.valueOf(t.getMessage()));
        }
    }

    private static int remainingTimeoutMs(long deadline) throws SocketTimeoutException {
        long rem = deadline - System.currentTimeMillis();
        if (rem <= 0L) {
            throw new SocketTimeoutException("request timed out");
        }
        return rem > Integer.MAX_VALUE ? Integer.MAX_VALUE : (int) rem;
    }

    private Object[] executeOnce(
        String scheme, String host, int port, URI uri,
        String method, List headers, byte[] body,
        long deadline, boolean insecureTls, int maxBody
    ) throws Exception {
        Socket sock = null;
        try {
            String rawHost = host;
            if (rawHost.startsWith("[") && rawHost.endsWith("]")) {
                rawHost = rawHost.substring(1, rawHost.length() - 1);
            }
            Socket plain = new Socket();
            try {
                plain.connect(new InetSocketAddress(rawHost, port), remainingTimeoutMs(deadline));
                plain.setSoTimeout(remainingTimeoutMs(deadline));
                if ("https".equals(scheme)) {
                    SSLSocketFactory factory;
                    if (insecureTls) {
                        SSLContext sc = SSLContext.getInstance("TLS");
                        sc.init(null, new TrustManager[]{this}, new SecureRandom());
                        factory = sc.getSocketFactory();
                    } else {
                        factory = (SSLSocketFactory) SSLSocketFactory.getDefault();
                    }
                    SSLSocket ssl = (SSLSocket) factory.createSocket(plain, rawHost, port, true);
                    sock = ssl;
                    ssl.setSoTimeout(remainingTimeoutMs(deadline));
                    ssl.startHandshake();
                    if (!insecureTls && !HttpsURLConnection.getDefaultHostnameVerifier().verify(rawHost, ssl.getSession())) {
                        throw new SSLPeerUnverifiedException("hostname verification failed for " + rawHost);
                    }
                } else {
                    sock = plain;
                }
            } finally {
                if (sock == null) {
                    try { plain.close(); } catch (Throwable ignored) {}
                }
            }

            String target = uri.getRawPath();
            if (target == null || target.length() == 0) target = "/";
            if (uri.getRawQuery() != null && uri.getRawQuery().length() > 0) {
                target = target + "?" + uri.getRawQuery();
            }

            boolean hasHost = false;
            boolean hasConn = false;
            boolean hasLen = false;
            boolean hasTE = false;
            for (int i = 0; i < headers.size(); i++) {
                String[] kv = (String[]) headers.get(i);
                String lk = kv[0].toLowerCase(Locale.ENGLISH);
                if ("host".equals(lk)) hasHost = true;
                else if ("connection".equals(lk)) hasConn = true;
                else if ("content-length".equals(lk)) hasLen = true;
                else if ("transfer-encoding".equals(lk)) hasTE = true;
            }

            StringBuffer reqHead = new StringBuffer(256);
            reqHead.append(method).append(' ').append(target).append(" HTTP/1.1\r\n");
            if (!hasHost) {
                boolean defPort = ("http".equals(scheme) && port == 80) || ("https".equals(scheme) && port == 443);
                reqHead.append("Host: ").append(host);
                if (!defPort) reqHead.append(':').append(port);
                reqHead.append("\r\n");
            }
            if (!hasConn) {
                reqHead.append("Connection: close\r\n");
            }
            if (!hasLen && !hasTE && (body.length > 0 || "POST".equals(method) || "PUT".equals(method) || "PATCH".equals(method))) {
                reqHead.append("Content-Length: ").append(body.length).append("\r\n");
            }
            for (int i = 0; i < headers.size(); i++) {
                String[] kv = (String[]) headers.get(i);
                if ("content-length".equalsIgnoreCase(kv[0]) && body.length > 0) {
                    reqHead.append(kv[0]).append(": ").append(body.length).append("\r\n");
                } else {
                    reqHead.append(kv[0]).append(": ").append(kv[1]).append("\r\n");
                }
            }
            reqHead.append("\r\n");

            OutputStream os = sock.getOutputStream();
            os.write(reqHead.toString().getBytes("ISO-8859-1"));
            if (body.length > 0) {
                os.write(body);
            }
            os.flush();

            BufferedInputStream bis = new BufferedInputStream(sock.getInputStream(), 8192);
            String statusLine;
            String protoVer = "HTTP/1.1";
            int statusCode = 0;
            String statusText = "";
            StringBuffer respHeadersBuf = new StringBuffer(512);
            long contentLength = -1L;
            boolean chunked = false;
            String location = null;

            while (true) {
                statusLine = readLine(bis, sock, deadline);
                if (statusLine == null) {
                    throw new ProtocolException("empty HTTP response");
                }
                int sp1 = statusLine.indexOf(' ');
                if (sp1 <= 0) {
                    throw new ProtocolException("invalid HTTP status line: " + statusLine);
                }
                protoVer = statusLine.substring(0, sp1).trim();
                if (!protoVer.startsWith("HTTP/")) {
                    throw new ProtocolException("invalid HTTP protocol version: " + statusLine);
                }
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
                    if (line.length() == 0) {
                        endedHeaders = true;
                        break;
                    }
                    totalHeaderBytes += line.length() + 2;
                    if (totalHeaderBytes > MAX_HEADER_BYTES) {
                        throw new ProtocolException("HTTP response headers exceed maximum size");
                    }
                    int colon = line.indexOf(':');
                    if (colon <= 0) {
                        throw new ProtocolException("malformed HTTP response header: " + line);
                    }
                    String hkRaw = line.substring(0, colon).trim();
                    if (hkRaw.length() == 0) {
                        throw new ProtocolException("empty HTTP response header name: " + line);
                    }
                    respHeadersBuf.append(line).append("\r\n");
                    String hk = hkRaw.toLowerCase(Locale.ENGLISH);
                    String hv = line.substring(colon + 1).trim();
                    if ("content-length".equals(hk)) {
                        try {
                            long parsedLen = Long.parseLong(hv);
                            if (parsedLen < 0L) {
                                throw new ProtocolException("negative Content-Length header: " + hv);
                            }
                            contentLength = parsedLen;
                        } catch (NumberFormatException nfe) {
                            throw new ProtocolException("invalid Content-Length header: " + hv);
                        }
                    } else if ("transfer-encoding".equals(hk) && hv.toLowerCase(Locale.ENGLISH).indexOf("chunked") >= 0) {
                        chunked = true;
                    } else if ("location".equals(hk) && location == null) {
                        location = hv;
                    }
                }
                if (!endedHeaders) {
                    throw new ProtocolException("unexpected EOF reading HTTP response headers");
                }
                if (statusCode >= 100 && statusCode < 200 && statusCode != 101) {
                    continue;
                }
                break;
            }

            boolean truncated = false;
            byte[] respBody;
            if ("HEAD".equals(method) || (statusCode >= 100 && statusCode < 200) || statusCode == 204 || statusCode == 304) {
                respBody = new byte[0];
            } else if (chunked) {
                Object[] r = readChunkedBody(bis, sock, deadline, maxBody);
                respBody = (byte[]) r[0];
                truncated = ((Boolean) r[1]).booleanValue();
            } else if (contentLength >= 0L) {
                int toRead = contentLength > (long) maxBody ? maxBody : (int) contentLength;
                truncated = contentLength > (long) maxBody;
                respBody = readFixedBody(bis, sock, deadline, toRead);
            } else {
                Object[] r = readUntilEOF(bis, sock, deadline, maxBody);
                respBody = (byte[]) r[0];
                truncated = ((Boolean) r[1]).booleanValue();
            }

            return new Object[]{
                new Integer(statusCode), statusText, protoVer,
                respHeadersBuf.toString(), respBody, Boolean.valueOf(truncated), location
            };
        } finally {
            if (sock != null) {
                try { sock.close(); } catch (Throwable ignored) {}
            }
        }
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
        if (!any) return null;
        return new String(buf.toByteArray(), "ISO-8859-1");
    }

    private static byte[] readFixedBody(InputStream in, Socket sock, long deadline, int length) throws IOException {
        if (length <= 0) return new byte[0];
        ByteArrayOutputStream out = new ByteArrayOutputStream(length < 65536 ? length : 65536);
        byte[] tmp = new byte[8192];
        int remaining = length;
        while (remaining > 0) {
            sock.setSoTimeout(remainingTimeoutMs(deadline));
            int n = in.read(tmp, 0, remaining < tmp.length ? remaining : tmp.length);
            if (n < 0) {
                throw new ProtocolException("unexpected EOF reading response body");
            }
            out.write(tmp, 0, n);
            remaining -= n;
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
        return new Object[]{out.toByteArray(), Boolean.valueOf(truncated)};
    }

    private static Object[] readChunkedBody(InputStream in, Socket sock, long deadline, int maxBody) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream(4096);
        byte[] tmp = new byte[8192];
        boolean truncated = false;
        int total = 0;
        while (true) {
            String sizeLine = readLine(in, sock, deadline);
            if (sizeLine == null) {
                throw new ProtocolException("unexpected EOF reading chunk size");
            }
            int semi = sizeLine.indexOf(';');
            if (semi >= 0) sizeLine = sizeLine.substring(0, semi);
            sizeLine = sizeLine.trim();
            if (sizeLine.length() == 0) {
                throw new ProtocolException("invalid empty chunk size");
            }
            int chunkSize;
            try {
                chunkSize = Integer.parseInt(sizeLine, 16);
            } catch (NumberFormatException nfe) {
                throw new ProtocolException("invalid chunk size: " + sizeLine);
            }
            if (chunkSize < 0) {
                throw new ProtocolException("negative chunk size: " + sizeLine);
            }
            if (chunkSize == 0) {
                int trailerBytes = 0;
                String trailer;
                while (true) {
                    trailer = readLine(in, sock, deadline);
                    if (trailer == null) {
                        throw new ProtocolException("unexpected EOF reading chunked trailer");
                    }
                    if (trailer.length() == 0) break;
                    trailerBytes += trailer.length() + 2;
                    if (trailerBytes > MAX_HEADER_BYTES) {
                        throw new ProtocolException("HTTP chunked trailers exceed maximum size");
                    }
                }
                break;
            }
            int remaining = chunkSize;
            while (remaining > 0) {
                sock.setSoTimeout(remainingTimeoutMs(deadline));
                int n = in.read(tmp, 0, remaining < tmp.length ? remaining : tmp.length);
                if (n < 0) {
                    throw new ProtocolException("unexpected EOF reading chunk body");
                }
                remaining -= n;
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
            if (term == null) {
                throw new ProtocolException("unexpected EOF after chunk body");
            }
            if (term.length() != 0) {
                throw new ProtocolException("invalid chunk terminator");
            }
        }
        return new Object[]{out.toByteArray(), Boolean.valueOf(truncated)};
    }

    private static List parseHeaders(String raw) {
        List out = new ArrayList();
        if (raw == null || raw.length() == 0) return out;
        String[] lines = raw.split("\r?\n");
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i];
            int colon = line.indexOf(':');
            if (colon <= 0) continue;
            String k = line.substring(0, colon).trim();
            String v = line.substring(colon + 1).trim();
            if (k.length() > 0 && k.indexOf('\r') < 0 && k.indexOf('\n') < 0 && v.indexOf('\r') < 0 && v.indexOf('\n') < 0) {
                out.add(new String[]{k, v});
            }
        }
        return out;
    }

    private static byte[] gzipBytes(byte[] src) {
        try {
            ByteArrayOutputStream baos = new ByteArrayOutputStream(src.length / 2);
            GZIPOutputStream gz = new GZIPOutputStream(baos);
            gz.write(src);
            gz.close();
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

    private static int clamp(int v, int lo, int hi) {
        return v < lo ? lo : (v > hi ? hi : v);
    }

    private static String argStr(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            if (b.length == 0) return def;
            try { return new String(b, "UTF-8"); } catch (Throwable ignored) { return new String(b); }
        }
        String s = String.valueOf(v);
        return s.length() > 0 ? s : def;
    }

    private static byte[] argBytes(Map args, String key) {
        Object v = args.get(key);
        if (v == null) return new byte[0];
        if (v instanceof byte[]) return (byte[]) v;
        String s = String.valueOf(v);
        try { return s.getBytes("UTF-8"); } catch (Throwable ignored) { return s.getBytes(); }
    }

    private static int argInt(Map args, String key, int def) {
        Object v = args.get(key);
        if (v instanceof Number) return ((Number) v).intValue();
        String s = argStr(args, key, "").trim();
        if (s.length() == 0) return def;
        try { return Integer.parseInt(s); } catch (Throwable ignored) { return def; }
    }

    private static void putStr(Map out, boolean nativeTypes, String key, String val) {
        if (nativeTypes) {
            out.put(key, val);
            return;
        }
        try { out.put(key, val.getBytes("UTF-8")); } catch (Throwable ignored) { out.put(key, val.getBytes()); }
    }

    private static void setErr(Map out, boolean nativeTypes, String code, String msg) {
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "error_code", code);
        putStr(out, nativeTypes, "error_message", msg != null ? msg : code);
    }
}
