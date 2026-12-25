import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.PrintWriter;
import java.io.StringWriter;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Enumeration;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.jar.Attributes;
import java.util.jar.Manifest;
import java.util.zip.CRC32;
import java.util.zip.DataFormatException;
import java.util.zip.Inflater;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;

/**
 * NoOne JAR host plugin (java.code_exec.jar.host v1.0.0) backing java.jar v1.0.0.
 *
 * Supports dual-mode JAR loading:
 * - Disk mode (<= 128 MiB): reads via ZipFile without unpacking classes; unload preserves file.
 * - Memory mode (inline <= 256 KiB or chunked upload <= 16 MiB): parses ZIP Central Directory
 *   directly from byte[] in memory (STORED/DEFLATED + CRC32 verification), zero disk artifacts.
 *
 * Supports Multi-Release JARs (META-INF/versions/<v>/), ZIP-slip/ZIP-bomb guards, parent
 * ClassLoader chains (jdk_only default, target_tccl, target_system, jar), paginated class
 * and resource browsing, reflection describe (no <clinit>), invoke, and run_main with TCCL
 * restore in finally.
 *
 * Single top-level class, Java 1.5 compatible (major 49.0), zero inner/anonymous classes.
 */
public final class JavaCodeExecJarHostPlugin extends ClassLoader implements Runnable {

    private static final long MAX_DISK_JAR_BYTES = 128L * 1024L * 1024L;
    private static final int MAX_MEM_JAR_BYTES = 16 * 1024 * 1024;
    private static final int MAX_ENTRIES = 65536;
    private static final long MAX_TOTAL_UNCOMPRESSED = 512L * 1024L * 1024L;
    private static final long HIGH_VOLUME_THRESHOLD = 4L * 1024L * 1024L;
    private static final int MAX_RATIO = 100;
    private static final int MAX_PAGE_LIMIT = 500;
    private static final int MAX_RESULT_BYTES = 160 * 1024;
    private static final int MAX_STACK_BYTES = 64 * 1024;
    private static final int DEFAULT_TIMEOUT_MS = 10000;
    private static final int MAX_TIMEOUT_MS = 60000;
    private static final String HEX = "0123456789abcdef";

    // Dispatcher role
    private volatile Object hostRef;

    // JAR ClassLoader role
    private final String mode;
    private final String jarId;
    private final ZipFile diskZip;
    private final byte[] memZipBytes;
    private final Map memEntries; // name -> int[]{compMethod, compSize, uncompSize, crc, localHeaderOffset}
    private final Map logicalToPhysical; // logical entry path -> actual zip entry path (Multi-Release resolved)
    private final List classNames;
    private final List resourceNames;
    private final String mainClass;
    private final boolean multiRelease;
    private final int jvmFeature;
    private volatile boolean closed;

    // Worker role
    private final JavaCodeExecJarHostPlugin workerLoader;
    private final String workerClass;
    private final String workerMethod;
    private final boolean workerIsMain;
    private final List workerArgStrings;
    private volatile boolean workerDone;
    private volatile boolean workerOk;
    private volatile String workerErrCode;
    private volatile String workerErrMsg;
    private volatile String workerResult;
    private volatile String workerResultType;
    private volatile String workerExClass;
    private volatile String workerExMsg;
    private volatile String workerStack;
    private volatile String workerStackTrunc;

    public JavaCodeExecJarHostPlugin() {
        super();
        this.mode = null;
        this.jarId = null;
        this.diskZip = null;
        this.memZipBytes = null;
        this.memEntries = null;
        this.logicalToPhysical = null;
        this.classNames = null;
        this.resourceNames = null;
        this.mainClass = "";
        this.multiRelease = false;
        this.jvmFeature = 8;
        this.workerLoader = null;
        this.workerClass = null;
        this.workerMethod = null;
        this.workerIsMain = false;
        this.workerArgStrings = null;
    }

    private JavaCodeExecJarHostPlugin(
            ClassLoader parent,
            String mode,
            String jarId,
            ZipFile diskZip,
            byte[] memZipBytes,
            Map memEntries,
            Map logicalToPhysical,
            List classNames,
            List resourceNames,
            String mainClass,
            boolean multiRelease,
            int jvmFeature) {
        super(parent);
        this.mode = mode;
        this.jarId = jarId;
        this.diskZip = diskZip;
        this.memZipBytes = memZipBytes;
        this.memEntries = memEntries;
        this.logicalToPhysical = logicalToPhysical;
        this.classNames = classNames;
        this.resourceNames = resourceNames;
        this.mainClass = mainClass == null ? "" : mainClass;
        this.multiRelease = multiRelease;
        this.jvmFeature = jvmFeature;
        this.workerLoader = null;
        this.workerClass = null;
        this.workerMethod = null;
        this.workerIsMain = false;
        this.workerArgStrings = null;
    }

