import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.BindException;
import java.net.ConnectException;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.NoRouteToHostException;
import java.net.PortUnreachableException;
import java.net.Socket;
import java.net.SocketException;
import java.net.SocketTimeoutException;
import java.net.UnknownHostException;
import java.util.Locale;
import java.util.Map;
import java.util.Random;

/**
 * NoOne Egress Probe Plugin (net.egress_probe v1.0.0) for Java 5+ (bytecode 49.0).
 * Customizable TCP, UDP, ICMP (system ping) and DNS probes from the target host for
 * egress testing. Failed reachability is a normal probe result (ok=1, reachable=0).
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO lambdas.
 *
 * ABI: plugin.equals(new Object[]{"exec", argsMap, outMap}) writes String values to outMap;
 *      plugin.equals(new Object[]{"close"}) returns true.
 */
public final class EgressProbePlugin {

    private static final int DEFAULT_TIMEOUT_MS = 3000;
    private static final int MIN_TIMEOUT_MS = 100;
    private static final int MAX_TIMEOUT_MS = 15000;

    private static final int MAX_RESPONSE_BYTES = 8192;
    private static final int MAX_DNS_RESPONSE_HEX_BYTES = 4096;
    private static final int MAX_DNS_ANSWERS = 32;
    private static final int MAX_PAYLOAD_BYTES = 1048576;
    private static final int MAX_PING_OUTPUT_CHARS = 2000;
    private static final int PING_CAPTURE_BYTES = 16384;
    private static final int MAX_SYSTEM_ADDRESSES = 64;

    private static final char[] HEX_DIGITS = "0123456789abcdef".toCharArray();
    private static final Random DNS_RANDOM = new Random(System.currentTimeMillis() ^ 0x5DEECE66DL);

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (!(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        Map args = (Map) ctx[1];
        Map out = (Map) ctx[2];
        try {
            runExec(args, out);
        } catch (Throwable t) {
            try {
                out.put("ok", "0");
                out.put("error_code", "internal_error");
                out.put("error_message", describe(t));
            } catch (Throwable ignored) {}
        }
        return true;
    }

    private static void runExec(Map args, Map out) {
        String protocol = argStr(args, "protocol", "").trim().toLowerCase(Locale.ENGLISH);
        if (protocol.length() == 0) {
            fail(out, "invalid_argument", "protocol is required: tcp, udp, icmp or dns");
            return;
        }
        int timeoutMs = argTimeout(args);
        if ("tcp".equals(protocol)) {
            handleTcp(args, out, timeoutMs);
        } else if ("udp".equals(protocol)) {
            handleUdp(args, out, timeoutMs);
        } else if ("icmp".equals(protocol)) {
            handleIcmp(args, out, timeoutMs);
        } else if ("dns".equals(protocol)) {
            handleDns(args, out, timeoutMs);
        } else {
            fail(out, "invalid_argument", "unsupported protocol: " + cap(protocol, 80) + " (expected tcp, udp, icmp or dns)");
        }
    }

    // ==================== Argument helpers ====================

    private static String argStr(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            if (b.length == 0) return def;
            try {
                return new String(b, "UTF-8");
            } catch (Throwable ignored) {
                return new String(b);
            }
        }
        String s = String.valueOf(v);
        return s.length() > 0 ? s : def;
    }

    private static int argTimeout(Map args) {
        Object v = args.get("timeout_ms");
        long value = DEFAULT_TIMEOUT_MS;
        if (v instanceof Number) {
            value = ((Number) v).longValue();
        } else {
            String s = argStr(args, "timeout_ms", "").trim();
            if (s.length() > 0) {
                try {
                    value = Long.parseLong(s);
                } catch (Throwable ignored) {
                    value = DEFAULT_TIMEOUT_MS;
                }
            }
        }
        if (value < MIN_TIMEOUT_MS) value = MIN_TIMEOUT_MS;
        if (value > MAX_TIMEOUT_MS) value = MAX_TIMEOUT_MS;
        return (int) value;
    }

    private static boolean argBool(Map args, String key, boolean def) {
        String s = argStr(args, key, "").trim().toLowerCase(Locale.ENGLISH);
        if (s.length() == 0) return def;
        if ("1".equals(s) || "true".equals(s) || "yes".equals(s) || "on".equals(s)) return true;
        if ("0".equals(s) || "false".equals(s) || "no".equals(s) || "off".equals(s)) return false;
        return def;
    }

    private static int parsePortText(String s) {
        if (s == null) return -1;
        s = s.trim();
        if (s.length() == 0) return -1;
        int p;
        try {
            p = Integer.parseInt(s);
        } catch (Throwable ignored) {
            return -1;
        }
        if (p < 1 || p > 65535) return -1;
        return p;
    }

    /** Returns payload bytes; returns null after recording invalid_argument on failure. */
    private static byte[] probePayload(Map args, Map out, boolean defaultProbe) {
        String hex = argStr(args, "payload_hex", "").trim();
        if (hex.length() > 0) {
            byte[] decoded = decodeHex(hex);
            if (decoded == null) {
                fail(out, "invalid_argument", "payload_hex must be hexadecimal with an even number of digits");
                return null;
            }
            if (decoded.length > MAX_PAYLOAD_BYTES) {
                fail(out, "invalid_argument", "payload exceeds " + MAX_PAYLOAD_BYTES + " bytes");
                return null;
            }
            return decoded;
        }
        String text = argStr(args, "payload", "");
        if (text.length() == 0 && defaultProbe) text = "noone-probe";
        byte[] payload = utf8(text);
        if (payload.length > MAX_PAYLOAD_BYTES) {
            fail(out, "invalid_argument", "payload exceeds " + MAX_PAYLOAD_BYTES + " bytes");
            return null;
        }
        return payload;
    }

