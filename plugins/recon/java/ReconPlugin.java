import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.FileReader;
import java.io.BufferedReader;
import java.io.InputStream;
import java.io.OutputStream;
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
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.HashMap;
import java.util.Hashtable;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Random;
import java.util.TimeZone;

public final class ReconPlugin {
    private static final Random RND = new Random();
    private static final int MAX_SYSTEM_ADDRESSES = 64;
    private static final int MAX_TCP_PAYLOAD_BYTES = 1048576;
    private static final int MAX_PING_OUTPUT_CHARS = 2000;
    private static final int PING_CAPTURE_BYTES = 16384;
    private static final String[] QTYPE_NAMES = {"A","NS","CNAME","SOA","PTR","MX","TXT","AAAA","SRV","ANY","TYPE252","TYPE253","TYPE254","TYPE255","TYPE256","CAA"};
    private static final int[] QTYPE_IDS = {1,2,5,6,12,15,16,28,33,255,257};
    private static final String[] QTYPE_LABELS = {"A","NS","CNAME","SOA","PTR","MX","TXT","AAAA","SRV","ANY","CAA"};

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
            run(in, out, !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private static void run(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String action = argStr(args, "a", "").trim();
        String resultJson = null;
        try {
            if ("dns_query".equals(action)) resultJson = handleDnsQuery(args);
            else if ("dns_bulk".equals(action)) resultJson = handleDnsBulk(args);
            else if ("udp_probe".equals(action)) resultJson = handleUdpProbe(args);
            else if ("tcp_probe".equals(action)) resultJson = handleTcpProbe(args);
            else if ("icmp_probe".equals(action)) resultJson = handleIcmpProbe(args);
            else if ("smb_probe".equals(action)) resultJson = handleSmbProbe(args);
            else if ("netbios_probe".equals(action)) resultJson = handleNetbiosProbe(args);
            else if ("oxid_probe".equals(action)) resultJson = handleOxidProbe(args);
            else if ("ms17_probe".equals(action)) resultJson = handleMs17Probe(args);
            else { setErr(out, nativeTypes, "invalid_action", "unsupported action " + action); return; }
        } catch (Throwable t) {
            setErr(out, nativeTypes, "recon_failed", t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage()));
            return;
        }
        if (resultJson.startsWith("ERR:")) {
            int idx = resultJson.indexOf('|', 4);
            String code = idx > 0 ? resultJson.substring(4, idx) : "recon_failed";
            String msg = idx > 0 ? resultJson.substring(idx + 1) : resultJson.substring(4);
            setErr(out, nativeTypes, code, msg);
            return;
        }
        putStr(out, nativeTypes, "ok", "1");
        putStr(out, nativeTypes, "action", action);
        putStr(out, nativeTypes, "result", resultJson);
        putStr(out, nativeTypes, "ms", String.valueOf(System.currentTimeMillis() - t0));
        putStr(out, nativeTypes, "b", "java");
    }

    private static String handleDnsQuery(Map args) {
        String name = argStr(args, "n", "").trim();
        String rt = argStr(args, "rt", "A").trim().toUpperCase(Locale.ENGLISH);
        String mode = argStr(args, "rm", "dns").trim().toLowerCase(Locale.ENGLISH);
        String server = argStr(args, "s", "").trim();
        String spRaw = argStr(args, "sp", "").trim();
        int timeout = Math.max(100, argInt(args, "t", 3000));
        if (name.length() == 0) return "ERR:invalid_name|DNS name is required";
        if (!"dns".equals(mode) && !"system".equals(mode)) {
            return "ERR:invalid_resolver_mode|resolver_mode must be dns or system";
        }
        int port;
        if ("system".equals(mode)) {
            port = spRaw.length() == 0 ? 0 : argInt(args, "sp", -1);
            if (server.length() > 0 || port != 0) {
                return "ERR:invalid_resolver_mode|server and server_port cannot be set when resolver_mode is system";
            }
        } else {
            port = spRaw.length() == 0 ? 53 : argInt(args, "sp", 53);
        }
        long t0 = nowMs();
        Map r = dnsQueryCore(name, rt, server, port, timeout, mode);
        if ("net_disabled".equals(r.get("errorCode"))) return "ERR:net_disabled|" + r.get("errorMessage");
        return dnsResultJson(r, t0);
    }

    private static Map newDnsResult() {
        Map m = new HashMap();
        m.put("query", ""); m.put("recordType", "A"); m.put("resolverMode", "dns"); m.put("method", "dns_udp");
        m.put("server", ""); m.put("serverPort", Integer.valueOf(53));
        m.put("status", "error"); m.put("rcode", Integer.valueOf(0)); m.put("truncated", Boolean.FALSE);
        m.put("durationMs", Integer.valueOf(0)); m.put("rawHex", ""); m.put("errorCode", ""); m.put("errorMessage", "");
        m.put("rcodeName", ""); m.put("answers", new ArrayList()); m.put("authorities", new ArrayList()); m.put("additionals", new ArrayList());
        return m;
    }

    private static String dnsStr(Map r, String key) {
        Object v = r.get(key);
        return v == null ? "" : String.valueOf(v);
    }
    private static int dnsInt(Map r, String key) {
        Object v = r.get(key);
        return v instanceof Number ? ((Number) v).intValue() : 0;
    }
    private static boolean dnsBool(Map r, String key) {
        Object v = r.get(key);
        return v instanceof Boolean && ((Boolean) v).booleanValue();
    }

