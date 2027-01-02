import java.io.ByteArrayOutputStream;
import java.io.File;
import java.lang.management.ManagementFactory;
import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.lang.ref.WeakReference;
import java.net.URI;
import java.security.ProtectionDomain;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Collection;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.LinkedList;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.zip.GZIPOutputStream;
import javax.management.MBeanInfo;
import javax.management.MBeanOperationInfo;
import javax.management.MBeanServer;
import javax.management.ObjectName;

/**
 * Java Runtime Inspector objects layer plugin (java.inspector.objects)
 * for Java 5+ (bytecode 49.0).
 *
 * Actions: roots, search, inspect.
 * Strictly avoids invoking target application getters, toString, equals,
 * hashCode, or business methods; uses IdentityHashMap for cycle guards and
 * never caches object references across requests. Single top-level class.
 */
public final class JavaInspectorObjectsPlugin {

    private static final int MAX_JSON_CHARS = 700000;
    private static final int MAX_OBJECT_HANDLES = 256;
    private static final long OBJECT_HANDLE_TTL_MS = 10L * 60L * 1000L;
    private static final String HANDLE_HEX = "0123456789abcdef";
    private static final String DIAGNOSTIC_COMMAND_MBEAN = "com.sun.management:type=DiagnosticCommand";
    private static final SecureRandom HANDLE_RANDOM = new SecureRandom();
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
    private volatile Object hostBridge;
    private final Map localObjectHandles = new LinkedHashMap(64, 0.75f, true);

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
        if ("close".equals(action)) {
            synchronized (localObjectHandles) {
                localObjectHandles.clear();
            }
            this.hostBridge = null;
            return true;
        }
        if (!"exec".equals(action)) return false;
        if (ctx.length < 3 || !(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        runExec((Map) ctx[1], (Map) ctx[2]);
        return true;
    }

    private void runExec(Map args, Map out) {
        String action = argStr(args, "action", "roots").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "roots";
        try {
            if ("roots".equals(action)) {
                handleRoots(out);
            } else if ("search".equals(action)) {
                handleSearch(args, out);
            } else if ("inspect".equals(action)) {
                handleInspect(args, out);
            } else {
                setErr(out, "invalid_action", "unsupported objects action: " + action);
            }
        } catch (Throwable t) {
            setErr(out, "objects_error", t.getClass().getName() + ": " + safeMsg(t));
        }
    }

    private static void handleRoots(Map out) {
        List servletContexts = new ArrayList();
        List springContexts = new ArrayList();
        IdentityHashMap seenServlet = new IdentityHashMap();
        IdentityHashMap seenSpring = new IdentityHashMap();
        IdentityHashMap seenLoaders = new IdentityHashMap();
        Map loaderSources = new IdentityHashMap();

        discoverContexts(servletContexts, springContexts, seenServlet, seenSpring);
        List threads = collectAllThreads();

        try {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            addLoader(sys, "system", seenLoaders, loaderSources);
        } catch (Throwable ignored) {}
        try {
            Method m = ClassLoader.class.getMethod("getPlatformClassLoader", new Class[0]);
            Object pl = m.invoke(null, new Object[0]);
            if (pl instanceof ClassLoader) addLoader((ClassLoader) pl, "platform", seenLoaders, loaderSources);
        } catch (Throwable ignored) {}
        for (int i = 0; i < threads.size(); i++) {
            Thread t = (Thread) threads.get(i);
            ClassLoader tccl = safeTccl(t);
            if (tccl != null) addLoader(tccl, "thread_tccl", seenLoaders, loaderSources);
        }
        for (int i = 0; i < servletContexts.size(); i++) {
            Object[] entry = (Object[]) servletContexts.get(i);
            ClassLoader cl = safeClassLoader(entry[0]);
            if (cl != null) addLoader(cl, "servlet_context", seenLoaders, loaderSources);
        }
        for (int i = 0; i < springContexts.size(); i++) {
            Object[] entry = (Object[]) springContexts.get(i);
            ClassLoader cl = safeClassLoader(entry[0]);
            if (cl != null) addLoader(cl, "spring_context", seenLoaders, loaderSources);
        }

        StringBuffer json = new StringBuffer(4096);
        json.append("{\"servlet_contexts\":[");
        for (int i = 0; i < servletContexts.size(); i++) {
            Object[] entry = (Object[]) servletContexts.get(i);
            if (i > 0) json.append(',');
            Object sc = entry[0];
            String ctxPath = (String) entry[1];
            String display = (String) entry[2];
            json.append("{\"context_path\":"); appendJsonStr(json, ctxPath);
            json.append(",\"display_name\":"); appendJsonStr(json, display);
            json.append(",\"class_name\":"); appendJsonStr(json, sc.getClass().getName());
            json.append(",\"loader_id\":"); appendJsonStr(json, loaderId(safeClassLoader(sc)));
            json.append('}');
        }
        json.append("],\"spring_contexts\":[");
        for (int i = 0; i < springContexts.size(); i++) {
            Object[] entry = (Object[]) springContexts.get(i);
            if (i > 0) json.append(',');
            Object ac = entry[0];
            String ctxPath = (String) entry[1];
            String id = (String) entry[2];
            String display = (String) entry[3];
            json.append("{\"id\":"); appendJsonStr(json, id);
            json.append(",\"context_path\":"); appendJsonStr(json, ctxPath);
            json.append(",\"display_name\":"); appendJsonStr(json, display);
            json.append(",\"class_name\":"); appendJsonStr(json, ac.getClass().getName());
            json.append(",\"parent_class\":"); appendJsonStr(json, ac.getClass().getSuperclass() != null ? ac.getClass().getSuperclass().getName() : "");
            json.append(",\"loader_id\":"); appendJsonStr(json, loaderId(safeClassLoader(ac)));
            json.append('}');
        }
        json.append("],\"threads\":[");
        int tLim = Math.min(threads.size(), 200);
        for (int i = 0; i < tLim; i++) {
            Thread t = (Thread) threads.get(i);
            if (i > 0) json.append(',');
            json.append("{\"id\":").append(t.getId());
            json.append(",\"name\":"); appendJsonStr(json, safeThreadName(t));
            json.append(",\"state\":"); appendJsonStr(json, safeThreadState(t));
            json.append(",\"group\":"); appendJsonStr(json, safeGroupName(t));
            json.append(",\"tccl_loader_id\":"); appendJsonStr(json, loaderId(safeTccl(t)));
            json.append('}');
        }
        json.append("],\"classloaders\":[");
        List clList = new ArrayList(seenLoaders.keySet());
        int clLim = Math.min(clList.size(), 200);
        for (int i = 0; i < clLim; i++) {
            ClassLoader cl = (ClassLoader) clList.get(i);
            if (i > 0) json.append(',');
            ClassLoader p = safeParent(cl);
            json.append("{\"loader_id\":"); appendJsonStr(json, loaderId(cl));
            json.append(",\"class_name\":"); appendJsonStr(json, cl.getClass().getName());
            json.append(",\"parent_id\":"); appendJsonStr(json, loaderId(p));
            json.append(",\"sources\":[");
            Set srcs = (Set) loaderSources.get(cl);
            if (srcs != null) {
                Iterator it = srcs.iterator();
                boolean first = true;
                while (it.hasNext()) {
                    if (!first) json.append(',');
                    first = false;
                    appendJsonStr(json, String.valueOf(it.next()));
                }
            }
            json.append("]}");
        }
        json.append("]}");
        writeGzipJson(out, json.toString(), false, "");
    }

    private void handleSearch(Map args, Map out) {
        long startMs = System.currentTimeMillis();
        String rootKind = argStr(args, "root_kind", "").trim().toLowerCase(Locale.ENGLISH);
        if (rootKind.length() == 0) {
            setErr(out, "invalid_argument", "root_kind is required (servlet_context|spring_context|thread|thread_tccl|classloader)");
            return;
        }
        Object root = resolveRoot(rootKind, args, out);
        if (root == null) return;

        String classFilter = argStr(args, "class_filter", "").trim();
        String matchMode = argStr(args, "match", "glob").trim().toLowerCase(Locale.ENGLISH);
        boolean includeSubtypes = boolArg(args, "include_subtypes", false);
        String fieldFilter = argStr(args, "field_filter", "").trim().toLowerCase(Locale.ENGLISH);
        String valueFilter = argStr(args, "value_filter", "");
        String valueMatch = argStr(args, "value_match", "contains").trim().toLowerCase(Locale.ENGLISH);
        boolean includeMeta = boolArg(args, "include_meta_objects", false);

        int maxDepth = clamp(argInt(args, "max_depth", 8), 1, 32);
        int maxNodes = clamp(argInt(args, "max_nodes", 20000), 1, 200000);
        int maxResults = clamp(argInt(args, "max_results", 100), 1, 500);
        int maxArrayLen = clamp(argInt(args, "max_array_length", 128), 1, 1024);
        int maxStrLen = clamp(argInt(args, "max_string_length", 512), 16, 4096);
        int timeoutMs = clamp(argInt(args, "timeout_ms", 3000), 200, 10000);
        long deadline = startMs + timeoutMs;

        IdentityHashMap visited = new IdentityHashMap();
        LinkedList queue = new LinkedList();
        List results = new ArrayList();
        int visitedNodes = 0;
        int inaccessibleCount = 0;
        boolean truncated = false;
        String truncatedReason = "";

        // Queue entry: Object[] { obj, Integer depth, List pathSegments, String fieldName }
        visited.put(root, Boolean.TRUE);
        queue.add(new Object[] { root, Integer.valueOf(0), new ArrayList(), "" });

        int approxJsonLen = 0;
        while (!queue.isEmpty()) {
            if (System.currentTimeMillis() > deadline) {
                truncated = true;
                truncatedReason = "timeout";
                break;
            }
            if (visitedNodes >= maxNodes) {
                truncated = true;
                truncatedReason = "max_nodes";
                break;
            }
            if (results.size() >= maxResults) {
                truncated = true;
                truncatedReason = "max_results";
                break;
            }
            if (approxJsonLen > MAX_JSON_CHARS) {
                truncated = true;
                truncatedReason = "output_budget";
                break;
            }

            Object[] item = (Object[]) queue.removeFirst();
            Object cur = item[0];
            int depth = ((Integer) item[1]).intValue();
            List path = (List) item[2];
            String fieldName = (String) item[3];
            visitedNodes++;

            Class cls = cur.getClass();
            boolean isScalar = isScalarObject(cur);
            String scalarVal = "";
            boolean valTrunc = false;
            if (isScalar) {
                String raw = scalarToString(cur);
                if (raw.length() > maxStrLen) {
                    scalarVal = raw.substring(0, maxStrLen);
                    valTrunc = true;
                } else {
                    scalarVal = raw;
                }
            }

            List nodeInaccessible = new ArrayList();
            boolean matches = matchesNode(cur, cls, fieldName, isScalar, scalarVal,
                    classFilter, matchMode, includeSubtypes, fieldFilter, valueFilter, valueMatch);
            if (matches) {
                String pathDisp = formatPathDisplay(path);
                String refPreview = isScalar ? "" : refPreview(cur);
                String hitLoaderId = loaderId(cls.getClassLoader());
                String identityHex = "";
                String objectHandle = "";
                long handleExpiresAtMs = 0L;
                if (!isScalar) {
                    identityHex = Integer.toHexString(System.identityHashCode(cur));
                    Object[] handleMeta = registerObjectHandle(cur, hitLoaderId, cls.getName());
                    if (handleMeta != null && handleMeta.length > 0 && handleMeta[0] != null) {
                        objectHandle = String.valueOf(handleMeta[0]);
                        if (handleMeta.length > 1 && handleMeta[1] instanceof Number) {
                            handleExpiresAtMs = ((Number) handleMeta[1]).longValue();
                        }
                    }
                }
                results.add(new Object[] {
                        cls.getName(),
                        hitLoaderId,
                        fieldName,
                        pathDisp,
                        path,
                        Boolean.valueOf(isScalar),
                        scalarVal,
                        refPreview,
                        Boolean.valueOf(valTrunc),
                        nodeInaccessible,
                        identityHex,
                        objectHandle,
                        objectHandle.length() > 0 ? new Long(handleExpiresAtMs) : null
                });
                approxJsonLen += 240 + pathDisp.length() + scalarVal.length() + identityHex.length() + objectHandle.length();
                if (results.size() >= maxResults) {
                    truncated = true;
                    truncatedReason = "max_results";
                    break;
                }
            }

            if (depth >= maxDepth || isScalar) continue;
            if (!includeMeta && isMetaObject(cur) && !(depth == 0 && "classloader".equals(rootKind) && cur instanceof ClassLoader)) {
                continue;
            }

            // Expand arrays
            if (cls.isArray()) {
                int len = Array.getLength(cur);
                int lim = Math.min(len, maxArrayLen);
                for (int i = 0; i < lim; i++) {
                    Object elem = null;
                    try { elem = Array.get(cur, i); } catch (Throwable ignored) {}
                    if (elem == null || visited.containsKey(elem)) continue;
                    visited.put(elem, Boolean.TRUE);
                    List nextPath = copyPath(path);
                    nextPath.add(new Object[] { "array_index", Integer.valueOf(i) });
                    queue.add(new Object[] { elem, Integer.valueOf(depth + 1), nextPath, "[" + i + "]" });
                }
                continue;
            }

            // Expand standard JDK Collection only (never call iterator() on application subclasses or ORM proxies)
            if (isSafeStdCollection(cur)) {
                try {
                    Iterator it = ((Collection) cur).iterator();
                    int idx = 0;
                    while (it.hasNext() && idx < maxArrayLen) {
                        Object elem = it.next();
                        if (elem != null && !visited.containsKey(elem)) {
                            visited.put(elem, Boolean.TRUE);
                            List nextPath = copyPath(path);
                            nextPath.add(new Object[] { "collection_index", Integer.valueOf(idx) });
                            queue.add(new Object[] { elem, Integer.valueOf(depth + 1), nextPath, "[" + idx + "]" });
                        }
                        idx++;
                    }
                } catch (Throwable ignored) {}
                continue;
            }

            // Expand standard JDK Map only (never call entrySet()/toString()/hashCode() on application subclasses)
            if (isSafeStdMap(cur)) {
                try {
                    Iterator it = ((Map) cur).entrySet().iterator();
                    int idx = 0;
                    while (it.hasNext() && idx < maxArrayLen) {
                        Object entryObj = it.next();
                        if (!(entryObj instanceof Map.Entry)) {
                            idx++;
                            continue;
                        }
                        Map.Entry me = (Map.Entry) entryObj;
                        Object k = me.getKey();
                        Object v = me.getValue();
                        String keyType = scalarKeyType(k);
                        if (keyType != null) {
                            String kv = scalarToString(k);
                            if (v != null && !visited.containsKey(v)) {
                                visited.put(v, Boolean.TRUE);
                                List nextPath = copyPath(path);
                                nextPath.add(new Object[] { "map_key", keyType, kv });
                                queue.add(new Object[] { v, Integer.valueOf(depth + 1), nextPath, kv });
                            }
                        } else {
                            if (k != null && !visited.containsKey(k)) {
                                visited.put(k, Boolean.TRUE);
                                List keyPath = copyPath(path);
                                keyPath.add(new Object[] { "map_entry", Integer.valueOf(idx), "key" });
                                queue.add(new Object[] { k, Integer.valueOf(depth + 1), keyPath, "entry[" + idx + "].key" });
                            }
                            if (v != null && !visited.containsKey(v)) {
                                visited.put(v, Boolean.TRUE);
                                List valPath = copyPath(path);
                                valPath.add(new Object[] { "map_entry", Integer.valueOf(idx), "value" });
                                queue.add(new Object[] { v, Integer.valueOf(depth + 1), valPath, "entry[" + idx + "].value" });
                            }
                        }
                        idx++;
                    }
                } catch (Throwable ignored) {}
                continue;
            }

            // Expand instance fields up superclass chain (skip static fields!)
            Class scan = cls;
            for (int sup = 0; scan != null && scan != Object.class && sup < 16; sup++) {
                Field[] fields = null;
                try { fields = scan.getDeclaredFields(); } catch (Throwable ignored) { break; }
                for (int i = 0; i < fields.length; i++) {
                    Field f = fields[i];
                    if (Modifier.isStatic(f.getModifiers())) continue;
                    String fn = f.getName();
                    try {
                        f.setAccessible(true);
                    } catch (Throwable t) {
                        inaccessibleCount++;
                        if (nodeInaccessible.size() < 32) nodeInaccessible.add(fn);
                        continue;
                    }
                    Object val = null;
                    try {
                        val = f.get(cur);
                    } catch (Throwable t) {
                        inaccessibleCount++;
                        if (nodeInaccessible.size() < 32) nodeInaccessible.add(fn);
                        continue;
                    }
                    if (val == null || visited.containsKey(val)) continue;
                    visited.put(val, Boolean.TRUE);
                    List nextPath = copyPath(path);
                    nextPath.add(new Object[] { "field", fn });
                    queue.add(new Object[] { val, Integer.valueOf(depth + 1), nextPath, fn });
                }
                scan = scan.getSuperclass();
            }
        }

        // Release references before encoding response
        queue.clear();
        visited.clear();

        long elapsedMs = System.currentTimeMillis() - startMs;
        StringBuffer resultsBuf = new StringBuffer(4096);
        resultsBuf.append('[');
        int serializedCount = 0;
        for (int i = 0; i < results.size(); i++) {
            if (resultsBuf.length() > MAX_JSON_CHARS) {
                truncated = true;
                truncatedReason = "output_budget";
                break;
            }
            Object[] r = (Object[]) results.get(i);
            if (serializedCount > 0) resultsBuf.append(',');
            serializedCount++;
            resultsBuf.append('{');
            resultsBuf.append("\"class_name\":"); appendJsonStr(resultsBuf, (String) r[0]);
            resultsBuf.append(",\"loader_id\":"); appendJsonStr(resultsBuf, (String) r[1]);
            resultsBuf.append(",\"field_name\":"); appendJsonStr(resultsBuf, (String) r[2]);
            resultsBuf.append(",\"path_display\":"); appendJsonStr(resultsBuf, (String) r[3]);
            resultsBuf.append(",\"path\":"); appendPathJson(resultsBuf, (List) r[4]);
            boolean isSc = ((Boolean) r[5]).booleanValue();
            resultsBuf.append(",\"is_scalar\":").append(isSc);
            resultsBuf.append(",\"value\":"); appendJsonStr(resultsBuf, (String) r[6]);
            resultsBuf.append(",\"reference_preview\":"); appendJsonStr(resultsBuf, (String) r[7]);
            resultsBuf.append(",\"value_truncated\":").append(((Boolean) r[8]).booleanValue());
            if (!isSc) {
                resultsBuf.append(",\"identity_hash_hex\":"); appendJsonStr(resultsBuf, r[10] != null ? (String) r[10] : "");
                String handleId = r[11] != null ? (String) r[11] : "";
                if (handleId.length() > 0) {
                    resultsBuf.append(",\"object_handle\":"); appendJsonStr(resultsBuf, handleId);
                    if (r[12] instanceof Number) {
                        resultsBuf.append(",\"object_handle_expires_at_ms\":").append(((Number) r[12]).longValue());
                    }
                }
            }
            resultsBuf.append(",\"inaccessible_fields\":[");
            List hitInacc = (List) r[9];
            if (hitInacc != null) {
                for (int k = 0; k < hitInacc.size(); k++) {
                    if (k > 0) resultsBuf.append(',');
                    appendJsonStr(resultsBuf, (String) hitInacc.get(k));
                }
            }
            resultsBuf.append("]}");
        }
        resultsBuf.append(']');

        StringBuffer json = new StringBuffer(resultsBuf.length() + 512);
        json.append("{\"summary\":{");
        json.append("\"root_kind\":"); appendJsonStr(json, rootKind);
        json.append(",\"root_class\":"); appendJsonStr(json, root.getClass().getName());
        json.append(",\"root_loader_id\":"); appendJsonStr(json, loaderId(safeClassLoader(root)));
        json.append(",\"visited_nodes\":").append(visitedNodes);
        json.append(",\"matched\":").append(serializedCount);
        json.append(",\"elapsed_ms\":").append(elapsedMs);
        json.append(",\"truncated\":").append(truncated);
        json.append(",\"truncated_reason\":"); appendJsonStr(json, truncatedReason);
        json.append(",\"inaccessible_count\":").append(inaccessibleCount);
        json.append("},\"results\":").append(resultsBuf.toString()).append('}');

        writeGzipJson(out, json.toString(), truncated, truncatedReason);
    }

    private void handleInspect(Map args, Map out) {
        String rootKind = argStr(args, "root_kind", "").trim().toLowerCase(Locale.ENGLISH);
        if (rootKind.length() == 0) {
            setErr(out, "invalid_argument", "root_kind is required");
            return;
        }
        Object root = resolveRoot(rootKind, args, out);
        if (root == null) return;

        List path = parsePathArgs(args);
        int maxFields = clamp(argInt(args, "max_fields", 100), 1, 500);
        int maxArrayLen = clamp(argInt(args, "max_array_length", 32), 1, 256);
        int maxStrLen = clamp(argInt(args, "max_string_length", 512), 16, 4096);

        Object target = root;
        for (int i = 0; i < path.size(); i++) {
            Object[] seg = (Object[]) path.get(i);
            String type = (String) seg[0];
            target = stepPath(target, seg);
            if (target == null && i < path.size() - 1) {
                setErr(out, "path_not_resolvable", "path segment " + i + " (" + type + ") resolved to null");
                return;
            }
            if (target == PATH_MISSING) {
                setErr(out, "path_not_resolvable", "path segment " + i + " (" + type + ") could not be resolved");
                return;
            }
        }

        if (target == null) {
            StringBuffer nul = new StringBuffer(256);
            nul.append("{\"class_name\":\"null\",\"loader_id\":\"\",\"identity_hash_hex\":\"0\",\"is_scalar\":true,\"value\":\"null\",\"value_truncated\":false,\"fields\":[],\"elements\":[],\"inaccessible_fields\":[],\"path_display\":");
            appendJsonStr(nul, formatPathDisplay(path));
            nul.append(",\"path\":"); appendPathJson(nul, path);
            nul.append('}');
            writeGzipJson(out, nul.toString(), false, "");
            return;
        }

        Class cls = target.getClass();
        boolean isSc = isScalarObject(target);
        String scVal = "";
        boolean scTrunc = false;
        String targetLoaderId = loaderId(cls.getClassLoader());
        Object[] rootHandleMeta = null;
        if (isSc) {
            String raw = scalarToString(target);
            if (raw.length() > maxStrLen) {
                scVal = raw.substring(0, maxStrLen);
                scTrunc = true;
            } else {
                scVal = raw;
            }
        } else {
            rootHandleMeta = registerObjectHandle(target, targetLoaderId, cls.getName());
        }

        List inaccessible = new ArrayList();
        StringBuffer json = new StringBuffer(2048);
        json.append('{');
        json.append("\"class_name\":"); appendJsonStr(json, cls.getName());
        json.append(",\"loader_id\":"); appendJsonStr(json, targetLoaderId);
        json.append(",\"identity_hash_hex\":"); appendJsonStr(json, Integer.toHexString(System.identityHashCode(target)));
        if (!isSc && rootHandleMeta != null && rootHandleMeta.length > 0 && rootHandleMeta[0] != null) {
            json.append(",\"object_handle\":"); appendJsonStr(json, String.valueOf(rootHandleMeta[0]));
            if (rootHandleMeta.length > 1 && rootHandleMeta[1] instanceof Number) {
                json.append(",\"object_handle_expires_at_ms\":").append(((Number) rootHandleMeta[1]).longValue());
            }
        }
        json.append(",\"is_scalar\":").append(isSc);
        json.append(",\"value\":"); appendJsonStr(json, scVal);
        json.append(",\"value_truncated\":").append(scTrunc);
        json.append(",\"path_display\":"); appendJsonStr(json, formatPathDisplay(path));
        json.append(",\"path\":"); appendPathJson(json, path);

        // Elements for array / Collection / Map
        json.append(",\"elements\":[");
        boolean firstElem = true;
        if (cls.isArray()) {
            int len = Array.getLength(target);
            int lim = Math.min(len, maxArrayLen);
            for (int i = 0; i < lim; i++) {
                Object elem = null;
                try { elem = Array.get(target, i); } catch (Throwable ignored) {}
                if (!firstElem) json.append(',');
                firstElem = false;
                List seg = new ArrayList(1);
                seg.add(new Object[] { "array_index", Integer.valueOf(i) });
                appendMemberJson(json, "[" + i + "]", elem, maxStrLen, seg);
            }
        } else if (isSafeStdCollection(target)) {
            try {
                Iterator it = ((Collection) target).iterator();
                int idx = 0;
                while (it.hasNext() && idx < maxArrayLen) {
                    Object elem = it.next();
                    if (!firstElem) json.append(',');
                    firstElem = false;
                    List seg = new ArrayList(1);
                    seg.add(new Object[] { "collection_index", Integer.valueOf(idx) });
                    appendMemberJson(json, "[" + idx + "]", elem, maxStrLen, seg);
                    idx++;
                }
            } catch (Throwable ignored) {}
        } else if (isSafeStdMap(target)) {
            try {
                Iterator it = ((Map) target).entrySet().iterator();
                int idx = 0;
                while (it.hasNext() && idx < maxArrayLen) {
                    Object entryObj = it.next();
                    if (!(entryObj instanceof Map.Entry)) {
                        idx++;
                        continue;
                    }
                    Map.Entry me = (Map.Entry) entryObj;
                    Object k = me.getKey();
                    Object v = me.getValue();
                    String kt = scalarKeyType(k);
                    if (!firstElem) json.append(',');
                    firstElem = false;
                    if (kt != null) {
                        String kv = scalarToString(k);
                        List seg = new ArrayList(1);
                        seg.add(new Object[] { "map_key", kt, kv });
                        appendMemberJson(json, kv, v, maxStrLen, seg);
                    } else {
                        List seg = new ArrayList(1);
                        seg.add(new Object[] { "map_entry", Integer.valueOf(idx), "value" });
                        appendMemberJson(json, "entry[" + idx + "](" + (k != null ? refPreview(k) : "null") + ")", v, maxStrLen, seg);
                    }
                    idx++;
                }
            } catch (Throwable ignored) {}
        }
        json.append(']');

        // Declared fields
        json.append(",\"fields\":[");
        int fieldCount = 0;
        if (!cls.isArray()) {
            Class scan = cls;
            for (int sup = 0; scan != null && scan != Object.class && sup < 16 && fieldCount < maxFields; sup++) {
                Field[] fields = null;
                try { fields = scan.getDeclaredFields(); } catch (Throwable ignored) { break; }
                for (int i = 0; i < fields.length && fieldCount < maxFields; i++) {
                    Field f = fields[i];
                    if (Modifier.isStatic(f.getModifiers())) continue;
                    String fn = f.getName();
                    boolean accessible = true;
                    String errNote = "";
                    Object val = null;
                    try {
                        f.setAccessible(true);
                        val = f.get(target);
                    } catch (Throwable t) {
                        accessible = false;
                        errNote = "inaccessible:" + t.getClass().getSimpleName();
                        inaccessible.add(fn);
                    }
                    if (fieldCount > 0) json.append(',');
                    fieldCount++;
                    json.append('{');
                    json.append("\"name\":"); appendJsonStr(json, fn);
                    json.append(",\"declared_class\":"); appendJsonStr(json, scan.getName());
                    json.append(",\"type\":"); appendJsonStr(json, f.getType().getName());
                    if (!accessible) {
                        json.append(",\"inaccessible\":true");
                        json.append(",\"error\":"); appendJsonStr(json, errNote);
                        json.append(",\"is_scalar\":false,\"value\":\"\",\"reference_preview\":\"\",\"value_truncated\":false");
                    } else if (val == null) {
                        json.append(",\"inaccessible\":false,\"is_scalar\":true,\"value\":\"null\",\"reference_preview\":\"\",\"value_truncated\":false");
                    } else {
                        boolean vSc = isScalarObject(val);
                        String vv = "";
                        boolean vt = false;
                        if (vSc) {
                            String raw = scalarToString(val);
                            if (raw.length() > maxStrLen) {
                                vv = raw.substring(0, maxStrLen);
                                vt = true;
                            } else {
                                vv = raw;
                            }
                        }
                        json.append(",\"inaccessible\":false");
                        json.append(",\"value_class\":"); appendJsonStr(json, val.getClass().getName());
                        json.append(",\"is_scalar\":").append(vSc);
                        json.append(",\"value\":"); appendJsonStr(json, vv);
                        json.append(",\"reference_preview\":"); appendJsonStr(json, vSc ? "" : refPreview(val));
                        json.append(",\"value_truncated\":").append(vt);
                    }
                    json.append(",\"segment\":"); appendSegmentJson(json, new Object[] { "field", fn });
                    json.append('}');
                }
                scan = scan.getSuperclass();
            }
        }
        json.append("],\"inaccessible_fields\":[");
        for (int i = 0; i < inaccessible.size(); i++) {
            if (i > 0) json.append(',');
            appendJsonStr(json, (String) inaccessible.get(i));
        }
        json.append("]}");

        writeGzipJson(out, json.toString(), false, "");
    }

    private static final Object PATH_MISSING = new Object();

    private static Object stepPath(Object cur, Object[] seg) {
        if (cur == null) return PATH_MISSING;
        String type = (String) seg[0];
        if ("field".equals(type)) {
            String name = (String) seg[1];
            Class cls = cur.getClass();
            for (int sup = 0; cls != null && sup < 16; sup++) {
                try {
                    Field f = cls.getDeclaredField(name);
                    f.setAccessible(true);
                    return f.get(cur);
                } catch (NoSuchFieldException ignored) {
                    cls = cls.getSuperclass();
                } catch (Throwable ignored) {
                    return PATH_MISSING;
                }
            }
            return PATH_MISSING;
        }
        if ("array_index".equals(type)) {
            int idx = ((Integer) seg[1]).intValue();
            if (!cur.getClass().isArray()) return PATH_MISSING;
            if (idx < 0 || idx >= Array.getLength(cur)) return PATH_MISSING;
            return Array.get(cur, idx);
        }
        if ("collection_index".equals(type)) {
            int want = ((Integer) seg[1]).intValue();
            if (!isSafeStdCollection(cur) || want < 0) return PATH_MISSING;
            Iterator it = ((Collection) cur).iterator();
            int idx = 0;
            while (it.hasNext()) {
                Object elem = it.next();
                if (idx == want) return elem;
                idx++;
            }
            return PATH_MISSING;
        }
        if ("map_key".equals(type)) {
            if (!isSafeStdMap(cur)) return PATH_MISSING;
            String wantType = (String) seg[1];
            String wantVal = (String) seg[2];
            Iterator it = ((Map) cur).entrySet().iterator();
            while (it.hasNext()) {
                Object entryObj = it.next();
                if (!(entryObj instanceof Map.Entry)) continue;
                Map.Entry me = (Map.Entry) entryObj;
                Object k = me.getKey();
                String kt = scalarKeyType(k);
                if (kt != null && kt.equals(wantType) && wantVal.equals(scalarToString(k))) {
                    return me.getValue();
                }
            }
            return PATH_MISSING;
        }
        if ("map_entry".equals(type)) {
            if (!isSafeStdMap(cur)) return PATH_MISSING;
            int want = ((Integer) seg[1]).intValue();
            String side = (String) seg[2];
            if (want < 0) return PATH_MISSING;
            Iterator it = ((Map) cur).entrySet().iterator();
            int idx = 0;
            while (it.hasNext()) {
                Object entryObj = it.next();
                if (!(entryObj instanceof Map.Entry)) {
                    idx++;
                    continue;
                }
                if (idx == want) {
                    Map.Entry me = (Map.Entry) entryObj;
                    return "key".equals(side) ? me.getKey() : me.getValue();
                }
                idx++;
            }
            return PATH_MISSING;
        }
        return PATH_MISSING;
    }

    private static Object resolveRoot(String rootKind, Map args, Map out) {
        if ("servlet_context".equals(rootKind) || "spring_context".equals(rootKind)) {
            String ctxPath = argStr(args, "context_path", "").trim();
            List servletCtx = new ArrayList();
            List springCtx = new ArrayList();
            discoverContexts(servletCtx, springCtx, new IdentityHashMap(), new IdentityHashMap());
            List targetList = "servlet_context".equals(rootKind) ? servletCtx : springCtx;
            if (targetList.size() == 0) {
                setErr(out, "root_not_found", "no " + rootKind + " instances discovered");
                return null;
            }
            if (ctxPath.length() == 0) {
                return ((Object[]) targetList.get(0))[0];
            }
            for (int i = 0; i < targetList.size(); i++) {
                Object[] entry = (Object[]) targetList.get(i);
                String cp = (String) entry[1];
                if (ctxPath.equals(cp) || ("/".equals(ctxPath) && "".equals(cp))) {
                    return entry[0];
                }
            }
            setErr(out, "root_not_found", rootKind + " not found for context_path=" + ctxPath);
            return null;
        }
        if ("thread".equals(rootKind) || "thread_tccl".equals(rootKind)) {
            String idRaw = argStr(args, "thread_id", "").trim();
            String nameRaw = argStr(args, "thread_name", "").trim();
            if (idRaw.length() == 0 && nameRaw.length() == 0) {
                setErr(out, "invalid_argument", "thread_id or thread_name is required for root_kind=" + rootKind);
                return null;
            }
            List all = collectAllThreads();
            Thread found = null;
            if (idRaw.length() > 0) {
                long wantId;
                try { wantId = Long.parseLong(idRaw); } catch (Throwable t) {
                    setErr(out, "invalid_argument", "invalid thread_id: " + idRaw);
                    return null;
                }
                for (int i = 0; i < all.size(); i++) {
                    Thread t = (Thread) all.get(i);
                    if (t.getId() == wantId) { found = t; break; }
                }
            } else {
                for (int i = 0; i < all.size(); i++) {
                    Thread t = (Thread) all.get(i);
                    if (nameRaw.equals(safeThreadName(t))) { found = t; break; }
                }
            }
            if (found == null) {
                setErr(out, "thread_not_found", "thread not found");
                return null;
            }
            if ("thread_tccl".equals(rootKind)) {
                ClassLoader tccl = safeTccl(found);
                if (tccl == null) {
                    setErr(out, "root_not_found", "thread TCCL is bootstrap (null)");
                    return null;
                }
                return tccl;
            }
            return found;
        }
        if ("classloader".equals(rootKind)) {
            String wantId = argStr(args, "loader_id", "").trim();
            if (wantId.length() == 0) {
                setErr(out, "invalid_argument", "loader_id is required for root_kind=classloader");
                return null;
            }
            List matched = findLoadersById(wantId);
            if (matched.size() == 0) {
                setErr(out, "loader_not_found", "classloader not found: " + wantId);
                return null;
            }
            if (matched.size() > 1) {
                setErr(out, "ambiguous_loader", "multiple distinct classloaders match id: " + wantId);
                return null;
            }
            return matched.get(0);
        }
        setErr(out, "invalid_argument", "unsupported root_kind: " + rootKind);
        return null;
    }

    private static List findLoadersById(String wantId) {
        IdentityHashMap all = new IdentityHashMap();
        try {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            if (sys != null) addChain(sys, all);
        } catch (Throwable ignored) {}
        try {
            Method m = ClassLoader.class.getMethod("getPlatformClassLoader", new Class[0]);
            Object pl = m.invoke(null, new Object[0]);
            if (pl instanceof ClassLoader) addChain((ClassLoader) pl, all);
        } catch (Throwable ignored) {}
        ClassLoader own = JavaInspectorObjectsPlugin.class.getClassLoader();
        if (own != null) addChain(own, all);
        List threads = collectAllThreads();
        for (int i = 0; i < threads.size(); i++) {
            ClassLoader tccl = safeTccl((Thread) threads.get(i));
            if (tccl != null) addChain(tccl, all);
        }
        List scList = new ArrayList();
        List spList = new ArrayList();
        discoverContexts(scList, spList, new IdentityHashMap(), new IdentityHashMap());
        for (int i = 0; i < scList.size(); i++) {
            ClassLoader cl = safeClassLoader(((Object[]) scList.get(i))[0]);
            if (cl != null) addChain(cl, all);
        }
        for (int i = 0; i < spList.size(); i++) {
            ClassLoader cl = safeClassLoader(((Object[]) spList.get(i))[0]);
            if (cl != null) addChain(cl, all);
        }
        List matched = new ArrayList();
        Iterator it = all.keySet().iterator();
        while (it.hasNext()) {
            ClassLoader cl = (ClassLoader) it.next();
            if (wantId.equals(loaderId(cl))) matched.add(cl);
        }
        return matched;
    }

    private static void addChain(ClassLoader cl, IdentityHashMap all) {
        ClassLoader cur = cl;
        for (int i = 0; cur != null && i < 64; i++) {
            if (all.containsKey(cur)) break;
            all.put(cur, Boolean.TRUE);
            cur = safeParent(cur);
        }
    }

    private static void discoverContexts(List servletContexts, List springContexts,
            IdentityHashMap seenServlet, IdentityHashMap seenSpring) {
        List threads = collectAllThreads();
        for (int i = 0; i < threads.size(); i++) {
            ClassLoader tccl = safeTccl((Thread) threads.get(i));
            if (tccl == null) continue;
            try {
                Object resources = getFieldByName(tccl, "resources");
                if (resources != null) {
                    Object context = getFieldByName(resources, "context");
                    if (context != null) {
                        Object sc = invokeNoArg(context, "getServletContext");
                        if (sc != null) {
                            registerServletContext(sc, servletContexts, springContexts, seenServlet, seenSpring);
                        }
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Object sc = getFieldByName(tccl, "servletContext");
                if (sc != null) registerServletContext(sc, servletContexts, springContexts, seenServlet, seenSpring);
            } catch (Throwable ignored) {}
            try {
                Object jettyCtx = getFieldByName(tccl, "_context");
                if (jettyCtx != null) {
                    Object sc = invokeNoArg(jettyCtx, "getServletContext");
                    if (sc != null) registerServletContext(sc, servletContexts, springContexts, seenServlet, seenSpring);
                }
            } catch (Throwable ignored) {}
            try {
                Object deployment = getFieldByName(tccl, "deployment");
                if (deployment != null) {
                    Object sc = invokeNoArg(deployment, "getServletContext");
                    if (sc != null) registerServletContext(sc, servletContexts, springContexts, seenServlet, seenSpring);
                }
            } catch (Throwable ignored) {}
            try {
                Class clCls = findLoadedClassSafe(tccl, "org.springframework.web.context.ContextLoader");
                if (clCls != null && checkClassInitializedState(clCls) == 1) {
                    Object curCtx = getStaticField(clCls, "currentContext");
                    if (curCtx != null) registerSpringContext(curCtx, "", springContexts, seenSpring);
                    Object perThread = getStaticField(clCls, "currentContextPerThread");
                    if (perThread instanceof Map) {
                        Iterator pit = ((Map) perThread).values().iterator();
                        while (pit.hasNext()) {
                            Object ac = pit.next();
                            if (ac != null) registerSpringContext(ac, "", springContexts, seenSpring);
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }
        // JMX Tomcat WebModule MBeans
        try {
            javax.management.MBeanServer server = java.lang.management.ManagementFactory.getPlatformMBeanServer();
            Set names = server.queryNames(new javax.management.ObjectName("*:j2eeType=WebModule,*"), null);
            Iterator nit = names.iterator();
            while (nit.hasNext()) {
                javax.management.ObjectName on = (javax.management.ObjectName) nit.next();
                try {
                    Object managed = server.getAttribute(on, "managedResource");
                    if (managed != null) {
                        Object sc = invokeNoArg(managed, "getServletContext");
                        if (sc != null) registerServletContext(sc, servletContexts, springContexts, seenServlet, seenSpring);
                    }
                } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}
        // Spring Boot shutdown hook contexts (when accessible)
        try {
            Class ash = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
            Object hooks = getStaticField(ash, "hooks");
            if (hooks instanceof Map) {
                Iterator it = ((Map) hooks).keySet().iterator();
                while (it.hasNext()) {
                    Object hook = it.next();
                    if (hook == null) continue;
                    if (hook.getClass().getName().indexOf("SpringApplicationShutdownHook") >= 0) {
                        Object ctxs = getFieldByName(hook, "contexts");
                        if (ctxs instanceof Collection) {
                            Iterator cit = ((Collection) ctxs).iterator();
                            while (cit.hasNext()) {
                                Object ac = cit.next();
                                if (ac != null) registerSpringContext(ac, "", springContexts, seenSpring);
                            }
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void registerServletContext(Object sc, List servletContexts, List springContexts,
            IdentityHashMap seenServlet, IdentityHashMap seenSpring) {
        if (sc == null || seenServlet.containsKey(sc)) return;
        seenServlet.put(sc, Boolean.TRUE);
        String ctxPath = safeStr(invokeNoArg(sc, "getContextPath"));
        if (ctxPath.length() == 0) ctxPath = "/";
        String display = safeStr(invokeNoArg(sc, "getServletContextName"));
        servletContexts.add(new Object[] { sc, ctxPath, display });

        // Inspect ServletContext attributes for Spring WebApplicationContext without triggering class init
        try {
            Object namesObj = invokeNoArg(sc, "getAttributeNames");
            if (namesObj instanceof java.util.Enumeration) {
                java.util.Enumeration en = (java.util.Enumeration) namesObj;
                Method getAttr = sc.getClass().getMethod("getAttribute", new Class[] { String.class });
                while (en.hasMoreElements()) {
                    Object k = en.nextElement();
                    if (!(k instanceof String)) continue;
                    Object val = null;
                    try { val = getAttr.invoke(sc, new Object[] { k }); } catch (Throwable ignored) {}
                    if (val != null && isAssignableByName(val.getClass(), "org.springframework.context.ApplicationContext")) {
                        registerSpringContext(val, ctxPath, springContexts, seenSpring);
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void registerSpringContext(Object ac, String ctxPath, List springContexts, IdentityHashMap seenSpring) {
        if (ac == null || seenSpring.containsKey(ac)) return;
        seenSpring.put(ac, Boolean.TRUE);
        String id = safeStr(invokeNoArg(ac, "getId"));
        String display = safeStr(invokeNoArg(ac, "getDisplayName"));
        springContexts.add(new Object[] { ac, ctxPath, id, display });
    }

    private static boolean isAssignableByName(Class cls, String targetName) {
        Set seen = new HashSet();
        LinkedList stack = new LinkedList();
        stack.add(cls);
        while (!stack.isEmpty()) {
            Class c = (Class) stack.removeFirst();
            if (c == null || !seen.add(c)) continue;
            if (targetName.equals(c.getName())) return true;
            if (c.getSuperclass() != null) stack.add(c.getSuperclass());
            Class[] ifaces = c.getInterfaces();
            for (int i = 0; i < ifaces.length; i++) stack.add(ifaces[i]);
        }
        return false;
    }

    private static boolean matchesNode(Object cur, Class cls, String fieldName, boolean isScalar, String scalarVal,
            String classFilter, String matchMode, boolean includeSubtypes,
            String fieldFilter, String valueFilter, String valueMatch) {
        if (classFilter.length() == 0 && fieldFilter.length() == 0 && valueFilter.length() == 0) {
            return true;
        }
        if (classFilter.length() > 0) {
            boolean ok = matchText(cls.getName(), classFilter, matchMode);
            if (!ok && includeSubtypes) {
                Set seenTypes = new HashSet();
                LinkedList typeQueue = new LinkedList();
                if (cls.getSuperclass() != null) typeQueue.add(cls.getSuperclass());
                Class[] rootIfs = cls.getInterfaces();
                for (int i = 0; i < rootIfs.length; i++) typeQueue.add(rootIfs[i]);
                while (!typeQueue.isEmpty() && !ok) {
                    Class t = (Class) typeQueue.removeFirst();
                    if (t == null || !seenTypes.add(t)) continue;
                    if (matchText(t.getName(), classFilter, matchMode)) {
                        ok = true;
                        break;
                    }
                    if (t.getSuperclass() != null) typeQueue.add(t.getSuperclass());
                    Class[] ifs = t.getInterfaces();
                    for (int i = 0; i < ifs.length; i++) typeQueue.add(ifs[i]);
                }
            }
            if (!ok) return false;
        }
        if (fieldFilter.length() > 0) {
            if (fieldName.toLowerCase(Locale.ENGLISH).indexOf(fieldFilter) < 0) return false;
        }
        if (valueFilter.length() > 0) {
            if (!isScalar) return false;
            String mode = valueMatch.length() > 0 ? valueMatch : "contains";
            if ("equals".equals(mode)) {
                if (!valueFilter.equals(scalarVal)) return false;
            } else if ("prefix".equals(mode)) {
                if (!scalarVal.startsWith(valueFilter)) return false;
            } else {
                if (scalarVal.toLowerCase(Locale.ENGLISH).indexOf(valueFilter.toLowerCase(Locale.ENGLISH)) < 0) return false;
            }
        }
        return true;
    }

    private static boolean matchText(String text, String pattern, String mode) {
        if (pattern == null || pattern.length() == 0) return true;
        if (text == null) return false;
        String tLow = text.toLowerCase(Locale.ENGLISH);
        String pLow = pattern.toLowerCase(Locale.ENGLISH);
        if ("exact".equals(mode)) return tLow.equals(pLow);
        if ("prefix".equals(mode)) return tLow.startsWith(pLow);
        if ("contains".equals(mode)) return tLow.indexOf(pLow) >= 0;
        return globMatch(tLow, pLow);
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

    private static boolean isSafeStdCollection(Object obj) {
        if (!(obj instanceof Collection)) return false;
        Class cls = obj.getClass();
        return cls.getClassLoader() == null && cls.getName().startsWith("java.util.");
    }

    private static boolean isSafeStdMap(Object obj) {
        if (!(obj instanceof Map)) return false;
        Class cls = obj.getClass();
        return cls.getClassLoader() == null && cls.getName().startsWith("java.util.");
    }

    private static Class findLoadedClassSafe(ClassLoader cl, String className) {
        if (cl == null || className == null) return null;
        try {
            Method m = ClassLoader.class.getDeclaredMethod("findLoadedClass", new Class[] { String.class });
            m.setAccessible(true);
            ClassLoader cur = cl;
            for (int i = 0; cur != null && i < 16; i++) {
                Object found = m.invoke(cur, new Object[] { className });
                if (found instanceof Class) return (Class) found;
                cur = safeParent(cur);
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static boolean isMetaObject(Object obj) {
        return obj instanceof Class
                || obj instanceof ClassLoader
                || obj instanceof Method
                || obj instanceof Field
                || obj instanceof Constructor
                || obj instanceof ProtectionDomain
                || obj instanceof ThreadGroup;
    }

    private static boolean isScalarObject(Object obj) {
        return obj instanceof String
                || obj instanceof Boolean
                || obj instanceof Byte
                || obj instanceof Short
                || obj instanceof Integer
                || obj instanceof Long
                || obj instanceof Float
                || obj instanceof Double
                || obj instanceof Character
                || obj instanceof Enum
                || obj instanceof File
                || obj instanceof URI
                || obj instanceof Class;
    }

    private static String scalarKeyType(Object obj) {
        if (obj instanceof String) return "string";
        if (obj instanceof Number) return "number";
        if (obj instanceof Boolean) return "boolean";
        if (obj instanceof Enum) return "enum";
        return null;
    }

    private static String scalarToString(Object obj) {
        if (obj == null) return "null";
        if (obj instanceof String) return (String) obj;
        if (obj instanceof Boolean || obj instanceof Number || obj instanceof Character) return String.valueOf(obj);
        if (obj instanceof Enum) return ((Enum) obj).name();
        if (obj instanceof File) return ((File) obj).getPath();
        if (obj instanceof URI) return ((URI) obj).toASCIIString();
        if (obj instanceof Class) return ((Class) obj).getName();
        return "";
    }

    private static String refPreview(Object obj) {
        if (obj == null) return "null";
        return obj.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(obj));
    }

    private static List parsePathArgs(Map args) {
        List out = new ArrayList();
        int count = clamp(argInt(args, "path_count", 0), 0, 64);
        for (int i = 0; i < count; i++) {
            String pfx = "path_" + i + "_";
            String type = argStr(args, pfx + "type", "").trim().toLowerCase(Locale.ENGLISH);
            if ("field".equals(type)) {
                out.add(new Object[] { "field", argStr(args, pfx + "name", "") });
            } else if ("array_index".equals(type)) {
                out.add(new Object[] { "array_index", Integer.valueOf(argInt(args, pfx + "index", 0)) });
            } else if ("collection_index".equals(type)) {
                out.add(new Object[] { "collection_index", Integer.valueOf(argInt(args, pfx + "index", 0)) });
            } else if ("map_key".equals(type)) {
                out.add(new Object[] { "map_key", argStr(args, pfx + "key_type", "string"), argStr(args, pfx + "value", "") });
            } else if ("map_entry".equals(type)) {
                out.add(new Object[] { "map_entry", Integer.valueOf(argInt(args, pfx + "index", 0)), argStr(args, pfx + "side", "value") });
            }
        }
        return out;
    }

    private static List copyPath(List src) {
        List out = new ArrayList(src.size() + 1);
        for (int i = 0; i < src.size(); i++) out.add(src.get(i));
        return out;
    }

    private static String formatPathDisplay(List path) {
        StringBuffer sb = new StringBuffer();
        for (int i = 0; i < path.size(); i++) {
            Object[] seg = (Object[]) path.get(i);
            String type = (String) seg[0];
            if ("field".equals(type)) {
                if (sb.length() > 0) sb.append('.');
                sb.append((String) seg[1]);
            } else if ("array_index".equals(type) || "collection_index".equals(type)) {
                sb.append('[').append(seg[1]).append(']');
            } else if ("map_key".equals(type)) {
                sb.append("[\"").append((String) seg[2]).append("\"]");
            } else if ("map_entry".equals(type)) {
                sb.append("[entry#").append(seg[1]).append('.').append((String) seg[2]).append(']');
            }
        }
        return sb.length() > 0 ? sb.toString() : "<root>";
    }

    private static void appendPathJson(StringBuffer json, List path) {
        json.append('[');
        for (int i = 0; i < path.size(); i++) {
            if (i > 0) json.append(',');
            appendSegmentJson(json, (Object[]) path.get(i));
        }
        json.append(']');
    }

    private static void appendSegmentJson(StringBuffer json, Object[] seg) {
        String type = (String) seg[0];
        json.append("{\"type\":"); appendJsonStr(json, type);
        if ("field".equals(type)) {
            json.append(",\"name\":"); appendJsonStr(json, (String) seg[1]);
        } else if ("array_index".equals(type) || "collection_index".equals(type)) {
            json.append(",\"index\":").append(seg[1]);
        } else if ("map_key".equals(type)) {
            json.append(",\"key_type\":"); appendJsonStr(json, (String) seg[1]);
            json.append(",\"value\":"); appendJsonStr(json, (String) seg[2]);
        } else if ("map_entry".equals(type)) {
            json.append(",\"index\":").append(seg[1]);
            json.append(",\"side\":"); appendJsonStr(json, (String) seg[2]);
            json.append(",\"unstable\":true");
        }
        json.append('}');
    }

    private static void appendMemberJson(StringBuffer json, String label, Object val, int maxStrLen, List seg) {
        json.append("{\"label\":"); appendJsonStr(json, label);
        if (val == null) {
            json.append(",\"value_class\":\"null\",\"is_scalar\":true,\"value\":\"null\",\"reference_preview\":\"\",\"value_truncated\":false");
        } else {
            boolean isSc = isScalarObject(val);
            String vv = "";
            boolean vt = false;
            if (isSc) {
                String raw = scalarToString(val);
                if (raw.length() > maxStrLen) {
                    vv = raw.substring(0, maxStrLen);
                    vt = true;
                } else {
                    vv = raw;
                }
            }
            json.append(",\"value_class\":"); appendJsonStr(json, val.getClass().getName());
            json.append(",\"is_scalar\":").append(isSc);
            json.append(",\"value\":"); appendJsonStr(json, vv);
            json.append(",\"reference_preview\":"); appendJsonStr(json, isSc ? "" : refPreview(val));
            json.append(",\"value_truncated\":").append(vt);
        }
        json.append(",\"segment\":"); appendSegmentJson(json, (Object[]) seg.get(0));
        json.append('}');
    }

    private static void addLoader(ClassLoader cl, String src, IdentityHashMap seen, Map sources) {
        if (cl == null) return;
        seen.put(cl, Boolean.TRUE);
        Set set = (Set) sources.get(cl);
        if (set == null) {
            set = new HashSet();
            sources.put(cl, set);
        }
        set.add(src);
    }

    private static Object getFieldByName(Object obj, String fieldName) {
        Class cls = obj.getClass();
        for (int depth = 0; cls != null && depth < 8; depth++) {
            try {
                Field f = cls.getDeclaredField(fieldName);
                f.setAccessible(true);
                return f.get(obj);
            } catch (NoSuchFieldException ignored) {
                cls = cls.getSuperclass();
            } catch (Throwable ignored) {
                return null;
            }
        }
        return null;
    }

    private static Object getStaticField(Class cls, String fieldName) {
        try {
            Field f = cls.getDeclaredField(fieldName);
            f.setAccessible(true);
            return f.get(null);
        } catch (Throwable ignored) {
            return null;
        }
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
        synchronized (JavaInspectorObjectsPlugin.class) {
            if (initStateHandlesResolved) return;
            try {
                try {
                    Class sunUnsafeClass = Class.forName("sun.misc.Unsafe", false, null);
                    Field f = sunUnsafeClass.getDeclaredField("theUnsafe");
                    f.setAccessible(true);
                    Object unsafe = f.get(null);
                    if (unsafe != null) {
                        Method m = sunUnsafeClass.getMethod("shouldBeInitialized", new Class[] { Class.class });
                        Object res = m.invoke(unsafe, new Object[] { JavaInspectorObjectsPlugin.class });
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
                        Object res = m.invoke(unsafe, new Object[] { JavaInspectorObjectsPlugin.class });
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
                                    handle, new Object[] { new Object[] { internalUnsafe, JavaInspectorObjectsPlugin.class } });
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

    private static Object invokeNoArg(Object target, String method) {
        try {
            return target.getClass().getMethod(method, new Class[0]).invoke(target, new Object[0]);
        } catch (Throwable ignored) {
            return null;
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

    private static ClassLoader safeTccl(Thread t) {
        try { return t.getContextClassLoader(); } catch (Throwable ignored) { return null; }
    }

    private static ClassLoader safeClassLoader(Object o) {
        try { return o.getClass().getClassLoader(); } catch (Throwable ignored) { return null; }
    }

    private static ClassLoader safeParent(ClassLoader cl) {
        try { return cl.getParent(); } catch (Throwable ignored) { return null; }
    }

    private static String safeThreadName(Thread t) {
        try { String n = t.getName(); return n != null ? n : ""; } catch (Throwable ignored) { return ""; }
    }

    private static String safeThreadState(Thread t) {
        try { Thread.State s = t.getState(); return s != null ? s.name() : "UNKNOWN"; } catch (Throwable ignored) { return "UNKNOWN"; }
    }

    private static String safeGroupName(Thread t) {
        try { ThreadGroup g = t.getThreadGroup(); return g != null && g.getName() != null ? g.getName() : ""; } catch (Throwable ignored) { return ""; }
    }

    private static String safeStr(Object v) {
        return v != null ? String.valueOf(v) : "";
    }

    private static String loaderId(ClassLoader cl) {
        if (cl == null) return "bootstrap@0:0";
        int hash = System.identityHashCode(cl);
        ClassLoader p = safeParent(cl);
        int parentHash = p != null ? System.identityHashCode(p) : 0;
        return cl.getClass().getName() + "@" + Integer.toHexString(hash) + ":" + Integer.toHexString(parentHash);
    }

    private Object[] registerObjectHandle(Object target, String loaderId, String className) {
        if (target == null) return null;
        Object host = this.hostBridge;
        if (host == null) return null;
        Object[] meta = new Object[2];
        try {
            if (host.equals(new Object[]{"register_object_handle", target, loaderId, className, meta})) {
                return meta;
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private Object[] registerLocalObjectHandle(Object target, String loaderId, String className) {
        if (target == null) return null;
        long now = System.currentTimeMillis();
        long expiresAtMs = now + OBJECT_HANDLE_TTL_MS;
        synchronized (localObjectHandles) {
            purgeLocalObjectHandlesLocked(now);
            String existingId = null;
            Object[] existingEntry = null;
            for (Iterator it = localObjectHandles.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] entry = (Object[]) e.getValue();
                if (entry == null || entry.length < 1 || !(entry[0] instanceof WeakReference)) continue;
                Object current = ((WeakReference) entry[0]).get();
                if (current == target) {
                    existingId = String.valueOf(e.getKey());
                    existingEntry = entry;
                    break;
                }
            }
            if (existingEntry != null) {
                existingEntry[1] = new Long(expiresAtMs);
                localObjectHandles.remove(existingId);
                localObjectHandles.put(existingId, existingEntry);
                return new Object[]{existingId, new Long(expiresAtMs)};
            }
            while (localObjectHandles.size() >= MAX_OBJECT_HANDLES) {
                Iterator it = localObjectHandles.keySet().iterator();
                if (!it.hasNext()) break;
                it.next();
                it.remove();
            }
            String handleId;
            do {
                handleId = "obj_" + localHandleRandomHex(8);
            } while (localObjectHandles.containsKey(handleId));
            localObjectHandles.put(handleId, new Object[]{
                new WeakReference(target),
                new Long(expiresAtMs),
                loaderId == null ? "" : loaderId,
                className == null ? "" : className,
                new Integer(System.identityHashCode(target))
            });
            return new Object[]{handleId, new Long(expiresAtMs)};
        }
    }

    private void purgeLocalObjectHandlesLocked(long now) {
        for (Iterator it = localObjectHandles.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            Object[] entry = (Object[]) e.getValue();
            if (entry == null || entry.length < 2 || !(entry[0] instanceof WeakReference) || !(entry[1] instanceof Long)) {
                it.remove();
                continue;
            }
            Object target = ((WeakReference) entry[0]).get();
            long expiresAtMs = ((Long) entry[1]).longValue();
            if (target == null || expiresAtMs <= now) {
                it.remove();
            }
        }
    }

    private static String localHandleRandomHex(int nBytes) {
        byte[] buf = new byte[nBytes];
        HANDLE_RANDOM.nextBytes(buf);
        StringBuffer sb = new StringBuffer(buf.length * 2);
        for (int i = 0; i < buf.length; i++) {
            int v = buf[i] & 0xff;
            sb.append(HANDLE_HEX.charAt(v >>> 4));
            sb.append(HANDLE_HEX.charAt(v & 0x0f));
        }
        return sb.toString();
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
            setErr(out, "encode_error", "failed to compress objects JSON: " + safeMsg(t));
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

    private static boolean boolArg(Map args, String key, boolean def) {
        String v = argStr(args, key, "").trim();
        if (v.length() == 0) return def;
        return "1".equals(v) || "true".equalsIgnoreCase(v);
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
