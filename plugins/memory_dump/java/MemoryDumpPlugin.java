import java.io.File;
import java.io.FileInputStream;
import java.lang.management.ManagementFactory;
import java.lang.management.MemoryMXBean;
import java.lang.management.MemoryUsage;
import java.lang.reflect.Method;
import java.security.MessageDigest;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import javax.management.MBeanServer;
import javax.management.MBeanServerConnection;
import javax.management.ObjectName;

/**
 * NoOne Memory Dump plugin for Java 5+ (bytecode 49.0).
 *
 * Writes a JVM heap dump through the platform MBeanServer's HotSpotDiagnostic
 * MXBean. The com.sun.management types are referenced only by name/reflection,
 * so the source compiles against the Java 5 runtime library. This source
 * compiles to exactly one class file: no inner or anonymous classes.
 */
public final class MemoryDumpPlugin {

    private static final String HOTSPOT_DIAGNOSTIC_NAME = "com.sun.management:type=HotSpotDiagnostic";
    private static final String HOTSPOT_DIAGNOSTIC_INTERFACE = "com.sun.management.HotSpotDiagnosticMXBean";
    private static final int HASH_BUFFER_SIZE = 262144;
    private static final char[] HEX = "0123456789abcdef".toCharArray();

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
        String action = argStr(args, "action", "dump").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "dump";
        try {
            if ("dump".equals(action)) {
                handleDump(args, out);
            } else if ("info".equals(action)) {
                handleInfo(out);
            } else {
                setErr(out, "invalid_action", "unsupported action: " + action);
            }
        } catch (Throwable t) {
            try {
                setFailure(out, t);
            } catch (Throwable ignored) {}
        }
    }

    // ==================== Actions ====================

    private static void handleInfo(Map out) {
        MemoryMXBean memoryBean = ManagementFactory.getMemoryMXBean();
        MemoryUsage heap = memoryBean.getHeapMemoryUsage();
        MemoryUsage nonHeap = memoryBean.getNonHeapMemoryUsage();
        out.put("ok", "1");
        out.put("heap_used", Long.toString(heap.getUsed()));
        out.put("heap_max", Long.toString(heap.getMax()));
        out.put("heap_committed", Long.toString(heap.getCommitted()));
        out.put("non_heap_used", Long.toString(nonHeap.getUsed()));
        out.put("jvm", property("java.version"));
        out.put("vm_name", property("java.vm.name"));
    }

    private static void handleDump(Map args, Map out) throws Exception {
        long startNanos = System.nanoTime();

        String rootsRaw = rootsArg(args);
        String rawPath = argStr(args, "path", "");
        String targetPath;
        if (rawPath.trim().length() == 0) {
            String defaultDir = property("java.io.tmpdir");
            String[] rootLines = rootsRaw.split("[\r\n,;]+");
            for (int i = 0; i < rootLines.length; i++) {
                String candidate = rootLines[i].trim();
                if (candidate.length() > 0) {
                    defaultDir = candidate;
                    break;
                }
            }
            if (defaultDir.length() == 0) defaultDir = ".";
            File defaultFile = new File(defaultDir, "noone-heap-" + System.currentTimeMillis() + "-" + (System.nanoTime() & 0xffffL) + ".hprof");
            targetPath = defaultFile.getAbsolutePath();
        } else {
            if (rawPath.indexOf('\0') >= 0) {
                setErr(out, "invalid_argument", "path contains a NUL character");
                return;
            }
            File requested = new File(rawPath);
            if (!requested.isAbsolute()) {
                setErr(out, "invalid_argument", "path must be absolute: " + rawPath);
                return;
            }
            targetPath = requested.getAbsolutePath();
        }

        File target = new File(targetPath);
        String canonicalPath = target.getCanonicalPath();
        if (!isWithinAllowedRoots(canonicalPath, rootsRaw)) {
            setErr(out, "permission_denied", "path is outside allowed_roots: " + canonicalPath);
            return;
        }
        if (target.isDirectory()) {
            setErr(out, "invalid_argument", "path is a directory: " + targetPath);
            return;
        }

        boolean overwrite = boolArg(args, "overwrite", true);
        boolean live = boolArg(args, "live", true);

        File parent = target.getParentFile();
        if (parent != null) {
            if (parent.exists()) {
                if (!parent.isDirectory()) {
                    setErr(out, "invalid_argument", "parent path is not a directory: " + parent.getPath());
                    return;
                }
            } else {
                boolean created = parent.mkdirs();
                if (!created && !parent.isDirectory()) {
                    setErr(out, "io_error", "failed to create parent directory: " + parent.getPath());
                    return;
                }
            }
        }

        if (target.exists() && !overwrite) {
            setErr(out, "output_exists", "file already exists (set overwrite=1 to replace): " + targetPath);
            return;
        }

        File dumpFile = target;
        boolean usingTemp = target.exists();
        if (usingTemp) {
            dumpFile = new File(parent != null ? parent : new File("."), ".noone-dump-" + System.currentTimeMillis() + "-" + (System.nanoTime() & 0xffffL) + ".hprof");
        }

        try {
            Throwable failure = invokeDumpHeap(dumpFile.getAbsolutePath(), live);
            if (failure != null) {
                setFailure(out, failure);
                return;
            }
            if (!dumpFile.isFile()) {
                setErr(out, "io_error", "dumpHeap completed but output file was not created: " + targetPath);
                return;
            }
            if (dumpFile.length() <= 0L) {
                setErr(out, "io_error", "heap dump file is empty: " + targetPath);
                return;
            }
            if (usingTemp) {
                if (!dumpFile.renameTo(target)) {
                    if (target.exists() && !target.delete()) {
                        setErr(out, "io_error", "failed to replace existing file: " + targetPath);
                        return;
                    }
                    if (!dumpFile.renameTo(target)) {
                        setErr(out, "io_error", "failed to move temporary dump into place: " + targetPath);
                        return;
                    }
                }
                dumpFile = target;
            }
        } finally {
            if (usingTemp && dumpFile != target && dumpFile.exists()) {
                dumpFile.delete();
            }
        }

        long fileSize = target.length();

        String sha256 = sha256Hex(target);
        long durationMs = (System.nanoTime() - startNanos) / 1000000L;
        if (durationMs < 0L) durationMs = 0L;

        out.put("ok", "1");
        out.put("path", targetPath);
        out.put("file_size", Long.toString(fileSize));
        out.put("sha256", sha256);
        out.put("live", live ? "1" : "0");
        out.put("format", "hprof");
        out.put("duration_ms", Long.toString(durationMs));
        out.put("jvm", property("java.version"));
        out.put("vm_name", property("java.vm.name"));
    }

    // ==================== Heap dump invocation ====================

    /**
     * Returns null on success, otherwise the Throwable that describes why the
     * dump could not be produced. The HotSpotDiagnostic MXBean is first invoked
     * through the standard platform MBeanServer. If the bean or dumpHeap
     * operation is unavailable, a newPlatformMXBeanProxy fallback is attempted
     * with the interface still loaded only by reflection.
     */
    private static Throwable invokeDumpHeap(String outputPath, boolean live) {
        Throwable directFailure = null;
        try {
            MBeanServer server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = new ObjectName(HOTSPOT_DIAGNOSTIC_NAME);
            server.invoke(name, "dumpHeap",
                    new Object[] { outputPath, Boolean.valueOf(live) },
                    new String[] { "java.lang.String", "boolean" });
            return null;
        } catch (Throwable t) {
            directFailure = t;
        }
        if (!isUnavailableFailure(directFailure)) return directFailure;

        try {
            invokeDumpHeapViaProxy(outputPath, live);
            return null;
        } catch (Throwable fallbackFailure) {
            return new RuntimeException(
                    "dumpHeap unavailable: " + failureText(directFailure)
                    + "; MXBean proxy fallback failed: " + failureText(fallbackFailure));
        }
    }

    private static void invokeDumpHeapViaProxy(String outputPath, boolean live) throws Exception {
        Class iface = loadClass(HOTSPOT_DIAGNOSTIC_INTERFACE);
        if (iface == null) throw new ClassNotFoundException(HOTSPOT_DIAGNOSTIC_INTERFACE);
        MBeanServer server = ManagementFactory.getPlatformMBeanServer();
        Method proxyMethod = ManagementFactory.class.getMethod("newPlatformMXBeanProxy",
                new Class[] { MBeanServerConnection.class, String.class, Class.class });
        Object proxy = proxyMethod.invoke(null,
                new Object[] { server, HOTSPOT_DIAGNOSTIC_NAME, iface });
        if (proxy == null) throw new IllegalStateException("newPlatformMXBeanProxy returned null");
        Method dumpHeapMethod = iface.getMethod("dumpHeap", new Class[] { String.class, Boolean.TYPE });
        dumpHeapMethod.invoke(proxy, new Object[] { outputPath, Boolean.valueOf(live) });
    }

    private static Class loadClass(String name) {
        ClassLoader context = null;
        try { context = Thread.currentThread().getContextClassLoader(); } catch (Throwable ignored) {}
        ClassLoader own = MemoryDumpPlugin.class.getClassLoader();
        ClassLoader management = ManagementFactory.class.getClassLoader();
        ClassLoader system = null;
        try { system = ClassLoader.getSystemClassLoader(); } catch (Throwable ignored) {}
        ClassLoader[] loaders = new ClassLoader[] { context, own, management, system };
        for (int i = 0; i < loaders.length; i++) {
            if (loaders[i] == null) continue;
            try {
                return Class.forName(name, false, loaders[i]);
            } catch (Throwable ignored) {}
        }
        try {
            return Class.forName(name, false, null);
        } catch (Throwable ignored) {}
        try {
            return Class.forName(name);
        } catch (Throwable ignored) {}
        return null;
    }

    private static boolean isUnavailableFailure(Throwable t) {
        String text = failureText(t).toLowerCase(Locale.ENGLISH);
        return text.indexOf("instancenotfound") >= 0
                || text.indexOf("instance not found") >= 0
                || text.indexOf("not registered") >= 0
                || text.indexOf("nosuchmethod") >= 0
                || text.indexOf("no such method") >= 0
                || text.indexOf("nosuchoperation") >= 0
                || text.indexOf("no such operation") >= 0
                || text.indexOf("unsupportedoperation") >= 0
                || text.indexOf("unsupported") >= 0
                || text.indexOf("not supported") >= 0
                || text.indexOf("classnotfound") >= 0
                || text.indexOf("noclassdeffound") >= 0;
    }

    private static void setFailure(Map out, Throwable t) {
        String detail = failureText(t);
        String lower = detail.toLowerCase(Locale.ENGLISH);
        if (lower.indexOf("already exists") >= 0 || lower.indexOf("file exists") >= 0) {
            setErr(out, "output_exists", "heap dump output already exists: " + detail);
        } else if (lower.indexOf("unsupportedoperation") >= 0
                || lower.indexOf("no such method") >= 0
                || lower.indexOf("nosuchmethod") >= 0
                || lower.indexOf("no such operation") >= 0
                || lower.indexOf("nosuchoperation") >= 0
                || lower.indexOf("instancenotfound") >= 0
                || lower.indexOf("instance not found") >= 0
                || lower.indexOf("not registered") >= 0
                || lower.indexOf("unsupported") >= 0
                || lower.indexOf("not supported") >= 0
                || lower.indexOf("classnotfound") >= 0
                || lower.indexOf("noclassdeffound") >= 0) {
            setErr(out, "unsupported_jvm", "HotSpotDiagnostic MXBean dumpHeap is not available: " + detail);
        } else if (lower.indexOf("accesscontrol") >= 0
                || lower.indexOf("securityexception") >= 0
                || lower.indexOf("accessdenied") >= 0
                || lower.indexOf("permission denied") >= 0
                || lower.indexOf("permission") >= 0
                || lower.indexOf("not permitted") >= 0
                || lower.indexOf("read-only file system") >= 0
                || lower.indexOf("read only file system") >= 0
                || lower.indexOf("denied") >= 0) {
            setErr(out, "permission_denied", "heap dump permission denied: " + detail);
        } else if (lower.indexOf("outofmemory") >= 0) {
            setErr(out, "io_error", "heap dump failed due to insufficient memory: " + detail);
        } else {
            setErr(out, "io_error", "heap dump failed: " + detail);
        }
    }

    private static String failureText(Throwable t) {
        if (t == null) return "unknown error";
        StringBuffer sb = new StringBuffer();
        Throwable cur = t;
        for (int depth = 0; cur != null && depth < 16; depth++) {
            if (depth > 0) sb.append(" <- ");
            try {
                sb.append(cur.getClass().getName());
                String message = cur.getMessage();
                if (message != null && message.length() > 0) sb.append(": ").append(message);
            } catch (Throwable ignored) {}
            Throwable next = null;
            try { next = cur.getCause(); } catch (Throwable ignored) {}
            if (next == null || next == cur) next = targetExceptionOf(cur);
            if (next == null || next == cur) break;
            cur = next;
        }
        return sb.toString();
    }

    private static Throwable targetExceptionOf(Throwable t) {
        try {
            Method method = t.getClass().getMethod("getTargetException", new Class[0]);
            Object target = method.invoke(t, new Object[0]);
            if (target instanceof Throwable) return (Throwable) target;
        } catch (Throwable ignored) {}
        return null;
    }

    // ==================== File argument helpers ====================

    private static boolean isWithinAllowedRoots(String canonicalTarget, String allowedRootsRaw) {
        if (allowedRootsRaw == null) return true;
        String[] lines = allowedRootsRaw.split("\n");
        boolean hasRoot = false;
        boolean caseInsensitive = File.separatorChar == '\\';
        String target = caseInsensitive ? canonicalTarget.toLowerCase(Locale.ENGLISH) : canonicalTarget;
        for (int i = 0; i < lines.length; i++) {
            String rootText = lines[i];
            if (rootText == null) continue;
            rootText = rootText.trim();
            if (rootText.length() == 0) continue;
            hasRoot = true;
            String rootCanonical;
            try {
                rootCanonical = new File(rootText).getCanonicalPath();
            } catch (Throwable ignored) {
                continue;
            }
            rootCanonical = trimTrailingSeparators(rootCanonical);
            if (caseInsensitive) rootCanonical = rootCanonical.toLowerCase(Locale.ENGLISH);
            if (target.equals(rootCanonical)) return true;
            String prefix = rootCanonical.endsWith(File.separator)
                    ? rootCanonical : (rootCanonical + File.separator);
            if (target.startsWith(prefix)) return true;
        }
        return !hasRoot;
    }

    private static String trimTrailingSeparators(String path) {
        if (path == null || path.length() == 0) return path;
        while (path.length() > 1) {
            char last = path.charAt(path.length() - 1);
            if (last != '/' && last != '\\') break;
            if (path.length() == 3 && path.charAt(1) == ':') break;
            path = path.substring(0, path.length() - 1);
        }
        return path;
    }

    private static String rootsArg(Map args) {
        if (args == null) return "";
        Object value;
        try { value = args.get("allowed_roots"); } catch (Throwable t) { return ""; }
        if (value == null) return "";
        if (value instanceof List) {
            List list = (List) value;
            StringBuffer joined = new StringBuffer();
            for (int i = 0; i < list.size(); i++) {
                if (i > 0) joined.append('\n');
                Object item = list.get(i);
                if (item instanceof byte[]) {
                    try { joined.append(new String((byte[]) item, "UTF-8")); }
                    catch (Throwable ignored) {}
                } else if (item != null) {
                    joined.append(String.valueOf(item));
                }
            }
            return joined.toString();
        }
        if (value instanceof byte[]) {
            try { return new String((byte[]) value, "UTF-8"); }
            catch (Throwable ignored) { return ""; }
        }
        try { return String.valueOf(value); } catch (Throwable t) { return ""; }
    }

    private static boolean boolArg(Map args, String key, boolean def) {
        String value = argStr(args, key, "");
        if (value == null) return def;
        value = value.trim();
        if (value.length() == 0) return def;
        if ("1".equals(value) || "true".equalsIgnoreCase(value)) return true;
        if ("0".equals(value) || "false".equalsIgnoreCase(value)) return false;
        return false;
    }

    private static String argStr(Map args, String key, String def) {
        if (args == null) return def;
        Object value;
        try { value = args.get(key); } catch (Throwable t) { return def; }
        if (value == null) return def;
        if (value instanceof byte[]) {
            try { return new String((byte[]) value, "UTF-8"); }
            catch (Throwable t) { return def; }
        }
        try { return String.valueOf(value); } catch (Throwable t) { return def; }
    }

    private static String property(String key) {
        try {
            String value = System.getProperty(key);
            return value != null ? value : "";
        } catch (Throwable t) {
            return "";
        }
    }

    // ==================== Result helpers ====================

    private static String sha256Hex(File file) throws Exception {
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        FileInputStream input = null;
        try {
            input = new FileInputStream(file);
            byte[] buffer = new byte[HASH_BUFFER_SIZE];
            int read;
            while ((read = input.read(buffer)) != -1) {
                if (read > 0) digest.update(buffer, 0, read);
            }
        } finally {
            if (input != null) {
                try { input.close(); } catch (Throwable ignored) {}
            }
        }
        byte[] bytes = digest.digest();
        StringBuffer hex = new StringBuffer(bytes.length * 2);
        for (int i = 0; i < bytes.length; i++) {
            int value = bytes[i] & 0xff;
            hex.append(HEX[value >>> 4]);
            hex.append(HEX[value & 0x0f]);
        }
        return hex.toString();
    }

    private static void setErr(Map out, String code, String message) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", message != null && message.length() > 0 ? message : code);
    }
}