    private static String dnsResultJson(Map r, long t0) {
        int durationMs = (int) (nowMs() - t0);
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":\"dns_query\",\"query\":"); jstr(sb, dnsStr(r, "query"));
        sb.append(",\"record_type\":"); jstr(sb, dnsStr(r, "recordType"));
        sb.append(",\"resolver_mode\":"); jstr(sb, dnsStr(r, "resolverMode"));
        sb.append(",\"method\":"); jstr(sb, dnsStr(r, "method"));
        sb.append(",\"server\":"); jstr(sb, dnsStr(r, "server"));
        sb.append(",\"server_port\":").append(dnsInt(r, "serverPort"));
        sb.append(",\"status\":"); jstr(sb, dnsStr(r, "status"));
        sb.append(",\"rcode\":").append(dnsInt(r, "rcode"));
        sb.append(",\"rcode_name\":"); jstr(sb, dnsStr(r, "rcodeName"));
        sb.append(",\"answers\":"); recordList(sb, (List) r.get("answers"));
        if (r.get("addresses") instanceof List) {
            sb.append(",\"addresses\":"); stringListJson(sb, (List) r.get("addresses"));
            sb.append(",\"address_count\":").append(dnsInt(r, "addressCount"));
        }
        sb.append(",\"authorities\":"); recordList(sb, (List) r.get("authorities"));
        sb.append(",\"additionals\":"); recordList(sb, (List) r.get("additionals"));
        sb.append(",\"truncated\":").append(dnsBool(r, "truncated") ? "true" : "false");
        if (dnsStr(r, "rawHex").length() > 0) { sb.append(",\"raw_response_hex\":"); jstr(sb, dnsStr(r, "rawHex")); }
        if (dnsStr(r, "errorCode").length() > 0) { sb.append(",\"error_code\":"); jstr(sb, dnsStr(r, "errorCode")); }
        if (dnsStr(r, "errorMessage").length() > 0) { sb.append(",\"error_message\":"); jstr(sb, dnsStr(r, "errorMessage")); }
        sb.append(",\"duration_ms\":").append(durationMs).append("}");
        return sb.toString();
    }

    private static void recordList(StringBuilder sb, List list) {
        sb.append("[");
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) sb.append(",");
            String[] rec = (String[]) list.get(i);
            sb.append("{\"name\":");
            jstr(sb, rec[0]);
            sb.append(",\"type\":");
            jstr(sb, rec[1]);
            sb.append(",\"class\":");
            jstr(sb, rec[2]);
            sb.append(",\"ttl\":").append(rec[3]);
            sb.append(",\"data\":");
            jstr(sb, rec[4]);
            if (rec.length > 5 && rec[5] != null && rec[5].length() > 0) {
                sb.append(",\"raw_hex\":");
                jstr(sb, rec[5]);
            }
            sb.append("}");
        }
        sb.append("]");
    }

    private static void stringListJson(StringBuilder sb, List list) {
        sb.append("[");
        if (list != null) {
            for (int i = 0; i < list.size(); i++) {
                if (i > 0) sb.append(',');
                jstr(sb, String.valueOf(list.get(i)));
            }
        }
        sb.append("]");
    }

    private static int qtypeId(String rt) {
        for (int i = 0; i < QTYPE_LABELS.length; i++) if (QTYPE_LABELS[i].equals(rt)) return QTYPE_IDS[i];
        return 1;
    }

    private static String qtypeName(int type) {
        switch (type) {
            case 1: return "A";
            case 2: return "NS";
            case 5: return "CNAME";
            case 6: return "SOA";
            case 12: return "PTR";
            case 15: return "MX";
            case 16: return "TXT";
            case 28: return "AAAA";
            case 33: return "SRV";
            case 255: return "ANY";
            case 257: return "CAA";
            default: return "TYPE" + type;
        }
    }

    private static String rcodeName(int r) {
        if (r == 0) return "NOERROR";
        if (r == 1) return "FORMERR";
        if (r == 2) return "SERVFAIL";
        if (r == 3) return "NXDOMAIN";
        if (r == 4) return "NOTIMP";
        if (r == 5) return "REFUSED";
        return "RCODE" + r;
    }

    private static String serverDefault() {
        String[] paths = {"/etc/resolv.conf", "/etc/resolver/resolv.conf"};
        for (int i = 0; i < paths.length; i++) {
            File f = new File(paths[i]);
            if (!f.canRead()) continue;
            BufferedReader br = null;
            try {
                br = new BufferedReader(new FileReader(f));
                String line;
                while ((line = br.readLine()) != null) {
                    String trimmed = line.trim();
                    if (trimmed.startsWith("nameserver")) {
                        String[] parts = trimmed.split("\\s+");
                        if (parts.length >= 2 && parts[1].length() > 0) {
                            String s = parts[1];
                            int pct = s.indexOf('%');
                            if (pct > 0) s = s.substring(0, pct);
                            return s;
                        }
                    }
                }
            } catch (Throwable ignored) {
            } finally {
                try { if (br != null) br.close(); } catch (Throwable ignored) {}
            }
        }
        return "8.8.8.8";
    }

    private static byte[] dnsEncodeName(String name) {
        String n = name;
        while (n.endsWith(".")) n = n.substring(0, n.length() - 1);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        if (n.length() > 0) {
            String[] parts = n.split("\\.");
            for (int i = 0; i < parts.length; i++) {
                byte[] lb = utf8(parts[i]);
                if (lb.length == 0) continue;
                out.write(lb.length);
                out.write(lb, 0, lb.length);
            }
        }
        out.write(0);
        return out.toByteArray();
    }

    private static byte[] buildDnsQuery(int id, String name, int qtype) {
        byte[] qn = dnsEncodeName(name);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        out.write((id >> 8) & 0xff); out.write(id & 0xff);
        out.write(0x01); out.write(0x00);
        out.write(0); out.write(1);
        out.write(new byte[6], 0, 6);
        out.write(qn, 0, qn.length);
        out.write((qtype >> 8) & 0xff); out.write(qtype & 0xff);
        out.write(0); out.write(1);
        return out.toByteArray();
    }

    private static String[] readDnsName(byte[] buf, int offset) throws Exception {
        StringBuilder sb = new StringBuilder();
        int pos = offset;
        int next = -1;
        int jumps = 0;
        boolean first = true;
        while (pos < buf.length) {
            int len = buf[pos] & 0xff;
            if (len == 0) {
                pos++;
                if (next < 0) next = pos;
                break;
            }
            if ((len & 0xc0) == 0xc0) {
                if (pos + 1 >= buf.length) throw new Exception("truncated DNS compression pointer");
                if (next < 0) next = pos + 2;
                pos = ((len & 0x3f) << 8) | (buf[pos + 1] & 0xff);
                jumps++;
                if (jumps > 128) throw new Exception("DNS compression pointer loop");
                continue;
            }
            if (len > 63 || pos + 1 + len > buf.length) throw new Exception("invalid DNS label");
            if (!first) sb.append('.');
            first = false;
            sb.append(new String(buf, pos + 1, len, "ISO-8859-1"));
            pos += 1 + len;
        }
        if (next < 0) next = pos;
        return new String[] { sb.length() == 0 ? "." : sb.toString(), String.valueOf(next) };
    }

    private static String ipv6String(byte[] b) {
        int[] groups = new int[8];
        for (int i = 0; i < 8; i++) groups[i] = ((b[i * 2] & 0xff) << 8) | (b[i * 2 + 1] & 0xff);
        int bestStart = -1; int bestLen = 0;
        for (int i = 0; i < 8;) {
            if (groups[i] != 0) { i++; continue; }
            int j = i;
            while (j < 8 && groups[j] == 0) j++;
            if (j - i > bestLen && j - i >= 2) { bestStart = i; bestLen = j - i; }
            i = j;
        }
        StringBuilder sb = new StringBuilder();
        if (bestLen == 0) {
            for (int i = 0; i < 8; i++) {
                if (i > 0) sb.append(':');
                sb.append(Integer.toHexString(groups[i]));
            }
            return sb.toString();
        }
        for (int i = 0; i < 8;) {
            if (i == bestStart) {
                if (sb.length() == 0) sb.append("::"); else sb.append("::");
                i += bestLen;
                if (i < 8 && sb.charAt(sb.length() - 1) == ':') {
                }
                continue;
            }
            if (sb.length() > 0 && sb.charAt(sb.length() - 1) != ':') sb.append(':');
            sb.append(Integer.toHexString(groups[i]));
            i++;
        }
        if (sb.length() == 0) return "::";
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
            if (hi < 0 || lo < 0) throw new IllegalArgumentException("invalid hex character");
            out[i] = (byte) ((hi << 4) | lo);
        }
        return out;
    }

    private static String hex(byte[] b) {
        return hexRange(b, 0, b == null ? 0 : b.length);
    }

    private static String hexRange(byte[] b, int off, int len) {
        if (b == null) return "";
        char[] map = "0123456789abcdef".toCharArray();
        char[] out = new char[len * 2];
        for (int i = 0; i < len; i++) {
            int v = b[off + i] & 0xff;
            out[i * 2] = map[v >>> 4];
            out[i * 2 + 1] = map[v & 0x0f];
        }
        return new String(out);
    }

    private static String base64(byte[] data) {
        String alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
        StringBuilder sb = new StringBuilder();
        int i = 0;
        while (i < data.length) {
            int b0 = data[i++] & 0xff;
            int b1 = i < data.length ? (data[i++] & 0xff) : -1;
            int b2 = i < data.length ? (data[i++] & 0xff) : -1;
            sb.append(alphabet.charAt(b0 >>> 2));
            sb.append(alphabet.charAt(((b0 & 0x03) << 4) | (b1 < 0 ? 0 : (b1 >>> 4))));
            if (b1 < 0) {
                sb.append("==");
            } else {
                sb.append(alphabet.charAt(((b1 & 0x0f) << 2) | (b2 < 0 ? 0 : (b2 >>> 6))));
                if (b2 < 0) sb.append('='); else sb.append(alphabet.charAt(b2 & 0x3f));
            }
        }
        return sb.toString();
    }

    private static void parseDnsRecords(byte[] buf, int id, Map result) throws Exception {
        int qd = u16be(buf, 4); int an = u16be(buf, 6); int ns = u16be(buf, 8); int ar = u16be(buf, 10);
        int off = 12;
        for (int i = 0; i < qd; i++) {
            String[] nm = readDnsName(buf, off);
            off = Integer.parseInt(nm[1]) + 4;
            if (off > buf.length) throw new Exception("truncated DNS question");
        }
        int total = an + ns + ar;
        for (int i = 0; i < total; i++) {
            String[] rn = readDnsName(buf, off);
            String rname = rn[0]; off = Integer.parseInt(rn[1]);
            if (off + 10 > buf.length) throw new Exception("truncated DNS record header");
            int type = u16be(buf, off);
            long ttl = u32be(buf, off + 4);
            int rdlen = u16be(buf, off + 8);
            off += 10;
            if (off + rdlen > buf.length) throw new Exception("truncated DNS rdata");
            byte[] rdata = slice(buf, off, rdlen);
            String data = "";
            String rawHex = "";
            try {
                if (type == 1) {
                    if (rdlen == 4) data = (rdata[0] & 0xff) + "." + (rdata[1] & 0xff) + "." + (rdata[2] & 0xff) + "." + (rdata[3] & 0xff);
                    else rawHex = hex(rdata);
                } else if (type == 28) {
                    if (rdlen == 16) data = ipv6String(rdata); else rawHex = hex(rdata);
                } else if (type == 2 || type == 5 || type == 12) {
                    data = readDnsName(buf, off)[0];
                } else if (type == 15) {
                    if (rdlen >= 3) data = u16be(buf, off) + " " + readDnsName(buf, off + 2)[0];
                } else if (type == 16) {
                    StringBuilder txt = new StringBuilder();
                    int p = 0;
                    while (p < rdata.length) {
                        int l = rdata[p++] & 0xff;
                        if (p + l > rdata.length) break;
                        txt.append(new String(rdata, p, l, "UTF-8"));
                        p += l;
                    }
                    data = txt.toString();
                } else if (type == 6) {
                    String[] mn = readDnsName(buf, off);
                    String[] rn2 = readDnsName(buf, Integer.parseInt(mn[1]));
                    int p = Integer.parseInt(rn2[1]);
                    if (p + 20 <= buf.length) {
                        data = mn[0] + " " + rn2[0] + " " + u32be(buf, p) + " " + u32be(buf, p + 4) + " " + u32be(buf, p + 8) + " " + u32be(buf, p + 12) + " " + u32be(buf, p + 16);
                    }
                } else if (type == 33) {
                    if (rdlen >= 7) data = u16be(rdata, 0) + " " + u16be(rdata, 2) + " " + u16be(rdata, 4) + " " + readDnsName(buf, off + 6)[0];
                } else if (type == 257) {
                    if (rdlen >= 2) {
                        int flagsByte = rdata[0] & 0xff;
                        int tagLen = rdata[1] & 0xff;
                        if (2 + tagLen <= rdlen) {
                            String tag = new String(rdata, 2, tagLen, "ISO-8859-1");
                            String val = new String(rdata, 2 + tagLen, rdlen - 2 - tagLen, "UTF-8");
                            data = flagsByte + " " + tag + " \"" + val + "\"";
                        }
                    }
                }
            } catch (Throwable ignored) { data = ""; }
            if (data.length() == 0 && rawHex.length() == 0) rawHex = hex(rdata);
            String[] rec = new String[] { rname, qtypeName(type), "IN", String.valueOf(ttl), data, rawHex };
            List ans = (List) result.get("answers");
            List auth = (List) result.get("authorities");
            List add = (List) result.get("additionals");
            if (i < an) ans.add(rec);
            else if (i < an + ns) auth.add(rec);
            else add.add(rec);
            off += rdlen;
        }
    }

    private static Map dnsSystemCore(String name, String rt, int timeoutMs) {
        long t0 = nowMs();
        Map result = newDnsResult();
        String rtype = rt.toUpperCase(Locale.ENGLISH);
        String qname = name;
        while (qname.endsWith(".")) qname = qname.substring(0, qname.length() - 1);
        List addresses = new ArrayList();
        result.put("query", qname);
        result.put("recordType", rtype);
        result.put("resolverMode", "system");
        result.put("method", "system_resolver");
        result.put("server", "");
        result.put("serverPort", Integer.valueOf(0));
        result.put("addresses", addresses);
        result.put("addressCount", Integer.valueOf(0));
        try {
            InetAddress[] found = InetAddress.getAllByName(qname);
            if (found != null) {
                for (int i = 0; i < found.length && addresses.size() < MAX_SYSTEM_ADDRESSES; i++) {
                    if (found[i] == null) continue;
                    String addr = found[i].getHostAddress();
                    if (addr == null) continue;
                    addr = cap(addr, 200);
                    if (addr.length() == 0 || addresses.contains(addr)) continue;
                    addresses.add(addr);
                }
            }
            result.put("addressCount", Integer.valueOf(addresses.size()));
            if (addresses.isEmpty()) {
                result.put("errorCode", "resolve_failed");
                result.put("errorMessage", "resolver returned no addresses for " + cap(qname, 200));
            } else {
                result.put("status", "ok");
                result.put("rcode", Integer.valueOf(0));
                result.put("rcodeName", "NOERROR");
                List answers = (List) result.get("answers");
                for (int i = 0; i < addresses.size(); i++) {
                    String addr = (String) addresses.get(i);
                    String type = addr.indexOf(':') >= 0 ? "AAAA" : "A";
                    answers.add(new String[] { qname, type, "IN", "0", addr });
                }
            }
        } catch (Throwable t) {
            result.put("addresses", new ArrayList());
            result.put("addressCount", Integer.valueOf(0));
            result.put("errorCode", "resolve_failed");
            result.put("errorMessage", describe(t));
        }
        result.put("durationMs", Integer.valueOf((int) (nowMs() - t0)));
        return result;
    }

    private static Map dnsQueryCore(String name, String rt, String serverRaw, int port, int timeoutMs, String resolverMode) {
        if ("system".equals(resolverMode)) return dnsSystemCore(name, rt, timeoutMs);
        long t0 = nowMs();
        Map result = newDnsResult();
        String server = serverRaw.length() > 0 ? serverRaw : serverDefault();
        String rtype = rt.toUpperCase();
        int qtype = qtypeId(rtype);
        String qname = name;
        while (qname.endsWith(".")) qname = qname.substring(0, qname.length() - 1);
        result.put("query", qname); result.put("recordType", rtype); result.put("server", server); result.put("serverPort", Integer.valueOf(port));
        int id = RND.nextInt(65536);
        byte[] query = buildDnsQuery(id, qname, qtype);
        byte[] resp = null;
        Map udp = udpExchange(server, port, query, timeoutMs, true);
        String ustatus = dnsStr(udp, "status");
        if ("no_response".equals(ustatus)) {
            result.put("status", "timeout"); result.put("errorCode", "dns_timeout"); result.put("errorMessage", "DNS query timed out");
        } else if ("error".equals(ustatus)) {
            result.put("status", "error"); result.put("errorCode", dnsStr(udp, "errorCode")); result.put("errorMessage", dnsStr(udp, "errorMessage"));
        } else {
            resp = (byte[]) udp.get("data");
            if (resp.length >= 4 && (u16be(resp, 2) & 0x0200) != 0) {
                int remaining = (int) Math.max(100, timeoutMs - (nowMs() - t0));
                try {
                    resp = dnsTcpQuery(server, port, query, remaining);
                } catch (Throwable t) {
                    resp = null;
                    result.put("status", "error"); result.put("errorCode", "dns_error"); result.put("errorMessage", String.valueOf(t.getMessage()));
                }
            }
        }
        if (resp != null) {
            result.put("rawHex", hex(resp));
            try {
                parseDnsRecords(resp, id, result);
                int flags = u16be(resp, 2);
                int rcode = flags & 0x0f;
                result.put("rcode", Integer.valueOf(rcode)); result.put("rcodeName", rcodeName(rcode)); result.put("truncated", Boolean.valueOf((flags & 0x0200) != 0));
                if (rcode == 0) result.put("status", "ok");
                else if (rcode == 3) result.put("status", "nxdomain");
                else if (rcode == 2) result.put("status", "servfail");
                else if (rcode == 5) result.put("status", "refused");
                else result.put("status", "error");
                result.put("errorCode", ""); result.put("errorMessage", "");
            } catch (Throwable t) {
                result.put("status", "error"); result.put("errorCode", "dns_error"); result.put("errorMessage", String.valueOf(t.getMessage()));
            }
        }
        result.put("durationMs", Integer.valueOf((int) (nowMs() - t0)));
        return result;
    }

    private static byte[] dnsTcpQuery(String server, int port, byte[] query, int timeoutMs) throws Exception {
        Socket sock = connectTcp(server, port, timeoutMs);
        try {
            OutputStream os = sock.getOutputStream();
            byte[] framed = new byte[2 + query.length];
            framed[0] = (byte) ((query.length >> 8) & 0xff);
            framed[1] = (byte) (query.length & 0xff);
            System.arraycopy(query, 0, framed, 2, query.length);
            os.write(framed); os.flush();
            long deadline = nowMs() + timeoutMs;
            byte[] hdr = readExact(sock, 2, deadline);
            int len = u16be(hdr, 0);
            return readExact(sock, len, deadline);
        } finally { closeQuietly(sock); }
    }

    private static String handleDnsBulk(Map args) {
        long t0 = nowMs();
        String raw = argStr(args, "ns", "[]");
        List names = parseJsonStringArray(raw);
        if (names == null) return "ERR:invalid_names|names must be a JSON array";
        String rt = argStr(args, "rt", "A").trim().toUpperCase(Locale.ENGLISH);
        String mode = argStr(args, "rm", "dns").trim().toLowerCase(Locale.ENGLISH);
        if (!"dns".equals(mode) && !"system".equals(mode)) {
            return "ERR:invalid_resolver_mode|resolver_mode must be dns or system";
        }
        String serverRaw = argStr(args, "s", "").trim();
        String spRaw = argStr(args, "sp", "").trim();
        String server;
        int port;
        if ("system".equals(mode)) {
            port = spRaw.length() == 0 ? 0 : argInt(args, "sp", -1);
            if (serverRaw.length() > 0 || port != 0) {
                return "ERR:invalid_resolver_mode|server and server_port cannot be set when resolver_mode is system";
            }
            server = "";
            port = 0;
        } else {
            server = serverRaw.length() == 0 ? serverDefault() : serverRaw;
            port = spRaw.length() == 0 ? 53 : argInt(args, "sp", 53);
        }
        int timeout = Math.max(100, argInt(args, "t", 3000));
        StringBuilder items = new StringBuilder();
        int resolved = 0;
        for (int i = 0; i < names.size(); i++) {
            String name = (String) names.get(i);
            Map q = dnsQueryCore(name, rt, server, port, timeout, mode);
            if ("net_disabled".equals(q.get("errorCode"))) return "ERR:net_disabled|" + q.get("errorMessage");
            if ("ok".equals(q.get("status"))) resolved++;
            if (i > 0) items.append(',');
            items.append("{\"name\":");
            jstr(items, name);
            items.append(",\"status\":"); jstr(items, dnsStr(q, "status"));
            items.append(",\"rcode\":").append(dnsInt(q, "rcode"));
            items.append(",\"rcode_name\":"); jstr(items, dnsStr(q, "rcodeName"));
            items.append(",\"answers\":"); recordList(items, (List) q.get("answers"));
            if ("system".equals(mode)) {
                items.append(",\"addresses\":"); stringListJson(items, (List) q.get("addresses"));
                items.append(",\"address_count\":").append(dnsInt(q, "addressCount"));
            }
            items.append(",\"duration_ms\":").append(dnsInt(q, "durationMs"));
            if (dnsStr(q, "errorCode").length() > 0) { items.append(",\"error_code\":"); jstr(items, dnsStr(q, "errorCode")); }
            if (dnsStr(q, "errorMessage").length() > 0) { items.append(",\"error_message\":"); jstr(items, dnsStr(q, "errorMessage")); }
            items.append("}");
        }
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":\"dns_bulk\",\"record_type\":"); jstr(sb, rt);
        sb.append(",\"resolver_mode\":"); jstr(sb, mode);
        sb.append(",\"method\":"); jstr(sb, "system".equals(mode) ? "system_resolver" : "dns_udp");
        sb.append(",\"server\":"); jstr(sb, server);
        sb.append(",\"server_port\":").append(port);
        sb.append(",\"total\":").append(names.size());
        sb.append(",\"resolved\":").append(resolved);
        sb.append(",\"failed\":").append(names.size() - resolved);
        sb.append(",\"duration_ms\":").append(nowMs() - t0);
        sb.append(",\"results\":[").append(items).append("]}");
        return sb.toString();
    }

    private static List parseJsonStringArray(String raw) {
        List out = new ArrayList();
        int i = 0;
        int n = raw.length();
        while (i < n && Character.isWhitespace(raw.charAt(i))) i++;
        if (i >= n || raw.charAt(i) != '[') return null;
        i++;
        while (i < n) {
            while (i < n && Character.isWhitespace(raw.charAt(i))) i++;
            if (i < n && raw.charAt(i) == ']') return out;
            if (i >= n || raw.charAt(i) != '"') return null;
            i++;
            StringBuilder sb = new StringBuilder();
            boolean closed = false;
            while (i < n) {
                char c = raw.charAt(i++);
                if (c == '"') { closed = true; break; }
                if (c == '\\') {
                    if (i >= n) return null;
                    char e = raw.charAt(i++);
                    if (e == '"' || e == '\\' || e == '/') sb.append(e);
                    else if (e == 'b') sb.append('\b');
                    else if (e == 'f') sb.append('\f');
                    else if (e == 'n') sb.append('\n');
                    else if (e == 'r') sb.append('\r');
                    else if (e == 't') sb.append('\t');
                    else if (e == 'u' && i + 4 <= n) {
                        try { sb.append((char) Integer.parseInt(raw.substring(i, i + 4), 16)); } catch (Throwable ignored) {}
                        i += 4;
                    } else sb.append(e);
                } else sb.append(c);
            }
            if (!closed) return null;
            out.add(sb.toString());
            while (i < n && Character.isWhitespace(raw.charAt(i))) i++;
            if (i < n && raw.charAt(i) == ',') { i++; continue; }
            if (i < n && raw.charAt(i) == ']') return out;
            return null;
        }
        return null;
    }

    private static Map newUdpOutcome() {
        Map m = new HashMap();
        m.put("status", "error"); m.put("data", new byte[0]); m.put("source", ""); m.put("errorCode", ""); m.put("errorMessage", "");
        return m;
    }

    private static Map udpExchange(String host, int port, byte[] payload, int timeoutMs, boolean expectResponse) {
        Map out = newUdpOutcome();
        DatagramSocket sock = null;
        try {
            InetAddress addr = InetAddress.getByName(host);
            sock = new DatagramSocket();
            sock.setSoTimeout(timeoutMs);
            if (payload.length == 0) {
                sock.send(new DatagramPacket(payload, 0, addr, port));
            } else {
                sock.connect(addr, port);
                sock.send(new DatagramPacket(payload, payload.length));
            }
            if (!expectResponse) {
                out.put("status", "sent");
                return out;
            }
            byte[] buf = new byte[65536];
            DatagramPacket recv = new DatagramPacket(buf, buf.length);
            sock.receive(recv);
            out.put("data", slice(buf, 0, recv.getLength()));
            if (recv.getAddress() != null) out.put("source", recv.getAddress().getHostAddress() + ":" + recv.getPort());
            out.put("status", "responded");
        } catch (PortUnreachableException e) {
            out.put("status", "error"); out.put("errorCode", "port_unreachable"); out.put("errorMessage", String.valueOf(e.getMessage()));
        } catch (SocketTimeoutException e) {
            out.put("status", "no_response"); out.put("errorCode", "timeout"); out.put("errorMessage", "no UDP response received before timeout");
        } catch (Throwable t) {
            out.put("status", "error");
            String msg = String.valueOf(t.getMessage());
            String low = msg.toLowerCase(Locale.ENGLISH);
            String code = "udp_error";
            if (t instanceof UnknownHostException) code = "resolve_failed";
            else if (low.indexOf("permission") >= 0) code = "net_disabled";
            out.put("errorCode", code);
            out.put("errorMessage", describe(t));
        } finally { if (sock != null) try { sock.close(); } catch (Throwable ignored) {} }
        return out;
    }

    private static String handleUdpProbe(Map args) {
        String host = argStr(args, "h", "").trim();
        int port = argInt(args, "p", 0);
        String ph = argStr(args, "ph", "").trim();
        boolean expectResponse = argBool(args, "er", true);
        int timeout = Math.max(50, argInt(args, "t", 1500));
        int maxBytes = Math.max(64, Math.min(65536, argInt(args, "m", 4096)));
        if (host.length() == 0) return "ERR:invalid_host|host is required";
        if (port < 1 || port > 65535) return "ERR:invalid_port|port is required";
        byte[] payload;
        try { payload = ph.length() == 0 ? new byte[0] : hexDecode(ph); }
        catch (Throwable t) { return "ERR:invalid_payload|payload hex is invalid"; }
        long t0 = nowMs();
        Map u = udpExchange(host, port, payload, timeout, expectResponse);
        String ustatus = dnsStr(u, "status");
        if ("error".equals(ustatus) && "net_disabled".equals(dnsStr(u, "errorCode"))) return "ERR:net_disabled|" + dnsStr(u, "errorMessage");
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":\"udp_probe\",\"host\":"); jstr(sb, host);
        sb.append(",\"port\":").append(port);
        sb.append(",\"status\":"); jstr(sb, ustatus);
        sb.append(",\"expect_response\":").append(expectResponse ? "true" : "false");
        sb.append(",\"response_received\":").append("responded".equals(ustatus) ? "true" : "false");
        sb.append(",\"sent_hex\":"); jstr(sb, hex(payload));
        sb.append(",\"sent_bytes\":").append(payload.length);
        if ("responded".equals(ustatus)) {
            byte[] rawData = (byte[]) u.get("data");
            byte[] data = slice(rawData, 0, Math.min(maxBytes, rawData.length));
            sb.append(",\"response_hex\":"); jstr(sb, hex(data));
            sb.append(",\"response_base64\":"); jstr(sb, base64(data));
            String text = "";
            try { text = new String(data, "UTF-8"); } catch (Throwable ignored) {}
            sb.append(",\"response_text\":"); jstr(sb, text);
            sb.append(",\"response_bytes\":").append(data.length);
            if (dnsStr(u, "source").length() > 0) { sb.append(",\"source\":"); jstr(sb, dnsStr(u, "source")); }
        } else if ("sent".equals(ustatus)) {
            sb.append(",\"response_hex\":\"\",\"response_base64\":\"\",\"response_text\":\"\",\"response_bytes\":0");
        } else if ("no_response".equals(ustatus)) {
            sb.append(",\"response_hex\":\"\",\"response_base64\":\"\",\"response_text\":\"\",\"response_bytes\":0");
            sb.append(",\"error_code\":\"timeout\",\"error_message\":");
            jstr(sb, dnsStr(u, "errorMessage"));
        } else {
            sb.append(",\"response_hex\":\"\",\"response_base64\":\"\",\"response_text\":\"\",\"response_bytes\":0");
            sb.append(",\"error_code\":"); jstr(sb, dnsStr(u, "errorCode"));
            sb.append(",\"error_message\":"); jstr(sb, dnsStr(u, "errorMessage"));
        }
        sb.append(",\"service\":"); jstr(sb, udpService(port));
        sb.append(",\"duration_ms\":").append(nowMs() - t0).append("}");
        return sb.toString();
    }

    private static String handleTcpProbe(Map args) {
        String host = argStr(args, "h", "").trim();
        int port = argInt(args, "p", 0);
        String ph = argStr(args, "ph", "");
        boolean readResponse = argBool(args, "rr", true);
        int timeoutMs = Math.max(100, Math.min(15000, argInt(args, "t", 3000)));
        int maxBytes = Math.max(64, Math.min(65536, argInt(args, "m", 8192)));
        if (host.length() == 0) return "ERR:invalid_host|host is required";
        if (port < 1 || port > 65535) return "ERR:invalid_port|port is required";
        byte[] payload;
        try { payload = ph.length() == 0 ? new byte[0] : hexDecode(ph); }
        catch (Throwable t) { return "ERR:invalid_payload|payload hex is invalid"; }
        if (payload.length > MAX_TCP_PAYLOAD_BYTES) {
            return "ERR:invalid_payload|payload exceeds maximum (" + MAX_TCP_PAYLOAD_BYTES + " bytes)";
        }
        long t0 = nowMs();
        long deadline = t0 + (long) timeoutMs;
        String status = "error";
        boolean reachable = false;
        boolean connected = false;
        long latency = 0;
        String localAddress = "";
        String errCode = "";
        String errMsg = "";
        byte[] response = new byte[0];
        boolean responseTruncated = false;
        Socket sock = new Socket();
        try {
            try {
                InetAddress addr = InetAddress.getByName(host);
                sock.connect(new InetSocketAddress(addr, port), timeoutMs);
                connected = true;
            } catch (Throwable t) {
                status = tcpFailureStatus(t);
                errCode = tcpFailureCode(t);
                errMsg = describe(t);
                latency = nowMs() - t0;
            }
            if (connected) {
                status = "connected";
                reachable = true;
                latency = nowMs() - t0;
                try {
                    InetAddress la = sock.getLocalAddress();
                    int lp = sock.getLocalPort();
                    if (la != null && lp > 0) {
                        String addrText = la.getHostAddress();
                        if (addrText != null && addrText.length() > 0) localAddress = addrText + ":" + lp;
                    }
                } catch (Throwable ignored) {}
                boolean writeOk = true;
                if (payload.length > 0) {
                    try {
                        OutputStream os = sock.getOutputStream();
                        os.write(payload);
                        os.flush();
                    } catch (Throwable wt) {
                        writeOk = false;
                        errCode = "write_failed";
                        errMsg = describe(wt);
                    }
                }
                if (writeOk && readResponse) {
                    long remaining = deadline - nowMs();
                    if (remaining <= 0) {
                        errCode = "read_timeout";
                        errMsg = "timed out waiting for response after " + timeoutMs + " ms";
                    } else {
                        Object[] readResult = readTcpResponse(sock, maxBytes, deadline, timeoutMs);
                        response = (byte[]) readResult[0];
                        responseTruncated = ((Boolean) readResult[1]).booleanValue();
                        String rc = (String) readResult[2];
                        String rm = (String) readResult[3];
                        if (rc.length() > 0) {
                            errCode = rc;
                            errMsg = rm;
                        }
                    }
                }
            }
        } finally {
            closeQuietly(sock);
        }
        long duration = nowMs() - t0;
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":\"tcp_probe\",\"host\":"); jstr(sb, host);
        sb.append(",\"port\":").append(port);
        sb.append(",\"status\":"); jstr(sb, status);
        sb.append(",\"reachable\":").append(reachable ? "true" : "false");
        sb.append(",\"connected\":").append(connected ? "true" : "false");
        sb.append(",\"latency_ms\":").append(latency);
        sb.append(",\"local_address\":"); jstr(sb, localAddress);
        sb.append(",\"sent_hex\":"); jstr(sb, hex(payload));
        sb.append(",\"sent_bytes\":").append(payload.length);
        sb.append(",\"read_response\":").append(readResponse ? "true" : "false");
        sb.append(",\"response_hex\":"); jstr(sb, hex(response));
        sb.append(",\"response_base64\":"); jstr(sb, base64(response));
        sb.append(",\"response_text\":"); jstr(sb, decodeUtf8(response));
        sb.append(",\"response_bytes\":").append(response.length);
        sb.append(",\"response_truncated\":").append(responseTruncated ? "true" : "false");
        sb.append(",\"duration_ms\":").append(duration);
        if (errCode.length() > 0) { sb.append(",\"error_code\":"); jstr(sb, errCode); }
        if (errMsg.length() > 0) { sb.append(",\"error_message\":"); jstr(sb, errMsg); }
        sb.append("}");
        return sb.toString();
    }

    private static Object[] readTcpResponse(Socket sock, int maxBytes, long deadlineMs, int timeoutMs) {
        ByteArrayOutputStream collected = new ByteArrayOutputStream();
        boolean truncated = false;
        String errCode = "";
        String errMsg = "";
        try {
            InputStream in = sock.getInputStream();
            byte[] buf = new byte[4096];
            while (collected.size() < maxBytes) {
                long rem = deadlineMs - nowMs();
                if (rem <= 0) {
                    if (collected.size() == 0) {
                        errCode = "read_timeout";
                        errMsg = "timed out waiting for response after " + timeoutMs + " ms";
                    }
                    break;
                }
                sock.setSoTimeout((int) Math.max(1L, Math.min(rem, 60000L)));
                int want = Math.min(buf.length, maxBytes - collected.size());
                int r;
                try {
                    r = in.read(buf, 0, want);
                } catch (SocketTimeoutException ste) {
                    if (collected.size() == 0) {
                        errCode = "read_timeout";
                        errMsg = "timed out waiting for response after " + timeoutMs + " ms";
                    }
                    break;
                } catch (Throwable rt) {
                    errCode = "read_failed";
                    errMsg = describe(rt);
                    break;
                }
                if (r <= 0) break;
                collected.write(buf, 0, r);
                if (collected.size() >= maxBytes) {
                    truncated = true;
                    break;
                }
            }
        } catch (Throwable t) {
            errCode = "read_failed";
            errMsg = describe(t);
        }
        return new Object[] { collected.toByteArray(), Boolean.valueOf(truncated), errCode, errMsg };
    }

    private static String handleIcmpProbe(Map args) {
        String host = argStr(args, "h", "").trim();
        int timeoutMs = Math.max(100, Math.min(15000, argInt(args, "t", 3000)));
        if (host.length() == 0) return "ERR:invalid_host|host is required";
        long t0 = nowMs();
        String osLow = System.getProperty("os.name", "").toLowerCase(Locale.ENGLISH);
        int seconds = (timeoutMs + 999) / 1000;
        if (seconds < 1) seconds = 1;
        String[] cmd;
        if (osLow.indexOf("windows") >= 0) {
            cmd = new String[] { "ping", "-n", "1", "-w", String.valueOf(timeoutMs), host };
        } else if (osLow.indexOf("mac") >= 0 || osLow.indexOf("darwin") >= 0 || osLow.indexOf("bsd") >= 0) {
            cmd = new String[] { "ping", "-c", "1", "-t", String.valueOf(seconds), host };
        } else {
            cmd = new String[] { "ping", "-c", "1", "-W", String.valueOf(seconds), host };
        }
        Process proc = null;
        ByteArrayOutputStream captured = new ByteArrayOutputStream();
        int exit = Integer.MIN_VALUE;
        boolean haveExit = false;
        boolean timedOut = false;
        boolean started = false;
        boolean pingFailed = false;
        String pingErr = "";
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
                        haveExit = true;
                        break;
                    } catch (IllegalThreadStateException running) {}
                    if (System.currentTimeMillis() >= deadline) {
                        timedOut = true;
                        break;
                    }
                    try { Thread.sleep(15L); } catch (InterruptedException ie) {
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
                            proc.exitValue();
                            break;
                        } catch (IllegalThreadStateException running) {}
                        try { Thread.sleep(10L); } catch (InterruptedException ie2) {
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
                    pingFailed = true;
                    pingErr = describe(t);
                }
            }
            if (!started) {
                return icmpFallbackJson(host, timeoutMs, t0);
            }
            if (pingFailed) {
                long elapsed = nowMs() - t0;
                return icmpJson(host, "error", false, "system_ping", "", false, -1, false, elapsed, elapsed, "ping_failed", pingErr);
            }
            byte[] raw = captured.toByteArray();
            String output = decodeUtf8(raw).trim();
            boolean outputTruncated = false;
            if (output.length() > MAX_PING_OUTPUT_CHARS) {
                output = output.substring(0, MAX_PING_OUTPUT_CHARS);
                outputTruncated = true;
            }
            String lower = output.toLowerCase(Locale.ENGLISH);
            long elapsed = nowMs() - t0;
            if (!timedOut && pingSucceeded(exit, lower)) {
                return icmpJson(host, "reachable", true, "system_ping", output, outputTruncated,
                    exit, haveExit && !timedOut, elapsed, elapsed, "", "");
            }
            if (timedOut) {
                return icmpJson(host, "timeout", false, "system_ping", output, outputTruncated,
                    exit, false, elapsed, elapsed, "timeout", "ping did not complete within " + timeoutMs + " ms");
            }
            if (pingOutputResolveFailure(lower) || hostUnresolvable(host)) {
                String msg = output.length() > 0 ? cap(output, 400) : "host could not be resolved";
                return icmpJson(host, "resolve_failed", false, "system_ping", output, outputTruncated,
                    exit, haveExit, elapsed, elapsed, "resolve_failed", msg);
            }
            String msg = output.length() > 0 ? cap(output, 400) : (haveExit ? "ping exit code " + exit : "ping failed");
            return icmpJson(host, "unreachable", false, "system_ping", output, outputTruncated,
                exit, haveExit, elapsed, elapsed, "unreachable", msg);
        } finally {
            cleanupProcess(proc);
        }
    }

    private static String icmpFallbackJson(String host, int timeoutMs, long overallT0) {
        long fbStart = nowMs();
        String method = "inetaddress_isreachable";
        InetAddress addr;
        try {
            addr = InetAddress.getByName(host);
        } catch (Throwable t) {
            long elapsed = nowMs() - fbStart;
            return icmpJson(host, "resolve_failed", false, method, "", false, -1, false, elapsed, nowMs() - overallT0,
                "resolve_failed", describe(t));
        }
        boolean reached = false;
        Throwable err = null;
        try {
            reached = addr.isReachable(timeoutMs);
        } catch (Throwable t) {
            err = t;
        }
        long latency = nowMs() - fbStart;
        long duration = nowMs() - overallT0;
        if (reached) {
            return icmpJson(host, "reachable", true, method, "", false, -1, false, latency, duration, "", "");
        }
        if (err != null) {
            return icmpJson(host, "error", false, method, cap(describe(err), MAX_PING_OUTPUT_CHARS), false,
                -1, false, latency, duration, "probe_failed", describe(err));
        }
        return icmpJson(host, "unreachable", false, method, "", false, -1, false, latency, duration,
            "unreachable", "host did not respond to isReachable within " + timeoutMs + " ms");
    }

    private static String icmpJson(String host, String status, boolean reachable, String method,
                                   String output, boolean outputTruncated, int exitCode, boolean includeExit,
                                   long latencyMs, long durationMs, String errCode, String errMsg) {
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":\"icmp_probe\",\"host\":"); jstr(sb, host);
        sb.append(",\"status\":"); jstr(sb, status);
        sb.append(",\"reachable\":").append(reachable ? "true" : "false");
        sb.append(",\"method\":"); jstr(sb, method);
        sb.append(",\"output\":"); jstr(sb, output);
        sb.append(",\"output_truncated\":").append(outputTruncated ? "true" : "false");
        if (includeExit) { sb.append(",\"exit_code\":").append(exitCode); }
        sb.append(",\"latency_ms\":").append(latencyMs);
        sb.append(",\"duration_ms\":").append(durationMs);
        if (errCode.length() > 0) { sb.append(",\"error_code\":"); jstr(sb, errCode); }
        if (errMsg.length() > 0) { sb.append(",\"error_message\":"); jstr(sb, errMsg); }
        sb.append("}");
        return sb.toString();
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
                    try { Thread.sleep(10L); } catch (InterruptedException ie) {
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
            try { Thread.sleep(10L); } catch (InterruptedException ie) {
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

    private static String tcpFailureKind(Throwable t) {
        if (t instanceof SocketTimeoutException) return "timeout";
        if (t instanceof UnknownHostException) return "resolve_failed";
        if (t instanceof SecurityException) return "permission_denied";
        if (t instanceof NoRouteToHostException) return "no_route";
        String low = "";
        try { low = String.valueOf(t.getMessage()).toLowerCase(Locale.ENGLISH); } catch (Throwable ignored) {}
        if (low.indexOf("timed out") >= 0 || low.indexOf("timeout") >= 0) return "timeout";
        if (low.indexOf("unknown host") >= 0 || low.indexOf("name or service not known") >= 0
                || low.indexOf("nodename nor servname") >= 0 || low.indexOf("no such host") >= 0
                || low.indexOf("temporary failure in name resolution") >= 0) return "resolve_failed";
        if (t instanceof ConnectException || low.indexOf("refused") >= 0) return "refused";
        if (low.indexOf("permission denied") >= 0 || low.indexOf("operation not permitted") >= 0) return "permission_denied";
        if (low.indexOf("no route") >= 0 || low.indexOf("network is unreachable") >= 0
                || low.indexOf("host is down") >= 0 || low.indexOf("network is down") >= 0) return "no_route";
        if (t instanceof SocketException) return "connect_failed";
        return "connect_failed";
    }

    private static String tcpFailureStatus(Throwable t) {
        String kind = tcpFailureKind(t);
        if ("refused".equals(kind)) return "refused";
        if ("timeout".equals(kind)) return "timeout";
        if ("resolve_failed".equals(kind)) return "resolve_failed";
        return "error";
    }

    private static String tcpFailureCode(Throwable t) {
        String kind = tcpFailureKind(t);
        if ("refused".equals(kind)) return "connection_refused";
        return kind;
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

    private static String formatGuid(byte[] b) {
        if (b.length < 16) return "";
        String h = hex(b);
        String d1 = h.substring(6, 8) + h.substring(4, 6) + h.substring(2, 4) + h.substring(0, 2);
        String d2 = h.substring(10, 12) + h.substring(8, 10);
        String d3 = h.substring(14, 16) + h.substring(12, 14);
        String d4 = h.substring(16, 20);
        String d5 = h.substring(20, 32);
        return (d1 + "-" + d2 + "-" + d3 + "-" + d4 + "-" + d5).toUpperCase();
    }

    private static String filetimeToIso(byte[] b, int off) {
        if (b.length < off + 8) return "";
        long lo = u32beLE(b, off);
        long hi = u32beLE(b, off + 4);
        long v = hi * 4294967296L + lo;
        long ms = v / 10000L - 11644473600000L;
        if (ms < 0) return "";
        SimpleDateFormat sdf = new SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'");
        sdf.setTimeZone(TimeZone.getTimeZone("GMT"));
        return sdf.format(new Date(ms));
    }

    private static byte[] smb2NegotiateRequest() {
        byte[] body = new byte[36 + 8];
        le16(body, 0, 36);
        le16(body, 2, 4);
        le16(body, 4, 1);
        for (int i = 0; i < 16; i++) body[8 + i] = (byte) ('G' + (i % 10));
        le16(body, 36, 0x0202);
        le16(body, 38, 0x0210);
        le16(body, 40, 0x0300);
        le16(body, 42, 0x0302);
        byte[] header = new byte[64];
        header[0] = (byte) 0xfe; header[1] = 'S'; header[2] = 'M'; header[3] = 'B';
        le16(header, 4, 64);
        le16(header, 6, 0);
        le32(header, 8, 0);
        le16(header, 12, 0);
        le16(header, 14, 1);
        return netbiosFrame(cat(header, body));
    }

    private static byte[] smb1NegotiateRequest(int mid) {
        byte[] d1 = bytesLatin1("\u0002NT LM 0.12\u0000");
        byte[] d2 = bytesLatin1("\u0002LANMAN2.1\u0000");
        byte[] bytes = cat(d1, d2);
        byte[] h = smb1Header(0x72, 0, 0x18, 0xc853, 0, 0, mid);
        return netbiosFrame(cat(h, new byte[] {0}, le16Bytes(bytes.length), bytes));
    }

    private static byte[] smb1Header(int cmd, long status, int flags, int flags2, int tid, int uid, int mid) {
        byte[] h = new byte[32];
        h[0] = (byte) 0xff; h[1] = 'S'; h[2] = 'M'; h[3] = 'B';
        h[4] = (byte) cmd;
        le32(h, 5, status);
        h[9] = (byte) flags;
        le16(h, 10, flags2);
        le16(h, 24, tid);
        le16(h, 28, uid);
        le16(h, 30, mid);
        return h;
    }

    private static String[] parseSmb1Negotiate(byte[] payload) {
        if (payload.length < 33 || payload[0] != (byte) 0xff || payload[1] != 'S' || payload[2] != 'M' || payload[3] != 'B') return null;
        if ((payload[4] & 0xff) != 0x72) return null;
        long status = u32le(payload, 5);
        String[] out = new String[] { String.valueOf(status), "-1", "0", "0", "" };
        if ((payload[32] & 0xff) == 17 && payload.length >= 67) {
            int p = 33;
            out[1] = String.valueOf(u16le(payload, p));
            out[2] = String.valueOf(u16le(payload, p + 2));
            out[3] = String.valueOf(u32le(payload, p + 18));
            byte[] ft = slice(payload, p + 22, 8);
            out[4] = filetimeToIso(ft, 0);
        }
        return out;
    }

    private static String handleSmbProbe(Map args) {
        long t0 = nowMs();
        String host = argStr(args, "h", "").trim();
        int port = argInt(args, "p", 445);
        int timeout = Math.max(100, Math.min(15000, argInt(args, "t", 3000)));
        StringBuilder ev = new StringBuilder();
        String status = "error";
        String smbVersion = ""; String dialect = ""; int dialectId = 0;
        boolean signingEnabled = false; boolean signingRequired = false;
        String smbStatusHex = ""; long smbStatus = 0;
        String serverGuid = ""; long caps = 0; long maxTrans = 0; long maxRead = 0; long maxWrite = 0;
        String serverTime = ""; String secBlobHex = "";
        byte[] req2 = smb2NegotiateRequest();
        byte[] resp2 = null;
        String lastCode = ""; String lastMsg = "";
        Object[] ex = tcpNetbiosExchange(host, port, req2, timeout);
        if (((Boolean) ex[0]).booleanValue()) {
            resp2 = (byte[]) ex[1];
            byte[] payload = slice(resp2, 4, resp2.length - 4);
            if (payload.length >= 64 && payload[0] == (byte) 0xfe && payload[1] == 'S' && payload[2] == 'M' && payload[3] == 'B') {
                smbStatus = u32le(payload, 8);
                smbStatusHex = "0x" + pad8Hex(smbStatus);
                if (payload.length >= 64 + 64) {
                    byte[] body = slice(payload, 64, payload.length - 64);
                    if (u16le(body, 0) == 65) {
                        int secMode = u16le(body, 2);
                        signingEnabled = (secMode & 1) != 0;
                        signingRequired = (secMode & 2) != 0;
                        dialectId = u16le(body, 4);
                        dialect = dialectName(dialectId);
                        serverGuid = formatGuid(slice(body, 8, 16));
                        caps = u32le(body, 24);
                        maxTrans = u32le(body, 28); maxRead = u32le(body, 32); maxWrite = u32le(body, 36);
                        serverTime = filetimeToIso(body, 40);
                        int secOff = u16le(body, 56); int secLen = u16le(body, 58);
                        if (secOff >= 64 && secLen > 0 && secOff + secLen <= payload.length) {
                            secBlobHex = hexRange(payload, secOff, secLen);
                        }
                    }
                }
                smbVersion = dialectId >= 0x0300 ? "SMB3" : "SMB2";
                status = smbStatus == 0 ? "ok" : "no_smb";
                appendEv(ev, "SMB2 NEGOTIATE status=" + smbStatusHex);
                if (dialect.length() > 0) appendEv(ev, "dialect=" + dialect);
                appendEv(ev, "signing_enabled=" + signingEnabled);
                appendEv(ev, "signing_required=" + signingRequired);
                if (secBlobHex.length() > 0) appendEv(ev, "security_blob_bytes=" + (secBlobHex.length() / 2));
                if ("ok".equals(status)) {
                    return smbResultJson("smb_probe", host, port, status, signingEnabled, signingRequired, ev, t0, hex(req2), hex(resp2),
                        smbVersion, dialect, dialectId, smbStatusHex, serverGuid, caps, maxTrans, maxRead, maxWrite, serverTime, secBlobHex, "", "");
                }
            }
        } else {
            lastCode = (String) ex[2]; lastMsg = (String) ex[3];
            if ("net_disabled".equals(lastCode)) return "ERR:net_disabled|" + lastMsg;
        }
        if (lastCode.length() == 0) {
            byte[] req1 = smb1NegotiateRequest(1);
            Object[] ex1 = tcpNetbiosExchange(host, port, req1, timeout);
            if (((Boolean) ex1[0]).booleanValue()) {
                byte[] resp1 = (byte[]) ex1[1];
                String[] p1 = parseSmb1Negotiate(slice(resp1, 4, resp1.length - 4));
                if (p1 != null) {
                    long st = Long.parseLong(p1[0]);
                    String statusHex = "0x" + pad8Hex(st & 0xffffffffL);
                    status = st == 0 ? "ok" : "no_smb";
                    signingEnabled = (Integer.parseInt(p1[2]) & 1) != 0;
                    signingRequired = (Integer.parseInt(p1[2]) & 2) != 0;
                    int di = Integer.parseInt(p1[1]);
                    appendEv(ev, "SMB1 NEGOTIATE status=" + statusHex);
                    appendEv(ev, "dialect_index=" + di);
                    return smbResultJson("smb_probe", host, port, status, signingEnabled, signingRequired, ev, t0, hex(req1), hex(resp1),
                        "SMB1", "NT LM 0.12", 0x0101, statusHex, "", Long.parseLong(p1[3]), 0, 0, 0, p1[4], "", "", "");
                }
                status = "no_smb";
                appendEv(ev, "service responded but did not return an SMB negotiate response");
            } else {
                lastCode = (String) ex1[2]; lastMsg = (String) ex1[3];
                if ("net_disabled".equals(lastCode)) return "ERR:net_disabled|" + lastMsg;
            }
        }
        String errCode = ""; String errMsg = "";
        if (lastCode.length() > 0) {
            if ("timeout".equals(lastCode)) { status = "timeout"; errCode = "timeout"; }
            else if ("refused".equals(lastCode)) { status = "refused"; errCode = "connection_refused"; }
            else { status = "error"; errCode = "socket_error"; }
            errMsg = lastMsg;
        }
        return smbResultJson("smb_probe", host, port, status, signingEnabled, signingRequired, ev, t0, hex(req2),
            resp2 == null ? "" : hex(resp2), smbVersion, dialect, dialectId, smbStatusHex, serverGuid, caps, maxTrans, maxRead, maxWrite, serverTime, secBlobHex, errCode, errMsg);
    }

    private static String smbResultJson(String action, String host, int port, String status, boolean sigEn, boolean sigReq,
            StringBuilder ev, long t0, String reqHex, String respHex, String smbVersion, String dialect, int dialectId,
            String smbStatusHex, String serverGuid, long caps, long maxTrans, long maxRead, long maxWrite, String serverTime,
            String secBlobHex, String errCode, String errMsg) {
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":"); jstr(sb, action);
        sb.append(",\"host\":"); jstr(sb, host);
        sb.append(",\"port\":").append(port);
        sb.append(",\"status\":"); jstr(sb, status);
        sb.append(",\"request_hex\":"); jstr(sb, reqHex);
        sb.append(",\"response_hex\":"); jstr(sb, respHex);
        if (smbVersion.length() > 0) {
            sb.append(",\"smb_version\":"); jstr(sb, smbVersion);
            sb.append(",\"dialect\":"); jstr(sb, dialect);
            sb.append(",\"dialect_id\":").append(dialectId);
            sb.append(",\"smb_status\":").append(smbStatusHex.isEmpty() ? "0" : String.valueOf(parseHexLong(smbStatusHex)));
            sb.append(",\"smb_status_hex\":"); jstr(sb, smbStatusHex);
            sb.append(",\"server_guid\":"); jstr(sb, serverGuid);
            sb.append(",\"capabilities\":").append(caps);
            sb.append(",\"max_transact_size\":").append(maxTrans);
            sb.append(",\"max_read_size\":").append(maxRead);
            sb.append(",\"max_write_size\":").append(maxWrite);
            sb.append(",\"server_time\":"); jstr(sb, serverTime);
            sb.append(",\"security_blob_hex\":"); jstr(sb, secBlobHex);
        }
        sb.append(",\"signing_enabled\":").append(sigEn ? "true" : "false");
        sb.append(",\"signing_required\":").append(sigReq ? "true" : "false");
        sb.append(",\"evidence\":["); jstrItems(sb, ev.toString().split("\n")); sb.append("]");
        if (errCode.length() > 0) { sb.append(",\"error_code\":"); jstr(sb, errCode); }
        if (errMsg.length() > 0) { sb.append(",\"error_message\":"); jstr(sb, errMsg); }
        sb.append(",\"duration_ms\":").append(nowMs() - t0).append("}");
        return sb.toString();
    }

    private static long parseHexLong(String s) {
        try { return Long.parseLong(s.substring(2), 16); } catch (Throwable t) { return 0; }
    }

    private static void appendEv(StringBuilder ev, String s) {
        if (ev.length() > 0) ev.append('\n');
        ev.append(s);
    }

    private static String dialectName(int id) {
        if (id == 0x0202) return "SMB 2.0.2";
        if (id == 0x0210) return "SMB 2.1";
        if (id == 0x0300) return "SMB 3.0";
        if (id == 0x0302) return "SMB 3.0.2";
        if (id == 0x0311) return "SMB 3.1.1";
        if (id == 0x02ff) return "SMB 2.???";
        return "0x" + pad4Hex(id);
    }

    private static String pad4Hex(int v) {
        String h = Integer.toHexString(v);
        while (h.length() < 4) h = "0" + h;
        return h;
    }

    private static String pad8Hex(long v) {
        String h = Long.toHexString(v);
        while (h.length() < 8) h = "0" + h;
        if (h.length() > 8) h = h.substring(h.length() - 8);
        return h;
    }

    private static byte[] buildNbstatQuery(int tid) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        writeBe16(out, tid); writeBe16(out, 0); writeBe16(out, 1); writeBe16(out, 0); writeBe16(out, 0); writeBe16(out, 0);
        out.write(32);
        byte[] name16 = new byte[16];
        name16[0] = 0x2a;
        for (int i = 0; i < 16; i++) {
            int b = name16[i] & 0xff;
            out.write(0x41 + ((b >> 4) & 0x0f));
            out.write(0x41 + (b & 0x0f));
        }
        out.write(0);
        out.write(0); out.write(0x21); out.write(0); out.write(1);
        return out.toByteArray();
    }

    private static String handleNetbiosProbe(Map args) {
        long t0 = nowMs();
        String host = argStr(args, "h", "").trim();
        int port = argInt(args, "p", 137);
        int timeout = Math.max(100, Math.min(15000, argInt(args, "t", 2500)));
        int tid = RND.nextInt(65536);
        byte[] query = buildNbstatQuery(tid);
        Map u = udpExchange(host, port, query, timeout, true);
        String ustatus = dnsStr(u, "status");
        if ("error".equals(ustatus) && "net_disabled".equals(dnsStr(u, "errorCode"))) return "ERR:net_disabled|" + dnsStr(u, "errorMessage");
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":\"netbios_probe\",\"host\":"); jstr(sb, host);
        sb.append(",\"port\":").append(port);
        sb.append(",\"request_hex\":"); jstr(sb, hex(query));
        String status = "error";
        String errCode = ""; String errMsg = "";
        String namesJson = "[]";
        int nameCount = 0;
        String mac = "";
        String primaryName = ""; String workgroup = "";
        String flagsStr = ""; String tidStr = ""; String sourceIp = "";
        List stats = new ArrayList();
        if ("responded".equals(ustatus)) {
            try {
                byte[] buf = (byte[]) u.get("data");
                if (buf.length < 12) throw new Exception("NetBIOS response too short");
                int rtid = u16be(buf, 0); int flags = u16be(buf, 2); int qd = u16be(buf, 4); int an = u16be(buf, 6);
                if ((flags & 0x8000) == 0) throw new Exception("NetBIOS packet is not a response");
                if (rtid != tid) throw new Exception("NetBIOS transaction id mismatch");
                if (an < 1) throw new Exception("NetBIOS response contains no answers");
                int off = 12;
                for (int i = 0; i < qd; i++) { String[] qn = readDnsName(buf, off); off = Integer.parseInt(qn[1]) + 4; }
                StringBuilder namesSb = new StringBuilder();
                int count = 0;
                for (int i = 0; i < an; i++) {
                    String[] rn = readDnsName(buf, off); off = Integer.parseInt(rn[1]);
                    if (off + 10 > buf.length) throw new Exception("truncated NetBIOS answer");
                    int type = u16be(buf, off); int cls = u16be(buf, off + 2); int rdlen = u16be(buf, off + 8);
                    off += 10;
                    if (off + rdlen > buf.length) throw new Exception("truncated NetBIOS rdata");
                    if (type == 0x21 && cls == 1 && rdlen >= 1) {
                        int p = off;
                        int ncount = buf[p++] & 0xff;
                        for (int n = 0; n < ncount; n++) {
                            if (p + 18 > off + rdlen) break;
                            String rawName = rtrimBytes(new String(buf, p, 15, "ISO-8859-1"));
                            int suffix = buf[p + 15] & 0xff;
                            int nflags = u16be(buf, p + 16);
                            boolean group = (nflags & 0x8000) != 0;
                            if (count > 0) namesSb.append(',');
                            namesSb.append("{\"name\":"); jstr(namesSb, rawName);
                            namesSb.append(",\"suffix\":").append(suffix);
                            namesSb.append(",\"flags\":").append(nflags);
                            namesSb.append(",\"group\":").append(group ? "true" : "false").append("}");
                            if (primaryName.length() == 0 && !group && suffix == 0) primaryName = rawName;
                            if (workgroup.length() == 0 && group && suffix == 0) workgroup = rawName;
                            if (primaryName.length() == 0 && !group && count > 0) {
                            }
                            if (group && workgroup.length() == 0) workgroup = rawName;
                            if (!group && primaryName.length() == 0) primaryName = rawName;
                            count++;
                            p += 18;
                        }
                        if (p + 6 <= off + rdlen) {
                            byte[] macB = slice(buf, p, 6); p += 6;
                            mac = hex(macB);
                            StringBuilder msb = new StringBuilder();
                            for (int mi = 0; mi < 6; mi++) { if (mi > 0) msb.append(':'); msb.append(mac.substring(mi * 2, mi * 2 + 2)); }
                            mac = msb.toString();
                            while (p + 4 <= off + rdlen) { stats.add(String.valueOf(u32be(buf, p))); p += 4; }
                        }
                    }
                    off += rdlen;
                }
                namesJson = namesSb.length() == 0 ? "[]" : ("[" + namesSb.toString() + "]");
                nameCount = count;
                flagsStr = String.valueOf(flags); tidStr = String.valueOf(rtid);
                sourceIp = dnsStr(u, "source");
                status = "ok";
            } catch (Throwable t) {
                status = "error"; errCode = "netbios_error"; errMsg = String.valueOf(t.getMessage());
            }
        } else if ("no_response".equals(ustatus)) {
            status = "timeout"; errCode = "timeout"; errMsg = "NetBIOS node status query timed out";
        } else {
            String uCode = dnsStr(u, "errorCode");
            status = "error";
            errCode = ("port_unreachable".equals(uCode) || "resolve_failed".equals(uCode)) ? uCode : "netbios_error";
            errMsg = dnsStr(u, "errorMessage");
        }
        sb.append(",\"response_hex\":"); jstr(sb, "responded".equals(ustatus) ? hex((byte[]) u.get("data")) : "");
        sb.append(",\"status\":"); jstr(sb, status);
        sb.append(",\"name_count\":").append(nameCount);
        sb.append(",\"names\":").append(namesJson);
        if (tidStr.length() > 0) sb.append(",\"transaction_id\":").append(tidStr);
        if (flagsStr.length() > 0) sb.append(",\"flags\":").append(flagsStr);
        if (mac.length() > 0) { sb.append(",\"mac_address\":"); jstr(sb, mac); }
        if (stats.size() > 0) {
            sb.append(",\"statistics\":[");
            for (int i = 0; i < stats.size(); i++) { if (i > 0) sb.append(','); sb.append((String) stats.get(i)); }
            sb.append("]");
        }
        if (primaryName.length() > 0) { sb.append(",\"netbios_name\":"); jstr(sb, primaryName); }
        if (workgroup.length() > 0) { sb.append(",\"workgroup\":"); jstr(sb, workgroup); }
        if (sourceIp.length() > 0) {
            String ipOnly = sourceIp;
            int colon = ipOnly.lastIndexOf(':');
            if (colon > 0 && ipOnly.indexOf(':') == colon) ipOnly = ipOnly.substring(0, colon);
            sb.append(",\"source_ip\":"); jstr(sb, ipOnly);
        }
        sb.append(",\"evidence\":[");
        if ("ok".equals(status)) {
            List evs = new ArrayList();
            evs.add("nbstat_names=" + nameCount);
            if (primaryName.length() > 0) evs.add("netbios_name=" + primaryName);
            if (workgroup.length() > 0) evs.add("workgroup=" + workgroup);
            if (mac.length() > 0) evs.add("mac_address=" + mac);
            for (int i = 0; i < evs.size(); i++) { if (i > 0) sb.append(','); jstr(sb, (String) evs.get(i)); }
        }
        sb.append("]");
        if (errCode.length() > 0) { sb.append(",\"error_code\":"); jstr(sb, errCode); }
        if (errMsg.length() > 0) { sb.append(",\"error_message\":"); jstr(sb, errMsg); }
        sb.append(",\"duration_ms\":").append(nowMs() - t0).append("}");
        return sb.toString();
    }

    private static String rtrimBytes(String s) {
        int end = s.length();
        while (end > 0 && (s.charAt(end - 1) == '\u0000' || s.charAt(end - 1) == ' ')) end--;
        return s.substring(0, end);
    }

    private static byte[] uuidBytes(String uuid) {
        String h = uuid.replace("-", "");
        byte[] raw = hexDecode(h);
        byte[] out = new byte[16];
        out[0] = raw[3]; out[1] = raw[2]; out[2] = raw[1]; out[3] = raw[0];
        out[4] = raw[5]; out[5] = raw[4];
        out[6] = raw[7]; out[7] = raw[6];
        for (int i = 8; i < 16; i++) out[i] = raw[i];
        return out;
    }

    private static byte[] oxidBindRequest() {
        byte[] oxid = uuidBytes("e1af8308-5d1f-11c9-91a4-08002b14a0fa");
        byte[] ndr = uuidBytes("8a885d04-1ceb-11c9-9fe8-08002b104860");
        byte[] body = new byte[12 + 44];
        le16(body, 0, 4280); le16(body, 2, 4280); le32(body, 4, 0);
        body[8] = 1; body[9] = 0; le16(body, 10, 0);
        int p = 12;
        le16(body, p, 0); body[p + 2] = 1; body[p + 3] = 0;
        System.arraycopy(oxid, 0, body, p + 4, 16);
        le32(body, p + 20, 3);
        System.arraycopy(ndr, 0, body, p + 24, 16);
        le32(body, p + 40, 2);
        int total = 16 + body.length;
        byte[] pdu = new byte[total];
        pdu[0] = 5; pdu[1] = 0; pdu[2] = 0x0b; pdu[3] = 0x03; pdu[4] = 0x10;
        le16(pdu, 8, total); le16(pdu, 10, 0); le32(pdu, 12, 1);
        System.arraycopy(body, 0, pdu, 16, body.length);
        return pdu;
    }

    private static byte[] rpcRequest(long assoc, int callId) {
        byte[] pdu = new byte[24];
        pdu[0] = 5; pdu[1] = 0; pdu[2] = 0; pdu[3] = 3; pdu[4] = 0x10;
        le16(pdu, 8, 24); le16(pdu, 10, 0); le32(pdu, 12, callId);
        le32(pdu, 16, 0); le16(pdu, 20, 0); le16(pdu, 22, 5);
        return pdu;
    }

    private static String handleOxidProbe(Map args) {
        long t0 = nowMs();
        String host = argStr(args, "h", "").trim();
        int port = argInt(args, "p", 135);
        int timeout = Math.max(100, Math.min(15000, argInt(args, "t", 3000)));
        byte[] bindReq = oxidBindRequest();
        StringBuilder ev = new StringBuilder();
        String status = "error"; String errCode = ""; String errMsg = "";
        int ackResult = 0; String reasonName = ""; String endpoint = ""; boolean serverAlive = false;
        String respHex = "";
        Socket sock = null;
        try {
            sock = connectTcp(host, port, timeout);
            OutputStream os = sock.getOutputStream();
            os.write(bindReq); os.flush();
            long deadline = nowMs() + timeout;
            byte[] hdr = readExact(sock, 16, deadline);
            int fragLen = u16le(hdr, 8);
            if (fragLen < 16 || fragLen > 65535) throw new Exception("invalid DCE/RPC fragment length");
            byte[] rest = fragLen > 16 ? readExact(sock, fragLen - 16, deadline) : new byte[0];
            byte[] bindResp = cat(hdr, rest);
            respHex = hex(bindResp);
            byte[] ndr = uuidBytes("8a885d04-1ceb-11c9-9fe8-08002b104860");
            int idx = indexOfBytes(bindResp, ndr, 4);
            int ptype = bindResp.length > 2 ? (bindResp[2] & 0xff) : 0;
            long assoc = 0;
            int ackReason = 0;
            if (ptype == 0x0c) {
                if (bindResp.length >= 26) {
                    assoc = u32le(bindResp, 20);
                    int secLen = u16le(bindResp, 24);
                    if (26 + secLen <= bindResp.length) endpoint = new String(bindResp, 26, secLen, "ISO-8859-1");
                }
                if (idx >= 4) {
                    ackResult = u16le(bindResp, idx - 4);
                    ackReason = u16le(bindResp, idx - 2);
                } else {
                    ackResult = 0xffff;
                }
            } else if (ptype == 0x0d) {
                ackResult = 2;
                if (bindResp.length >= 18) ackReason = u16le(bindResp, 16);
            } else {
                ackResult = 0xffff;
            }
            reasonName = bindReason(ackReason);
            if (ptype != 0x0c || ackResult != 0) {
                status = "dcom_unavailable"; errCode = "bind_rejected";
                errMsg = "DCE/RPC bind rejected: " + reasonName;
                appendEv(ev, "bind_ack_result=" + ackResult);
                appendEv(ev, "bind_ack_reason=" + reasonName);
            } else {
                status = "ok";
                if (endpoint.length() == 0) endpoint = "ncacn_ip_tcp:" + host + "[" + port + "]";
                appendEv(ev, "bind_ack=" + reasonName);
                appendEv(ev, "endpoint=" + endpoint);
                byte[] aliveReq = rpcRequest(assoc, 2);
                os.write(aliveReq); os.flush();
                try {
                    byte[] ah = readExact(sock, 16, deadline);
                    int alen = u16le(ah, 8);
                    byte[] abody = alen > 16 ? readExact(sock, alen - 16, deadline) : new byte[0];
                    byte[] aliveResp = cat(ah, abody);
                    appendEv(ev, "server_alive2_request_hex=" + hex(aliveReq));
                    appendEv(ev, "server_alive2_response_hex=" + hex(aliveResp));
                    int apt = ah[2] & 0xff;
                    if (apt == 0x02) { serverAlive = true; appendEv(ev, "server_alive2_response_bytes=" + aliveResp.length); }
                    else if (apt == 0x03) appendEv(ev, "server_alive2_fault_response=true");
                    else appendEv(ev, "server_alive2_pdu_type=0x" + Integer.toHexString(apt));
                } catch (Throwable te) {
                    appendEv(ev, "server_alive2_error=" + String.valueOf(te.getMessage()));
                }
            }
        } catch (Throwable t) {
            String code = classifyConnectError(t);
            if ("net_disabled".equals(code)) return "ERR:net_disabled|" + String.valueOf(t.getMessage());
            status = "refused".equals(code) ? "refused" : ("timeout".equals(code) ? "timeout" : "error");
            errCode = "refused".equals(code) ? "connection_refused" : ("timeout".equals(code) ? "timeout" : "rpc_error");
            errMsg = t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage());
        } finally { closeQuietly(sock); }
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":\"oxid_probe\",\"host\":"); jstr(sb, host);
        sb.append(",\"port\":").append(port);
        sb.append(",\"status\":"); jstr(sb, status);
        sb.append(",\"interface_uuid\":\"e1af8308-5d1f-11c9-91a4-08002b14a0fa\"");
        sb.append(",\"interface_version\":3");
        sb.append(",\"request_hex\":"); jstr(sb, hex(bindReq));
        sb.append(",\"response_hex\":"); jstr(sb, respHex);
        sb.append(",\"endpoint\":"); jstr(sb, endpoint);
        sb.append(",\"binding_ack_result\":").append(ackResult);
        sb.append(",\"binding_ack_reason\":"); jstr(sb, reasonName);
        sb.append(",\"server_alive\":").append(serverAlive ? "true" : "false");
        sb.append(",\"evidence\":["); jstrItems(sb, ev.toString().split("\n")); sb.append("]");
        if (errCode.length() > 0) { sb.append(",\"error_code\":"); jstr(sb, errCode); }
        if (errMsg.length() > 0) { sb.append(",\"error_message\":"); jstr(sb, errMsg); }
        sb.append(",\"duration_ms\":").append(nowMs() - t0).append("}");
        return sb.toString();
    }

    private static String bindReason(int r) {
        switch (r) {
            case 0: return "acceptance";
            case 1: return "user_rejection";
            case 2: return "provider_rejection";
            case 3: return "negotiate_ack";
            case 4: return "address_error";
            case 5: return "protocol_version_mismatch";
            default: return "reason_" + r;
        }
    }

    private static byte[] ntlmType1() {
        byte[] b = new byte[32];
        byte[] sig = bytesLatin1("NTLMSSP\u0000");
        System.arraycopy(sig, 0, b, 0, 8);
        le32(b, 8, 1);
        le32(b, 12, 0xe20882b7L);
        return b;
    }

    private static byte[] ntlmType3(long flags) {
        byte[] b = new byte[64];
        byte[] sig = bytesLatin1("NTLMSSP\u0000");
        System.arraycopy(sig, 0, b, 0, 8);
        le32(b, 8, 3);
        for (int i = 0; i < 5; i++) {
            int off = 12 + i * 8;
            le16(b, off, 0); le16(b, off + 2, 0); le32(b, off + 4, 64);
        }
        long f = (flags | 0x00008000L | 0x00000200L | 0x00000001L) & 0xffffffffL;
        le32(b, 60, f);
        return b;
    }

    private static byte[] sessionSetupRequest(int mid, byte[] blob) {
        byte[] words = new byte[24];
        words[0] = (byte) 0xff;
        le16(words, 2, 0);
        le16(words, 4, 4356);
        le16(words, 6, 50);
        le16(words, 8, 0);
        le32(words, 10, 0);
        le16(words, 14, blob.length);
        le32(words, 16, 0);
        le32(words, 20, 0x80000044L);
        byte[] h = smb1Header(0x73, 0, 0x18, 0xc853, 0, 0, mid);
        return netbiosFrame(cat(h, new byte[] {12}, words, le16Bytes(blob.length), blob));
    }

    private static byte[] treeConnectRequest(int mid, int uid, int tid, String host) {
        byte[] words = new byte[8];
        words[0] = (byte) 0xff;
        le16(words, 4, 0); le16(words, 6, 1);
        byte[] data = bytesLatin1("\u0000\\\\" + host + "\\IPC$\u0000?????\u0000");
        byte[] h = smb1Header(0x75, 0, 0x18, 0xc853, tid, uid, mid);
        return netbiosFrame(cat(h, new byte[] {4}, words, le16Bytes(data.length), data));
    }

    private static byte[] peekTransRequest(int mid, int uid, int tid) {
        byte[] setup = new byte[] {0x23, 0, 0, 0};
        byte[] data = bytesLatin1("\\PIPE\\\u0000");
        byte[] params = new byte[4];
        byte[] h = smb1Header(0x25, 0, 0x18, 0xc853, tid, uid, mid);
        byte[] words = new byte[28];
        int paramOffset = 32 + 1 + 32 + 2 + 1;
        int dataOffset = paramOffset + params.length;
        le16(words, 18, params.length);
        le16(words, 20, paramOffset);
        le16(words, 22, data.length);
        le16(words, 24, dataOffset);
        words[26] = 2; words[27] = 0;
        byte[] bc = le16Bytes(1 + params.length + data.length);
        return netbiosFrame(cat(h, new byte[] {16}, words, setup, bc, new byte[] {0}, params, data));
    }

    private static long smb1Status(byte[] frame) {
        if (frame.length < 36) return 0xffffffffL;
        return u32le(frame, 9);
    }
    private static int smb1Uid(byte[] frame) { return frame.length >= 36 ? u16le(frame, 32) : 0; }
    private static int smb1Tid(byte[] frame) { return frame.length >= 36 ? u16le(frame, 28) : 0; }
    private static byte[] smb1SecurityBlob(byte[] frame) {
        if (frame.length < 34) return new byte[0];
        byte[] p = slice(frame, 4, frame.length - 4);
        if (p.length < 34) return new byte[0];
        int wc = p[32] & 0xff;
        int off = 33 + wc * 2;
        if (off + 2 > p.length) return new byte[0];
        int byteCount = u16le(p, off);
        off += 2;
        int blobLen = byteCount;
        if (wc >= 4 && 33 + 8 <= p.length) {
            int declared = u16le(p, 33 + 6);
            if (declared > 0) blobLen = declared;
        }
        if (blobLen > byteCount) blobLen = byteCount;
        if (off + blobLen > p.length) blobLen = p.length - off;
        if (blobLen < 0) return new byte[0];
        return slice(p, off, blobLen);
    }

    private static long ntlmType2Flags(byte[] blob) throws Exception {
        if (blob.length < 32) return -1;
        if (!"NTLMSSP\u0000".equals(new String(blob, 0, 8, "ISO-8859-1"))) return -1;
        if (u32le(blob, 8) != 2) return -1;
        return blob.length >= 64 ? u32le(blob, 60) : 0;
    }

    private static String ntStatusName(long code) {
        long c = code & 0xffffffffL;
        if (c == 0L) return "STATUS_SUCCESS";
        if (c == 0xc0000016L) return "STATUS_MORE_PROCESSING_REQUIRED";
        if (c == 0xc0000022L) return "STATUS_ACCESS_DENIED";
        if (c == 0xc0000008L) return "STATUS_INVALID_HANDLE";
        if (c == 0xc0000205L) return "STATUS_INSUFF_SERVER_RESOURCES";
        if (c == 0xc000006dL) return "STATUS_LOGON_FAILURE";
        if (c == 0xc00000bbL) return "STATUS_NOT_SUPPORTED";
        if (c == 0xc000000dL) return "STATUS_INVALID_PARAMETER";
        return "NT_STATUS_0x" + pad8Hex(c);
    }

    private static String handleMs17Probe(Map args) {
        long t0 = nowMs();
        String host = argStr(args, "h", "").trim();
        int port = argInt(args, "p", 445);
        int timeout = Math.max(200, Math.min(15000, argInt(args, "t", 4000)));
        String status = "error"; boolean vulnerable = false; boolean accessDenied = false;
        long ntStatus = 0; boolean hasNtStatus = false;
        boolean smb1Neg = false; boolean sessionSetup = false; boolean treeConnect = false; boolean pipeProbe = false;
        String errCode = ""; String errMsg = "";
        List frames = new ArrayList();
        List evidence = new ArrayList();
        String lastReqHex = ""; String lastRespHex = "";
        Socket sock = null;
        long deadline = nowMs() + timeout;
        try {
            sock = connectTcp(host, port, timeout);
            InputStream in = sock.getInputStream();
            OutputStream os = sock.getOutputStream();
            int uid = 0; int tid = 0; int mid = 1;
            byte[] negReq = smb1NegotiateRequest(mid++);
            byte[] negFrame = sendRecvSMB1(sock, os, in, negReq, deadline, "negotiate", frames);
            long negStatus = smb1Status(negFrame);
            ntStatus = negStatus;
            hasNtStatus = true;
            lastReqHex = hex(negReq); lastRespHex = hex(negFrame);
            String[] negParsed = parseSmb1Negotiate(negFrame.length > 4 ? slice(negFrame, 4, negFrame.length - 4) : new byte[0]);
            if (negStatus != 0 || negParsed == null) {
                boolean disabled = (negStatus & 0xffffffffL) == 0xc00000bbL || negFrame.length < 8 || !(negFrame[4] == (byte) 0xff && negFrame[5] == 'S' && negFrame[6] == 'M' && negFrame[7] == 'B');
                status = disabled ? "smb1_disabled" : "inconclusive";
                evidence.add("SMB1 negotiate failed: " + ntStatusName(negStatus));
                if (disabled) evidence.add("SMB1 dialect negotiation unavailable or rejected");
                return ms17Json(host, port, status, vulnerable, accessDenied, hasNtStatus, ntStatus, smb1Neg, sessionSetup, treeConnect, pipeProbe, frames, evidence, lastReqHex, lastRespHex, "", "", t0);
            }
            smb1Neg = true;
            evidence.add("SMB1 negotiate succeeded with dialect NT LM 0.12");
            byte[] ss1Req = sessionSetupRequest(mid++, ntlmType1());
            byte[] ss1Resp = sendRecvSMB1(sock, os, in, ss1Req, deadline, "session_setup_negotiate", frames);
            long ss1Status = smb1Status(ss1Resp);
            ntStatus = ss1Status;
            hasNtStatus = true;
            uid = smb1Uid(ss1Resp);
            long type2Flags = ntlmType2Flags(smb1SecurityBlob(ss1Resp));
            if (type2Flags < 0 || (ss1Status != 0 && (ss1Status & 0xffffffffL) != 0xc0000016L)) {
                evidence.add("NTLMSSP challenge unavailable or session setup rejected: " + ntStatusName(ss1Status));
                return ms17Json(host, port, "inconclusive", false, false, hasNtStatus, ntStatus, smb1Neg, false, false, false, frames, evidence, hex(ss1Req), hex(ss1Resp), "", "", t0);
            }
            byte[] ss2Req = sessionSetupRequest(mid++, ntlmType3(type2Flags));
            byte[] ss2Resp = sendRecvSMB1(sock, os, in, ss2Req, deadline, "session_setup_authenticate", frames);
            long ss2Status = smb1Status(ss2Resp);
            ntStatus = ss2Status;
            hasNtStatus = true;
            int newUid = smb1Uid(ss2Resp);
            if (newUid != 0) uid = newUid;
            if (ss2Status != 0) {
                accessDenied = (ss2Status & 0xffffffffL) == 0xc0000022L;
                evidence.add("anonymous NTLMSSP session setup failed: " + ntStatusName(ss2Status));
                return ms17Json(host, port, "inconclusive", false, accessDenied, hasNtStatus, ntStatus, smb1Neg, false, false, false, frames, evidence, hex(ss2Req), hex(ss2Resp), "", "", t0);
            }
            sessionSetup = true;
            evidence.add("anonymous NTLMSSP session established");
            byte[] tcReq = treeConnectRequest(mid++, uid, 0, host);
            byte[] tcResp = sendRecvSMB1(sock, os, in, tcReq, deadline, "tree_connect_ipc", frames);
            long tcStatus = smb1Status(tcResp);
            ntStatus = tcStatus;
            hasNtStatus = true;
            tid = smb1Tid(tcResp);
            if (tcStatus != 0) {
                accessDenied = (tcStatus & 0xffffffffL) == 0xc0000022L;
                evidence.add("IPC$ tree connect failed: " + ntStatusName(tcStatus));
                return ms17Json(host, port, "inconclusive", false, accessDenied, hasNtStatus, ntStatus, smb1Neg, sessionSetup, false, false, frames, evidence, hex(tcReq), hex(tcResp), "", "", t0);
            }
            treeConnect = true;
            evidence.add("IPC$ tree connected");
            byte[] peekReq = peekTransRequest(mid++, uid, tid);
            pipeProbe = true;
            byte[] peekResp = sendRecvSMB1(sock, os, in, peekReq, deadline, "peek_named_pipe", frames);
            long peekStatus = smb1Status(peekResp);
            ntStatus = peekStatus;
            hasNtStatus = true;
            lastReqHex = hex(peekReq); lastRespHex = hex(peekResp);
            long ps = peekStatus & 0xffffffffL;
            if (ps == 0xc0000205L) {
                status = "vulnerable"; vulnerable = true;
                evidence.add("PeekNamedPipe transaction returned STATUS_INSUFF_SERVER_RESOURCES (MS17-010 vulnerable response)");
            } else if (ps == 0xc0000022L) {
                status = "patched"; accessDenied = true;
                evidence.add("PeekNamedPipe transaction returned STATUS_ACCESS_DENIED (MS17-010 patched response)");
            } else if (ps == 0xc0000008L) {
                status = "patched";
                evidence.add("PeekNamedPipe transaction returned STATUS_INVALID_HANDLE (MS17-010 patched response)");
            } else {
                status = "inconclusive";
                evidence.add("PeekNamedPipe transaction returned " + ntStatusName(peekStatus) + "; classification inconclusive");
            }
            return ms17Json(host, port, status, vulnerable, accessDenied, hasNtStatus, ntStatus, smb1Neg, sessionSetup, treeConnect, pipeProbe, frames, evidence, lastReqHex, lastRespHex, "", "", t0);
        } catch (Throwable t) {
            String code = classifyConnectError(t);
            if ("net_disabled".equals(code)) return "ERR:net_disabled|" + String.valueOf(t.getMessage());
            if (frames.isEmpty()) {
                status = "refused".equals(code) ? "refused" : ("timeout".equals(code) ? "timeout" : "error");
                errCode = "refused".equals(code) ? "connection_refused"
                    : ("timeout".equals(code) ? "timeout"
                    : ("resolve_failed".equals(code) ? "resolve_failed" : "smb_error"));
                errMsg = t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage());
                evidence.add("transport error: " + errMsg);
            } else {
                status = "timeout".equals(code) ? "timeout" : "inconclusive";
                errCode = "timeout".equals(code) ? "timeout" : "smb_error";
                errMsg = t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage());
                evidence.add("transport error: " + errMsg);
            }
            return ms17Json(host, port, status, vulnerable, accessDenied, hasNtStatus, ntStatus, smb1Neg, sessionSetup, treeConnect, pipeProbe, frames, evidence, lastReqHex, lastRespHex, errCode, errMsg, t0);
        } finally { closeQuietly(sock); }
    }

    private static byte[] sendRecvSMB1(Socket sock, OutputStream os, InputStream in, byte[] request, long deadline, String step, List frames) throws Exception {
        os.write(request); os.flush();
        byte[] frame = readNetbiosFrame(sock, deadline);
        long st = smb1Status(frame);
        String hexSt = "0x" + pad8Hex(st & 0xffffffffL);
        String detail = ntStatusName(st);
        frames.add("{\"step\":" + jsonStrValue(step) + ",\"request_hex\":" + jsonStrValue(hex(request)) + ",\"response_hex\":" + jsonStrValue(hex(frame)) +
            ",\"status\":" + (st & 0xffffffffL) + ",\"status_hex\":" + jsonStrValue(hexSt) + ",\"detail\":" + jsonStrValue(detail) + "}");
        return frame;
    }

    private static String ms17Json(String host, int port, String status, boolean vuln, boolean accessDenied, boolean hasNtStatus, long ntStatus,
            boolean smb1Neg, boolean sessionSetup, boolean treeConnect, boolean pipeProbe, List frames, List evidence,
            String reqHex, String respHex, String errCode, String errMsg, long t0) {
        StringBuilder sb = new StringBuilder();
        sb.append("{\"action\":\"ms17_probe\",\"host\":"); jstr(sb, host);
        sb.append(",\"port\":").append(port);
        sb.append(",\"status\":"); jstr(sb, status);
        if (hasNtStatus && !"refused".equals(status) && !"timeout".equals(status) && !"error".equals(status)) {
            sb.append(",\"vulnerable\":").append(vuln ? "true" : "false");
        }
        sb.append(",\"access_denied\":").append(accessDenied ? "true" : "false");
        if (hasNtStatus) {
            sb.append(",\"nt_status\":").append(ntStatus & 0xffffffffL);
            sb.append(",\"nt_status_hex\":"); jstr(sb, "0x" + pad8Hex(ntStatus & 0xffffffffL));
            sb.append(",\"nt_status_name\":"); jstr(sb, ntStatusName(ntStatus));
        }
        sb.append(",\"smb1_negotiated\":").append(smb1Neg ? "true" : "false");
        sb.append(",\"session_setup\":").append(sessionSetup ? "true" : "false");
        sb.append(",\"tree_connect\":").append(treeConnect ? "true" : "false");
        sb.append(",\"pipe_probe_sent\":").append(pipeProbe ? "true" : "false");
        sb.append(",\"request_hex\":"); jstr(sb, reqHex);
        sb.append(",\"response_hex\":"); jstr(sb, respHex);
        sb.append(",\"frames\":[");
        for (int i = 0; i < frames.size(); i++) { if (i > 0) sb.append(','); sb.append((String) frames.get(i)); }
        sb.append("],\"evidence\":[");
        for (int i = 0; i < evidence.size(); i++) { if (i > 0) sb.append(','); jstr(sb, (String) evidence.get(i)); }
        sb.append("]");
        if (errCode.length() > 0) { sb.append(",\"error_code\":"); jstr(sb, errCode); }
        if (errMsg.length() > 0) { sb.append(",\"error_message\":"); jstr(sb, errMsg); }
        sb.append(",\"duration_ms\":").append(nowMs() - t0).append("}");
        return sb.toString();
    }

    private static byte[] readNetbiosFrame(Socket sock, long deadline) throws Exception {
        while (true) {
            byte[] hdr = readExact(sock, 4, deadline);
            int type = hdr[0] & 0xff;
            int len = ((hdr[1] & 0xff) << 16) | ((hdr[2] & 0xff) << 8) | (hdr[3] & 0xff);
            if (len > 16777216) throw new Exception("invalid SMB frame length");
            byte[] body = readExact(sock, len, deadline);
            if (type == 0x85) continue;
            if (type != 0) throw new Exception("unexpected NetBIOS session type " + type);
            return cat(hdr, body);
        }
    }

    private static Object[] tcpNetbiosExchange(String host, int port, byte[] req, int timeoutMs) {
        Socket sock = null;
        try {
            sock = connectTcp(host, port, timeoutMs);
            OutputStream os = sock.getOutputStream();
            os.write(req); os.flush();
            byte[] frame = readNetbiosFrame(sock, nowMs() + timeoutMs);
            return new Object[] { Boolean.TRUE, frame, "", "" };
        } catch (Throwable t) {
            String code = classifyConnectError(t);
            return new Object[] { Boolean.FALSE, null, code, t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage()) };
        } finally { closeQuietly(sock); }
    }

    private static Socket connectTcp(String host, int port, int timeoutMs) throws Exception {
        Socket sock = new Socket();
        try {
            sock.connect(new InetSocketAddress(InetAddress.getByName(host), port), timeoutMs);
            sock.setSoTimeout(timeoutMs);
            return sock;
        } catch (Throwable t) {
            try { sock.close(); } catch (Throwable ignored) {}
            if (t instanceof Exception) throw (Exception) t;
            throw new Exception(String.valueOf(t));
        }
    }

    private static byte[] readExact(Socket sock, int n, long deadline) throws Exception {
        InputStream in = sock.getInputStream();
        byte[] out = new byte[n];
        int off = 0;
        while (off < n) {
            long rem = deadline - nowMs();
            if (rem <= 0) throw new Exception("read timeout");
            sock.setSoTimeout((int) Math.min(rem, 60000));
            int r = in.read(out, off, n - off);
            if (r < 0) throw new Exception("connection closed");
            off += r;
        }
        return out;
    }

    private static String classifyConnectError(Throwable t) {
        if (t instanceof UnknownHostException) return "resolve_failed";
        if (t instanceof PortUnreachableException) return "port_unreachable";
        if (t instanceof SocketTimeoutException) return "timeout";
        if (t instanceof ConnectException) return "refused";
        String msg = String.valueOf(t.getMessage()).toLowerCase();
        if (msg.indexOf("timed out") >= 0) return "timeout";
        if (msg.indexOf("refused") >= 0) return "refused";
        if (msg.indexOf("permission denied") >= 0 || msg.indexOf("operation not permitted") >= 0) return "net_disabled";
        return "error";
    }

    private static void closeQuietly(Object o) {
        try {
            if (o instanceof Socket) ((Socket) o).close();
            else if (o instanceof DatagramSocket) ((DatagramSocket) o).close();
        } catch (Throwable ignored) {}
    }

    private static byte[] netbiosFrame(byte[] payload) {
        int len = payload.length;
        byte[] hdr = new byte[] {0, (byte) ((len >> 16) & 0xff), (byte) ((len >> 8) & 0xff), (byte) (len & 0xff)};
        return cat(hdr, payload);
    }

    private static byte[] cat(byte[]... arrays) {
        int total = 0;
        for (int i = 0; i < arrays.length; i++) if (arrays[i] != null) total += arrays[i].length;
        byte[] out = new byte[total];
        int off = 0;
        for (int i = 0; i < arrays.length; i++) {
            if (arrays[i] == null) continue;
            System.arraycopy(arrays[i], 0, out, off, arrays[i].length);
            off += arrays[i].length;
        }
        return out;
    }

    private static byte[] slice(byte[] b, int off, int len) {
        if (off < 0) off = 0;
        if (len < 0) len = 0;
        if (off > b.length) off = b.length;
        if (off + len > b.length) len = b.length - off;
        byte[] out = new byte[len];
        System.arraycopy(b, off, out, 0, len);
        return out;
    }

    private static byte[] utf8(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }
    private static byte[] bytesLatin1(String s) {
        try { return s.getBytes("ISO-8859-1"); } catch (Throwable t) { return s.getBytes(); }
    }
    private static byte[] le16Bytes(int v) {
        return new byte[] {(byte) (v & 0xff), (byte) ((v >> 8) & 0xff)};
    }
    private static byte[] le32Bytes(long v) {
        return new byte[] {(byte) (v & 0xff), (byte) ((v >> 8) & 0xff), (byte) ((v >> 16) & 0xff), (byte) ((v >> 24) & 0xff)};
    }
    private static void le16(byte[] b, int off, int v) {
        b[off] = (byte) (v & 0xff); b[off + 1] = (byte) ((v >> 8) & 0xff);
    }
    private static void le32(byte[] b, int off, long v) {
        b[off] = (byte) (v & 0xff); b[off + 1] = (byte) ((v >> 8) & 0xff); b[off + 2] = (byte) ((v >> 16) & 0xff); b[off + 3] = (byte) ((v >> 24) & 0xff);
    }
    private static int u16le(byte[] b, int off) {
        return (b[off] & 0xff) | ((b[off + 1] & 0xff) << 8);
    }
    private static long u32le(byte[] b, int off) {
        return ((long) (b[off] & 0xff)) | (((long) (b[off + 1] & 0xff)) << 8) | (((long) (b[off + 2] & 0xff)) << 16) | (((long) (b[off + 3] & 0xff)) << 24);
    }
    private static long u32beLE(byte[] b, int off) { return u32le(b, off); }
    private static int u16be(byte[] b, int off) {
        return ((b[off] & 0xff) << 8) | (b[off + 1] & 0xff);
    }
    private static long u32be(byte[] b, int off) {
        return (((long) (b[off] & 0xff)) << 24) | (((long) (b[off + 1] & 0xff)) << 16) | (((long) (b[off + 2] & 0xff)) << 8) | ((long) (b[off + 3] & 0xff));
    }
    private static void writeBe16(ByteArrayOutputStream out, int v) {
        out.write((v >> 8) & 0xff); out.write(v & 0xff);
    }

    private static int indexOfBytes(byte[] hay, byte[] needle, int from) {
        if (needle.length == 0) return from;
        for (int i = Math.max(0, from); i <= hay.length - needle.length; i++) {
            boolean ok = true;
            for (int j = 0; j < needle.length; j++) {
                if (hay[i + j] != needle[j]) { ok = false; break; }
            }
            if (ok) return i;
        }
        return -1;
    }

    private static long nowMs() { return System.currentTimeMillis(); }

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

    private static boolean argBool(Map args, String key, boolean def) {
        Object v = args.get(key);
        if (v instanceof Boolean) return ((Boolean) v).booleanValue();
        String s = argStr(args, key, "").trim().toLowerCase(Locale.ENGLISH);
        if (s.length() == 0) return def;
        if ("1".equals(s) || "true".equals(s) || "yes".equals(s) || "on".equals(s)) return true;
        if ("0".equals(s) || "false".equals(s) || "no".equals(s) || "off".equals(s)) return false;
        return def;
    }

    private static String cap(String s, int maxChars) {
        if (s == null) return "";
        if (maxChars < 0) maxChars = 0;
        if (s.length() <= maxChars) return s;
        return s.substring(0, maxChars);
    }

    private static String describe(Throwable t) {
        if (t == null) return "unknown error";
        String name = t.getClass().getSimpleName();
        if (name == null || name.length() == 0) name = t.getClass().getName();
        String msg = null;
        try { msg = t.getMessage(); } catch (Throwable ignored) {}
        if (msg == null || msg.length() == 0) return cap(name, 500);
        return cap(name + ": " + msg, 500);
    }

    private static String decodeUtf8(byte[] data) {
        if (data == null || data.length == 0) return "";
        try { return new String(data, "UTF-8"); } catch (Throwable t) { return new String(data); }
    }

    private static void putStr(Map out, boolean nativeTypes, String key, String val) {
        if (nativeTypes) { out.put(key, val); return; }
        try { out.put(key, val.getBytes("UTF-8")); } catch (Throwable ignored) { out.put(key, val.getBytes()); }
    }

    private static void setErr(Map out, boolean nativeTypes, String code, String msg) {
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "error_code", code);
        putStr(out, nativeTypes, "error_message", msg != null ? msg : code);
    }

    private static void jstr(StringBuilder sb, String s) {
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
                    for (int k = h.length(); k < 4; k++) sb.append('0');
                    sb.append(h);
                } else sb.append(c);
            }
        }
        sb.append('"');
    }

    private static String jsonStrValue(String s) {
        StringBuilder sb = new StringBuilder();
        jstr(sb, s);
        return sb.toString();
    }

    private static void jstrItems(StringBuilder sb, String[] items) {
        for (int i = 0; i < items.length; i++) {
            if (items[i].length() == 0 && items.length == 1) continue;
            if (i > 0) sb.append(',');
            jstr(sb, items[i]);
        }
    }

}