    private JavaCodeExecJarHostPlugin(
            JavaCodeExecJarHostPlugin workerLoader,
            String workerClass,
            String workerMethod,
            boolean workerIsMain,
            List workerArgStrings) {
        super();
        this.mode = null;
        this.jarId = null;
        this.diskZip = null;
        this.memZipBytes = null;
        this.memEntries = null;
        this.logicalToPhysical = null;
        this.classNames = null;
        this.resourceNames = null;
        this.mainClass = "";
        this.multiRelease = false;
        this.jvmFeature = 8;
        this.workerLoader = workerLoader;
        this.workerClass = workerClass;
        this.workerMethod = workerMethod;
        this.workerIsMain = workerIsMain;
        this.workerArgStrings = workerArgStrings;
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String cmd = (String) ctx[0];
        if ("host_bind".equals(cmd)) {
            if (ctx.length >= 2) this.hostRef = ctx[1];
            return true;
        }
        if ("jar_close".equals(cmd)) {
            closeJar();
            return true;
        }
        if ("close".equals(cmd)) {
            if (jarId != null) closeJar();
            return true;
        }
        if ("exec".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private synchronized void closeJar() {
        closed = true;
        if (diskZip != null) {
            try { diskZip.close(); } catch (IOException ignored) {}
        }
        if (memEntries != null) {
            memEntries.clear();
        }
        if (logicalToPhysical != null) {
            logicalToPhysical.clear();
        }
    }

    protected Class findClass(String name) throws ClassNotFoundException {
        if (closed || logicalToPhysical == null) throw new ClassNotFoundException(name);
        String entryName = name.replace('.', '/') + ".class";
        byte[] data = readLogicalEntry(entryName);
        if (data == null) throw new ClassNotFoundException(name);
        return defineClass(name, data, 0, data.length);
    }

    public InputStream getResourceAsStream(String name) {
        if (name == null || closed || logicalToPhysical == null) return super.getResourceAsStream(name);
        String clean = name;
        while (clean.startsWith("/")) clean = clean.substring(1);
        byte[] data = readLogicalEntry(clean);
        if (data != null) return new ByteArrayInputStream(data);
        return super.getResourceAsStream(name);
    }

    private byte[] readLogicalEntry(String logicalName) {
        if (closed || logicalToPhysical == null) return null;
        String physical = (String) logicalToPhysical.get(logicalName);
        if (physical == null) return null;
        try {
            if (diskZip != null) {
                ZipEntry ze = diskZip.getEntry(physical);
                if (ze == null) return null;
                InputStream is = diskZip.getInputStream(ze);
                try {
                    return readStreamAll(is, (int) Math.min(Math.max(ze.getSize(), 64L), 32L * 1024L * 1024L));
                } finally {
                    is.close();
                }
            }
            if (memEntries != null && memZipBytes != null) {
                long[] rec = (long[]) memEntries.get(physical);
                if (rec == null) return null;
                return inflateMemEntry(memZipBytes, rec);
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        Object host = this.hostRef;
        if (host == null) {
            setErr(out, "host_not_bound", "JAR host requires java.code_exec.host binding");
            return;
        }
        try {
            String action = argString(args, "action", "").trim().toLowerCase();
            if ("load_disk".equals(action)) {
                handleLoadDisk(host, args, out);
                return;
            }
            if ("load_memory".equals(action)) {
                handleLoadMemory(host, args, out);
                return;
            }
            if ("list_jars".equals(action)) {
                List list = new ArrayList();
                host.equals(new Object[]{"list_jars", list});
                out.put("ok", "1");
                out.put("jars", list);
                out.put("count", String.valueOf(list.size()));
                return;
            }
            if ("list_classes".equals(action)) {
                handleListClasses(host, args, out);
                return;
            }
            if ("describe".equals(action)) {
                handleDescribe(host, args, out);
                return;
            }
            if ("invoke".equals(action)) {
                handleInvoke(host, args, out, false);
                return;
            }
            if ("run_main".equals(action)) {
                handleInvoke(host, args, out, true);
                return;
            }
            if ("unload".equals(action)) {
                String targetJarId = argString(args, "jar_id", "").trim();
                boolean force = isTrue(argString(args, "force", "0"));
                host.equals(new Object[]{"remove_jar", targetJarId, Boolean.valueOf(force), out});
                return;
            }
            if ("export_classpath_jar".equals(action)) {
                handleExportClasspathJar(host, args, out);
                return;
            }
            setErr(out, "invalid_action", "unsupported jar action: " + action);
        } catch (Throwable t) {
            putException(out, t);
            setErr(out, "jar_error", t.getMessage() != null ? t.getMessage() : t.getClass().getName());
        } finally {
            if (!out.containsKey("duration_ms")) {
                out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            }
        }
    }

    private void handleLoadDisk(Object host, Map args, Map out) throws Exception {
        String path = argString(args, "path", "").trim();
        if (path.length() == 0 || path.indexOf('\0') >= 0) {
            setErr(out, "invalid_argument", "valid JAR file path is required");
            return;
        }
        File file = new File(path);
        if (!file.isFile()) {
            setErr(out, "not_found", "JAR file not found: " + path);
            return;
        }
        long size = file.length();
        if (size <= 0 || size > MAX_DISK_JAR_BYTES) {
            setErr(out, "payload_too_large", "disk JAR size " + size + " exceeds limit " + MAX_DISK_JAR_BYTES);
            return;
        }
        String parentKind = argString(args, "parent_kind", "jdk_only").trim().toLowerCase();
        if (parentKind.length() == 0) parentKind = "jdk_only";
        String parentJarId = argString(args, "parent_jar_id", "").trim();
        ClassLoader parent = resolveParent(host, parentKind, parentJarId, out);
        if (parent == null) return;

        int jvmFeat = detectJvmFeatureVersion();
        ZipFile zf = new ZipFile(file);
        boolean okCommit = false;
        try {
            Enumeration en = zf.entries();
            int count = 0;
            long totalUncomp = 0L;
            List rawNames = new ArrayList();
            while (en.hasMoreElements()) {
                ZipEntry ze = (ZipEntry) en.nextElement();
                count++;
                if (count > MAX_ENTRIES) {
                    setErr(out, "zip_bomb_detected", "JAR exceeds max entry count " + MAX_ENTRIES);
                    return;
                }
                String name = ze.getName();
                if (!isSafeZipEntryName(name)) {
                    setErr(out, "zip_slip_detected", "unsafe JAR entry path: " + name);
                    return;
                }
                if (ze.isDirectory()) continue;
                long cSize = ze.getCompressedSize();
                long uSize = ze.getSize();
                if (uSize > 0) {
                    totalUncomp += uSize;
                    if (totalUncomp > MAX_TOTAL_UNCOMPRESSED) {
                        setErr(out, "zip_bomb_detected", "JAR uncompressed size exceeds limit " + MAX_TOTAL_UNCOMPRESSED);
                        return;
                    }
                    if (uSize > HIGH_VOLUME_THRESHOLD && cSize > 0 && (uSize / cSize) > MAX_RATIO) {
                        setErr(out, "zip_bomb_detected", "suspicious compression ratio on entry: " + name);
                        return;
                    }
                }
                rawNames.add(name);
            }

            String manifestMain = "";
            boolean isMultiRelease = false;
            ZipEntry mfEntry = zf.getEntry("META-INF/MANIFEST.MF");
            if (mfEntry != null) {
                InputStream mis = zf.getInputStream(mfEntry);
                try {
                    Manifest mf = new Manifest(mis);
                    Attributes attrs = mf.getMainAttributes();
                    String mc = attrs.getValue("Main-Class");
                    if (mc != null) manifestMain = mc.trim();
                    String mr = attrs.getValue("Multi-Release");
                    isMultiRelease = "true".equalsIgnoreCase(mr != null ? mr.trim() : "");
                } finally {
                    mis.close();
                }
            }

            Map logicalMap = new LinkedHashMap();
            List classes = new ArrayList();
            List resources = new ArrayList();
            buildLogicalIndex(rawNames, isMultiRelease, jvmFeat, logicalMap, classes, resources);

            String sha = fileSha256Hex(file);
            String newJarId = "jar_" + randomHex(8);
            String label = argString(args, "label", "").trim();
            if (label.length() == 0) label = file.getName();

            JavaCodeExecJarHostPlugin jarLoader = new JavaCodeExecJarHostPlugin(
                    parent, "disk", newJarId, zf, null, null, logicalMap, classes, resources, manifestMain, isMultiRelease, jvmFeat);
            long loadedAt = System.currentTimeMillis();
            Object[] meta = new Object[]{
                jarLoader, "disk", label, file.getAbsolutePath(), sha, String.valueOf(size),
                String.valueOf(classes.size()), String.valueOf(resources.size()),
                manifestMain, isMultiRelease ? "1" : "0", parentKind, parentJarId, String.valueOf(loadedAt)
            };
            host.equals(new Object[]{"register_jar", newJarId, meta});
            okCommit = true;

            putLoadResponse(out, newJarId, "disk", label, file.getAbsolutePath(), sha, size, classes.size(), resources.size(), manifestMain, isMultiRelease, parentKind, parentJarId, jvmFeat);
        } finally {
            if (!okCommit) {
                try { zf.close(); } catch (IOException ignored) {}
            }
        }
    }

    private void handleLoadMemory(Object host, Map args, Map out) throws Exception {
        byte[] jarBytes = null;
        String uploadId = argString(args, "upload_id", "").trim();
        if (uploadId.length() > 0) {
            Object[] holder = new Object[1];
            host.equals(new Object[]{"take_upload", uploadId, holder});
            if (holder[0] instanceof byte[]) jarBytes = (byte[]) holder[0];
            if (jarBytes == null || jarBytes.length == 0) {
                setErr(out, "handle_not_found", "upload session not found, incomplete, or sha256 mismatch: " + uploadId);
                return;
            }
        } else if (args.get("jar_bytes") instanceof byte[]) {
            jarBytes = (byte[]) args.get("jar_bytes");
        } else {
            String b64 = argString(args, "jar_bytes_b64", "").trim();
            if (b64.length() > 0) jarBytes = decodeBase64(b64);
        }
        if (jarBytes == null || jarBytes.length == 0) {
            setErr(out, "invalid_argument", "jar_bytes, jar_bytes_b64, or upload_id is required");
            return;
        }
        if (jarBytes.length > MAX_MEM_JAR_BYTES) {
            setErr(out, "payload_too_large", "memory JAR exceeds limit of " + MAX_MEM_JAR_BYTES + " bytes");
            return;
        }
        String parentKind = argString(args, "parent_kind", "jdk_only").trim().toLowerCase();
        if (parentKind.length() == 0) parentKind = "jdk_only";
        String parentJarId = argString(args, "parent_jar_id", "").trim();
        ClassLoader parent = resolveParent(host, parentKind, parentJarId, out);
        if (parent == null) return;

        Map parsedEntries = parseZipCentralDirectory(jarBytes, out);
        if (parsedEntries == null) return;

        int jvmFeat = detectJvmFeatureVersion();
        List rawNames = new ArrayList(parsedEntries.keySet());
        String manifestMain = "";
        boolean isMultiRelease = false;
        long[] mfRec = (long[]) parsedEntries.get("META-INF/MANIFEST.MF");
        if (mfRec != null) {
            byte[] mfBytes = inflateMemEntry(jarBytes, mfRec);
            if (mfBytes != null) {
                Manifest mf = new Manifest(new ByteArrayInputStream(mfBytes));
                Attributes attrs = mf.getMainAttributes();
                String mc = attrs.getValue("Main-Class");
                if (mc != null) manifestMain = mc.trim();
                String mr = attrs.getValue("Multi-Release");
                isMultiRelease = "true".equalsIgnoreCase(mr != null ? mr.trim() : "");
            }
        }

        Map logicalMap = new LinkedHashMap();
        List classes = new ArrayList();
        List resources = new ArrayList();
        buildLogicalIndex(rawNames, isMultiRelease, jvmFeat, logicalMap, classes, resources);

        String sha = sha256Hex(jarBytes);
        String newJarId = "jar_" + randomHex(8);
        String label = argString(args, "label", "").trim();
        if (label.length() == 0) label = "memory.jar";

        JavaCodeExecJarHostPlugin jarLoader = new JavaCodeExecJarHostPlugin(
                parent, "memory", newJarId, null, jarBytes, parsedEntries, logicalMap, classes, resources, manifestMain, isMultiRelease, jvmFeat);
        long loadedAt = System.currentTimeMillis();
        Object[] meta = new Object[]{
            jarLoader, "memory", label, "", sha, String.valueOf(jarBytes.length),
            String.valueOf(classes.size()), String.valueOf(resources.size()),
            manifestMain, isMultiRelease ? "1" : "0", parentKind, parentJarId, String.valueOf(loadedAt)
        };
        host.equals(new Object[]{"register_jar", newJarId, meta});

        putLoadResponse(out, newJarId, "memory", label, "", sha, jarBytes.length, classes.size(), resources.size(), manifestMain, isMultiRelease, parentKind, parentJarId, jvmFeat);
    }

    private void putLoadResponse(Map out, String newJarId, String mode, String label, String path, String sha,
            long size, int clsCount, int resCount, String mainClass, boolean mr, String parentKind, String parentJarId, int jvmFeat) {
        out.put("ok", "1");
        out.put("jar_id", newJarId);
        out.put("mode", mode);
        out.put("label", label);
        out.put("path", path);
        out.put("sha256", sha);
        out.put("size_bytes", String.valueOf(size));
        out.put("class_count", String.valueOf(clsCount));
        out.put("resource_count", String.valueOf(resCount));
        out.put("main_class", mainClass);
        out.put("multi_release", mr ? "1" : "0");
        out.put("jvm_feature_version", String.valueOf(jvmFeat));
        out.put("parent_kind", parentKind);
        out.put("parent_jar_id", parentJarId);
    }

    private void handleListClasses(Object host, Map args, Map out) {
        String targetJarId = argString(args, "jar_id", "").trim();
        JavaCodeExecJarHostPlugin jar = getJarLoader(host, targetJarId, out);
        if (jar == null) return;
        int offset = Math.max(0, parseInt(argString(args, "offset", "0"), 0));
        int limit = parseInt(argString(args, "limit", "100"), 100);
        if (limit <= 0) limit = 100;
        if (limit > MAX_PAGE_LIMIT) limit = MAX_PAGE_LIMIT;
        String query = argString(args, "query", "").trim().toLowerCase();
        boolean includeResources = isTrue(argString(args, "include_resources", "0"));

        List filtered = new ArrayList();
        for (int i = 0; i < jar.classNames.size(); i++) {
            String cn = (String) jar.classNames.get(i);
            if (query.length() == 0 || cn.toLowerCase().indexOf(query) >= 0) {
                filtered.add(cn);
            }
        }
        int totalClasses = filtered.size();
        int end = Math.min(totalClasses, offset + limit);
        List page = new ArrayList();
        for (int i = offset; i < end; i++) page.add(filtered.get(i));

        out.put("ok", "1");
        out.put("jar_id", targetJarId);
        out.put("offset", String.valueOf(offset));
        out.put("limit", String.valueOf(limit));
        out.put("total_classes", String.valueOf(totalClasses));
        out.put("classes", page);
        out.put("main_class", jar.mainClass);
        out.put("multi_release", jar.multiRelease ? "1" : "0");
        boolean hasMore = end < totalClasses;
        if (includeResources) {
            List filteredRes = new ArrayList();
            for (int i = 0; i < jar.resourceNames.size(); i++) {
                String rn = (String) jar.resourceNames.get(i);
                if (query.length() == 0 || rn.toLowerCase().indexOf(query) >= 0) {
                    filteredRes.add(rn);
                }
            }
            int totalRes = filteredRes.size();
            int resEnd = Math.min(totalRes, offset + limit);
            List resPage = new ArrayList();
            for (int i = offset; i < resEnd; i++) {
                resPage.add(filteredRes.get(i));
            }
            if (resEnd < totalRes) hasMore = true;
            out.put("resources", resPage);
            out.put("total_resources", String.valueOf(totalRes));
        }
        out.put("has_more", hasMore ? "1" : "0");
    }

    private void handleExportClasspathJar(Object host, Map args, Map out) throws Exception {
        String targetJarId = argString(args, "jar_id", "").trim();
        if (targetJarId.length() == 0) {
            setErr(out, "invalid_argument", "jar_id is required");
            return;
        }
        Object[] holder = new Object[1];
        boolean ok = host.equals(new Object[]{"get_jar", targetJarId, holder});
        if (!ok || !(holder[0] instanceof Object[])) {
            Object[] hid = new Object[1];
            try { host.equals(new Object[]{"host_id", hid}); } catch (Throwable ignored) {}
            if (hid[0] != null) out.put("host_id", String.valueOf(hid[0]));
            setErr(out, "handle_not_found", "JAR handle not found on host " + String.valueOf(hid[0]) + ": " + targetJarId);
            return;
        }
        Object[] meta = (Object[]) holder[0];
        String jarMode = meta.length > 1 ? String.valueOf(meta[1]) : "";
        String jarPath = meta.length > 3 ? String.valueOf(meta[3]) : "";
        String loadedSha = meta.length > 4 && meta[4] != null ? String.valueOf(meta[4]).trim().toLowerCase() : "";
        int offset = Math.max(0, parseInt(argString(args, "offset", "0"), 0));
        int maxBytes = parseInt(argString(args, "max_bytes", "262144"), 262144);
        if (maxBytes <= 0) maxBytes = 262144;
        if (maxBytes > 262144) maxBytes = 262144;

        if ("memory".equals(jarMode)) {
            if (!(meta[0] instanceof JavaCodeExecJarHostPlugin)) {
                setErr(out, "handle_not_found", "JAR loader unavailable: " + targetJarId);
                return;
            }
            JavaCodeExecJarHostPlugin jarLoader = (JavaCodeExecJarHostPlugin) meta[0];
            if (jarLoader.memZipBytes == null) {
                setErr(out, "not_found", "memory JAR bytes unavailable for " + targetJarId);
                return;
            }
            int total = jarLoader.memZipBytes.length;
            if (offset > total) offset = total;
            int count = Math.min(total - offset, maxBytes);
            byte[] chunk = new byte[count];
            if (count > 0) System.arraycopy(jarLoader.memZipBytes, offset, chunk, 0, count);
            out.put("ok", "1");
            out.put("jar_id", targetJarId);
            out.put("total_bytes", String.valueOf(total));
            out.put("offset", String.valueOf(offset));
            out.put("chunk", chunk);
            out.put("sha256", loadedSha);
            out.put("eof", (offset + count >= total) ? "1" : "0");
            return;
        }
        if ("disk".equals(jarMode)) {
            File f = new File(jarPath);
            if (!f.isFile()) {
                setErr(out, "jar_digest_mismatch", "disk JAR file missing since load: " + jarPath);
                return;
            }
            long len = f.length();
            if (len <= 0L || len > MAX_MEM_JAR_BYTES) {
                setErr(out, "payload_too_large", "disk JAR exceeds 16 MiB local ECJ classpath export limit");
                return;
            }
            String liveSha = fileSha256Hex(f).toLowerCase();
            if (loadedSha.length() > 0 && !loadedSha.equals(liveSha)) {
                setErr(out, "jar_digest_mismatch", "disk JAR changed since load (expected " + loadedSha + ", got " + liveSha + ")");
                return;
            }
            int total = (int) len;
            if (offset > total) offset = total;
            int toRead = Math.min(total - offset, maxBytes);
            byte[] chunk = new byte[toRead];
            FileInputStream fis = new FileInputStream(f);
            try {
                long skipped = 0L;
                while (skipped < (long) offset) {
                    long s = fis.skip((long) offset - skipped);
                    if (s <= 0L) {
                        if (fis.read() < 0) break;
                        skipped += 1L;
                    } else {
                        skipped += s;
                    }
                }
                int got = 0;
                while (got < toRead) {
                    int n = fis.read(chunk, got, toRead - got);
                    if (n < 0) break;
                    got += n;
                }
                if (got < toRead) {
                    byte[] exact = new byte[got];
                    System.arraycopy(chunk, 0, exact, 0, got);
                    chunk = exact;
                }
            } finally {
                fis.close();
            }
            out.put("ok", "1");
            out.put("jar_id", targetJarId);
            out.put("total_bytes", String.valueOf(total));
            out.put("offset", String.valueOf(offset));
            out.put("chunk", chunk);
            out.put("sha256", liveSha);
            out.put("eof", (offset + chunk.length >= total) ? "1" : "0");
            return;
        }
        setErr(out, "invalid_argument", "unsupported JAR mode: " + jarMode);
    }

    private void handleDescribe(Object host, Map args, Map out) {
        String targetJarId = argString(args, "jar_id", "").trim();
        JavaCodeExecJarHostPlugin jar = getJarLoader(host, targetJarId, out);
        if (jar == null) return;
        String className = argString(args, "class_name", "").trim();
        String resourceName = argString(args, "resource_name", "").trim();
        if (resourceName.length() > 0 && className.length() == 0) {
            String clean = resourceName;
            while (clean.startsWith("/")) clean = clean.substring(1);
            byte[] data = jar.readLogicalEntry(clean);
            if (data == null) {
                setErr(out, "not_found", "resource not found in JAR: " + resourceName);
                return;
            }
            out.put("ok", "1");
            out.put("jar_id", targetJarId);
            out.put("kind", "resource");
            out.put("resource_name", clean);
            out.put("physical_entry", String.valueOf(jar.logicalToPhysical.get(clean)));
            out.put("size_bytes", String.valueOf(data.length));
            out.put("sha256", sha256Hex(data));
            return;
        }
        if (className.length() == 0) {
            setErr(out, "invalid_argument", "class_name or resource_name is required");
            return;
        }
        String entryPath = className.replace('.', '/') + ".class";
        String physical = (String) jar.logicalToPhysical.get(entryPath);
        byte[] raw = jar.readLogicalEntry(entryPath);
        if (raw == null || raw.length < 8) {
            setErr(out, "class_not_found", "class not found in JAR: " + className);
            return;
        }
        int major = ((raw[6] & 0xFF) << 8) | (raw[7] & 0xFF);
        int minor = ((raw[4] & 0xFF) << 8) | (raw[5] & 0xFF);
        out.put("ok", "1");
        out.put("jar_id", targetJarId);
        out.put("kind", "class");
        out.put("class_name", className);
        out.put("physical_entry", physical != null ? physical : entryPath);
        out.put("size_bytes", String.valueOf(raw.length));
        out.put("class_major", String.valueOf(major));
        out.put("class_minor", String.valueOf(minor));
        out.put("sha256", sha256Hex(raw));

        try {
            Class cls = Class.forName(className, false, jar);
            out.put("modifiers", Modifier.toString(cls.getModifiers()));
            if (cls.getSuperclass() != null) out.put("superclass", cls.getSuperclass().getName());
            List ctors = new ArrayList();
            Constructor[] cs = cls.getDeclaredConstructors();
            for (int i = 0; i < cs.length && ctors.size() < 100; i++) ctors.add(cs[i].toGenericString());
            List methods = new ArrayList();
            Method[] ms = cls.getDeclaredMethods();
            for (int i = 0; i < ms.length && methods.size() < 200; i++) methods.add(ms[i].toGenericString());
            List fields = new ArrayList();
            Field[] fs = cls.getDeclaredFields();
            for (int i = 0; i < fs.length && fields.size() < 100; i++) fields.add(fs[i].toGenericString());
            out.put("constructors", ctors);
            out.put("methods", methods);
            out.put("fields", fields);
        } catch (Throwable t) {
            out.put("reflect_warning", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
        }
    }

    private void handleInvoke(Object host, Map args, Map out, boolean isMain) {
        long started = System.currentTimeMillis();
        String targetJarId = argString(args, "jar_id", "").trim();
        JavaCodeExecJarHostPlugin jar = getJarLoader(host, targetJarId, out);
        if (jar == null) return;
        String className = argString(args, "class_name", "").trim();
        if (isMain && className.length() == 0) {
            className = jar.mainClass;
        }
        if (className.length() == 0) {
            setErr(out, "invalid_argument", isMain ? "class_name is required (manifest has no Main-Class)" : "class_name is required");
            return;
        }
        String methodName = isMain ? "main" : argString(args, "method", "run").trim();
        if (methodName.length() == 0) methodName = "run";
        List argList = extractArgList(args);
        int timeoutMs = parseTimeoutMs(argString(args, "timeout_ms", ""));

        JavaCodeExecJarHostPlugin worker = new JavaCodeExecJarHostPlugin(jar, className, methodName, isMain, argList);
        Thread t = new Thread(worker, isMain ? "noone-jar-main" : "noone-jar-invoke");
        t.setDaemon(true);
        t.start();
        try {
            t.join((long) timeoutMs);
        } catch (InterruptedException ie) {
            Thread.currentThread().interrupt();
            setErr(out, "execution_interrupted", "interrupted waiting for JAR invocation");
            return;
        }
        out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
        out.put("jar_id", targetJarId);
        out.put("class_name", className);
        out.put("method", methodName);
        if (!worker.workerDone) {
            try { t.interrupt(); } catch (Throwable ignored) {}
            out.put("timed_out", "1");
            setErr(out, "execution_timeout", "JAR execution timed out after " + timeoutMs + " ms (daemon thread interrupted)");
            return;
        }
        if (!worker.workerOk) {
            if (worker.workerExClass != null) out.put("exception_class", worker.workerExClass);
            if (worker.workerExMsg != null) out.put("exception_message", worker.workerExMsg);
            if (worker.workerStack != null) out.put("stack_trace", worker.workerStack);
            if (worker.workerStackTrunc != null) out.put("stack_truncated", worker.workerStackTrunc);
            setErr(out, worker.workerErrCode != null ? worker.workerErrCode : "invocation_failed",
                    worker.workerErrMsg != null ? worker.workerErrMsg : "JAR invocation failed");
            return;
        }
        String res = worker.workerResult == null ? "null" : worker.workerResult;
        String truncated = "0";
        byte[] rb = utf8Bytes(res);
        if (rb.length > MAX_RESULT_BYTES) {
            out.put("result_total_bytes", String.valueOf(rb.length));
            res = truncateUtf8(res, MAX_RESULT_BYTES);
            truncated = "1";
        }
        out.put("ok", "1");
        out.put("result", res);
        out.put("result_type", worker.workerResultType != null ? worker.workerResultType : "void");
        out.put("truncated", truncated);
    }

    public void run() {
        ClassLoader prevTccl = Thread.currentThread().getContextClassLoader();
        try {
            if (workerIsMain) {
                Thread.currentThread().setContextClassLoader(workerLoader);
            }
            Class cls = Class.forName(workerClass, true, workerLoader);
            if (workerIsMain) {
                Method main = cls.getMethod("main", new Class[]{String[].class});
                String[] arr = new String[workerArgStrings.size()];
                for (int i = 0; i < arr.length; i++) arr[i] = stringVal(workerArgStrings.get(i));
                main.invoke(null, new Object[]{arr});
                workerResult = "ok";
                workerResultType = "void";
                workerOk = true;
                return;
            }
            Method chosen = null;
            Object[] converted = null;
            Method[] methods = cls.getMethods();
            for (int i = 0; i < methods.length; i++) {
                Method m = methods[i];
                if (!m.getName().equals(workerMethod)) continue;
                Class[] pts = m.getParameterTypes();
                if (pts.length != workerArgStrings.size()) continue;
                Object[] c = tryConvertArgs(workerArgStrings, pts);
                if (c != null) { chosen = m; converted = c; break; }
            }
            if (chosen == null) {
                Method[] dec = cls.getDeclaredMethods();
                for (int i = 0; i < dec.length; i++) {
                    Method m = dec[i];
                    if (!m.getName().equals(workerMethod)) continue;
                    Class[] pts = m.getParameterTypes();
                    if (pts.length != workerArgStrings.size()) continue;
                    Object[] c = tryConvertArgs(workerArgStrings, pts);
                    if (c != null) { m.setAccessible(true); chosen = m; converted = c; break; }
                }
            }
            if (chosen == null) {
                workerErrCode = "method_not_found";
                workerErrMsg = "no compatible method " + workerMethod + " with " + workerArgStrings.size() + " arg(s) on " + workerClass;
                workerOk = false;
                return;
            }
            Object target = null;
            if (!Modifier.isStatic(chosen.getModifiers())) {
                Constructor ctor = cls.getDeclaredConstructor(new Class[0]);
                ctor.setAccessible(true);
                target = ctor.newInstance(new Object[0]);
            }
            Object ret = chosen.invoke(target, converted);
            if (chosen.getReturnType() == Void.TYPE) {
                workerResult = "void";
                workerResultType = "void";
            } else if (ret == null) {
                workerResult = "null";
                workerResultType = "null";
            } else {
                workerResult = stringVal(ret);
                workerResultType = ret.getClass().getName();
            }
            workerOk = true;
        } catch (InvocationTargetException ite) {
            Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
            captureWorkerEx(cause);
            workerErrCode = "invocation_failed";
            workerErrMsg = cause.getClass().getName() + ": " + String.valueOf(cause.getMessage());
            workerOk = false;
        } catch (Throwable t) {
            captureWorkerEx(t);
            workerErrCode = (t instanceof ClassNotFoundException) ? "class_not_found" : "invocation_failed";
            workerErrMsg = t.getClass().getName() + ": " + String.valueOf(t.getMessage());
            workerOk = false;
        } finally {
            if (workerIsMain) {
                Thread.currentThread().setContextClassLoader(prevTccl);
            }
            workerDone = true;
        }
    }

    private void captureWorkerEx(Throwable t) {
        workerExClass = t.getClass().getName();
        workerExMsg = t.getMessage() != null ? t.getMessage() : "";
        StringWriter sw = new StringWriter();
        t.printStackTrace(new PrintWriter(sw));
        String full = sw.toString();
        byte[] b = utf8Bytes(full);
        if (b.length > MAX_STACK_BYTES) {
            workerStack = truncateUtf8(full, MAX_STACK_BYTES);
            workerStackTrunc = "1";
        } else {
            workerStack = full;
            workerStackTrunc = "0";
        }
    }

    // ==================== Helpers ====================

    private static ClassLoader resolveParent(Object host, String kind, String parentJarId, Map out) {
        Object[] holder = new Object[1];
        Object[] errHolder = new Object[1];
        boolean ok = host.equals(new Object[]{"resolve_parent_loader", kind, parentJarId, holder, errHolder});
        if (!ok || !(holder[0] instanceof ClassLoader)) {
            String rawErr = errHolder[0] != null ? String.valueOf(errHolder[0]) : "handle_not_found:failed to resolve parent loader";
            int colon = rawErr.indexOf(':');
            setErr(out, colon > 0 ? rawErr.substring(0, colon) : "invalid_argument", colon > 0 ? rawErr.substring(colon + 1) : rawErr);
            return null;
        }
        return (ClassLoader) holder[0];
    }

    private static JavaCodeExecJarHostPlugin getJarLoader(Object host, String jarId, Map out) {
        if (jarId == null || jarId.length() == 0) {
            setErr(out, "invalid_argument", "jar_id is required");
            return null;
        }
        Object[] holder = new Object[1];
        boolean ok = host.equals(new Object[]{"get_jar", jarId, holder});
        if (!ok || !(holder[0] instanceof Object[])) {
            Object[] hid = new Object[1];
            try { host.equals(new Object[]{"host_id", hid}); } catch (Throwable ignored) {}
            if (hid[0] != null) out.put("host_id", String.valueOf(hid[0]));
            setErr(out, "handle_not_found", "JAR handle not found on host " + String.valueOf(hid[0]) + ": " + jarId);
            return null;
        }
        Object loader = ((Object[]) holder[0])[0];
        if (!(loader instanceof JavaCodeExecJarHostPlugin)) {
            setErr(out, "handle_not_found", "JAR loader unavailable: " + jarId);
            return null;
        }
        return (JavaCodeExecJarHostPlugin) loader;
    }

    private static void buildLogicalIndex(List rawNames, boolean multiRelease, int jvmFeat, Map logicalMap, List classes, List resources) {
        Map versionedBest = new LinkedHashMap(); // logical -> int version
        for (int i = 0; i < rawNames.size(); i++) {
            String entry = (String) rawNames.get(i);
            if (entry.startsWith("META-INF/versions/") && multiRelease && jvmFeat >= 9) {
                String rest = entry.substring("META-INF/versions/".length());
                int slash = rest.indexOf('/');
                if (slash > 0 && slash + 1 < rest.length()) {
                    int ver = parseInt(rest.substring(0, slash), -1);
                    String logical = rest.substring(slash + 1);
                    if (ver >= 9 && ver <= jvmFeat) {
                        Integer prev = (Integer) versionedBest.get(logical);
                        if (prev == null || ver > prev.intValue()) {
                            versionedBest.put(logical, new Integer(ver));
                            logicalMap.put(logical, entry);
                        }
                    }
                    continue;
                }
            }
            if (!logicalMap.containsKey(entry)) {
                logicalMap.put(entry, entry);
            }
        }
        for (Iterator it = logicalMap.keySet().iterator(); it.hasNext();) {
            String logical = (String) it.next();
            if (logical.endsWith(".class") && !logical.startsWith("META-INF/versions/")) {
                classes.add(logical.substring(0, logical.length() - 6).replace('/', '.'));
            } else {
                resources.add(logical);
            }
        }
        Collections.sort(classes);
        Collections.sort(resources);
    }

    private static Map parseZipCentralDirectory(byte[] zip, Map out) {
        int eocdOff = -1;
        int minOff = Math.max(0, zip.length - 65557);
        for (int i = zip.length - 22; i >= minOff; i--) {
            if (readLE32(zip, i) == 0x06054b50L) {
                eocdOff = i;
                break;
            }
        }
        if (eocdOff < 0) {
            setErr(out, "invalid_jar", "ZIP End-of-Central-Directory signature not found");
            return null;
        }
        int totalEntries = readLE16(zip, eocdOff + 10);
        long cdSize = readLE32(zip, eocdOff + 12);
        long cdOff = readLE32(zip, eocdOff + 16);
        if (totalEntries > MAX_ENTRIES) {
            setErr(out, "zip_bomb_detected", "JAR exceeds max entry count " + MAX_ENTRIES);
            return null;
        }
        if (cdOff < 0 || cdSize < 0 || cdOff + cdSize > zip.length) {
            setErr(out, "invalid_jar", "ZIP Central Directory bounds invalid");
            return null;
        }
        Map entries = new LinkedHashMap();
        long off = cdOff;
        long totalUncomp = 0L;
        for (int i = 0; i < totalEntries && off + 46 <= zip.length; i++) {
            int p = (int) off;
            if (readLE32(zip, p) != 0x02014b50L) {
                setErr(out, "invalid_jar", "corrupt Central Directory header at offset " + p);
                return null;
            }
            int method = readLE16(zip, p + 10);
            long crc = readLE32(zip, p + 16);
            long compSize = readLE32(zip, p + 20);
            long uncompSize = readLE32(zip, p + 24);
            int nameLen = readLE16(zip, p + 28);
            int extraLen = readLE16(zip, p + 30);
            int commentLen = readLE16(zip, p + 32);
            long localOff = readLE32(zip, p + 42);
            if (p + 46 + nameLen + extraLen + commentLen > zip.length) {
                setErr(out, "invalid_jar", "truncated Central Directory entry");
                return null;
            }
            String name;
            try {
                name = new String(zip, p + 46, nameLen, "UTF-8");
            } catch (Exception e) {
                name = new String(zip, p + 46, nameLen);
            }
            if (!isSafeZipEntryName(name)) {
                setErr(out, "zip_slip_detected", "unsafe JAR entry path: " + name);
                return null;
            }
            if (uncompSize > 0) {
                totalUncomp += uncompSize;
                if (totalUncomp > MAX_TOTAL_UNCOMPRESSED) {
                    setErr(out, "zip_bomb_detected", "memory JAR uncompressed size exceeds limit " + MAX_TOTAL_UNCOMPRESSED);
                    return null;
                }
                if (uncompSize > HIGH_VOLUME_THRESHOLD && compSize > 0 && (uncompSize / compSize) > MAX_RATIO) {
                    setErr(out, "zip_bomb_detected", "suspicious compression ratio on entry: " + name);
                    return null;
                }
            }
            if (!name.endsWith("/")) {
                entries.put(name, new long[]{method, compSize, uncompSize, crc, localOff});
            }
            off += 46L + nameLen + extraLen + commentLen;
        }
        return entries;
    }

    private static byte[] inflateMemEntry(byte[] zip, long[] rec) throws IOException, DataFormatException {
        int method = (int) rec[0];
        int compSize = (int) rec[1];
        int uncompSize = (int) rec[2];
        long expectedCrc = rec[3];
        int localOff = (int) rec[4];
        if (localOff < 0 || localOff + 30 > zip.length || readLE32(zip, localOff) != 0x04034b50L) {
            throw new IOException("invalid local file header");
        }
        int nameLen = readLE16(zip, localOff + 26);
        int extraLen = readLE16(zip, localOff + 28);
        int dataOff = localOff + 30 + nameLen + extraLen;
        if (dataOff < 0 || compSize < 0 || dataOff + compSize > zip.length) {
            throw new IOException("entry data out of bounds");
        }
        byte[] result;
        if (method == 0) {
            result = new byte[compSize];
            System.arraycopy(zip, dataOff, result, 0, compSize);
        } else if (method == 8) {
            Inflater inf = new Inflater(true);
            try {
                inf.setInput(zip, dataOff, compSize);
                ByteArrayOutputStream out = new ByteArrayOutputStream(Math.max(uncompSize, 64));
                byte[] buf = new byte[4096];
                while (!inf.finished()) {
                    int n = inf.inflate(buf);
                    if (n == 0) {
                        if (inf.needsInput() || inf.needsDictionary()) break;
                    } else {
                        if (out.size() + n > 64 * 1024 * 1024) {
                            throw new IOException("inflated entry exceeds 64 MiB safety cap");
                        }
                        out.write(buf, 0, n);
                    }
                }
                result = out.toByteArray();
            } finally {
                inf.end();
            }
        } else {
            throw new IOException("unsupported ZIP compression method: " + method);
        }
        if (uncompSize >= 0 && result.length != uncompSize) {
            throw new IOException("uncompressed size mismatch");
        }
        CRC32 crc32 = new CRC32();
        crc32.update(result);
        if ((crc32.getValue() & 0xFFFFFFFFL) != (expectedCrc & 0xFFFFFFFFL)) {
            throw new IOException("CRC32 mismatch");
        }
        return result;
    }

    private static boolean isSafeZipEntryName(String name) {
        if (name == null || name.length() == 0) return false;
        if (name.indexOf('\0') >= 0) return false;
        if (name.startsWith("/") || name.startsWith("\\")) return false;
        if (name.length() >= 2 && name.charAt(1) == ':') return false;
        String norm = name.replace('\\', '/');
        String[] parts = norm.split("/");
        for (int i = 0; i < parts.length; i++) {
            if ("..".equals(parts[i])) return false;
        }
        return true;
    }

    private static int detectJvmFeatureVersion() {
        String v = System.getProperty("java.version", "1.8");
        if (v.startsWith("1.")) {
            int dot = v.indexOf('.', 2);
            String minor = dot > 0 ? v.substring(2, dot) : v.substring(2);
            return parseInt(minor, 8);
        }
        int end = 0;
        while (end < v.length() && Character.isDigit(v.charAt(end))) end++;
        return end > 0 ? parseInt(v.substring(0, end), 8) : 8;
    }

    private static Object[] tryConvertArgs(List argStrings, Class[] pts) {
        Object[] out = new Object[pts.length];
        for (int i = 0; i < pts.length; i++) {
            String s = stringVal(argStrings.get(i));
            Class t = pts[i];
            try {
                if (t == String.class || t == Object.class) out[i] = s;
                else if (t == Integer.TYPE || t == Integer.class) out[i] = Integer.valueOf(s.trim());
                else if (t == Long.TYPE || t == Long.class) out[i] = Long.valueOf(s.trim());
                else if (t == Boolean.TYPE || t == Boolean.class) out[i] = Boolean.valueOf("true".equalsIgnoreCase(s.trim()) || "1".equals(s.trim()));
                else if (t == Double.TYPE || t == Double.class) out[i] = Double.valueOf(s.trim());
                else if (t == Float.TYPE || t == Float.class) out[i] = Float.valueOf(s.trim());
                else if (t == Short.TYPE || t == Short.class) out[i] = Short.valueOf(s.trim());
                else if (t == Byte.TYPE || t == Byte.class) out[i] = Byte.valueOf(s.trim());
                else if (t == String[].class) out[i] = s.length() == 0 ? new String[0] : s.split(",");
                else return null;
            } catch (Throwable ex) {
                return null;
            }
        }
        return out;
    }

    private static List extractArgList(Map args) {
        Object rawList = args.get("invoke_args");
        if (rawList instanceof List) {
            List src = (List) rawList;
            List out = new ArrayList(src.size());
            for (int i = 0; i < src.size(); i++) out.add(stringVal(src.get(i)));
            return out;
        }
        if (rawList instanceof Object[]) {
            Object[] src = (Object[]) rawList;
            List out = new ArrayList(src.length);
            for (int i = 0; i < src.length; i++) out.add(stringVal(src[i]));
            return out;
        }
        String rawStr = argString(args, "args", "");
        if (rawStr.length() == 0) return new ArrayList();
        String[] lines = rawStr.split("\\r?\\n");
        List out = new ArrayList();
        for (int i = 0; i < lines.length; i++) out.add(lines[i]);
        return out;
    }

    private static int readLE16(byte[] b, int off) {
        return (b[off] & 0xFF) | ((b[off + 1] & 0xFF) << 8);
    }

    private static long readLE32(byte[] b, int off) {
        return ((long) (b[off] & 0xFF))
                | ((long) (b[off + 1] & 0xFF) << 8)
                | ((long) (b[off + 2] & 0xFF) << 16)
                | ((long) (b[off + 3] & 0xFF) << 24);
    }

    private static byte[] readStreamAll(InputStream is, int hint) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream(Math.max(hint, 64));
        byte[] buf = new byte[4096];
        int n;
        while ((n = is.read(buf)) >= 0) out.write(buf, 0, n);
        return out.toByteArray();
    }

    private static String fileSha256Hex(File f) throws Exception {
        MessageDigest md = MessageDigest.getInstance("SHA-256");
        FileInputStream fis = new FileInputStream(f);
        try {
            byte[] buf = new byte[8192];
            int n;
            while ((n = fis.read(buf)) >= 0) md.update(buf, 0, n);
        } finally {
            fis.close();
        }
        return hexEncode(md.digest());
    }

    private static String sha256Hex(byte[] data) {
        try { return hexEncode(MessageDigest.getInstance("SHA-256").digest(data)); }
        catch (Exception e) { throw new RuntimeException(e); }
    }

    private static String randomHex(int n) {
        byte[] b = new byte[n];
        new SecureRandom().nextBytes(b);
        return hexEncode(b);
    }

    private static String hexEncode(byte[] b) {
        StringBuffer sb = new StringBuffer(b.length * 2);
        for (int i = 0; i < b.length; i++) {
            int v = b[i] & 0xff;
            sb.append(HEX.charAt(v >>> 4));
            sb.append(HEX.charAt(v & 0x0f));
        }
        return sb.toString();
    }

    private static byte[] decodeBase64(String s) {
        String alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
        ByteArrayOutputStream out = new ByteArrayOutputStream((s.length() * 3) / 4);
        int buf = 0, bits = 0;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '=') break;
            int idx = alpha.indexOf(c);
            if (idx < 0) continue;
            buf = (buf << 6) | idx;
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out.write((buf >>> bits) & 0xff);
            }
        }
        return out.toByteArray();
    }

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }

