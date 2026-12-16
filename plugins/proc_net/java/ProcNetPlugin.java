import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.InputStream;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.zip.GZIPOutputStream;

/**
 * NoOne Process & Port Collector Plugin (sys.proc_net v1.0.0) for Java 5+ (bytecode 49.0).
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO lambdas.
 */
public final class ProcNetPlugin {

    private static final int DEF_TIMEOUT_MS = 8000;
    private static final int MAX_TIMEOUT_MS = 20000;
    private static final int MAX_PROCS = 2048;
    private static final int MAX_PORTS = 4096;
    private static final int MAX_CMD_BYTES = 1024 * 1024;
    private static final int MAX_CMDLINE_BYTES = 4096;
    private static final int MAX_PROC_TEXT_CHARS = 2 * 1024 * 1024;

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runCollect((Map) ctx[1], (Map) ctx[2], !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private static void runCollect(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String mode = argStr(args, "m", "all").trim().toLowerCase();
        if (!"proc".equals(mode) && !"net".equals(mode)) mode = "all";
        int timeoutMs = clamp(argInt(args, "t", DEF_TIMEOUT_MS), 1000, MAX_TIMEOUT_MS);
        boolean wantProc = !"net".equals(mode);
        boolean wantNet = !"proc".equals(mode);

        String osName = System.getProperty("os.name", "").toLowerCase();
        boolean isWin = osName.indexOf("win") >= 0;
        boolean hasProcFs = !isWin && new File("/proc/self").isDirectory();

        String osTag = isWin ? "windows" : (osName.indexOf("mac") >= 0 ? "darwin" : (hasProcFs ? "linux" : "unix"));
        String pf = "";
        String nf = "";
        String backend = "";
        String procText = "";
        String netText = "";
        String uidText = "";
        String pw = "";
        String nw = "";
        boolean truncated = false;

        try {
            if (hasProcFs) {
                backend = "procfs";
                boolean[] truncFlag = new boolean[]{false};
                String[] parts = collectLinuxProc(wantProc, wantNet, truncFlag);
                pf = wantProc ? "lp" : "";
                nf = wantNet ? "ln" : "";
                procText = parts[0];
                netText = parts[1];
                uidText = parts[2];
                truncated = truncFlag[0];
            } else if (isWin) {
                backend = "win-cmd";
                if (wantProc) {
                    pf = "wt";
                    String[] r = execCmd(new String[]{"cmd.exe", "/c", "tasklist /FO CSV /NH"}, timeoutMs);
                    if (r[1] != null) pw = r[1];
                    else procText = r[0];
                }
                if (wantNet) {
                    nf = "wn";
                    String[] r = execCmd(new String[]{"cmd.exe", "/c", "netstat -ano"}, timeoutMs);
                    if (r[1] != null) nw = r[1];
                    else netText = filterNetstat(r[0]);
                }
            } else {
                backend = "unix-cmd";
                if (wantProc) {
                    pf = "ps";
                    String[] r = execCmd(new String[]{"/bin/sh", "-c", "ps -axww -o pid=,ppid=,rss=,user=,args="}, timeoutMs);
                    if (r[1] != null) pw = r[1];
                    else procText = r[0];
                }
                if (wantNet) {
                    nf = "lf";
                    String[] r = execCmd(new String[]{"/bin/sh", "-c", "lsof -nP -iTCP -iUDP -F pPnT 2>/dev/null"}, timeoutMs);
                    if (r[1] != null) nw = r[1];
                    else netText = r[0];
                }
            }
        } catch (Throwable t) {
            setErr(out, nativeTypes, "collect_failed", t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage()));
            return;
        }

        if ((wantProc && procText.length() == 0 && pw.length() > 0) && (!wantNet || (netText.length() == 0 && nw.length() > 0))) {
            setErr(out, nativeTypes, "collect_failed", pw.length() > 0 ? pw : nw);
            return;
        }

        byte[] pBytes = toUtf8(procText);
        byte[] nBytes = toUtf8(netText);
        String zFlag = "0";
        if (pBytes.length + nBytes.length > 512) {
            byte[] zp = pBytes.length > 0 ? gzipBytes(pBytes) : pBytes;
            byte[] zn = nBytes.length > 0 ? gzipBytes(nBytes) : nBytes;
            if (zp != null && zn != null && (zp.length + zn.length < pBytes.length + nBytes.length)) {
                pBytes = zp;
                nBytes = zn;
                zFlag = "g";
            }
        }

        putStr(out, nativeTypes, "ok", "1");
        putStr(out, nativeTypes, "os", osTag);
        putStr(out, nativeTypes, "pf", pf);
        putStr(out, nativeTypes, "nf", nf);
        out.put("p", pBytes);
        out.put("n", nBytes);
        if (uidText.length() > 0) putStr(out, nativeTypes, "u", uidText);
        putStr(out, nativeTypes, "z", zFlag);
        putStr(out, nativeTypes, "b", backend);
        putStr(out, nativeTypes, "ms", String.valueOf(System.currentTimeMillis() - t0));
        if (truncated) putStr(out, nativeTypes, "tr", "1");
        if (pw.length() > 0) putStr(out, nativeTypes, "pw", pw);
        if (nw.length() > 0) putStr(out, nativeTypes, "nw", nw);
    }

