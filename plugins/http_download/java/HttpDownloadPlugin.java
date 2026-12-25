import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
import java.lang.reflect.Method;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.URI;
import java.net.URISyntaxException;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.security.cert.Certificate;
import java.security.cert.X509Certificate;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Collections;
import java.util.Date;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.TimeZone;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import javax.net.ssl.HostnameVerifier;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLSession;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;
import javax.net.ssl.TrustManager;
import javax.net.ssl.X509TrustManager;

public final class HttpDownloadPlugin implements Runnable, X509TrustManager, HostnameVerifier {
    private static final int MAX_ACTIVE_TASKS = 8;
    private static final int MAX_TERMINAL_TASKS = 100;
    private static final int MAX_EVENTS = 200;
    private static final int MAX_URL_BYTES = 8192;
    private static final int MAX_PATH_BYTES = 4096;
    private static final int MAX_HEADER_BYTES = 64 * 1024;
    private static final int MAX_HEADER_LINES = 128;
    private static final int MAX_RESPONSE_HEADER_BYTES = 128 * 1024;
    private static final int MAX_RESPONSE_HEADER_LINE = 16 * 1024;
    private static final long MAX_SAFE_INTEGER = 9007199254740991L;
    private static final int DEFAULT_SLICE_BYTES = 4 * 1024 * 1024;
    private static final int DEFAULT_SLICE_MS = 15000;
    private static final int BUFFER_SIZE = 64 * 1024;
    private static final String ERR_SEPARATOR = "\u0001";
    private static final Pattern CONTENT_RANGE_PATTERN =
        Pattern.compile("^bytes\\s+(\\d+)-(\\d+)/(\\d+|\\*)$", Pattern.CASE_INSENSITIVE);
    private static final Pattern HEADER_NAME_PATTERN =
        Pattern.compile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$");
    private static final Pattern TASK_ID_PATTERN =
        Pattern.compile("^[A-Za-z0-9_-]{1,64}$");

