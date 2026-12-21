import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.PortUnreachableException;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.nio.channels.SelectionKey;
import java.nio.channels.Selector;
import java.nio.channels.SocketChannel;
import java.util.Arrays;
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

        boolean enhanced = "1".equals(argStr(args, "gb", "")) || "1".equals(argStr(args, "fp", "")) || "1".equals(argStr(args, "ud", ""));
        if (!enhanced) return;
        runEnhancement(args, out, nativeTypes, ip, addr, open, openCount);
    }

    private static void runEnhancement(Map args, Map out, boolean nativeTypes, String ip, InetAddress addr, int[] openRaw, int openCount) {
        boolean grabBanners = "1".equals(argStr(args, "gb", ""));
        boolean fingerprint = "1".equals(argStr(args, "fp", ""));
        boolean udpEnabled = "1".equals(argStr(args, "ud", ""));
        int bannerTimeout = clamp(argInt(args, "bt", 1200), 100, 5000);
        int bannerMaxBytes = clamp(argInt(args, "bb", 2048), 64, 8192);
        int udpTimeout = clamp(argInt(args, "ut", 1500), 100, 10000);
        int udpMaxBytes = clamp(argInt(args, "um", 4096), 64, 65536);
        int budgetMs = clamp(argInt(args, "eh", 6000), 300, 15000);
        long deadline = System.currentTimeMillis() + budgetMs;

        int[] openPorts = new int[openCount];
        System.arraycopy(openRaw, 0, openPorts, 0, openCount);
        Arrays.sort(openPorts);
        int uniqueCount = 0;
        for (int i = 0; i < openCount; i++) {
            if (i == 0 || openPorts[i] != openPorts[uniqueCount - 1]) openPorts[uniqueCount++] = openPorts[i];
        }

        int[] udpPorts = parsePackedArgs(args.get("up"));
        byte[] udpPayload = new byte[0];
        if (udpEnabled) {
            String uh = argStr(args, "uh", "");
            try { udpPayload = hexDecode(uh); } catch (Throwable ignored) {
                setErr(out, nativeTypes, "invalid_udp_payload", "udp payload hex is invalid");
                return;
            }
        }

        StringBuilder bn = new StringBuilder();
        StringBuilder fps = new StringBuilder();
        StringBuilder ur = new StringBuilder();
        byte[][] rawByPort = new byte[uniqueCount][];
        String[] bannerByPort = new String[uniqueCount];
        boolean[] captured = new boolean[uniqueCount];

        if (grabBanners || fingerprint) {
            for (int i = 0; i < uniqueCount; i++) {
                long rem = deadline - System.currentTimeMillis();
                if (rem < 20L) {
                    if (grabBanners) {
                        if (bn.length() > 0) bn.append(',');
                        bn.append("{\"port\":").append(openPorts[i]).append(",\"banner\":\"\",\"bytes_read\":0,\"duration_ms\":0,\"error_code\":\"budget_exhausted\",\"error_message\":\"enhanced scan budget exhausted before banner capture\"}");
                    }
                    continue;
                }
                int to = (int) Math.max(50L, Math.min((long) bannerTimeout, rem));
                Object[] cap = captureBanner(addr, openPorts[i], to, bannerMaxBytes);
                byte[] raw = (byte[]) cap[0];
                int bytes = ((Integer) cap[1]).intValue();
                long dur = ((Long) cap[2]).longValue();
                String ec = (String) cap[3];
                String em = (String) cap[4];
                String bannerText = (String) cap[5];
                rawByPort[i] = raw;
                bannerByPort[i] = bannerText;
                captured[i] = true;
                if (grabBanners) {
                    if (bn.length() > 0) bn.append(',');
                    bn.append("{\"port\":").append(openPorts[i]);
                    bn.append(",\"banner\":"); appendJsonString(bn, bannerText);
                    if (raw.length > 0) {
                        bn.append(",\"raw_hex\":");
                        appendJsonString(bn, hex(raw));
                    }
                    bn.append(",\"bytes_read\":").append(bytes);
                    bn.append(",\"duration_ms\":").append(dur);
                    if (ec.length() > 0) {
                        bn.append(",\"error_code\":"); appendJsonString(bn, ec);
                        bn.append(",\"error_message\":"); appendJsonString(bn, em);
                    }
                    bn.append('}');
                }
            }
        }
        if (fingerprint) {
            for (int i = 0; i < uniqueCount; i++) {
                byte[] raw = captured[i] && rawByPort[i] != null ? rawByPort[i] : new byte[0];
                String banner = captured[i] && bannerByPort[i] != null ? bannerByPort[i] : "";
                String[] info = analyzeFingerprint(openPorts[i], raw, banner);
                if (fps.length() > 0) fps.append(',');
                fps.append("{\"port\":").append(openPorts[i]);
                fps.append(",\"service\":"); appendJsonString(fps, info[0]);
                if (info[1].length() > 0) { fps.append(",\"product\":"); appendJsonString(fps, info[1]); }
                if (info[2].length() > 0) { fps.append(",\"version\":"); appendJsonString(fps, info[2]); }
                fps.append(",\"confidence\":"); appendJsonString(fps, info[3]);
                fps.append(",\"evidence\":[");
                String[] evs = splitEvidence(info[4]);
                for (int e = 0; e < evs.length; e++) {
                    if (e > 0) fps.append(',');
                    appendJsonString(fps, evs[e]);
                }
                fps.append("]}");
            }
        }
        int[] responded = new int[udpPorts.length];
        int respondedCount = 0;
        if (udpEnabled && udpPorts.length > 0) {
            for (int i = 0; i < udpPorts.length; i++) {
                int port = udpPorts[i];
                long rem = deadline - System.currentTimeMillis();
                if (ur.length() > 0) ur.append(',');
                if (rem < 20L) {
                    ur.append("{\"host\":"); appendJsonString(ur, ip);
                    ur.append(",\"port\":").append(port).append(",\"status\":\"error\",\"sent_hex\":");
                    appendJsonString(ur, hex(udpPayload));
                    ur.append(",\"sent_bytes\":").append(udpPayload.length).append(",\"response_bytes\":0,\"service\":");
                    appendJsonString(ur, udpService(port));
                    ur.append(",\"duration_ms\":0,\"error_code\":\"budget_exhausted\",\"error_message\":\"enhanced scan budget exhausted before UDP probe\"}");
                    continue;
                }
                int to = (int) Math.max(50L, Math.min((long) udpTimeout, rem));
                long ust = System.currentTimeMillis();
                Object[] u = udpExchange(addr, port, udpPayload, to);
                long udur = System.currentTimeMillis() - ust;
                String status = (String) u[0];
                byte[] data = (byte[]) u[1];
                String source = (String) u[2];
                String uec = (String) u[3];
                String uem = (String) u[4];
                if (status.equals("responded") && data.length > udpMaxBytes) {
                    byte[] trimmed = new byte[udpMaxBytes];
                    System.arraycopy(data, 0, trimmed, 0, udpMaxBytes);
                    data = trimmed;
                }
                ur.append("{\"host\":"); appendJsonString(ur, ip);
                ur.append(",\"port\":").append(port);
                ur.append(",\"status\":"); appendJsonString(ur, status);
                ur.append(",\"sent_hex\":"); appendJsonString(ur, hex(udpPayload));
                ur.append(",\"sent_bytes\":").append(udpPayload.length);
                if (status.equals("responded")) {
                    responded[respondedCount++] = port;
                    ur.append(",\"response_hex\":"); appendJsonString(ur, hex(data));
                    ur.append(",\"response_base64\":"); appendJsonString(ur, base64(data));
                    ur.append(",\"response_text\":"); appendJsonString(ur, safeText(data));
                    ur.append(",\"response_bytes\":").append(data.length);
                    if (source.length() > 0) { ur.append(",\"source\":"); appendJsonString(ur, source); }
                } else if (status.equals("no_response")) {
                    ur.append(",\"response_bytes\":0,\"error_code\":\"timeout\",\"error_message\":\"no UDP response received before timeout\"");
                } else {
                    ur.append(",\"response_bytes\":0,\"error_code\":"); appendJsonString(ur, uec.length() > 0 ? uec : "udp_error");
                    ur.append(",\"error_message\":"); appendJsonString(ur, uem);
                }
                ur.append(",\"service\":"); appendJsonString(ur, udpService(port));
                ur.append(",\"duration_ms\":").append(udur).append('}');
            }
        }
        putStr(out, nativeTypes, "bn", "[" + bn.toString() + "]");
        putStr(out, nativeTypes, "fp", "[" + fps.toString() + "]");
        putStr(out, nativeTypes, "ur", "[" + ur.toString() + "]");
        byte[] uPacked = new byte[respondedCount * 2];
        for (int i = 0; i < respondedCount; i++) {
            uPacked[i * 2] = (byte) ((responded[i] >>> 8) & 0xff);
            uPacked[i * 2 + 1] = (byte) (responded[i] & 0xff);
        }
        out.put("u", uPacked);
    }

    private static Object[] captureBanner(InetAddress addr, int port, int timeoutMs, int maxBytes) {
        long start = System.currentTimeMillis();
        ByteArrayOutputStream buf = new ByteArrayOutputStream();
        String ec = "";
        String em = "";
        Socket sock = null;
        try {
            sock = new Socket();
            sock.connect(new InetSocketAddress(addr, port), timeoutMs);
            byte[] probe = bannerProbe(port);
            if (probe.length > 0) {
                OutputStream os = sock.getOutputStream();
                os.write(probe);
                os.flush();
            }
            long deadline = System.currentTimeMillis() + timeoutMs;
            InputStream in = sock.getInputStream();
            boolean timedOut = false;
            byte[] tmp = new byte[4096];
            while (buf.size() < maxBytes) {
                int rem = (int) (deadline - System.currentTimeMillis());
                if (rem <= 0) { timedOut = true; break; }
                sock.setSoTimeout(Math.min(rem, 60000));
                int want = Math.min(tmp.length, maxBytes - buf.size());
                int r;
                try {
                    r = in.read(tmp, 0, want);
                } catch (SocketTimeoutException ste) {
                    timedOut = true;
                    break;
                }
                if (r <= 0) break;
                buf.write(tmp, 0, r);
                if (r < want) break;
            }
            if (buf.size() == 0) {
                ec = timedOut ? "banner_timeout" : "banner_empty";
                em = timedOut ? "banner capture timed out" : "connection closed without banner data";
            }
        } catch (Throwable t) {
            ec = "banner_connect_failed";
            em = t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage());
        } finally {
            if (sock != null) try { sock.close(); } catch (Throwable ignored) {}
        }
        byte[] raw = buf.toByteArray();
        long dur = System.currentTimeMillis() - start;
        return new Object[] { raw, Integer.valueOf(raw.length), Long.valueOf(dur), ec, em, safeText(raw) };
    }

    private static Object[] udpExchange(InetAddress addr, int port, byte[] payload, int timeoutMs) {
        DatagramSocket ds = null;
        try {
            ds = new DatagramSocket();
            ds.setSoTimeout(timeoutMs);
            if (payload.length == 0) {
                ds.send(new DatagramPacket(payload, 0, addr, port));
            } else {
                ds.connect(addr, port);
                ds.send(new DatagramPacket(payload, payload.length));
            }
            byte[] recv = new byte[65536];
            DatagramPacket pkt = new DatagramPacket(recv, recv.length);
            ds.receive(pkt);
            byte[] data = new byte[pkt.getLength()];
            System.arraycopy(pkt.getData(), pkt.getOffset(), data, 0, pkt.getLength());
            String src = pkt.getAddress().getHostAddress() + ":" + pkt.getPort();
            return new Object[] { "responded", data, src, "", "" };
        } catch (PortUnreachableException pue) {
            return new Object[] { "error", new byte[0], "", "port_unreachable", String.valueOf(pue.getMessage()) };
        } catch (SocketTimeoutException ste) {
            return new Object[] { "no_response", new byte[0], "", "timeout", "no UDP response received before timeout" };
        } catch (Throwable t) {
            String msg = t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage());
            String code = msg.indexOf("Permission denied") >= 0 || msg.indexOf("EACCES") >= 0 ? "net_disabled" : "udp_error";
            return new Object[] { "error", new byte[0], "", code, msg };
        } finally {
            if (ds != null) try { ds.close(); } catch (Throwable ignored) {}
        }
    }

    private static int[] parsePackedArgs(Object raw) {
        if (!(raw instanceof byte[])) return new int[0];
        byte[] b = (byte[]) raw;
        if (b.length < 2 || (b.length & 1) != 0) return new int[0];
        int[] tmp = new int[b.length / 2];
        int n = 0;
        for (int i = 0; i < tmp.length; i++) {
            int p = ((b[i * 2] & 0xff) << 8) | (b[i * 2 + 1] & 0xff);
            if (p >= 1 && p <= 65535) {
                boolean dup = false;
                for (int j = 0; j < n; j++) if (tmp[j] == p) { dup = true; break; }
                if (!dup) tmp[n++] = p;
            }
        }
        int[] out = new int[n];
        System.arraycopy(tmp, 0, out, 0, n);
        Arrays.sort(out);
        return out;
    }

    private static byte[] bannerProbe(int port) {
        if (port == 80 || port == 8000 || port == 8008 || port == 8080 || port == 8081 || port == 8888) {
            return utf8Bytes("HEAD / HTTP/1.0\r\nHost: localhost\r\nUser-Agent: NetRecon/1.0\r\nConnection: close\r\n\r\n");
        }
        if (port == 6379) return utf8Bytes("PING\r\n");
        if (port == 11211) return utf8Bytes("version\r\n");
        return new byte[0];
    }

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable ignored) { return s.getBytes(); }
    }

    private static String safeText(byte[] raw) {
        try { return new String(raw, "UTF-8"); } catch (Throwable ignored) { return new String(raw); }
    }

    private static String serviceForPort(int port) {
        switch (port) {
            case 21: return "ftp";
            case 22: return "ssh";
            case 23: return "telnet";
            case 25: return "smtp";
            case 53: return "dns";
            case 80: case 8000: case 8008: case 8080: case 8081: case 8888: return "http";
            case 110: return "pop3";
            case 111: return "rpcbind";
            case 135: return "msrpc";
            case 139: return "netbios-ssn";
            case 143: return "imap";
            case 443: case 8443: return "https";
            case 445: return "smb";
            case 1433: return "mssql";
            case 1521: return "oracle";
            case 2049: return "nfs";
            case 2375: return "docker";
            case 3306: return "mysql";
            case 3389: return "rdp";
            case 5432: return "postgres";
            case 5900: return "vnc";
            case 6379: return "redis";
            case 9200: return "elasticsearch";
            case 11211: return "memcached";
            case 27017: return "mongodb";
            default: return "unknown";
        }
    }

    private static String udpService(int port) {
        switch (port) {
            case 53: return "domain";
            case 67: case 68: return "dhcp";
            case 69: return "tftp";
            case 111: return "rpcbind";
            case 123: return "ntp";
            case 137: return "netbios-ns";
            case 138: return "netbios-dgm";
            case 161: return "snmp";
            case 162: return "snmptrap";
            case 500: return "isakmp";
            case 514: return "syslog";
            case 1900: return "ssdp";
            case 5353: return "mdns";
            case 5355: return "llmnr";
            case 11211: return "memcache";
            case 27017: return "mongodb";
            default: return "";
        }
    }

    private static String firstLine(String banner) {
        if (banner == null) return "";
        int idx = banner.indexOf('\n');
        String line = idx >= 0 ? banner.substring(0, idx) : banner;
        int end = line.length();
        while (end > 0 && line.charAt(end - 1) == '\r') end--;
        return line.substring(0, end);
    }

    private static String lowerAscii(String s) {
        if (s == null) return "";
        StringBuilder sb = new StringBuilder(s.length());
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c >= 'A' && c <= 'Z') sb.append((char) (c + 32)); else sb.append(c);
        }
        return sb.toString();
    }

    private static String headerValue(String banner, String headerLower) {
        String[] lines = banner.split("\n", -1);
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i];
            int end = line.length();
            while (end > 0 && line.charAt(end - 1) == '\r') end--;
            line = line.substring(0, end);
            if (lowerAscii(line).startsWith(headerLower)) return line.substring(headerLower.length()).trim();
        }
        return "";
    }

    private static String[] analyzeFingerprint(int port, byte[] raw, String banner) {
        String service = "unknown";
        String product = "";
        String version = "";
        String confidence = "low";
        String evidence = "";
        String first = firstLine(banner);
        String head = banner.length() > 2048 ? banner.substring(0, 2048) : banner;
        String headLow = lowerAscii(head);
        if (banner.startsWith("SSH-")) {
            service = "ssh"; confidence = "high";
            int firstDash = first.indexOf('-');
            int secondDash = firstDash >= 0 ? first.indexOf('-', firstDash + 1) : -1;
            String sw = secondDash >= 0 ? first.substring(secondDash + 1) : "";
            int wsp = sw.indexOf(' '); if (wsp >= 0) sw = sw.substring(0, wsp);
            int sep = sw.indexOf('_'); if (sep < 0) sep = sw.indexOf('/'); if (sep < 0) sep = sw.indexOf('-');
            if (sep > 0 && sep + 1 < sw.length() && Character.isDigit(sw.charAt(sep + 1))) {
                product = sw.substring(0, sep); version = sw.substring(sep + 1);
            } else if (sw.length() > 0) { product = sw; }
            evidence = first;
        } else if (head.indexOf("HTTP/") >= 0 || headLow.indexOf("server:") >= 0) {
            service = (port == 443 || port == 8443) ? "https" : "http";
            confidence = "high";
            String server = headerValue(banner, "server:");
            StringBuilder ev = new StringBuilder();
            if (server.length() > 0) {
                String[] st = server.trim().split("\\s+", -1);
                String token = st.length > 0 ? st[0] : server;
                int slash = token.indexOf('/');
                if (slash > 0) { product = token.substring(0, slash); version = token.substring(slash + 1); }
                else { product = token; }
                ev.append("Server: ").append(server.replace('\n', ' ').replace('\r', ' '));
            }
            int ti = headLow.indexOf("<title>");
            if (ti >= 0) {
                int te = headLow.indexOf("</title>", ti + 7);
                if (te > ti + 7) {
                    String title = head.substring(ti + 7, te).trim().replace('\n', ' ').replace('\r', ' ');
                    if (title.length() > 0) { if (ev.length() > 0) ev.append('\u001f'); ev.append("title: ").append(title); }
                }
            }
            if (ev.length() == 0) ev.append(first);
            evidence = ev.toString();
        } else {
            String[][] ftpProds = { { "vsfTPd", "vsFTPd" }, { "proftpd", "ProFTPD" }, { "filezilla", "FileZilla" }, { "pure-ftpd", "Pure-FTPd" }, { "microsoft ftp", "Microsoft FTP" } };
            boolean matched = false;
            for (int i = 0; i < ftpProds.length; i++) {
                if (headLow.indexOf(ftpProds[i][0]) >= 0) {
                    service = "ftp"; product = ftpProds[i][1]; confidence = "high"; evidence = first; matched = true; break;
                }
            }
            if (!matched && head.startsWith("220") && (headLow.indexOf("ftp") >= 0 || port == 21)) {
                service = "ftp"; confidence = "medium"; evidence = first; matched = true;
            }
            if (!matched) {
                String[][] smtpProds = { { "postfix", "Postfix" }, { "exim", "Exim" }, { "sendmail", "Sendmail" }, { "microsoft esmtp", "Microsoft ESMTP" }, { "exchange", "Exchange" } };
                for (int i = 0; i < smtpProds.length; i++) {
                    if (headLow.indexOf(smtpProds[i][0]) >= 0) {
                        service = "smtp"; product = smtpProds[i][1]; confidence = "high"; evidence = first; matched = true; break;
                    }
                }
            }
            if (!matched && head.startsWith("220") && (headLow.indexOf("smtp") >= 0 || headLow.indexOf("esmtp") >= 0 || port == 25)) {
                service = "smtp"; confidence = "medium"; evidence = first; matched = true;
            }
            if (!matched && head.startsWith("+OK") && port == 110) { service = "pop3"; confidence = "medium"; evidence = first; matched = true; }
            if (!matched && head.startsWith("* OK") && port == 143) { service = "imap"; confidence = "medium"; evidence = first; matched = true; }
            if (!matched && (headLow.indexOf("+pong") >= 0 || headLow.indexOf("-noauth") >= 0 || (port == 6379 && headLow.indexOf("redis") >= 0))) {
                service = "redis"; product = "Redis"; confidence = "high"; evidence = first; matched = true;
                int rv = headLow.indexOf("redis_version:");
                if (rv >= 0) {
                    int end = rv + 14;
                    while (end < head.length()) { char c = head.charAt(end); if (c == ' ' || c == '\r' || c == '\n' || c == '\t') break; end++; }
                    if (end > rv + 14) version = head.substring(rv + 14, end);
                }
            }
            if (!matched && (headLow.startsWith("version ") || headLow.startsWith("stat version "))) {
                service = "memcached"; product = "Memcached"; confidence = "high"; evidence = first; matched = true;
                String firstLow = lowerAscii(first);
                int vp = firstLow.indexOf("version ");
                if (vp >= 0) { String rest = first.substring(vp + 8).trim(); int sp2 = rest.indexOf(' '); version = sp2 >= 0 ? rest.substring(0, sp2) : rest; }
            }
            if (!matched && head.startsWith("RFB ")) {
                service = "vnc"; product = "VNC"; String[] rp = first.split(" "); if (rp.length >= 2) version = rp[1]; confidence = "high"; evidence = first; matched = true;
            }
            if (!matched && raw.length >= 5 && (raw[4] & 0xff) == 0x0a) {
                int end = 5;
                while (end < raw.length && raw[end] != 0 && end < 128) end++;
                if (end > 5) {
                    service = "mysql"; product = "MySQL";
                    try { version = new String(raw, 5, end - 5, "ISO-8859-1"); } catch (Throwable ignored) { version = ""; }
                    confidence = "high"; evidence = "mysql_handshake_version=" + version; matched = true;
                }
            }
            if (!matched && raw.length >= 4 && (raw[0] & 0xff) == 0xfe && raw[1] == 'S' && raw[2] == 'M' && raw[3] == 'B') {
                service = "smb"; product = "Microsoft SMB2"; confidence = "high"; evidence = "SMB2 negotiate response"; matched = true;
            }
            if (!matched && raw.length >= 4 && (raw[0] & 0xff) == 0xff && raw[1] == 'S' && raw[2] == 'M' && raw[3] == 'B') {
                service = "smb"; product = "Microsoft SMB1"; confidence = "high"; evidence = "SMB1 response"; matched = true;
            }
            if (!matched && raw.length >= 4 && (raw[0] & 0xff) == 0x03 && raw[1] == 0 && raw[2] == 0) {
                service = "rdp"; product = "Microsoft RDP"; confidence = "medium"; evidence = "TPKT/X.224 header"; matched = true;
            }
            if (!matched && raw.length >= 2 && (raw[0] & 0xff) == 0x16 && raw[1] == 0x03) {
                service = "tls"; product = "TLS"; confidence = "medium"; evidence = "TLS record header 16 03"; matched = true;
            }
            if (!matched) {
                service = serviceForPort(port);
                evidence = first.length() > 0 ? first : "open_port";
            }
        }
        return new String[] { service, product, version, confidence, evidence };
    }

    private static String[] splitEvidence(String evidence) {
        if (evidence == null || evidence.length() == 0) return new String[] { "open_port" };
        int count = 1;
        for (int i = 0; i < evidence.length(); i++) if (evidence.charAt(i) == '\u001f') count++;
        String[] out = new String[count];
        int start = 0;
        int idx = 0;
        for (int i = 0; i <= evidence.length(); i++) {
            if (i == evidence.length() || evidence.charAt(i) == '\u001f') {
                out[idx++] = evidence.substring(start, i);
                start = i + 1;
            }
        }
        return out;
    }

    private static void appendJsonString(StringBuilder sb, String s) {
        sb.append('"');
        if (s != null) {
            for (int i = 0; i < s.length(); i++) {
                char c = s.charAt(i);
                if (c == '"') sb.append("\\\"");
                else if (c == '\\') sb.append("\\\\");
                else if (c == '\n') sb.append("\\n");
                else if (c == '\r') sb.append("\\r");
                else if (c == '\t') sb.append("\\t");
                else if (c == '\b') sb.append("\\b");
                else if (c == '\f') sb.append("\\f");
                else if (c < 0x20) {
                    String h = Integer.toHexString(c);
                    sb.append("\\u");
                    for (int z = h.length(); z < 4; z++) sb.append('0');
                    sb.append(h);
                } else sb.append(c);
            }
        }
        sb.append('"');
    }

    private static String hex(byte[] b) {
        String digits = "0123456789abcdef";
        StringBuilder sb = new StringBuilder(b.length * 2);
        for (int i = 0; i < b.length; i++) {
            int v = b[i] & 0xff;
            sb.append(digits.charAt((v >>> 4) & 0xf)).append(digits.charAt(v & 0xf));
        }
        return sb.toString();
    }

    private static byte[] hexDecode(String s) {
        StringBuilder cleaned = new StringBuilder(s == null ? 0 : s.length());
        if (s != null) {
            for (int i = 0; i < s.length(); i++) {
                char c = s.charAt(i);
                if (c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == (char) 11) continue;
                cleaned.append(c);
            }
        }
        String t = cleaned.toString();
        if ((t.length() & 1) != 0) throw new IllegalArgumentException("odd hex length");
        byte[] out = new byte[t.length() / 2];
        for (int i = 0; i < out.length; i++) {
            int hi = Character.digit(t.charAt(i * 2), 16);
            int lo = Character.digit(t.charAt(i * 2 + 1), 16);
            if (hi < 0 || lo < 0) throw new IllegalArgumentException("invalid hex");
            out[i] = (byte) ((hi << 4) | lo);
        }
        return out;
    }

    private static String base64(byte[] data) {
        String chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < data.length; i += 3) {
            int b0 = data[i] & 0xff;
            int b1 = i + 1 < data.length ? data[i + 1] & 0xff : 0;
            int b2 = i + 2 < data.length ? data[i + 2] & 0xff : 0;
            sb.append(chars.charAt((b0 >>> 2) & 63));
            sb.append(chars.charAt(((b0 << 4) | (b1 >>> 4)) & 63));
            if (i + 1 < data.length) sb.append(chars.charAt(((b1 << 2) | (b2 >>> 6)) & 63)); else sb.append('=');
            if (i + 2 < data.length) sb.append(chars.charAt(b2 & 63)); else sb.append('=');
        }
        return sb.toString();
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
