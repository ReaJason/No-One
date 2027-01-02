import java.io.ByteArrayOutputStream;
import java.lang.management.ManagementFactory;
import java.lang.management.RuntimeMXBean;
import java.lang.management.ThreadMXBean;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.Locale;
import java.util.Map;
import java.util.zip.GZIPOutputStream;
import javax.management.MBeanInfo;
import javax.management.MBeanOperationInfo;
import javax.management.MBeanServer;
import javax.management.ObjectName;

/**
 * NoOne Java Runtime Inspector probe plugin for Java 5+ (bytecode 49.0).
 *
 * Designed to execute with cache=false (inline) so it never occupies one of the
 * connector's 16 LRU plugin cache slots. Single top-level class: no inner or
 * anonymous classes.
 */
public final class JavaInspectorProbePlugin {

    private static final String DIAG_CMD_NAME = "com.sun.management:type=DiagnosticCommand";
    private static final String HOTSPOT_DIAG_NAME = "com.sun.management:type=HotSpotDiagnostic";
    private static final String HOTSPOT_DIAG_IFACE = "com.sun.management.HotSpotDiagnosticMXBean";

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action)) return false;
        if (ctx.length < 3 || !(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        runExec((Map) ctx[1], (Map) ctx[2]);
        return true;
    }

    private static void runExec(Map args, Map out) {
        String action = argStr(args, "action", "probe").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "probe";
        if (!"probe".equals(action)) {
            setErr(out, "invalid_action", "unsupported probe action: " + action);
            return;
        }
        try {
            handleProbe(out);
        } catch (Throwable t) {
            setErr(out, "probe_failed", t.getClass().getName() + ": " + safeMsg(t));
        }
    }

    private static void handleProbe(Map out) {
        String javaVer = prop("java.version");
        String vmName = prop("java.vm.name");
        String vmVer = prop("java.vm.version");
        String vendor = prop("java.vendor");
        String javaHome = prop("java.home");
        String classVer = prop("java.class.version");
        int classMajor = parseClassMajor(classVer);

        String pid = detectPid();
        long startTimeMs = 0L;
        long uptimeMs = 0L;
        try {
            RuntimeMXBean rt = ManagementFactory.getRuntimeMXBean();
            startTimeMs = rt.getStartTime();
            uptimeMs = rt.getUptime();
        } catch (Throwable ignored) {}

        boolean hasThreadMXBean = false;
        boolean hasDeadlock = false;
        boolean hasLockDetails = false;
        boolean hasCpuTime = false;
        try {
            ThreadMXBean tb = ManagementFactory.getThreadMXBean();
            if (tb != null) {
                hasThreadMXBean = true;
                Class tc = tb.getClass();
                hasDeadlock = hasMethod(tc, "findDeadlockedThreads", new Class[0])
                        || hasMethod(tc, "findMonitorDeadlockedThreads", new Class[0]);
                hasLockDetails = hasMethod(tc, "getThreadInfo",
                        new Class[] { long[].class, Boolean.TYPE, Boolean.TYPE });
                try {
                    hasCpuTime = tb.isThreadCpuTimeSupported() && tb.isThreadCpuTimeEnabled();
                } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}

        boolean hasDiagCmd = probeDiagnosticCommand();
        boolean hasHeapDump = probeHeapDump();
        boolean clClassesReadable = probeFieldAccessible(ClassLoader.class, "classes");
        boolean threadLocalsReadable = probeFieldAccessible(Thread.class, "threadLocals");
        boolean hasModuleApi = hasMethod(Class.class, "getModule", new Class[0]);
        boolean moduleRestricted = hasModuleApi && (!clClassesReadable || !threadLocalsReadable);

        StringBuffer json = new StringBuffer(1024);
        json.append('{');
        json.append("\"java_version\":"); appendJsonStr(json, javaVer);
        json.append(",\"java_vm_name\":"); appendJsonStr(json, vmName);
        json.append(",\"java_vm_version\":"); appendJsonStr(json, vmVer);
        json.append(",\"java_vendor\":"); appendJsonStr(json, vendor);
        json.append(",\"java_home\":"); appendJsonStr(json, javaHome);
        json.append(",\"class_version\":"); appendJsonStr(json, classVer);
        json.append(",\"class_major\":").append(classMajor);
        json.append(",\"pid\":"); appendJsonStr(json, pid);
        json.append(",\"start_time_ms\":").append(startTimeMs);
        json.append(",\"uptime_ms\":").append(uptimeMs);
        json.append(",\"capabilities\":{");
        json.append("\"thread_mxbean\":").append(hasThreadMXBean);
        json.append(",\"deadlock_detection\":").append(hasDeadlock);
        json.append(",\"lock_details\":").append(hasLockDetails);
        json.append(",\"thread_cpu_time\":").append(hasCpuTime);
        json.append(",\"diagnostic_command\":").append(hasDiagCmd);
        json.append(",\"heap_dump\":").append(hasHeapDump);
        json.append(",\"module_access_restricted\":").append(moduleRestricted);
        json.append(",\"classloader_classes_readable\":").append(clClassesReadable);
        json.append(",\"thread_locals_readable\":").append(threadLocalsReadable);
        json.append("}}");

        writeGzipJson(out, json.toString());
    }

    private static boolean probeDiagnosticCommand() {
        try {
            MBeanServer server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = new ObjectName(DIAG_CMD_NAME);
            if (!server.isRegistered(name)) return false;
            MBeanInfo info = server.getMBeanInfo(name);
            if (info == null) return false;
            MBeanOperationInfo[] ops = info.getOperations();
            if (ops == null) return false;
            for (int i = 0; i < ops.length; i++) {
                if ("gcClassHistogram".equals(ops[i].getName())) return true;
            }
        } catch (Throwable ignored) {}
        return false;
    }

    private static boolean probeHeapDump() {
        try {
            MBeanServer server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = new ObjectName(HOTSPOT_DIAG_NAME);
            if (server.isRegistered(name)) return true;
        } catch (Throwable ignored) {}
        try {
            Class.forName(HOTSPOT_DIAG_IFACE, false, ManagementFactory.class.getClassLoader());
            return true;
        } catch (Throwable ignored) {}
        return false;
    }

    private static boolean probeFieldAccessible(Class owner, String fieldName) {
        try {
            Field f = owner.getDeclaredField(fieldName);
            f.setAccessible(true);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean hasMethod(Class owner, String name, Class[] params) {
        try {
            owner.getMethod(name, params);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String detectPid() {
        try {
            Class ph = Class.forName("java.lang.ProcessHandle");
            Method current = ph.getMethod("current", new Class[0]);
            Object handle = current.invoke(null, new Object[0]);
            if (handle != null) {
                Method pidMethod = ph.getMethod("pid", new Class[0]);
                Object val = pidMethod.invoke(handle, new Object[0]);
                if (val != null) return String.valueOf(val);
            }
        } catch (Throwable ignored) {}
        try {
            String name = ManagementFactory.getRuntimeMXBean().getName();
            if (name != null) {
                int at = name.indexOf('@');
                if (at > 0) return name.substring(0, at);
                return name;
            }
        } catch (Throwable ignored) {}
        return "";
    }

    private static int parseClassMajor(String ver) {
        if (ver == null || ver.length() == 0) return 0;
        int dot = ver.indexOf('.');
        String head = dot > 0 ? ver.substring(0, dot) : ver;
        try { return Integer.parseInt(head.trim()); } catch (Throwable ignored) { return 0; }
    }

    private static void writeGzipJson(Map out, String json) {
        try {
            byte[] raw = json.getBytes("UTF-8");
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            GZIPOutputStream gos = new GZIPOutputStream(bos);
            gos.write(raw);
            gos.finish();
            gos.close();
            out.put("ok", "1");
            out.put("z", "g");
            out.put("d", bos.toByteArray());
        } catch (Throwable t) {
            setErr(out, "encode_error", "failed to compress probe JSON: " + safeMsg(t));
        }
    }

    private static void appendJsonStr(StringBuffer sb, String s) {
        if (s == null) {
            sb.append("\"\"");
            return;
        }
        sb.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\b': sb.append("\\b"); break;
                case '\f': sb.append("\\f"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (c < 0x20) {
                        sb.append("\\u00");
                        String hex = Integer.toHexString(c);
                        if (hex.length() == 1) sb.append('0');
                        sb.append(hex);
                    } else {
                        sb.append(c);
                    }
            }
        }
        sb.append('"');
    }

    private static String argStr(Map args, String key, String def) {
        if (args == null) return def;
        Object val;
        try { val = args.get(key); } catch (Throwable t) { return def; }
        if (val == null) return def;
        if (val instanceof byte[]) {
            try { return new String((byte[]) val, "UTF-8"); } catch (Throwable t) { return def; }
        }
        try { return String.valueOf(val); } catch (Throwable t) { return def; }
    }

    private static String prop(String key) {
        try {
            String v = System.getProperty(key);
            return v != null ? v : "";
        } catch (Throwable t) {
            return "";
        }
    }

    private static String safeMsg(Throwable t) {
        if (t == null) return "";
        try {
            String m = t.getMessage();
            return m != null ? m : "";
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static void setErr(Map out, String code, String message) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", message != null && message.length() > 0 ? message : code);
    }
}