    private static byte[] decodeHex(String s) {
        String t = s.trim();
        if (t.startsWith("0x") || t.startsWith("0X")) t = t.substring(2);
        StringBuilder digits = new StringBuilder(t.length());
        int i;
        for (i = 0; i < t.length(); i++) {
            char c = t.charAt(i);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ':' || c == '-' || c == '_') continue;
            if (hexValue(c) < 0) return null;
            digits.append(c);
        }
        if ((digits.length() & 1) != 0) return null;
        byte[] out = new byte[digits.length() / 2];
        for (i = 0; i < out.length; i++) {
            int hi = hexValue(digits.charAt(i * 2));
            int lo = hexValue(digits.charAt(i * 2 + 1));
            out[i] = (byte) ((hi << 4) | lo);
        }
        return out;
    }

    private static int hexValue(char c) {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    // ==================== Shared helpers ====================

    private static void fail(Map out, String code, String message) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", message != null ? message : code);
    }

    private static String toHex(byte[] data, int length) {
        if (length < 0) length = 0;
        if (length > data.length) length = data.length;
        char[] out = new char[length * 2];
        int i;
        for (i = 0; i < length; i++) {
            int v = data[i] & 0xff;
            out[i * 2] = HEX_DIGITS[v >>> 4];
            out[i * 2 + 1] = HEX_DIGITS[v & 0x0f];
        }
        return new String(out);
    }

    private static byte[] utf8(String s) {
        try {
            return s.getBytes("UTF-8");
        } catch (Throwable ignored) {
            return s.getBytes();
        }
    }

    private static String fromUtf8(byte[] data, int offset, int length) {
        if (length <= 0) return "";
        if (offset < 0) offset = 0;
        if (offset + length > data.length) length = data.length - offset;
        if (length <= 0) return "";
        try {
            return new String(data, offset, length, "UTF-8");
        } catch (Throwable ignored) {
            return new String(data, offset, length);
        }
    }

    private static String fromUtf8(byte[] data, int length) {
        return fromUtf8(data, 0, length);
    }

    private static String cap(String s, int maxChars) {
        if (s == null) return "";
        if (maxChars < 0) maxChars = 0;
        if (s.length() <= maxChars) return s;
        return s.substring(0, maxChars);
    }

    private static String describe(Throwable t) {
        if (t == null) return "unknown error";
        String name = t.getClass().getName();
        int dot = name.lastIndexOf('.');
        if (dot >= 0 && dot + 1 < name.length()) name = name.substring(dot + 1);
        String msg = null;
        try {
            msg = t.getMessage();
        } catch (Throwable ignored) {}
        if (msg == null || msg.length() == 0) return cap(name, 500);
        return cap(name + ": " + msg, 500);
    }

    private static long elapsedMs(long startNanos) {
        long v = (System.nanoTime() - startNanos) / 1000000L;
        return v < 0 ? 0 : v;
    }

    private static int remainingMs(long deadlineNanos) {
        long rem = deadlineNanos - System.nanoTime();
        if (rem <= 0) return 0;
        long ms = rem / 1000000L;
        if (ms < 1) return 1;
        if (ms > 2147483647L) return 2147483647;
        return (int) ms;
    }

    private static String netErrorCode(Throwable t) {
        if (t == null) return "probe_failed";
        if (t instanceof SocketTimeoutException) return "timeout";
        if (t instanceof UnknownHostException) return "resolve_failed";
        if (t instanceof ConnectException) return "connect_failed";
        if (t instanceof NoRouteToHostException) return "no_route";
        if (t instanceof PortUnreachableException) return "port_unreachable";
        if (t instanceof BindException) return "bind_failed";
        if (t instanceof SocketException) return "socket_error";
        if (t instanceof SecurityException) return "permission_denied";
        if (t instanceof IllegalArgumentException) return "invalid_argument";
        if (t instanceof IOException) return "io_error";
        return "probe_failed";
    }

    // ==================== TCP ====================

    private static void handleTcp(Map args, Map out, int timeoutMs) {
        String host = argStr(args, "host", "").trim();
        if (host.length() == 0) {
            fail(out, "invalid_argument", "host is required for tcp");
            return;
        }
        int port = parsePortText(argStr(args, "port", ""));
        if (port < 0) {
            fail(out, "invalid_argument", "port is required and must be an integer from 1 to 65535");
            return;
        }
        byte[] payload = probePayload(args, out, false);
        if (payload == null) return;
        boolean readResponse = argBool(args, "read_response", true);

        out.put("ok", "1");
        out.put("protocol", "tcp");
        out.put("host", host);
        out.put("port", String.valueOf(port));
        out.put("reachable", "0");
        out.put("connected", "0");
        out.put("latency_ms", "0");
        out.put("response_bytes", "0");
        out.put("response_hex", "");
        out.put("response_text", "");
        out.put("local_address", "");

        long t0 = System.nanoTime();
        long deadline = t0 + (long) timeoutMs * 1000000L;
        Socket sock = new Socket();
        try {
            InetSocketAddress target = new InetSocketAddress(host, port);
            sock.connect(target, timeoutMs);
        } catch (Throwable t) {
            out.put("latency_ms", String.valueOf(elapsedMs(t0)));
            out.put("error_code", netErrorCode(t));
            out.put("error_message", describe(t));
            try { sock.close(); } catch (Throwable ignored) {}
            return;
        }

        out.put("reachable", "1");
        out.put("connected", "1");
        out.put("latency_ms", String.valueOf(elapsedMs(t0)));
        try {
            out.put("local_address", sock.getLocalAddress().getHostAddress() + ":" + sock.getLocalPort());
        } catch (Throwable ignored) {}

        byte[] buf = new byte[MAX_RESPONSE_BYTES];
        int n = 0;
        boolean canRead = readResponse;
        try {
            if (payload.length > 0) {
                try {
                    OutputStream os = sock.getOutputStream();
                    os.write(payload);
                    os.flush();
                } catch (Throwable wt) {
                    canRead = false;
                    out.put("error_code", "write_failed");
                    out.put("error_message", describe(wt));
                }
            }
            if (canRead) {
                InputStream in = null;
                try {
                    in = sock.getInputStream();
                } catch (Throwable gt) {
                    canRead = false;
                    out.put("error_code", "read_failed");
                    out.put("error_message", describe(gt));
                }
                while (in != null && n < buf.length) {
                    int rem = remainingMs(deadline);
                    if (rem <= 0) {
                        out.put("error_code", "read_timeout");
                        out.put("error_message", "timed out waiting for response after " + timeoutMs + " ms");
                        break;
                    }
                    try {
                        sock.setSoTimeout(rem);
                    } catch (Throwable ignored) {}
                    boolean readTimedOut = false;
                    try {
                        int r = in.read(buf, n, buf.length - n);
                        if (r < 0) break;
                        if (r == 0) break;
                        n += r;
                    } catch (SocketTimeoutException ste) {
                        readTimedOut = true;
                    } catch (Throwable rt) {
                        out.put("error_code", "read_failed");
                        out.put("error_message", describe(rt));
                        break;
                    }
                    if (readTimedOut) {
                        out.put("error_code", "read_timeout");
                        out.put("error_message", "timed out waiting for response after " + timeoutMs + " ms");
                        break;
                    }
                }
                if (n >= buf.length) out.put("response_truncated", "1");
            }
        } finally {
            out.put("response_bytes", String.valueOf(n));
            out.put("response_hex", toHex(buf, n));
            out.put("response_text", fromUtf8(buf, n));
            try { sock.close(); } catch (Throwable ignored) {}
        }
    }

    // ==================== UDP ====================

    private static void handleUdp(Map args, Map out, int timeoutMs) {
        String host = argStr(args, "host", "").trim();
        if (host.length() == 0) {
            fail(out, "invalid_argument", "host is required for udp");
            return;
        }
        int port = parsePortText(argStr(args, "port", ""));
        if (port < 0) {
            fail(out, "invalid_argument", "port is required and must be an integer from 1 to 65535");
            return;
        }
        byte[] payload = probePayload(args, out, true);
        if (payload == null) return;
        boolean expectResponse = argBool(args, "expect_response", true);

        out.put("ok", "1");
        out.put("protocol", "udp");
        out.put("host", host);
        out.put("port", String.valueOf(port));
        out.put("reachable", "0");
        out.put("sent_bytes", "0");
        out.put("response_received", "0");
        out.put("response_bytes", "0");
        out.put("response_hex", "");
        out.put("response_text", "");
        out.put("latency_ms", "0");

        long t0 = System.nanoTime();
        long deadline = t0 + (long) timeoutMs * 1000000L;
        DatagramSocket sock = null;
        InetSocketAddress target;
        try {
            InetAddress addr = InetAddress.getByName(host);
            target = new InetSocketAddress(addr, port);
            sock = new DatagramSocket();
        } catch (Throwable t) {
            out.put("latency_ms", String.valueOf(elapsedMs(t0)));
            out.put("error_code", netErrorCode(t));
            out.put("error_message", describe(t));
            if (sock != null) {
                try { sock.close(); } catch (Throwable ignored) {}
            }
            return;
        }

        try {
            try {
                sock.send(new DatagramPacket(payload, payload.length, target));
            } catch (Throwable st) {
                out.put("latency_ms", String.valueOf(elapsedMs(t0)));
                out.put("error_code", netErrorCode(st));
                out.put("error_message", describe(st));
                return;
            }
            out.put("reachable", "1");
            out.put("sent_bytes", String.valueOf(payload.length));

            if (!expectResponse) {
                out.put("latency_ms", String.valueOf(elapsedMs(t0)));
                return;
            }

            byte[] buf = new byte[MAX_RESPONSE_BYTES];
            int n = 0;
            int rem = remainingMs(deadline);
            if (rem <= 0) {
                out.put("latency_ms", String.valueOf(elapsedMs(t0)));
                out.put("error_code", "response_timeout");
                out.put("error_message", "no UDP response received within " + timeoutMs + " ms");
                return;
            }
            try {
                sock.setSoTimeout(rem);
            } catch (Throwable ignored) {}
            DatagramPacket recv = new DatagramPacket(buf, buf.length);
            try {
                sock.receive(recv);
                n = recv.getLength();
                if (n < 0) n = 0;
                if (n > buf.length) n = buf.length;
                out.put("response_received", "1");
            } catch (SocketTimeoutException ste) {
                out.put("latency_ms", String.valueOf(elapsedMs(t0)));
                out.put("error_code", "response_timeout");
                out.put("error_message", "no UDP response received within " + timeoutMs + " ms");
                return;
            } catch (Throwable rt) {
                out.put("latency_ms", String.valueOf(elapsedMs(t0)));
                out.put("error_code", "receive_failed");
                out.put("error_message", describe(rt));
                return;
            }
            out.put("response_bytes", String.valueOf(n));
            out.put("response_hex", toHex(buf, n));
            out.put("response_text", fromUtf8(buf, n));
            out.put("latency_ms", String.valueOf(elapsedMs(t0)));
        } finally {
            if (sock != null) {
                try { sock.close(); } catch (Throwable ignored) {}
            }
        }
    }

    // ==================== ICMP ====================

    private static void handleIcmp(Map args, Map out, int timeoutMs) {
        String host = argStr(args, "host", "").trim();
        if (host.length() == 0) {
            fail(out, "invalid_argument", "host is required for icmp");
            return;
        }

        String osLow = System.getProperty("os.name", "").toLowerCase(Locale.ENGLISH);
        int seconds = (timeoutMs + 999) / 1000;
        if (seconds < 1) seconds = 1;
        String[] cmd;
        if (osLow.indexOf("windows") >= 0) {
            cmd = new String[]{"ping", "-n", "1", "-w", String.valueOf(timeoutMs), host};
        } else if (osLow.indexOf("mac") >= 0 || osLow.indexOf("darwin") >= 0 || osLow.indexOf("bsd") >= 0) {
            cmd = new String[]{"ping", "-c", "1", "-t", String.valueOf(seconds), host};
        } else {
            cmd = new String[]{"ping", "-c", "1", "-W", String.valueOf(seconds), host};
        }

        out.put("ok", "1");
        out.put("protocol", "icmp");
        out.put("host", host);
        out.put("reachable", "0");
        out.put("method", "system_ping");
        out.put("latency_ms", "0");
        out.put("output", "");

        Process proc = null;
        ByteArrayOutputStream captured = new ByteArrayOutputStream();
        int exit = Integer.MIN_VALUE;
        boolean timedOut = false;
        boolean started = false;
        long t0 = System.nanoTime();

        try {
            try {
                ProcessBuilder pb = new ProcessBuilder(cmd);
                pb.redirectErrorStream(true);
                proc = pb.start();
                started = true;
                try { proc.getOutputStream().close(); } catch (Throwable ignored) {}

                InputStream pin = proc.getInputStream();
                long deadline = System.currentTimeMillis() + timeoutMs;
                while (true) {
                    try { drainAvailable(pin, captured, PING_CAPTURE_BYTES); } catch (Throwable ignored) {}
                    try {
                        exit = proc.exitValue();
                        break;
                    } catch (IllegalThreadStateException running) {}
                    if (System.currentTimeMillis() >= deadline) {
                        timedOut = true;
                        break;
                    }
                    try {
                        Thread.sleep(15L);
                    } catch (InterruptedException ie) {
                        Thread.currentThread().interrupt();
                        timedOut = true;
                        break;
                    }
                }

                if (timedOut) {
                    try { proc.destroy(); } catch (Throwable ignored) {}
                    long until = System.currentTimeMillis() + 400L;
                    while (System.currentTimeMillis() < until) {
                        try { drainAvailable(pin, captured, PING_CAPTURE_BYTES); } catch (Throwable ignored) {}
                        try {
                            exit = proc.exitValue();
                            break;
                        } catch (IllegalThreadStateException running) {}
                        try {
                            Thread.sleep(10L);
                        } catch (InterruptedException ie2) {
                            Thread.currentThread().interrupt();
                            break;
                        }
                    }
                    try { drainAvailable(pin, captured, PING_CAPTURE_BYTES); } catch (Throwable ignored) {}
                } else {
                    drainAfterExit(pin, captured, PING_CAPTURE_BYTES);
                }
            } catch (Throwable t) {
                if (started) {
                    out.put("latency_ms", String.valueOf(elapsedMs(t0)));
                    out.put("error_code", "ping_failed");
                    out.put("error_message", describe(t));
                    return;
                }
            }

            if (!started) {
                handleIcmpFallback(out, host, timeoutMs);
                return;
            }

            byte[] raw = captured.toByteArray();
            String output;
            try {
                output = new String(raw).trim();
            } catch (Throwable ignored) {
                output = new String(raw);
            }
            boolean outputTruncated = false;
            if (output.length() > MAX_PING_OUTPUT_CHARS) {
                output = output.substring(0, MAX_PING_OUTPUT_CHARS);
                outputTruncated = true;
            }
            String lower = output.toLowerCase(Locale.ENGLISH);
            boolean success = !timedOut && pingSucceeded(exit, lower);
            long elapsed = elapsedMs(t0);

            out.put("reachable", success ? "1" : "0");
            out.put("latency_ms", String.valueOf(elapsed));
            out.put("output", output);
            if (outputTruncated) out.put("output_truncated", "1");
            if (!timedOut) out.put("exit_code", String.valueOf(exit));

            if (success) return;

            if (timedOut) {
                out.put("error_code", "timeout");
                out.put("error_message", "ping did not complete within " + timeoutMs + " ms");
            } else if (pingOutputResolveFailure(lower) || hostUnresolvable(host)) {
                out.put("error_code", "resolve_failed");
                out.put("error_message", output.length() > 0 ? cap(output, 400) : "host could not be resolved");
            } else {
                out.put("error_code", "unreachable");
                out.put("error_message", output.length() > 0 ? cap(output, 400) : "ping exit code " + exit);
            }
        } finally {
            cleanupProcess(proc);
        }
    }

    private static void handleIcmpFallback(Map out, String host, int timeoutMs) {
        out.put("method", "inetaddress_isreachable");
        long t0 = System.nanoTime();
        InetAddress addr;
        try {
            addr = InetAddress.getByName(host);
        } catch (Throwable t) {
            out.put("reachable", "0");
            out.put("latency_ms", String.valueOf(elapsedMs(t0)));
            out.put("output", "");
            out.put("error_code", "resolve_failed");
            out.put("error_message", describe(t));
            return;
        }
        boolean reached = false;
        Throwable err = null;
        try {
            reached = addr.isReachable(timeoutMs);
        } catch (Throwable t) {
            err = t;
        }
        long elapsed = elapsedMs(t0);
        out.put("latency_ms", String.valueOf(elapsed));
        out.put("reachable", reached ? "1" : "0");
        if (reached) {
            out.put("output", "");
            return;
        }
        if (err != null) {
            out.put("error_code", "probe_failed");
            out.put("error_message", describe(err));
            out.put("output", cap(describe(err), MAX_PING_OUTPUT_CHARS));
        } else {
            out.put("error_code", "unreachable");
            out.put("error_message", "host did not respond to isReachable within " + timeoutMs + " ms");
            out.put("output", "");
        }
    }

    private static void drainAvailable(InputStream in, ByteArrayOutputStream sink, int capBytes) throws IOException {
        byte[] buf = new byte[1024];
        while (in.available() > 0) {
            int n = in.read(buf);
            if (n < 0) break;
            int room = capBytes - sink.size();
            if (room > 0) sink.write(buf, 0, n < room ? n : room);
        }
    }

    private static void drainAfterExit(InputStream in, ByteArrayOutputStream sink, int capBytes) {
        byte[] buf = new byte[1024];
        long until = System.currentTimeMillis() + 500L;
        int idle = 0;
        while (System.currentTimeMillis() < until && idle < 3) {
            try {
                if (in.available() > 0) {
                    int n = in.read(buf);
                    if (n < 0) break;
                    int room = capBytes - sink.size();
                    if (room > 0) sink.write(buf, 0, n < room ? n : room);
                    idle = 0;
                } else {
                    idle++;
                    try {
                        Thread.sleep(10L);
                    } catch (InterruptedException ie) {
                        Thread.currentThread().interrupt();
                        break;
                    }
                }
            } catch (Throwable t) {
                break;
            }
        }
    }

    private static void cleanupProcess(Process proc) {
        if (proc == null) return;
        try { proc.destroy(); } catch (Throwable ignored) {}
        long until = System.currentTimeMillis() + 250L;
        boolean exited = false;
        while (System.currentTimeMillis() < until) {
            try {
                proc.exitValue();
                exited = true;
                break;
            } catch (IllegalThreadStateException running) {}
            try {
                Thread.sleep(10L);
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
                break;
            }
        }
        if (!exited) {
            try { proc.destroy(); } catch (Throwable ignored) {}
        }
        try { proc.getOutputStream().close(); } catch (Throwable ignored) {}
        try { proc.getInputStream().close(); } catch (Throwable ignored) {}
        try { proc.getErrorStream().close(); } catch (Throwable ignored) {}
    }

    private static boolean pingSucceeded(int exit, String lowerOutput) {
        if (lowerOutput.indexOf("ttl=") >= 0 || lowerOutput.indexOf("bytes from") >= 0) return true;
        if (exit == 0) {
            if (lowerOutput.indexOf("unreachable") >= 0) return false;
            if (lowerOutput.indexOf("100% packet loss") >= 0) return false;
            if (lowerOutput.indexOf("100% loss") >= 0) return false;
            return true;
        }
        return false;
    }

    private static boolean pingOutputResolveFailure(String lowerOutput) {
        return lowerOutput.indexOf("unknown host") >= 0
                || lowerOutput.indexOf("cannot resolve") >= 0
                || lowerOutput.indexOf("name or service not known") >= 0
                || lowerOutput.indexOf("nodename nor servname") >= 0
                || lowerOutput.indexOf("could not find host") >= 0
                || lowerOutput.indexOf("no such host") >= 0
                || lowerOutput.indexOf("temporary failure in name resolution") >= 0
                || lowerOutput.indexOf("unable to resolve") >= 0
                || lowerOutput.indexOf("bad address") >= 0;
    }

    private static boolean hostUnresolvable(String host) {
        try {
            InetAddress.getByName(host);
            return false;
        } catch (UnknownHostException uhe) {
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    // ==================== DNS ====================

    private static void handleDns(Map args, Map out, int timeoutMs) {
        String nameArg = argStr(args, "name", "").trim();
        if (nameArg.length() == 0) nameArg = argStr(args, "query", "").trim();
        String serverArg = argStr(args, "server", "").trim();
        String hostArg = argStr(args, "host", "").trim();

        String qname;
        String server;
        if (nameArg.length() > 0) {
            qname = nameArg;
            server = serverArg.length() > 0 ? serverArg : hostArg;
        } else {
            qname = hostArg;
            server = serverArg;
        }
        if (qname.length() == 0) {
            fail(out, "invalid_argument", "host or name is required for dns");
            return;
        }
        String qtype = argStr(args, "qtype", "A").trim().toUpperCase(Locale.ENGLISH);
        int qtypeNum = dnsQtypeNumber(qtype);
        if (qtypeNum < 0) {
            fail(out, "invalid_argument", "unsupported qtype: " + cap(qtype, 40) + " (A, AAAA, CNAME, MX, TXT, NS, PTR)");
            return;
        }
        if (server.length() == 0) {
            handleDnsSystem(out, qname, qtype, timeoutMs);
            return;
        }
        int port = 53;
        String portText = argStr(args, "port", "").trim();
        if (portText.length() > 0) {
            port = parsePortText(portText);
            if (port < 0) {
                fail(out, "invalid_argument", "port must be an integer from 1 to 65535");
                return;
            }
        }
        handleDnsUdp(out, qname, qtype, qtypeNum, server, port, timeoutMs);
    }

    private static void handleDnsSystem(Map out, String qname, String qtype, int timeoutMs) {
        out.put("ok", "1");
        out.put("protocol", "dns");
        out.put("method", "system_resolver");
        out.put("name", qname);
        out.put("qtype", qtype);
        out.put("reachable", "0");
        out.put("addresses", "");
        out.put("address_count", "0");
        out.put("latency_ms", "0");

        long t0 = System.nanoTime();
        try {
            InetAddress[] addrs = InetAddress.getAllByName(qname);
            StringBuilder sb = new StringBuilder();
            int count = 0;
            if (addrs != null) {
                int i;
                for (i = 0; i < addrs.length && count < MAX_SYSTEM_ADDRESSES; i++) {
                    if (addrs[i] == null) continue;
                    String a = addrs[i].getHostAddress();
                    if (a == null || a.length() == 0) continue;
                    a = cap(a, 200);
                    if (sb.length() > 0) sb.append('\n');
                    sb.append(a);
                    count++;
                }
            }
            out.put("address_count", String.valueOf(count));
            out.put("addresses", sb.toString());
            out.put("latency_ms", String.valueOf(elapsedMs(t0)));
            if (count > 0) {
                out.put("reachable", "1");
            } else {
                out.put("reachable", "0");
                out.put("error_code", "resolve_failed");
                out.put("error_message", "resolver returned no addresses for " + cap(qname, 200));
            }
        } catch (Throwable t) {
            out.put("latency_ms", String.valueOf(elapsedMs(t0)));
            out.put("reachable", "0");
            out.put("addresses", "");
            out.put("address_count", "0");
            out.put("error_code", "resolve_failed");
            out.put("error_message", describe(t));
        }
    }

    private static void handleDnsUdp(Map out, String qname, String qtype, int qtypeNum,
                                     String server, int port, int timeoutMs) {
        byte[] qnameWire = encodeDnsQname(qname);
        if (qnameWire == null) {
            fail(out, "invalid_argument", "invalid DNS name: " + cap(qname, 120));
            return;
        }

        out.put("ok", "1");
        out.put("protocol", "dns");
        out.put("method", "dns_udp");
        out.put("server", server);
        out.put("port", String.valueOf(port));
        out.put("name", qname);
        out.put("qtype", qtype);
        out.put("reachable", "0");
        out.put("rcode", "");
        out.put("rcode_name", "");
        out.put("answer_count", "0");
        out.put("ns_count", "0");
        out.put("ar_count", "0");
        out.put("answers", "");
        out.put("response_bytes", "0");
        out.put("response_hex", "");
        out.put("latency_ms", "0");

        long resolveStart = System.nanoTime();
        InetAddress serverAddr;
        String lookupServer = server;
        if (lookupServer.length() >= 2 && lookupServer.charAt(0) == '[' && lookupServer.charAt(lookupServer.length() - 1) == ']') {
            lookupServer = lookupServer.substring(1, lookupServer.length() - 1);
        }
        try {
            serverAddr = InetAddress.getByName(lookupServer);
        } catch (Throwable t) {
            out.put("latency_ms", String.valueOf(elapsedMs(resolveStart)));
            out.put("error_code", "resolve_failed");
            out.put("error_message", describe(t));
            return;
        }

        int id = nextDnsId();
        int qlen = 12 + qnameWire.length + 4;
        byte[] query = new byte[qlen];
        query[0] = (byte) ((id >>> 8) & 0xff);
        query[1] = (byte) (id & 0xff);
        query[2] = 0x01; // flags: RD=1, standard query
        query[3] = 0x00;
        query[4] = 0x00;
        query[5] = 0x01; // QDCOUNT=1
        System.arraycopy(qnameWire, 0, query, 12, qnameWire.length);
        int qo = 12 + qnameWire.length;
        query[qo] = (byte) ((qtypeNum >>> 8) & 0xff);
        query[qo + 1] = (byte) (qtypeNum & 0xff);
        query[qo + 2] = 0x00;
        query[qo + 3] = 0x01; // QCLASS=IN

        DatagramSocket sock = null;
        try {
            try {
                sock = new DatagramSocket();
            } catch (Throwable t) {
                out.put("error_code", "socket_error");
                out.put("error_message", describe(t));
                return;
            }

            long t0 = System.nanoTime();
            long deadline = t0 + (long) timeoutMs * 1000000L;
            try {
                sock.send(new DatagramPacket(query, query.length, serverAddr, port));
            } catch (Throwable t) {
                out.put("latency_ms", String.valueOf(elapsedMs(t0)));
                out.put("error_code", netErrorCode(t));
                out.put("error_message", describe(t));
                return;
            }

            byte[] buf = new byte[MAX_RESPONSE_BYTES];
            boolean got = false;
            int receivedLength = -1;
            int mismatchCount = 0;
            String protocolError = null;
            Throwable recvError = null;

            while (true) {
                int rem = remainingMs(deadline);
                if (rem <= 0) break;
                try {
                    sock.setSoTimeout(rem);
                } catch (Throwable ignored) {}
                DatagramPacket rp = new DatagramPacket(buf, buf.length);
                try {
                    sock.receive(rp);
                } catch (SocketTimeoutException ste) {
                    break;
                } catch (Throwable rt) {
                    recvError = rt;
                    break;
                }
                int len = rp.getLength();
                if (len < 0) len = 0;
                if (len > buf.length) len = buf.length;
                receivedLength = len;
                if (len < 12) {
                    protocolError = "invalid_response";
                    break;
                }
                int rid = ((buf[0] & 0xff) << 8) | (buf[1] & 0xff);
                if (rid != id) {
                    mismatchCount++;
                    if (mismatchCount >= 8) {
                        protocolError = "id_mismatch";
                        break;
                    }
                    continue;
                }
                got = true;
                break;
            }

            out.put("latency_ms", String.valueOf(elapsedMs(t0)));

            if (got) {
                out.put("reachable", "1");
                out.put("response_bytes", String.valueOf(receivedLength));
                out.put("response_hex", toHex(buf, Math.min(receivedLength, MAX_DNS_RESPONSE_HEX_BYTES)));
                if (!parseDnsResponse(buf, receivedLength, qtypeNum, out)) {
                    out.put("error_code", "invalid_response");
                    out.put("error_message", "DNS response could not be parsed");
                }
                return;
            }

            if (protocolError == null && mismatchCount > 0) protocolError = "id_mismatch";
            if (protocolError != null) {
                out.put("reachable", "1");
                int shown = receivedLength < 0 ? 0 : receivedLength;
                out.put("response_bytes", String.valueOf(shown));
                out.put("response_hex", shown > 0 ? toHex(buf, Math.min(shown, MAX_DNS_RESPONSE_HEX_BYTES)) : "");
                out.put("error_code", protocolError);
                if ("id_mismatch".equals(protocolError)) {
                    out.put("error_message", "DNS response transaction ID did not match the query");
                } else {
                    out.put("error_message", "DNS response was too short or malformed");
                }
                return;
            }

            if (recvError != null) {
                out.put("error_code", netErrorCode(recvError));
                out.put("error_message", describe(recvError));
                return;
            }

            out.put("error_code", "timeout");
            out.put("error_message", "no DNS response from " + cap(server, 200) + ":" + port + " within " + timeoutMs + " ms");
        } finally {
            if (sock != null) {
                try { sock.close(); } catch (Throwable ignored) {}
            }
        }
    }

    private static int nextDnsId() {
        synchronized (DNS_RANDOM) {
            return DNS_RANDOM.nextInt(65536);
        }
    }

    private static int dnsQtypeNumber(String qtype) {
        if ("A".equals(qtype)) return 1;
        if ("NS".equals(qtype)) return 2;
        if ("CNAME".equals(qtype)) return 5;
        if ("PTR".equals(qtype)) return 12;
        if ("MX".equals(qtype)) return 15;
        if ("TXT".equals(qtype)) return 16;
        if ("AAAA".equals(qtype)) return 28;
        return -1;
    }

    private static byte[] encodeDnsQname(String name) {
        String n = name;
        if (n.endsWith(".")) n = n.substring(0, n.length() - 1);
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        if (n.length() == 0) {
            bos.write(0);
            return bos.toByteArray();
        }
        int start = 0;
        while (true) {
            int dot = n.indexOf('.', start);
            String label = dot < 0 ? n.substring(start) : n.substring(start, dot);
            if (label.length() == 0) return null;
            byte[] lb = utf8(label);
            if (lb.length == 0 || lb.length > 63) return null;
            bos.write(lb.length);
            bos.write(lb, 0, lb.length);
            if (dot < 0) break;
            start = dot + 1;
        }
        bos.write(0);
        if (bos.size() > 255) return null;
        return bos.toByteArray();
    }

    private static int u16(byte[] b, int o) {
        return ((b[o] & 0xff) << 8) | (b[o + 1] & 0xff);
    }

    /**
     * Parses a possibly compressed DNS name starting at offset. nextOut[0] receives the
     * offset just after the name in the original stream; outName receives the dotted name.
     */
    private static boolean parseDnsName(byte[] msg, int offset, int limit, int[] nextOut, StringBuffer outName) {
        int pos = offset;
        int next = -1;
        int jumps = 0;
        int steps = 0;
        while (true) {
            if (++steps > 512) return false;
            if (pos < 0 || pos >= limit) return false;
            int len = msg[pos] & 0xff;
            if (len == 0) {
                pos++;
                if (next < 0) next = pos;
                nextOut[0] = next;
                return true;
            }
            if ((len & 0xc0) == 0xc0) {
                if (pos + 1 >= limit) return false;
                int ptr = ((len & 0x3f) << 8) | (msg[pos + 1] & 0xff);
                if (next < 0) next = pos + 2;
                jumps++;
                if (jumps > 64 || ptr < 0 || ptr >= limit) return false;
                pos = ptr;
                continue;
            }
            if ((len & 0xc0) != 0) return false;
            if (pos + 1 + len > limit) return false;
            if (outName != null) {
                if (outName.length() > 0) outName.append('.');
                outName.append(fromUtf8(msg, pos + 1, len));
            }
            pos += 1 + len;
        }
    }

    private static boolean parseDnsResponse(byte[] msg, int len, int qtypeNum, Map out) {
        if (len < 12) return false;
        int flags = u16(msg, 2);
        int rcode = flags & 15;
        int qdcount = u16(msg, 4);
        int ancount = u16(msg, 6);
        int nscount = u16(msg, 8);
        int arcount = u16(msg, 10);

        out.put("rcode", String.valueOf(rcode));
        out.put("rcode_name", rcodeName(rcode));
        out.put("answer_count", String.valueOf(ancount));
        out.put("ns_count", String.valueOf(nscount));
        out.put("ar_count", String.valueOf(arcount));
        if ((flags & 0x0200) != 0) out.put("truncated", "1");

        int pos = 12;
        int i;
        for (i = 0; i < qdcount; i++) {
            int[] nx = new int[1];
            StringBuffer nm = new StringBuffer();
            if (!parseDnsName(msg, pos, len, nx, nm)) return false;
            pos = nx[0];
            if (pos + 4 > len) return false;
            pos += 4;
        }

        StringBuilder answers = new StringBuilder();
        int collected = 0;
        for (i = 0; i < ancount; i++) {
            int[] nx = new int[1];
            StringBuffer owner = new StringBuffer();
            if (!parseDnsName(msg, pos, len, nx, owner)) break;
            pos = nx[0];
            if (pos + 10 > len) break;
            int rtype = u16(msg, pos);
            int rclass = u16(msg, pos + 2);
            int rdlen = u16(msg, pos + 8);
            int rdstart = pos + 10;
            if (rdstart + rdlen > len) break;
            if (rclass == 1 && collected < MAX_DNS_ANSWERS) {
                String value = dnsRdataString(msg, rdstart, rdlen, rtype, len);
                if (value != null && value.length() > 0) {
                    if (answers.length() > 0) answers.append('\n');
                    answers.append(cap(value, 1024));
                    collected++;
                }
            }
            pos = rdstart + rdlen;
        }

        out.put("answers", answers.toString());
        out.put("answer_items", String.valueOf(collected));
        return true;
    }

    private static String dnsRdataString(byte[] msg, int rdstart, int rdlen, int rtype, int msgLen) {
        if (rtype == 1) {
            if (rdlen != 4) return null;
            return (msg[rdstart] & 0xff) + "." + (msg[rdstart + 1] & 0xff) + "."
                    + (msg[rdstart + 2] & 0xff) + "." + (msg[rdstart + 3] & 0xff);
        }
        if (rtype == 28) {
            if (rdlen != 16) return null;
            byte[] a = new byte[16];
            System.arraycopy(msg, rdstart, a, 0, 16);
            return formatIpv6(a);
        }
        if (rtype == 2 || rtype == 5 || rtype == 12) {
            int[] nx = new int[1];
            StringBuffer nm = new StringBuffer();
            if (!parseDnsName(msg, rdstart, msgLen, nx, nm)) return null;
            if (nx[0] > rdstart + rdlen) return null;
            return nm.toString();
        }
        if (rtype == 15) {
            if (rdlen < 3) return null;
            int pref = u16(msg, rdstart);
            int[] nx = new int[1];
            StringBuffer nm = new StringBuffer();
            if (!parseDnsName(msg, rdstart + 2, msgLen, nx, nm)) return null;
            if (nx[0] > rdstart + rdlen) return null;
            return pref + " " + nm.toString();
        }
        if (rtype == 16) {
            StringBuilder txt = new StringBuilder();
            int i = 0;
            while (i < rdlen) {
                int l = msg[rdstart + i] & 0xff;
                i++;
                if (i + l > rdlen) break;
                txt.append(fromUtf8(msg, rdstart + i, l));
                i += l;
            }
            return txt.toString();
        }
        return null;
    }

    private static String formatIpv6(byte[] addr) {
        try {
            return InetAddress.getByAddress(addr).getHostAddress();
        } catch (Throwable t) {
            return toHex(addr, addr.length);
        }
    }

    private static String rcodeName(int rcode) {
        switch (rcode) {
            case 0: return "NOERROR";
            case 1: return "FORMERR";
            case 2: return "SERVFAIL";
            case 3: return "NXDOMAIN";
            case 4: return "NOTIMP";
            case 5: return "REFUSED";
            case 6: return "YXDOMAIN";
            case 7: return "YXRRSET";
            case 8: return "NXRRSET";
            case 9: return "NOTAUTH";
            case 10: return "NOTZONE";
            default: return "RCODE_" + rcode;
        }
    }
}
