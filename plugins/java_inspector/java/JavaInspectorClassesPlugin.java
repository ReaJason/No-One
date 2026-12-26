import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.EOFException;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.lang.annotation.Annotation;
import java.lang.management.ManagementFactory;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.net.URL;
import java.net.URLClassLoader;
import java.security.CodeSource;
import java.security.MessageDigest;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Enumeration;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.Vector;
import java.util.zip.GZIPOutputStream;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;
import javax.management.MBeanInfo;
import javax.management.MBeanOperationInfo;
import javax.management.MBeanServer;
import javax.management.ObjectName;

/**
 * NoOne Java Runtime Inspector classes layer plugin (java.inspector.classes)
 * for Java 5+ (bytecode 49.0).
 *
 * Actions: search, info, bytecode.
 * Supports loaded_vector (JDK <=8), observed, classpath (directories, JAR,
 * WAR WEB-INF/{classes,lib/*.jar}, Spring Boot fat JAR BOOT-INF/{classes,lib/*.jar}),
 * and loader_resource. bytecode returns raw byte[] directly in NTLV without Base64
 * inflation. Single top-level class: no inner or anonymous classes.
 */
public final class JavaInspectorClassesPlugin {

    private static final int MAX_JSON_CHARS = 700000;
    private static final int MAX_CLASSPATH_ENTRIES = 60000;
    private static final long MAX_CLASSPATH_SCAN_MS = 4000L;
    private static final int MAX_BYTECODE_HARD_CAP = 262144;
    private static final int MAX_BYTECODE_CHUNK_BYTES = 196608;
    private static final int MAX_BYTECODE_CHUNK_TOTAL_CAP = 16 * 1024 * 1024;
    private static final int MAX_STATIC_FIELD_PREVIEW_CHARS = 512;
    private static final char[] HEX = "0123456789abcdef".toCharArray();
    private static final String DIAGNOSTIC_COMMAND_MBEAN = "com.sun.management:type=DiagnosticCommand";
    private volatile Object hostBridge;
    private static volatile boolean initStateHandlesResolved;
    private static volatile int initStateMode;
    private static volatile Object initStateSunUnsafe;
    private static volatile Method initStateSunMethod;
    private static volatile Object initStateJdkUnsafe;
    private static volatile Method initStateJdkMethod;
    private static volatile Object initStateInternalUnsafe;
    private static volatile Object initStateShouldBeInitializedHandle;
    private static volatile Method initStateInvokeWithArguments;
    private static volatile MBeanServer initStateDiagnosticServer;
    private static volatile ObjectName initStateDiagnosticName;

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("host_bind".equals(action)) {
            if (ctx.length >= 2) this.hostBridge = ctx[1];
            return true;
        }
        if ("close".equals(action)) return true;
        if (!"exec".equals(action)) return false;
        if (ctx.length < 3 || !(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        runExec((Map) ctx[1], (Map) ctx[2], this.hostBridge);
        return true;
    }

    private static void runExec(Map args, Map out, Object hostBridge) {
        String action = argStr(args, "action", "search").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "search";
        try {
            if ("search".equals(action)) {
                handleSearch(args, out, hostBridge);
            } else if ("info".equals(action)) {
                handleInfo(args, out, hostBridge);
            } else if ("bytecode".equals(action)) {
                handleBytecode(args, out, hostBridge);
            } else {
                setErr(out, "invalid_action", "unsupported classes action: " + action);
            }
        } catch (Throwable t) {
            setErr(out, "classes_error", t.getClass().getName() + ": " + safeMsg(t));
        }
    }

    private static void handleSearch(Map args, Map out, Object hostBridge) {
        String pattern = argStr(args, "pattern", "").trim();
        if (pattern.length() == 0) {
            setErr(out, "invalid_argument", "pattern is required");
            return;
        }
        String matchMode = argStr(args, "match", "contains").trim().toLowerCase(Locale.ENGLISH);
        String wantLoaderId = argStr(args, "loader_id", "").trim();
        String source = argStr(args, "source", "all").trim().toLowerCase(Locale.ENGLISH);
        int page = clamp(argInt(args, "page", 1), 1, 10000);
        int pageSize = clamp(argInt(args, "page_size", 50), 1, 200);

        IdentityHashMap jarMetaByLoader = new IdentityHashMap();
        List loaders = discoverLoaders(hostBridge, jarMetaByLoader);
        ClassLoader restrictedLoader = null;
        if (wantLoaderId.length() > 0) {
            List matched = findLoadersById(loaders, wantLoaderId);
            if (matched.size() == 0) {
                setErr(out, "loader_not_found", "classloader not found: " + wantLoaderId);
                return;
            }
            if (matched.size() > 1) {
                setErr(out, "ambiguous_loader", "multiple distinct classloaders match id: " + wantLoaderId);
                return;
            }
            restrictedLoader = (ClassLoader) matched.get(0);
            loaders = new ArrayList();
            loaders.add(restrictedLoader);
        }

        Field classesField = null;
        boolean loadedReadable = false;
        try {
            classesField = ClassLoader.class.getDeclaredField("classes");
            classesField.setAccessible(true);
            loadedReadable = true;
        } catch (Throwable ignored) {
            classesField = null;
        }

        boolean scanLoaded = "all".equals(source) || "loaded".equals(source);
        boolean scanObserved = "all".equals(source) || "observed".equals(source);
        boolean scanClasspath = "all".equals(source) || "classpath".equals(source);

        // Deduplicated by class_name + "|" + loader_id
        Map seenKeys = new HashMap();
        List rows = new ArrayList();
        boolean indexIncomplete = false;
        String incompleteReason = "";

        // 1. loaded_vector (JDK <= 8 when accessible)
        if (scanLoaded && loadedReadable && classesField != null) {
            for (int i = 0; i < loaders.size(); i++) {
                ClassLoader cl = (ClassLoader) loaders.get(i);
                try {
                    Object vecObj = classesField.get(cl);
                    if (vecObj instanceof Vector) {
                        Object[] snap = ((Vector) vecObj).toArray();
                        for (int j = 0; j < snap.length; j++) {
                            if (!(snap[j] instanceof Class)) continue;
                            Class c = (Class) snap[j];
                            String cn = c.getName();
                            if (!matchText(cn, pattern, matchMode)) continue;
                            String lid = loaderId(cl);
                            String key = cn + "|" + lid;
                            if (seenKeys.containsKey(key)) continue;
                            seenKeys.put(key, Boolean.TRUE);
                            rows.add(new Object[] { cn, lid, cl.getClass().getName(), classToRes(cn), codeSourceOf(c), "loaded_vector", Boolean.TRUE, cl });
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }

        // 2. observed (thread stacks, threads, contexts)
        if (scanObserved) {
            List observed = collectObservedClasses(restrictedLoader);
            for (int i = 0; i < observed.size(); i++) {
                Class c = (Class) observed.get(i);
                String cn = c.getName();
                if (!matchText(cn, pattern, matchMode)) continue;
                ClassLoader cl = safeClassLoader(c);
                String lid = loaderId(cl);
                String key = cn + "|" + lid;
                if (seenKeys.containsKey(key)) continue;
                seenKeys.put(key, Boolean.TRUE);
                rows.add(new Object[] { cn, lid, cl != null ? cl.getClass().getName() : "bootstrap", classToRes(cn), codeSourceOf(c), "observed", Boolean.TRUE, cl });
            }
        }

        // 3. loader_resource (exact lookup via getResources)
        if ("exact".equals(matchMode) || pattern.indexOf('.') >= 0 && pattern.indexOf('*') < 0 && pattern.indexOf('?') < 0) {
            String resPath = classToRes(pattern);
            for (int i = 0; i < loaders.size(); i++) {
                ClassLoader cl = (ClassLoader) loaders.get(i);
                try {
                    Enumeration en = cl.getResources(resPath);
                    while (en != null && en.hasMoreElements()) {
                        URL u = (URL) en.nextElement();
                        String lid = loaderId(cl);
                        String key = pattern + "|" + lid;
                        if (seenKeys.containsKey(key)) continue;
                        seenKeys.put(key, Boolean.TRUE);
                        rows.add(new Object[] { pattern, lid, cl.getClass().getName(), resPath, u != null ? u.toExternalForm() : "", "loader_resource", Boolean.FALSE, cl });
                    }
                } catch (Throwable ignored) {}
            }
        }

        // 4. classpath (java.class.path + URLClassLoader URLs, supporting dir, .jar, .war, Spring Boot fat JAR)
        if (scanClasspath) {
            long deadline = System.currentTimeMillis() + MAX_CLASSPATH_SCAN_MS;
            int[] counter = new int[] { 0 };
            Set scannedFiles = new HashSet();

            // Collect (File, ClassLoader) pairs
            List cpTargets = new ArrayList();
            if (restrictedLoader == null) {
                String jcp = prop("java.class.path");
                if (jcp.length() > 0) {
                    String sep = File.pathSeparator;
                    int start = 0;
                    ClassLoader sysCl = null;
                    try { sysCl = ClassLoader.getSystemClassLoader(); } catch (Throwable ignored) {}
                    while (start <= jcp.length()) {
                        int idx = jcp.indexOf(sep, start);
                        String entry = idx >= 0 ? jcp.substring(start, idx) : jcp.substring(start);
                        if (entry.length() > 0) cpTargets.add(new Object[] { new File(entry), sysCl });
                        if (idx < 0) break;
                        start = idx + sep.length();
                    }
                }
            }
            for (int i = 0; i < loaders.size(); i++) {
                ClassLoader cl = (ClassLoader) loaders.get(i);
                if (cl instanceof URLClassLoader) {
                    try {
                        URL[] urls = ((URLClassLoader) cl).getURLs();
                        for (int j = 0; urls != null && j < urls.length; j++) {
                            File f = urlToFile(urls[j]);
                            if (f != null) cpTargets.add(new Object[] { f, cl });
                        }
                    } catch (Throwable ignored) {}
                }
                String[] jarMeta = (String[]) jarMetaByLoader.get(cl);
                if (jarMeta != null) {
                    String jarId = jarMeta[0];
                    String jarLabel = jarMeta[1];
                    String jarMode = jarMeta[2];
                    String jarPath = jarMeta[3];
                    if ("disk".equals(jarMode) && jarPath.length() > 0) {
                        cpTargets.add(new Object[] { new File(jarPath), cl });
                    } else {
                        scanMountedJarLoaderClasses(cl, jarId, jarLabel, pattern, matchMode, seenKeys, rows, counter);
                    }
                }
            }

            for (int i = 0; i < cpTargets.size(); i++) {
                if (counter[0] >= MAX_CLASSPATH_ENTRIES) {
                    indexIncomplete = true;
                    incompleteReason = "max_entries";
                    break;
                }
                if (System.currentTimeMillis() > deadline) {
                    indexIncomplete = true;
                    incompleteReason = "timeout";
                    break;
                }
                Object[] tgt = (Object[]) cpTargets.get(i);
                File f = (File) tgt[0];
                ClassLoader cl = (ClassLoader) tgt[1];
                String canon = "";
                try { canon = f.getCanonicalPath(); } catch (Throwable ignored) { canon = f.getAbsolutePath(); }
                String scanKey = canon + "|" + loaderId(cl);
                if (!scannedFiles.add(scanKey) || !f.exists()) continue;
                if (f.isDirectory()) {
                    scanDirectory(f, "", cl, pattern, matchMode, seenKeys, rows, counter, deadline, 0);
                } else if (f.isFile()) {
                    String lower = f.getName().toLowerCase(Locale.ENGLISH);
                    if (lower.endsWith(".jar") || lower.endsWith(".war") || lower.endsWith(".zip")) {
                        scanArchiveFile(f, cl, pattern, matchMode, seenKeys, rows, counter, deadline);
                    }
                }
                if (counter[0] >= MAX_CLASSPATH_ENTRIES) {
                    indexIncomplete = true;
                    incompleteReason = "max_entries";
                    break;
                }
                if (System.currentTimeMillis() > deadline) {
                    indexIncomplete = true;
                    incompleteReason = "timeout";
                    break;
                }
            }
        }

        int total = rows.size();
        int fromIdx = (page - 1) * pageSize;
        if (fromIdx > total) fromIdx = total;
        int toIdx = fromIdx + pageSize;
        if (toIdx > total) toIdx = total;

        boolean truncated = false;
        String truncatedReason = "";
        StringBuffer json = new StringBuffer(4096);
        json.append('{');
        json.append("\"total\":").append(total);
        json.append(",\"page\":").append(page);
        json.append(",\"page_size\":").append(pageSize);
        json.append(",\"classloader_classes_readable\":").append(loadedReadable);
        json.append(",\"index_incomplete\":").append(indexIncomplete);
        json.append(",\"index_incomplete_reason\":"); appendJsonStr(json, incompleteReason);
        json.append(",\"classes\":[");
        boolean first = true;
        for (int i = fromIdx; i < toIdx; i++) {
            if (json.length() > MAX_JSON_CHARS) {
                truncated = true;
                truncatedReason = "output_budget";
                break;
            }
            Object[] row = (Object[]) rows.get(i);
            String cn = (String) row[0];
            String lid = (String) row[1];
            String lcls = (String) row[2];
            String resPath = (String) row[3];
            String cs = (String) row[4];
            String src = (String) row[5];
            boolean verified = ((Boolean) row[6]).booleanValue();
            ClassLoader cl = (ClassLoader) row[7];
            if (!verified && cl != null) {
                try {
                    Class.forName(cn, false, cl);
                    verified = true;
                } catch (Throwable ignored) {}
            }
            if (!first) json.append(',');
            first = false;
            json.append('{');
            json.append("\"class_name\":"); appendJsonStr(json, cn);
            json.append(",\"loader_id\":"); appendJsonStr(json, lid);
            json.append(",\"loader_class\":"); appendJsonStr(json, lcls);
            json.append(",\"resource_path\":"); appendJsonStr(json, resPath);
            json.append(",\"code_source\":"); appendJsonStr(json, cs);
            json.append(",\"index_source\":"); appendJsonStr(json, src);
            json.append(",\"verified\":").append(verified);
            json.append('}');
        }
        json.append("],\"truncated\":").append(truncated);
        json.append(",\"truncated_reason\":"); appendJsonStr(json, truncatedReason);
        json.append('}');

        writeGzipJson(out, json.toString(), truncated, truncatedReason);
    }

    private static void handleInfo(Map args, Map out, Object hostBridge) {
        String className = argStr(args, "class_name", "").trim();
        String wantLoaderId = argStr(args, "loader_id", "").trim();
        int maxMembers = clamp(argInt(args, "max_members", 200), 1, 500);
        if (className.length() == 0) {
            setErr(out, "invalid_argument", "class_name is required");
            return;
        }

        Class cls = resolveClass(className, wantLoaderId, out, hostBridge);
        if (cls == null) return;

        ClassLoader cl = safeClassLoader(cls);
        List linkageErrors = new ArrayList();

        String pkgName = "";
        try { Package p = cls.getPackage(); if (p != null) pkgName = p.getName(); } catch (Throwable t) { linkageErrors.add("package:" + t.getClass().getSimpleName()); }

        String superName = "";
        try { Class s = cls.getSuperclass(); if (s != null) superName = s.getName(); } catch (Throwable t) { linkageErrors.add("superclass:" + t.getClass().getSimpleName()); }

        String resPath = classToRes(cls.getName());
        String codeSource = codeSourceOf(cls);
        String protectionDomain = "";
        try {
            ProtectionDomain pd = cls.getProtectionDomain();
            if (pd != null && pd.getCodeSource() != null && pd.getCodeSource().getLocation() != null) {
                protectionDomain = pd.getCodeSource().getLocation().toExternalForm();
            }
        } catch (Throwable ignored) {}

        Object[] byteInfo = inspectClassBytes(cls, cl, resPath, 16 * 1024 * 1024);
        boolean bytecodeAvailable = byteInfo != null;
        int classfileMajor = 0;
        int classfileMinor = 0;
        int classSize = -1;
        String sha256 = "";
        byte[] classBytes = null;
        if (byteInfo != null) {
            classSize = ((Integer) byteInfo[0]).intValue();
            classfileMajor = ((Integer) byteInfo[1]).intValue();
            classfileMinor = ((Integer) byteInfo[2]).intValue();
            sha256 = (String) byteInfo[3];
            if (byteInfo.length > 4 && byteInfo[4] instanceof byte[]) {
                classBytes = (byte[]) byteInfo[4];
            }
        }
        Map staticConstantValues = parseStaticConstantValues(classBytes);

        StringBuffer json = new StringBuffer(4096);
        json.append('{');
        json.append("\"class_name\":"); appendJsonStr(json, cls.getName());
        json.append(",\"package_name\":"); appendJsonStr(json, pkgName);
        json.append(",\"modifiers\":"); appendJsonStr(json, Modifier.toString(cls.getModifiers()));
        json.append(",\"superclass\":"); appendJsonStr(json, superName);
        json.append(",\"loader_id\":"); appendJsonStr(json, loaderId(cl));
        json.append(",\"loader_class\":"); appendJsonStr(json, cl != null ? cl.getClass().getName() : "bootstrap");
        json.append(",\"resource_path\":"); appendJsonStr(json, resPath);
        json.append(",\"code_source\":"); appendJsonStr(json, codeSource);
        json.append(",\"protection_domain\":"); appendJsonStr(json, protectionDomain);
        json.append(",\"bytecode_available\":").append(bytecodeAvailable);
        json.append(",\"class_size\":").append(classSize);
        json.append(",\"classfile_major\":").append(classfileMajor);
        json.append(",\"classfile_minor\":").append(classfileMinor);
        json.append(",\"sha256\":"); appendJsonStr(json, sha256);
        json.append(",\"is_interface\":").append(cls.isInterface());
        json.append(",\"is_enum\":").append(cls.isEnum());
        json.append(",\"is_annotation\":").append(cls.isAnnotation());

        json.append(",\"interfaces\":[");
        try {
            Class[] ifs = cls.getInterfaces();
            for (int i = 0; i < ifs.length; i++) {
                if (i > 0) json.append(',');
                appendJsonStr(json, ifs[i].getName());
            }
        } catch (Throwable t) { linkageErrors.add("interfaces:" + t.getClass().getSimpleName()); }
        json.append("],\"annotations\":[");
        try {
            Annotation[] anns = cls.getDeclaredAnnotations();
            for (int i = 0; i < anns.length && i < maxMembers; i++) {
                if (i > 0) json.append(',');
                appendJsonStr(json, anns[i].annotationType().getName());
            }
        } catch (Throwable t) { linkageErrors.add("annotations:" + t.getClass().getSimpleName()); }

        Field[] declaredFields = null;
        json.append("],\"fields\":[");
        try {
            declaredFields = cls.getDeclaredFields();
            int lim = Math.min(declaredFields.length, maxMembers);
            for (int i = 0; i < lim; i++) {
                Field f = declaredFields[i];
                if (i > 0) json.append(',');
                json.append("{\"name\":"); appendJsonStr(json, f.getName());
                json.append(",\"type\":"); appendJsonStr(json, f.getType().getName());
                json.append(",\"modifiers\":"); appendJsonStr(json, Modifier.toString(f.getModifiers()));
                json.append('}');
            }
        } catch (Throwable t) { linkageErrors.add("fields:" + t.getClass().getName() + ":" + safeMsg(t)); }

        json.append("],\"static_fields\":[");
        if (declaredFields != null) {
            int initState = checkClassInitializedState(cls);
            boolean canReadStaticValues = (initState == 1);
            int emittedStatic = 0;
            boolean clsPublic = Modifier.isPublic(cls.getModifiers());
            for (int i = 0; i < declaredFields.length && emittedStatic < maxMembers; i++) {
                Field f = declaredFields[i];
                int mods = f.getModifiers();
                if (!Modifier.isStatic(mods)) continue;
                if (emittedStatic > 0) json.append(',');
                emittedStatic++;
                json.append("{\"name\":"); appendJsonStr(json, f.getName());
                json.append(",\"type\":"); appendJsonStr(json, f.getType().getName());
                json.append(",\"modifiers\":"); appendJsonStr(json, Modifier.toString(mods));
                String[] constantPreview = lookupStaticConstantPreview(
                        staticConstantValues, f.getName(), f.getType());
                if (!canReadStaticValues) {
                    if (constantPreview != null) {
                        appendConstantStaticValue(json, constantPreview);
                    } else {
                        json.append(",\"value_preview\":\"<uninitialized>\",\"is_null\":false}");
                    }
                    continue;
                }
                boolean accessible = false;
                try {
                    f.setAccessible(true);
                    accessible = true;
                } catch (Throwable ignored) {
                    accessible = clsPublic && Modifier.isPublic(mods);
                }
                if (!accessible) {
                    if (constantPreview != null) {
                        appendConstantStaticValue(json, constantPreview);
                    } else {
                        json.append(",\"value_preview\":\"<inaccessible>\",\"is_null\":false}");
                    }
                    continue;
                }
                try {
                    Object val = f.get(null);
                    if (val == null) {
                        json.append(",\"value_preview\":\"null\",\"is_null\":true}");
                    } else {
                        String valClass = val.getClass().getName();
                        String preview = safeStaticValuePreview(val);
                        json.append(",\"value_preview\":"); appendJsonStr(json, preview);
                        json.append(",\"is_null\":false,\"value_class\":"); appendJsonStr(json, valClass);
                        json.append('}');
                    }
                } catch (Throwable t) {
                    json.append(",\"value_preview\":"); appendJsonStr(json, "<error:" + t.getClass().getSimpleName() + ">");
                    json.append(",\"is_null\":false}");
                }
            }
        }

        json.append("],\"constructors\":[");
        try {
            Constructor[] ctors = cls.getDeclaredConstructors();
            int lim = Math.min(ctors.length, maxMembers);
            for (int i = 0; i < lim; i++) {
                Constructor c = ctors[i];
                if (i > 0) json.append(',');
                json.append("{\"modifiers\":"); appendJsonStr(json, Modifier.toString(c.getModifiers()));
                json.append(",\"params\":[");
                Class[] pts = c.getParameterTypes();
                for (int j = 0; j < pts.length; j++) {
                    if (j > 0) json.append(',');
                    appendJsonStr(json, pts[j].getName());
                }
                json.append("]}");
            }
        } catch (Throwable t) { linkageErrors.add("constructors:" + t.getClass().getName() + ":" + safeMsg(t)); }

        json.append("],\"methods\":[");
        try {
            Method[] methods = cls.getDeclaredMethods();
            int lim = Math.min(methods.length, maxMembers);
            for (int i = 0; i < lim; i++) {
                Method m = methods[i];
                if (i > 0) json.append(',');
                json.append("{\"name\":"); appendJsonStr(json, m.getName());
                json.append(",\"return_type\":"); appendJsonStr(json, m.getReturnType().getName());
                json.append(",\"modifiers\":"); appendJsonStr(json, Modifier.toString(m.getModifiers()));
                json.append(",\"params\":[");
                Class[] pts = m.getParameterTypes();
                for (int j = 0; j < pts.length; j++) {
                    if (j > 0) json.append(',');
                    appendJsonStr(json, pts[j].getName());
                }
                json.append("]}");
            }
        } catch (Throwable t) { linkageErrors.add("methods:" + t.getClass().getName() + ":" + safeMsg(t)); }

        json.append("],\"linkage_errors\":[");
        for (int i = 0; i < linkageErrors.size(); i++) {
            if (i > 0) json.append(',');
            appendJsonStr(json, String.valueOf(linkageErrors.get(i)));
        }
        json.append("]}");

        writeGzipJson(out, json.toString(), false, "");
    }

    private static void handleBytecode(Map args, Map out, Object hostBridge) {
        String className = argStr(args, "class_name", "").trim();
        String wantLoaderId = argStr(args, "loader_id", "").trim();
        boolean hasChunkArg = argStr(args, "chunk_bytes", "").trim().length() > 0;
        boolean hasOffsetArg = argStr(args, "offset", "").trim().length() > 0;
        boolean chunkedMode = hasChunkArg || hasOffsetArg;
        int offset = 0;
        int chunkBytes = MAX_BYTECODE_CHUNK_BYTES;
        int maxBytes;
        if (chunkedMode) {
            offset = argInt(args, "offset", 0);
            if (offset < 0) {
                setErr(out, "invalid_argument", "offset must be >= 0");
                return;
            }
            chunkBytes = clamp(argInt(args, "chunk_bytes", MAX_BYTECODE_CHUNK_BYTES), 1, MAX_BYTECODE_CHUNK_BYTES);
            maxBytes = clamp(argInt(args, "max_bytes", 2 * 1024 * 1024), 1, MAX_BYTECODE_CHUNK_TOTAL_CAP);
        } else {
            maxBytes = clamp(argInt(args, "max_bytes", 65536), 1, MAX_BYTECODE_HARD_CAP);
        }
        if (className.length() == 0) {
            setErr(out, "invalid_argument", "class_name is required");
            return;
        }

        Class cls = resolveClass(className, wantLoaderId, out, hostBridge);
        if (cls == null) return;

        ClassLoader cl = safeClassLoader(cls);
        String resPath = classToRes(cls.getName());
        String codeSource = codeSourceOf(cls);
        InputStream in = openClassStream(cls, cl, resPath);
        if (in == null) {
            out.put("ok", "0");
            out.put("error_code", "bytecode_unavailable");
            out.put("error_message", "class bytecode resource is unavailable (dynamic proxy or in-memory defined class): " + cls.getName());
            out.put("class_name", cls.getName());
            out.put("loader_id", loaderId(cl));
            out.put("resource_path", resPath);
            out.put("code_source", codeSource);
            return;
        }

        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        MessageDigest sha = null;
        try { sha = MessageDigest.getInstance("SHA-256"); } catch (Throwable ignored) {}
        byte[] buf = new byte[8192];
        int totalSize = 0;
        byte[] header = new byte[8];
        int headerLen = 0;
        boolean tooLarge = false;
        long wantStart = (long) offset;
        long wantEnd = chunkedMode ? ((long) offset + (long) chunkBytes) : (long) maxBytes;
        try {
            int n;
            while ((n = in.read(buf)) >= 0) {
                if (n == 0) continue;
                int prevTotal = totalSize;
                if (headerLen < 8) {
                    int copy = Math.min(8 - headerLen, n);
                    System.arraycopy(buf, 0, header, headerLen, copy);
                    headerLen += copy;
                }
                if (sha != null) sha.update(buf, 0, n);
                totalSize += n;
                if (totalSize > maxBytes) {
                    tooLarge = true;
                } else if (chunkedMode) {
                    long blockStart = (long) prevTotal;
                    long blockEnd = (long) totalSize;
                    long sliceStart = wantStart > blockStart ? (wantStart - blockStart) : 0L;
                    long sliceEnd = wantEnd < blockEnd ? (wantEnd - blockStart) : (long) n;
                    if (sliceEnd > sliceStart && bos.size() < chunkBytes) {
                        int toWrite = (int) Math.min(sliceEnd - sliceStart, (long) (chunkBytes - bos.size()));
                        if (toWrite > 0) {
                            bos.write(buf, (int) sliceStart, toWrite);
                        }
                    }
                } else {
                    bos.write(buf, 0, n);
                }
                if (totalSize > MAX_BYTECODE_CHUNK_TOTAL_CAP) break;
            }
        } catch (Throwable t) {
            setErr(out, "io_error", "failed to read class bytecode: " + safeMsg(t));
            return;
        } finally {
            try { in.close(); } catch (Throwable ignored) {}
        }

        int major = 0;
        int minor = 0;
        if (headerLen >= 8 && (header[0] & 0xff) == 0xca && (header[1] & 0xff) == 0xfe && (header[2] & 0xff) == 0xba && (header[3] & 0xff) == 0xbe) {
            minor = ((header[4] & 0xff) << 8) | (header[5] & 0xff);
            major = ((header[6] & 0xff) << 8) | (header[7] & 0xff);
        }
        String shaHex = sha != null ? toHex(sha.digest()) : "";

        if (tooLarge) {
            out.put("ok", "0");
            out.put("error_code", "bytecode_too_large");
            out.put("error_message", "class bytecode size " + totalSize + " exceeds max_bytes=" + maxBytes);
            out.put("class_name", cls.getName());
            out.put("loader_id", loaderId(cl));
            out.put("resource_path", resPath);
            out.put("code_source", codeSource);
            out.put("size", Integer.toString(totalSize));
            out.put("max_bytes", Integer.toString(maxBytes));
            out.put("classfile_major", Integer.toString(major));
            out.put("classfile_minor", Integer.toString(minor));
            out.put("sha256", shaHex);
            return;
        }

        if (chunkedMode && offset > totalSize) {
            setErr(out, "invalid_argument", "offset " + offset + " exceeds class bytecode size " + totalSize);
            return;
        }

        byte[] payload = bos.toByteArray();
        boolean hasMore = chunkedMode && ((offset + payload.length) < totalSize);

        // Return raw byte[] directly in NTLV (Go control plane encodes Base64)
        out.put("ok", "1");
        out.put("class_name", cls.getName());
        out.put("loader_id", loaderId(cl));
        out.put("loader_class", cl != null ? cl.getClass().getName() : "bootstrap");
        out.put("resource_path", resPath);
        out.put("code_source", codeSource);
        out.put("size", Integer.toString(totalSize));
        out.put("total_size", Integer.toString(totalSize));
        out.put("offset", Integer.toString(offset));
        out.put("chunk_length", Integer.toString(payload.length));
        out.put("has_more", hasMore ? "1" : "0");
        out.put("classfile_major", Integer.toString(major));
        out.put("classfile_minor", Integer.toString(minor));
        out.put("sha256", shaHex);
        out.put("bytes", payload);
    }

    private static int checkClassInitializedState(Class cls) {
        if (cls == null || cls.isPrimitive() || cls.isArray()) return 1;
        ensureClassInitStateHandles();
        int mode = initStateMode;
        if (mode == 1) {
            int st = invokeShouldBeInitialized(initStateSunMethod, initStateSunUnsafe, cls);
            if (st >= 0) return st;
        } else if (mode == 2) {
            int st = invokeShouldBeInitialized(initStateJdkMethod, initStateJdkUnsafe, cls);
            if (st >= 0) return st;
        } else if (mode == 3) {
            int st = invokeShouldBeInitializedHandle(cls);
            if (st >= 0) return st;
        }
        if (mode == 0) return -1;
        return checkClassInitializedStateViaVmClasses(cls);
    }

    private static void ensureClassInitStateHandles() {
        if (initStateHandlesResolved) return;
        synchronized (JavaInspectorClassesPlugin.class) {
            if (initStateHandlesResolved) return;
            try {
                try {
                    Class sunUnsafeClass = Class.forName("sun.misc.Unsafe", false, null);
                    Field f = sunUnsafeClass.getDeclaredField("theUnsafe");
                    f.setAccessible(true);
                    Object unsafe = f.get(null);
                    if (unsafe != null) {
                        Method m = sunUnsafeClass.getMethod("shouldBeInitialized", new Class[] { Class.class });
                        Object res = m.invoke(unsafe, new Object[] { JavaInspectorClassesPlugin.class });
                        if (res instanceof Boolean) {
                            initStateSunUnsafe = unsafe;
                            initStateSunMethod = m;
                            initStateMode = 1;
                            return;
                        }
                    }
                } catch (Throwable ignored) {}

                try {
                    Class jdkUnsafeClass = Class.forName("jdk.internal.misc.Unsafe", false, null);
                    Field f = jdkUnsafeClass.getDeclaredField("theUnsafe");
                    f.setAccessible(true);
                    Object unsafe = f.get(null);
                    if (unsafe != null) {
                        Method m = jdkUnsafeClass.getMethod("shouldBeInitialized", new Class[] { Class.class });
                        m.setAccessible(true);
                        Object res = m.invoke(unsafe, new Object[] { JavaInspectorClassesPlugin.class });
                        if (res instanceof Boolean) {
                            initStateJdkUnsafe = unsafe;
                            initStateJdkMethod = m;
                            initStateMode = 2;
                            return;
                        }
                    }
                } catch (Throwable ignored) {}

                try {
                    Class sunUnsafeClass = Class.forName("sun.misc.Unsafe", false, null);
                    Field uf = sunUnsafeClass.getDeclaredField("theUnsafe");
                    uf.setAccessible(true);
                    Object sunUnsafe = uf.get(null);
                    if (sunUnsafe != null) {
                        Method baseM = sunUnsafeClass.getMethod("staticFieldBase", new Class[] { Field.class });
                        Method offsetM = sunUnsafeClass.getMethod("staticFieldOffset", new Class[] { Field.class });
                        Method getObjM = sunUnsafeClass.getMethod("getObject", new Class[] { Object.class, Long.TYPE });
                        Object internalUnsafe = readStaticObjectViaUnsafe(
                                sunUnsafe, baseM, offsetM, getObjM, sunUnsafeClass, "theInternalUnsafe");
                        Class lookupClass = Class.forName("java.lang.invoke.MethodHandles$Lookup", false, null);
                        Object lookup = readStaticObjectViaUnsafe(
                                sunUnsafe, baseM, offsetM, getObjM, lookupClass, "IMPL_LOOKUP");
                        if (internalUnsafe != null && lookup != null) {
                            Class methodTypeClass = Class.forName("java.lang.invoke.MethodType", false, null);
                            Method methodTypeMethod = methodTypeClass.getMethod(
                                    "methodType", new Class[] { Class.class, Class[].class });
                            Object methodType = methodTypeMethod.invoke(
                                    null, new Object[] { Boolean.TYPE, new Class[] { Class.class } });
                            Method findVirtual = lookupClass.getMethod(
                                    "findVirtual", new Class[] { Class.class, String.class, methodTypeClass });
                            Object handle = findVirtual.invoke(
                                    lookup, new Object[] { internalUnsafe.getClass(), "shouldBeInitialized", methodType });
                            Class methodHandleClass = Class.forName("java.lang.invoke.MethodHandle", false, null);
                            Method invokeWithArgs = methodHandleClass.getMethod(
                                    "invokeWithArguments", new Class[] { Object[].class });
                            Object res = invokeWithArgs.invoke(
                                    handle, new Object[] { new Object[] { internalUnsafe, JavaInspectorClassesPlugin.class } });
                            if (res instanceof Boolean) {
                                initStateInternalUnsafe = internalUnsafe;
                                initStateShouldBeInitializedHandle = handle;
                                initStateInvokeWithArguments = invokeWithArgs;
                                initStateMode = 3;
                                return;
                            }
                        }
                    }
                } catch (Throwable ignored) {}

                try {
                    MBeanServer server = ManagementFactory.getPlatformMBeanServer();
                    ObjectName name = new ObjectName(DIAGNOSTIC_COMMAND_MBEAN);
                    if (server.isRegistered(name)) {
                        MBeanInfo info = server.getMBeanInfo(name);
                        MBeanOperationInfo[] ops = info != null ? info.getOperations() : null;
                        if (ops != null) {
                            for (int i = 0; i < ops.length; i++) {
                                if ("vmClasses".equals(ops[i].getName())) {
                                    initStateDiagnosticServer = server;
                                    initStateDiagnosticName = name;
                                    initStateMode = 4;
                                    return;
                                }
                            }
                        }
                    }
                } catch (Throwable ignored) {}
                initStateMode = 0;
            } catch (Throwable ignored) {
                initStateMode = 0;
            } finally {
                initStateHandlesResolved = true;
            }
        }
    }

    private static Object readStaticObjectViaUnsafe(Object unsafe, Method baseM, Method offsetM,
            Method getObjM, Class owner, String fieldName) throws Throwable {
        Field f = owner.getDeclaredField(fieldName);
        Object base = baseM.invoke(unsafe, new Object[] { f });
        Object off = offsetM.invoke(unsafe, new Object[] { f });
        return getObjM.invoke(unsafe, new Object[] { base, off });
    }

    private static int invokeShouldBeInitialized(Method m, Object unsafe, Class cls) {
        if (m == null || unsafe == null) return -1;
        try {
            Object res = m.invoke(unsafe, new Object[] { cls });
            if (res instanceof Boolean) {
                return ((Boolean) res).booleanValue() ? 0 : 1;
            }
        } catch (Throwable ignored) {}
        return -1;
    }

    private static int invokeShouldBeInitializedHandle(Class cls) {
        Object handle = initStateShouldBeInitializedHandle;
        Object internalUnsafe = initStateInternalUnsafe;
        Method invokeWithArgs = initStateInvokeWithArguments;
        if (handle == null || internalUnsafe == null || invokeWithArgs == null) return -1;
        try {
            Object res = invokeWithArgs.invoke(
                    handle, new Object[] { new Object[] { internalUnsafe, cls } });
            if (res instanceof Boolean) {
                return ((Boolean) res).booleanValue() ? 0 : 1;
            }
        } catch (Throwable ignored) {}
        return -1;
    }

    private static int checkClassInitializedStateViaVmClasses(Class cls) {
        try {
            MBeanServer server = initStateDiagnosticServer;
            if (server == null) server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = initStateDiagnosticName;
            if (name == null) name = new ObjectName(DIAGNOSTIC_COMMAND_MBEAN);
            Object res = server.invoke(name, "vmClasses",
                    new Object[] { new String[0] },
                    new String[] { String[].class.getName() });
            if (res == null) return -1;
            String text = String.valueOf(res);
            String[] lines = text.split("\n");
            String target = cls.getName();
            int seen = -2;
            for (int i = 0; i < lines.length; i++) {
                String trimmed = lines[i].trim();
                if (!vmClassesLineMatches(trimmed, target)) continue;
                int state = parseVmClassesState(trimmed);
                if (seen == -2) {
                    seen = state;
                } else if (seen != state) {
                    return -1;
                }
            }
            return seen == -2 ? -1 : seen;
        } catch (Throwable ignored) {}
        return -1;
    }

    private static boolean vmClassesLineMatches(String trimmedLine, String className) {
        if (trimmedLine == null || className == null || className.length() == 0) return false;
        if (trimmedLine.length() < className.length()) return false;
        if (!trimmedLine.endsWith(className)) return false;
        if (trimmedLine.length() == className.length()) return true;
        return Character.isWhitespace(trimmedLine.charAt(trimmedLine.length() - className.length() - 1));
    }

    private static int parseVmClassesState(String trimmedLine) {
        String[] parts = trimmedLine.split("\\s+");
        if (parts.length < 4) return -1;
        String state = parts[2];
        if ("fully_initialized".equals(state)) return 1;
        if ("loaded".equals(state) || "linked".equals(state) || "allocated".equals(state)
                || "unlinked".equals(state) || "being_initialized".equals(state)
                || "initialization_error".equals(state) || "uninitialized".equals(state)) {
            return 0;
        }
        return -1;
    }

    private static String[] lookupStaticConstantPreview(Map constantValues, String fieldName, Class fieldType) {
        if (constantValues == null || constantValues.isEmpty()) return null;
        String descriptor = jvmFieldDescriptor(fieldType);
        if (descriptor == null || descriptor.length() == 0) return null;
        Object val = constantValues.get(fieldName + ":" + descriptor);
        return val instanceof String[] ? (String[]) val : null;
    }

    private static void appendConstantStaticValue(StringBuffer json, String[] previewAndClass) {
        json.append(",\"value_preview\":"); appendJsonStr(json, previewAndClass[0]);
        json.append(",\"is_null\":false,\"value_class\":"); appendJsonStr(json, previewAndClass[1]);
        json.append('}');
    }

    private static String jvmFieldDescriptor(Class type) {
        if (type == null) return "";
        StringBuffer sb = new StringBuffer();
        Class cur = type;
        while (cur != null && cur.isArray()) {
            sb.append('[');
            cur = cur.getComponentType();
        }
        if (cur == null) return "";
        if (cur == Boolean.TYPE) sb.append('Z');
        else if (cur == Byte.TYPE) sb.append('B');
        else if (cur == Character.TYPE) sb.append('C');
        else if (cur == Short.TYPE) sb.append('S');
        else if (cur == Integer.TYPE) sb.append('I');
        else if (cur == Long.TYPE) sb.append('J');
        else if (cur == Float.TYPE) sb.append('F');
        else if (cur == Double.TYPE) sb.append('D');
        else if (cur == Void.TYPE) sb.append('V');
        else {
            String name = cur.getName();
            sb.append('L');
            for (int i = 0; i < name.length(); i++) {
                char c = name.charAt(i);
                sb.append(c == '.' ? '/' : c);
            }
            sb.append(';');
        }
        return sb.toString();
    }

    private static Map parseStaticConstantValues(byte[] raw) {
        Map out = new HashMap();
        if (raw == null || raw.length < 10) return out;
        DataInputStream dis = null;
        try {
            dis = new DataInputStream(new ByteArrayInputStream(raw));
            if (dis.readInt() != 0xCAFEBABE) return out;
            dis.readUnsignedShort();
            dis.readUnsignedShort();
            int cpCount = dis.readUnsignedShort();
            if (cpCount < 1) return out;
            int[] cpTags = new int[cpCount];
            String[] cpUtf8 = new String[cpCount];
            Object[] cpVals = new Object[cpCount];
            for (int i = 1; i < cpCount; i++) {
                int tag = dis.readUnsignedByte();
                cpTags[i] = tag;
                if (tag == 1) {
                    cpUtf8[i] = dis.readUTF();
                } else if (tag == 3) {
                    cpVals[i] = Integer.valueOf(dis.readInt());
                } else if (tag == 4) {
                    cpVals[i] = Float.valueOf(dis.readFloat());
                } else if (tag == 5) {
                    cpVals[i] = Long.valueOf(dis.readLong());
                    i++;
                } else if (tag == 6) {
                    cpVals[i] = Double.valueOf(dis.readDouble());
                    i++;
                } else if (tag == 8) {
                    cpVals[i] = Integer.valueOf(dis.readUnsignedShort());
                } else if (tag == 7 || tag == 16 || tag == 19 || tag == 20) {
                    dis.readUnsignedShort();
                } else if (tag == 9 || tag == 10 || tag == 11 || tag == 12 || tag == 17 || tag == 18) {
                    dis.readUnsignedShort();
                    dis.readUnsignedShort();
                } else if (tag == 15) {
                    dis.readUnsignedByte();
                    dis.readUnsignedShort();
                } else {
                    return out;
                }
            }
            for (int i = 1; i < cpCount; i++) {
                if (cpTags[i] == 8 && cpVals[i] instanceof Integer) {
                    int u = ((Integer) cpVals[i]).intValue();
                    if (u > 0 && u < cpCount && cpUtf8[u] != null) {
                        cpVals[i] = cpUtf8[u];
                    }
                }
            }
            dis.readUnsignedShort();
            dis.readUnsignedShort();
            dis.readUnsignedShort();
            int ifaceCount = dis.readUnsignedShort();
            skipFully(dis, (long) ifaceCount * 2L);
            int fieldCount = dis.readUnsignedShort();
            for (int i = 0; i < fieldCount; i++) {
                int accessFlags = dis.readUnsignedShort();
                int nameIdx = dis.readUnsignedShort();
                int descIdx = dis.readUnsignedShort();
                int attrCount = dis.readUnsignedShort();
                String fname = nameIdx > 0 && nameIdx < cpCount ? cpUtf8[nameIdx] : null;
                String fdesc = descIdx > 0 && descIdx < cpCount ? cpUtf8[descIdx] : null;
                boolean include = fname != null && fdesc != null
                        && (accessFlags & Modifier.STATIC) != 0
                        && (accessFlags & Modifier.FINAL) != 0;
                for (int a = 0; a < attrCount; a++) {
                    int attrNameIdx = dis.readUnsignedShort();
                    long attrLen = ((long) dis.readInt()) & 0xffffffffL;
                    String attrName = attrNameIdx > 0 && attrNameIdx < cpCount ? cpUtf8[attrNameIdx] : null;
                    if (include && "ConstantValue".equals(attrName) && attrLen == 2L) {
                        int cvIdx = dis.readUnsignedShort();
                        if (cvIdx > 0 && cvIdx < cpCount) {
                            String[] formatted = formatConstantValue(cpTags[cvIdx], cpVals[cvIdx], fdesc);
                            if (formatted != null) {
                                out.put(fname + ":" + fdesc, formatted);
                            }
                        }
                    } else {
                        skipFully(dis, attrLen);
                    }
                }
            }
        } catch (Throwable ignored) {
            return out;
        } finally {
            if (dis != null) {
                try { dis.close(); } catch (Throwable ignored) {}
            }
        }
        return out;
    }

    private static void skipFully(DataInputStream dis, long len) throws IOException {
        long remaining = len;
        while (remaining > 0) {
            long skipped = dis.skip(remaining);
            if (skipped <= 0) {
                if (dis.read() < 0) throw new EOFException();
                skipped = 1;
            }
            remaining -= skipped;
        }
    }

    private static String[] formatConstantValue(int tag, Object val, String descriptor) {
        if (val == null) return null;
        if (tag == 8) {
            if (!(val instanceof String)) return null;
            return new String[] { truncateStaticStringPreview((String) val), "java.lang.String" };
        }
        if (descriptor != null && descriptor.length() == 1 && val instanceof Integer) {
            int iv = ((Integer) val).intValue();
            char d = descriptor.charAt(0);
            if (d == 'Z') return new String[] { iv != 0 ? "true" : "false", "java.lang.Boolean" };
            if (d == 'B') return new String[] { Integer.toString((byte) iv), "java.lang.Byte" };
            if (d == 'S') return new String[] { Integer.toString((short) iv), "java.lang.Short" };
            if (d == 'C') return new String[] { String.valueOf((char) iv), "java.lang.Character" };
            if (d == 'I') return new String[] { Integer.toString(iv), "java.lang.Integer" };
        }
        if (descriptor != null && descriptor.length() == 1 && val instanceof Long
                && descriptor.charAt(0) == 'J') {
            return new String[] { Long.toString(((Long) val).longValue()), "java.lang.Long" };
        }
        if (descriptor != null && descriptor.length() == 1 && val instanceof Float
                && descriptor.charAt(0) == 'F') {
            return new String[] { Float.toString(((Float) val).floatValue()), "java.lang.Float" };
        }
        if (descriptor != null && descriptor.length() == 1 && val instanceof Double
                && descriptor.charAt(0) == 'D') {
            return new String[] { Double.toString(((Double) val).doubleValue()), "java.lang.Double" };
        }
        if (val instanceof Integer) {
            return new String[] { Integer.toString(((Integer) val).intValue()), "java.lang.Integer" };
        }
        if (val instanceof Long) {
            return new String[] { Long.toString(((Long) val).longValue()), "java.lang.Long" };
        }
        if (val instanceof Float) {
            return new String[] { Float.toString(((Float) val).floatValue()), "java.lang.Float" };
        }
        if (val instanceof Double) {
            return new String[] { Double.toString(((Double) val).doubleValue()), "java.lang.Double" };
        }
        if (val instanceof String) {
            return new String[] { truncateStaticStringPreview((String) val), "java.lang.String" };
        }
        return null;
    }

    private static String truncateStaticStringPreview(String s) {
        if (s.length() > MAX_STATIC_FIELD_PREVIEW_CHARS) {
            return s.substring(0, MAX_STATIC_FIELD_PREVIEW_CHARS) + "...(len=" + s.length() + ")";
        }
        return s;
    }

    private static String safeStaticValuePreview(Object val) {
        if (val == null) return "null";
        if (val instanceof String) {
            return truncateStaticStringPreview((String) val);
        }
        Class vc = val.getClass();
        if (vc == Boolean.class || vc == Byte.class || vc == Short.class
                || vc == Integer.class || vc == Long.class || vc == Float.class
                || vc == Double.class || vc == Character.class) {
            return String.valueOf(val);
        }
        if (val instanceof Enum) {
            return ((Enum) val).name();
        }
        if (val instanceof Class) {
            return ((Class) val).getName();
        }
        if (vc.isArray()) {
            Class comp = vc.getComponentType();
            int len = 0;
            try { len = java.lang.reflect.Array.getLength(val); } catch (Throwable ignored) {}
            return (comp != null ? comp.getName() : "Object") + "[" + len + "]@" + Integer.toHexString(System.identityHashCode(val));
        }
        return vc.getName() + "@" + Integer.toHexString(System.identityHashCode(val));
    }

    private static Class resolveClass(String className, String wantLoaderId, Map out, Object hostBridge) {
        List loaders = discoverLoaders(hostBridge, null);
        if (wantLoaderId.length() > 0) {
            if ("bootstrap@0:0".equals(wantLoaderId)) {
                try { return Class.forName(className, false, null); } catch (Throwable t) {
                    setErr(out, "class_not_found", "class not found in bootstrap loader: " + className);
                    return null;
                }
            }
            List matched = findLoadersById(loaders, wantLoaderId);
            if (matched.size() == 0) {
                setErr(out, "loader_not_found", "classloader not found: " + wantLoaderId);
                return null;
            }
            if (matched.size() > 1) {
                setErr(out, "ambiguous_loader", "multiple distinct classloaders match id: " + wantLoaderId);
                return null;
            }
            ClassLoader cl = (ClassLoader) matched.get(0);
            try { return Class.forName(className, false, cl); } catch (Throwable t) {
                // Fallback to loaded_vector or observed class on that loader (e.g. dynamic classes)
                Class found = findInLoadedOrObserved(className, cl, hostBridge);
                if (found != null) return found;
                setErr(out, "class_not_found", "class not found in loader " + wantLoaderId + ": " + className);
                return null;
            }
        }
        ClassLoader tccl = null;
        try { tccl = Thread.currentThread().getContextClassLoader(); } catch (Throwable ignored) {}
        if (tccl != null) {
            try { return Class.forName(className, false, tccl); } catch (Throwable ignored) {}
        }
        ClassLoader sys = null;
        try { sys = ClassLoader.getSystemClassLoader(); } catch (Throwable ignored) {}
        if (sys != null) {
            try { return Class.forName(className, false, sys); } catch (Throwable ignored) {}
        }
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            try { return Class.forName(className, false, cl); } catch (Throwable ignored) {}
        }
        Class found = findInLoadedOrObserved(className, null, hostBridge);
        if (found != null) return found;
        try { return Class.forName(className, false, null); } catch (Throwable ignored) {}
        setErr(out, "class_not_found", "class not found: " + className);
        return null;
    }

    private static Class findInLoadedOrObserved(String className, ClassLoader restrict, Object hostBridge) {
        List observed = collectObservedClasses(restrict);
        for (int i = 0; i < observed.size(); i++) {
            Class c = (Class) observed.get(i);
            if (className.equals(c.getName())) return c;
        }
        try {
            Field f = ClassLoader.class.getDeclaredField("classes");
            f.setAccessible(true);
            List loaders = restrict != null ? new ArrayList() : discoverLoaders(hostBridge, null);
            if (restrict != null) loaders.add(restrict);
            for (int i = 0; i < loaders.size(); i++) {
                ClassLoader cl = (ClassLoader) loaders.get(i);
                Object vec = f.get(cl);
                if (vec instanceof Vector) {
                    Object[] snap = ((Vector) vec).toArray();
                    for (int j = 0; j < snap.length; j++) {
                        if (snap[j] instanceof Class && className.equals(((Class) snap[j]).getName())) {
                            return (Class) snap[j];
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static void scanDirectory(File dir, String relPkg, ClassLoader cl,
            String pattern, String matchMode, Map seenKeys, List rows, int[] counter, long deadline, int depth) {
        if (depth > 32 || counter[0] >= MAX_CLASSPATH_ENTRIES || System.currentTimeMillis() > deadline) return;
        File[] children = dir.listFiles();
        if (children == null) return;
        for (int i = 0; i < children.length; i++) {
            if (counter[0] >= MAX_CLASSPATH_ENTRIES || System.currentTimeMillis() > deadline) return;
            File child = children[i];
            String name = child.getName();
            if (child.isDirectory()) {
                String nextPkg = relPkg.length() == 0 ? name : relPkg + "." + name;
                scanDirectory(child, nextPkg, cl, pattern, matchMode, seenKeys, rows, counter, deadline, depth + 1);
            } else if (name.endsWith(".class")) {
                counter[0]++;
                String simple = name.substring(0, name.length() - 6);
                String cn = relPkg.length() == 0 ? simple : relPkg + "." + simple;
                if (!matchText(cn, pattern, matchMode)) continue;
                String lid = loaderId(cl);
                String key = cn + "|" + lid;
                if (seenKeys.containsKey(key)) continue;
                seenKeys.put(key, Boolean.TRUE);
                rows.add(new Object[] { cn, lid, cl != null ? cl.getClass().getName() : "bootstrap", classToRes(cn), dir.getAbsolutePath(), "classpath", Boolean.FALSE, cl });
            }
        }
    }

    private static void scanArchiveFile(File archive, ClassLoader cl,
            String pattern, String matchMode, Map seenKeys, List rows, int[] counter, long deadline) {
        ZipInputStream zis = null;
        try {
            zis = new ZipInputStream(new FileInputStream(archive));
            scanZipStream(zis, archive.getAbsolutePath(), cl, pattern, matchMode, seenKeys, rows, counter, deadline, 0);
        } catch (Throwable ignored) {
        } finally {
            if (zis != null) {
                try { zis.close(); } catch (Throwable ignored) {}
            }
        }
    }

    private static void scanZipStream(ZipInputStream zis, String sourceLabel, ClassLoader cl,
            String pattern, String matchMode, Map seenKeys, List rows, int[] counter, long deadline, int depth) {
        if (depth > 2) return;
        try {
            ZipEntry entry;
            while ((entry = zis.getNextEntry()) != null) {
                if (counter[0] >= MAX_CLASSPATH_ENTRIES || System.currentTimeMillis() > deadline) break;
                if (entry.isDirectory()) continue;
                String en = entry.getName();
                counter[0]++;
                if (en.endsWith(".class")) {
                    String normalized = en;
                    if (normalized.startsWith("WEB-INF/classes/")) {
                        normalized = normalized.substring("WEB-INF/classes/".length());
                    } else if (normalized.startsWith("BOOT-INF/classes/")) {
                        normalized = normalized.substring("BOOT-INF/classes/".length());
                    } else if (normalized.startsWith("META-INF/versions/")) {
                        int slash = normalized.indexOf('/', "META-INF/versions/".length());
                        if (slash > "META-INF/versions/".length() && slash + 1 < normalized.length()) {
                            normalized = normalized.substring(slash + 1);
                        }
                    }
                    String cn = normalized.substring(0, normalized.length() - 6).replace('/', '.');
                    if (matchText(cn, pattern, matchMode)) {
                        String lid = loaderId(cl);
                        String key = cn + "|" + lid;
                        if (!seenKeys.containsKey(key)) {
                            seenKeys.put(key, Boolean.TRUE);
                            rows.add(new Object[] { cn, lid, cl != null ? cl.getClass().getName() : "bootstrap", en, sourceLabel, "classpath", Boolean.FALSE, cl });
                        }
                    }
                } else if (depth == 0 && en.endsWith(".jar") && (en.startsWith("WEB-INF/lib/") || en.startsWith("BOOT-INF/lib/"))) {
                    // Read nested JAR bytes (bounded) and scan inner entries
                    ByteArrayOutputStream inner = new ByteArrayOutputStream();
                    byte[] buf = new byte[4096];
                    int n;
                    int total = 0;
                    boolean tooBig = false;
                    while ((n = zis.read(buf)) > 0) {
                        total += n;
                        if (total > 8 * 1024 * 1024) { tooBig = true; break; }
                        inner.write(buf, 0, n);
                    }
                    if (!tooBig && total > 0) {
                        ZipInputStream nested = new ZipInputStream(new java.io.ByteArrayInputStream(inner.toByteArray()));
                        try {
                            scanZipStream(nested, sourceLabel + "!" + en, cl, pattern, matchMode, seenKeys, rows, counter, deadline, depth + 1);
                        } finally {
                            try { nested.close(); } catch (Throwable ignored) {}
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static List collectObservedClasses(ClassLoader restrict) {
        IdentityHashMap seen = new IdentityHashMap();
        List out = new ArrayList();
        List threads = collectAllThreads();
        for (int i = 0; i < threads.size(); i++) {
            Thread t = (Thread) threads.get(i);
            addObserved(t.getClass(), restrict, seen, out);
            ClassLoader tccl = safeTccl(t);
            if (tccl != null) addObserved(tccl.getClass(), restrict, seen, out);
            try {
                StackTraceElement[] st = t.getStackTrace();
                for (int j = 0; st != null && j < st.length; j++) {
                    String cn = st[j].getClassName();
                    ClassLoader target = restrict != null ? restrict : tccl;
                    if (target != null) {
                        try { addObserved(Class.forName(cn, false, target), restrict, seen, out); } catch (Throwable ignored) {}
                    }
                }
            } catch (Throwable ignored) {}
            // Inspect thread target/runnable class and Servlet/Spring context classes
            try {
                Field tf = Thread.class.getDeclaredField("target");
                tf.setAccessible(true);
                Object runnable = tf.get(t);
                if (runnable != null) addObserved(runnable.getClass(), restrict, seen, out);
            } catch (Throwable ignored) {}
        }
        return out;
    }

    private static void addObserved(Class c, ClassLoader restrict, IdentityHashMap seen, List out) {
        if (c == null || seen.containsKey(c)) return;
        if (restrict != null && safeClassLoader(c) != restrict) return;
        seen.put(c, Boolean.TRUE);
        out.add(c);
    }

    private static InputStream openClassStream(Class cls, ClassLoader cl, String resPath) {
        if (cl != null) {
            try {
                InputStream is = cl.getResourceAsStream(resPath);
                if (is != null) return is;
            } catch (Throwable ignored) {}
        }
        if (cls != null) {
            try {
                InputStream is = cls.getResourceAsStream("/" + resPath);
                if (is != null) return is;
            } catch (Throwable ignored) {}
        }
        try {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            if (sys != null) return sys.getResourceAsStream(resPath);
        } catch (Throwable ignored) {}
        return null;
    }

    private static Object[] inspectClassBytes(Class cls, ClassLoader cl, String resPath, int maxCap) {
        InputStream in = openClassStream(cls, cl, resPath);
        if (in == null) return null;
        try {
            MessageDigest sha = null;
            try { sha = MessageDigest.getInstance("SHA-256"); } catch (Throwable ignored) {}
            byte[] buf = new byte[4096];
            byte[] header = new byte[8];
            int headerLen = 0;
            int total = 0;
            boolean bytesOverflow = false;
            ByteArrayOutputStream classBytesOut = new ByteArrayOutputStream();
            int n;
            while ((n = in.read(buf)) >= 0) {
                if (n == 0) continue;
                if (headerLen < 8) {
                    int copy = Math.min(8 - headerLen, n);
                    System.arraycopy(buf, 0, header, headerLen, copy);
                    headerLen += copy;
                }
                if (sha != null) sha.update(buf, 0, n);
                total += n;
                if (total > maxCap) {
                    bytesOverflow = true;
                    break;
                }
                classBytesOut.write(buf, 0, n);
            }
            int major = 0;
            int minor = 0;
            if (headerLen >= 8 && (header[0] & 0xff) == 0xca && (header[1] & 0xff) == 0xfe && (header[2] & 0xff) == 0xba && (header[3] & 0xff) == 0xbe) {
                minor = ((header[4] & 0xff) << 8) | (header[5] & 0xff);
                major = ((header[6] & 0xff) << 8) | (header[7] & 0xff);
            }
            String shaHex = sha != null ? toHex(sha.digest()) : "";
            byte[] rawBytes = bytesOverflow ? null : classBytesOut.toByteArray();
            return new Object[] { Integer.valueOf(total), Integer.valueOf(major), Integer.valueOf(minor), shaHex, rawBytes };
        } catch (Throwable ignored) {
            return null;
        } finally {
            try { in.close(); } catch (Throwable ignored) {}
        }
    }

    private static void scanMountedJarLoaderClasses(ClassLoader cl, String jarId, String jarLabel,
            String pattern, String matchMode, Map seenKeys, List rows, int[] counter) {
        try {
            Field f = cl.getClass().getDeclaredField("classNames");
            f.setAccessible(true);
            Object val = f.get(cl);
            if (!(val instanceof List)) return;
            List snap;
            synchronized (cl) {
                snap = new ArrayList((List) val);
            }
            String lid = loaderId(cl);
            String lcls = cl.getClass().getName();
            String cs = "jar:" + jarId + (jarLabel != null && jarLabel.length() > 0 ? " (" + jarLabel + ")" : "");
            for (int i = 0; i < snap.size(); i++) {
                if (counter[0] >= MAX_CLASSPATH_ENTRIES) break;
                counter[0]++;
                Object item = snap.get(i);
                if (!(item instanceof String)) continue;
                String cn = (String) item;
                if (!matchText(cn, pattern, matchMode)) continue;
                String key = cn + "|" + lid;
                if (seenKeys.containsKey(key)) continue;
                seenKeys.put(key, Boolean.TRUE);
                rows.add(new Object[] { cn, lid, lcls, classToRes(cn), cs, "jar_host", Boolean.FALSE, cl });
            }
        } catch (Throwable ignored) {}
    }

    private static List discoverLoaders(Object hostBridge, IdentityHashMap jarMetaByLoader) {
        IdentityHashMap all = new IdentityHashMap();
        if (hostBridge != null) {
            List jarLoaders = new ArrayList();
            try {
                hostBridge.equals(new Object[]{"list_jar_loaders", jarLoaders});
            } catch (Throwable ignored) {}
            for (int i = 0; i < jarLoaders.size(); i++) {
                Object item = jarLoaders.get(i);
                if (!(item instanceof Object[])) continue;
                Object[] rec = (Object[]) item;
                if (rec.length < 5 || !(rec[4] instanceof ClassLoader)) continue;
                ClassLoader jcl = (ClassLoader) rec[4];
                addChain(jcl, all);
                if (jarMetaByLoader != null) {
                    String jid = rec[0] != null ? String.valueOf(rec[0]) : "";
                    String jlabel = rec[1] != null ? String.valueOf(rec[1]) : "";
                    String jmode = rec[2] != null ? String.valueOf(rec[2]) : "";
                    String jpath = rec[3] != null ? String.valueOf(rec[3]) : "";
                    jarMetaByLoader.put(jcl, new String[]{jid, jlabel, jmode, jpath});
                }
            }
        }
        try {
            Method m = ClassLoader.class.getMethod("getPlatformClassLoader", new Class[0]);
            Object pl = m.invoke(null, new Object[0]);
            if (pl instanceof ClassLoader) addChain((ClassLoader) pl, all);
        } catch (Throwable ignored) {}
        try {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            if (sys != null) addChain(sys, all);
        } catch (Throwable ignored) {}
        ClassLoader own = JavaInspectorClassesPlugin.class.getClassLoader();
        if (own != null) addChain(own, all);
        List threads = collectAllThreads();
        for (int i = 0; i < threads.size(); i++) {
            ClassLoader tccl = safeTccl((Thread) threads.get(i));
            if (tccl != null) addChain(tccl, all);
        }
        try {
            Class ash = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
            Field f = ash.getDeclaredField("hooks");
            f.setAccessible(true);
            Object hooks = f.get(null);
            if (hooks instanceof Map) {
                Iterator it = ((Map) hooks).keySet().iterator();
                while (it.hasNext()) {
                    Object hook = it.next();
                    if (hook == null || hook.getClass().getName().indexOf("SpringApplicationShutdownHook") < 0) continue;
                    Field cf = null;
                    Class hc = hook.getClass();
                    for (int d = 0; hc != null && d < 8; d++) {
                        try { cf = hc.getDeclaredField("contexts"); break; } catch (NoSuchFieldException ignored) { hc = hc.getSuperclass(); }
                    }
                    if (cf != null) {
                        cf.setAccessible(true);
                        Object ctxs = cf.get(hook);
                        if (ctxs instanceof java.util.Collection) {
                            Iterator cit = ((java.util.Collection) ctxs).iterator();
                            while (cit.hasNext()) {
                                Object ac = cit.next();
                                if (ac != null) {
                                    ClassLoader acl = safeClassLoader(ac.getClass());
                                    if (acl != null) addChain(acl, all);
                                }
                            }
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
        return new ArrayList(all.keySet());
    }

    private static List findLoadersById(List loaders, String wantId) {
        List out = new ArrayList();
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (wantId.equals(loaderId(cl))) out.add(cl);
        }
        return out;
    }

    private static void addChain(ClassLoader cl, IdentityHashMap all) {
        ClassLoader cur = cl;
        for (int i = 0; cur != null && i < 64; i++) {
            if (all.containsKey(cur)) break;
            all.put(cur, Boolean.TRUE);
            cur = safeParent(cur);
        }
    }

    private static List collectAllThreads() {
        Map byId = new HashMap();
        try {
            ThreadGroup g = Thread.currentThread().getThreadGroup();
            while (g != null && g.getParent() != null) g = g.getParent();
            if (g != null) {
                int cap = Math.max(64, g.activeCount() * 2 + 32);
                Thread[] buf = new Thread[cap];
                int n = g.enumerate(buf, true);
                for (int i = 0; i < n; i++) {
                    if (buf[i] != null) byId.put(Long.valueOf(buf[i].getId()), buf[i]);
                }
            }
        } catch (Throwable ignored) {}
        try {
            Map traces = Thread.getAllStackTraces();
            Iterator it = traces.keySet().iterator();
            while (it.hasNext()) {
                Thread t = (Thread) it.next();
                if (t != null) byId.put(Long.valueOf(t.getId()), t);
            }
        } catch (Throwable ignored) {}
        return new ArrayList(byId.values());
    }

    private static File urlToFile(URL url) {
        if (url == null) return null;
        if (!"file".equalsIgnoreCase(url.getProtocol())) return null;
        try { return new File(url.toURI()); } catch (Throwable ignored) {}
        try { return new File(url.getPath()); } catch (Throwable ignored) { return null; }
    }

    private static String codeSourceOf(Class cls) {
        try {
            ProtectionDomain pd = cls.getProtectionDomain();
            if (pd != null) {
                CodeSource cs = pd.getCodeSource();
                if (cs != null && cs.getLocation() != null) return cs.getLocation().toExternalForm();
            }
        } catch (Throwable ignored) {}
        return "";
    }

    private static String classToRes(String className) {
        return className.replace('.', '/') + ".class";
    }

    private static boolean matchText(String text, String pattern, String mode) {
        if (pattern == null || pattern.length() == 0) return true;
        if (text == null) return false;
        String tLow = text.toLowerCase(Locale.ENGLISH);
        String pLow = pattern.toLowerCase(Locale.ENGLISH);
        if ("exact".equals(mode)) return tLow.equals(pLow);
        if ("prefix".equals(mode)) return tLow.startsWith(pLow);
        if ("glob".equals(mode)) return globMatch(tLow, pLow);
        return tLow.indexOf(pLow) >= 0;
    }

    private static boolean globMatch(String s, String p) {
        int si = 0, pi = 0, star = -1, match = 0;
        int sl = s.length(), pl = p.length();
        while (si < sl) {
            if (pi < pl && (p.charAt(pi) == '?' || p.charAt(pi) == s.charAt(si))) {
                si++; pi++;
            } else if (pi < pl && p.charAt(pi) == '*') {
                star = pi++; match = si;
            } else if (star != -1) {
                pi = star + 1; si = ++match;
            } else {
                return false;
            }
        }
        while (pi < pl && p.charAt(pi) == '*') pi++;
        return pi == pl;
    }

    private static String sha256Hex(byte[] raw) {
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            return toHex(md.digest(raw));
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String toHex(byte[] bytes) {
        StringBuffer sb = new StringBuffer(bytes.length * 2);
        for (int i = 0; i < bytes.length; i++) {
            int v = bytes[i] & 0xff;
            sb.append(HEX[v >>> 4]);
            sb.append(HEX[v & 0x0f]);
        }
        return sb.toString();
    }

    private static ClassLoader safeTccl(Thread t) {
        try { return t.getContextClassLoader(); } catch (Throwable ignored) { return null; }
    }

    private static ClassLoader safeClassLoader(Class c) {
        try { return c.getClassLoader(); } catch (Throwable ignored) { return null; }
    }

    private static ClassLoader safeParent(ClassLoader cl) {
        try { return cl.getParent(); } catch (Throwable ignored) { return null; }
    }

    private static String loaderId(ClassLoader cl) {
        if (cl == null) return "bootstrap@0:0";
        int hash = System.identityHashCode(cl);
        ClassLoader p = safeParent(cl);
        int parentHash = p != null ? System.identityHashCode(p) : 0;
        return cl.getClass().getName() + "@" + Integer.toHexString(hash) + ":" + Integer.toHexString(parentHash);
    }

    private static void writeGzipJson(Map out, String json, boolean truncated, String truncatedReason) {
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
            if (truncated) {
                out.put("truncated", "1");
                if (truncatedReason != null && truncatedReason.length() > 0) {
                    out.put("truncated_reason", truncatedReason);
                }
            }
        } catch (Throwable t) {
            setErr(out, "encode_error", "failed to compress classes JSON: " + safeMsg(t));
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

    private static int clamp(int v, int lo, int hi) {
        if (v < lo) return lo;
        if (v > hi) return hi;
        return v;
    }

    private static int argInt(Map args, String key, int def) {
        String v = argStr(args, key, "").trim();
        if (v.length() == 0) return def;
        try { return Integer.parseInt(v); } catch (Throwable t) { return def; }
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
        try { String v = System.getProperty(key); return v != null ? v : ""; } catch (Throwable t) { return ""; }
    }

    private static String safeMsg(Throwable t) {
        if (t == null) return "";
        try { String m = t.getMessage(); return m != null ? m : ""; } catch (Throwable ignored) { return ""; }
    }

    private static void setErr(Map out, String code, String message) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", message != null && message.length() > 0 ? message : code);
    }
}
