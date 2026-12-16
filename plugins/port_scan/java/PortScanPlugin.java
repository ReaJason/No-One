import java.io.IOException;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.nio.channels.SelectionKey;
import java.nio.channels.Selector;
import java.nio.channels.SocketChannel;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.Map;

/**
 * NoOne Official Risk Port Scan Plugin (net.port_scan v1.0.0) for Java 5+ (bytecode 49.0).
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO lambdas.
 * Uses non-blocking NIO Selector + SocketChannel for zero-thread high-concurrency TCP probing.
 */
public final class PortScanPlugin {

    private static final int DEF_TIMEOUT_MS = 800;
    private static final int MAX_TIMEOUT_MS = 5000;
    private static final int DEF_CONCURRENCY = 64;
    private static final int MAX_CONCURRENCY = 128;
    private static final int DEF_DEADLINE_MS = 15000;
    private static final int MAX_DEADLINE_MS = 25000;
    private static final int MAX_PORTS = 1024;

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            Map in = (Map) ctx[1];
            Map out = (Map) ctx[2];
            runScan(in, out, !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private static void runScan(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String ip = argStr(args, "ip", "").trim();
        if (ip.length() == 0) {
            setErr(out, nativeTypes, "invalid_ip", "ip is required");
            return;
        }
        int[] ports = parsePorts(args);
        if (ports == null || ports.length == 0) {
            setErr(out, nativeTypes, "invalid_ports", "ports list is required");
            return;
        }
        if (ports.length > MAX_PORTS) {
            setErr(out, nativeTypes, "invalid_ports", "too many ports");
            return;
        }

        int timeoutMs = clamp(argInt(args, "t", DEF_TIMEOUT_MS), 100, MAX_TIMEOUT_MS);
        int conc = clamp(argInt(args, "c", DEF_CONCURRENCY), 1, MAX_CONCURRENCY);
        int deadlineMs = clamp(argInt(args, "d", DEF_DEADLINE_MS), 500, MAX_DEADLINE_MS);
        if (conc > ports.length) conc = ports.length;

        InetAddress addr;
        try {
            addr = InetAddress.getByName(ip);
        } catch (Throwable t) {
            setErr(out, nativeTypes, "resolve_failed", String.valueOf(t.getMessage()));
            return;
        }

        int[] open = new int[ports.length];
        int openCount = 0;
        int checked = 0;
        long hardDeadline = t0 + deadlineMs;
        Selector selector = null;

        try {
            selector = Selector.open();
            int nextIdx = 0;
            while (nextIdx < ports.length || !selector.keys().isEmpty()) {
                long now = System.currentTimeMillis();
                if (now >= hardDeadline) break;

                while (nextIdx < ports.length && selector.keys().size() < conc) {
                    now = System.currentTimeMillis();
                    if (now >= hardDeadline) break;
                    int port = ports[nextIdx++];
                    SocketChannel ch = null;
                    try {
                        ch = SocketChannel.open();
                        ch.configureBlocking(false);
                        InetSocketAddress ep = new InetSocketAddress(addr, port);
                        if (ch.connect(ep)) {
                            open[openCount++] = port;
                            checked++;
                            closeQuietly(ch);
                        } else {
                            long exp = now + timeoutMs;
                            if (exp > hardDeadline) exp = hardDeadline;
                            ch.register(selector, SelectionKey.OP_CONNECT, new long[]{port, exp});
                        }
                    } catch (Throwable ignored) {
                        checked++;
                        closeQuietly(ch);
                    }
                }

                if (selector.keys().isEmpty()) break;

                now = System.currentTimeMillis();
                long waitMs = hardDeadline - now;
                if (waitMs <= 0) break;
                for (Iterator it = selector.keys().iterator(); it.hasNext();) {
                    SelectionKey k = (SelectionKey) it.next();
                    if (!k.isValid()) continue;
                    long rem = ((long[]) k.attachment())[1] - now;
                    if (rem < waitMs) waitMs = rem;
                }
                if (waitMs > 50L) waitMs = 50L;
                if (waitMs > 0L) {
                    selector.select(waitMs);
                } else {
                    selector.selectNow();
                }

                Iterator selIt = selector.selectedKeys().iterator();
                while (selIt.hasNext()) {
                    SelectionKey k = (SelectionKey) selIt.next();
                    selIt.remove();
                    if (!k.isValid()) continue;
                    long[] meta = (long[]) k.attachment();
                    SocketChannel ch = (SocketChannel) k.channel();
                    try {
                        if (ch.finishConnect()) {
                            open[openCount++] = (int) meta[0];
                        }
                    } catch (Throwable ignored) {
                    } finally {
                        checked++;
                        k.cancel();
                        closeQuietly(ch);
                    }
                }

                now = System.currentTimeMillis();
                for (Iterator it = selector.keys().iterator(); it.hasNext();) {
                    SelectionKey k = (SelectionKey) it.next();
                    if (!k.isValid()) continue;
                    long[] meta = (long[]) k.attachment();
                    if (now >= meta[1]) {
                        checked++;
                        k.cancel();
                        closeQuietly(k.channel());
                    }
                }
            }
        } catch (Throwable t) {
            setErr(out, nativeTypes, "scan_failed", t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage()));
            return;
        } finally {
            if (selector != null) {
                try {
                    for (Iterator it = selector.keys().iterator(); it.hasNext();) {
                        SelectionKey k = (SelectionKey) it.next();
                        closeQuietly(k.channel());
                    }
                } catch (Throwable ignored) {}
                try { selector.close(); } catch (Throwable ignored) {}
            }
        }

        byte[] packed = new byte[openCount * 2];
        for (int i = 0; i < openCount; i++) {
            int p = open[i];
            packed[i * 2] = (byte) ((p >>> 8) & 0xff);
            packed[i * 2 + 1] = (byte) (p & 0xff);
        }
        putStr(out, nativeTypes, "ok", "1");
        out.put("o", packed);
        putStr(out, nativeTypes, "n", String.valueOf(checked));
        putStr(out, nativeTypes, "ms", String.valueOf(System.currentTimeMillis() - t0));
        putStr(out, nativeTypes, "b", "nio");
    }

    private static int[] parsePorts(Map args) {
        Object raw = args.get("p");
        if (raw instanceof byte[]) {
            byte[] b = (byte[]) raw;
            if (b.length >= 2 && (b.length & 1) == 0) {
                int count = b.length / 2;
                int[] out = new int[count];
                int n = 0;
                for (int i = 0; i < count; i++) {
                    int p = ((b[i * 2] & 0xff) << 8) | (b[i * 2 + 1] & 0xff);
                    if (p >= 1 && p <= 65535) out[n++] = p;
                }
                if (n == count) return out;
                int[] trimmed = new int[n];
                System.arraycopy(out, 0, trimmed, 0, n);
                return trimmed;
            }
        }
        String csv = argStr(args, "ports", "").trim();
        if (csv.length() == 0) return null;
        String[] parts = csv.split("[,\\s]+");
        int[] tmp = new int[parts.length];
        int n = 0;
        for (int i = 0; i < parts.length; i++) {
            String s = parts[i].trim();
            if (s.length() == 0) continue;
            try {
                int p = Integer.parseInt(s);
                if (p >= 1 && p <= 65535) tmp[n++] = p;
            } catch (Throwable ignored) {}
        }
        int[] out = new int[n];
        System.arraycopy(tmp, 0, out, 0, n);
        return out;
    }

    private static void closeQuietly(Object ch) {
        if (ch instanceof SocketChannel) {
            try { ((SocketChannel) ch).close(); } catch (IOException ignored) {}
        }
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
