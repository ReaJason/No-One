import java.lang.management.ManagementFactory;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Collection;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import javax.management.MBeanServer;
import javax.management.ObjectName;

public final class TomcatContainerPlugin {

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) { return true; }
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (!(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        dispatch((Map) ctx[1], (Map) ctx[2]);
        return true;
    }

    private static void dispatch(Map args, Map out) {
        String op = getArg(args, "a", "");
        if (op.length() == 0) op = getArg(args, "action", "list");
        try {
            List contexts = discoverContexts();
            if (contexts.isEmpty()) {
                putErr(out, "container_not_detected", "No active Apache Tomcat / Catalina contexts detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                String filterCtx = normFilterCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", ""))));
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(contexts, filterCtx, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, contexts, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverContexts() {
        List out = new ArrayList();
        Set seen = new HashSet();
        ClassLoader cl = Thread.currentThread().getContextClassLoader();
        collectFromLoader(cl, out, seen);
        collectFromLoader(TomcatContainerPlugin.class.getClassLoader(), out, seen);
        try {
            Class sf = loadCls("org.apache.catalina.ServerFactory", cl);
            if (sf != null) collectServer(sf.getMethod("getServer", new Class[0]).invoke(null, new Object[0]), out, seen);
        } catch (Throwable ignored) {}
        collectFromThreads(out, seen);
        collectFromJmx(out, seen);
        return out;
    }

    private static void collectFromLoader(ClassLoader start, List out, Set seen) {
        if (start == null) return;
        List q = new ArrayList();
        Set visited = new HashSet();
        q.add(start);
        for (int idx = 0; idx < q.size(); idx++) {
            ClassLoader cl = (ClassLoader) q.get(idx);
            if (cl == null || !visited.add(cl)) continue;
            Object ctx = extractLoaderCtx(cl);
            if (isCatCtx(ctx)) {
                addCtxAndSiblings(ctx, out, seen);
                return;
            }
            ClassLoader p = cl.getParent();
            if (p != null && !visited.contains(p)) q.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !visited.contains(d)) q.add(d);
        }
    }

    private static Object extractLoaderCtx(ClassLoader cl) {
        Object res = inv0(cl, "getResources");
        if (res == null) res = fld(cl, "resources");
        if (res != null) {
            Object c = inv0(res, "getContext");
            if (c == null) c = inv0(res, "getContainer");
            if (c == null) c = fld(res, "context");
            if (c == null) c = fld(res, "container");
            if (isCatCtx(c)) return c;
        }
        Object direct = inv0(cl, "getContext");
        if (direct == null) direct = fld(cl, "context");
        return isCatCtx(direct) ? direct : null;
    }

    private static void collectFromThreads(List out, Set seen) {
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { collectFromLoader(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
            String tn = t.getName();
            if (tn == null) continue;
            if (tn.indexOf("ContainerBackgroundProcessor") >= 0 || tn.indexOf("Catalina") >= 0 || tn.indexOf("StandardEngine") >= 0) {
                Object target = fld(t, "target");
                if (target == null) target = fld(t, "runnable");
                if (target != null) {
                    Object outer = fld(target, "this$0");
                    if (outer != null) walkContainer(outer, out, seen);
                }
            }
        }
    }

    private static void collectFromJmx(List out, Set seen) {
        List servers = new ArrayList();
        try { servers.add(ManagementFactory.getPlatformMBeanServer()); } catch (Throwable ignored) {}
        try {
            Class mf = Class.forName("javax.management.MBeanServerFactory");
            List found = (List) mf.getMethod("findMBeanServer", new Class[]{String.class}).invoke(null, new Object[]{null});
            if (found != null) {
                for (int i = 0; i < found.size(); i++) {
                    if (!servers.contains(found.get(i))) servers.add(found.get(i));
                }
            }
        } catch (Throwable ignored) {}
        String[] queries = new String[]{"*:j2eeType=WebModule,*", "*:type=Context,*", "*:type=Server,*"};
        for (int s = 0; s < servers.size(); s++) {
            MBeanServer mbs = (MBeanServer) servers.get(s);
            if (mbs == null) continue;
            for (int q = 0; q < queries.length; q++) {
                try {
                    Set names = mbs.queryNames(new ObjectName(queries[q]), null);
                    if (names == null) continue;
                    for (Iterator it = names.iterator(); it.hasNext();) {
                        Object res = unwrapMBean(mbs, (ObjectName) it.next());
                        if (isCatCtx(res)) addCtxAndSiblings(res, out, seen);
                        else if (res != null) collectServer(res, out, seen);
                    }
                } catch (Throwable ignored) {}
            }
        }
    }

    private static Object unwrapMBean(MBeanServer mbs, ObjectName name) {
        try {
            Object d = fld(mbs, "mbsInterceptor");
            if (d == null) d = mbs;
            Object repo = fld(d, "repository");
            if (repo != null) {
                Object domainMap = fld(repo, "domainTb");
                if (domainMap instanceof Map) {
                    Object tbl = ((Map) domainMap).get(name.getDomain());
                    if (tbl instanceof Map) {
                        Object named = ((Map) tbl).get(name.getCanonicalKeyPropertyListString());
                        Object obj = named != null ? fld(named, "object") : null;
                        Object mr = obj != null ? fld(obj, "resource") : null;
                        if (mr == null && obj != null) mr = inv0(obj, "getManagedResource");
                        if (mr != null) return mr;
                    }
                }
            }
        } catch (Throwable ignored) {}
        try { return mbs.getAttribute(name, "managedResource"); } catch (Throwable ignored) { return null; }
    }

    private static void collectServer(Object server, List out, Set seen) {
        if (server == null) return;
        if (hasInterface(server.getClass(), "org.apache.catalina.Engine")) {
            walkContainer(server, out, seen);
            return;
        }
        Object svcs = inv0(server, "findServices");
        if (svcs != null && svcs.getClass().isArray()) {
            int n = Array.getLength(svcs);
            for (int i = 0; i < n; i++) {
                Object svc = Array.get(svcs, i);
                Object eng = inv0(svc, "getContainer");
                if (eng == null) eng = fld(svc, "container");
                if (eng == null) eng = fld(svc, "engine");
                walkContainer(eng, out, seen);
            }
        }
    }

    private static void addCtxAndSiblings(Object ctx, List out, Set seen) {
        addUnique(ctx, out, seen);
        Object host = inv0(ctx, "getParent");
        if (host != null) {
            Object engine = inv0(host, "getParent");
            if (engine != null) walkContainer(engine, out, seen);
            else walkContainer(host, out, seen);
        }
    }

    private static void walkContainer(Object container, List out, Set seen) {
        if (container == null) return;
        if (isCatCtx(container)) {
            addUnique(container, out, seen);
            return;
        }
        Object ch = inv0(container, "findChildren");
        if (ch != null && ch.getClass().isArray()) {
            int n = Array.getLength(ch);
            for (int i = 0; i < n; i++) walkContainer(Array.get(ch, i), out, seen);
            return;
        }
        Object map = fld(container, "children");
        if (map instanceof Map) {
            for (Iterator it = ((Map) map).values().iterator(); it.hasNext();) {
                walkContainer(it.next(), out, seen);
            }
        }
    }

    private static boolean isCatCtx(Object o) {
        return o != null && hasInterface(o.getClass(), "org.apache.catalina.Context");
    }

    private static void handleRemove(Map args, Map out, List contexts, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String ctxPath = normCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", "/"))));
        String scope = getArg(args, "sc", getArg(args, "scope", "context"));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String filterCtx = normFilterCtx(getArg(args, "fc", getArg(args, "fctx", getArg(args, "filter_context_path", ""))));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        Object targetCtx = findTargetCtx(contexts, ctxPath, scope);
        if (targetCtx == null) {
            putErr(out, "context_not_found", "Context not found: " + ctxPath);
            return;
        }
        String[] err = new String[2];
        boolean ok;
        if ("valve".equals(type)) ok = removeValve(contexts, targetCtx, scope, name, clsName, force, active, err);
        else if ("filter".equals(type)) ok = removeFilter(targetCtx, name, clsName, false, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(targetCtx, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(targetCtx, name, clsName, force, active, err);
        else if ("websocket".equals(type)) {
            ok = removeJsrWs(targetCtx, name, clsName, force, active, err);
            if (!ok && err[0] == null) ok = removeFilter(targetCtx, name, clsName, true, force, active, err);
        } else {
            putErr(out, "invalid_type", "Unsupported Tomcat component type: " + type);
            return;
        }
        if (!ok) {
            putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : ("Target " + type + " not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(contexts, filterCtx, true, true, active)));
    }

    private static String buildSnapshot(List contexts, String filterCtx, boolean includeRemoved, boolean removed, Set active) {
        String serverInfo = detectServerInfo(contexts);
        StringBuilder ctxJson = new StringBuilder(256);
        StringBuilder compJson = new StringBuilder(4096);
        int ctxCount = 0;
        int[] compCount = new int[]{0};
        Set visitedScopes = new HashSet();

        for (int i = 0; i < contexts.size(); i++) {
            Object ctx = contexts.get(i);
            String path = ctxPath(ctx);
            if (filterCtx.length() > 0 && !filterCtx.equals(path)) continue;
            if (ctxCount++ > 0) ctxJson.append(',');
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":").append(js(str(inv0(ctx, "getDocBase"))))
                    .append(",\"state\":").append(js(ctxState(ctx)))
                    .append(",\"display_name\":").append(js(str(inv0(ctx, "getDisplayName"))))
                    ;
            appendCtxMeta(ctxJson, ctx);
            ctxJson.append('}');

            Object host = inv0(ctx, "getParent");
            Object engine = host != null ? inv0(host, "getParent") : null;
            if (filterCtx.length() == 0 && engine != null && visitedScopes.add("engine:" + System.identityHashCode(engine))) {
                appendValves(compJson, compCount, engine, "/", "engine", active);
            }
            if (filterCtx.length() == 0 && host != null && visitedScopes.add("host:" + System.identityHashCode(host))) {
                appendValves(compJson, compCount, host, "/", "host", active);
            }
            appendValves(compJson, compCount, ctx, path, "context", active);
            appendServlets(compJson, compCount, ctx, path, active);
            appendFilters(compJson, compCount, ctx, path, active);
            appendListeners(compJson, compCount, ctx, path, active);
            appendJsrWebSockets(compJson, compCount, ctx, path, active);
        }

        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"tomcat\",\"server_info\":").append(js(serverInfo));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendValves(StringBuilder sb, int[] cnt, Object container, String path, String scope, Set active) {
        Object pipe = inv0(container, "getPipeline");
        if (pipe == null) return;
        Object basic = inv0(pipe, "getBasic");
        Object arr = inv0(pipe, "getValves");
        if (arr == null || !arr.getClass().isArray()) return;
        int n = Array.getLength(arr);
        for (int i = 0; i < n; i++) {
            Object v = Array.get(arr, i);
            if (v == null) continue;
            Class vc = v.getClass();
            appendComp(sb, cnt, "valve", path, scope, simpleName(vc.getName()) + "#" + i,
                    vc.getName(), vc.getName(), i, null, null, null, null, -1,
                    boolVal(inv0(v, "isAsyncSupported")), true, v == basic, "", vc, active);
        }
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Map mapByServlet = new HashMap();
        Object pats = inv0(ctx, "findServletMappings");
        if (pats != null && pats.getClass().isArray()) {
            int pn = Array.getLength(pats);
            for (int i = 0; i < pn; i++) {
                String pat = str(Array.get(pats, i));
                String sn = str(inv1(ctx, "findServletMapping", String.class, pat));
                if (sn.length() > 0) addMapList(mapByServlet, sn, pat);
            }
        }
        Object ch = inv0(ctx, "findChildren");
        if (ch == null || !ch.getClass().isArray()) return;
        int n = Array.getLength(ch);
        for (int i = 0; i < n; i++) {
            Object w = Array.get(ch, i);
            if (w == null) continue;
            String name = str(inv0(w, "getName"));
            String clsName = str(inv0(w, "getServletClass"));
            Object inst = fld(w, "instance");
            if (inst == null && intVal(inv0(w, "getLoadOnStartup"), -1) >= 0) inst = inv0(w, "getServlet");
            Class targetCls = inst != null ? inst.getClass() : loadCtxCls(ctx, clsName);
            if (clsName.length() == 0 && targetCls != null) clsName = targetCls.getName();
            String instCls = inst != null ? inst.getClass().getName() : "";
            Map params = readParams(w, "findInitParameters", "findInitParameter");
            appendComp(sb, cnt, "servlet", path, "context", name, clsName, instCls, i,
                    (List) mapByServlet.get(name), null, null, params,
                    intVal(inv0(w, "getLoadOnStartup"), -1), boolVal(inv0(w, "isAsyncSupported")),
                    true, false, "", targetCls, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Map defsByName = new LinkedHashMap();
        Object defs = inv0(ctx, "findFilterDefs");
        if (defs != null && defs.getClass().isArray()) {
            int dn = Array.getLength(defs);
            for (int i = 0; i < dn; i++) {
                Object d = Array.get(defs, i);
                String fn = str(inv0(d, "getFilterName"));
                if (fn.length() > 0) defsByName.put(fn, d);
            }
        }
        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        Map dispByName = new HashMap();
        List ordered = new ArrayList();
        Object maps = inv0(ctx, "findFilterMaps");
        if (maps != null && maps.getClass().isArray()) {
            int mn = Array.getLength(maps);
            for (int i = 0; i < mn; i++) {
                Object fm = Array.get(maps, i);
                String fn = str(inv0(fm, "getFilterName"));
                if (fn.length() == 0) continue;
                if (!ordered.contains(fn)) ordered.add(fn);
                collectStrArr(inv0(fm, "getURLPatterns"), urlsByName, fn);
                String singleUrl = str(inv0(fm, "getURLPattern"));
                if (singleUrl.length() > 0) addMapList(urlsByName, fn, singleUrl);
                collectStrArr(inv0(fm, "getServletNames"), svlsByName, fn);
                String singleSvl = str(inv0(fm, "getServletName"));
                if (singleSvl.length() > 0) addMapList(svlsByName, fn, singleSvl);
                collectStrArr(inv0(fm, "getDispatcherNames"), dispByName, fn);
            }
        }
        Map cfgs = new HashMap();
        Object rawCfgs = fld(ctx, "filterConfigs");
        if (rawCfgs instanceof Map) cfgs.putAll((Map) rawCfgs);
        for (Iterator it = defsByName.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (!ordered.contains(k)) ordered.add(k);
        }
        for (Iterator it = cfgs.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (k != null && !ordered.contains(String.valueOf(k))) ordered.add(String.valueOf(k));
        }

        for (int i = 0; i < ordered.size(); i++) {
            String fn = (String) ordered.get(i);
            Object def = defsByName.get(fn);
            Object cfg = cfgs.get(fn);
            if (cfg == null) cfg = inv1(ctx, "findFilterConfig", String.class, fn);
            Object inst = def != null ? inv0(def, "getFilter") : null;
            if (inst == null && cfg != null) {
                inst = fld(cfg, "filter");
                if (inst == null) inst = inv0(cfg, "getFilter");
            }
            if (def == null && cfg != null) def = fld(cfg, "filterDef");
            String clsName = def != null ? str(inv0(def, "getFilterClass")) : "";
            Class targetCls = inst != null ? inst.getClass() : loadCtxCls(ctx, clsName);
            if (clsName.length() == 0 && targetCls != null) clsName = targetCls.getName();
            String instCls = inst != null ? inst.getClass().getName() : "";
            Map params = null;
            if (def != null) {
                Object pm = inv0(def, "getParameterMap");
                if (pm instanceof Map) params = (Map) pm;
            }
            boolean async = def != null && ("true".equalsIgnoreCase(str(inv0(def, "getAsyncSupported"))) || boolVal(fld(def, "asyncSupported")));
            String compType = isRawWs(targetCls) ? "websocket" : "filter";
            appendComp(sb, cnt, compType, path, "context", fn, clsName, instCls, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), (List) dispByName.get(fn),
                    params, -1, async, defsByName.containsKey(fn), false, "", targetCls, active);
        }
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Set declared = new HashSet();
        Object decArr = inv0(ctx, "findApplicationListeners");
        if (decArr != null && decArr.getClass().isArray()) {
            int dn = Array.getLength(decArr);
            for (int i = 0; i < dn; i++) {
                String cn = str(Array.get(decArr, i));
                if (cn.length() > 0) declared.add(cn);
            }
        }
        Set seenInst = new HashSet();
        int idx = 0;
        idx = emitListenerList(sb, cnt, ctx, path, toObjList(inv0(ctx, "getApplicationEventListeners")), "event", declared, seenInst, idx, active);
        emitListenerList(sb, cnt, ctx, path, toObjList(inv0(ctx, "getApplicationLifecycleListeners")), "lifecycle", declared, seenInst, idx, active);
    }

    private static int emitListenerList(StringBuilder sb, int[] cnt, Object ctx, String path, List list, String kind, Set declared, Set seen, int idx, Set active) {
        for (int i = 0; i < list.size(); i++) {
            Object l = list.get(i);
            if (l == null || !seen.add(new Integer(System.identityHashCode(l)))) continue;
            Class lc = l.getClass();
            String cn = lc.getName();
            appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                    null, null, null, null, -1, false, declared.contains(cn), false, kind, lc, active);
        }
        return idx;
    }

    private static void appendJsrWebSockets(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) return;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return;
        int idx = 0;
        String[] mapFields = new String[]{"configExactMatchMap", "configTemplateMatchMap", "endpoints"};
        Set seenEp = new HashSet();
        for (int f = 0; f < mapFields.length; f++) {
            Object m = fld(wsCont, mapFields[f]);
            if (!(m instanceof Map)) continue;
            for (Iterator it = ((Map) m).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object val = e.getValue();
                if (val == null) continue;
                Object cfg = inv0(val, "getConfig");
                if (cfg == null) cfg = val;
                Class epCls = (Class) inv0(cfg, "getEndpointClass");
                String wsPath = str(inv0(cfg, "getPath"));
                if (wsPath.length() == 0 && e.getKey() != null) wsPath = String.valueOf(e.getKey());
                if (epCls == null && wsPath.length() == 0) continue;
                String cn = epCls != null ? epCls.getName() : cfg.getClass().getName();
                String key = wsPath + "|" + cn;
                if (!seenEp.add(key)) continue;
                List urls = new ArrayList(1);
                if (wsPath.length() > 0) urls.add(wsPath);
                appendComp(sb, cnt, "websocket", path, "context", wsPath.length() > 0 ? wsPath : cn,
                        cn, cn, idx++, urls, null, null, null, -1, true, true, false, "", epCls != null ? epCls : cfg.getClass(), active);
            }
        }
    }

    private static boolean removeValve(List contexts, Object targetCtx, String scope, String name, String clsName, boolean force, Set active, String[] err) {
        Object container = resolveScopeContainer(contexts, targetCtx, scope);
        if (container == null) { err[0] = "component_not_found"; err[1] = "Valve scope container not found"; return false; }
        Object pipe = inv0(container, "getPipeline");
        if (pipe == null) return false;
        Object basic = inv0(pipe, "getBasic");
        Object arr = inv0(pipe, "getValves");
        if (arr == null || !arr.getClass().isArray()) return false;
        int n = Array.getLength(arr);
        for (int i = 0; i < n; i++) {
            Object v = Array.get(arr, i);
            if (v == null) continue;
            String vn = simpleName(v.getClass().getName()) + "#" + i;
            String vc = v.getClass().getName();
            if (!matches(name, clsName, vn, vc, vc)) continue;
            if (v == basic) {
                err[0] = "cannot_remove_basic_valve";
                err[1] = "Basic pipeline valve cannot be removed: " + vc;
                return false;
            }
            if (!force && isActive(vc, vc, active)) {
                err[0] = "cannot_remove_active_endpoint";
                err[1] = "Refusing to remove active endpoint valve without force=true: " + vc;
                return false;
            }
            Class valveIf = loadCls("org.apache.catalina.Valve", pipe.getClass().getClassLoader());
            if (valveIf != null) inv1(pipe, "removeValve", valveIf, v);
            return true;
        }
        return false;
    }

    private static boolean removeFilter(Object ctx, String name, String clsName, boolean rawWsOnly, boolean force, Set active, String[] err) {
        Object defs = inv0(ctx, "findFilterDefs");
        Map cfgs = (fld(ctx, "filterConfigs") instanceof Map) ? (Map) fld(ctx, "filterConfigs") : null;
        String targetName = null;
        Object targetDef = null;
        Object targetCfg = null;
        String targetClsName = "";
        Class targetCls = null;

        if (defs != null && defs.getClass().isArray()) {
            int dn = Array.getLength(defs);
            for (int i = 0; i < dn; i++) {
                Object d = Array.get(defs, i);
                String fn = str(inv0(d, "getFilterName"));
                String fc = str(inv0(d, "getFilterClass"));
                Object inst = inv0(d, "getFilter");
                Object cfg = cfgs != null ? cfgs.get(fn) : null;
                if (inst == null && cfg != null) inst = fld(cfg, "filter");
                String ic = inst != null ? inst.getClass().getName() : "";
                Class tc = inst != null ? inst.getClass() : loadCtxCls(ctx, fc);
                if (rawWsOnly && !isRawWs(tc)) continue;
                if (matches(name, clsName, fn, fc, ic)) {
                    targetName = fn;
                    targetDef = d;
                    targetCfg = cfg;
                    targetClsName = fc.length() > 0 ? fc : ic;
                    targetCls = tc;
                    break;
                }
            }
        }
        if (targetName == null && cfgs != null) {
            for (Iterator it = cfgs.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String fn = String.valueOf(e.getKey());
                Object cfg = e.getValue();
                Object inst = cfg != null ? fld(cfg, "filter") : null;
                String ic = inst != null ? inst.getClass().getName() : "";
                Class tc = inst != null ? inst.getClass() : null;
                if (rawWsOnly && !isRawWs(tc)) continue;
                if (matches(name, clsName, fn, ic, ic)) {
                    targetName = fn;
                    targetCfg = cfg;
                    targetClsName = ic;
                    targetCls = tc;
                    break;
                }
            }
        }
        if (targetName == null) return false;
        String icName = targetCls != null ? targetCls.getName() : targetClsName;
        if (!force && isActive(targetClsName, icName, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active endpoint filter without force=true: " + targetName;
            return false;
        }
        Object lock = fld(ctx, "filterDefs");
        if (lock == null) lock = ctx;
        synchronized (lock) {
            Object maps = inv0(ctx, "findFilterMaps");
            if (maps != null && maps.getClass().isArray()) {
                int mn = Array.getLength(maps);
                for (int i = 0; i < mn; i++) {
                    Object fm = Array.get(maps, i);
                    if (targetName.equals(str(inv0(fm, "getFilterName")))) {
                        inv1ByName(ctx, "removeFilterMap", fm);
                    }
                }
            }
            if (targetDef != null) inv1ByName(ctx, "removeFilterDef", targetDef);
            else if (lock instanceof Map) ((Map) lock).remove(targetName);
            if (cfgs != null) cfgs.remove(targetName);
        }
        if (targetCfg != null) inv0(targetCfg, "release");
        return true;
    }

    private static boolean removeServlet(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object ch = inv0(ctx, "findChildren");
        if (ch == null || !ch.getClass().isArray()) return false;
        int n = Array.getLength(ch);
        for (int i = 0; i < n; i++) {
            Object w = Array.get(ch, i);
            if (w == null) continue;
            String sn = str(inv0(w, "getName"));
            String sc = str(inv0(w, "getServletClass"));
            Object inst = fld(w, "instance");
            String ic = inst != null ? inst.getClass().getName() : "";
            if (!matches(name, clsName, sn, sc, ic)) continue;
            if (!force && isActive(sc, ic, active)) {
                err[0] = "cannot_remove_active_endpoint";
                err[1] = "Refusing to remove active endpoint servlet without force=true: " + sn;
                return false;
            }
            Object pats = inv0(ctx, "findServletMappings");
            if (pats != null && pats.getClass().isArray()) {
                int pn = Array.getLength(pats);
                for (int j = 0; j < pn; j++) {
                    String pat = str(Array.get(pats, j));
                    if (sn.equals(str(inv1(ctx, "findServletMapping", String.class, pat)))) {
                        inv1(ctx, "removeServletMapping", String.class, pat);
                    }
                }
            }
            inv1ByName(ctx, "removeChild", w);
            inv0(w, "unload");
            inv0(w, "stop");
            inv0(w, "destroy");
            return true;
        }
        return false;
    }

    private static boolean removeListener(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        boolean removed = false;
        removed = removeFromListenerSlot(ctx, "getApplicationEventListeners", "setApplicationEventListeners", "applicationEventListenersObjects", "applicationEventListenersList", name, clsName, force, active, err) || removed;
        if (err[0] != null) return false;
        removed = removeFromListenerSlot(ctx, "getApplicationLifecycleListeners", "setApplicationLifecycleListeners", "applicationLifecycleListenersObjects", null, name, clsName, force, active, err) || removed;
        if (err[0] != null) return false;
        if (removed && clsName.length() > 0) inv1(ctx, "removeApplicationListener", String.class, clsName);
        return removed;
    }

    private static boolean removeFromListenerSlot(Object ctx, String getter, String setter, String arrField, String listField, String name, String clsName, boolean force, Set active, String[] err) {
        List cur = toObjList(inv0(ctx, getter));
        if (cur.isEmpty()) return false;
        List kept = new ArrayList();
        boolean removed = false;
        for (int i = 0; i < cur.size(); i++) {
            Object l = cur.get(i);
            if (l == null) continue;
            String cn = l.getClass().getName();
            String ln = cn + "#" + i;
            if (!removed && matches(name, clsName, ln, cn, cn)) {
                if (!force && isActive(cn, cn, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active endpoint listener without force=true: " + cn;
                    return false;
                }
                removed = true;
                inv1(ctx, "removeApplicationListener", String.class, cn);
                continue;
            }
            kept.add(l);
        }
        if (!removed) return false;
        Object newArr = kept.toArray(new Object[kept.size()]);
        boolean ok = false; try { Method m = ctx.getClass().getMethod(setter, new Class[]{Object[].class}); m.setAccessible(true); m.invoke(ctx, new Object[]{newArr}); ok = true; } catch (Throwable ignored) {} if (!ok && arrField != null) {
            setFld(ctx, arrField, newArr);
        }
        if (listField != null) {
            Object lf = fld(ctx, listField);
            if (lf instanceof List) {
                try {
                    ((List) lf).clear();
                    ((List) lf).addAll(kept);
                } catch (Throwable ignored) {}
            }
        }
        return true;
    }

    private static boolean removeJsrWs(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) return false;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return false;
        boolean removed = false;
        String[] mapFields = new String[]{"configExactMatchMap", "configTemplateMatchMap", "endpoints"};
        for (int f = 0; f < mapFields.length; f++) {
            Object m = fld(wsCont, mapFields[f]);
            if (!(m instanceof Map)) continue;
            Map map = (Map) m;
            List rmKeys = new ArrayList();
            for (Iterator it = map.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object val = e.getValue();
                Object cfg = val != null ? inv0(val, "getConfig") : null;
                if (cfg == null) cfg = val;
                if (cfg == null) continue;
                Class epCls = (Class) inv0(cfg, "getEndpointClass");
                String cn = epCls != null ? epCls.getName() : cfg.getClass().getName();
                String wsPath = str(inv0(cfg, "getPath"));
                if (wsPath.length() == 0 && e.getKey() != null) wsPath = String.valueOf(e.getKey());
                if (matches(name, clsName, wsPath, cn, cn)) {
                    if (!force && isActive(cn, cn, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active WebSocket endpoint without force=true: " + cn;
                        return false;
                    }
                    rmKeys.add(e.getKey());
                }
            }
            for (int k = 0; k < rmKeys.size(); k++) {
                map.remove(rmKeys.get(k));
                removed = true;
            }
        }
        return removed;
    }

    private static Object findTargetCtx(List contexts, String ctxPath, String scope) {
        if (("engine".equals(scope) || "host".equals(scope)) && !contexts.isEmpty()) {
            for (int i = 0; i < contexts.size(); i++) {
                Object c = contexts.get(i);
                if (ctxPath.equals(ctxPath(c))) return c;
            }
            return contexts.get(0);
        }
        for (int i = 0; i < contexts.size(); i++) {
            Object c = contexts.get(i);
            if (ctxPath.equals(ctxPath(c))) return c;
        }
        return null;
    }

    private static Object resolveScopeContainer(List contexts, Object targetCtx, String scope) {
        if ("context".equals(scope) || scope.length() == 0) return targetCtx;
        Object host = inv0(targetCtx, "getParent");
        if ("host".equals(scope)) return host;
        if ("engine".equals(scope)) return host != null ? inv0(host, "getParent") : null;
        return null;
    }

    private static String detectServerInfo(List contexts) {
        ClassLoader cl = !contexts.isEmpty() ? contexts.get(0).getClass().getClassLoader() : TomcatContainerPlugin.class.getClassLoader();
        try {
            Class si = loadCls("org.apache.catalina.util.ServerInfo", cl);
            if (si != null) {
                String info = str(si.getMethod("getServerInfo", new Class[0]).invoke(null, new Object[0]));
                if (info.length() > 0) return info;
            }
        } catch (Throwable ignored) {}
        return "Apache Tomcat";
    }

    private static String ctxPath(Object ctx) {
        return normCtx(str(inv0(ctx, "getPath")));
    }

    private static String ctxState(Object ctx) {
        String s = str(inv0(ctx, "getStateName"));
        if (s.length() > 0) return s;
        Object avail = inv0(ctx, "getAvailable");
        return (avail instanceof Boolean) ? (((Boolean) avail).booleanValue() ? "AVAILABLE" : "STOPPED") : "ACTIVE";
    }

    private static Class loadCtxCls(Object ctx, String name) {
        if (name == null || name.length() == 0) return null;
        Object loader = inv0(ctx, "getLoader");
        ClassLoader cl = loader != null ? (ClassLoader) inv0(loader, "getClassLoader") : null;
        if (cl == null) {
            Object sc = inv0(ctx, "getServletContext");
            if (sc != null) cl = (ClassLoader) inv0(sc, "getClassLoader");
        }
        return loadCls(name, cl);
    }

    private static Map readParams(Object target, String namesMethod, String valMethod) {
        Object names = inv0(target, namesMethod);
        if (names == null || !names.getClass().isArray()) return null;
        int n = Array.getLength(names);
        if (n == 0) return null;
        Map out = new LinkedHashMap();
        for (int i = 0; i < n && out.size() < 128; i++) {
            String k = str(Array.get(names, i));
            if (k.length() > 0) out.put(k, lim1k(inv1(target, valMethod, String.class, k)));
        }
        return out;
    }

    private static boolean isRawWs(Class cls) {
        if (cls == null) return false;
        try { cls.getMethod("onReadBinary", new Class[]{Object.class, byte[].class}); return true; }
        catch (Throwable ignored) {}
        try {
            ClassLoader cl = cls.getClassLoader();
            if (cl != null) { Class.forName(cls.getName() + "$RawWsHelper", false, cl); return true; }
        } catch (Throwable ignored) {}
        return false;
    }

    private static void appendComp(
            StringBuilder sb, int[] cnt, String type, String ctxPath, String scope,
            String name, String clsName, String instCls, int order,
            List urls, List svls, List disps, Map params,
            int loadOnStartup, boolean async, boolean declared, boolean basic,
            String listenerKind, Class targetCls, Set active) {
        if (cnt[0]++ > 0) sb.append(',');
        String effCls = instCls.length() > 0 ? instCls : clsName;
        String[] origin = inspectOrigin(targetCls, effCls);
        List ifaces = inspectIfaces(targetCls);
        boolean isAct = isActive(clsName, instCls, active);
        sb.append("{\"type\":").append(js(type))
                .append(",\"context_path\":").append(js(ctxPath))
                .append(",\"scope\":").append(js(scope))
                .append(",\"name\":").append(js(name))
                .append(",\"class_name\":").append(js(clsName));
        if (instCls.length() > 0) sb.append(",\"instance_class\":").append(js(instCls));
        sb.append(",\"order\":").append(order);
        if (urls != null && !urls.isEmpty()) { sb.append(",\"url_patterns\":"); jarr(sb, urls); }
        if (svls != null && !svls.isEmpty()) { sb.append(",\"servlet_names\":"); jarr(sb, svls); }
        if (disps != null && !disps.isEmpty()) { sb.append(",\"dispatchers\":"); jarr(sb, disps); }
        if (!ifaces.isEmpty()) { sb.append(",\"interfaces\":"); jarr(sb, ifaces); }
        if (params != null && !params.isEmpty()) { sb.append(",\"init_params\":"); jmap(sb, params); }
        sb.append(",\"load_on_startup\":").append(loadOnStartup)
                .append(",\"async_supported\":").append(async)
                .append(",\"declared\":").append(declared)
                .append(",\"is_basic\":").append(basic);
        if (listenerKind.length() > 0) sb.append(",\"listener_kind\":").append(js(listenerKind));
        if (origin[0].length() > 0) sb.append(",\"class_loader\":").append(js(origin[0]));
        if (origin[1].length() > 0) sb.append(",\"code_source\":").append(js(origin[1]));
        sb.append(",\"class_on_disk\":").append("1".equals(origin[2]))
                .append(",\"active_endpoint\":").append(isAct);
        if (origin[3].length() > 0) sb.append(",\"class_sha256\":").append(js(origin[3]));
        if (!"0".equals(origin[4])) sb.append(",\"class_size\":").append(origin[4]);
        if (!"0".equals(origin[5])) sb.append(",\"class_major_version\":").append(origin[5]);
        sb.append('}');
    }

    private static String[] inspectOrigin(Class cls, String fallback) {
        String loader = "";
        String csStr = "";
        URL resUrl = null;
        String resName = null;
        ClassLoader cl = null;
        if (cls != null) {
            cl = cls.getClassLoader();
            loader = cl != null ? cl.getClass().getName() : "BootstrapClassLoader";
            try {
                ProtectionDomain pd = cls.getProtectionDomain();
                CodeSource cs = pd != null ? pd.getCodeSource() : null;
                URL loc = cs != null ? cs.getLocation() : null;
                if (loc != null) csStr = loc.toString();
            } catch (Throwable ignored) {}
            resName = cls.getName();
        } else if (fallback != null && fallback.length() > 0) {
            cl = Thread.currentThread().getContextClassLoader();
            resName = fallback;
        }
        if (resName != null) {
            String res = resName.replace('.', '/') + ".class";
            try { resUrl = cl != null ? cl.getResource(res) : ClassLoader.getSystemResource(res); } catch (Throwable ignored) {}
        }
        String sha = "";
        int sz = 0;
        int maj = 0;
        if (resUrl != null) {
            java.io.InputStream in = null;
            try {
                in = resUrl.openStream();
                java.security.MessageDigest md = java.security.MessageDigest.getInstance("SHA-256");
                byte[] buf = new byte[8192];
                byte[] hdr = new byte[8];
                int n;
                while (sz < 4194304 && (n = in.read(buf, 0, Math.min(buf.length, 4194304 - sz))) != -1) {
                    if (n == 0) continue;
                    if (sz < 8) System.arraycopy(buf, 0, hdr, sz, Math.min(8 - sz, n));
                    md.update(buf, 0, n);
                    sz += n;
                }
                if (sz >= 8 && hdr[0] == (byte) 0xCA && hdr[1] == (byte) 0xFE && hdr[2] == (byte) 0xBA && hdr[3] == (byte) 0xBE) {
                    maj = ((hdr[6] & 255) << 8) | (hdr[7] & 255);
                }
                byte[] dg = md.digest();
                char[] hx = new char[dg.length * 2];
                String hex = "0123456789abcdef";
                for (int i = 0; i < dg.length; i++) {
                    int b = dg[i] & 255;
                    hx[i * 2] = hex.charAt(b >>> 4);
                    hx[i * 2 + 1] = hex.charAt(b & 15);
                }
                sha = new String(hx);
            } catch (Throwable ignored) {
            } finally {
                if (in != null) { try { in.close(); } catch (Throwable ignored) {} }
            }
        }
        return new String[]{loader, csStr, resUrl != null ? "1" : "0", sha, Integer.toString(sz), Integer.toString(maj)};
    }

    private static String lim1k(Object v) {
        String s;
        try { s = v == null ? "" : String.valueOf(v); } catch (Throwable ig) { return ""; }
        return s.length() > 1024 ? s.substring(0, 1024) + "...(truncated)" : s;
    }

    private static void readEnum(Object sc, String namesM, String valM, Map dst) {
        if (sc == null || dst.size() >= 128) return;
        Object en = inv0(sc, namesM);
        if (!(en instanceof java.util.Enumeration)) return;
        java.util.Enumeration e = (java.util.Enumeration) en;
        while (e.hasMoreElements() && dst.size() < 128) {
            Object k = e.nextElement();
            if (k instanceof String) dst.put(k, lim1k(inv1(sc, valM, String.class, k)));
        }
    }

    private static void appendCtxMeta(StringBuilder sb, Object t) {
        Object sc = inv0(t, "getServletContext");
        Map ip = readParams(t, "findInitParameters", "findInitParameter");
        if (ip == null) {
            ip = new LinkedHashMap();
            readEnum(sc, "getInitParameterNames", "getInitParameter", ip);
        }
        Map at = new LinkedHashMap();
        readEnum(sc, "getAttributeNames", "getAttribute", at);
        if (!ip.isEmpty()) { sb.append(",\"init_params\":"); jmap(sb, ip); }
        if (!at.isEmpty()) { sb.append(",\"attributes\":"); jmap(sb, at); }
        Object w = inv0(t, "findWelcomeFiles");
        if (w != null && w.getClass().isArray() && Array.getLength(w) > 0) {
            int n = Math.min(Array.getLength(w), 128);
            List wf = new ArrayList(n);
            for (int i = 0; i < n; i++) { Object x = Array.get(w, i); if (x != null) wf.add(String.valueOf(x)); }
            if (!wf.isEmpty()) { sb.append(",\"welcome_files\":"); jarr(sb, wf); }
        }
        int maj = intVal(inv0(sc, "getEffectiveMajorVersion"), 0);
        if (maj > 0) sb.append(",\"effective_major_version\":").append(maj).append(",\"effective_minor_version\":").append(Math.max(0, intVal(inv0(sc, "getEffectiveMinorVersion"), 0)));
    }

    private static List inspectIfaces(Class cls) {
        List out = new ArrayList();
        Set seen = new HashSet();
        Class cur = cls;
        while (cur != null && cur != Object.class) {
            Class[] ifs = cur.getInterfaces();
            for (int i = 0; i < ifs.length; i++) {
                String n = ifs[i].getName();
                if (seen.add(n)) out.add(n);
            }
            cur = cur.getSuperclass();
        }
        return out;
    }

    private static Set captureActive() {
        Set s = new HashSet();
        String selfName = TomcatContainerPlugin.class.getName();
        ClassLoader pl = TomcatContainerPlugin.class.getClassLoader();
        String connName = pl != null ? pl.getClass().getName() : "";
        ClassLoader al = pl != null ? pl.getClass().getClassLoader() : null;
        if (al != null) {
            String an = al.getClass().getName();
            if (!an.startsWith("java.") && !an.startsWith("javax.") && !an.startsWith("jdk.") && !an.startsWith("sun.")) {
                s.add(an);
                int d = an.indexOf('$');
                if (d > 0) s.add(an.substring(0, d));
            }
        }
        StackTraceElement[] tr = Thread.currentThread().getStackTrace();
        for (int i = 0; i < tr.length; i++) {
            String cn = tr[i].getClassName();
            if (cn == null || cn.length() == 0) continue;
            if ("java.lang.Thread".equals(cn) || selfName.equals(cn) || cn.startsWith(selfName + "$")) continue;
            if (connName.length() > 0 && (connName.equals(cn) || cn.startsWith(connName + "$"))) continue;
            if (cn.startsWith("java.lang.reflect.") || cn.startsWith("sun.reflect.") || cn.startsWith("jdk.internal.reflect.")) continue;
            if (cn.indexOf("MuxEngine") >= 0) continue;
            s.add(cn);
            int d = cn.indexOf('$');
            if (d > 0) s.add(cn.substring(0, d));
            break;
        }
        return s;
    }

    private static boolean isActive(String clsName, String instCls, Set active) {
        return (clsName != null && clsName.length() > 0 && active.contains(clsName))
                || (instCls != null && instCls.length() > 0 && active.contains(instCls));
    }

    private static boolean matches(String reqName, String reqCls, String compName, String compCls, String instCls) {
        boolean hasN = reqName != null && reqName.length() > 0;
        boolean hasC = reqCls != null && reqCls.length() > 0;
        if (!hasN && !hasC) return false;
        if (hasN && !reqName.equals(compName)) return false;
        if (hasC && !reqCls.equals(compCls) && !reqCls.equals(instCls)) return false;
        return true;
    }

    private static Thread[] allThreads() {
        ThreadGroup g = Thread.currentThread().getThreadGroup();
        while (g != null && g.getParent() != null) g = g.getParent();
        if (g == null) return new Thread[0];
        Thread[] arr = new Thread[g.activeCount() * 2 + 32];
        int n = g.enumerate(arr, true);
        Thread[] res = new Thread[n];
        System.arraycopy(arr, 0, res, 0, n);
        return res;
    }

    private static void addUnique(Object obj, List out, Set seen) {
        if (obj != null && seen.add(new Integer(System.identityHashCode(obj)))) out.add(obj);
    }

    private static void addMapList(Map map, String key, String val) {
        if (val == null || val.length() == 0) return;
        List list = (List) map.get(key);
        if (list == null) { list = new ArrayList(); map.put(key, list); }
        if (!list.contains(val)) list.add(val);
    }

    private static void collectStrArr(Object arr, Map map, String key) {
        if (arr == null || !arr.getClass().isArray()) return;
        int n = Array.getLength(arr);
        for (int i = 0; i < n; i++) addMapList(map, key, str(Array.get(arr, i)));
    }

    private static List toObjList(Object raw) {
        List out = new ArrayList();
        if (raw == null) return out;
        if (raw instanceof Collection) out.addAll((Collection) raw);
        else if (raw.getClass().isArray()) {
            int n = Array.getLength(raw);
            for (int i = 0; i < n; i++) out.add(Array.get(raw, i));
        }
        return out;
    }


    private static boolean hasInterface(Class cls, String iface) {
        Class cur = cls;
        while (cur != null) {
            if (iface.equals(cur.getName())) return true;
            Class[] ifs = cur.getInterfaces();
            for (int i = 0; i < ifs.length; i++) {
                if (hasInterface(ifs[i], iface)) return true;
            }
            cur = cur.getSuperclass();
        }
        return false;
    }

    private static Class loadCls(String name, ClassLoader cl) {
        if (name == null || name.length() == 0) return null;
        if (cl != null) {
            try { return Class.forName(name, false, cl); } catch (Throwable ignored) {}
        }
        ClassLoader tc = Thread.currentThread().getContextClassLoader();
        if (tc != null && tc != cl) {
            try { return Class.forName(name, false, tc); } catch (Throwable ignored) {}
        }
        try { return Class.forName(name); } catch (Throwable ignored) { return null; }
    }

    private static Object inv0(Object target, String name) {
        if (target == null) return null;
        try {
            Method m = findMethod(target.getClass(), name, 0);
            if (m == null) return null;
            m.setAccessible(true);
            return m.invoke(target, new Object[0]);
        } catch (Throwable ignored) { return null; }
    }

    private static Object inv1(Object target, String name, Class pType, Object arg) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(name, new Class[]{pType});
            m.setAccessible(true);
            return m.invoke(target, new Object[]{arg});
        } catch (Throwable ignored) {
            try {
                Method m = findDeclared1(target.getClass(), name, pType);
                if (m == null) return null;
                m.setAccessible(true);
                return m.invoke(target, new Object[]{arg});
            } catch (Throwable ignored2) { return null; }
        }
    }


    private static void inv1ByName(Object target, String name, Object arg) {
        if (target == null || arg == null) return;
        Class cur = target.getClass();
        while (cur != null) {
            Method[] ms = cur.getDeclaredMethods();
            for (int i = 0; i < ms.length; i++) {
                if (name.equals(ms[i].getName()) && ms[i].getParameterTypes().length == 1
                        && ms[i].getParameterTypes()[0].isAssignableFrom(arg.getClass())) {
                    try { ms[i].setAccessible(true); ms[i].invoke(target, new Object[]{arg}); return; }
                    catch (Throwable ignored) {}
                }
            }
            cur = cur.getSuperclass();
        }
    }

    private static Method findMethod(Class cls, String name, int arity) {
        try { if (arity == 0) return cls.getMethod(name, new Class[0]); } catch (Throwable ignored) {}
        Class cur = cls;
        while (cur != null) {
            Method[] ms = cur.getDeclaredMethods();
            for (int i = 0; i < ms.length; i++) {
                if (name.equals(ms[i].getName()) && ms[i].getParameterTypes().length == arity) return ms[i];
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Method findDeclared1(Class cls, String name, Class pType) {
        Class cur = cls;
        while (cur != null) {
            try { return cur.getDeclaredMethod(name, new Class[]{pType}); } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Object fld(Object target, String name) {
        if (target == null) return null;
        Class cur = target.getClass();
        while (cur != null) {
            try {
                Field f = cur.getDeclaredField(name);
                f.setAccessible(true);
                return f.get(target);
            } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static void setFld(Object target, String name, Object val) {
        if (target == null) return;
        Class cur = target.getClass();
        while (cur != null) {
            try {
                Field f = cur.getDeclaredField(name);
                f.setAccessible(true);
                f.set(target, val);
                return;
            } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
    }

    private static String normCtx(String p) {
        if (p == null) return "/";
        String t = p.trim();
        if (t.length() == 0 || "/".equals(t)) return "/";
        if (t.charAt(0) != '/' && !t.startsWith("host:")) t = "/" + t;
        while (t.length() > 1 && t.endsWith("/")) t = t.substring(0, t.length() - 1);
        return t;
    }

    private static String normFilterCtx(String p) {
        if (p == null || p.trim().length() == 0) return "";
        return normCtx(p);
    }

    private static String simpleName(String fqcn) {
        int d = fqcn.lastIndexOf('.');
        return d >= 0 ? fqcn.substring(d + 1) : fqcn;
    }

    private static String str(Object o) { return o == null ? "" : String.valueOf(o); }
    private static boolean boolVal(Object o) { return (o instanceof Boolean) && ((Boolean) o).booleanValue(); }
    private static int intVal(Object o, int def) { return (o instanceof Number) ? ((Number) o).intValue() : def; }

    private static Throwable unwrap(Throwable t) {
        Throwable cur = t;
        while (cur.getCause() != null && cur.getCause() != cur) cur = cur.getCause();
        return cur;
    }

    private static String getArg(Map a, String k, String def) {
        Object raw = a.get(k);
        if (raw instanceof byte[]) {
            byte[] b = (byte[]) raw;
            if (b.length == 0) return def;
            try { return new String(b, "UTF-8"); } catch (Throwable t) { return new String(b); }
        }
        return raw != null ? String.valueOf(raw) : def;
    }

    private static void putErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg != null ? msg : code);
    }

    private static void jarr(StringBuilder sb, List list) {
        sb.append('[');
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(js(String.valueOf(list.get(i))));
        }
        sb.append(']');
    }

    private static void jmap(StringBuilder sb, Map map) {
        sb.append('{');
        boolean first = true;
        for (Iterator it = map.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            if (!first) sb.append(',');
            first = false;
            sb.append(js(String.valueOf(e.getKey()))).append(':').append(js(String.valueOf(e.getValue())));
        }
        sb.append('}');
    }

    private static String js(String s) {
        if (s == null) return "\"\"";
        StringBuilder sb = new StringBuilder(s.length() + 4);
        sb.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"') sb.append("\\\"");
            else if (c == '\\') sb.append("\\\\");
            else if (c == '\n') sb.append("\\n");
            else if (c == '\r') sb.append("\\r");
            else if (c == '\t') sb.append("\\t");
            else if (c < 0x20) {
                String h = Integer.toHexString(c);
                sb.append("\\u00").append(h.length() < 2 ? "0" : "").append(h);
            } else sb.append(c);
        }
        return sb.append('"').toString();
    }

    private static byte[] utf8(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }
}
