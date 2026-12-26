import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.lang.management.GarbageCollectorMXBean;
import java.lang.management.ManagementFactory;
import java.lang.management.MemoryMXBean;
import java.lang.management.MemoryPoolMXBean;
import java.lang.management.MemoryUsage;
import java.lang.reflect.Method;
import java.security.MessageDigest;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.zip.GZIPOutputStream;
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
    private static final String DIAGNOSTIC_COMMAND_NAME = "com.sun.management:type=DiagnosticCommand";
    private static final int MAX_HISTOGRAM_JSON_CHARS = 700000;
    private static final int HASH_BUFFER_SIZE = 262144;
    private static final long MIN_USABLE_SPACE_BYTES = 16L * 1024L * 1024L;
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
            } else if ("histogram".equals(action)) {
                handleHistogram(args, out);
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
        out.put("non_heap_committed", Long.toString(nonHeap.getCommitted()));
        out.put("non_heap_max", Long.toString(nonHeap.getMax()));
        out.put("object_pending_finalization_count", Integer.toString(memoryBean.getObjectPendingFinalizationCount()));
        out.put("jvm", property("java.version"));
        out.put("vm_name", property("java.vm.name"));

        // Optional memory pools & GC summaries (Java 5+)
        try {
            List pools = ManagementFactory.getMemoryPoolMXBeans();
            StringBuffer pBuf = new StringBuffer(512);
            pBuf.append('[');
            for (int i = 0; i < pools.size(); i++) {
                MemoryPoolMXBean mp = (MemoryPoolMXBean) pools.get(i);
                MemoryUsage u = mp.getUsage();
                if (i > 0) pBuf.append(',');
                pBuf.append("{\"name\":"); appendJsonStr(pBuf, mp.getName());
                pBuf.append(",\"type\":"); appendJsonStr(pBuf, String.valueOf(mp.getType()));
                pBuf.append(",\"used\":").append(u != null ? u.getUsed() : 0L);
                pBuf.append(",\"committed\":").append(u != null ? u.getCommitted() : 0L);
                pBuf.append(",\"max\":").append(u != null ? u.getMax() : -1L);
                pBuf.append('}');
            }
            pBuf.append(']');
            out.put("pools_json", pBuf.toString());
        } catch (Throwable ignored) {}

        try {
            List gcs = ManagementFactory.getGarbageCollectorMXBeans();
            StringBuffer gBuf = new StringBuffer(256);
            gBuf.append('[');
            for (int i = 0; i < gcs.size(); i++) {
                GarbageCollectorMXBean gc = (GarbageCollectorMXBean) gcs.get(i);
                if (i > 0) gBuf.append(',');
                gBuf.append("{\"name\":"); appendJsonStr(gBuf, gc.getName());
                gBuf.append(",\"count\":").append(gc.getCollectionCount());
                gBuf.append(",\"time_ms\":").append(gc.getCollectionTime());
                gBuf.append('}');
            }
            gBuf.append(']');
            out.put("gc_json", gBuf.toString());
        } catch (Throwable ignored) {}
    }

    private static void handleHistogram(Map args, Map out) {
        long startNanos = System.nanoTime();
        int top = parseBoundedInt(args, "top", 100, 1, 1000);
        boolean allObjects = boolArg(args, "all_objects", true);
        String classFilter = argStr(args, "class_filter", "").trim().toLowerCase(Locale.ENGLISH);

        String rawText;
        try {
            MBeanServer server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = new ObjectName(DIAGNOSTIC_COMMAND_NAME);
            if (!server.isRegistered(name)) {
                setErr(out, "unsupported", "DiagnosticCommand MBean is not registered on this JVM");
                return;
            }
            String[] cmdArgs = allObjects ? new String[] { "-all" } : new String[0];
            Object res = server.invoke(name, "gcClassHistogram",
                    new Object[] { cmdArgs },
                    new String[] { "[Ljava.lang.String;" });
            rawText = res != null ? String.valueOf(res) : "";
        } catch (Throwable t) {
            if (isUnavailableFailure(t)) {
                setErr(out, "unsupported", "gcClassHistogram is not available on this JVM: " + failureText(t));
            } else {
                setErr(out, "histogram_error", "gcClassHistogram failed: " + failureText(t));
            }
            return;
        }

        long totalInstances = 0L;
        long totalBytes = 0L;
        int matchedCount = 0;
        int returnedCount = 0;
        boolean truncated = false;
        StringBuffer entries = new StringBuffer(4096);
        entries.append('[');

        String[] lines = rawText.split("\n");
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i].trim();
            if (line.length() == 0) continue;
            if (line.startsWith("num ") || line.startsWith("---")) continue;
            if (line.startsWith("Total")) {
                String[] parts = line.split("\\s+");
                if (parts.length >= 3) {
                    try { totalInstances = Long.parseLong(parts[1]); } catch (Throwable ignored) {}
                    try { totalBytes = Long.parseLong(parts[2]); } catch (Throwable ignored) {}
                }
                continue;
            }
            // Format: "1:   12345   987654  java.lang.String (java.base@17)"
            String[] parts = line.split("\\s+");
            if (parts.length < 4) continue;
            String rankStr = parts[0];
            if (rankStr.endsWith(":")) rankStr = rankStr.substring(0, rankStr.length() - 1);
            int rank;
            long instances;
            long bytes;
            try {
                rank = Integer.parseInt(rankStr);
                instances = Long.parseLong(parts[1]);
                bytes = Long.parseLong(parts[2]);
            } catch (Throwable ignored) {
                continue;
            }
            String clsName = parts[3];
            String module = "";
            if (parts.length >= 5) {
                module = parts[4];
                if (module.startsWith("(") && module.endsWith(")") && module.length() > 2) {
                    module = module.substring(1, module.length() - 1);
                }
            }
            if (classFilter.length() > 0 && clsName.toLowerCase(Locale.ENGLISH).indexOf(classFilter) < 0) {
                continue;
            }
            matchedCount++;
            if (returnedCount >= top) {
                truncated = true;
                continue;
            }
            if (entries.length() > MAX_HISTOGRAM_JSON_CHARS) {
                truncated = true;
                continue;
            }
            if (returnedCount > 0) entries.append(',');
            returnedCount++;
            entries.append("{\"rank\":").append(rank);
            entries.append(",\"instances\":").append(instances);
            entries.append(",\"bytes\":").append(bytes);
            entries.append(",\"class_name\":"); appendJsonStr(entries, clsName);
            entries.append(",\"module\":"); appendJsonStr(entries, module);
            entries.append('}');
        }
        entries.append(']');

        long durationMs = (System.nanoTime() - startNanos) / 1000000L;
        if (durationMs < 0L) durationMs = 0L;

        StringBuffer json = new StringBuffer(entries.length() + 256);
        json.append("{\"all_objects\":").append(allObjects);
        json.append(",\"top\":").append(top);
        json.append(",\"class_filter\":"); appendJsonStr(json, classFilter);
        json.append(",\"total_instances\":").append(totalInstances);
        json.append(",\"total_bytes\":").append(totalBytes);
        json.append(",\"matched_classes\":").append(matchedCount);
        json.append(",\"returned_classes\":").append(returnedCount);
        json.append(",\"truncated\":").append(truncated);
        json.append(",\"elapsed_ms\":").append(durationMs);
        json.append(",\"duration_ms\":").append(durationMs);
        json.append(",\"classes\":").append(entries.toString());
        json.append('}');

        try {
            byte[] raw = json.toString().getBytes("UTF-8");
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            GZIPOutputStream gos = new GZIPOutputStream(bos);
            gos.write(raw);
            gos.finish();
            gos.close();
            out.put("ok", "1");
            out.put("z", "g");
            out.put("d", bos.toByteArray());
            out.put("all_objects", allObjects ? "1" : "0");
            out.put("total_instances", Long.toString(totalInstances));
            out.put("total_bytes", Long.toString(totalBytes));
            out.put("matched_classes", Integer.toString(matchedCount));
            out.put("returned_classes", Integer.toString(returnedCount));
            out.put("truncated", truncated ? "1" : "0");
            out.put("elapsed_ms", Long.toString(durationMs));
            out.put("duration_ms", Long.toString(durationMs));
            out.put("jvm", property("java.version"));
            out.put("vm_name", property("java.vm.name"));
        } catch (Throwable t) {
            setErr(out, "encode_error", "failed to compress histogram JSON: " + failureText(t));
        }
    }

    private static int parseBoundedInt(Map args, String key, int def, int min, int max) {
        String s = argStr(args, key, "").trim();
        if (s.length() == 0) return def;
        int v;
        try { v = Integer.parseInt(s); } catch (Throwable ignored) { return def; }
        if (v < min) return min;
        if (v > max) return max;
        return v;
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
                        String h = Integer.toHexString(c);
                        if (h.length() == 1) sb.append('0');
                        sb.append(h);
                    } else {
                        sb.append(c);
                    }
            }
        }
        sb.append('"');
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
            String stamp = "-" + System.currentTimeMillis() + "-" + (System.nanoTime() & 0xffffL);
            File defaultFile = new File(defaultDir, "java_pid" + resolvePidPart() + stamp + ".hprof");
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
        // Use canonical File for all subsequent operations so symlinks cannot redirect temp/rename.
        target = new File(canonicalPath);
        targetPath = canonicalPath;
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

        File spaceDir = parent != null ? parent : new File(".");
        Long usable = usableSpace(spaceDir);
        if (usable != null && usable.longValue() > 0L && usable.longValue() < MIN_USABLE_SPACE_BYTES) {
            setErr(out, "io_error", "insufficient disk space: " + usable.longValue()
                    + " bytes usable in " + spaceDir.getPath()
                    + ", require at least " + MIN_USABLE_SPACE_BYTES + " bytes");
            return;
        }

        File dumpFile = target;
        boolean usingTemp = target.exists();
        if (usingTemp) {
            dumpFile = new File(parent != null ? parent : new File("."), ".heap-" + System.currentTimeMillis() + "-" + (System.nanoTime() & 0xffffL) + ".hprof");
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

    private static String resolvePidPart() {
        try {
            Class ph = Class.forName("java.lang.ProcessHandle");
            Object current = ph.getMethod("current", new Class[0]).invoke(null, new Object[0]);
            Object pid = ph.getMethod("pid", new Class[0]).invoke(current, new Object[0]);
            if (pid != null) return String.valueOf(pid);
        } catch (Throwable ignored) {}
        try {
            String name = ManagementFactory.getRuntimeMXBean().getName();
            if (name != null) {
                int at = name.indexOf('@');
                if (at > 0) return name.substring(0, at);
            }
        } catch (Throwable ignored) {}
        return "0";
    }

    private static Long usableSpace(File dir) {
        try {
            Method m = File.class.getMethod("getUsableSpace", new Class[0]);
            Object value = m.invoke(dir, new Object[0]);
            if (value instanceof Long) return (Long) value;
            if (value instanceof Number) return Long.valueOf(((Number) value).longValue());
        } catch (Throwable ignored) {}
        return null;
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