    private final Map tasks = new LinkedHashMap();
    private final Map runtimes = new LinkedHashMap();
    private final Map threadTaskIds = new LinkedHashMap();
    private long threadSeq = 0L;
    private final Object taskLock = new Object();
    private final SecureRandom random = new SecureRandom();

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
        if ("close".equals(action)) {
            closePlugin();
            return true;
        }
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            Map out = (Map) ctx[2];
            boolean nativeTypes = !(out instanceof Hashtable);
            handleExec((Map) ctx[1], out, nativeTypes);
            return true;
        }
        return false;
    }

    public void run() {
        String threadName = Thread.currentThread().getName();
        String taskID;
        synchronized (taskLock) {
            taskID = (String) threadTaskIds.remove(threadName);
        }
        if (taskID == null) taskID = threadName;
        executeBackgroundThread(taskID);
    }

    private void handleExec(Map args, Map out, boolean nativeTypes) {
        try {
            Map params = parseParams(args, null);
            String action = (String) params.get("action");
            if ("probe".equals(action)) {
                fillProbeResponse(runProbe(params), out, nativeTypes);
                return;
            }
            if ("start".equals(action)) {
                Map result = runStart(params);
                Map task = (Map) result.get("task");
                Map fields = flatFields(task);
                if (Boolean.TRUE.equals(result.get("failed"))) {
                    fields.put("ok", "0");
                    fields.put("error_code", stringValue(result.get("code")));
                    fields.put("error_message", stringValue(result.get("message")));
                }
                copyFields(fields, out, nativeTypes);
                return;
            }
            if ("status".equals(action)) {
                fillFlatResponse(runStatus(params), out, nativeTypes);
                return;
            }
            if ("cancel".equals(action)) {
                fillFlatResponse(runCancel(params), out, nativeTypes);
                return;
            }
            if ("list".equals(action)) {
                fillListResponse(params, out, nativeTypes);
                return;
            }
            throw dlError("invalid_argument", "unsupported action: " + action);
        } catch (Throwable err) {
            fillErrorResponse(out, nativeTypes, codeOf(err), messageOf(err), null, null);
        }
    }

    private void closePlugin() {
        List active = new ArrayList();
        synchronized (taskLock) {
            for (Object item : tasks.values()) {
                Map task = (Map) item;
                if (isActiveStatus(stringValue(task.get("status")))) active.add(task);
            }
        }
        for (Object item : active) {
            Map task = (Map) item;
            String id = stringValue(task.get("id"));
            String now = nowISO();
            synchronized (task) {
                task.put("status", "failed");
                task.put("error_code", "interrupted");
                task.put("error_message", "download interrupted by plugin unload");
                task.put("can_retry", Boolean.TRUE);
                task.put("finished_at", now);
                task.put("updated_at", now);
                task.put("speed_bytes_per_sec", Long.valueOf(0L));
            }
            addEvent(task, "error", "interrupt", "download interrupted by plugin unload", mapOf("error_code", "interrupted"));
            Map runtime = getRuntime(id);
            if (runtime != null) {
                synchronized (runtime) {
                    runtime.put("closeRequested", Boolean.TRUE);
                    closeRuntimeSocket(runtime);
                }
            }
        }
        pruneTerminalTasks();
    }

    private static RuntimeException dlError(String code, String message) {
        return new RuntimeException(code + ERR_SEPARATOR + (message == null ? code : message));
    }

    private static String codeOf(Throwable err) {
        if (err == null) return "io_error";
        String raw = err.getMessage();
        if (raw != null) {
            int idx = raw.indexOf(ERR_SEPARATOR);
            if (idx > 0) return raw.substring(0, idx);
        }
        if (err instanceof SocketTimeoutException) return "timeout";
        String name = err.getClass().getName();
        if (name.indexOf("SSL") >= 0 || name.indexOf("Cert") >= 0) return "tls_failed";
        if (err instanceof IOException) return "network_error";
        return "io_error";
    }

    private static String messageOf(Throwable err) {
        if (err == null) return "";
        String message = err.getMessage();
        if (message == null || message.length() == 0) return err.getClass().getSimpleName();
        int idx = message.indexOf(ERR_SEPARATOR);
        if (idx >= 0) return message.substring(idx + 1);
        return message;
    }

    private static boolean isActiveStatus(String status) {
        return "queued".equals(status) || "running".equals(status) || "canceling".equals(status);
    }

    private static boolean isTerminalStatus(String status) {
        return "completed".equals(status) || "failed".equals(status) || "canceled".equals(status);
    }

    private static boolean isRedirectStatus(int status) {
        return status == 301 || status == 302 || status == 303 || status == 307 || status == 308;
    }

    private static String nowISO() {
        SimpleDateFormat fmt = new SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'", Locale.ENGLISH);
        fmt.setTimeZone(TimeZone.getTimeZone("UTC"));
        return fmt.format(new Date());
    }

    private static long parseISODate(String value) {
        if (value == null || value.length() == 0) return 0L;
        try {
            SimpleDateFormat fmt = new SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'", Locale.ENGLISH);
            fmt.setTimeZone(TimeZone.getTimeZone("UTC"));
            return fmt.parse(value).getTime();
        } catch (Throwable ignored) {
            return 0L;
        }
    }

    private static String stringValue(Object value) {
        if (value == null) return "";
        if (value instanceof byte[]) {
            try {
                return new String((byte[]) value, "UTF-8");
            } catch (Throwable ignored) {
                return new String((byte[]) value);
            }
        }
        return String.valueOf(value);
    }

    private static long longValue(Object value) {
        if (value instanceof Number) return ((Number) value).longValue();
        try {
            return Long.parseLong(stringValue(value).trim());
        } catch (Throwable ignored) {
            return 0L;
        }
    }

    private static int intValue(Object value) {
        long number = longValue(value);
        if (number > Integer.MAX_VALUE) return Integer.MAX_VALUE;
        if (number < Integer.MIN_VALUE) return Integer.MIN_VALUE;
        return (int) number;
    }

    private static boolean boolValue(Object value) {
        if (value instanceof Boolean) return ((Boolean) value).booleanValue();
        String text = stringValue(value).trim().toLowerCase(Locale.ENGLISH);
        return "1".equals(text) || "true".equals(text) || "yes".equals(text);
    }

    private static Map mapOf(Object... pairs) {
        Map out = new LinkedHashMap();
        for (int i = 0; i + 1 < pairs.length; i += 2) {
            out.put(pairs[i], pairs[i + 1]);
        }
        return out;
    }

    private static List newList() {
        return new ArrayList();
    }

    private static boolean isWindows() {
        return File.separatorChar == '\\';
    }

    private static int utf8Length(String value) {
        if (value == null) return 0;
        try {
            return value.getBytes("UTF-8").length;
        } catch (Throwable ignored) {
            return value.getBytes().length;
        }
    }

    private static byte[] utf8(String value) {
        try {
            return value.getBytes("UTF-8");
        } catch (Throwable ignored) {
            return value.getBytes();
        }
    }

    private static String argStr(Map args, String key, String def) {
        if (args == null || !args.containsKey(key)) return def;
        Object value = args.get(key);
        if (value == null) return def;
        String text = stringValue(value);
        return text.length() == 0 ? def : text;
    }

    private static boolean argPresent(Map args, String key) {
        if (args == null || !args.containsKey(key)) return false;
        return stringValue(args.get(key)).trim().length() > 0;
    }

    private static boolean parseBoolArg(Map args, String key, boolean def) {
        if (args == null || !args.containsKey(key)) return def;
        String value = stringValue(args.get(key)).trim().toLowerCase(Locale.ENGLISH);
        if (value.length() == 0) return def;
        if ("1".equals(value) || "true".equals(value)) return true;
        if ("0".equals(value) || "false".equals(value)) return false;
        throw dlError("invalid_argument", key + " must be a boolean");
    }

    private static long parseInt64Arg(Map args, String key, long def, long min, long max) {
        if (args == null || !args.containsKey(key)) return def;
        String value = stringValue(args.get(key)).trim();
        if (value.length() == 0) return def;
        long number;
        try {
            number = Long.parseLong(value);
        } catch (Throwable ignored) {
            throw dlError("invalid_argument", key + " must be an integer");
        }
        if (number < min || number > max) {
            throw dlError("invalid_argument", key + " must be between " + min + " and " + max);
        }
        return number;
    }

    private static int parseIntArg(Map args, String key, int def, int min, int max) {
        long value = parseInt64Arg(args, key, def, min, max);
        return (int) value;
    }

    private static byte[] base64Encode(byte[] input) {
        char[] table = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
        int outLen = ((input.length + 2) / 3) * 4;
        StringBuilder out = new StringBuilder(outLen);
        for (int i = 0; i < input.length; i += 3) {
            int b0 = input[i] & 255;
            int b1 = i + 1 < input.length ? input[i + 1] & 255 : 0;
            int b2 = i + 2 < input.length ? input[i + 2] & 255 : 0;
            out.append(table[b0 >> 2]);
            out.append(table[((b0 & 3) << 4) | (b1 >> 4)]);
            out.append(i + 1 < input.length ? table[((b1 & 15) << 2) | (b2 >> 6)] : '=');
            out.append(i + 2 < input.length ? table[b2 & 63] : '=');
        }
        return utf8(out.toString());
    }

    private static String hex(byte[] bytes) {
        char[] digits = "0123456789abcdef".toCharArray();
        char[] out = new char[bytes.length * 2];
        for (int i = 0; i < bytes.length; i++) {
            int value = bytes[i] & 255;
            out[i * 2] = digits[value >>> 4];
            out[i * 2 + 1] = digits[value & 15];
        }
        return new String(out);
    }

    private static Map parseParams(Map args, String actionOverride) {
        String action = actionOverride == null ? argStr(args, "action", "start") : actionOverride;
        action = action.trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "start";
        if (!"start".equals(action) && !"probe".equals(action) && !"status".equals(action)
            && !"cancel".equals(action) && !"list".equals(action)) {
            throw dlError("invalid_argument", "unsupported action: " + action);
        }
        Map params = new LinkedHashMap();
        params.put("action", action);
        params.put("taskID", argStr(args, "task_id", "").trim());
        params.put("url", argStr(args, "url", ""));
        params.put("destPath", argStr(args, "dest_path", ""));
        params.put("overwrite", Boolean.valueOf(parseBoolArg(args, "overwrite", false)));
        params.put("createParents", Boolean.valueOf(parseBoolArg(args, "create_parents", false)));
        params.put("followRedirects", Boolean.valueOf(parseBoolArg(args, "follow_redirects", true)));
        params.put("maxRedirects", Integer.valueOf(parseIntArg(args, "max_redirects", 5, 0, 10)));
        params.put("connectTimeoutMS", Integer.valueOf(parseIntArg(args, "connect_timeout_ms", 10000, 500, 30000)));
        params.put("readTimeoutMS", Integer.valueOf(parseIntArg(args, "read_timeout_ms", 30000, 500, 30000)));
        params.put("verifyTLS", Boolean.valueOf(parseBoolArg(args, "verify_tls", true)));
        params.put("proxyURL", argStr(args, "proxy_url", "").trim());
        params.put("proxyUsername", argStr(args, "proxy_username", ""));
        params.put("proxyPassword", argStr(args, "proxy_password", ""));
        params.put("maxBytes", Long.valueOf(parseInt64Arg(args, "max_bytes", 0L, 0L, MAX_SAFE_INTEGER)));
        params.put("expectedSHA256", normalizeSHA256(argStr(args, "expected_sha256", "")));
        params.put("resume", Boolean.valueOf(parseBoolArg(args, "resume", false)));
        params.put("restart", Boolean.valueOf(parseBoolArg(args, "restart", false)));
        params.put("resumeETag", argStr(args, "resume_etag", ""));
        params.put("resumeLastModified", argStr(args, "resume_last_modified", ""));
        params.put("expectedTotalBytes", Long.valueOf(parseInt64Arg(args, "expected_total_bytes", 0L, 0L, MAX_SAFE_INTEGER)));
        params.put("sliceBytes", Long.valueOf(parseInt64Arg(args, "slice_bytes", (long) DEFAULT_SLICE_BYTES, 1L, 64L * 1024L * 1024L)));
        params.put("sliceMS", Integer.valueOf(parseIntArg(args, "slice_ms", DEFAULT_SLICE_MS, 1, 30000)));
        params.put("chunked", Boolean.valueOf(argPresent(args, "slice_bytes") || argPresent(args, "slice_ms")));
        List headers = normalizeHeaders(argStr(args, "headers", ""));
        params.put("headers", headers);
        params.put("headersRaw", argStr(args, "headers", ""));
        List allowedRoots = parseAllowedRoots(argStr(args, "allowed_roots", ""));
        params.put("allowedRoots", allowedRoots);

        if (boolValue(params.get("resume")) && boolValue(params.get("restart"))) {
            throw dlError("invalid_argument", "resume and restart cannot both be enabled");
        }
        String taskID = (String) params.get("taskID");
        if (taskID.length() > 0) validateTaskID(taskID);
        if ("status".equals(action) || "cancel".equals(action)) {
            if (taskID.length() == 0) throw dlError("invalid_argument", "task_id is required");
            validateDestPath((String) params.get("destPath"));
        }
        if ("start".equals(action) || "probe".equals(action)) {
            validateURL((String) params.get("url"));
            validateProxy((String) params.get("proxyURL"));
            String proxyUser = (String) params.get("proxyUsername");
            String proxyPass = (String) params.get("proxyPassword");
            if (proxyUser.indexOf('\r') >= 0 || proxyUser.indexOf('\n') >= 0
                || proxyPass.indexOf('\r') >= 0 || proxyPass.indexOf('\n') >= 0) {
                throw dlError("invalid_argument", "proxy credentials contain CR or LF");
            }
        }
        if ("start".equals(action)) {
            validateDestPath((String) params.get("destPath"));
        }
        if ("start".equals(action) || "status".equals(action) || "cancel".equals(action)) {
            if (allowedRoots.size() > 0) {
                String destCanonical = canonicalAllowMissing((String) params.get("destPath"));
                List canonicalRoots = newList();
                for (int i = 0; i < allowedRoots.size(); i++) {
                    canonicalRoots.add(canonicalAllowMissing((String) allowedRoots.get(i)));
                }
                if (!withinAnyRoot(destCanonical, canonicalRoots)) {
                    throw dlError("path_outside_allowed_roots", "destination path is outside allowed_roots");
                }
            }
        }
        return params;
    }

    private static List normalizeHeaders(String raw) {
        List entries = newList();
        if (raw == null || raw.length() == 0) return entries;
        if (utf8Length(raw) > MAX_HEADER_BYTES) throw dlError("invalid_argument", "headers exceed 64 KiB");
        String normalized = raw.replace("\r\n", "\n");
        if (normalized.indexOf('\r') >= 0) {
            throw dlError("invalid_argument", "headers contain a bare carriage return");
        }
        String[] lines = normalized.split("\n", -1);
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i];
            if (line.length() == 0) continue;
            if (entries.size() >= MAX_HEADER_LINES) throw dlError("invalid_argument", "headers exceed 128 lines");
            int colon = line.indexOf(':');
            if (colon <= 0) throw dlError("invalid_argument", "invalid header line: " + line);
            String name = line.substring(0, colon).trim();
            String value = line.substring(colon + 1).trim();
            if (!HEADER_NAME_PATTERN.matcher(name).matches()) {
                throw dlError("invalid_argument", "invalid header name: " + name);
            }
            String lower = name.toLowerCase(Locale.ENGLISH);
            if ("host".equals(lower) || "range".equals(lower) || "if-range".equals(lower)
                || "accept-encoding".equals(lower) || "proxy-authorization".equals(lower)
                || "proxy-connection".equals(lower) || "connection".equals(lower)
                || "content-length".equals(lower) || "transfer-encoding".equals(lower)
                || "expect".equals(lower) || "te".equals(lower) || "upgrade".equals(lower)) {
                throw dlError("invalid_argument", "header is reserved: " + name);
            }
            for (int j = 0; j < value.length(); j++) {
                char ch = value.charAt(j);
                if (ch == '\t') continue;
                if (ch < 32 || ch == 127) {
                    throw dlError("invalid_argument", "header contains control characters: " + name);
                }
            }
            Map entry = new LinkedHashMap();
            entry.put("name", name);
            entry.put("value", value);
            entries.add(entry);
        }
        return entries;
    }

    private static URI validateURL(String raw) {
        if (raw == null || raw.length() == 0) throw dlError("invalid_argument", "url is required");
        if (utf8Length(raw) > MAX_URL_BYTES) throw dlError("invalid_argument", "url exceeds 8192 bytes");
        for (int i = 0; i < raw.length(); i++) {
            char ch = raw.charAt(i);
            if (Character.isISOControl(ch) || Character.isWhitespace(ch) || Character.isSpaceChar(ch)) {
                throw dlError("invalid_argument", "url contains control characters or whitespace");
            }
        }
        URI uri;
        try {
            uri = new URI(raw);
        } catch (URISyntaxException err) {
            throw dlError("invalid_argument", "invalid URL: " + messageOf(err));
        }
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ENGLISH);
        if (!"http".equals(scheme) && !"https".equals(scheme)) {
            throw dlError("invalid_argument", "unsupported URL scheme: " + scheme);
        }
        if (uri.getHost() == null || uri.getHost().length() == 0) {
            throw dlError("invalid_argument", "URL host is required");
        }
        if (uri.getRawUserInfo() != null) {
            throw dlError("invalid_argument", "URL userinfo is not supported");
        }
        if (uri.isOpaque()) throw dlError("invalid_argument", "opaque URL is not supported");
        int port = uri.getPort();
        if (port != -1 && (port < 1 || port > 65535)) {
            throw dlError("invalid_argument", "URL port must be between 1 and 65535");
        }
        return uri;
    }

    private static URI validateProxy(String raw) {
        if (raw == null || raw.length() == 0) return null;
        if (utf8Length(raw) > MAX_URL_BYTES) throw dlError("invalid_argument", "proxy_url exceeds 8192 bytes");
        for (int i = 0; i < raw.length(); i++) {
            char ch = raw.charAt(i);
            if (Character.isISOControl(ch) || Character.isWhitespace(ch) || Character.isSpaceChar(ch)) {
                throw dlError("invalid_argument", "proxy_url contains control characters or whitespace");
            }
        }
        URI uri;
        try {
            uri = new URI(raw);
        } catch (URISyntaxException err) {
            throw dlError("invalid_argument", "invalid proxy_url: " + messageOf(err));
        }
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ENGLISH);
        if (!"http".equals(scheme)) throw dlError("invalid_argument", "proxy_url must use http://");
        if (uri.getHost() == null || uri.getHost().length() == 0) {
            throw dlError("invalid_argument", "proxy_url host is required");
        }
        if (uri.getRawUserInfo() != null) {
            throw dlError("invalid_argument", "proxy_url userinfo is not supported; use proxy_username and proxy_password");
        }
        String path = uri.getRawPath();
        if (path != null && path.length() > 0 && !"/".equals(path)) {
            throw dlError("invalid_argument", "proxy_url must not contain a path, query, or fragment");
        }
        if (uri.getRawQuery() != null || uri.getRawFragment() != null) {
            throw dlError("invalid_argument", "proxy_url must not contain a path, query, or fragment");
        }
        int port = uri.getPort();
        if (port == -1) throw dlError("invalid_argument", "proxy_url requires an explicit port");
        if (port < 1 || port > 65535) throw dlError("invalid_argument", "proxy_url port is invalid");
        return uri;
    }

    private static String normalizeSHA256(String raw) {
        String value = raw == null ? "" : raw.trim().toLowerCase(Locale.ENGLISH);
        if (value.length() == 0) return "";
        boolean valid = value.length() == 64;
        for (int i = 0; valid && i < value.length(); i++) {
            char ch = value.charAt(i);
            if (!((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f'))) valid = false;
        }
        if (!valid) throw dlError("invalid_argument", "expected_sha256 must contain 64 hexadecimal characters");
        return value;
    }

    private static boolean containsControl(String value) {
        if (value == null) return false;
        for (int i = 0; i < value.length(); i++) {
            if (Character.isISOControl(value.charAt(i))) return true;
        }
        return false;
    }

    private static boolean isWindowsAbsolute(String value) {
        if (value == null || value.length() == 0) return false;
        if (isUNCWindowsPath(value)) return true;
        return value.length() >= 3
            && ((value.charAt(0) >= 'a' && value.charAt(0) <= 'z')
                || (value.charAt(0) >= 'A' && value.charAt(0) <= 'Z'))
            && value.charAt(1) == ':'
            && (value.charAt(2) == '\\' || value.charAt(2) == '/');
    }

    private static boolean isUNCWindowsPath(String value) {
        if (!(value.startsWith("\\\\") || value.startsWith("//"))) return false;
        String rest = value.substring(2).replace('\\', '/');
        int first = rest.indexOf('/');
        if (first <= 0) return false;
        int second = rest.indexOf('/', first + 1);
        return second < 0 ? rest.length() > first + 1 : second > first + 1;
    }

    private static void validateWindowsSegment(String part) {
        if (part == null || part.length() == 0) return;
        if (".".equals(part) || "..".equals(part)) {
            throw dlError("invalid_path", "dest_path must not contain dot traversal segments");
        }
        if (part.indexOf('<') >= 0 || part.indexOf('>') >= 0 || part.indexOf(':') >= 0
            || part.indexOf('"') >= 0 || part.indexOf('|') >= 0 || part.indexOf('?') >= 0
            || part.indexOf('*') >= 0 || part.endsWith(".") || part.endsWith(" ")) {
            throw dlError("invalid_path", "dest_path contains characters or suffixes invalid on Windows");
        }
        String stem = part;
        int dot = stem.indexOf('.');
        if (dot >= 0) stem = stem.substring(0, dot);
        stem = stem.trim().toUpperCase(Locale.ENGLISH);
        if ("CON".equals(stem) || "PRN".equals(stem) || "AUX".equals(stem) || "NUL".equals(stem)
            || (stem.length() == 4 && (stem.startsWith("COM") || stem.startsWith("LPT"))
                && stem.charAt(3) >= '1' && stem.charAt(3) <= '9')) {
            throw dlError("invalid_path", "dest_path uses a reserved Windows filename");
        }
    }

    private static void validateDestPath(String raw) {
        if (raw == null || raw.length() == 0) throw dlError("invalid_path", "dest_path is required");
        if (utf8Length(raw) > MAX_PATH_BYTES) throw dlError("invalid_path", "dest_path exceeds 4096 bytes");
        if (containsControl(raw)) throw dlError("invalid_path", "dest_path contains control characters");
        if (raw.endsWith("/") || (isWindows() && raw.endsWith("\\"))) {
            throw dlError("invalid_path", "dest_path must name a file");
        }
        boolean absolute = isWindows() ? isWindowsAbsolute(raw) : raw.startsWith("/");
        if (!absolute) throw dlError("invalid_path", "dest_path must be absolute");
        if (isWindows()) {
            String normalized = raw.replace('/', '\\');
            String remainder;
            if (normalized.length() >= 3
                && ((normalized.charAt(0) >= 'a' && normalized.charAt(0) <= 'z')
                    || (normalized.charAt(0) >= 'A' && normalized.charAt(0) <= 'Z'))
                && normalized.charAt(1) == ':' && normalized.charAt(2) == '\\') {
                remainder = normalized.substring(3);
            } else if (normalized.startsWith("\\\\")) {
                String after = normalized.substring(2);
                int first = after.indexOf('\\');
                if (first <= 0) throw dlError("invalid_path", "dest_path must name a file");
                String server = after.substring(0, first);
                int second = after.indexOf('\\', first + 1);
                if (second <= first + 1) throw dlError("invalid_path", "dest_path must name a file");
                String share = after.substring(first + 1, second);
                validateWindowsSegment(server);
                validateWindowsSegment(share);
                remainder = after.substring(second + 1);
            } else {
                throw dlError("invalid_path", "dest_path must be absolute");
            }
            while (remainder.startsWith("\\")) remainder = remainder.substring(1);
            if (remainder.length() == 0) throw dlError("invalid_path", "dest_path must name a file");
            String[] parts = remainder.split("\\\\+");
            for (int i = 0; i < parts.length; i++) {
                validateWindowsSegment(parts[i]);
            }
        } else {
            String[] parts = raw.split("/+");
            for (int i = 0; i < parts.length; i++) {
                String part = parts[i];
                if (part.length() == 0) continue;
                if (".".equals(part) || "..".equals(part)) {
                    throw dlError("invalid_path", "dest_path must not contain dot traversal segments");
                }
            }
        }
        String base = baseName(raw);
        if (base.length() == 0 || ".".equals(base) || "..".equals(base)
            || "/".equals(base) || "\\".equals(base)) {
            throw dlError("invalid_path", "dest_path must name a file");
        }
    }

    private static String baseName(String raw) {
        String trimmed = raw;
        while (trimmed.length() > 1 && (trimmed.endsWith("/") || trimmed.endsWith("\\"))) {
            trimmed = trimmed.substring(0, trimmed.length() - 1);
        }
        int slash = trimmed.lastIndexOf('/');
        int backslash = trimmed.lastIndexOf('\\');
        int idx = slash > backslash ? slash : backslash;
        return idx < 0 ? trimmed : trimmed.substring(idx + 1);
    }

    private static List parseAllowedRoots(String raw) {
        List roots = newList();
        if (raw == null || raw.length() == 0) return roots;
        String normalized = raw.replace("\r\n", "\n");
        if (normalized.indexOf('\r') >= 0) {
            throw dlError("invalid_argument", "allowed_roots contains a bare carriage return");
        }
        String[] lines = normalized.split("\n", -1);
        for (int i = 0; i < lines.length; i++) {
            String root = lines[i].trim();
            if (root.length() == 0) continue;
            if (utf8Length(root) > MAX_PATH_BYTES || containsControl(root)) {
                throw dlError("invalid_argument", "allowed root is invalid: " + root);
            }
            boolean absolute = isWindows() ? isWindowsAbsolute(root) : root.startsWith("/");
            if (!absolute) throw dlError("invalid_argument", "allowed root must be absolute: " + root);
            roots.add(root);
        }
        return roots;
    }

    private static String canonicalAllowMissing(String target) {
        File current = new File(target).getAbsoluteFile();
        List tail = newList();
        for (int i = 0; i < 128; i++) {
            if (current.exists() || pathExistsNoFollow(current)) {
                try {
                    String real = current.getCanonicalPath();
                    for (int j = tail.size() - 1; j >= 0; j--) {
                        real = new File(real, (String) tail.get(j)).getPath();
                    }
                    return real;
                } catch (Throwable ignored) {
                    return current.getAbsolutePath();
                }
            }
            File parent = current.getParentFile();
            if (parent == null) break;
            String name = current.getName();
            if (name.length() > 0) tail.add(name);
            current = parent;
        }
        try {
            return new File(target).getCanonicalPath();
        } catch (Throwable ignored) {
            return new File(target).getAbsolutePath();
        }
    }

    private static String comparablePath(String value) {
        String normalized = value == null ? "" : (isWindows() ? value.replace('\\', '/') : value);
        while (normalized.length() > 1 && normalized.endsWith("/")) {
            normalized = normalized.substring(0, normalized.length() - 1);
        }
        if (isWindows()) {
            normalized = normalized.toLowerCase(Locale.ENGLISH);
            if (normalized.length() == 2 && normalized.charAt(1) == ':') normalized = normalized + "/";
        }
        return normalized;
    }

    private static boolean withinRoot(String candidate, String root) {
        String child = comparablePath(candidate);
        String parent = comparablePath(root);
        if (child.length() == 0 || parent.length() == 0) return false;
        if (child.equals(parent)) return true;
        String prefix = parent.endsWith("/") ? parent : parent + "/";
        return child.startsWith(prefix);
    }

    private static boolean withinAnyRoot(String candidate, List roots) {
        if (roots == null) return false;
        for (int i = 0; i < roots.size(); i++) {
            if (withinRoot(candidate, (String) roots.get(i))) return true;
        }
        return false;
    }

    private static String partPath(String destPath, String taskID) {
        File dest = new File(destPath);
        File parent = dest.getParentFile();
        String name = ".httpdl-" + taskID + ".part";
        if (parent == null) return name;
        return new File(parent, name).getPath();
    }

    private static void validateTaskID(String taskID) {
        if (taskID == null || !TASK_ID_PATTERN.matcher(taskID).matches()) {
            throw dlError("invalid_argument", "task_id must match [A-Za-z0-9_-]{1,64}");
        }
    }

    private String generateTaskID() {
        byte[] bytes = new byte[12];
        random.nextBytes(bytes);
        return "httpdl_" + hex(bytes);
    }

    private static Object nioPath(String path) {
        try {
            Class pathsClass = Class.forName("java.nio.file.Paths");
            Method get = pathsClass.getMethod("get", new Class[]{String.class, String[].class});
            return get.invoke(null, new Object[]{path, new String[0]});
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object[] linkOptionsNoFollow() {
        try {
            Class linkOption = Class.forName("java.nio.file.LinkOption");
            Object noFollow = linkOption.getField("NOFOLLOW_LINKS").get(null);
            Object array = Array.newInstance(linkOption, 1);
            Array.set(array, 0, noFollow);
            return new Object[]{array};
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static boolean pathExistsNoFollow(File file) {
        Object path = nioPath(file.getPath());
        if (path != null) {
            try {
                Object[] options = linkOptionsNoFollow();
                if (options != null) {
                    Class filesClass = Class.forName("java.nio.file.Files");
                    Class pathClass = Class.forName("java.nio.file.Path");
                    Method exists = filesClass.getMethod("exists", new Class[]{pathClass, options[0].getClass()});
                    Object result = exists.invoke(null, new Object[]{path, options[0]});
                    return Boolean.TRUE.equals(result);
                }
            } catch (Throwable ignored) {}
        }
        return file.exists();
    }

    private static boolean isSymbolicLink(File file) {
        Object path = nioPath(file.getPath());
        if (path != null) {
            try {
                Class filesClass = Class.forName("java.nio.file.Files");
                Class pathClass = Class.forName("java.nio.file.Path");
                Object result = filesClass.getMethod("isSymbolicLink", new Class[]{pathClass}).invoke(null, new Object[]{path});
                return Boolean.TRUE.equals(result);
            } catch (Throwable ignored) {}
        }
        try {
            if (!file.exists() || file.getParentFile() == null) return false;
            String canonical = file.getCanonicalPath();
            String expected = new File(file.getParentFile().getCanonicalPath(), file.getName()).getPath();
            return !comparablePath(canonical).equals(comparablePath(expected));
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static Map destinationContext(Map params, boolean forStart) {
        String destRaw = (String) params.get("destPath");
        String taskID = (String) params.get("taskID");
        boolean createParents = boolValue(params.get("createParents"));
        boolean overwrite = boolValue(params.get("overwrite"));
        List roots = (List) params.get("allowedRoots");
        List canonicalRoots = newList();
        if (roots != null) {
            for (int i = 0; i < roots.size(); i++) {
                canonicalRoots.add(canonicalAllowMissing((String) roots.get(i)));
            }
        }
        File literal = new File(destRaw).getAbsoluteFile();
        String literalPath = literal.getPath();
        if (canonicalRoots.size() > 0 && !withinAnyRoot(canonicalAllowMissing(literalPath), canonicalRoots)) {
            throw dlError("path_outside_allowed_roots", "destination path is outside allowed_roots");
        }
        String base = literal.getName();
        File parentLiteral = literal.getParentFile();
        if (parentLiteral == null) throw dlError("invalid_path", "destination parent is invalid");
        if (!parentLiteral.exists()) {
            if (!forStart || !createParents) {
                if (forStart) throw dlError("path_not_found", "destination parent does not exist");
                String parentMissing = canonicalAllowMissing(parentLiteral.getPath());
                String missingDest = new File(parentMissing, base).getPath();
                return mapOf(
                    "destPath", missingDest,
                    "parentDir", parentMissing,
                    "partPath", partPath(missingDest, taskID),
                    "parentExists", Boolean.FALSE
                );
            }
            if (!parentLiteral.mkdirs() && !parentLiteral.isDirectory()) {
                throw dlError("io_error", "failed to create destination parent directory");
            }
        }
        if (!parentLiteral.isDirectory()) {
            throw dlError("invalid_path", "destination parent is not a directory");
        }
        String parentCanonical;
        try {
            parentCanonical = parentLiteral.getCanonicalPath();
        } catch (Throwable err) {
            throw dlError("io_error", "failed to resolve destination parent: " + messageOf(err));
        }
        if (canonicalRoots.size() > 0 && !withinAnyRoot(parentCanonical, canonicalRoots)) {
            throw dlError("path_outside_allowed_roots", "destination parent is outside allowed_roots");
        }
        String effectiveDest = new File(parentCanonical, base).getPath();
        if (canonicalRoots.size() > 0 && !withinAnyRoot(effectiveDest, canonicalRoots)) {
            throw dlError("path_outside_allowed_roots", "resolved destination path is outside allowed_roots");
        }
        File destFile = new File(effectiveDest);
        if (forStart && pathExistsNoFollow(destFile)) {
            if (isSymbolicLink(destFile)) throw dlError("invalid_path", "destination path is a symbolic link");
            if (!destFile.isFile()) throw dlError("invalid_path", "destination path is not a regular file");
            if (!overwrite) throw dlError("already_exists", "destination file already exists: " + effectiveDest);
        }
        String part = partPath(effectiveDest, taskID);
        File partFile = new File(part);
        if (pathExistsNoFollow(partFile)) {
            if (isSymbolicLink(partFile)) throw dlError("invalid_path", "part path is a symbolic link");
            if (!partFile.isFile()) throw dlError("invalid_path", "part path is not a regular file");
            if (canonicalRoots.size() > 0 && !withinAnyRoot(canonicalAllowMissing(part), canonicalRoots)) {
                throw dlError("path_outside_allowed_roots", "part path is outside allowed_roots");
            }
        }
        return mapOf(
            "destPath", effectiveDest,
            "parentDir", parentCanonical,
            "partPath", part,
            "parentExists", Boolean.TRUE
        );
    }

    private static String jsonEscape(String value) {
        if (value == null) return "\"\"";
        StringBuilder out = new StringBuilder(value.length() + 16);
        out.append('"');
        for (int i = 0; i < value.length(); i++) {
            char ch = value.charAt(i);
            if (ch == '"') out.append("\\\"");
            else if (ch == '\\') out.append("\\\\");
            else if (ch == '\b') out.append("\\b");
            else if (ch == '\f') out.append("\\f");
            else if (ch == '\n') out.append("\\n");
            else if (ch == '\r') out.append("\\r");
            else if (ch == '\t') out.append("\\t");
            else if (ch < 32 || (ch >= 127 && ch <= 159)) {
                out.append("\\u");
                String hexValue = Integer.toHexString(ch);
                for (int pad = hexValue.length(); pad < 4; pad++) out.append('0');
                out.append(hexValue);
            } else {
                out.append(ch);
            }
        }
        out.append('"');
        return out.toString();
    }

    private static String toJSON(Object value) {
        if (value == null) return "null";
        if (value instanceof String) return jsonEscape((String) value);
        if (value instanceof Boolean) return ((Boolean) value).booleanValue() ? "true" : "false";
        if (value instanceof Number) return String.valueOf(((Number) value).longValue());
        if (value instanceof Map) {
            Map map = (Map) value;
            StringBuilder out = new StringBuilder();
            out.append('{');
            boolean first = true;
            for (Object item : map.entrySet()) {
                Map.Entry entry = (Map.Entry) item;
                if (!first) out.append(',');
                first = false;
                out.append(jsonEscape(String.valueOf(entry.getKey())));
                out.append(':');
                out.append(toJSON(entry.getValue()));
            }
            out.append('}');
            return out.toString();
        }
        if (value instanceof List) {
            List list = (List) value;
            StringBuilder out = new StringBuilder();
            out.append('[');
            for (int i = 0; i < list.size(); i++) {
                if (i > 0) out.append(',');
                out.append(toJSON(list.get(i)));
            }
            out.append(']');
            return out.toString();
        }
        return jsonEscape(String.valueOf(value));
    }

    private static Map requestSnapshot(Map params, String taskID) {
        Map request = new LinkedHashMap();
        request.put("action", "start");
        request.put("task_id", taskID);
        request.put("url", stringValue(params.get("url")));
        request.put("dest_path", stringValue(params.get("destPath")));
        request.put("overwrite", params.get("overwrite"));
        request.put("create_parents", params.get("createParents"));
        request.put("headers", copyHeaders((List) params.get("headers")));
        request.put("follow_redirects", params.get("followRedirects"));
        request.put("max_redirects", params.get("maxRedirects"));
        request.put("connect_timeout_ms", params.get("connectTimeoutMS"));
        request.put("read_timeout_ms", params.get("readTimeoutMS"));
        request.put("verify_tls", params.get("verifyTLS"));
        request.put("proxy_url", stringValue(params.get("proxyURL")));
        request.put("proxy_username", stringValue(params.get("proxyUsername")));
        request.put("proxy_password", stringValue(params.get("proxyPassword")));
        request.put("max_bytes", params.get("maxBytes"));
        request.put("expected_sha256", stringValue(params.get("expectedSHA256")));
        request.put("resume", params.get("resume"));
        request.put("restart", params.get("restart"));
        request.put("resume_etag", stringValue(params.get("resumeETag")));
        request.put("resume_last_modified", stringValue(params.get("resumeLastModified")));
        request.put("expected_total_bytes", params.get("expectedTotalBytes"));
        request.put("slice_bytes", params.get("sliceBytes"));
        request.put("slice_ms", params.get("sliceMS"));
        request.put("allowed_roots", new ArrayList((List) params.get("allowedRoots")));
        return request;
    }

    private static List copyHeaders(List source) {
        List out = newList();
        if (source == null) return out;
        for (int i = 0; i < source.size(); i++) {
            Map entry = (Map) source.get(i);
            Map copy = new LinkedHashMap();
            copy.put("name", entry.get("name"));
            copy.put("value", entry.get("value"));
            out.add(copy);
        }
        return out;
    }

    private static Map newTask(Map params, String mode, String taskID) {
        String now = nowISO();
        Map task = new LinkedHashMap();
        task.put("id", taskID);
        task.put("status", "queued");
        task.put("mode", mode);
        task.put("request", requestSnapshot(params, taskID));
        task.put("part_path", partPath((String) params.get("destPath"), taskID));
        task.put("bytes_downloaded", Long.valueOf(0L));
        task.put("total_bytes", Long.valueOf(longValue(params.get("expectedTotalBytes"))));
        task.put("total_bytes_known", Boolean.valueOf(longValue(params.get("expectedTotalBytes")) > 0L));
        task.put("next_offset", Long.valueOf(0L));
        task.put("slice_completed", Boolean.FALSE);
        task.put("can_retry", Boolean.FALSE);
        task.put("resume_invalidated", Boolean.FALSE);
        task.put("http_status", Integer.valueOf(0));
        task.put("final_url", "");
        task.put("response_headers", newList());
        task.put("redirects", newList());
        task.put("accept_ranges", Boolean.FALSE);
        task.put("etag", "");
        task.put("last_modified", "");
        task.put("sha256", "");
        task.put("checksum_verified", Boolean.FALSE);
        task.put("error_code", "");
        task.put("error_message", "");
        task.put("events", newList());
        task.put("speed_bytes_per_sec", Long.valueOf(0L));
        task.put("created_at", now);
        task.put("started_at", "");
        task.put("finished_at", "");
        task.put("updated_at", now);
        task.put("retry_count", Integer.valueOf(0));
        return task;
    }

    private static Map makeEvent(String level, String kind, String message, Map data) {
        Map event = new LinkedHashMap();
        event.put("timestamp", nowISO());
        event.put("level", level);
        event.put("kind", kind);
        event.put("message", message == null ? "" : message);
        if (data != null && data.size() > 0) event.put("data", data);
        return event;
    }

    private static void addEvent(Map task, String level, String kind, String message, Map data) {
        synchronized (task) {
            List events = (List) task.get("events");
            if (events == null) {
                events = newList();
                task.put("events", events);
            }
            events.add(makeEvent(level, kind, message, data));
            while (events.size() > MAX_EVENTS) events.remove(0);
        }
    }

    private int activeTaskCount() {
        int count = 0;
        synchronized (taskLock) {
            for (Object item : tasks.values()) {
                Map task = (Map) item;
                synchronized (task) {
                    if (isActiveStatus(stringValue(task.get("status")))) count++;
                }
            }
        }
        return count;
    }

    private void pruneTerminalTasks() {
        synchronized (taskLock) {
            List terminal = newList();
            for (Object item : tasks.entrySet()) {
                Map.Entry entry = (Map.Entry) item;
                Map task = (Map) entry.getValue();
                synchronized (task) {
                    if (isTerminalStatus(stringValue(task.get("status")))) {
                        terminal.add(entry.getKey());
                    }
                }
            }
            while (terminal.size() > MAX_TERMINAL_TASKS) {
                int oldestIndex = 0;
                long oldestTime = Long.MAX_VALUE;
                for (int i = 0; i < terminal.size(); i++) {
                    Map task = (Map) tasks.get(terminal.get(i));
                    long stamp = parseISODate(stringValue(task.get("updated_at")));
                    if (stamp < oldestTime) {
                        oldestTime = stamp;
                        oldestIndex = i;
                    }
                }
                tasks.remove(terminal.remove(oldestIndex));
            }
        }
    }

    private static String numField(Map source, String key, String def) {
        Object value = source.get(key);
        if (value == null) return def;
        String text = stringValue(value);
        return text.length() == 0 ? def : text;
    }

    private static String flagField(Map source, String key) {
        return boolValue(source.get(key)) ? "1" : "0";
    }

    private static Map flatFields(Map task) {
        synchronized (task) {
            Map fields = new LinkedHashMap();
            List headers = (List) task.get("response_headers");
            List redirects = (List) task.get("redirects");
            List events = (List) task.get("events");
            if (headers == null) headers = newList();
            if (redirects == null) redirects = newList();
            if (events == null) events = newList();
            fields.put("ok", "1");
            fields.put("error_code", stringValue(task.get("error_code")));
            fields.put("error_message", stringValue(task.get("error_message")));
            fields.put("status", stringValue(task.get("status")));
            fields.put("task_id", stringValue(task.get("id")));
            fields.put("mode", stringValue(task.get("mode")));
            fields.put("bytes_downloaded", numField(task, "bytes_downloaded", "0"));
            fields.put("total_bytes", numField(task, "total_bytes", "0"));
            fields.put("next_offset", numField(task, "next_offset", "0"));
            fields.put("slice_completed", flagField(task, "slice_completed"));
            fields.put("can_retry", flagField(task, "can_retry"));
            fields.put("resume_invalidated", flagField(task, "resume_invalidated"));
            fields.put("http_status", numField(task, "http_status", "0"));
            fields.put("final_url", stringValue(task.get("final_url")));
            fields.put("etag", stringValue(task.get("etag")));
            fields.put("last_modified", stringValue(task.get("last_modified")));
            fields.put("accept_ranges", flagField(task, "accept_ranges"));
            fields.put("content_length", numField(task, "total_bytes", "0"));
            fields.put("sha256", stringValue(task.get("sha256")));
            fields.put("checksum_verified", flagField(task, "checksum_verified"));
            fields.put("state_json", toJSON(task));
            fields.put("tasks_json", "");
            fields.put("headers_json", toJSON(headers));
            fields.put("redirects_json", toJSON(redirects));
            fields.put("events_json", toJSON(events));
            return fields;
        }
    }

    private static Map emptyResponseFields() {
        return mapOf(
            "ok", "0",
            "error_code", "",
            "error_message", "",
            "status", "",
            "task_id", "",
            "mode", "",
            "bytes_downloaded", "0",
            "total_bytes", "0",
            "next_offset", "0",
            "slice_completed", "0",
            "can_retry", "0",
            "resume_invalidated", "0",
            "http_status", "0",
            "final_url", "",
            "etag", "",
            "last_modified", "",
            "accept_ranges", "0",
            "content_length", "0",
            "sha256", "",
            "checksum_verified", "0",
            "state_json", "",
            "tasks_json", "",
            "headers_json", "[]",
            "redirects_json", "[]",
            "events_json", "[]"
        );
    }

    private static void putStr(Map out, boolean nativeTypes, String key, String value) {
        String text = value == null ? "" : value;
        if (nativeTypes) out.put(key, text);
        else out.put(key, utf8(text));
    }

    private static void copyFields(Map fields, Map out, boolean nativeTypes) {
        for (Object item : fields.entrySet()) {
            Map.Entry entry = (Map.Entry) item;
            putStr(out, nativeTypes, stringValue(entry.getKey()), stringValue(entry.getValue()));
        }
    }

    private void fillFlatResponse(Map task, Map out, boolean nativeTypes) {
        copyFields(flatFields(task), out, nativeTypes);
    }

    private void fillProbeResponse(Map result, Map out, boolean nativeTypes) {
        copyFields(result, out, nativeTypes);
    }

    private void fillErrorResponse(Map out, boolean nativeTypes, String code, String message, Map task, Map extra) {
        Map fields;
        if (task != null) fields = flatFields(task);
        else fields = emptyResponseFields();
        fields.put("ok", "0");
        fields.put("error_code", code == null ? "" : code);
        fields.put("error_message", message == null ? (code == null ? "" : code) : message);
        if (extra != null) {
            for (Object item : extra.entrySet()) {
                Map.Entry entry = (Map.Entry) item;
                fields.put(stringValue(entry.getKey()), stringValue(entry.getValue()));
            }
        }
        copyFields(fields, out, nativeTypes);
    }

    private Map listFields(Map params) {
        List canonicalRoots = newList();
        if (params != null && params.get("allowedRoots") instanceof List) {
            List roots = (List) params.get("allowedRoots");
            for (int i = 0; i < roots.size(); i++) {
                canonicalRoots.add(canonicalAllowMissing(stringValue(roots.get(i))));
            }
        }
        List all = newList();
        int active = 0;
        int queued = 0;
        int running = 0;
        int completed = 0;
        int failed = 0;
        int canceled = 0;
        int canceling = 0;
        int interrupted = 0;
        synchronized (taskLock) {
            for (Object item : tasks.values()) {
                Map task = (Map) item;
                Map summary = new LinkedHashMap();
                String status;
                String errorCode;
                String destPath = "";
                synchronized (task) {
                    summary.putAll(task);
                    status = stringValue(task.get("status"));
                    errorCode = stringValue(task.get("error_code"));
                    if (task.get("request") instanceof Map) {
                        destPath = stringValue(((Map) task.get("request")).get("dest_path"));
                    }
                }
                if (canonicalRoots.size() > 0 && destPath.length() > 0) {
                    if (!withinAnyRoot(canonicalAllowMissing(destPath), canonicalRoots)) {
                        continue;
                    }
                }
                summary.put("response_headers", newList());
                summary.put("redirects", newList());
                summary.put("events", newList());
                all.add(summary);
                if (isActiveStatus(status)) active++;
                if ("queued".equals(status)) queued++;
                else if ("running".equals(status)) running++;
                else if ("completed".equals(status)) completed++;
                else if ("failed".equals(status)) failed++;
                else if ("canceled".equals(status)) canceled++;
                else if ("canceling".equals(status)) canceling++;
                if ("failed".equals(status) && "interrupted".equals(errorCode)) interrupted++;
            }
        }
        Map summary = new LinkedHashMap();
        summary.put("total", Integer.valueOf(all.size()));
        summary.put("active", Integer.valueOf(active));
        summary.put("queued", Integer.valueOf(queued));
        summary.put("running", Integer.valueOf(running));
        summary.put("completed", Integer.valueOf(completed));
        summary.put("failed", Integer.valueOf(failed));
        summary.put("canceled", Integer.valueOf(canceled));
        summary.put("canceling", Integer.valueOf(canceling));
        summary.put("interrupted", Integer.valueOf(interrupted));
        Map state = new LinkedHashMap();
        state.put("tasks", all);
        state.put("summary", summary);
        Map fields = emptyResponseFields();
        fields.put("ok", "1");
        fields.put("error_code", "");
        fields.put("error_message", "");
        fields.put("tasks_json", toJSON(all));
        fields.put("state_json", toJSON(state));
        return fields;
    }

    private void fillListResponse(Map params, Map out, boolean nativeTypes) {
        copyFields(listFields(params), out, nativeTypes);
    }

    private Map taskById(String taskID) {
        synchronized (taskLock) {
            return (Map) tasks.get(taskID);
        }
    }

    private Map getRuntime(String taskID) {
        synchronized (taskLock) {
            return (Map) runtimes.get(taskID);
        }
    }

    private static String headerValue(List headers, String name) {
        if (headers == null) return "";
        String lower = name.toLowerCase(Locale.ENGLISH);
        for (int i = 0; i < headers.size(); i++) {
            Map entry = (Map) headers.get(i);
            if (lower.equals(stringValue(entry.get("name")).toLowerCase(Locale.ENGLISH))) {
                return stringValue(entry.get("value"));
            }
        }
        return "";
    }

    private static Map parseContentRange(String value) {
        Matcher matcher = CONTENT_RANGE_PATTERN.matcher(value == null ? "" : value.trim());
        if (!matcher.matches()) return null;
        try {
            long start = Long.parseLong(matcher.group(1));
            long end = Long.parseLong(matcher.group(2));
            long total = "*".equals(matcher.group(3)) ? -1L : Long.parseLong(matcher.group(3));
            if (start < 0L || end < start || (total >= 0L && end >= total)) return null;
            return mapOf("start", Long.valueOf(start), "end", Long.valueOf(end), "total", Long.valueOf(total));
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Map responseMeta(List headers) {
        long bodyLength = 0L;
        Map contentRange = null;
        boolean acceptRanges = false;
        boolean chunked = false;
        String etag = "";
        String lastModified = "";
        String location = "";
        String contentDisposition = "";
        boolean lengthSeen = false;
        for (int i = 0; i < headers.size(); i++) {
            Map header = (Map) headers.get(i);
            String name = stringValue(header.get("name")).toLowerCase(Locale.ENGLISH);
            String value = stringValue(header.get("value"));
            if ("content-length".equals(name)) {
                String[] tokens = value.split(",");
                for (int t = 0; t < tokens.length; t++) {
                    String trimmed = tokens[t].trim();
                    boolean digits = trimmed.length() > 0;
                    for (int j = 0; digits && j < trimmed.length(); j++) {
                        char ch = trimmed.charAt(j);
                        if (ch < '0' || ch > '9') digits = false;
                    }
                    if (!digits) throw dlError("network_error", "invalid Content-Length header: " + value);
                    long parsedLen;
                    try {
                        parsedLen = Long.parseLong(trimmed);
                    } catch (Throwable err) {
                        throw dlError("network_error", "Content-Length is out of range");
                    }
                    if (parsedLen < 0L || parsedLen > MAX_SAFE_INTEGER) {
                        throw dlError("network_error", "Content-Length is out of range");
                    }
                    if (lengthSeen && parsedLen != bodyLength) {
                        throw dlError("network_error", "conflicting Content-Length headers");
                    }
                    bodyLength = parsedLen;
                    lengthSeen = true;
                }
            } else if ("content-range".equals(name) && contentRange == null) {
                contentRange = parseContentRange(value);
            } else if ("accept-ranges".equals(name)) {
                if (value.toLowerCase(Locale.ENGLISH).indexOf("bytes") >= 0) acceptRanges = true;
            } else if ("transfer-encoding".equals(name)) {
                if (value.toLowerCase(Locale.ENGLISH).indexOf("chunked") >= 0) chunked = true;
            } else if ("etag".equals(name) && etag.length() == 0) {
                etag = value;
            } else if ("last-modified".equals(name) && lastModified.length() == 0) {
                lastModified = value;
            } else if ("location".equals(name) && location.length() == 0) {
                location = value;
            } else if ("content-disposition".equals(name) && contentDisposition.length() == 0) {
                contentDisposition = value;
            }
        }
        if (chunked) {
            bodyLength = 0L;
            lengthSeen = false;
        }
        long contentLength = bodyLength;
        if (contentRange != null) {
            acceptRanges = true;
            long total = longValue(contentRange.get("total"));
            contentLength = total >= 0L ? total : 0L;
        }
        return mapOf(
            "headers", headers,
            "bodyLength", Long.valueOf(bodyLength),
            "contentLength", Long.valueOf(contentLength),
            "acceptRanges", Boolean.valueOf(acceptRanges),
            "etag", etag,
            "lastModified", lastModified,
            "location", location,
            "contentRange", contentRange,
            "chunked", Boolean.valueOf(chunked),
            "hasContentLength", Boolean.valueOf(lengthSeen),
            "contentDisposition", contentDisposition
        );
    }

    private static String hostHeaderFor(URI uri) {
        String host = uri.getHost();
        if (host == null) host = "";
        if (host.indexOf(':') >= 0 && !host.startsWith("[")) host = "[" + host + "]";
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ENGLISH);
        int defaultPort = "https".equals(scheme) ? 443 : 80;
        int port = uri.getPort();
        if (port > 0 && port != defaultPort) return host + ":" + port;
        return host;
    }

    private static String authorityFor(URI uri) {
        String host = uri.getHost();
        if (host == null) host = "";
        if (host.indexOf(':') >= 0 && !host.startsWith("[")) host = "[" + host + "]";
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ENGLISH);
        int port = uri.getPort();
        if (port <= 0) port = "https".equals(scheme) ? 443 : 80;
        return host + ":" + port;
    }

    private static String originOf(URI uri) {
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ENGLISH);
        String host = uri.getHost() == null ? "" : uri.getHost().toLowerCase(Locale.ENGLISH);
        int port = uri.getPort();
        if (port <= 0) port = "https".equals(scheme) ? 443 : 80;
        return scheme + "://" + host + ":" + port;
    }

    private static List stripSensitiveHeaders(List headers) {
        List out = newList();
        if (headers == null) return out;
        for (int i = 0; i < headers.size(); i++) {
            Map entry = (Map) headers.get(i);
            String name = stringValue(entry.get("name")).toLowerCase(Locale.ENGLISH);
            if ("authorization".equals(name) || "cookie".equals(name) || "proxy-authorization".equals(name)) {
                continue;
            }
            out.add(entry);
        }
        return out;
    }

    private static String basicProxyAuth(Map params) {
        String username = stringValue(params.get("proxyUsername"));
        String password = stringValue(params.get("proxyPassword"));
        if (username.length() == 0 && password.length() == 0) return "";
        return "Basic " + stringValue(base64Encode(utf8(username + ":" + password)));
    }

    private static List requestHeaderLines(List sourceHeaders, URI uri, Map extra, String proxyAuth) {
        List lines = newList();
        if (sourceHeaders != null) {
            for (int i = 0; i < sourceHeaders.size(); i++) {
                Map entry = (Map) sourceHeaders.get(i);
                String name = stringValue(entry.get("name"));
                String lower = name.toLowerCase(Locale.ENGLISH);
                if ("host".equals(lower) || "connection".equals(lower) || "accept-encoding".equals(lower)) continue;
                lines.add(new String[]{name, stringValue(entry.get("value"))});
            }
        }
        lines.add(new String[]{"Host", hostHeaderFor(uri)});
        lines.add(new String[]{"Connection", "close"});
        lines.add(new String[]{"Accept-Encoding", "identity"});
        if (extra != null) {
            Object range = extra.get("Range");
            if (range != null && stringValue(range).length() > 0) {
                lines.add(new String[]{"Range", stringValue(range)});
            }
            Object ifRange = extra.get("If-Range");
            if (ifRange != null && stringValue(ifRange).length() > 0) {
                lines.add(new String[]{"If-Range", stringValue(ifRange)});
            }
        }
        if (proxyAuth != null && proxyAuth.length() > 0) {
            lines.add(new String[]{"Proxy-Authorization", proxyAuth});
        }
        return lines;
    }

    private static URI resolveRedirect(URI current, String location) {
        try {
            URI next = current.resolve(location.trim());
            return validateURL(next.toString());
        } catch (Throwable err) {
            throw dlError("network_error", "invalid redirect location: " + messageOf(err));
        }
    }

    private static String percentDecode(String value) {
        try {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            for (int i = 0; i < value.length(); i++) {
                char ch = value.charAt(i);
                if (ch == '%' && i + 2 < value.length()) {
                    int hi = Character.digit(value.charAt(i + 1), 16);
                    int lo = Character.digit(value.charAt(i + 2), 16);
                    if (hi >= 0 && lo >= 0) {
                        out.write((hi << 4) | lo);
                        i += 2;
                        continue;
                    }
                }
                byte[] encoded = utf8(String.valueOf(ch));
                out.write(encoded, 0, encoded.length);
            }
            return stringValue(out.toByteArray());
        } catch (Throwable ignored) {
            return value;
        }
    }

    private static String filenameHint(URI uri, List headers) {
        String disposition = headerValue(headers, "content-disposition");
        if (disposition.length() > 0) {
            Matcher star = Pattern.compile("filename\\*\\s*=\\s*([^;]+)", Pattern.CASE_INSENSITIVE).matcher(disposition);
            if (star.find()) {
                String value = star.group(1).trim();
                if (value.length() >= 2 && value.startsWith("\"") && value.endsWith("\"")) {
                    value = value.substring(1, value.length() - 1);
                }
                int marker = value.indexOf("''");
                if (marker >= 0) value = value.substring(marker + 2);
                return percentDecode(value);
            }
            Matcher plain = Pattern.compile("filename\\s*=\\s*\"([^\"]+)\"|filename\\s*=\\s*([^;]+)", Pattern.CASE_INSENSITIVE).matcher(disposition);
            if (plain.find()) {
                String value = plain.group(1) != null ? plain.group(1) : plain.group(2);
                return value == null ? "" : value.trim();
            }
        }
        String rawPath = uri.getRawPath();
        if (rawPath == null || rawPath.length() == 0) return "";
        String base = baseName(rawPath);
        return "/".equals(base) ? "" : base;
    }

    private Map runStatus(Map params) {
        if (boolValue(params.get("chunked"))) return chunkedStatus(params);
        String taskID = stringValue(params.get("taskID"));
        Map task = taskById(taskID);
        if (task == null) throw dlError("task_not_found", "task not found: " + taskID);
        synchronized (task) {
            task.put("speed_bytes_per_sec", Long.valueOf(0L));
            String started = stringValue(task.get("started_at"));
            long bytes = longValue(task.get("bytes_downloaded"));
            if ("running".equals(stringValue(task.get("status"))) && started.length() > 0 && bytes > 0L) {
                long elapsed = Math.max(1L, System.currentTimeMillis() - parseISODate(started));
                task.put("speed_bytes_per_sec", Long.valueOf(bytes * 1000L / elapsed));
            }
        }
        return task;
    }

    private static Map chunkedStatus(Map params) {
        Map destCtx = destinationContext(params, false);
        String partPath = stringValue(destCtx.get("partPath"));
        File partFile = new File(partPath);
        boolean partExists = false;
        long bytes = 0L;
        if (pathExistsNoFollow(partFile)) {
            if (isSymbolicLink(partFile)) throw dlError("invalid_path", "part path is a symbolic link");
            if (!partFile.isFile()) throw dlError("invalid_path", "part path is not a regular file");
            bytes = partFile.length();
            partExists = true;
        }
        String taskID = stringValue(params.get("taskID"));
        Map state = newTask(params, "chunked", taskID);
        state.put("status", partExists ? "running" : "queued");
        state.put("bytes_downloaded", Long.valueOf(bytes));
        state.put("next_offset", Long.valueOf(bytes));
        long expected = longValue(params.get("expectedTotalBytes"));
        state.put("total_bytes", Long.valueOf(expected));
        state.put("total_bytes_known", Boolean.valueOf(expected > 0L));
        state.put("part_exists", Boolean.valueOf(partExists));
        state.put("updated_at", nowISO());
        return state;
    }

    private void setError(Map task, String code, String message) {
        String text = message == null || message.length() == 0 ? code : message;
        String now = nowISO();
        synchronized (task) {
            task.put("status", "canceled".equals(code) ? "canceled" : "failed");
            task.put("error_code", code);
            task.put("error_message", text);
            task.put("finished_at", now);
            task.put("updated_at", now);
            task.put("speed_bytes_per_sec", Long.valueOf(0L));
            task.put("can_retry", Boolean.valueOf(
                "canceled".equals(code) || "interrupted".equals(code) || "max_bytes_exceeded".equals(code)
                    || "checksum_mismatch".equals(code) || "network_error".equals(code) || "timeout".equals(code)
                    || "tls_failed".equals(code) || "proxy_connect_failed".equals(code) || "resume_invalidated".equals(code)
            ));
            task.put("resume_invalidated", Boolean.valueOf("resume_invalidated".equals(code)));
        }
        addEvent(task, "error", "error", text, mapOf("error_code", code));
        pruneTerminalTasks();
    }

    private static void unlinkPart(Map destCtx) {
        File partFile = new File(stringValue(destCtx.get("partPath")));
        if (!pathExistsNoFollow(partFile)) return;
        if (isSymbolicLink(partFile)) throw dlError("invalid_path", "part path is not a regular file");
        if (!partFile.isFile()) throw dlError("invalid_path", "part path is not a regular file");
        if (!partFile.delete()) throw dlError("io_error", "failed to delete part file");
    }

    private static boolean hasDlCode(Throwable err) {
        String message = err == null ? null : err.getMessage();
        return message != null && message.indexOf(ERR_SEPARATOR) > 0;
    }

    private static void closeQuietly(Socket socket) {
        if (socket == null) return;
        try { socket.close(); } catch (Throwable ignored) {}
    }

    private static void setRuntimeSocket(Map runtime, Socket socket) {
        if (runtime == null) return;
        synchronized (runtime) {
            runtime.put("socket", socket);
        }
    }

    private static String stripBrackets(String host) {
        if (host == null) return "";
        if (host.startsWith("[") && host.endsWith("]") && host.length() > 2) {
            return host.substring(1, host.length() - 1);
        }
        return host;
    }

    private static int portFor(URI uri) {
        int port = uri.getPort();
        if (port > 0) return port;
        return "https".equalsIgnoreCase(uri.getScheme()) ? 443 : 80;
    }

    private static boolean isIpLiteral(String host) {
        if (host == null || host.length() == 0) return false;
        if (host.indexOf(':') >= 0) return true;
        String[] parts = host.split("\\.");
        if (parts.length != 4) return false;
        for (int i = 0; i < parts.length; i++) {
            if (parts[i].length() == 0) return false;
            int value = 0;
            for (int j = 0; j < parts[i].length(); j++) {
                char ch = parts[i].charAt(j);
                if (ch < '0' || ch > '9') return false;
                value = value * 10 + (ch - '0');
            }
            if (value > 255) return false;
        }
        return true;
    }

    private static boolean configureSSLParameters(SSLSocket ssl, String host, boolean verify) {
        boolean endpointIdEnabled = false;
        try {
            Class sslParamsClass = Class.forName("javax.net.ssl.SSLParameters");
            Method getParams = SSLSocket.class.getMethod("getSSLParameters", new Class[0]);
            Method setParams = SSLSocket.class.getMethod("setSSLParameters", new Class[]{sslParamsClass});
            Object parameters = getParams.invoke(ssl, new Object[0]);
            if (parameters == null) return false;
            boolean modified = false;
            if (!isIpLiteral(host)) {
                try {
                    Class sniHostName = Class.forName("javax.net.ssl.SNIHostName");
                    Constructor ctor = sniHostName.getConstructor(new Class[]{String.class});
                    Object serverName = ctor.newInstance(new Object[]{host});
                    Method setServerNames = sslParamsClass.getMethod("setServerNames", new Class[]{List.class});
                    setServerNames.invoke(parameters, new Object[]{Collections.singletonList(serverName)});
                    modified = true;
                } catch (Throwable ignored) {}
            }
            if (verify) {
                try {
                    Method setEndpointId = sslParamsClass.getMethod("setEndpointIdentificationAlgorithm", new Class[]{String.class});
                    setEndpointId.invoke(parameters, new Object[]{"HTTPS"});
                    endpointIdEnabled = true;
                    modified = true;
                } catch (Throwable ignored) {}
            }
            if (modified) setParams.invoke(ssl, new Object[]{parameters});
        } catch (Throwable ignored) {}
        return endpointIdEnabled;
    }

    private static boolean matchesHostnamePattern(String host, String pattern) {
        if (host == null || pattern == null) return false;
        String h = host.trim().toLowerCase(Locale.ENGLISH);
        String p = pattern.trim().toLowerCase(Locale.ENGLISH);
        while (h.endsWith(".")) h = h.substring(0, h.length() - 1);
        while (p.endsWith(".")) p = p.substring(0, p.length() - 1);
        if (h.length() == 0 || p.length() == 0) return false;
        if (h.equals(p)) return true;
        if (!p.startsWith("*.")) return false;
        String suffix = p.substring(1);
        if (suffix.indexOf('.', 1) < 0) return false;
        if (!h.endsWith(suffix) || h.length() <= suffix.length()) return false;
        String label = h.substring(0, h.length() - suffix.length());
        return label.indexOf('.') < 0;
    }

    private static boolean verifyCertificateHostname(String host, SSLSession session) {
        try {
            Certificate[] certs = session.getPeerCertificates();
            if (certs == null || certs.length == 0 || !(certs[0] instanceof X509Certificate)) return false;
            X509Certificate cert = (X509Certificate) certs[0];
            boolean ip = isIpLiteral(host);
            Collection sans = cert.getSubjectAlternativeNames();
            boolean sawDnsSan = false;
            if (sans != null) {
                Iterator it = sans.iterator();
                while (it.hasNext()) {
                    List entry = (List) it.next();
                    if (entry == null || entry.size() < 2) continue;
                    Integer type = (Integer) entry.get(0);
                    Object val = entry.get(1);
                    if (!(val instanceof String)) continue;
                    String text = (String) val;
                    if (ip && type.intValue() == 7) {
                        if (host.equalsIgnoreCase(text)) return true;
                        try {
                            if (InetAddress.getByName(host).equals(InetAddress.getByName(text))) return true;
                        } catch (Throwable ignored) {}
                    } else if (!ip && type.intValue() == 2) {
                        sawDnsSan = true;
                        if (matchesHostnamePattern(host, text)) return true;
                    }
                }
            }
            if (ip || sawDnsSan) return false;
            String dn = cert.getSubjectX500Principal().getName();
            Matcher cnMatcher = Pattern.compile("(?:^|,\\s*)CN=([^,]+)", Pattern.CASE_INSENSITIVE).matcher(dn);
            if (cnMatcher.find()) {
                return matchesHostnamePattern(host, cnMatcher.group(1));
            }
            return false;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static Socket openTcp(String host, int port, int timeoutMS, boolean proxyPhase) {
        Socket socket = new Socket();
        try {
            socket.connect(new InetSocketAddress(host, port), timeoutMS);
            socket.setSoTimeout(timeoutMS);
            return socket;
        } catch (SocketTimeoutException err) {
            closeQuietly(socket);
            if (proxyPhase) throw dlError("proxy_connect_failed", "proxy connection timed out");
            throw dlError("timeout", "connection timed out");
        } catch (Throwable err) {
            closeQuietly(socket);
            if (proxyPhase) throw dlError("proxy_connect_failed", messageOf(err));
            throw dlError("network_error", messageOf(err));
        }
    }

    private static byte[] readHeaderLine(InputStream input, int maxLine, int[] totalBytes) throws IOException {
        ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        while (true) {
            int value = input.read();
            if (value < 0) {
                if (buffer.size() == 0) return null;
                throw dlError("network_error", "unexpected EOF while reading HTTP line");
            }
            buffer.write(value);
            if (value == '\n') break;
            if (buffer.size() > maxLine + 2) {
                throw dlError("network_error", "HTTP response header line exceeds 16 KiB");
            }
        }
        byte[] raw = buffer.toByteArray();
        int length = raw.length;
        if (length > 0 && raw[length - 1] == '\n') length--;
        if (length > 0 && raw[length - 1] == '\r') length--;
        if (length > maxLine) throw dlError("network_error", "HTTP response header line exceeds 16 KiB");
        if (totalBytes != null) {
            totalBytes[0] += raw.length;
            if (totalBytes[0] > MAX_RESPONSE_HEADER_BYTES) {
                throw dlError("network_error", "HTTP response headers exceed 128 KiB");
            }
        }
        if (length == raw.length) return raw;
        byte[] trimmed = new byte[length];
        System.arraycopy(raw, 0, trimmed, 0, length);
        return trimmed;
    }

    private static Map readResponseHead(Socket socket, InputStream input, int timeoutMS, boolean proxyPhase) {
        try {
            socket.setSoTimeout(timeoutMS);
            int[] total = new int[]{0};
            byte[] statusBytes = readHeaderLine(input, MAX_RESPONSE_HEADER_LINE, total);
            if (statusBytes == null) {
                if (proxyPhase) throw dlError("proxy_connect_failed", "proxy CONNECT closed before response");
                throw dlError("network_error", "connection closed before HTTP response");
            }
            String statusLine = stringValue(statusBytes).trim();
            Matcher statusMatcher = Pattern.compile("^HTTP/[0-9.]+\\s+([0-9]{3})(?:\\s.*)?$", Pattern.CASE_INSENSITIVE).matcher(statusLine);
            if (!statusMatcher.matches()) {
                if (proxyPhase) throw dlError("proxy_connect_failed", "invalid proxy CONNECT response");
                throw dlError("network_error", "invalid HTTP status line: " + statusLine);
            }
            int status = Integer.parseInt(statusMatcher.group(1));
            List headers = newList();
            while (true) {
                byte[] lineBytes = readHeaderLine(input, MAX_RESPONSE_HEADER_LINE, total);
                if (lineBytes == null) {
                    if (proxyPhase) throw dlError("proxy_connect_failed", "proxy CONNECT closed while reading headers");
                    throw dlError("network_error", "connection closed while reading HTTP headers");
                }
                String line = stringValue(lineBytes);
                if (line.length() == 0) break;
                if (line.charAt(0) == ' ' || line.charAt(0) == '\t') {
                    if (headers.size() > 0) {
                        Map last = (Map) headers.get(headers.size() - 1);
                        last.put("value", stringValue(last.get("value")) + " " + line.trim());
                    }
                    continue;
                }
                int colon = line.indexOf(':');
                if (colon <= 0) {
                    if (proxyPhase) throw dlError("proxy_connect_failed", "invalid proxy CONNECT header");
                    throw dlError("network_error", "invalid HTTP response header: " + line);
                }
                String name = line.substring(0, colon).trim();
                String value = line.substring(colon + 1).trim();
                Map entry = new LinkedHashMap();
                entry.put("name", name);
                entry.put("value", value);
                headers.add(entry);
            }
            return mapOf("status", Integer.valueOf(status), "headers", headers);
        } catch (SocketTimeoutException err) {
            if (proxyPhase) throw dlError("proxy_connect_failed", "proxy CONNECT timed out");
            throw dlError("timeout", "request timed out");
        } catch (Throwable err) {
            if (hasDlCode(err)) throw (RuntimeException) err;
            if (proxyPhase) throw dlError("proxy_connect_failed", messageOf(err));
            throw dlError("network_error", messageOf(err));
        }
    }

    private static void writeRequest(Socket socket, String method, String target, List headers) {
        try {
            StringBuilder request = new StringBuilder();
            request.append(method).append(' ').append(target).append(" HTTP/1.1\r\n");
            for (int i = 0; i < headers.size(); i++) {
                String[] pair = (String[]) headers.get(i);
                request.append(pair[0]).append(": ").append(pair[1]).append("\r\n");
            }
            request.append("\r\n");
            OutputStream output = socket.getOutputStream();
            output.write(utf8(request.toString()));
            output.flush();
        } catch (Throwable err) {
            throw dlError("network_error", "failed to write HTTP request: " + messageOf(err));
        }
    }

    private static void proxyConnect(Socket socket, URI target, Map params, int connectTimeoutMS) {
        String authority = authorityFor(target);
        List headers = newList();
        headers.add(new String[]{"Host", authority});
        String auth = basicProxyAuth(params);
        if (auth.length() > 0) headers.add(new String[]{"Proxy-Authorization", auth});
        try {
            socket.setSoTimeout(connectTimeoutMS);
            writeRequest(socket, "CONNECT", authority, headers);
            Map head = readResponseHead(socket, socket.getInputStream(), connectTimeoutMS, true);
            int status = intValue(head.get("status"));
            while (status >= 100 && status < 200) {
                head = readResponseHead(socket, socket.getInputStream(), connectTimeoutMS, true);
                status = intValue(head.get("status"));
            }
            if (status < 200 || status >= 300) {
                throw dlError("proxy_connect_failed", "proxy CONNECT returned HTTP " + status);
            }
        } catch (Throwable err) {
            if (hasDlCode(err)) {
                String message = messageOf(err);
                throw dlError("proxy_connect_failed", message);
            }
            throw dlError("proxy_connect_failed", messageOf(err));
        }
    }

    private Socket wrapTLS(Socket plain, URI target, Map params, Map runtime) {
        String host = stripBrackets(target.getHost());
        int port = portFor(target);
        boolean verify = boolValue(params.get("verifyTLS"));
        try {
            SSLSocketFactory factory;
            if (verify) {
                factory = (SSLSocketFactory) SSLSocketFactory.getDefault();
            } else {
                SSLContext context = SSLContext.getInstance("TLS");
                context.init(null, new TrustManager[]{this}, random);
                factory = context.getSocketFactory();
            }
            SSLSocket ssl = (SSLSocket) factory.createSocket(plain, host, port, true);
            ssl.setSoTimeout(intValue(params.get("readTimeoutMS")));
            boolean endpointIdEnabled = configureSSLParameters(ssl, host, verify);
            ssl.startHandshake();
            if (verify && !endpointIdEnabled && !verifyCertificateHostname(host, ssl.getSession())) {
                throw dlError("tls_failed", "hostname verification failed for " + host);
            }
            setRuntimeSocket(runtime, ssl);
            return ssl;
        } catch (Throwable err) {
            closeQuietly(plain);
            if (hasDlCode(err) && "tls_failed".equals(codeOf(err))) throw (RuntimeException) err;
            throw dlError("tls_failed", messageOf(err));
        }
    }

    private Socket connectSocket(URI target, Map params, Map runtime) {
        URI proxy = validateProxy(stringValue(params.get("proxyURL")));
        boolean https = "https".equalsIgnoreCase(target.getScheme());
        int connectTimeoutMS = intValue(params.get("connectTimeoutMS"));
        Socket plain = null;
        if (proxy != null) {
            plain = openTcp(stripBrackets(proxy.getHost()), proxy.getPort(), connectTimeoutMS, true);
            setRuntimeSocket(runtime, plain);
            if (https) proxyConnect(plain, target, params, connectTimeoutMS);
        } else {
            plain = openTcp(stripBrackets(target.getHost()), portFor(target), connectTimeoutMS, false);
            setRuntimeSocket(runtime, plain);
        }
        if (https) return wrapTLS(plain, target, params, runtime);
        try {
            plain.setSoTimeout(intValue(params.get("readTimeoutMS")));
        } catch (Throwable ignored) {}
        return plain;
    }

    private Map openResponse(Map params, URI uri, String method, List requestHeaders, Map runtime) {
        Socket socket = null;
        try {
            socket = connectSocket(uri, params, runtime);
            URI proxy = validateProxy(stringValue(params.get("proxyURL")));
            boolean https = "https".equalsIgnoreCase(uri.getScheme());
            String target = uri.getRawPath();
            if (target == null || target.length() == 0) target = "/";
            String query = uri.getRawQuery();
            if (query != null && query.length() > 0) target = target + "?" + query;
            List wireHeaders = requestHeaders;
            if (proxy != null && !https) {
                String scheme = uri.getScheme().toLowerCase(Locale.ENGLISH);
                target = scheme + "://" + hostHeaderFor(uri) + target;
                String auth = basicProxyAuth(params);
                if (auth.length() > 0) {
                    wireHeaders = new ArrayList(requestHeaders);
                    wireHeaders.add(new String[]{"Proxy-Authorization", auth});
                }
            }
            int readTimeoutMS = intValue(params.get("readTimeoutMS"));
            socket.setSoTimeout(readTimeoutMS);
            writeRequest(socket, method, target, wireHeaders);
            InputStream input = new BufferedInputStream(socket.getInputStream());
            Map head = readResponseHead(socket, input, readTimeoutMS, false);
            int status = intValue(head.get("status"));
            while (status >= 100 && status < 200 && status != 101) {
                head = readResponseHead(socket, input, readTimeoutMS, false);
                status = intValue(head.get("status"));
            }
            List responseHeaders = (List) head.get("headers");
            Map meta = responseMeta(responseHeaders);
            if (runtime != null) synchronized (runtime) { runtime.put("requestOpen", Boolean.TRUE); }
            return mapOf(
                "socket", socket,
                "input", input,
                "status", Integer.valueOf(status),
                "headers", responseHeaders,
                "meta", meta
            );
        } catch (Throwable err) {
            closeQuietly(socket);
            setRuntimeSocket(runtime, null);
            if (runtime != null) synchronized (runtime) { runtime.put("requestOpen", Boolean.FALSE); }
            if (hasDlCode(err)) throw (RuntimeException) err;
            throw dlError("network_error", messageOf(err));
        }
    }

    private static void closeResponse(Map response, Map runtime) {
        if (response != null) closeQuietly((Socket) response.get("socket"));
        setRuntimeSocket(runtime, null);
        if (runtime != null) synchronized (runtime) { runtime.put("requestOpen", Boolean.FALSE); }
    }

    private static boolean prepareBodyRead(Map ctx) {
        Map runtime = (Map) ctx.get("runtime");
        if (runtime != null) {
            if (runtimeFlag(runtime, "closeRequested")) {
                ctx.put("bodyErrorCode", "interrupted");
                ctx.put("bodyErrorMessage", "download interrupted by plugin unload");
                return false;
            }
            if (runtimeFlag(runtime, "cancelRequested")) {
                ctx.put("bodyErrorCode", "canceled");
                ctx.put("bodyErrorMessage", "download canceled");
                return false;
            }
        }
        long now = System.currentTimeMillis();
        if (boolValue(ctx.get("sliceMode"))) {
            long deadline = longValue(ctx.get("deadline"));
            if (now >= deadline) {
                ctx.put("pauseReason", "slice");
                return false;
            }
        }
        long written = longValue(ctx.get("written"));
        long maxAllowed = longValue(ctx.get("maxAllowed"));
        if (maxAllowed != MAX_SAFE_INTEGER && written >= maxAllowed) {
            ctx.put("pauseReason", "max_bytes_exceeded");
            return false;
        }
        if (boolValue(ctx.get("sliceMode")) && written >= longValue(ctx.get("sliceBytes"))) {
            ctx.put("pauseReason", "slice");
            return false;
        }
        long wait = longValue(ctx.get("readTimeoutMS"));
        if (boolValue(ctx.get("sliceMode"))) {
            long remainingSlice = longValue(ctx.get("deadline")) - now;
            if (remainingSlice < 1L) remainingSlice = 1L;
            if (remainingSlice < wait) wait = remainingSlice;
        }
        try {
            ((Socket) ctx.get("socket")).setSoTimeout((int) Math.min(Integer.MAX_VALUE, wait));
        } catch (Throwable ignored) {}
        return true;
    }

    private static int acceptBodyChunk(byte[] buffer, int length, Map ctx) {
        if (length <= 0) return 0;
        long written = longValue(ctx.get("written"));
        long maxAllowed = longValue(ctx.get("maxAllowed"));
        int limit = length;
        String reason = "";
        if (maxAllowed != MAX_SAFE_INTEGER) {
            long remainingMax = maxAllowed - written;
            if (remainingMax <= 0L) {
                ctx.put("pauseReason", "max_bytes_exceeded");
                return 0;
            }
            if (remainingMax < limit) {
                limit = (int) remainingMax;
                reason = "max_bytes_exceeded";
            }
        }
        if (boolValue(ctx.get("sliceMode"))) {
            long remainingSlice = longValue(ctx.get("sliceBytes")) - written;
            if (remainingSlice <= 0L) {
                ctx.put("pauseReason", "slice");
                return 0;
            }
            if (remainingSlice < limit) {
                limit = (int) remainingSlice;
                reason = "slice";
            }
        }
        try {
            ((OutputStream) ctx.get("output")).write(buffer, 0, limit);
        } catch (Throwable err) {
            throw dlError("io_error", messageOf(err));
        }
        written += limit;
        ctx.put("written", Long.valueOf(written));
        long absolute = longValue(ctx.get("offset")) + written;
        Map task = (Map) ctx.get("task");
        synchronized (task) {
            task.put("bytes_downloaded", Long.valueOf(absolute));
            task.put("next_offset", Long.valueOf(absolute));
        }
        if (boolValue(ctx.get("bodyLengthKnown")) && written >= longValue(ctx.get("bodyLength"))) {
            ctx.put("bodyComplete", Boolean.TRUE);
            return limit;
        }
        if (limit < length) {
            ctx.put("pauseReason", reason);
            return limit;
        }
        return limit;
    }

    private static int bodyReadSize(Map ctx, long framingRemaining) {
        long written = longValue(ctx.get("written"));
        long want = framingRemaining > 0L ? Math.min(BUFFER_SIZE, framingRemaining) : BUFFER_SIZE;
        long maxAllowed = longValue(ctx.get("maxAllowed"));
        if (maxAllowed != MAX_SAFE_INTEGER) {
            long remainingMax = maxAllowed - written;
            if (remainingMax < want) want = remainingMax;
        }
        if (boolValue(ctx.get("sliceMode"))) {
            long remainingSlice = longValue(ctx.get("sliceBytes")) - written;
            if (remainingSlice < want) want = remainingSlice;
        }
        if (want < 1L) return 1;
        if (want > BUFFER_SIZE) return BUFFER_SIZE;
        return (int) want;
    }

    private static long readChunkSize(InputStream input) throws IOException {
        ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        while (true) {
            int value = input.read();
            if (value < 0) throw dlError("network_error", "connection closed while reading chunked response");
            if (value == '\n') break;
            buffer.write(value);
            if (buffer.size() > 1024) throw dlError("network_error", "chunk size line exceeds limit");
        }
        String line = stringValue(buffer.toByteArray()).trim();
        int semi = line.indexOf(';');
        if (semi >= 0) line = line.substring(0, semi).trim();
        if (line.length() == 0) throw dlError("network_error", "invalid chunk size");
        long value = 0L;
        for (int i = 0; i < line.length(); i++) {
            int digit = Character.digit(line.charAt(i), 16);
            if (digit < 0) throw dlError("network_error", "invalid chunk size");
            value = value * 16L + digit;
            if (value > MAX_SAFE_INTEGER) throw dlError("network_error", "chunk size out of range");
        }
        return value;
    }

    private static void consumeChunkTerminator(InputStream input) throws IOException {
        int first = input.read();
        if (first < 0) throw dlError("network_error", "connection closed after chunk data");
        if (first == '\n') return;
        if (first != '\r') throw dlError("network_error", "invalid chunk terminator");
        int second = input.read();
        if (second != '\n') throw dlError("network_error", "invalid chunk terminator");
    }

    private static void readChunkedTrailers(InputStream input) throws IOException {
        int[] total = new int[]{0};
        while (true) {
            byte[] line = readHeaderLine(input, MAX_RESPONSE_HEADER_LINE, total);
            if (line == null) {
                throw dlError("network_error", "connection closed while reading chunked trailers");
            }
            if (line.length == 0) return;
        }
    }

    private static void streamFixedBody(Map ctx, long bodyLength) throws IOException {
        InputStream input = (InputStream) ctx.get("input");
        byte[] buffer = new byte[BUFFER_SIZE];
        long remaining = bodyLength;
        while (remaining > 0L) {
            if (!prepareBodyRead(ctx)) return;
            int want = bodyReadSize(ctx, remaining);
            int read = input.read(buffer, 0, want);
            if (read < 0) {
                ctx.put("bodyErrorCode", "network_error");
                ctx.put("bodyErrorMessage", "response ended before Content-Length was satisfied");
                return;
            }
            if (read == 0) continue;
            int accepted = acceptBodyChunk(buffer, read, ctx);
            remaining -= accepted;
            if (boolValue(ctx.get("bodyComplete")) || stringValue(ctx.get("pauseReason")).length() > 0) return;
        }
    }

    private static void streamUntilEofBody(Map ctx) throws IOException {
        InputStream input = (InputStream) ctx.get("input");
        byte[] buffer = new byte[BUFFER_SIZE];
        while (true) {
            if (!prepareBodyRead(ctx)) return;
            int want = bodyReadSize(ctx, 0L);
            int read = input.read(buffer, 0, want);
            if (read < 0) {
                ctx.put("bodyComplete", Boolean.TRUE);
                return;
            }
            if (read == 0) continue;
            acceptBodyChunk(buffer, read, ctx);
            if (boolValue(ctx.get("bodyComplete")) || stringValue(ctx.get("pauseReason")).length() > 0) return;
        }
    }

    private static void streamChunkedBody(Map ctx) throws IOException {
        InputStream input = (InputStream) ctx.get("input");
        byte[] buffer = new byte[BUFFER_SIZE];
        while (true) {
            if (!prepareBodyRead(ctx)) return;
            long chunkSize = readChunkSize(input);
            if (chunkSize == 0L) {
                readChunkedTrailers(input);
                ctx.put("bodyComplete", Boolean.TRUE);
                return;
            }
            long remainingChunk = chunkSize;
            while (remainingChunk > 0L) {
                if (!prepareBodyRead(ctx)) return;
                long wantLong = Math.min((long) BUFFER_SIZE, remainingChunk);
                int want = bodyReadSize(ctx, wantLong);
                int read = input.read(buffer, 0, want);
                if (read < 0) throw dlError("network_error", "connection closed while reading chunked response");
                if (read == 0) continue;
                int accepted = acceptBodyChunk(buffer, read, ctx);
                remainingChunk -= accepted;
                if (boolValue(ctx.get("bodyComplete")) || stringValue(ctx.get("pauseReason")).length() > 0) return;
            }
            consumeChunkTerminator(input);
        }
    }

    private static Map streamBody(Map response, Map params, Map task, OutputStream output, long offset,
                                  long deadline, boolean sliceMode, Map runtime) {
        Map meta = (Map) response.get("meta");
        long bodyLength = longValue(meta.get("bodyLength"));
        boolean transferChunked = boolValue(meta.get("chunked"));
        boolean hasContentLength = boolValue(meta.get("hasContentLength"));
        Map ctx = new LinkedHashMap();
        ctx.put("socket", response.get("socket"));
        ctx.put("input", response.get("input"));
        ctx.put("output", output);
        ctx.put("task", task);
        ctx.put("runtime", runtime);
        ctx.put("offset", Long.valueOf(offset));
        ctx.put("written", Long.valueOf(0L));
        long maxBytes = longValue(params.get("maxBytes"));
        long maxAllowed = maxBytes > 0L ? Math.max(0L, maxBytes - offset) : MAX_SAFE_INTEGER;
        ctx.put("maxAllowed", Long.valueOf(maxAllowed));
        ctx.put("sliceMode", Boolean.valueOf(sliceMode));
        ctx.put("sliceBytes", Long.valueOf(longValue(params.get("sliceBytes"))));
        ctx.put("readTimeoutMS", Long.valueOf(longValue(params.get("readTimeoutMS"))));
        ctx.put("deadline", Long.valueOf(deadline));
        ctx.put("bodyLength", Long.valueOf(bodyLength));
        ctx.put("bodyLengthKnown", Boolean.valueOf(!transferChunked && hasContentLength && bodyLength > 0L));
        ctx.put("bodyComplete", Boolean.FALSE);
        ctx.put("pauseReason", "");
        ctx.put("bodyErrorCode", "");
        ctx.put("bodyErrorMessage", "");
        try {
            if (transferChunked) streamChunkedBody(ctx);
            else if (hasContentLength && bodyLength > 0L) streamFixedBody(ctx, bodyLength);
            else if (hasContentLength) ctx.put("bodyComplete", Boolean.TRUE);
            else streamUntilEofBody(ctx);
        } catch (SocketTimeoutException err) {
            if (sliceMode && System.currentTimeMillis() >= deadline) {
                ctx.put("pauseReason", "slice");
            } else {
                ctx.put("bodyErrorCode", "timeout");
                ctx.put("bodyErrorMessage", "read timed out");
            }
        } catch (Throwable err) {
            if (hasDlCode(err)) {
                ctx.put("bodyErrorCode", codeOf(err));
                ctx.put("bodyErrorMessage", messageOf(err));
            } else {
                ctx.put("bodyErrorCode", "network_error");
                ctx.put("bodyErrorMessage", messageOf(err));
            }
        }
        return mapOf(
            "written", ctx.get("written"),
            "pauseReason", ctx.get("pauseReason"),
            "bodyErrorCode", ctx.get("bodyErrorCode"),
            "bodyErrorMessage", ctx.get("bodyErrorMessage"),
            "bodyComplete", ctx.get("bodyComplete")
        );
    }

    private static String hashFile(String path) {
        FileInputStream input = null;
        try {
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            input = new FileInputStream(path);
            byte[] buffer = new byte[BUFFER_SIZE];
            int read;
            while ((read = input.read(buffer, 0, buffer.length)) >= 0) {
                if (read > 0) digest.update(buffer, 0, read);
            }
            return hex(digest.digest());
        } catch (Throwable err) {
            throw dlError("io_error", "failed to hash part file: " + messageOf(err));
        } finally {
            if (input != null) try { input.close(); } catch (Throwable ignored) {}
        }
    }

    private static boolean moveWithNio(String partPath, String destPath, boolean overwrite) {
        try {
            Object partNio = nioPath(partPath);
            Object destNio = nioPath(destPath);
            if (partNio == null || destNio == null) return false;
            Class pathClass = Class.forName("java.nio.file.Path");
            Class copyOption = Class.forName("java.nio.file.CopyOption");
            Class standardCopy = Class.forName("java.nio.file.StandardCopyOption");
            int count = overwrite ? 2 : 1;
            Object options = Array.newInstance(copyOption, count);
            Array.set(options, 0, standardCopy.getField("ATOMIC_MOVE").get(null));
            if (overwrite) Array.set(options, 1, standardCopy.getField("REPLACE_EXISTING").get(null));
            Class filesClass = Class.forName("java.nio.file.Files");
            Method move = filesClass.getMethod("move", new Class[]{pathClass, pathClass, options.getClass()});
            move.invoke(null, new Object[]{partNio, destNio, options});
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static void atomicReplace(String partPath, String destPath, boolean overwrite) {
        if (moveWithNio(partPath, destPath, overwrite)) return;
        File part = new File(partPath);
        File dest = new File(destPath);
        if (dest.exists() && !overwrite) {
            throw dlError("already_exists", "destination file appeared during download: " + destPath);
        }
        if (part.renameTo(dest)) return;
        if (overwrite && dest.exists()) {
            if (!dest.delete()) throw dlError("io_error", "atomic replace failed: cannot remove existing target");
            if (part.renameTo(dest)) return;
        }
        throw dlError("io_error", "atomic replace failed for " + destPath);
    }

    private static void updateBasicResponseState(Map task, URI current, int status, List responseHeaders) {
        synchronized (task) {
            task.put("http_status", Integer.valueOf(status));
            task.put("final_url", current.toString());
            task.put("response_headers", responseHeaders);
            task.put("updated_at", nowISO());
        }
    }

    private static void updateValidatorState(Map task, Map meta, boolean preserveExisting) {
        synchronized (task) {
            task.put("accept_ranges", meta.get("acceptRanges"));
            String etag = stringValue(meta.get("etag"));
            String lastModified = stringValue(meta.get("lastModified"));
            if (!preserveExisting || etag.length() > 0) task.put("etag", etag);
            if (!preserveExisting || lastModified.length() > 0) task.put("last_modified", lastModified);
            task.put("updated_at", nowISO());
        }
    }

    private static void markResumeInvalidated(Map task) {
        synchronized (task) {
            task.put("resume_invalidated", Boolean.TRUE);
        }
    }

    private static void validateResumeResponse(Map params, Map task, int status, Map meta, long existingOffset) {
        if (status == 416) {
            markResumeInvalidated(task);
            throw dlError("resume_invalidated", "server rejected resume range");
        }
        if (status == 200) {
            markResumeInvalidated(task);
            throw dlError("resume_invalidated", "server returned 200 for a resumed request");
        }
        if (status != 206) {
            markResumeInvalidated(task);
            throw dlError("resume_invalidated", "server returned HTTP " + status + " for a resumed request");
        }
        Map range = (Map) meta.get("contentRange");
        if (range == null || longValue(range.get("start")) != existingOffset) {
            markResumeInvalidated(task);
            throw dlError("resume_invalidated", "Content-Range start does not match the existing part offset");
        }
        long total = longValue(range.get("total"));
        long expectedTotal = longValue(params.get("expectedTotalBytes"));
        if (total >= 0L && expectedTotal > 0L && total != expectedTotal) {
            markResumeInvalidated(task);
            throw dlError("resume_invalidated", "resource total size changed");
        }
        String resumeETag = stringValue(params.get("resumeETag"));
        String etag = stringValue(meta.get("etag"));
        if (resumeETag.length() > 0 && etag.length() > 0 && !resumeETag.equals(etag)) {
            markResumeInvalidated(task);
            throw dlError("resume_invalidated", "resource ETag changed");
        }
        String resumeLastModified = stringValue(params.get("resumeLastModified"));
        String lastModified = stringValue(meta.get("lastModified"));
        if (resumeLastModified.length() > 0 && lastModified.length() > 0
            && !resumeLastModified.equals(lastModified)) {
            markResumeInvalidated(task);
            throw dlError("resume_invalidated", "resource Last-Modified changed");
        }
        if (total >= 0L) {
            synchronized (task) {
                task.put("total_bytes", Long.valueOf(total));
                task.put("total_bytes_known", Boolean.TRUE);
            }
        }
    }

    private static void validateFreshResponse(Map params, Map task, int status, Map meta) {
        if (status == 206) {
            Map range = (Map) meta.get("contentRange");
            if (range == null || longValue(range.get("start")) != 0L
                || longValue(range.get("total")) <= 0L
                || longValue(range.get("end")) + 1L != longValue(range.get("total"))) {
                throw dlError("network_error", "unexpected partial 206 response without Range request");
            }
        } else if (status != 200) {
            throw dlError("http_status_error", "HTTP status " + status);
        }
        long contentLength = longValue(meta.get("contentLength"));
        if (contentLength > 0L) {
            synchronized (task) {
                task.put("total_bytes", Long.valueOf(contentLength));
                task.put("total_bytes_known", Boolean.TRUE);
            }
            long expectedTotal = longValue(params.get("expectedTotalBytes"));
            if (expectedTotal > 0L && expectedTotal != contentLength) {
                markResumeInvalidated(task);
                throw dlError("resume_invalidated", "resource total size differs from expected_total_bytes");
            }
        }
    }

    private static void recordSliceProgress(Map task, long nextOffset) {
        String now = nowISO();
        synchronized (task) {
            task.put("slice_completed", Boolean.TRUE);
            task.put("status", "running");
            task.put("next_offset", Long.valueOf(nextOffset));
            task.put("bytes_downloaded", Long.valueOf(nextOffset));
            String started = stringValue(task.get("started_at"));
            if (started.length() == 0) {
                task.put("started_at", now);
                started = now;
            }
            task.put("updated_at", now);
            long elapsed = Math.max(1L, System.currentTimeMillis() - parseISODate(started));
            task.put("speed_bytes_per_sec", Long.valueOf(nextOffset * 1000L / elapsed));
        }
    }

    private static void markCompleted(Map task, URI current, long finalSize) {
        String finished = nowISO();
        synchronized (task) {
            task.put("final_url", current.toString());
            task.put("status", "completed");
            task.put("slice_completed", Boolean.TRUE);
            task.put("total_bytes", Long.valueOf(finalSize));
            task.put("total_bytes_known", Boolean.TRUE);
            task.put("can_retry", Boolean.FALSE);
            task.put("resume_invalidated", Boolean.FALSE);
            task.put("finished_at", finished);
            task.put("updated_at", finished);
            task.put("speed_bytes_per_sec", Long.valueOf(0L));
        }
        addEvent(task, "info", "complete", "Download completed", mapOf("bytes_downloaded", String.valueOf(finalSize)));
    }

    private Map fetchToPart(Map params, Map task, Map destCtx) {
        String taskID = stringValue(task.get("id"));
        String partPath = stringValue(destCtx.get("partPath"));
        String destPath = stringValue(destCtx.get("destPath"));
        boolean restart = boolValue(params.get("restart"));
        boolean resume = boolValue(params.get("resume"));
        long existingOffset = 0L;
        if (!restart && resume) {
            File partFile = new File(partPath);
            if (pathExistsNoFollow(partFile)) {
                if (isSymbolicLink(partFile) || !partFile.isFile()) {
                    throw dlError("invalid_path", "part path is not a regular file");
                }
                existingOffset = partFile.length();
            }
        }
        long maxBytes = longValue(params.get("maxBytes"));
        if (maxBytes > 0L && existingOffset > maxBytes) {
            throw dlError("max_bytes_exceeded", "existing part exceeds max_bytes");
        }
        URI current = validateURL(stringValue(params.get("url")));
        String currentOrigin = originOf(current);
        List headers = copyHeaders((List) params.get("headers"));
        int redirectCount = 0;
        int maxRedirects = intValue(params.get("maxRedirects"));
        boolean followRedirects = boolValue(params.get("followRedirects"));
        boolean sliceMode = boolValue(params.get("chunked"));
        boolean overwrite = boolValue(params.get("overwrite"));
        while (true) {
            Map runtime = getRuntime(taskID);
            if (runtimeFlag(runtime, "closeRequested")) {
                throw dlError("interrupted", "download interrupted by plugin unload");
            }
            if (runtimeFlag(runtime, "cancelRequested")) {
                throw dlError("canceled", "download canceled");
            }
            Map extra = new LinkedHashMap();
            if (existingOffset > 0L) {
                extra.put("Range", "bytes=" + existingOffset + "-");
                String resumeETag = stringValue(params.get("resumeETag")).trim();
                String resumeLastModified = stringValue(params.get("resumeLastModified"));
                if (resumeETag.length() > 0 && !resumeETag.toUpperCase(Locale.ENGLISH).startsWith("W/")) {
                    extra.put("If-Range", resumeETag);
                } else if (resumeLastModified.length() > 0) {
                    extra.put("If-Range", resumeLastModified);
                }
            }
            List requestHeaders = requestHeaderLines(headers, current, extra, "");
            Map response = null;
            try {
                response = openResponse(params, current, "GET", requestHeaders, runtime);
                int status = intValue(response.get("status"));
                List responseHeaders = (List) response.get("headers");
                Map meta = (Map) response.get("meta");
                updateBasicResponseState(task, current, status, responseHeaders);
                if (stringValue(params.get("proxyURL")).length() > 0 && status == 407) {
                    throw dlError("proxy_connect_failed", "HTTP proxy returned 407");
                }
                String location = stringValue(meta.get("location"));
                if (followRedirects && isRedirectStatus(status) && location.length() > 0) {
                    if (redirectCount >= maxRedirects) {
                        throw dlError("redirect_limit_exceeded", "redirect limit exceeded");
                    }
                    synchronized (task) {
                        List redirects = (List) task.get("redirects");
                        redirects.add(mapOf(
                            "url", current.toString(),
                            "status_code", Integer.valueOf(status),
                            "location", location
                        ));
                    }
                    URI next = resolveRedirect(current, location);
                    String nextOrigin = originOf(next);
                    if (!nextOrigin.equals(currentOrigin)) headers = stripSensitiveHeaders(headers);
                    current = next;
                    currentOrigin = nextOrigin;
                    redirectCount++;
                    closeResponse(response, runtime);
                    response = null;
                    addEvent(task, "info", "redirect", "Following redirect", mapOf(
                        "status_code", String.valueOf(status),
                        "location", next.toString()
                    ));
                    continue;
                }
                if (isRedirectStatus(status)) {
                    throw dlError("http_status_error", "HTTP redirect returned without following");
                }
                if (existingOffset > 0L) {
                    validateResumeResponse(params, task, status, meta, existingOffset);
                    updateValidatorState(task, meta, true);
                } else {
                    validateFreshResponse(params, task, status, meta);
                    updateValidatorState(task, meta, false);
                }

                FileOutputStream fileOut;
                try {
                    fileOut = new FileOutputStream(partPath, existingOffset > 0L && !restart);
                } catch (Throwable err) {
                    throw dlError("io_error", messageOf(err));
                }
                synchronized (task) {
                    task.put("part_path", partPath);
                    if (stringValue(task.get("started_at")).length() == 0) task.put("started_at", nowISO());
                }
                long started = System.currentTimeMillis();
                long deadline = sliceMode ? started + longValue(params.get("sliceMS")) : Long.MAX_VALUE;
                Map streamResult;
                try {
                    streamResult = streamBody(response, params, task, fileOut, existingOffset, deadline, sliceMode, runtime);
                    try { fileOut.getFD().sync(); } catch (Throwable ignored) {}
                } finally {
                    try { fileOut.close(); } catch (Throwable ignored) {}
                    closeResponse(response, runtime);
                    response = null;
                }
                String pauseReason = stringValue(streamResult.get("pauseReason"));
                String bodyErrorCode = stringValue(streamResult.get("bodyErrorCode"));
                String bodyErrorMessage = stringValue(streamResult.get("bodyErrorMessage"));
                long written = longValue(streamResult.get("written"));
                if (bodyErrorCode.length() > 0) throw dlError(bodyErrorCode, bodyErrorMessage);
                if ("max_bytes_exceeded".equals(pauseReason)) {
                    throw dlError("max_bytes_exceeded", "download exceeded max_bytes");
                }
                if ("slice".equals(pauseReason)) {
                    recordSliceProgress(task, existingOffset + written);
                    return mapOf("terminal", Boolean.FALSE, "sliceCompleted", Boolean.TRUE);
                }
                long finalSize = existingOffset + written;
                synchronized (task) {
                    task.put("bytes_downloaded", Long.valueOf(finalSize));
                    task.put("next_offset", Long.valueOf(finalSize));
                }
                boolean totalKnown;
                long totalBytes;
                synchronized (task) {
                    totalKnown = boolValue(task.get("total_bytes_known"));
                    totalBytes = longValue(task.get("total_bytes"));
                }
                if (totalKnown && totalBytes >= 0L && finalSize != totalBytes) {
                    throw dlError("network_error", "downloaded size does not match expected total size");
                }
                String sha = hashFile(partPath);
                if (runtimeFlag(runtime, "closeRequested")) {
                    throw dlError("interrupted", "download interrupted by plugin unload");
                }
                if (runtimeFlag(runtime, "cancelRequested")) {
                    try { unlinkPart(destCtx); } catch (Throwable ignored) {}
                    throw dlError("canceled", "download canceled");
                }
                synchronized (task) {
                    task.put("sha256", sha);
                }
                String expectedSha = stringValue(params.get("expectedSHA256"));
                if (expectedSha.length() > 0 && !expectedSha.equalsIgnoreCase(sha)) {
                    synchronized (task) {
                        task.put("checksum_verified", Boolean.FALSE);
                        task.put("can_retry", Boolean.TRUE);
                    }
                    throw dlError("checksum_mismatch", "SHA-256 mismatch: expected " + expectedSha + ", got " + sha);
                }
                synchronized (task) {
                    task.put("checksum_verified", Boolean.valueOf(expectedSha.length() > 0));
                }
                File destFile = new File(destPath);
                if (pathExistsNoFollow(destFile)) {
                    if (isSymbolicLink(destFile) || !destFile.isFile()) {
                        throw dlError("invalid_path", "destination path changed to a non-regular file");
                    }
                    if (!overwrite) throw dlError("already_exists", "destination file appeared during download");
                }
                atomicReplace(partPath, destPath, overwrite);
                markCompleted(task, current, finalSize);
                return mapOf("terminal", Boolean.TRUE, "sliceCompleted", Boolean.TRUE);
            } finally {
                if (response != null) closeResponse(response, runtime);
            }
        }
    }

    private static Map newRuntime() {
        Map runtime = new LinkedHashMap();
        runtime.put("cancelRequested", Boolean.FALSE);
        runtime.put("closeRequested", Boolean.FALSE);
        runtime.put("requestOpen", Boolean.FALSE);
        runtime.put("socket", null);
        return runtime;
    }

    private static boolean runtimeFlag(Map runtime, String key) {
        if (runtime == null) return false;
        synchronized (runtime) {
            return boolValue(runtime.get(key));
        }
    }

    private void closeRuntimeSocket(Map runtime) {
        if (runtime == null) return;
        Socket socket;
        synchronized (runtime) {
            socket = (Socket) runtime.get("socket");
            runtime.put("socket", null);
            runtime.put("requestOpen", Boolean.FALSE);
        }
        closeQuietly(socket);
    }

    private static String taskStatus(Map task) {
        synchronized (task) {
            return stringValue(task.get("status"));
        }
    }

    private void removeRuntime(String taskID, Map runtime) {
        synchronized (taskLock) {
            if (runtimes.get(taskID) == runtime) runtimes.remove(taskID);
        }
    }

    private void finalizeCanceled(Map task, Map destCtx, boolean deletePart) {
        String now = nowISO();
        synchronized (task) {
            task.put("status", "canceled");
            task.put("error_code", "canceled");
            task.put("error_message", "download canceled");
            task.put("finished_at", now);
            task.put("updated_at", now);
            task.put("can_retry", Boolean.TRUE);
            task.put("speed_bytes_per_sec", Long.valueOf(0L));
        }
        addEvent(task, "info", "cancel", "Download canceled", null);
        if (deletePart) {
            try { unlinkPart(destCtx); } catch (Throwable ignored) {}
        }
        pruneTerminalTasks();
    }

    private void executeBackgroundThread(String taskID) {
        Map task = taskById(taskID);
        Map runtime = getRuntime(taskID);
        if (task == null || runtime == null) return;
        Map params = (Map) runtime.get("params");
        Map destCtx = (Map) runtime.get("destCtx");
        if (params == null || destCtx == null) {
            removeRuntime(taskID, runtime);
            return;
        }
        try {
            Map result = fetchToPart(params, task, destCtx);
            if (runtimeFlag(runtime, "closeRequested")) return;
            if (runtimeFlag(runtime, "cancelRequested")) {
                finalizeCanceled(task, destCtx, true);
                return;
            }
            if (!boolValue(result.get("terminal"))) {
                setError(task, "io_error", "background task unexpectedly paused");
            }
        } catch (Throwable err) {
            if (runtimeFlag(runtime, "closeRequested")) return;
            if (runtimeFlag(runtime, "cancelRequested")) {
                finalizeCanceled(task, destCtx, true);
                return;
            }
            setError(task, codeOf(err), messageOf(err));
        } finally {
            removeRuntime(taskID, runtime);
        }
    }

    private void startBackgroundTask(Map task, Map destCtx, Map runtime) {
        String now = nowISO();
        String taskID = stringValue(task.get("id"));
        synchronized (task) {
            task.put("status", "running");
            if (stringValue(task.get("started_at")).length() == 0) task.put("started_at", now);
            task.put("updated_at", now);
        }
        addEvent(task, "info", "start", "Download started", mapOf(
            "url", stringValue(((Map) task.get("request")).get("url")),
            "dest_path", stringValue(destCtx.get("destPath"))
        ));
        String threadKey;
        synchronized (taskLock) {
            threadSeq++;
            threadKey = taskID + "#" + threadSeq;
            threadTaskIds.put(threadKey, taskID);
        }
        try {
            Thread thread = new Thread(this, threadKey);
            thread.setDaemon(true);
            thread.start();
        } catch (Throwable err) {
            synchronized (taskLock) {
                threadTaskIds.remove(threadKey);
                if (tasks.get(taskID) == task) tasks.remove(taskID);
                if (runtimes.get(taskID) == runtime) runtimes.remove(taskID);
            }
            throw dlError("io_error", "failed to start download thread: " + messageOf(err));
        }
    }

    private Map runStart(Map params) {
        String taskID = stringValue(params.get("taskID"));
        if (taskID.length() == 0) {
            taskID = generateTaskID();
            params.put("taskID", taskID);
        }
        validateTaskID(taskID);
        boolean chunked = boolValue(params.get("chunked"));
        String mode = chunked ? "chunked" : "background";
        Map existing = taskById(taskID);
        if (existing != null && isActiveStatus(taskStatus(existing))) {
            throw dlError("task_in_progress", "task is already active: " + taskID);
        }
        if (!chunked && existing == null && activeTaskCount() >= MAX_ACTIVE_TASKS) {
            throw dlError("too_many_tasks", "maximum active task count reached");
        }
        Map destCtx = destinationContext(params, true);
        if (chunked) return runChunkedStart(params, taskID, destCtx);
        Map task = newTask(params, mode, taskID);
        task.put("part_path", stringValue(destCtx.get("partPath")));
        Map runtime = newRuntime();
        runtime.put("params", params);
        runtime.put("destCtx", destCtx);
        runtime.put("task", task);
        synchronized (taskLock) {
            Map current = (Map) tasks.get(taskID);
            if (current != null && isActiveStatus(taskStatus(current))) {
                throw dlError("task_in_progress", "task is already active: " + taskID);
            }
            tasks.put(taskID, task);
            runtimes.put(taskID, runtime);
        }
        startBackgroundTask(task, destCtx, runtime);
        return mapOf("task", task, "failed", Boolean.FALSE);
    }

    private Map runChunkedStart(Map params, String taskID, Map destCtx) {
        Map task = newTask(params, "chunked", taskID);
        task.put("part_path", stringValue(destCtx.get("partPath")));
        task.put("part_exists", Boolean.FALSE);
        String now = nowISO();
        synchronized (task) {
            task.put("status", "running");
            task.put("started_at", now);
            task.put("updated_at", now);
        }
        String partPath = stringValue(destCtx.get("partPath"));
        if (!boolValue(params.get("restart")) && boolValue(params.get("resume"))) {
            File partFile = new File(partPath);
            if (pathExistsNoFollow(partFile)) {
                if (isSymbolicLink(partFile) || !partFile.isFile()) {
                    throw dlError("invalid_path", "part path is not a regular file");
                }
                long bytes = partFile.length();
                synchronized (task) {
                    task.put("bytes_downloaded", Long.valueOf(bytes));
                    task.put("next_offset", Long.valueOf(bytes));
                    task.put("part_exists", Boolean.TRUE);
                }
            }
        }
        Map runtime = newRuntime();
        runtime.put("params", params);
        runtime.put("destCtx", destCtx);
        runtime.put("task", task);
        synchronized (taskLock) {
            tasks.put(taskID, task);
            runtimes.put(taskID, runtime);
        }
        try {
            Map result = fetchToPart(params, task, destCtx);
            if (runtimeFlag(runtime, "closeRequested")) {
                return mapOf("task", task, "failed", Boolean.FALSE);
            }
            if (runtimeFlag(runtime, "cancelRequested")) {
                finalizeCanceled(task, destCtx, true);
                return mapOf("task", task, "failed", Boolean.TRUE, "code", "canceled", "message", "download canceled");
            }
            if (!boolValue(result.get("terminal"))) {
                synchronized (task) {
                    if (!"completed".equals(stringValue(task.get("status")))) {
                        task.put("status", "running");
                        task.put("slice_completed", Boolean.TRUE);
                    }
                    task.put("updated_at", nowISO());
                }
                synchronized (taskLock) {
                    if (tasks.get(taskID) == task) tasks.remove(taskID);
                }
                return mapOf("task", task, "failed", Boolean.FALSE);
            }
            pruneTerminalTasks();
            return mapOf("task", task, "failed", Boolean.FALSE);
        } catch (Throwable err) {
            if (runtimeFlag(runtime, "closeRequested")) {
                return mapOf("task", task, "failed", Boolean.FALSE);
            }
            if (runtimeFlag(runtime, "cancelRequested")) {
                finalizeCanceled(task, destCtx, true);
                return mapOf("task", task, "failed", Boolean.TRUE, "code", "canceled", "message", "download canceled");
            }
            String code = codeOf(err);
            String message = messageOf(err);
            if ("resume_invalidated".equals(code) || "max_bytes_exceeded".equals(code)
                || "checksum_mismatch".equals(code)) {
                String finished = nowISO();
                synchronized (task) {
                    task.put("status", "failed");
                    task.put("error_code", code);
                    task.put("error_message", message);
                    task.put("can_retry", Boolean.TRUE);
                    task.put("resume_invalidated", Boolean.valueOf("resume_invalidated".equals(code)));
                    task.put("finished_at", finished);
                    task.put("updated_at", finished);
                    task.put("speed_bytes_per_sec", Long.valueOf(0L));
                }
                addEvent(task, "error", "error", message, mapOf("error_code", code));
                pruneTerminalTasks();
            } else {
                setError(task, code, message);
            }
            return mapOf("task", task, "failed", Boolean.TRUE, "code", code, "message", message);
        } finally {
            removeRuntime(taskID, runtime);
        }
    }

    private Map runCancel(Map params) {
        String taskID = stringValue(params.get("taskID"));
        boolean chunked = boolValue(params.get("chunked"));
        if (chunked) {
            Map destCtx = destinationContext(params, false);
            Map task = taskById(taskID);
            Map runtime = getRuntime(taskID);
            if (task != null && isActiveStatus(taskStatus(task)) && runtime != null) {
                synchronized (task) {
                    task.put("status", "canceling");
                    task.put("updated_at", nowISO());
                }
                synchronized (runtime) {
                    runtime.put("cancelRequested", Boolean.TRUE);
                }
                closeRuntimeSocket(runtime);
                return task;
            }
            unlinkPart(destCtx);
            synchronized (taskLock) {
                tasks.remove(taskID);
                runtimes.remove(taskID);
            }
            Map state = newTask(params, "chunked", taskID);
            String now = nowISO();
            synchronized (state) {
                state.put("status", "canceled");
                state.put("error_code", "canceled");
                state.put("error_message", "download canceled");
                state.put("finished_at", now);
                state.put("updated_at", now);
            }
            return state;
        }
        Map task = taskById(taskID);
        if (task == null || !isActiveStatus(taskStatus(task))) {
            throw dlError("task_not_found", "active task not found: " + taskID);
        }
        String activeDest = stringValue(((Map) task.get("request")).get("dest_path"));
        String requestedDest = stringValue(params.get("destPath"));
        if (!activeDest.equals(requestedDest)) {
            String activeCanonical = pathExistsNoFollow(new File(activeDest))
                ? canonicalAllowMissing(activeDest) : activeDest;
            String requestedCanonical = canonicalAllowMissing(requestedDest);
            if (!comparablePath(activeCanonical).equals(comparablePath(requestedCanonical))
                && !comparablePath(activeDest).equals(comparablePath(requestedDest))) {
                throw dlError("invalid_argument", "dest_path does not match the task destination");
            }
        }
        Map runtime = getRuntime(taskID);
        synchronized (task) {
            task.put("status", "canceling");
            task.put("updated_at", nowISO());
        }
        if (runtime != null) {
            synchronized (runtime) {
                runtime.put("cancelRequested", Boolean.TRUE);
            }
            closeRuntimeSocket(runtime);
        } else {
            finalizeCanceled(task, destinationContext(params, false), true);
        }
        return task;
    }

    private Map probeAttempt(Map params, String method, Map rangeExtra) {
        URI current = validateURL(stringValue(params.get("url")));
        String currentOrigin = originOf(current);
        List headers = copyHeaders((List) params.get("headers"));
        List redirects = newList();
        int redirectCount = 0;
        int maxRedirects = intValue(params.get("maxRedirects"));
        boolean followRedirects = boolValue(params.get("followRedirects"));
        while (true) {
            Map extra = new LinkedHashMap();
            if (rangeExtra != null) extra.putAll(rangeExtra);
            List requestHeaders = requestHeaderLines(headers, current, extra, "");
            Map response = null;
            try {
                response = openResponse(params, current, method, requestHeaders, null);
                int status = intValue(response.get("status"));
                List responseHeaders = (List) response.get("headers");
                Map meta = (Map) response.get("meta");
                String location = stringValue(meta.get("location"));
                if (followRedirects && isRedirectStatus(status) && location.length() > 0) {
                    if (redirectCount >= maxRedirects) {
                        throw dlError("redirect_limit_exceeded", "redirect limit exceeded");
                    }
                    redirects.add(mapOf(
                        "url", current.toString(),
                        "status_code", Integer.valueOf(status),
                        "location", location
                    ));
                    URI next = resolveRedirect(current, location);
                    String nextOrigin = originOf(next);
                    if (!nextOrigin.equals(currentOrigin)) headers = stripSensitiveHeaders(headers);
                    current = next;
                    currentOrigin = nextOrigin;
                    redirectCount++;
                    continue;
                }
                if (stringValue(params.get("proxyURL")).length() > 0 && status == 407) {
                    return mapOf(
                        "errorCode", "proxy_connect_failed",
                        "errorMessage", "HTTP proxy returned 407",
                        "statusCode", Integer.valueOf(status),
                        "finalURL", current.toString(),
                        "meta", meta,
                        "redirects", redirects,
                        "method", method,
                        "filenameHint", ""
                    );
                }
                if (status < 200 || status >= 300) {
                    return mapOf(
                        "errorCode", "http_status_error",
                        "errorMessage", "HTTP status " + status,
                        "statusCode", Integer.valueOf(status),
                        "finalURL", current.toString(),
                        "meta", meta,
                        "redirects", redirects,
                        "method", method,
                        "filenameHint", ""
                    );
                }
                return mapOf(
                    "errorCode", "",
                    "errorMessage", "",
                    "statusCode", Integer.valueOf(status),
                    "finalURL", current.toString(),
                    "meta", meta,
                    "redirects", redirects,
                    "method", method,
                    "filenameHint", filenameHint(current, responseHeaders)
                );
            } finally {
                if (response != null) closeResponse(response, null);
            }
        }
    }

    private Map runProbe(Map params) {
        long started = System.currentTimeMillis();
        try {
            Map result = probeAttempt(params, "HEAD", null);
            int status = intValue(result.get("statusCode"));
            String errorCode = stringValue(result.get("errorCode"));
            if ("http_status_error".equals(errorCode) && (status == 405 || status == 501)) {
                result = probeAttempt(params, "GET", mapOf("Range", "bytes=0-0"));
                status = intValue(result.get("statusCode"));
                errorCode = stringValue(result.get("errorCode"));
            }
            Map meta = (Map) result.get("meta");
            List redirects = (List) result.get("redirects");
            if (redirects == null) redirects = newList();
            Map fields = emptyResponseFields();
            if (errorCode.length() > 0) {
                fields.put("ok", "0");
                fields.put("error_code", errorCode);
                fields.put("error_message", stringValue(result.get("errorMessage")));
                fields.put("http_status", String.valueOf(status));
                fields.put("final_url", stringValue(result.get("finalURL")));
                fields.put("headers_json", toJSON(meta == null ? newList() : meta.get("headers")));
                fields.put("redirects_json", toJSON(redirects));
                fields.put("events_json", "[]");
                fields.put("content_length", meta == null ? "0" : stringValue(meta.get("contentLength")));
                fields.put("accept_ranges", meta == null ? "0" : flagField(meta, "acceptRanges"));
                fields.put("etag", meta == null ? "" : stringValue(meta.get("etag")));
                fields.put("last_modified", meta == null ? "" : stringValue(meta.get("lastModified")));
                fields.put("filename_hint", "");
                return fields;
            }
            List events = newList();
            events.add(makeEvent("info", "probe", "Probe completed", mapOf(
                "method", stringValue(result.get("method")),
                "duration_ms", String.valueOf(System.currentTimeMillis() - started)
            )));
            fields.put("ok", "1");
            fields.put("error_code", "");
            fields.put("error_message", "");
            fields.put("status", "completed");
            fields.put("http_status", String.valueOf(status));
            fields.put("final_url", stringValue(result.get("finalURL")));
            fields.put("content_length", meta == null ? "0" : stringValue(meta.get("contentLength")));
            fields.put("accept_ranges", meta == null ? "0" : flagField(meta, "acceptRanges"));
            fields.put("etag", meta == null ? "" : stringValue(meta.get("etag")));
            fields.put("last_modified", meta == null ? "" : stringValue(meta.get("lastModified")));
            fields.put("filename_hint", stringValue(result.get("filenameHint")));
            fields.put("headers_json", toJSON(meta == null ? newList() : meta.get("headers")));
            fields.put("redirects_json", toJSON(redirects));
            fields.put("events_json", toJSON(events));
            return fields;
        } catch (Throwable err) {
            String code = codeOf(err);
            String message = messageOf(err);
            Map fields = emptyResponseFields();
            fields.put("ok", "0");
            fields.put("error_code", code);
            fields.put("error_message", message);
            List events = newList();
            events.add(makeEvent("error", "probe", message, mapOf("error_code", code)));
            fields.put("events_json", toJSON(events));
            fields.put("filename_hint", "");
            return fields;
        }
    }
}