    private static String[] collectLinuxProc(boolean wantProc, boolean wantNet, boolean[] truncFlag) {
        List netRows = new ArrayList();
        Set needInodes = new HashSet();
        if (wantNet) {
            String[][] files = new String[][]{
                {"t", "/proc/net/tcp"},
                {"t6", "/proc/net/tcp6"},
                {"u", "/proc/net/udp"},
                {"u6", "/proc/net/udp6"}
            };
            for (int f = 0; f < files.length; f++) {
                String raw = readTextFile(new File(files[f][1]), 512 * 1024);
                if (raw.length() == 0) continue;
                String[] lines = raw.split("\n");
                for (int i = 1; i < lines.length; i++) {
                    String line = lines[i].trim();
                    if (line.length() == 0) continue;
                    String[] cols = line.split("\\s+");
                    if (cols.length < 10) continue;
                    if (netRows.size() >= MAX_PORTS) { truncFlag[0] = true; break; }
                    String inode = cols[9];
                    netRows.add(new String[]{files[f][0], cols[1], cols[2], cols[3], inode});
                    if (!"0".equals(inode)) needInodes.add(inode);
                }
            }
        }

        Method readLinkM = null;
        Method toPathM = null;
        if (!needInodes.isEmpty()) {
            try {
                Class filesCls = Class.forName("java.nio.file.Files");
                Class pathCls = Class.forName("java.nio.file.Path");
                readLinkM = filesCls.getMethod("readSymbolicLink", new Class[]{pathCls});
                toPathM = File.class.getMethod("toPath", new Class[0]);
            } catch (Throwable ignored) {}
        }

        Map inodeToPid = new HashMap();
        Set usedUids = new HashSet();
        StringBuffer procSb = new StringBuffer();
        int procCount = 0;

        File[] entries = new File("/proc").listFiles();
        if (entries != null) {
            for (int i = 0; i < entries.length; i++) {
                File dir = entries[i];
                String pid = dir.getName();
                if (!isDigits(pid)) continue;
                if (wantProc) {
                    if (procCount < MAX_PROCS && procSb.length() < MAX_PROC_TEXT_CHARS) {
                        String st = readTextFile(new File(dir, "status"), 2048);
                        if (st.length() > 0) {
                            String name = "", state = "", ppid = "0", uid = "", rss = "0";
                            String[] lines = st.split("\n");
                            for (int j = 0; j < lines.length; j++) {
                                String l = lines[j];
                                if (l.startsWith("Name:")) name = cleanTab(l.substring(5).trim());
                                else if (l.startsWith("State:")) {
                                    String v = l.substring(6).trim();
                                    if (v.length() > 0) state = v.substring(0, 1);
                                } else if (l.startsWith("PPid:")) ppid = l.substring(5).trim();
                                else if (l.startsWith("Uid:")) {
                                    String[] u = l.substring(4).trim().split("\\s+");
                                    if (u.length > 0) uid = u[0];
                                } else if (l.startsWith("VmRSS:")) {
                                    String[] r = l.substring(6).trim().split("\\s+");
                                    if (r.length > 0) rss = r[0];
                                }
                            }
                            if (uid.length() > 0) usedUids.add(uid);
                            String cmd = readCmdline(new File(dir, "cmdline"), MAX_CMDLINE_BYTES);
                            procSb.append(pid).append('\t').append(ppid).append('\t').append(uid)
                                .append('\t').append(state).append('\t').append(rss)
                                .append('\t').append(name).append('\t').append(cmd).append('\n');
                            procCount++;
                        }
                    } else {
                        truncFlag[0] = true;
                    }
                }
                if (!needInodes.isEmpty() && inodeToPid.size() < needInodes.size()) {
                    File[] fds = new File(dir, "fd").listFiles();
                    if (fds != null) {
                        for (int k = 0; k < fds.length; k++) {
                            String target = readLinkTarget(fds[k], toPathM, readLinkM);
                            if (target == null) continue;
                            int idx = target.indexOf("socket:[");
                            if (idx < 0) continue;
                            int end = target.indexOf(']', idx + 8);
                            if (end <= idx + 8) continue;
                            String ino = target.substring(idx + 8, end);
                            if (needInodes.contains(ino) && !inodeToPid.containsKey(ino)) {
                                inodeToPid.put(ino, pid);
                            }
                        }
                    }
                }
            }
        }

        StringBuffer netSb = new StringBuffer();
        for (int i = 0; i < netRows.size(); i++) {
            String[] row = (String[]) netRows.get(i);
            String pid = (String) inodeToPid.get(row[4]);
            netSb.append(row[0]).append('\t').append(row[1]).append('\t').append(row[2])
                .append('\t').append(row[3]).append('\t').append(pid != null ? pid : "0").append('\n');
        }

        StringBuffer uidSb = new StringBuffer();
        if (!usedUids.isEmpty()) {
            String pwRaw = readTextFile(new File("/etc/passwd"), 65536);
            if (pwRaw.length() > 0) {
                String[] lines = pwRaw.split("\n");
                for (int i = 0; i < lines.length; i++) {
                    String[] cols = lines[i].split(":");
                    if (cols.length >= 3 && usedUids.contains(cols[2])) {
                        uidSb.append(cols[2]).append('\t').append(cols[0]).append('\n');
                    }
                }
            }
        }
        return new String[]{procSb.toString(), netSb.toString(), uidSb.toString()};
    }

