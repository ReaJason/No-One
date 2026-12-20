import java.io.ByteArrayOutputStream;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Hashtable;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.zip.GZIPOutputStream;

/**
 * NoOne Java Web Container Component Plugin (java.container v1.0.0) for Java 5+ (bytecode 49.0).
 * Discovers and manages Servlets, Filters, Listeners, and Valves across Tomcat (5-11 / Spring Boot),
 * Jetty (9-12), and Undertow via pure reflection.
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO lambdas.
 */
public final class JavaContainerPlugin {

    private static final int GZIP_THRESHOLD = 512;

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2], !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private static void runExec(Map args, Map out, boolean nativeTypes) {
        String act = argStr(args, "a", "list").trim().toLowerCase();
        if ("list".equals(act)) {
            handleList(args, out, nativeTypes);
        } else if ("remove".equals(act)) {
            handleRemove(args, out, nativeTypes);
        } else {
            setErr(out, "invalid_action", "unsupported action: " + act);
        }
    }

    private static void handleList(Map args, Map out, boolean nativeTypes) {
        String filterCtx = normalizeCtxFilter(argStr(args, "c", ""));
        List env = discoverEnvironment();
        String ctype = (String) env.get(0);
        if (ctype == null || ctype.length() == 0) {
            setErr(out, "container_not_detected", "no active servlet container found in current JVM");
            return;
        }
        String serverInfo = (String) env.get(1);
        String json = buildInventoryJson(env, filterCtx);
        writePayload(out, ctype, serverInfo, json, false, nativeTypes);
    }

    private static void handleRemove(Map args, Map out, boolean nativeTypes) {
        String compType = argStr(args, "t", "").trim().toLowerCase();
        String ctxPath = normalizeCtxPath(argStr(args, "c", "/"));
        String scope = argStr(args, "sc", "").trim().toLowerCase();
        String name = argStr(args, "n", "").trim();
        String clsName = argStr(args, "cls", "").trim();

        if (!"servlet".equals(compType) && !"filter".equals(compType)
                && !"listener".equals(compType) && !"valve".equals(compType)) {
            setErr(out, "invalid_type", "unsupported component type: " + compType);
            return;
        }
        if (name.length() == 0 && clsName.length() == 0) {
            setErr(out, "invalid_input", "component name or class_name is required");
            return;
        }

        List env = discoverEnvironment();
        String ctype = (String) env.get(0);
        if (ctype == null || ctype.length() == 0) {
            setErr(out, "container_not_detected", "no active servlet container found in current JVM");
            return;
        }
        String serverInfo = (String) env.get(1);

        String errCode = null;
        String errMsg = null;
        if ("tomcat".equals(ctype)) {
            String[] res = removeTomcatComponent(env, compType, ctxPath, scope, name, clsName);
            if (res != null) {
                errCode = res[0];
                errMsg = res[1];
            }
        } else if ("jetty".equals(ctype)) {
            String[] res = removeJettyComponent(env, compType, ctxPath, name, clsName);
            if (res != null) {
                errCode = res[0];
                errMsg = res[1];
            }
        } else if ("undertow".equals(ctype)) {
            errCode = "unsupported_operation";
            errMsg = "runtime component removal is not supported on undertow";
        } else {
            errCode = "unsupported_operation";
            errMsg = "unsupported container type: " + ctype;
        }

        if (errCode != null) {
            setErr(out, errCode, errMsg != null ? errMsg : errCode);
            return;
        }

        String filterCtx = normalizeCtxFilter(argStr(args, "fc", ""));
        List refreshed = discoverEnvironment();
        if (((String) refreshed.get(0)).length() > 0) {
            env = refreshed;
            serverInfo = (String) refreshed.get(1);
        }
        String json = buildInventoryJson(env, filterCtx);
        writePayload(out, ctype, serverInfo, json, true, nativeTypes);
    }

    private static void writePayload(Map out, String ctype, String serverInfo, String json, boolean removed, boolean nativeTypes) {
        byte[] raw = toUtf8(json);
        String zFlag = "";
        byte[] payload = raw;
        if (raw.length > GZIP_THRESHOLD) {
            byte[] gz = gzip(raw);
            if (gz != null && gz.length < raw.length) {
                payload = gz;
                zFlag = "g";
            }
        }
        out.put("ok", "1");
        out.put("ct", ctype);
        out.put("si", serverInfo != null ? serverInfo : "");
        out.put("z", zFlag);
        out.put("d", payload);
        if (removed) {
            out.put("removed", "1");
        }
    }

    // ==================== Discovery ====================

    /**
     * Returns List of 6 elements:
     * [0] String containerType ("tomcat" | "jetty" | "undertow" | "")
     * [1] String serverInfo
     * [2] List engines (Tomcat Engine objects)
     * [3] List hosts (Tomcat Host objects)
     * [4] List contexts (Tomcat Context / Jetty ContextHandler / Undertow Deployment objects)
     * [5] Object jettyServer (nullable)
     */
    private static List discoverEnvironment() {
        List env = new ArrayList(6);
        String ctype = "";
        String serverInfo = "";
        List engines = new ArrayList();
        List hosts = new ArrayList();
        List contexts = new ArrayList();
        Object jettyServer = null;

        IdentityHashMap seenEngines = new IdentityHashMap();
        IdentityHashMap seenHosts = new IdentityHashMap();
        IdentityHashMap seenContexts = new IdentityHashMap();

        List loaders = collectCandidateClassLoaders();

        // 1. Tomcat discovery via ClassLoaders
        for (int i = 0; i < loaders.size(); i++) {
            Object cl = loaders.get(i);
            Object ctx = extractTomcatContextFromLoader(cl);
            if (ctx != null) {
                registerTomcatFromNode(ctx, seenEngines, engines, seenHosts, hosts, seenContexts, contexts);
            }
        }

        // 2. Tomcat discovery via ServerFactory (Tomcat 5-7)
        if (contexts.isEmpty()) {
            for (int i = 0; i < loaders.size(); i++) {
                try {
                    Class sf = loadClassQuiet((ClassLoader) loaders.get(i), "org.apache.catalina.ServerFactory");
                    if (sf != null) {
                        Object srv = invokeNoArg(sf, null, "getServer");
                        if (srv != null) {
                            registerTomcatServer(srv, seenEngines, engines, seenHosts, hosts, seenContexts, contexts);
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }

        // 3. Tomcat discovery via JMX MBeanServers
        discoverTomcatViaJmx(seenEngines, engines, seenHosts, hosts, seenContexts, contexts);

        if (!contexts.isEmpty() || !hosts.isEmpty() || !engines.isEmpty()) {
            ctype = "tomcat";
            serverInfo = resolveTomcatServerInfo(loaders, contexts);
        }

        // 4. Jetty discovery
        if (ctype.length() == 0) {
            for (int i = 0; i < loaders.size(); i++) {
                ClassLoader cl = (ClassLoader) loaders.get(i);
                Object found = discoverJettyContext(cl);
                if (found != null) {
                    if (jettyServer == null) {
                        jettyServer = invokeNoArg(found, "getServer");
                    }
                    if (!seenContexts.containsKey(found)) {
                        seenContexts.put(found, Boolean.TRUE);
                        contexts.add(found);
                    }
                }
            }
            if (jettyServer != null) {
                try {
                    Class chClass = loadClassQuiet(jettyServer.getClass().getClassLoader(), "org.eclipse.jetty.server.handler.ContextHandler");
                    if (chClass != null) {
                        Method m = findMethod(jettyServer.getClass(), "getChildHandlersByClass", new Class[]{Class.class});
                        if (m != null) {
                            Object arr = m.invoke(jettyServer, new Object[]{chClass});
                            if (arr != null && arr.getClass().isArray()) {
                                int len = Array.getLength(arr);
                                for (int k = 0; k < len; k++) {
                                    Object h = Array.get(arr, k);
                                    if (h != null && !seenContexts.containsKey(h)) {
                                        seenContexts.put(h, Boolean.TRUE);
                                        contexts.add(h);
                                    }
                                }
                            }
                        }
                    }
                } catch (Throwable ignored) {}
            }
            if (!contexts.isEmpty()) {
                ctype = "jetty";
                serverInfo = resolveJettyServerInfo(jettyServer, contexts);
            }
        }

        // 5. Undertow discovery
        if (ctype.length() == 0) {
            for (int i = 0; i < loaders.size(); i++) {
                ClassLoader cl = (ClassLoader) loaders.get(i);
                Class srcClass = loadClassQuiet(cl, "io.undertow.servlet.handlers.ServletRequestContext");
                if (srcClass != null) {
                    Object reqCtx = invokeNoArg(srcClass, null, "current");
                    if (reqCtx != null) {
                        Object dep = invokeNoArg(reqCtx, "getDeployment");
                        if (dep != null && !seenContexts.containsKey(dep)) {
                            seenContexts.put(dep, Boolean.TRUE);
                            contexts.add(dep);
                        }
                    }
                }
            }
            if (!contexts.isEmpty()) {
                ctype = "undertow";
                serverInfo = "Undertow";
                Object sc = invokeNoArg(contexts.get(0), "getServletContext");
                Object si = invokeNoArg(sc, "getServerInfo");
                if (si instanceof String && ((String) si).length() > 0) {
                    serverInfo = (String) si;
                }
            }
        }

        env.add(ctype);
        env.add(serverInfo);
        env.add(engines);
        env.add(hosts);
        env.add(contexts);
        env.add(jettyServer);
        return env;
    }

    private static List collectCandidateClassLoaders() {
        List list = new ArrayList();
        IdentityHashMap seen = new IdentityHashMap();
        addLoaderChain(Thread.currentThread().getContextClassLoader(), seen, list);
        addLoaderChain(JavaContainerPlugin.class.getClassLoader(), seen, list);
        try {
            Map traces = Thread.getAllStackTraces();
            if (traces != null) {
                Iterator it = traces.keySet().iterator();
                while (it.hasNext()) {
                    Thread t = (Thread) it.next();
                    if (t != null) {
                        addLoaderChain(t.getContextClassLoader(), seen, list);
                    }
                }
            }
        } catch (Throwable ignored) {}
        return list;
    }

    private static void addLoaderChain(ClassLoader cl, IdentityHashMap seen, List list) {
        ClassLoader cur = cl;
        int depth = 0;
        while (cur != null && depth < 16) {
            if (!seen.containsKey(cur)) {
                seen.put(cur, Boolean.TRUE);
                list.add(cur);
            }
            try {
                cur = cur.getParent();
            } catch (Throwable ignored) {
                break;
            }
            depth++;
        }
    }

    private static Object extractTomcatContextFromLoader(Object cl) {
        if (cl == null) return null;
        String clName = cl.getClass().getName();
        if (clName.indexOf("WebappClassLoader") >= 0 || clName.indexOf("Tomcat") >= 0 || clName.indexOf("Catalina") >= 0) {
            Object res = invokeNoArg(cl, "getResources");
            if (res == null) res = getFieldValue(cl, "resources");
            if (res != null) {
                Object ctx = invokeNoArg(res, "getContext");
                if (ctx == null) ctx = getFieldValue(res, "context");
                if (ctx != null && isTomcatClass(ctx, "org.apache.catalina.Context")) return ctx;
            }
            Object direct = invokeNoArg(cl, "getContext");
            if (direct != null && isTomcatClass(direct, "org.apache.catalina.Context")) return direct;
        }
        return null;
    }

    private static boolean isTomcatClass(Object obj, String targetClassName) {
        if (obj == null) return false;
        Class c = obj.getClass();
        while (c != null) {
            if (targetClassName.equals(c.getName())) return true;
            Class[] ifaces = c.getInterfaces();
            for (int i = 0; i < ifaces.length; i++) {
                if (hasInterfaceNamed(ifaces[i], targetClassName)) return true;
            }
            c = c.getSuperclass();
        }
        return false;
    }

    private static boolean hasInterfaceNamed(Class iface, String target) {
        if (target.equals(iface.getName())) return true;
        Class[] parents = iface.getInterfaces();
        for (int i = 0; i < parents.length; i++) {
            if (hasInterfaceNamed(parents[i], target)) return true;
        }
        return false;
    }

    private static void registerTomcatFromNode(Object node,
                                               IdentityHashMap seenEngines, List engines,
                                               IdentityHashMap seenHosts, List hosts,
                                               IdentityHashMap seenContexts, List contexts) {
        if (node == null) return;
        Object top = node;
        int guard = 0;
        while (guard < 8) {
            if (isTomcatClass(top, "org.apache.catalina.Context")) {
                addUnique(top, seenContexts, contexts);
            } else if (isTomcatClass(top, "org.apache.catalina.Host")) {
                addUnique(top, seenHosts, hosts);
            } else if (isTomcatClass(top, "org.apache.catalina.Engine")) {
                addUnique(top, seenEngines, engines);
                Object svc = invokeNoArg(top, "getService");
                Object srv = invokeNoArg(svc, "getServer");
                if (srv != null) {
                    registerTomcatServer(srv, seenEngines, engines, seenHosts, hosts, seenContexts, contexts);
                } else {
                    registerTomcatEngineChildren(top, seenHosts, hosts, seenContexts, contexts);
                }
                return;
            }
            Object parent = invokeNoArg(top, "getParent");
            if (parent == null || parent == top) break;
            top = parent;
            guard++;
        }
        for (int i = 0; i < hosts.size(); i++) {
            registerTomcatHostChildren(hosts.get(i), seenContexts, contexts);
        }
    }

    private static void registerTomcatServer(Object srv,
                                             IdentityHashMap seenEngines, List engines,
                                             IdentityHashMap seenHosts, List hosts,
                                             IdentityHashMap seenContexts, List contexts) {
        Object services = invokeNoArg(srv, "findServices");
        if (services != null && services.getClass().isArray()) {
            int len = Array.getLength(services);
            for (int i = 0; i < len; i++) {
                Object svc = Array.get(services, i);
                Object eng = invokeNoArg(svc, "getContainer");
                if (eng != null && isTomcatClass(eng, "org.apache.catalina.Engine")) {
                    addUnique(eng, seenEngines, engines);
                    registerTomcatEngineChildren(eng, seenHosts, hosts, seenContexts, contexts);
                }
            }
        }
    }

    private static void registerTomcatEngineChildren(Object eng,
                                                     IdentityHashMap seenHosts, List hosts,
                                                     IdentityHashMap seenContexts, List contexts) {
        Object children = invokeNoArg(eng, "findChildren");
        if (children != null && children.getClass().isArray()) {
            int len = Array.getLength(children);
            for (int i = 0; i < len; i++) {
                Object child = Array.get(children, i);
                if (isTomcatClass(child, "org.apache.catalina.Host")) {
                    addUnique(child, seenHosts, hosts);
                    registerTomcatHostChildren(child, seenContexts, contexts);
                } else if (isTomcatClass(child, "org.apache.catalina.Context")) {
                    addUnique(child, seenContexts, contexts);
                }
            }
        }
    }

    private static void registerTomcatHostChildren(Object host,
                                                   IdentityHashMap seenContexts, List contexts) {
        Object children = invokeNoArg(host, "findChildren");
        if (children != null && children.getClass().isArray()) {
            int len = Array.getLength(children);
            for (int i = 0; i < len; i++) {
                Object child = Array.get(children, i);
                if (isTomcatClass(child, "org.apache.catalina.Context")) {
                    addUnique(child, seenContexts, contexts);
                }
            }
        }
    }

    private static void discoverTomcatViaJmx(IdentityHashMap seenEngines, List engines,
                                             IdentityHashMap seenHosts, List hosts,
                                             IdentityHashMap seenContexts, List contexts) {
        List servers = new ArrayList();
        try {
            Class mf = Class.forName("java.lang.management.ManagementFactory");
            Object mbs = invokeNoArg(mf, null, "getPlatformMBeanServer");
            if (mbs != null) servers.add(mbs);
        } catch (Throwable ignored) {}
        try {
            Class msf = Class.forName("javax.management.MBeanServerFactory");
            Method fm = findMethod(msf, "findMBeanServer", new Class[]{String.class});
            if (fm != null) {
                Object list = fm.invoke(null, new Object[]{null});
                if (list instanceof List) {
                    List l = (List) list;
                    for (int i = 0; i < l.size(); i++) {
                        Object m = l.get(i);
                        if (m != null && !servers.contains(m)) servers.add(m);
                    }
                }
            }
        } catch (Throwable ignored) {}

        String[] patterns = new String[]{
            "*:j2eeType=WebModule,*",
            "*:type=Context,*",
            "*:type=Host,*",
            "*:type=Engine,*"
        };
        for (int s = 0; s < servers.size(); s++) {
            Object mbs = servers.get(s);
            for (int p = 0; p < patterns.length; p++) {
                try {
                    Class onClass = Class.forName("javax.management.ObjectName");
                    Object query = onClass.getConstructor(new Class[]{String.class}).newInstance(new Object[]{patterns[p]});
                    Class qeClass = Class.forName("javax.management.QueryExp");
                    Method qn = findMethod(mbs.getClass(), "queryNames", new Class[]{onClass, qeClass});
                    if (qn == null) continue;
                    Set names = (Set) qn.invoke(mbs, new Object[]{query, null});
                    if (names == null) continue;
                    Method ga = findMethod(mbs.getClass(), "getAttribute", new Class[]{onClass, String.class});
                    if (ga == null) continue;
                    Iterator it = names.iterator();
                    while (it.hasNext()) {
                        Object on = it.next();
                        try {
                            Object mr = ga.invoke(mbs, new Object[]{on, "managedResource"});
                            if (mr != null) {
                                registerTomcatFromNode(mr, seenEngines, engines, seenHosts, hosts, seenContexts, contexts);
                            }
                        } catch (Throwable ignored) {}
                    }
                } catch (Throwable ignored) {}
            }
        }
    }

    private static Object discoverJettyContext(ClassLoader cl) {
        try {
            Class ch = loadClassQuiet(cl, "org.eclipse.jetty.server.handler.ContextHandler");
            if (ch != null) {
                Object sc = invokeNoArg(ch, null, "getCurrentContext");
                if (sc != null) {
                    Object handler = invokeNoArg(sc, "getContextHandler");
                    if (handler != null) return handler;
                }
            }
        } catch (Throwable ignored) {}
        String clName = cl.getClass().getName();
        if (clName.indexOf("WebAppClassLoader") >= 0 && clName.indexOf("jetty") >= 0) {
            Object ctx = invokeNoArg(cl, "getContext");
            if (ctx != null) return ctx;
        }
        return null;
    }

    private static String resolveTomcatServerInfo(List loaders, List contexts) {
        for (int i = 0; i < contexts.size(); i++) {
            Object sc = invokeNoArg(contexts.get(i), "getServletContext");
            Object si = invokeNoArg(sc, "getServerInfo");
            if (si instanceof String && ((String) si).length() > 0) return (String) si;
        }
        for (int i = 0; i < loaders.size(); i++) {
            Class siCls = loadClassQuiet((ClassLoader) loaders.get(i), "org.apache.catalina.util.ServerInfo");
            if (siCls != null) {
                Object si = invokeNoArg(siCls, null, "getServerInfo");
                if (si instanceof String && ((String) si).length() > 0) return (String) si;
            }
        }
        return "Apache Tomcat";
    }

    private static String resolveJettyServerInfo(Object server, List contexts) {
        if (server != null) {
            Object v = invokeNoArg(server, "getVersion");
            if (v instanceof String && ((String) v).length() > 0) return "Jetty/" + v;
        }
        for (int i = 0; i < contexts.size(); i++) {
            Object sc = invokeNoArg(contexts.get(i), "getServletContext");
            Object si = invokeNoArg(sc, "getServerInfo");
            if (si instanceof String && ((String) si).length() > 0) return (String) si;
        }
        return "Eclipse Jetty";
    }

    // ==================== Inventory Serialization ====================

    private static String buildInventoryJson(List env, String filterCtx) {
        String ctype = (String) env.get(0);
        String serverInfo = (String) env.get(1);
        List engines = (List) env.get(2);
        List hosts = (List) env.get(3);
        List contexts = (List) env.get(4);

        List ctxJsonList = new ArrayList();
        List compJsonList = new ArrayList();

        if ("tomcat".equals(ctype)) {
            collectTomcatInventory(engines, hosts, contexts, filterCtx, ctxJsonList, compJsonList);
        } else if ("jetty".equals(ctype)) {
            collectJettyInventory(contexts, filterCtx, ctxJsonList, compJsonList);
        } else if ("undertow".equals(ctype)) {
            collectUndertowInventory(contexts, filterCtx, ctxJsonList, compJsonList);
        }

        StringBuffer sb = new StringBuffer(4096);
        sb.append("{\"container_type\":");
        appendJsonStr(sb, ctype);
        sb.append(",\"server_info\":");
        appendJsonStr(sb, serverInfo);
        sb.append(",\"contexts\":[");
        for (int i = 0; i < ctxJsonList.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append((String) ctxJsonList.get(i));
        }
        sb.append("],\"components\":[");
        for (int i = 0; i < compJsonList.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append((String) compJsonList.get(i));
        }
        sb.append("]}");
        return sb.toString();
    }

    private static void collectTomcatInventory(List engines, List hosts, List contexts,
                                               String filterCtx, List ctxJsonList, List compJsonList) {
        // Engine valves
        for (int i = 0; i < engines.size(); i++) {
            Object eng = engines.get(i);
            String engName = strOrEmpty(invokeNoArg(eng, "getName"));
            collectTomcatValves(eng, "engine", engName.length() > 0 ? engName : "/", compJsonList);
        }
        // Host valves
        for (int i = 0; i < hosts.size(); i++) {
            Object host = hosts.get(i);
            String hostName = strOrEmpty(invokeNoArg(host, "getName"));
            collectTomcatValves(host, "host", hostName.length() > 0 ? hostName : "/", compJsonList);
        }

        // Contexts
        for (int i = 0; i < contexts.size(); i++) {
            Object ctx = contexts.get(i);
            String rawPath = strOrEmpty(invokeNoArg(ctx, "getPath"));
            String ctxPath = normalizeCtxPath(rawPath);
            String docBase = strOrEmpty(invokeNoArg(ctx, "getDocBase"));
            String state = strOrEmpty(invokeNoArg(ctx, "getStateName"));
            if (state.length() == 0) {
                Object st = invokeNoArg(ctx, "getState");
                state = st != null ? String.valueOf(st) : "";
            }
            String displayName = strOrEmpty(invokeNoArg(ctx, "getDisplayName"));

            StringBuffer csb = new StringBuffer();
            csb.append("{\"path\":");
            appendJsonStr(csb, ctxPath);
            csb.append(",\"doc_base\":");
            appendJsonStr(csb, docBase);
            csb.append(",\"state\":");
            appendJsonStr(csb, state);
            csb.append(",\"display_name\":");
            appendJsonStr(csb, displayName);
            csb.append('}');
            ctxJsonList.add(csb.toString());

            if (filterCtx.length() > 0 && !filterCtx.equals(ctxPath)) {
                continue;
            }

            collectTomcatValves(ctx, "context", ctxPath, compJsonList);
            collectTomcatFilters(ctx, ctxPath, compJsonList);
            collectTomcatListeners(ctx, ctxPath, compJsonList);
            collectTomcatServlets(ctx, ctxPath, compJsonList);
        }
    }

    private static void collectTomcatValves(Object container, String scope, String scopePath, List out) {
        Object pipeline = invokeNoArg(container, "getPipeline");
        if (pipeline == null) return;
        Object basic = invokeNoArg(pipeline, "getBasic");
        Object valvesObj = invokeNoArg(pipeline, "getValves");
        IdentityHashMap seen = new IdentityHashMap();
        List valves = new ArrayList();
        if (valvesObj != null && valvesObj.getClass().isArray()) {
            int len = Array.getLength(valvesObj);
            for (int i = 0; i < len; i++) {
                Object v = Array.get(valvesObj, i);
                if (v != null && !seen.containsKey(v)) {
                    seen.put(v, Boolean.TRUE);
                    valves.add(v);
                }
            }
        }
        if (basic != null && !seen.containsKey(basic)) {
            valves.add(basic);
        }
        for (int i = 0; i < valves.size(); i++) {
            Object v = valves.get(i);
            Class vCls = v.getClass();
            String fqcn = vCls.getName();
            boolean isBasic = (v == basic) || isBasicCatalinaValveClass(fqcn);
            boolean asyncSup = boolOrFalse(invokeNoArg(v, "isAsyncSupported"));
            String info = strOrEmpty(invokeNoArg(v, "getInfo"));
            String id = "valve:" + scope + ":" + scopePath + ":" + i + ":" + fqcn;
            String name = simpleClassName(fqcn);
            Map initParams = new LinkedHashMap();
            if (info.length() > 0) initParams.put("info", info);

            out.add(serializeComponent(
                id, "valve", scopePath, scope, name, fqcn, fqcn, i,
                new ArrayList(), new ArrayList(), new ArrayList(),
                collectInterfaces(vCls), initParams, -1, asyncSup,
                true, isBasic, "", vCls
            ));
        }
    }

    private static void collectTomcatServlets(Object ctx, String ctxPath, List out) {
        Map mappingsByName = new HashMap();
        Object smObj = invokeNoArg(ctx, "findServletMappings");
        if (smObj != null && smObj.getClass().isArray()) {
            Method findMap = findMethod(ctx.getClass(), "findServletMapping", new Class[]{String.class});
            int len = Array.getLength(smObj);
            for (int i = 0; i < len; i++) {
                Object patObj = Array.get(smObj, i);
                if (!(patObj instanceof String)) continue;
                String pattern = (String) patObj;
                if (findMap != null) {
                    try {
                        Object target = findMap.invoke(ctx, new Object[]{pattern});
                        if (target instanceof String) {
                            List list = (List) mappingsByName.get(target);
                            if (list == null) {
                                list = new ArrayList();
                                mappingsByName.put(target, list);
                            }
                            list.add(pattern);
                        }
                    } catch (Throwable ignored) {}
                }
            }
        }

        Object children = invokeNoArg(ctx, "findChildren");
        if (children == null || !children.getClass().isArray()) return;
        int len = Array.getLength(children);
        ClassLoader ctxLoader = extractTomcatWebappLoader(ctx);
        for (int i = 0; i < len; i++) {
            Object w = Array.get(children, i);
            if (w == null) continue;
            String name = strOrEmpty(invokeNoArg(w, "getName"));
            String servletClass = strOrEmpty(invokeNoArg(w, "getServletClass"));
            Object inst = invokeNoArg(w, "getServlet");
            String instanceClass = inst != null ? inst.getClass().getName() : "";
            int loadOnStartup = intOrDefault(invokeNoArg(w, "getLoadOnStartup"), -1);
            boolean asyncSup = boolOrFalse(invokeNoArg(w, "isAsyncSupported"));

            List urls = (List) mappingsByName.get(name);
            if (urls == null) urls = new ArrayList();

            Map initParams = new LinkedHashMap();
            Object paramNames = invokeNoArg(w, "findInitParameters");
            if (paramNames != null && paramNames.getClass().isArray()) {
                Method findP = findMethod(w.getClass(), "findInitParameter", new Class[]{String.class});
                int plen = Array.getLength(paramNames);
                for (int k = 0; k < plen; k++) {
                    Object pk = Array.get(paramNames, k);
                    if (pk instanceof String && findP != null) {
                        try {
                            Object pv = findP.invoke(w, new Object[]{pk});
                            initParams.put(pk, pv != null ? String.valueOf(pv) : "");
                        } catch (Throwable ignored) {}
                    }
                }
            }

            Class probeCls = inst != null ? inst.getClass() : loadClassQuiet(ctxLoader, servletClass);
            String clsName = servletClass.length() > 0 ? servletClass : instanceClass;
            String id = "servlet:" + ctxPath + ":" + name;

            out.add(serializeComponent(
                id, "servlet", ctxPath, "context", name, clsName, instanceClass, i,
                urls, new ArrayList(), new ArrayList(),
                probeCls != null ? collectInterfaces(probeCls) : new ArrayList(),
                initParams, loadOnStartup, asyncSup, true, false, "", probeCls
            ));
        }
    }

    private static void collectTomcatFilters(Object ctx, String ctxPath, List out) {
        Map defsByName = new LinkedHashMap();
        Object fdefs = invokeNoArg(ctx, "findFilterDefs");
        if (fdefs != null && fdefs.getClass().isArray()) {
            int len = Array.getLength(fdefs);
            for (int i = 0; i < len; i++) {
                Object fd = Array.get(fdefs, i);
                if (fd == null) continue;
                String fname = strOrEmpty(invokeNoArg(fd, "getFilterName"));
                if (fname.length() > 0) {
                    defsByName.put(fname, fd);
                }
            }
        }

        Map filterConfigs = getTomcatFilterConfigsMap(ctx);
        Map urlsByName = new HashMap();
        Map servletsByName = new HashMap();
        Map dispatchersByName = new HashMap();
        Map orderByName = new HashMap();

        Object fmaps = invokeNoArg(ctx, "findFilterMaps");
        if (fmaps != null && fmaps.getClass().isArray()) {
            int len = Array.getLength(fmaps);
            for (int i = 0; i < len; i++) {
                Object fm = Array.get(fmaps, i);
                if (fm == null) continue;
                String fname = strOrEmpty(invokeNoArg(fm, "getFilterName"));
                if (fname.length() == 0) continue;
                if (!orderByName.containsKey(fname)) {
                    orderByName.put(fname, new Integer(i));
                }
                appendUniqueStrings(urlsByName, fname, invokeNoArg(fm, "getURLPatterns"));
                appendUniqueStrings(servletsByName, fname, invokeNoArg(fm, "getServletNames"));
                appendUniqueStrings(dispatchersByName, fname, invokeNoArg(fm, "getDispatcherNames"));
            }
        }

        Set allNames = new HashSet();
        allNames.addAll(defsByName.keySet());
        if (filterConfigs != null) {
            Iterator it = filterConfigs.keySet().iterator();
            while (it.hasNext()) {
                Object k = it.next();
                if (k instanceof String) allNames.add(k);
            }
        }
        allNames.addAll(orderByName.keySet());

        ClassLoader ctxLoader = extractTomcatWebappLoader(ctx);
        int fallbackOrder = 1000;
        Iterator nit = allNames.iterator();
        while (nit.hasNext()) {
            String fname = (String) nit.next();
            Object fd = defsByName.get(fname);
            Object fc = filterConfigs != null ? filterConfigs.get(fname) : null;

            String clsName = fd != null ? strOrEmpty(invokeNoArg(fd, "getFilterClass")) : "";
            Object inst = null;
            if (fd != null) inst = invokeNoArg(fd, "getFilter");
            if (inst == null && fc != null) {
                inst = invokeNoArg(fc, "getFilter");
                if (inst == null) inst = getFieldValue(fc, "filter");
            }
            String instanceClass = inst != null ? inst.getClass().getName() : "";
            if (clsName.length() == 0) clsName = instanceClass;

            boolean asyncSup = fd != null && boolOrFalse(invokeNoArg(fd, "getAsyncSupported"));
            Map initParams = new LinkedHashMap();
            if (fd != null) {
                Object pmap = invokeNoArg(fd, "getParameterMap");
                if (pmap instanceof Map) {
                    Iterator pit = ((Map) pmap).entrySet().iterator();
                    while (pit.hasNext()) {
                        Map.Entry me = (Map.Entry) pit.next();
                        initParams.put(String.valueOf(me.getKey()), me.getValue() != null ? String.valueOf(me.getValue()) : "");
                    }
                }
            }

            List urls = listOrEmpty((List) urlsByName.get(fname));
            List servlets = listOrEmpty((List) servletsByName.get(fname));
            List dispatchers = listOrEmpty((List) dispatchersByName.get(fname));
            Integer ordObj = (Integer) orderByName.get(fname);
            int order = ordObj != null ? ordObj.intValue() : (fallbackOrder++);
            boolean declared = (fd != null);

            Class probeCls = inst != null ? inst.getClass() : loadClassQuiet(ctxLoader, clsName);
            String id = "filter:" + ctxPath + ":" + fname;

            out.add(serializeComponent(
                id, "filter", ctxPath, "context", fname, clsName, instanceClass, order,
                urls, servlets, dispatchers,
                probeCls != null ? collectInterfaces(probeCls) : new ArrayList(),
                initParams, -1, asyncSup, declared, false, "", probeCls
            ));
        }
    }

    private static void collectTomcatListeners(Object ctx, String ctxPath, List out) {
        Set declaredClasses = new HashSet();
        Object declArr = invokeNoArg(ctx, "findApplicationListeners");
        if (declArr != null && declArr.getClass().isArray()) {
            int len = Array.getLength(declArr);
            for (int i = 0; i < len; i++) {
                Object item = Array.get(declArr, i);
                if (item instanceof String) declaredClasses.add(item);
            }
        }

        collectTomcatListenerArray(invokeNoArg(ctx, "getApplicationEventListeners"), "event", ctxPath, declaredClasses, out);
        collectTomcatListenerArray(invokeNoArg(ctx, "getApplicationLifecycleListeners"), "lifecycle", ctxPath, declaredClasses, out);
    }

    private static void collectTomcatListenerArray(Object arr, String kind, String ctxPath, Set declaredClasses, List out) {
        if (arr == null || !arr.getClass().isArray()) return;
        int len = Array.getLength(arr);
        for (int i = 0; i < len; i++) {
            Object l = Array.get(arr, i);
            if (l == null) continue;
            Class lCls = l.getClass();
            String fqcn = lCls.getName();
            boolean declared = declaredClasses.contains(fqcn);
            String name = simpleClassName(fqcn);
            String id = "listener:" + ctxPath + ":" + kind + ":" + i + ":" + fqcn;
            out.add(serializeComponent(
                id, "listener", ctxPath, "context", name, fqcn, fqcn, i,
                new ArrayList(), new ArrayList(), new ArrayList(),
                collectInterfaces(lCls), new LinkedHashMap(), -1, false,
                declared, false, kind, lCls
            ));
        }
    }

    private static void collectJettyInventory(List contexts, String filterCtx, List ctxJsonList, List compJsonList) {
        for (int i = 0; i < contexts.size(); i++) {
            Object ctx = contexts.get(i);
            String ctxPath = normalizeCtxPath(strOrEmpty(invokeNoArg(ctx, "getContextPath")));
            String displayName = strOrEmpty(invokeNoArg(ctx, "getDisplayName"));
            String state = strOrEmpty(invokeNoArg(ctx, "getState"));

            StringBuffer csb = new StringBuffer();
            csb.append("{\"path\":");
            appendJsonStr(csb, ctxPath);
            csb.append(",\"doc_base\":\"\",\"state\":");
            appendJsonStr(csb, state);
            csb.append(",\"display_name\":");
            appendJsonStr(csb, displayName);
            csb.append('}');
            ctxJsonList.add(csb.toString());

            if (filterCtx.length() > 0 && !filterCtx.equals(ctxPath)) continue;

            // Event listeners
            Object listeners = invokeNoArg(ctx, "getEventListeners");
            if (listeners instanceof List) {
                List ll = (List) listeners;
                for (int k = 0; k < ll.size(); k++) {
                    Object l = ll.get(k);
                    if (l == null) continue;
                    Class c = l.getClass();
                    String fqcn = c.getName();
                    compJsonList.add(serializeComponent(
                        "listener:" + ctxPath + ":event:" + k + ":" + fqcn,
                        "listener", ctxPath, "context", simpleClassName(fqcn), fqcn, fqcn, k,
                        new ArrayList(), new ArrayList(), new ArrayList(),
                        collectInterfaces(c), new LinkedHashMap(), -1, false, true, false, "event", c
                    ));
                }
            }

            Object sh = invokeNoArg(ctx, "getServletHandler");
            if (sh == null) continue;

            // Jetty Servlets
            Map sMaps = new HashMap();
            Object smArr = invokeNoArg(sh, "getServletMappings");
            if (smArr != null && smArr.getClass().isArray()) {
                int slen = Array.getLength(smArr);
                for (int k = 0; k < slen; k++) {
                    Object m = Array.get(smArr, k);
                    String sn = strOrEmpty(invokeNoArg(m, "getServletName"));
                    appendUniqueStrings(sMaps, sn, invokeNoArg(m, "getPathSpecs"));
                }
            }
            Object servs = invokeNoArg(sh, "getServlets");
            if (servs != null && servs.getClass().isArray()) {
                int slen = Array.getLength(servs);
                for (int k = 0; k < slen; k++) {
                    Object h = Array.get(servs, k);
                    String name = strOrEmpty(invokeNoArg(h, "getName"));
                    String clsName = strOrEmpty(invokeNoArg(h, "getClassName"));
                    Object held = invokeNoArg(h, "getHeldClass");
                    Class probe = held instanceof Class ? (Class) held : null;
                    compJsonList.add(serializeComponent(
                        "servlet:" + ctxPath + ":" + name,
                        "servlet", ctxPath, "context", name, clsName, probe != null ? probe.getName() : "", k,
                        listOrEmpty((List) sMaps.get(name)), new ArrayList(), new ArrayList(),
                        probe != null ? collectInterfaces(probe) : new ArrayList(),
                        new LinkedHashMap(), intOrDefault(invokeNoArg(h, "getInitOrder"), -1),
                        boolOrFalse(invokeNoArg(h, "isAsyncSupported")), true, false, "", probe
                    ));
                }
            }

            // Jetty Filters
            Map fMaps = new HashMap();
            Map fServs = new HashMap();
            Map fOrd = new HashMap();
            Object fmArr = invokeNoArg(sh, "getFilterMappings");
            if (fmArr != null && fmArr.getClass().isArray()) {
                int flen = Array.getLength(fmArr);
                for (int k = 0; k < flen; k++) {
                    Object m = Array.get(fmArr, k);
                    String fn = strOrEmpty(invokeNoArg(m, "getFilterName"));
                    if (!fOrd.containsKey(fn)) fOrd.put(fn, new Integer(k));
                    appendUniqueStrings(fMaps, fn, invokeNoArg(m, "getPathSpecs"));
                    appendUniqueStrings(fServs, fn, invokeNoArg(m, "getServletNames"));
                }
            }
            Object filts = invokeNoArg(sh, "getFilters");
            if (filts != null && filts.getClass().isArray()) {
                int flen = Array.getLength(filts);
                for (int k = 0; k < flen; k++) {
                    Object h = Array.get(filts, k);
                    String name = strOrEmpty(invokeNoArg(h, "getName"));
                    String clsName = strOrEmpty(invokeNoArg(h, "getClassName"));
                    Object held = invokeNoArg(h, "getHeldClass");
                    Class probe = held instanceof Class ? (Class) held : null;
                    Integer ord = (Integer) fOrd.get(name);
                    compJsonList.add(serializeComponent(
                        "filter:" + ctxPath + ":" + name,
                        "filter", ctxPath, "context", name, clsName, probe != null ? probe.getName() : "",
                        ord != null ? ord.intValue() : (1000 + k),
                        listOrEmpty((List) fMaps.get(name)), listOrEmpty((List) fServs.get(name)), new ArrayList(),
                        probe != null ? collectInterfaces(probe) : new ArrayList(),
                        new LinkedHashMap(), -1, boolOrFalse(invokeNoArg(h, "isAsyncSupported")), true, false, "", probe
                    ));
                }
            }
        }
    }

    private static void collectUndertowInventory(List deployments, String filterCtx, List ctxJsonList, List compJsonList) {
        for (int i = 0; i < deployments.size(); i++) {
            Object dep = deployments.get(i);
            Object info = invokeNoArg(dep, "getDeploymentInfo");
            String ctxPath = normalizeCtxPath(strOrEmpty(invokeNoArg(info, "getContextPath")));
            String displayName = strOrEmpty(invokeNoArg(info, "getDisplayName"));

            StringBuffer csb = new StringBuffer();
            csb.append("{\"path\":");
            appendJsonStr(csb, ctxPath);
            csb.append(",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":");
            appendJsonStr(csb, displayName);
            csb.append('}');
            ctxJsonList.add(csb.toString());

            if (filterCtx.length() > 0 && !filterCtx.equals(ctxPath)) continue;

            // Servlets
            Object servlets = invokeNoArg(dep, "getServlets");
            Object managedServlets = invokeNoArg(servlets, "getManagedServlets");
            if (managedServlets instanceof Map) {
                int idx = 0;
                Iterator it = ((Map) managedServlets).entrySet().iterator();
                while (it.hasNext()) {
                    Map.Entry me = (Map.Entry) it.next();
                    String name = String.valueOf(me.getKey());
                    Object ms = me.getValue();
                    Object si = invokeNoArg(ms, "getServletInfo");
                    Object clsObj = invokeNoArg(si, "getServletClass");
                    Class probe = clsObj instanceof Class ? (Class) clsObj : null;
                    String fqcn = probe != null ? probe.getName() : "";
                    List urls = new ArrayList();
                    Object mappings = invokeNoArg(si, "getMappings");
                    if (mappings instanceof List) {
                        List ml = (List) mappings;
                        for (int k = 0; k < ml.size(); k++) urls.add(String.valueOf(ml.get(k)));
                    }
                    compJsonList.add(serializeComponent(
                        "servlet:" + ctxPath + ":" + name,
                        "servlet", ctxPath, "context", name, fqcn, fqcn, idx++,
                        urls, new ArrayList(), new ArrayList(),
                        probe != null ? collectInterfaces(probe) : new ArrayList(),
                        new LinkedHashMap(), intOrDefault(invokeNoArg(si, "getLoadOnStartup"), -1),
                        boolOrFalse(invokeNoArg(si, "isAsyncSupported")), true, false, "", probe
                    ));
                }
            }

            // Filters
            Object filters = invokeNoArg(dep, "getFilters");
            Object managedFilters = invokeNoArg(filters, "getManagedFilters");
            if (managedFilters instanceof Map) {
                int idx = 0;
                Iterator it = ((Map) managedFilters).entrySet().iterator();
                while (it.hasNext()) {
                    Map.Entry me = (Map.Entry) it.next();
                    String name = String.valueOf(me.getKey());
                    Object mf = me.getValue();
                    Object fi = invokeNoArg(mf, "getFilterInfo");
                    Object clsObj = invokeNoArg(fi, "getFilterClass");
                    Class probe = clsObj instanceof Class ? (Class) clsObj : null;
                    String fqcn = probe != null ? probe.getName() : "";
                    compJsonList.add(serializeComponent(
                        "filter:" + ctxPath + ":" + name,
                        "filter", ctxPath, "context", name, fqcn, fqcn, idx++,
                        new ArrayList(), new ArrayList(), new ArrayList(),
                        probe != null ? collectInterfaces(probe) : new ArrayList(),
                        new LinkedHashMap(), -1, boolOrFalse(invokeNoArg(fi, "isAsyncSupported")), true, false, "", probe
                    ));
                }
            }

            // Listeners
            Object lMgr = invokeNoArg(dep, "getApplicationListeners");
            Object allL = invokeNoArg(lMgr, "getAllListeners");
            if (allL instanceof List) {
                List ll = (List) allL;
                for (int k = 0; k < ll.size(); k++) {
                    Object ml = ll.get(k);
                    Object li = invokeNoArg(ml, "getListenerInfo");
                    Object clsObj = invokeNoArg(li, "getListenerClass");
                    Class probe = clsObj instanceof Class ? (Class) clsObj : null;
                    String fqcn = probe != null ? probe.getName() : "";
                    compJsonList.add(serializeComponent(
                        "listener:" + ctxPath + ":event:" + k + ":" + fqcn,
                        "listener", ctxPath, "context", simpleClassName(fqcn), fqcn, fqcn, k,
                        new ArrayList(), new ArrayList(), new ArrayList(),
                        probe != null ? collectInterfaces(probe) : new ArrayList(),
                        new LinkedHashMap(), -1, false, true, false, "event", probe
                    ));
                }
            }
        }
    }

    // ==================== Component Removal ====================

    private static String[] removeTomcatComponent(List env, String compType, String ctxPath,
                                                    String scope, String name, String clsName) {
        List engines = (List) env.get(2);
        List hosts = (List) env.get(3);
        List contexts = (List) env.get(4);

        if ("valve".equals(compType)) {
            List targets = new ArrayList();
            if ("engine".equals(scope)) {
                targets.addAll(engines);
            } else if ("host".equals(scope)) {
                for (int i = 0; i < hosts.size(); i++) {
                    Object h = hosts.get(i);
                    String hn = strOrEmpty(invokeNoArg(h, "getName"));
                    if (ctxPath.length() == 0 || "/".equals(ctxPath) || ctxPath.equals(hn) || ctxPath.equals("/" + hn)) {
                        targets.add(h);
                    }
                }
                if (targets.isEmpty()) targets.addAll(hosts);
            } else {
                Object ctx = findTomcatContext(contexts, ctxPath);
                if (ctx != null) targets.add(ctx);
                if (scope.length() == 0 && targets.isEmpty()) {
                    targets.addAll(contexts);
                    targets.addAll(hosts);
                    targets.addAll(engines);
                }
            }
            for (int i = 0; i < targets.size(); i++) {
                Object container = targets.get(i);
                Object pipeline = invokeNoArg(container, "getPipeline");
                if (pipeline == null) continue;
                Object basic = invokeNoArg(pipeline, "getBasic");
                Object valvesObj = invokeNoArg(pipeline, "getValves");
                if (valvesObj == null || !valvesObj.getClass().isArray()) continue;
                int len = Array.getLength(valvesObj);
                for (int k = 0; k < len; k++) {
                    Object v = Array.get(valvesObj, k);
                    if (v == null) continue;
                    String fqcn = v.getClass().getName();
                    boolean match = (clsName.length() > 0 && clsName.equals(fqcn))
                        || (clsName.length() == 0 && name.length() > 0 && (name.equals(fqcn) || name.equals(simpleClassName(fqcn))));
                    if (!match) continue;
                    if (v == basic || isBasicCatalinaValveClass(fqcn)) {
                        return new String[]{"cannot_remove_basic_valve", "basic container valve cannot be removed: " + fqcn};
                    }
                    Method rv = findMethod(pipeline.getClass(), "removeValve", null);
                    if (rv == null) {
                        return new String[]{"unsupported_operation", "pipeline.removeValve not found"};
                    }
                    try {
                        rv.invoke(pipeline, new Object[]{v});
                        return null;
                    } catch (Throwable t) {
                        return new String[]{"remove_failed", String.valueOf(t.getMessage())};
                    }
                }
            }
            return new String[]{"component_not_found", "valve not found: " + (clsName.length() > 0 ? clsName : name)};
        }

        Object ctx = findTomcatContext(contexts, ctxPath);
        if (ctx == null) {
            return new String[]{"component_not_found", "context not found: " + ctxPath};
        }

        if ("servlet".equals(compType)) {
            if (name.length() == 0) {
                return new String[]{"invalid_input", "servlet name is required"};
            }
            Object wrapper = invokeOneStringArg(ctx, "findChild", name);
            if (wrapper == null) {
                return new String[]{"component_not_found", "servlet not found: " + name};
            }
            if (clsName.length() > 0) {
                String actualCls = strOrEmpty(invokeNoArg(wrapper, "getServletClass"));
                Object inst = invokeNoArg(wrapper, "getServlet");
                String instCls = inst != null ? inst.getClass().getName() : "";
                if (!clsName.equals(actualCls) && !clsName.equals(instCls)) {
                    return new String[]{"component_not_found", "servlet class mismatch for " + name};
                }
            }
            Object smObj = invokeNoArg(ctx, "findServletMappings");
            if (smObj != null && smObj.getClass().isArray()) {
                Method findMap = findMethod(ctx.getClass(), "findServletMapping", new Class[]{String.class});
                Method remMap = findMethod(ctx.getClass(), "removeServletMapping", new Class[]{String.class});
                int len = Array.getLength(smObj);
                List toRemove = new ArrayList();
                for (int i = 0; i < len; i++) {
                    Object patObj = Array.get(smObj, i);
                    if (!(patObj instanceof String)) continue;
                    try {
                        Object target = findMap.invoke(ctx, new Object[]{patObj});
                        if (name.equals(target)) toRemove.add(patObj);
                    } catch (Throwable ignored) {}
                }
                for (int i = 0; i < toRemove.size(); i++) {
                    try {
                        if (remMap != null) remMap.invoke(ctx, new Object[]{toRemove.get(i)});
                    } catch (Throwable ignored) {}
                }
            }
            try {
                Object inst = invokeNoArg(wrapper, "getServlet");
                if (inst != null) {
                    Method dealloc = findMethod(wrapper.getClass(), "deallocate", null);
                    if (dealloc != null && dealloc.getParameterTypes().length == 1) {
                        dealloc.invoke(wrapper, new Object[]{inst});
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Method remChild = findSingleArgMethod(ctx.getClass(), "removeChild");
                if (remChild == null) {
                    return new String[]{"unsupported_operation", "context.removeChild not found"};
                }
                remChild.invoke(ctx, new Object[]{wrapper});
                return null;
            } catch (Throwable t) {
                return new String[]{"remove_failed", String.valueOf(t.getMessage())};
            }
        }

        if ("filter".equals(compType)) {
            if (name.length() == 0) {
                return new String[]{"invalid_input", "filter name is required"};
            }
            Object fdef = invokeOneStringArg(ctx, "findFilterDef", name);
            Map filterConfigs = getTomcatFilterConfigsMap(ctx);
            boolean inConfigs = filterConfigs != null && filterConfigs.containsKey(name);

            List matchingMaps = new ArrayList();
            Object fmaps = invokeNoArg(ctx, "findFilterMaps");
            if (fmaps != null && fmaps.getClass().isArray()) {
                int len = Array.getLength(fmaps);
                for (int i = 0; i < len; i++) {
                    Object fm = Array.get(fmaps, i);
                    if (fm != null && name.equals(strOrEmpty(invokeNoArg(fm, "getFilterName")))) {
                        matchingMaps.add(fm);
                    }
                }
            }

            if (fdef == null && !inConfigs && matchingMaps.isEmpty()) {
                return new String[]{"component_not_found", "filter not found: " + name};
            }

            // 1. Remove FilterMaps
            Method remMap = findSingleArgMethod(ctx.getClass(), "removeFilterMap");
            if (remMap != null) {
                for (int i = 0; i < matchingMaps.size(); i++) {
                    try {
                        remMap.invoke(ctx, new Object[]{matchingMaps.get(i)});
                    } catch (Throwable ignored) {}
                }
            }

            // 2. Remove FilterDef
            if (fdef != null) {
                Method remDef = findSingleArgMethod(ctx.getClass(), "removeFilterDef");
                if (remDef != null) {
                    try {
                        remDef.invoke(ctx, new Object[]{fdef});
                    } catch (Throwable ignored) {}
                }
            }

            // 3. Remove live ApplicationFilterConfig directly (avoids re-initializing unrelated filters)
            if (filterConfigs != null) {
                Object removedCfg = filterConfigs.remove(name);
                if (removedCfg != null) {
                    invokeNoArg(removedCfg, "release");
                }
            } else {
                invokeNoArg(ctx, "filterStart");
            }
            return null;
        }

        if ("listener".equals(compType)) {
            if (clsName.length() == 0 && name.length() == 0) {
                return new String[]{"invalid_input", "listener class_name is required"};
            }
            boolean removed = false;
            Object eventArr = invokeNoArg(ctx, "getApplicationEventListeners");
            Object[] eventRes = filterListenerArray(eventArr, clsName, name);
            if (((Boolean) eventRes[0]).booleanValue()) {
                Method setEvt = findSingleArgMethod(ctx.getClass(), "setApplicationEventListeners");
                if (setEvt != null) {
                    try {
                        setEvt.invoke(ctx, new Object[]{eventRes[1]});
                        removed = true;
                    } catch (Throwable t) {
                        return new String[]{"remove_failed", String.valueOf(t.getMessage())};
                    }
                }
            }
            Object lcArr = invokeNoArg(ctx, "getApplicationLifecycleListeners");
            Object[] lcRes = filterListenerArray(lcArr, clsName, name);
            if (((Boolean) lcRes[0]).booleanValue()) {
                Method setLc = findSingleArgMethod(ctx.getClass(), "setApplicationLifecycleListeners");
                if (setLc != null) {
                    try {
                        setLc.invoke(ctx, new Object[]{lcRes[1]});
                        removed = true;
                    } catch (Throwable t) {
                        return new String[]{"remove_failed", String.valueOf(t.getMessage())};
                    }
                }
            }
            if (clsName.length() > 0) {
                try {
                    Method remDecl = findMethod(ctx.getClass(), "removeApplicationListener", new Class[]{String.class});
                    if (remDecl != null) {
                        remDecl.invoke(ctx, new Object[]{clsName});
                    }
                } catch (Throwable ignored) {}
            }
            if (!removed) {
                return new String[]{"component_not_found", "listener not found: " + (clsName.length() > 0 ? clsName : name)};
            }
            return null;
        }

        return new String[]{"invalid_type", "unsupported type: " + compType};
    }

    private static Object[] filterListenerArray(Object arr, String clsName, String name) {
        if (arr == null || !arr.getClass().isArray()) {
            return new Object[]{Boolean.FALSE, null};
        }
        int len = Array.getLength(arr);
        List kept = new ArrayList();
        boolean removed = false;
        for (int i = 0; i < len; i++) {
            Object item = Array.get(arr, i);
            if (item == null) continue;
            String fqcn = item.getClass().getName();
            boolean match = (clsName.length() > 0 && clsName.equals(fqcn))
                || (clsName.length() == 0 && name.length() > 0 && (name.equals(fqcn) || name.equals(simpleClassName(fqcn))));
            if (match) {
                removed = true;
            } else {
                kept.add(item);
            }
        }
        if (!removed) {
            return new Object[]{Boolean.FALSE, null};
        }
        Object[] newArr = kept.toArray(new Object[kept.size()]);
        return new Object[]{Boolean.TRUE, newArr};
    }

    private static String[] removeJettyComponent(List env, String compType, String ctxPath, String name, String clsName) {
        List contexts = (List) env.get(4);
        Object ctx = null;
        for (int i = 0; i < contexts.size(); i++) {
            Object c = contexts.get(i);
            if (ctxPath.equals(normalizeCtxPath(strOrEmpty(invokeNoArg(c, "getContextPath"))))) {
                ctx = c;
                break;
            }
        }
        if (ctx == null) {
            return new String[]{"component_not_found", "jetty context not found: " + ctxPath};
        }
        if ("listener".equals(compType)) {
            Object listeners = invokeNoArg(ctx, "getEventListeners");
            if (listeners instanceof List) {
                List ll = (List) listeners;
                for (int i = 0; i < ll.size(); i++) {
                    Object l = ll.get(i);
                    if (l == null) continue;
                    String fqcn = l.getClass().getName();
                    if ((clsName.length() > 0 && clsName.equals(fqcn)) || (clsName.length() == 0 && name.equals(simpleClassName(fqcn)))) {
                        Method rm = findSingleArgMethod(ctx.getClass(), "removeEventListener");
                        if (rm != null) {
                            try {
                                rm.invoke(ctx, new Object[]{l});
                                return null;
                            } catch (Throwable t) {
                                return new String[]{"remove_failed", String.valueOf(t.getMessage())};
                            }
                        }
                    }
                }
            }
            return new String[]{"component_not_found", "listener not found"};
        }
        Object sh = invokeNoArg(ctx, "getServletHandler");
        if (sh == null) {
            return new String[]{"unsupported_operation", "jetty ServletHandler not found"};
        }
        if ("filter".equals(compType)) {
            Object filts = invokeNoArg(sh, "getFilters");
            if (filts != null && filts.getClass().isArray()) {
                List keepH = new ArrayList();
                boolean found = false;
                int len = Array.getLength(filts);
                for (int i = 0; i < len; i++) {
                    Object h = Array.get(filts, i);
                    if (name.equals(strOrEmpty(invokeNoArg(h, "getName")))) found = true;
                    else keepH.add(h);
                }
                if (!found) return new String[]{"component_not_found", "filter not found: " + name};
                Object fmaps = invokeNoArg(sh, "getFilterMappings");
                List keepM = new ArrayList();
                if (fmaps != null && fmaps.getClass().isArray()) {
                    int mlen = Array.getLength(fmaps);
                    for (int i = 0; i < mlen; i++) {
                        Object m = Array.get(fmaps, i);
                        if (!name.equals(strOrEmpty(invokeNoArg(m, "getFilterName")))) keepM.add(m);
                    }
                }
                try {
                    invokeSetTypedArray(sh, "setFilterMappings", fmaps.getClass().getComponentType(), keepM);
                    invokeSetTypedArray(sh, "setFilters", filts.getClass().getComponentType(), keepH);
                    return null;
                } catch (Throwable t) {
                    return new String[]{"remove_failed", String.valueOf(t.getMessage())};
                }
            }
        }
        if ("servlet".equals(compType)) {
            Object servs = invokeNoArg(sh, "getServlets");
            if (servs != null && servs.getClass().isArray()) {
                List keepH = new ArrayList();
                boolean found = false;
                int len = Array.getLength(servs);
                for (int i = 0; i < len; i++) {
                    Object h = Array.get(servs, i);
                    if (name.equals(strOrEmpty(invokeNoArg(h, "getName")))) found = true;
                    else keepH.add(h);
                }
                if (!found) return new String[]{"component_not_found", "servlet not found: " + name};
                Object smaps = invokeNoArg(sh, "getServletMappings");
                List keepM = new ArrayList();
                if (smaps != null && smaps.getClass().isArray()) {
                    int mlen = Array.getLength(smaps);
                    for (int i = 0; i < mlen; i++) {
                        Object m = Array.get(smaps, i);
                        if (!name.equals(strOrEmpty(invokeNoArg(m, "getServletName")))) keepM.add(m);
                    }
                }
                try {
                    invokeSetTypedArray(sh, "setServletMappings", smaps.getClass().getComponentType(), keepM);
                    invokeSetTypedArray(sh, "setServlets", servs.getClass().getComponentType(), keepH);
                    return null;
                } catch (Throwable t) {
                    return new String[]{"remove_failed", String.valueOf(t.getMessage())};
                }
            }
        }
        return new String[]{"unsupported_operation", "unsupported component type on jetty: " + compType};
    }

    private static void invokeSetTypedArray(Object target, String methodName, Class compClass, List items) throws Exception {
        Object typed = Array.newInstance(compClass, items.size());
        for (int i = 0; i < items.size(); i++) {
            Array.set(typed, i, items.get(i));
        }
        Method m = findMethod(target.getClass(), methodName, new Class[]{typed.getClass()});
        if (m == null) m = findSingleArgMethod(target.getClass(), methodName);
        if (m == null) throw new NoSuchMethodException(methodName);
        m.invoke(target, new Object[]{typed});
    }

    // ==================== Helpers ====================

    private static Object findTomcatContext(List contexts, String ctxPath) {
        String want = normalizeCtxPath(ctxPath);
        for (int i = 0; i < contexts.size(); i++) {
            Object c = contexts.get(i);
            String p = normalizeCtxPath(strOrEmpty(invokeNoArg(c, "getPath")));
            if (want.equals(p)) return c;
        }
        return null;
    }

    private static Map getTomcatFilterConfigsMap(Object ctx) {
        Object val = getFieldValue(ctx, "filterConfigs");
        if (val instanceof Map) return (Map) val;
        return null;
    }

    private static ClassLoader extractTomcatWebappLoader(Object ctx) {
        Object loader = invokeNoArg(ctx, "getLoader");
        if (loader != null) {
            Object cl = invokeNoArg(loader, "getClassLoader");
            if (cl instanceof ClassLoader) return (ClassLoader) cl;
        }
        return null;
    }

    private static boolean isBasicCatalinaValveClass(String fqcn) {
        String s = simpleClassName(fqcn);
        return "StandardEngineValve".equals(s)
            || "StandardHostValve".equals(s)
            || "StandardContextValve".equals(s)
            || "StandardWrapperValve".equals(s);
    }

    private static String serializeComponent(String id, String type, String contextPath, String scope,
                                             String name, String className, String instanceClass, int order,
                                             List urlPatterns, List servletNames, List dispatchers,
                                             List interfaces, Map initParams, int loadOnStartup,
                                             boolean asyncSupported, boolean declared, boolean isBasic,
                                             String listenerKind, Class probeCls) {
        String loaderName = "";
        String codeSource = "";
        boolean classOnDisk = false;
        if (probeCls != null) {
            try {
                ClassLoader cl = probeCls.getClassLoader();
                loaderName = cl != null ? cl.getClass().getName() : "Bootstrap";
            } catch (Throwable ignored) {}
            try {
                ProtectionDomain pd = probeCls.getProtectionDomain();
                if (pd != null) {
                    CodeSource cs = pd.getCodeSource();
                    if (cs != null && cs.getLocation() != null) {
                        codeSource = cs.getLocation().toString();
                    }
                }
            } catch (Throwable ignored) {}
            try {
                String resPath = probeCls.getName().replace('.', '/') + ".class";
                ClassLoader cl = probeCls.getClassLoader();
                URL res = cl != null ? cl.getResource(resPath) : ClassLoader.getSystemResource(resPath);
                classOnDisk = (res != null);
            } catch (Throwable ignored) {}
        } else if (className != null && className.length() > 0) {
            // Class configured declaratively but not yet instantiated/loaded in JVM
            classOnDisk = true;
        }

        StringBuffer sb = new StringBuffer(512);
        sb.append('{');
        sb.append("\"id\":"); appendJsonStr(sb, id);
        sb.append(",\"type\":"); appendJsonStr(sb, type);
        sb.append(",\"context_path\":"); appendJsonStr(sb, contextPath);
        sb.append(",\"scope\":"); appendJsonStr(sb, scope);
        sb.append(",\"name\":"); appendJsonStr(sb, name);
        sb.append(",\"class_name\":"); appendJsonStr(sb, className);
        sb.append(",\"instance_class\":"); appendJsonStr(sb, instanceClass);
        sb.append(",\"order\":").append(order);
        sb.append(",\"url_patterns\":"); appendJsonStrList(sb, urlPatterns);
        sb.append(",\"servlet_names\":"); appendJsonStrList(sb, servletNames);
        sb.append(",\"dispatchers\":"); appendJsonStrList(sb, dispatchers);
        sb.append(",\"interfaces\":"); appendJsonStrList(sb, interfaces);
        sb.append(",\"init_params\":"); appendJsonStrMap(sb, initParams);
        sb.append(",\"load_on_startup\":").append(loadOnStartup);
        sb.append(",\"async_supported\":").append(asyncSupported ? "true" : "false");
        sb.append(",\"declared\":").append(declared ? "true" : "false");
        sb.append(",\"is_basic\":").append(isBasic ? "true" : "false");
        sb.append(",\"listener_kind\":"); appendJsonStr(sb, listenerKind);
        sb.append(",\"class_loader\":"); appendJsonStr(sb, loaderName);
        sb.append(",\"code_source\":"); appendJsonStr(sb, codeSource);
        sb.append(",\"class_on_disk\":").append(classOnDisk ? "true" : "false");
        sb.append('}');
        return sb.toString();
    }

    private static List collectInterfaces(Class cls) {
        List out = new ArrayList();
        Set seen = new HashSet();
        Class cur = cls;
        int depth = 0;
        while (cur != null && depth < 12) {
            Class[] ifaces = cur.getInterfaces();
            for (int i = 0; i < ifaces.length; i++) {
                String n = ifaces[i].getName();
                if (!seen.contains(n)) {
                    seen.add(n);
                    out.add(n);
                }
            }
            cur = cur.getSuperclass();
            depth++;
        }
        return out;
    }

    private static void appendUniqueStrings(Map map, String key, Object arrOrList) {
        if (key == null || key.length() == 0 || arrOrList == null) return;
        List list = (List) map.get(key);
        if (list == null) {
            list = new ArrayList();
            map.put(key, list);
        }
        if (arrOrList.getClass().isArray()) {
            int len = Array.getLength(arrOrList);
            for (int i = 0; i < len; i++) {
                Object v = Array.get(arrOrList, i);
                if (v != null) {
                    String s = String.valueOf(v);
                    if (!list.contains(s)) list.add(s);
                }
            }
        } else if (arrOrList instanceof List) {
            List src = (List) arrOrList;
            for (int i = 0; i < src.size(); i++) {
                Object v = src.get(i);
                if (v != null) {
                    String s = String.valueOf(v);
                    if (!list.contains(s)) list.add(s);
                }
            }
        }
    }

    private static List listOrEmpty(List l) {
        return l != null ? l : new ArrayList();
    }

    private static void addUnique(Object obj, IdentityHashMap seen, List out) {
        if (obj != null && !seen.containsKey(obj)) {
            seen.put(obj, Boolean.TRUE);
            out.add(obj);
        }
    }

    private static String normalizeCtxPath(String p) {
        if (p == null) return "/";
        String s = p.trim();
        if (s.length() == 0) return "/";
        if (!s.startsWith("/")) s = "/" + s;
        while (s.length() > 1 && s.endsWith("/")) s = s.substring(0, s.length() - 1);
        return s;
    }

    private static String normalizeCtxFilter(String p) {
        if (p == null) return "";
        String s = p.trim();
        if (s.length() == 0) return "";
        return normalizeCtxPath(s);
    }

    private static String simpleClassName(String fqcn) {
        if (fqcn == null) return "";
        int idx = fqcn.lastIndexOf('.');
        return idx >= 0 ? fqcn.substring(idx + 1) : fqcn;
    }

    private static Class loadClassQuiet(ClassLoader cl, String name) {
        if (name == null || name.length() == 0) return null;
        try {
            if (cl != null) return Class.forName(name, false, cl);
            return Class.forName(name);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object invokeNoArg(Object target, String name) {
        if (target == null) return null;
        return invokeNoArg(target.getClass(), target, name);
    }

    private static Object invokeNoArg(Class cls, Object target, String name) {
        if (cls == null) return null;
        try {
            Method m = findMethod(cls, name, new Class[0]);
            if (m == null) return null;
            try { m.setAccessible(true); } catch (Throwable ignored) {}
            return m.invoke(target, new Object[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object invokeOneStringArg(Object target, String name, String arg) {
        if (target == null) return null;
        try {
            Method m = findMethod(target.getClass(), name, new Class[]{String.class});
            if (m == null) return null;
            try { m.setAccessible(true); } catch (Throwable ignored) {}
            return m.invoke(target, new Object[]{arg});
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Method findMethod(Class cls, String name, Class[] paramTypes) {
        Class cur = cls;
        int depth = 0;
        while (cur != null && depth < 16) {
            if (paramTypes != null) {
                try {
                    Method m = cur.getMethod(name, paramTypes);
                    try { m.setAccessible(true); } catch (Throwable ignored) {}
                    return m;
                } catch (Throwable ignored) {}
                try {
                    Method m = cur.getDeclaredMethod(name, paramTypes);
                    try { m.setAccessible(true); } catch (Throwable ignored) {}
                    return m;
                } catch (Throwable ignored) {}
            } else {
                Method[] ms = cur.getMethods();
                for (int i = 0; i < ms.length; i++) {
                    if (name.equals(ms[i].getName())) {
                        try { ms[i].setAccessible(true); } catch (Throwable ignored) {}
                        return ms[i];
                    }
                }
            }
            cur = cur.getSuperclass();
            depth++;
        }
        return null;
    }

    private static Method findSingleArgMethod(Class cls, String name) {
        Class cur = cls;
        int depth = 0;
        while (cur != null && depth < 16) {
            Method[] ms = cur.getMethods();
            for (int i = 0; i < ms.length; i++) {
                if (name.equals(ms[i].getName()) && ms[i].getParameterTypes().length == 1) {
                    try { ms[i].setAccessible(true); } catch (Throwable ignored) {}
                    return ms[i];
                }
            }
            cur = cur.getSuperclass();
            depth++;
        }
        return null;
    }

    private static Object getFieldValue(Object target, String name) {
        if (target == null) return null;
        Class cur = target.getClass();
        int depth = 0;
        while (cur != null && depth < 16) {
            // Never reflect private fields inside JDK named modules (java.* / javax.* / jdk.* / sun.*)
            String cname = cur.getName();
            if (cname.startsWith("java.") || cname.startsWith("jdk.") || cname.startsWith("sun.")) {
                break;
            }
            try {
                Field f = cur.getDeclaredField(name);
                try { f.setAccessible(true); } catch (Throwable ignored) {}
                return f.get(target);
            } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
            depth++;
        }
        return null;
    }

    private static String strOrEmpty(Object v) {
        return v != null ? String.valueOf(v) : "";
    }

    private static boolean boolOrFalse(Object v) {
        if (v instanceof Boolean) return ((Boolean) v).booleanValue();
        return false;
    }

    private static int intOrDefault(Object v, int def) {
        if (v instanceof Number) return ((Number) v).intValue();
        return def;
    }

    private static String argStr(Map args, String key, String def) {
        if (args == null) return def;
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            try { return new String((byte[]) v, "UTF-8"); } catch (Throwable ignored) {}
        }
        return String.valueOf(v);
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg != null ? msg : code);
    }

    private static byte[] toUtf8(String s) {
        try { return (s != null ? s : "").getBytes("UTF-8"); } catch (Throwable ignored) { return new byte[0]; }
    }

    private static byte[] gzip(byte[] raw) {
        try {
            ByteArrayOutputStream baos = new ByteArrayOutputStream(raw.length);
            GZIPOutputStream gz = new GZIPOutputStream(baos);
            gz.write(raw);
            gz.finish();
            gz.close();
            return baos.toByteArray();
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void appendJsonStr(StringBuffer sb, String s) {
        if (s == null) {
            sb.append("\"\"");
            return;
        }
        sb.append('"');
        int len = s.length();
        for (int i = 0; i < len; i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"':  sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\b': sb.append("\\b"); break;
                case '\f': sb.append("\\f"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (c < 0x20) {
                        String hex = Integer.toHexString(c);
                        sb.append("\\u");
                        for (int p = hex.length(); p < 4; p++) sb.append('0');
                        sb.append(hex);
                    } else {
                        sb.append(c);
                    }
            }
        }
        sb.append('"');
    }

    private static void appendJsonStrList(StringBuffer sb, List list) {
        sb.append('[');
        if (list != null) {
            for (int i = 0; i < list.size(); i++) {
                if (i > 0) sb.append(',');
                appendJsonStr(sb, String.valueOf(list.get(i)));
            }
        }
        sb.append(']');
    }

    private static void appendJsonStrMap(StringBuffer sb, Map map) {
        sb.append('{');
        if (map != null) {
            int i = 0;
            Iterator it = map.entrySet().iterator();
            while (it.hasNext()) {
                Map.Entry me = (Map.Entry) it.next();
                if (i > 0) sb.append(',');
                appendJsonStr(sb, String.valueOf(me.getKey()));
                sb.append(':');
                appendJsonStr(sb, me.getValue() != null ? String.valueOf(me.getValue()) : "");
                i++;
            }
        }
        sb.append('}');
    }
}
