import java.io.ByteArrayOutputStream;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.net.URLClassLoader;
import java.util.ArrayList;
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

/**
 * NoOne Java Runtime Inspector classloaders layer plugin
 * (java.inspector.classloaders) for Java 5+ (bytecode 49.0).
 *
 * Discovers bootstrap/platform/system/thread/plugin/connector/context loaders
 * and builds a parent-child hierarchy with loader_id disambiguation:
 *   <class_name>@<identity_hash_hex>:<parent_identity_hash_hex>
 * Single top-level class: no inner or anonymous classes.
 */
public final class JavaInspectorClassloadersPlugin {

    private static final int MAX_JSON_CHARS = 700000;
    private static final String BOOTSTRAP_ID = "bootstrap@0:0";
    private volatile Object hostBridge;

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
        String action = argStr(args, "action", "tree").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "tree";
        if (!"tree".equals(action)) {
            setErr(out, "invalid_action", "unsupported classloaders action: " + action);
            return;
        }
        try {
            handleTree(args, out, hostBridge);
        } catch (Throwable t) {
            setErr(out, "classloaders_error", t.getClass().getName() + ": " + safeMsg(t));
        }
    }

    private static void handleTree(Map args, Map out, Object hostBridge) {
        String focusId = argStr(args, "focus_loader_id", "").trim();
        boolean includeUrls = boolArg(args, "include_urls", true);
        boolean includeThreadRefs = boolArg(args, "include_thread_refs", true);
        boolean includeContextRefs = boolArg(args, "include_context_refs", true);
        int maxDepth = clamp(argInt(args, "max_depth", 16), 1, 32);
        int maxNodes = clamp(argInt(args, "max_nodes", 500), 1, 2000);
        int maxUrls = clamp(argInt(args, "max_urls_per_loader", 50), 1, 200);

        IdentityHashMap sourcesByLoader = new IdentityHashMap();
        IdentityHashMap threadRefsByLoader = new IdentityHashMap();
        IdentityHashMap contextRefsByLoader = new IdentityHashMap();
        IdentityHashMap jarInfoByLoader = new IdentityHashMap();
        Set discoverySources = new HashSet();

        // 0. Mounted JAR classloaders via hostBridge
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
                String jid = rec[0] != null ? String.valueOf(rec[0]) : "";
                String jlabel = rec[1] != null ? String.valueOf(rec[1]) : "";
                String jmode = rec[2] != null ? String.valueOf(rec[2]) : "";
                String jpath = rec[3] != null ? String.valueOf(rec[3]) : "";
                jarInfoByLoader.put(jcl, new String[]{jid, jlabel, jmode, jpath});
                registerLoader(jcl, "jar_host", sourcesByLoader, discoverySources);
            }
        }

        // 1. Platform classloader (JDK 9+)
        try {
            Method m = ClassLoader.class.getMethod("getPlatformClassLoader", new Class[0]);
            Object pl = m.invoke(null, new Object[0]);
            if (pl instanceof ClassLoader) {
                registerLoader((ClassLoader) pl, "platform", sourcesByLoader, discoverySources);
            }
        } catch (Throwable ignored) {}

        // 2. System/App classloader
        try {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            if (sys != null) registerLoader(sys, "system", sourcesByLoader, discoverySources);
        } catch (Throwable ignored) {}

        // 3. Plugin and connector classloaders
        ClassLoader own = JavaInspectorClassloadersPlugin.class.getClassLoader();
        if (own != null) registerLoader(own, "plugin", sourcesByLoader, discoverySources);
        ClassLoader currTccl = null;
        try { currTccl = Thread.currentThread().getContextClassLoader(); } catch (Throwable ignored) {}
        if (currTccl != null) registerLoader(currTccl, "connector_tccl", sourcesByLoader, discoverySources);

        // 4. All live threads TCCLs + lightweight context discovery
        List threads = collectAllThreads();
        for (int i = 0; i < threads.size(); i++) {
            Thread t = (Thread) threads.get(i);
            ClassLoader tccl = null;
            try { tccl = t.getContextClassLoader(); } catch (Throwable ignored) {}
            if (tccl != null) {
                registerLoader(tccl, "thread_tccl", sourcesByLoader, discoverySources);
                if (includeThreadRefs) {
                    List refs = (List) threadRefsByLoader.get(tccl);
                    if (refs == null) {
                        refs = new ArrayList();
                        threadRefsByLoader.put(tccl, refs);
                    }
                    refs.add(t);
                }
            }
            if (includeContextRefs && tccl != null) {
                discoverContextFromLoader(tccl, sourcesByLoader, contextRefsByLoader, discoverySources);
            }
        }

        // 4b. Spring Boot shutdown hook contexts (when accessible)
        if (includeContextRefs) {
            discoverShutdownHookContexts(sourcesByLoader, contextRefsByLoader, discoverySources);
        }

        // 5. Link all parent chains
        List snapshot = new ArrayList(sourcesByLoader.keySet());
        for (int i = 0; i < snapshot.size(); i++) {
            ClassLoader cur = (ClassLoader) snapshot.get(i);
            int guard = 0;
            while (cur != null && guard < 64) {
                guard++;
                ClassLoader parent = safeParent(cur);
                if (parent == null) break;
                if (!sourcesByLoader.containsKey(parent)) {
                    registerLoader(parent, "parent_chain", sourcesByLoader, discoverySources);
                }
                cur = parent;
            }
        }

        // Build loader_id index for disambiguation
        Map idMatches = new HashMap();
        List allLoaders = new ArrayList(sourcesByLoader.keySet());
        for (int i = 0; i < allLoaders.size(); i++) {
            ClassLoader cl = (ClassLoader) allLoaders.get(i);
            String id = loaderId(cl);
            List bucket = (List) idMatches.get(id);
            if (bucket == null) {
                bucket = new ArrayList();
                idMatches.put(id, bucket);
            }
            bucket.add(cl);
        }

        // Handle focus_loader_id
        ClassLoader focusLoader = null;
        boolean focusBootstrap = false;
        if (focusId.length() > 0) {
            if (BOOTSTRAP_ID.equals(focusId)) {
                focusBootstrap = true;
            } else {
                List matched = (List) idMatches.get(focusId);
                if (matched == null || matched.size() == 0) {
                    setErr(out, "loader_not_found", "classloader not found: " + focusId);
                    return;
                }
                if (matched.size() > 1) {
                    setErr(out, "ambiguous_loader", "multiple distinct classloaders match id: " + focusId);
                    return;
                }
                focusLoader = (ClassLoader) matched.get(0);
            }
        }

        // Build children adjacency map (null parent mapped to bootstrap)
        IdentityHashMap childrenByLoader = new IdentityHashMap();
        List bootstrapChildren = new ArrayList();
        for (int i = 0; i < allLoaders.size(); i++) {
            ClassLoader cl = (ClassLoader) allLoaders.get(i);
            ClassLoader parent = safeParent(cl);
            if (parent == null || !sourcesByLoader.containsKey(parent)) {
                bootstrapChildren.add(cl);
            } else {
                List kids = (List) childrenByLoader.get(parent);
                if (kids == null) {
                    kids = new ArrayList();
                    childrenByLoader.put(parent, kids);
                }
                kids.add(cl);
            }
        }

        // Check ClassLoader.classes accessibility
        java.lang.reflect.Field classesField = null;
        boolean loadedCountSupported = false;
        try {
            classesField = ClassLoader.class.getDeclaredField("classes");
            classesField.setAccessible(true);
            loadedCountSupported = true;
        } catch (Throwable ignored) {
            classesField = null;
        }

        int[] state = new int[] { 0, 0 }; // [0] returned_nodes, [1] truncated (0/1)
        StringBuffer reasonBuf = new StringBuffer();
        StringBuffer json = new StringBuffer(4096);
        json.append('{');
        json.append("\"focus_loader_id\":"); appendJsonStr(json, focusId);
        json.append(",\"roots\":[");
        if (focusLoader != null && !focusBootstrap) {
            appendLoaderNode(json, focusLoader, 0, maxDepth, maxNodes, maxUrls, includeUrls,
                    includeThreadRefs, includeContextRefs, sourcesByLoader, threadRefsByLoader,
                    contextRefsByLoader, jarInfoByLoader, childrenByLoader, classesField, new IdentityHashMap(), state, reasonBuf);
        } else {
            appendBootstrapNode(json, bootstrapChildren, maxDepth, maxNodes, maxUrls, includeUrls,
                    includeThreadRefs, includeContextRefs, sourcesByLoader, threadRefsByLoader,
                    contextRefsByLoader, jarInfoByLoader, childrenByLoader, classesField, state, reasonBuf);
        }
        json.append("],\"discovery\":{");
        json.append("\"sources\":[");
        Iterator sit = discoverySources.iterator();
        boolean firstSrc = true;
        while (sit.hasNext()) {
            if (!firstSrc) json.append(',');
            firstSrc = false;
            appendJsonStr(json, String.valueOf(sit.next()));
        }
        json.append("],\"total_discovered\":").append(allLoaders.size() + 1);
        json.append(",\"returned_nodes\":").append(state[0]);
        json.append(",\"truncated\":").append(state[1] != 0);
        json.append(",\"truncated_reason\":"); appendJsonStr(json, reasonBuf.toString());
        json.append(",\"loaded_class_count_supported\":").append(loadedCountSupported);
        json.append("}}");

        writeGzipJson(out, json.toString(), state[1] != 0, reasonBuf.toString());
    }

    private static void appendBootstrapNode(StringBuffer json, List bootstrapChildren,
            int maxDepth, int maxNodes, int maxUrls, boolean includeUrls,
            boolean includeThreadRefs, boolean includeContextRefs,
            IdentityHashMap sourcesByLoader, IdentityHashMap threadRefsByLoader,
            IdentityHashMap contextRefsByLoader, IdentityHashMap jarInfoByLoader,
            IdentityHashMap childrenByLoader, java.lang.reflect.Field classesField,
            int[] state, StringBuffer reasonBuf) {
        state[0]++;
        json.append('{');
        json.append("\"loader_id\":"); appendJsonStr(json, BOOTSTRAP_ID);
        json.append(",\"class_name\":\"bootstrap\"");
        json.append(",\"name\":\"bootstrap\"");
        json.append(",\"display_name\":\"Bootstrap ClassLoader (JVM)\"");
        json.append(",\"jar_id\":\"\"");
        json.append(",\"jar_label\":\"\"");
        json.append(",\"parent_id\":\"\"");
        json.append(",\"parent_class\":\"\"");
        json.append(",\"depth\":0");
        json.append(",\"sources\":[\"bootstrap\"]");
        json.append(",\"urls\":[],\"urls_truncated\":false");
        json.append(",\"thread_refs\":{\"count\":0,\"threads\":[]}");
        json.append(",\"context_refs\":[]");
        json.append(",\"loaded_class_count\":-1");
        json.append(",\"children\":[");
        boolean first = true;
        for (int i = 0; i < bootstrapChildren.size(); i++) {
            if (state[0] >= maxNodes) {
                state[1] = 1;
                if (reasonBuf.length() == 0) reasonBuf.append("max_nodes");
                break;
            }
            if (json.length() > MAX_JSON_CHARS) {
                state[1] = 1;
                if (reasonBuf.length() == 0) reasonBuf.append("output_budget");
                break;
            }
            ClassLoader child = (ClassLoader) bootstrapChildren.get(i);
            if (!first) json.append(',');
            first = false;
            appendLoaderNode(json, child, 1, maxDepth, maxNodes, maxUrls, includeUrls,
                    includeThreadRefs, includeContextRefs, sourcesByLoader, threadRefsByLoader,
                    contextRefsByLoader, jarInfoByLoader, childrenByLoader, classesField, new IdentityHashMap(), state, reasonBuf);
        }
        json.append("]}");
    }

    private static void appendLoaderNode(StringBuffer json, ClassLoader cl, int depth,
            int maxDepth, int maxNodes, int maxUrls, boolean includeUrls,
            boolean includeThreadRefs, boolean includeContextRefs,
            IdentityHashMap sourcesByLoader, IdentityHashMap threadRefsByLoader,
            IdentityHashMap contextRefsByLoader, IdentityHashMap jarInfoByLoader,
            IdentityHashMap childrenByLoader, java.lang.reflect.Field classesField,
            IdentityHashMap visiting, int[] state, StringBuffer reasonBuf) {
        visiting.put(cl, Boolean.TRUE);
        state[0]++;
        ClassLoader parent = safeParent(cl);
        String id = loaderId(cl);
        String parentId = parent != null ? loaderId(parent) : BOOTSTRAP_ID;
        String clsName = cl.getClass().getName();
        String name = safeLoaderName(cl);
        String[] jarInfo = jarInfoByLoader != null ? (String[]) jarInfoByLoader.get(cl) : null;
        String jarId = jarInfo != null ? jarInfo[0] : "";
        String jarLabel = jarInfo != null ? jarInfo[1] : "";
        String display;
        if (name.length() > 0) {
            display = name + " (" + simpleName(clsName) + ")";
        } else if (jarLabel.length() > 0) {
            display = jarLabel + " (" + simpleName(clsName) + ")";
        } else {
            display = simpleName(clsName);
        }

        json.append('{');
        json.append("\"loader_id\":"); appendJsonStr(json, id);
        json.append(",\"class_name\":"); appendJsonStr(json, clsName);
        json.append(",\"name\":"); appendJsonStr(json, name);
        json.append(",\"display_name\":"); appendJsonStr(json, display);
        json.append(",\"jar_id\":"); appendJsonStr(json, jarId);
        json.append(",\"jar_label\":"); appendJsonStr(json, jarLabel);
        json.append(",\"parent_id\":"); appendJsonStr(json, parentId);
        json.append(",\"parent_class\":"); appendJsonStr(json, parent != null ? parent.getClass().getName() : "bootstrap");
        json.append(",\"depth\":").append(depth);

        json.append(",\"sources\":[");
        Set srcs = (Set) sourcesByLoader.get(cl);
        if (srcs != null) {
            Iterator it = srcs.iterator();
            boolean first = true;
            while (it.hasNext()) {
                if (!first) json.append(',');
                first = false;
                appendJsonStr(json, String.valueOf(it.next()));
            }
        }
        json.append(']');

        // URLs
        boolean urlsTrunc = false;
        json.append(",\"urls\":[");
        if (includeUrls && cl instanceof URLClassLoader) {
            try {
                URL[] urls = ((URLClassLoader) cl).getURLs();
                if (urls != null) {
                    int lim = Math.min(urls.length, maxUrls);
                    urlsTrunc = urls.length > maxUrls;
                    for (int i = 0; i < lim; i++) {
                        if (i > 0) json.append(',');
                        appendJsonStr(json, urls[i] != null ? urls[i].toExternalForm() : "");
                    }
                }
            } catch (Throwable ignored) {}
        }
        json.append("],\"urls_truncated\":").append(urlsTrunc);

        // Thread refs
        json.append(",\"thread_refs\":{");
        if (includeThreadRefs) {
            List refs = (List) threadRefsByLoader.get(cl);
            int total = refs != null ? refs.size() : 0;
            int lim = Math.min(total, 50);
            json.append("\"count\":").append(total).append(",\"threads\":[");
            for (int i = 0; i < lim; i++) {
                Thread t = (Thread) refs.get(i);
                if (i > 0) json.append(',');
                json.append("{\"id\":").append(t.getId()).append(",\"name\":");
                appendJsonStr(json, safeThreadName(t));
                json.append('}');
            }
            json.append(']');
        } else {
            json.append("\"count\":0,\"threads\":[]");
        }
        json.append('}');

        // Context refs
        json.append(",\"context_refs\":[");
        if (includeContextRefs) {
            List crefs = (List) contextRefsByLoader.get(cl);
            if (crefs != null) {
                for (int i = 0; i < crefs.size(); i++) {
                    if (i > 0) json.append(',');
                    appendJsonStr(json, String.valueOf(crefs.get(i)));
                }
            }
        }
        json.append(']');

        int loadedCount = -1;
        if (classesField != null) {
            try {
                Object v = classesField.get(cl);
                if (v instanceof Vector) loadedCount = ((Vector) v).size();
            } catch (Throwable ignored) {}
        }
        json.append(",\"loaded_class_count\":").append(loadedCount);

        json.append(",\"children\":[");
        List kids = (List) childrenByLoader.get(cl);
        if (kids != null && kids.size() > 0) {
            if (depth >= maxDepth) {
                state[1] = 1;
                if (reasonBuf.length() == 0) reasonBuf.append("max_depth");
            } else {
                boolean first = true;
                for (int i = 0; i < kids.size(); i++) {
                    if (state[0] >= maxNodes) {
                        state[1] = 1;
                        if (reasonBuf.length() == 0) reasonBuf.append("max_nodes");
                        break;
                    }
                    if (json.length() > MAX_JSON_CHARS) {
                        state[1] = 1;
                        if (reasonBuf.length() == 0) reasonBuf.append("output_budget");
                        break;
                    }
                    ClassLoader child = (ClassLoader) kids.get(i);
                    if (visiting.containsKey(child)) continue;
                    if (!first) json.append(',');
                    first = false;
                    appendLoaderNode(json, child, depth + 1, maxDepth, maxNodes, maxUrls, includeUrls,
                            includeThreadRefs, includeContextRefs, sourcesByLoader, threadRefsByLoader,
                            contextRefsByLoader, jarInfoByLoader, childrenByLoader, classesField, visiting, state, reasonBuf);
                }
            }
        }
        visiting.remove(cl);
        json.append("]}");
    }

    private static void discoverContextFromLoader(ClassLoader cl, IdentityHashMap sourcesByLoader,
            IdentityHashMap contextRefsByLoader, Set discoverySources) {
        try {
            Object resources = getFieldByName(cl, "resources");
            if (resources != null) {
                Object context = getFieldByName(resources, "context");
                if (context != null) {
                    String ctxName = invokeStr(context, "getName");
                    String ctxPath = invokeStr(context, "getPath");
                    String label = "servlet:" + (ctxPath.length() > 0 ? ctxPath : ctxName);
                    addContextRef(cl, label, contextRefsByLoader);
                    registerLoader(cl, "servlet_context", sourcesByLoader, discoverySources);
                }
            }
        } catch (Throwable ignored) {}
        try {
            Object sc = getFieldByName(cl, "servletContext");
            if (sc != null) {
                String path = invokeStr(sc, "getContextPath");
                addContextRef(cl, "servlet:" + (path.length() > 0 ? path : "/"), contextRefsByLoader);
                registerLoader(cl, "servlet_context", sourcesByLoader, discoverySources);
            }
        } catch (Throwable ignored) {}
        try {
            Object jettyCtx = getFieldByName(cl, "_context");
            if (jettyCtx != null) {
                Object sc = invokeNoArg(jettyCtx, "getServletContext");
                if (sc != null) {
                    String path = invokeStr(sc, "getContextPath");
                    addContextRef(cl, "servlet:" + (path.length() > 0 ? path : "/"), contextRefsByLoader);
                    registerLoader(cl, "servlet_context", sourcesByLoader, discoverySources);
                }
            }
        } catch (Throwable ignored) {}
        try {
            Object deployment = getFieldByName(cl, "deployment");
            if (deployment != null) {
                Object sc = invokeNoArg(deployment, "getServletContext");
                if (sc != null) {
                    String path = invokeStr(sc, "getContextPath");
                    addContextRef(cl, "servlet:" + (path.length() > 0 ? path : "/"), contextRefsByLoader);
                    registerLoader(cl, "servlet_context", sourcesByLoader, discoverySources);
                }
            }
        } catch (Throwable ignored) {}
        try {
            Method flc = ClassLoader.class.getDeclaredMethod("findLoadedClass", new Class[] { String.class });
            flc.setAccessible(true);
            Object clClsObj = flc.invoke(cl, new Object[] { "org.springframework.web.context.ContextLoader" });
            if (clClsObj instanceof Class) {
                Field f = ((Class) clClsObj).getDeclaredField("currentContext");
                f.setAccessible(true);
                Object ac = f.get(null);
                if (ac != null) {
                    ClassLoader acl = ac.getClass().getClassLoader();
                    String id = invokeStr(ac, "getId");
                    addContextRef(acl != null ? acl : cl, "spring:" + (id.length() > 0 ? id : ac.getClass().getSimpleName()), contextRefsByLoader);
                    if (acl != null) registerLoader(acl, "spring_context", sourcesByLoader, discoverySources);
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void discoverShutdownHookContexts(IdentityHashMap sourcesByLoader,
            IdentityHashMap contextRefsByLoader, Set discoverySources) {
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
                    Object ctxs = getFieldByName(hook, "contexts");
                    if (ctxs instanceof java.util.Collection) {
                        Iterator cit = ((java.util.Collection) ctxs).iterator();
                        while (cit.hasNext()) {
                            Object ac = cit.next();
                            if (ac == null) continue;
                            ClassLoader acl = ac.getClass().getClassLoader();
                            if (acl != null) {
                                String id = invokeStr(ac, "getId");
                                addContextRef(acl, "spring:" + (id.length() > 0 ? id : ac.getClass().getSimpleName()), contextRefsByLoader);
                                registerLoader(acl, "spring_context", sourcesByLoader, discoverySources);
                            }
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static Object invokeNoArg(Object target, String method) {
        try {
            return target.getClass().getMethod(method, new Class[0]).invoke(target, new Object[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void addContextRef(ClassLoader cl, String label, IdentityHashMap contextRefsByLoader) {
        List list = (List) contextRefsByLoader.get(cl);
        if (list == null) {
            list = new ArrayList();
            contextRefsByLoader.put(cl, list);
        }
        if (!list.contains(label) && list.size() < 20) list.add(label);
    }

    private static void registerLoader(ClassLoader cl, String source, IdentityHashMap sourcesByLoader, Set discoverySources) {
        if (cl == null) return;
        discoverySources.add(source);
        Set srcs = (Set) sourcesByLoader.get(cl);
        if (srcs == null) {
            srcs = new HashSet();
            sourcesByLoader.put(cl, srcs);
        }
        srcs.add(source);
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

    private static String invokeStr(Object target, String method) {
        try {
            Object v = target.getClass().getMethod(method, new Class[0]).invoke(target, new Object[0]);
            return v != null ? String.valueOf(v) : "";
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String safeLoaderName(ClassLoader cl) {
        try {
            Method m = ClassLoader.class.getMethod("getName", new Class[0]);
            Object v = m.invoke(cl, new Object[0]);
            if (v instanceof String) return (String) v;
        } catch (Throwable ignored) {}
        return "";
    }

    private static String safeThreadName(Thread t) {
        try {
            String n = t.getName();
            return n != null ? n : "";
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static ClassLoader safeParent(ClassLoader cl) {
        try { return cl.getParent(); } catch (Throwable ignored) { return null; }
    }

    private static String loaderId(ClassLoader cl) {
        if (cl == null) return BOOTSTRAP_ID;
        int hash = System.identityHashCode(cl);
        ClassLoader p = safeParent(cl);
        int parentHash = p != null ? System.identityHashCode(p) : 0;
        return cl.getClass().getName() + "@" + Integer.toHexString(hash) + ":" + Integer.toHexString(parentHash);
    }

    private static String simpleName(String clsName) {
        int idx = clsName.lastIndexOf('.');
        return idx >= 0 ? clsName.substring(idx + 1) : clsName;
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
            setErr(out, "encode_error", "failed to compress classloaders JSON: " + safeMsg(t));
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