    private static String truncateUtf8(String s, int maxBytes) {
        if (s == null) return "";
        byte[] b = utf8Bytes(s);
        if (b.length <= maxBytes) return s;
        int end = maxBytes;
        while (end > 0 && (b[end] & 0xC0) == 0x80) end--;
        try { return new String(b, 0, end, "UTF-8"); } catch (Throwable t) { return new String(b, 0, end); }
    }

    private static void putException(Map out, Throwable t) {
        out.put("exception_class", t.getClass().getName());
        out.put("exception_message", t.getMessage() != null ? t.getMessage() : "");
        StringWriter sw = new StringWriter();
        t.printStackTrace(new PrintWriter(sw));
        String s = sw.toString();
        byte[] b = utf8Bytes(s);
        if (b.length > MAX_STACK_BYTES) {
            out.put("stack_trace", truncateUtf8(s, MAX_STACK_BYTES));
            out.put("stack_truncated", "1");
        } else {
            out.put("stack_trace", s);
            out.put("stack_truncated", "0");
        }
    }

    private static int parseTimeoutMs(String raw) {
        int v = parseInt(raw, DEFAULT_TIMEOUT_MS);
        if (v < 100) v = DEFAULT_TIMEOUT_MS;
        if (v > MAX_TIMEOUT_MS) v = MAX_TIMEOUT_MS;
        return v;
    }

    private static boolean isTrue(String s) {
        return "1".equals(s) || "true".equalsIgnoreCase(s);
    }

    private static int parseInt(String s, int def) {
        try { return Integer.parseInt(s.trim()); } catch (Throwable t) { return def; }
    }

    private static String stringVal(Object v) {
        if (v == null) return "";
        if (v instanceof byte[]) {
            try { return new String((byte[]) v, "UTF-8"); } catch (Throwable t) { return new String((byte[]) v); }
        }
        return String.valueOf(v);
    }

    private static String argString(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        return stringVal(v);
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }
}
