import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.nio.channels.SelectionKey;
import java.nio.channels.Selector;
import java.nio.channels.SocketChannel;
import java.nio.charset.StandardCharsets;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.Map;

@SuppressWarnings({"rawtypes", "unchecked"})
public final class PortScanPlugin_j11 {

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if ("exec".equals(action) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runScan((Map) ctx[1], (Map) ctx[2], !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private static void runScan(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String ip = argStr(args, "ip", "").strip();
        if (ip.isEmpty()) {
            setErr(out, nativeTypes, "invalid_ip", "ip is required");
            return;
        }
        int[] ports = parsePorts(args);
        if (ports == null || ports.length == 0) {
            setErr(out, nativeTypes, "invalid_ports", "ports list is required");
            return;
        }
        if (ports.length > 1024) {
            setErr(out, nativeTypes, "invalid_ports", "too many ports");
            return;
        }

        int timeoutMs = clamp(argInt(args, "t", 800), 100, 5000);
        int conc = clamp(argInt(args, "c", 64), 1, 128);
        if (conc > ports.length) conc = ports.length;
        long hardDeadline = t0 + clamp(argInt(args, "d", 15000), 500, 25000);

        InetAddress addr;
        try {
            addr = InetAddress.getByName(ip);
        } catch (Throwable t) {
            setErr(out, nativeTypes, "resolve_failed", String.valueOf(t.getMessage()));
            return;
        }

        int[] open = new int[ports.length];
        int openCount = 0, checked = 0, nextIdx = 0;
        long nextWait = 50L;
        try (Selector selector = Selector.open()) {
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
                        if (ch.connect(new InetSocketAddress(addr, port))) {
                            open[openCount++] = port;
                            checked++;
                            ch.close();
                        } else {
                            long exp = now + timeoutMs;
                            if (exp > hardDeadline) exp = hardDeadline;
                            if (exp - now < nextWait) nextWait = exp - now;
                            ch.register(selector, SelectionKey.OP_CONNECT, new long[]{port, exp});
                        }
                    } catch (Throwable ignored) {
                        checked++;
                        closeCh(ch);
                    }
                }

                if (selector.keys().isEmpty()) break;
                long waitMs = hardDeadline - System.currentTimeMillis();
                if (waitMs <= 0L) break;
                if (nextWait < waitMs) waitMs = nextWait;
                if (waitMs > 50L) waitMs = 50L;
                if (waitMs > 0L) selector.select(waitMs);
                else selector.selectNow();

                for (Iterator it = selector.selectedKeys().iterator(); it.hasNext();) {
                    SelectionKey k = (SelectionKey) it.next();
                    it.remove();
                    if (!k.isValid()) continue;
                    SocketChannel ch = (SocketChannel) k.channel();
                    try {
                        if (ch.finishConnect()) open[openCount++] = (int) ((long[]) k.attachment())[0];
                    } catch (Throwable ignored) {
                    } finally {
                        checked++;
                        k.cancel();
                        closeCh(ch);
                    }
                }

                now = System.currentTimeMillis();
                nextWait = 50L;
                for (Iterator it = selector.keys().iterator(); it.hasNext();) {
                    SelectionKey k = (SelectionKey) it.next();
                    if (k.isValid()) {
                        long rem = ((long[]) k.attachment())[1] - now;
                        if (rem <= 0L) {
                            checked++;
                            k.cancel();
                            closeCh((SocketChannel) k.channel());
                        } else if (rem < nextWait) {
                            nextWait = rem;
                        }
                    }
                }
            }
            for (Iterator it = selector.keys().iterator(); it.hasNext();) {
                closeCh((SocketChannel) ((SelectionKey) it.next()).channel());
            }
        } catch (Throwable t) {
            setErr(out, nativeTypes, "scan_failed", String.valueOf(t));
            return;
        }

        byte[] packed = new byte[openCount * 2];
        for (int i = 0; i < openCount; i++) {
            int p = open[i];
            packed[i * 2] = (byte) (p >>> 8);
            packed[i * 2 + 1] = (byte) p;
        }
        putStr(out, nativeTypes, "ok", "1");
        out.put("o", packed);
        putStr(out, nativeTypes, "n", String.valueOf((long) checked));
        putStr(out, nativeTypes, "ms", String.valueOf(System.currentTimeMillis() - t0));
        putStr(out, nativeTypes, "b", "nio");
    }

    private static int[] parsePorts(Map args) {
        int[] tmp = null;
        int n = 0;
        Object raw = args.get("p");
        if (raw instanceof byte[]) {
            byte[] b = (byte[]) raw;
            if (b.length >= 2 && (b.length & 1) == 0) {
                int count = b.length >>> 1;
                tmp = new int[count];
                for (int i = 0; i < count; i++) {
                    int p = ((b[i * 2] & 0xff) << 8) | (b[i * 2 + 1] & 0xff);
                    if (p >= 1 && p <= 65535) tmp[n++] = p;
                }
            }
        }
        if (tmp == null) {
            String csv = argStr(args, "ports", "").strip();
            if (csv.isEmpty()) return null;
            String[] parts = csv.split("[,\\s]+");
            tmp = new int[parts.length];
            for (int i = 0; i < parts.length; i++) {
                try {
                    int p = Integer.parseInt(parts[i]);
                    if (p >= 1 && p <= 65535) tmp[n++] = p;
                } catch (Throwable ignored) {}
            }
        }
        if (n == tmp.length) return tmp;
        int[] out = new int[n];
        System.arraycopy(tmp, 0, out, 0, n);
        return out;
    }

    private static void closeCh(SocketChannel c) {
        if (c != null) {
            try { c.close(); } catch (Throwable ignored) {}
        }
    }

    private static int clamp(int v, int lo, int hi) {
        if (v < lo) return lo;
        if (v > hi) return hi;
        return v;
    }

    private static String argStr(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            if (b.length == 0) return def;
            return new String(b, StandardCharsets.UTF_8);
        }
        String s = String.valueOf(v);
        if (s.isEmpty()) return def;
        return s;
    }

    private static int argInt(Map args, String key, int def) {
        String s = argStr(args, key, "").strip();
        if (s.isEmpty()) return def;
        try { return Integer.parseInt(s); } catch (Throwable ignored) { return def; }
    }

    private static void putStr(Map out, boolean nativeTypes, String key, String val) {
        Object v = val;
        if (!nativeTypes) v = val.getBytes(StandardCharsets.UTF_8);
        out.put(key, v);
    }

    private static void setErr(Map out, boolean nativeTypes, String code, String msg) {
        if (msg == null) msg = code;
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "error_code", code);
        putStr(out, nativeTypes, "error_message", msg);
    }
}