    private static String readLinkTarget(File f, Method toPathM, Method readLinkM) {
        if (toPathM != null && readLinkM != null) {
            try {
                Object p = toPathM.invoke(f, new Object[0]);
                Object linked = readLinkM.invoke(null, new Object[]{p});
                return linked != null ? linked.toString() : null;
            } catch (Throwable ignored) {
                return null;
            }
        }
        try { return f.getCanonicalPath(); } catch (Throwable ignored) { return null; }
    }

    private static String[] execCmd(String[] argv, int timeoutMs) {
        Process proc = null;
        try {
            ProcessBuilder pb = new ProcessBuilder(argv);
            pb.redirectErrorStream(true);
            proc = pb.start();
            try { proc.getOutputStream().close(); } catch (Throwable ignored) {}
            InputStream in = proc.getInputStream();
            ByteArrayOutputStream buf = new ByteArrayOutputStream();
            byte[] tmp = new byte[4096];
            long deadline = System.currentTimeMillis() + timeoutMs;
            while (true) {
                boolean progressed = false;
                while (in.available() > 0) {
                    int n = in.read(tmp, 0, Math.min(tmp.length, in.available()));
                    if (n <= 0) break;
                    progressed = true;
                    if (buf.size() < MAX_CMD_BYTES) {
                        buf.write(tmp, 0, Math.min(n, MAX_CMD_BYTES - buf.size()));
                    }
                }
                if (!isProcRunning(proc)) {
                    int n;
                    while ((n = in.read(tmp)) != -1) {
                        if (buf.size() < MAX_CMD_BYTES) {
                            buf.write(tmp, 0, Math.min(n, MAX_CMD_BYTES - buf.size()));
                        }
                    }
                    break;
                }
                if (System.currentTimeMillis() >= deadline) {
                    killProc(proc);
                    return new String[]{"", "command timed out"};
                }
                if (!progressed) {
                    try { Thread.sleep(10L); } catch (InterruptedException ie) { break; }
                }
            }
            return new String[]{new String(buf.toByteArray(), "UTF-8"), null};
        } catch (Throwable t) {
            if (proc != null) killProc(proc);
            return new String[]{"", t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage())};
        }
    }

    private static boolean isProcRunning(Process p) {
        try { p.exitValue(); return false; } catch (IllegalThreadStateException e) { return true; }
    }

    private static void killProc(Process p) {
        try { p.destroy(); } catch (Throwable ignored) {}
    }

    private static String filterNetstat(String raw) {
        StringBuffer sb = new StringBuffer();
        String[] lines = raw.split("\n");
        for (int i = 0; i < lines.length; i++) {
            String l = lines[i].trim();
            if (l.startsWith("TCP") || l.startsWith("UDP")) sb.append(l).append('\n');
        }
        return sb.toString();
    }

    private static String readTextFile(File f, int maxBytes) {
        FileInputStream fis = null;
        try {
            fis = new FileInputStream(f);
            byte[] buf = new byte[Math.min(maxBytes, 4096)];
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            int n;
            while (out.size() < maxBytes && (n = fis.read(buf, 0, Math.min(buf.length, maxBytes - out.size()))) > 0) {
                out.write(buf, 0, n);
            }
            return new String(out.toByteArray(), "UTF-8");
        } catch (Throwable ignored) {
            return "";
        } finally {
            if (fis != null) { try { fis.close(); } catch (Throwable ignored) {} }
        }
    }

    private static String readCmdline(File f, int maxBytes) {
        FileInputStream fis = null;
        try {
            fis = new FileInputStream(f);
            byte[] buf = new byte[maxBytes];
            int total = 0;
            while (total < maxBytes) {
                int n = fis.read(buf, total, maxBytes - total);
                if (n <= 0) break;
                total += n;
            }
            if (total <= 0) return "";
            for (int i = 0; i < total; i++) {
                byte b = buf[i];
                if (b == 0 || b == '\t' || b == '\r' || b == '\n') buf[i] = ' ';
            }
            return new String(buf, 0, total, "UTF-8").trim();
        } catch (Throwable ignored) {
            return "";
        } finally {
            if (fis != null) { try { fis.close(); } catch (Throwable ignored) {} }
        }
    }

    private static String cleanTab(String s) {
        return s.replace('\t', ' ').replace('\r', ' ').replace('\n', ' ');
    }

    private static boolean isDigits(String s) {
        if (s == null || s.length() == 0) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < '0' || c > '9') return false;
        }
        return true;
    }

    private static byte[] gzipBytes(byte[] src) {
        try {
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            GZIPOutputStream gz = new GZIPOutputStream(bos);
            gz.write(src);
            gz.close();
            return bos.toByteArray();
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static byte[] toUtf8(String s) {
        if (s == null || s.length() == 0) return new byte[0];
        try { return s.getBytes("UTF-8"); } catch (Throwable ignored) { return s.getBytes(); }
    }

    private static int clamp(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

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
        if (nativeTypes) { out.put(key, val); return; }
        out.put(key, toUtf8(val));
    }

    private static void setErr(Map out, boolean nativeTypes, String code, String msg) {
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "error_code", code);
        putStr(out, nativeTypes, "error_message", msg != null ? msg : code);
    }
}
