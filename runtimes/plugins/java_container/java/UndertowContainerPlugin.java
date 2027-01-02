import java.lang.ref.Reference;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.nio.channels.SelectionKey;
import java.nio.channels.Selector;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class UndertowContainerPlugin {

    private static final Map CACHED_DEPLOYMENTS = Collections.synchronizedMap(new HashMap());

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) { CACHED_DEPLOYMENTS.clear(); return true; }
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (!(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        dispatch((Map) ctx[1], (Map) ctx[2]);
        return true;
    }

    private static void dispatch(Map args, Map out) {
        String op = getArg(args, "a", "");
        if (op.length() == 0) op = getArg(args, "action", "list");
        try {
            List deployments = discoverDeployments();
            if (deployments.isEmpty()) {
                putErr(out, "container_not_detected", "No active Undertow / WildFly deployments detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                String filterCtx = normFilterCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", ""))));
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(deployments, filterCtx, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, deployments, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverDeployments() {
        List out = new ArrayList();
        Set seen = new HashSet();
        List loaders = candidateLoaders();
        for (int l = 0; l < loaders.size(); l++) {
            try {
                Class src = loadCls("io.undertow.servlet.handlers.ServletRequestContext", (ClassLoader) loaders.get(l));
                if (src != null) {
                    Object cur = src.getMethod("current", new Class[0]).invoke(null, new Object[0]);
                    if (cur != null) registerDep(inv0(cur, "getDeployment"), out, seen);
                }
            } catch (Throwable ignored) {}
        }

        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            scanThreadLocals(t, "threadLocals", out, seen);
            scanXnioWorker(t, out, seen);
        }

        synchronized (CACHED_DEPLOYMENTS) {
            for (Iterator it = CACHED_DEPLOYMENTS.values().iterator(); it.hasNext();) {
                registerDep(it.next(), out, seen);
            }
        }
        return out;
    }

    private static List candidateLoaders() {
        List q = new ArrayList();
        Set v = new HashSet();
        ClassLoader tc = Thread.currentThread().getContextClassLoader();
        if (tc != null && v.add(tc)) q.add(tc);
        ClassLoader pl = UndertowContainerPlugin.class.getClassLoader();
        if (pl != null && v.add(pl)) q.add(pl);
        for (int i = 0; i < q.size(); i++) {
            ClassLoader cur = (ClassLoader) q.get(i);
            ClassLoader p = cur.getParent();
            if (p != null && v.add(p)) q.add(p);
            ClassLoader d = cur.getClass().getClassLoader();
            if (d != null && v.add(d)) q.add(d);
        }
        return q;
    }

    private static void registerDep(Object dep, List out, Set seen) {
        if (dep == null) return;
        if (inv0(dep, "getDeploymentInfo") == null) {
            Object inner = inv0(dep, "getDeployment");
            if (inner == null) inner = fld(dep, "deployment");
            if (inner != null && inv0(inner, "getDeploymentInfo") != null) dep = inner;
            else return;
        }
        addUnique(dep, out, seen);
        CACHED_DEPLOYMENTS.put(depPath(dep), dep);
    }

    private static void scanThreadLocals(Thread t, String fieldName, List out, Set seen) {
        Object map = fld(t, fieldName);
        if (map == null) map = unsafeFld(t, fieldName);
        Object table = map != null ? fld(map, "table") : null;
        if (table == null && map != null) table = unsafeFld(map, "table");
        if (table == null || !table.getClass().isArray()) return;
        int n = Array.getLength(table);
        for (int i = 0; i < n; i++) {
            Object entry = Array.get(table, i);
            if (entry == null) continue;
            Object val = fld(entry, "value");
            if (val == null) val = unsafeFld(entry, "value");
            if (val instanceof Reference) val = ((Reference) val).get();
            if (val == null) continue;
            String cn = val.getClass().getName();
            if (cn.endsWith("ServletRequestContext")) registerDep(inv0(val, "getDeployment"), out, seen);
            else if (cn.indexOf("undertow") >= 0 && inv0(val, "getDeployment") != null) registerDep(inv0(val, "getDeployment"), out, seen);
        }
    }

    private static void scanXnioWorker(Thread t, List out, Set seen) {
        if (t.getClass().getName().indexOf("xnio") < 0) return;
        Object selector = fld(t, "selector");
        if (selector == null) {
            Object st = fld(t, "selectionThread");
            if (st != null) selector = fld(st, "selector");
        }
        if (selector == null) return;
        try {
            Object keys = (selector instanceof Selector) ? ((Selector) selector).keys() : null;
            if (!(keys instanceof Collection)) keys = fld(selector, "keys");
            if (!(keys instanceof Collection)) keys = inv0(selector, "keys");
            if (!(keys instanceof Collection)) return;
            Object[] arr = ((Collection) keys).toArray();
            Set visited = new HashSet();
            for (int i = 0; i < arr.length; i++) {
                if (!(arr[i] instanceof SelectionKey)) continue;
                Object att = ((SelectionKey) arr[i]).attachment();
                if (att == null) continue;
                if ("org.xnio.nio.NioTcpServerHandle".equals(att.getClass().getName())) {
                    Object srv = fld(att, "server");
                    Object al = srv != null ? inv0(srv, "getAcceptListener") : null;
                    if (al != null) walkUndertowGraph(al, out, seen, visited, 0);
                }
                walkUndertowGraph(att, out, seen, visited, 0);
            }
        } catch (Throwable ignored) {}
    }

    private static void walkUndertowGraph(Object obj, List out, Set seen, Set visited, int depth) {
        if (obj == null || depth > 14 || visited.size() > 3000 || !visited.add(new Integer(System.identityHashCode(obj)))) return;
        Class cls = obj.getClass();
        String cn = cls.getName();
        if ("io.undertow.servlet.spec.ServletContextImpl".equals(cn)) {
            registerDep(obj, out, seen);
            return;
        }
        if ("io.undertow.servlet.handlers.ServletInitialHandler".equals(cn)) {
            registerDep(fld(obj, "servletContext"), out, seen);
            registerDep(fld(obj, "deployment"), out, seen);
            return;
        }
        if (cn.endsWith("DeploymentImpl") || (cn.indexOf("undertow") >= 0 && inv0(obj, "getDeploymentInfo") != null && inv0(obj, "getServlets") != null)) {
            registerDep(obj, out, seen);
            return;
        }
        if (cn.indexOf("wildfly.extension.undertow.Host") >= 0) {
            List deps = toObjList(inv0(obj, "getDeployments"));
            for (int i = 0; i < deps.size(); i++) {
                Object d = deps.get(i);
                registerDep(d, out, seen);
                registerDep(inv0(d, "getServletContext"), out, seen);
            }
            return;
        }
        if (obj instanceof Map) {
            for (Iterator it = ((Map) obj).values().iterator(); it.hasNext();) {
                walkUndertowGraph(it.next(), out, seen, visited, depth + 1);
            }
            return;
        }
        if (obj instanceof Iterable) {
            for (Iterator it = ((Iterable) obj).iterator(); it.hasNext();) {
                walkUndertowGraph(it.next(), out, seen, visited, depth + 1);
            }
            return;
        }
        if (cls.isArray()) {
            if (cls.getComponentType().isPrimitive()) return;
            int n = Array.getLength(obj);
            for (int i = 0; i < n; i++) walkUndertowGraph(Array.get(obj, i), out, seen, visited, depth + 1);
            return;
        }
        if (obj instanceof ClassLoader || cn.startsWith("java.") || cn.startsWith("javax.") || cn.startsWith("jakarta.")
                || cn.startsWith("jdk.") || cn.startsWith("sun.") || cn.startsWith("com.sun.")) {
            return;
        }
        Class cur = cls;
        while (cur != null && cur != Object.class) {
            Field[] fs = cur.getDeclaredFields();
            for (int i = 0; i < fs.length; i++) {
                if ((fs[i].getModifiers() & 8) != 0 || fs[i].getType().isPrimitive()) continue;
                String fn = fs[i].getName();
                if ("connections".equals(fn) || "bufferPool".equals(fn) || "parser".equals(fn) || "connectorStatistics".equals(fn)) continue;
                try {
                    fs[i].setAccessible(true);
                    walkUndertowGraph(fs[i].get(obj), out, seen, visited, depth + 1);
                } catch (Throwable ignored) {}
            }
            cur = cur.getSuperclass();
        }
    }

    private static void handleRemove(Map args, Map out, List deployments, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String ctxPath = normCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", "/"))));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String filterCtx = normFilterCtx(getArg(args, "fc", getArg(args, "fctx", getArg(args, "filter_context_path", ""))));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        Object dep = null;
        for (int i = 0; i < deployments.size(); i++) {
            if (ctxPath.equals(depPath(deployments.get(i)))) { dep = deployments.get(i); break; }
        }
        if (dep == null) { putErr(out, "context_not_found", "Deployment context not found: " + ctxPath); return; }

        String[] err = new String[2];
        boolean ok;
        if ("filter".equals(type)) ok = removeFilter(dep, name, clsName, false, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(dep, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(dep, name, clsName, force, active, err);
        else if ("websocket".equals(type)) {
            ok = removeJsrWs(dep, name, clsName, force, active, err);
            if (!ok && err[0] == null) ok = removeFilter(dep, name, clsName, true, force, active, err);
        } else {
            putErr(out, "invalid_type", "Unsupported Undertow component type: " + type);
            return;
        }
        if (!ok) {
            putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : ("Target " + type + " not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(deployments, filterCtx, true, true, active)));
    }

    private static String buildSnapshot(List deployments, String filterCtx, boolean includeRemoved, boolean removed, Set active) {
        String serverInfo = detectServerInfo(deployments);
        StringBuilder ctxJson = new StringBuilder(256);
        StringBuilder compJson = new StringBuilder(4096);
        int ctxCount = 0;
        int[] compCount = new int[]{0};

        for (int i = 0; i < deployments.size(); i++) {
            Object dep = deployments.get(i);
            Object info = inv0(dep, "getDeploymentInfo");
            String path = depPath(dep);
            if (filterCtx.length() > 0 && !filterCtx.equals(path)) continue;
            if (ctxCount++ > 0) ctxJson.append(',');
            String disp = str(inv0(info, "getDisplayName"));
            if (disp.length() == 0) disp = str(inv0(info, "getDeploymentName"));
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":\"\"")
                    .append(",\"state\":\"STARTED\"")
                    .append(",\"display_name\":").append(js(disp))
                    ;
            appendCtxMeta(ctxJson, dep);
            ctxJson.append('}');

            appendServlets(compJson, compCount, dep, info, path, active);
            appendFilters(compJson, compCount, dep, info, path, active);
            appendListeners(compJson, compCount, dep, info, path, active);
            appendJsrWebSockets(compJson, compCount, dep, path, active);
        }

        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"undertow\",\"server_info\":").append(js(serverInfo));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object dep, Object info, String path, Set active) {
        Object svls = inv0(dep, "getServlets");
        Object handlers = svls != null ? inv0(svls, "getServletHandlers") : null;
        if (!(handlers instanceof Map)) return;
        int idx = 0;
        for (Iterator it = ((Map) handlers).entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String name = String.valueOf(e.getKey());
            Object managed = inv0(e.getValue(), "getManagedServlet");
            Object si = managed != null ? inv0(managed, "getServletInfo") : null;
            if (si == null) continue;
            Class sc = (Class) inv0(si, "getServletClass");
            String clsName = sc != null ? sc.getName() : "";
            String instCls = extractHandleInstCls(fld(managed, "instanceStrategy"));
            List urls = toStrList(inv0(si, "getMappings"));
            Object pm = inv0(si, "getInitParams");
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            Integer los = (Integer) inv0(si, "getLoadOnStartup");
            appendComp(sb, cnt, "servlet", path, "context", name, clsName, instCls, idx++,
                    urls, null, null, params, los != null ? los.intValue() : -1,
                    boolVal(inv0(si, "isAsyncSupported")), true, false, "", sc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object dep, Object info, String path, Set active) {
        Object fmObj = inv0(dep, "getFilters");
        Object fMapObj = fmObj != null ? inv0(fmObj, "getFilters") : null;
        Map managedByName = (fMapObj instanceof Map) ? (Map) fMapObj : Collections.EMPTY_MAP;

        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        Map dispByName = new HashMap();
        List ordered = new ArrayList();
        List mappings = toObjList(inv0(info, "getFilterMappings"));
        if (mappings.isEmpty()) {
            mappings.addAll(toObjList(fld(info, "filterUrlMappings")));
            mappings.addAll(toObjList(fld(info, "filterServletNameMappings")));
        }
        for (int i = 0; i < mappings.size(); i++) {
            Object fm = mappings.get(i);
            String fn = str(inv0(fm, "getFilterName"));
            if (fn.length() == 0) fn = str(fld(fm, "filterName"));
            if (fn.length() == 0) continue;
            if (!ordered.contains(fn)) ordered.add(fn);
            String mt = str(inv0(fm, "getMappingType"));
            String m = str(inv0(fm, "getMapping"));
            if ("SERVLET".equals(mt)) addMapList(svlsByName, fn, m);
            else addMapList(urlsByName, fn, m);
            Object disp = inv0(fm, "getDispatcher");
            if (disp != null) addMapList(dispByName, fn, String.valueOf(disp));
        }
        for (Iterator it = managedByName.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (k != null && !ordered.contains(String.valueOf(k))) ordered.add(String.valueOf(k));
        }

        for (int i = 0; i < ordered.size(); i++) {
            String fn = (String) ordered.get(i);
            Object mf = managedByName.get(fn);
            Object fi = mf != null ? inv0(mf, "getFilterInfo") : null;
            Class fc = fi != null ? (Class) inv0(fi, "getFilterClass") : null;
            String clsName = fc != null ? fc.getName() : "";
            Object inst = mf != null ? extractFilterInst(mf) : null;
            Class tc = inst != null ? inst.getClass() : fc;
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = fi != null ? inv0(fi, "getInitParams") : null;
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            String compType = isRawWs(tc) ? "websocket" : "filter";
            appendComp(sb, cnt, compType, path, "context", fn, clsName, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), (List) dispByName.get(fn),
                    params, -1, fi != null && boolVal(inv0(fi, "isAsyncSupported")),
                    managedByName.containsKey(fn), false, "", tc, active);
        }
    }

    private static Object extractFilterInst(Object mf) {
        Object h = fld(mf, "handle");
        if (h != null) {
            Object inst = inv0(h, "getInstance");
            if (inst != null) return inst;
        }
        Object fi = inv0(mf, "getFilterInfo");
        Object factory = fi != null ? inv0(fi, "getInstanceFactory") : null;
        if (factory != null) {
            Object ih = inv0(factory, "createInstance");
            if (ih != null) return inv0(ih, "getInstance");
        }
        return null;
    }

    private static String extractHandleInstCls(Object strategy) {
        if (strategy == null) return "";
        Object h = fld(strategy, "handle");
        Object inst = h != null ? inv0(h, "getInstance") : null;
        return inst != null ? inst.getClass().getName() : "";
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object dep, Object info, String path, Set active) {
        Object appL = inv0(dep, "getApplicationListeners");
        List all = appL != null ? toObjList(fld(appL, "allListeners")) : new ArrayList();
        if (all.isEmpty() && info != null) all = toObjList(inv0(info, "getListeners"));
        int idx = 0;
        for (int i = 0; i < all.size(); i++) {
            Object item = all.get(i);
            Object li = inv0(item, "getListenerInfo");
            if (li == null) li = item;
            Class lc = (Class) inv0(li, "getListenerClass");
            Object inst = item != li ? inv0(item, "instance") : null;
            Class tc = inst != null ? inst.getClass() : lc;
            if (tc == null) continue;
            String cn = lc != null ? lc.getName() : tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, ic, idx++,
                    null, null, null, null, -1, false, !boolVal(inv0(item, "isProgramatic")),
                    false, "event", tc, active);
        }
    }

    private static void appendJsrWebSockets(StringBuilder sb, int[] cnt, Object dep, String path, Set active) {
        Object sc = inv0(dep, "getServletContext");
        if (sc == null) return;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return;
        List eps = toObjList(inv0(wsCont, "getConfiguredServerEndpoints"));
        if (eps.isEmpty()) eps = toObjList(fld(wsCont, "configuredServerEndpoints"));
        int idx = 0;
        for (int i = 0; i < eps.size(); i++) {
            Object ep = eps.get(i);
            Object cfg = inv0(ep, "getEndpointConfiguration");
            if (cfg == null) cfg = ep;
            Class epCls = (Class) inv0(cfg, "getEndpointClass");
            String wsPath = str(inv0(cfg, "getPath"));
            if (epCls == null && wsPath.length() == 0) continue;
            String cn = epCls != null ? epCls.getName() : cfg.getClass().getName();
            List urls = new ArrayList(1);
            if (wsPath.length() > 0) urls.add(wsPath);
            appendComp(sb, cnt, "websocket", path, "context", wsPath.length() > 0 ? wsPath : cn,
                    cn, cn, idx++, urls, null, null, null, -1, true, true, false, "",
                    epCls != null ? epCls : cfg.getClass(), active);
        }
    }

    private static boolean removeFilter(Object dep, String name, String clsName, boolean rawWsOnly, boolean force, Set active, String[] err) {
        Object fmObj = inv0(dep, "getFilters");
        Object rawMap = fmObj != null ? fld(fmObj, "managedFilterMap") : null;
        if (!(rawMap instanceof Map)) return false;
        Map managedMap = (Map) rawMap;
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        for (Iterator it = managedMap.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String fn = String.valueOf(e.getKey());
            Object mf = e.getValue();
            Object fi = mf != null ? inv0(mf, "getFilterInfo") : null;
            Class fc = fi != null ? (Class) inv0(fi, "getFilterClass") : null;
            Object inst = mf != null ? extractFilterInst(mf) : null;
            Class tc = inst != null ? inst.getClass() : fc;
            String cn = fc != null ? fc.getName() : "";
            String ic = inst != null ? inst.getClass().getName() : cn;
            if (rawWsOnly && !isRawWs(tc)) continue;
            if (matches(name, clsName, fn, cn, ic)) {
                targetName = fn;
                targetCls = cn;
                targetInst = ic;
                break;
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Undertow filter without force=true: " + targetName;
            return false;
        }
        Object removedMf = managedMap.remove(targetName);
        Object info = inv0(dep, "getDeploymentInfo");
        if (info != null) {
            Object infoFilters = fld(info, "filters");
            if (infoFilters instanceof Map) ((Map) infoFilters).remove(targetName);
            pruneFilterMappingList(fld(info, "filterMappings"), targetName);
            pruneFilterMappingList(fld(info, "filterUrlMappings"), targetName);
            pruneFilterMappingList(fld(info, "filterServletNameMappings"), targetName);
        }
        Object sp = inv0(dep, "getServletPaths");
        if (sp != null) inv0(sp, "invalidate");
        if (removedMf != null) inv0(removedMf, "stop");
        return true;
    }

    private static void pruneFilterMappingList(Object fms, String targetName) {
        if (!(fms instanceof List)) return;
        List list = (List) fms;
        for (int i = list.size() - 1; i >= 0; i--) {
            Object fm = list.get(i);
            String fn = str(inv0(fm, "getFilterName"));
            if (fn.length() == 0) fn = str(fld(fm, "filterName"));
            if (targetName.equals(fn)) list.remove(i);
        }
    }

    private static boolean removeServlet(Object dep, String name, String clsName, boolean force, Set active, String[] err) {
        Object svls = inv0(dep, "getServlets");
        Object rawMap = svls != null ? fld(svls, "managedServletMap") : null;
        if (!(rawMap instanceof Map)) return false;
        Map managedMap = (Map) rawMap;
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        for (Iterator it = managedMap.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object ms = inv0(e.getValue(), "getManagedServlet");
            if (ms == null) ms = e.getValue();
            Object si = ms != null ? inv0(ms, "getServletInfo") : null;
            Class sc = si != null ? (Class) inv0(si, "getServletClass") : null;
            String cn = sc != null ? sc.getName() : "";
            String ic = extractHandleInstCls(fld(ms, "instanceStrategy"));
            if (matches(name, clsName, sn, cn, ic)) {
                targetName = sn;
                targetCls = cn;
                targetInst = ic;
                break;
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Undertow servlet without force=true: " + targetName;
            return false;
        }
        managedMap.remove(targetName);
        Object info = inv0(dep, "getDeploymentInfo");
        if (info != null) {
            Object infoSvls = fld(info, "servlets");
            if (infoSvls instanceof Map) ((Map) infoSvls).remove(targetName);
        }
        Object sp = inv0(dep, "getServletPaths");
        if (sp != null) inv0(sp, "invalidate");
        return true;
    }

    private static boolean removeListener(Object dep, String name, String clsName, boolean force, Set active, String[] err) {
        Object appL = inv0(dep, "getApplicationListeners");
        if (appL == null) return false;
        Object allObj = fld(appL, "allListeners");
        if (!(allObj instanceof List)) return false;
        List all = (List) allObj;
        Object target = null;
        String targetCls = "";

        for (int i = 0; i < all.size(); i++) {
            Object ml = all.get(i);
            Object li = inv0(ml, "getListenerInfo");
            Class lc = li != null ? (Class) inv0(li, "getListenerClass") : null;
            Object inst = inv0(ml, "instance");
            String cn = lc != null ? lc.getName() : (inst != null ? inst.getClass().getName() : "");
            String ic = inst != null ? inst.getClass().getName() : cn;
            if (matches(name, clsName, cn + "#" + i, cn, ic)) {
                if (!force && isActive(cn, ic, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Undertow listener without force=true: " + cn;
                    return false;
                }
                target = ml;
                targetCls = cn;
                all.remove(i);
                break;
            }
        }
        if (target == null) return false;

        Field[] fs = appL.getClass().getDeclaredFields();
        for (int i = 0; i < fs.length; i++) {
            try {
                fs[i].setAccessible(true);
                Object v = fs[i].get(appL);
                if (v instanceof List && v != all) ((List) v).remove(target);
                else if (v != null && v.getClass().isArray()) {
                    int n = Array.getLength(v);
                    List kept = new ArrayList();
                    boolean hit = false;
                    for (int j = 0; j < n; j++) {
                        Object item = Array.get(v, j);
                        if (item == target) hit = true;
                        else kept.add(item);
                    }
                    if (hit) {
                        Object na = Array.newInstance(v.getClass().getComponentType(), kept.size());
                        for (int j = 0; j < kept.size(); j++) Array.set(na, j, kept.get(j));
                        fs[i].set(appL, na);
                    }
                }
            } catch (Throwable ignored) {}
        }
        Object info = inv0(dep, "getDeploymentInfo");
        if (info != null && fld(info, "listeners") instanceof List) {
            List ls = (List) fld(info, "listeners");
            for (int i = ls.size() - 1; i >= 0; i--) {
                Class lc = (Class) inv0(ls.get(i), "getListenerClass");
                if (lc != null && targetCls.equals(lc.getName())) ls.remove(i);
            }
        }
        inv0(target, "stop");
        return true;
    }

    private static boolean removeJsrWs(Object dep, String name, String clsName, boolean force, Set active, String[] err) {
        Object sc = inv0(dep, "getServletContext");
        if (sc == null) return false;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return false;
        Object raw = fld(wsCont, "configuredServerEndpoints");
        if (!(raw instanceof Collection)) return false;
        boolean removed = false;
        for (Iterator it = ((Collection) raw).iterator(); it.hasNext();) {
            Object ep = it.next();
            Object cfg = inv0(ep, "getEndpointConfiguration");
            if (cfg == null) cfg = ep;
            Class epCls = (Class) inv0(cfg, "getEndpointClass");
            String cn = epCls != null ? epCls.getName() : cfg.getClass().getName();
            String wp = str(inv0(cfg, "getPath"));
            if (matches(name, clsName, wp, cn, cn)) {
                if (!force && isActive(cn, cn, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active WebSocket endpoint without force=true: " + cn;
                    return false;
                }
                it.remove();
                removed = true;
            }
        }
        return removed;
    }

    private static String depPath(Object dep) {
        Object info = inv0(dep, "getDeploymentInfo");
        String p = info != null ? str(inv0(info, "getContextPath")) : "";
        if (p.length() == 0) {
            Object sc = inv0(dep, "getServletContext");
            if (sc != null) p = str(inv0(sc, "getContextPath"));
        }
        return normCtx(p);
    }

    private static String detectServerInfo(List deployments) {
        if (!deployments.isEmpty()) {
            Object sc = inv0(deployments.get(0), "getServletContext");
            String info = sc != null ? str(inv0(sc, "getServerInfo")) : "";
            if (info.length() > 0) return info;
        }
        return "Undertow";
    }

    private static boolean isRawWs(Class cls) {
        if (cls == null) return false;
        try { cls.getMethod("onReadBinary", new Class[]{Object.class, byte[].class}); return true; } catch (Throwable ignored) {}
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
        if (cls != null) {
            ClassLoader cl = cls.getClassLoader();
            loader = cl != null ? cl.getClass().getName() : "BootstrapClassLoader";
            try {
                ProtectionDomain pd = cls.getProtectionDomain();
                CodeSource cs = pd != null ? pd.getCodeSource() : null;
                URL loc = cs != null ? cs.getLocation() : null;
                if (loc != null) csStr = loc.toString();
            } catch (Throwable ignored) {}
            String res = cls.getName().replace('.', '/') + ".class";
            try { resUrl = cl != null ? cl.getResource(res) : ClassLoader.getSystemResource(res); } catch (Throwable ignored) {}
        } else if (fallback != null && fallback.length() > 0) {
            ClassLoader cl = Thread.currentThread().getContextClassLoader();
            String res = fallback.replace('.', '/') + ".class";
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
                    if (sz < 8) {
                        int cp = Math.min(8 - sz, n);
                        System.arraycopy(buf, 0, hdr, sz, cp);
                    }
                    md.update(buf, 0, n);
                    sz += n;
                }
                if (sz >= 8 && hdr[0] == (byte) 0xCA && hdr[1] == (byte) 0xFE && hdr[2] == (byte) 0xBA && hdr[3] == (byte) 0xBE) {
                    maj = ((hdr[6] & 255) << 8) | (hdr[7] & 255);
                }
                byte[] dg = md.digest();
                char[] hx = new char[dg.length * 2];
                final char[] hex = "0123456789abcdef".toCharArray();
                for (int i = 0; i < dg.length; i++) {
                    int b = dg[i] & 255;
                    hx[i * 2] = hex[b >>> 4];
                    hx[i * 2 + 1] = hex[b & 15];
                }
                sha = new String(hx);
            } catch (Throwable ignored) {
            } finally {
                if (in != null) { try { in.close(); } catch (Throwable ignored) {} }
            }
        }
        return new String[]{loader, csStr, resUrl != null ? "1" : "0", sha, Integer.toString(sz), Integer.toString(maj)};
    }


    private static String limStr(Object v) {
        String s;
        try { s = v == null ? "" : String.valueOf(v); } catch (Throwable t) { return ""; }
        return s.length() > 1024 ? s.substring(0, 1024) + "...(truncated)" : s;
    }

    private static void putLimMap(Map src, Map dst) {
        if (src == null) return;
        for (Iterator it = src.entrySet().iterator(); it.hasNext() && dst.size() < 128;) {
            Map.Entry e = (Map.Entry) it.next();
            if (e.getKey() != null) dst.put(String.valueOf(e.getKey()), limStr(e.getValue()));
        }
    }

    private static int intVal(Object o, int def) { return (o instanceof Number) ? ((Number) o).intValue() : def; }

    private static void appendCtxMeta(StringBuilder sb, Object t) {
        if (t == null) return;
        Object sc = inv0(t, "getServletContext");
        Map ip = new LinkedHashMap();
        Object arr = inv0(t, "findInitParameters");
        if (arr != null && arr.getClass().isArray()) {
            int n = Array.getLength(arr);
            for (int i = 0; i < n && ip.size() < 128; i++) {
                String k = str(Array.get(arr, i));
                if (k.length() > 0) ip.put(k, limStr(inv1(t, "findInitParameter", String.class, k)));
            }
        }
        if (ip.isEmpty()) {
            Object m = inv0(t, "getInitParams");
            if (!(m instanceof Map)) m = inv0(t, "getInitParameters");
            if (m instanceof Map) putLimMap((Map) m, ip);
        }
        if (ip.isEmpty() && sc != null) {
            Object en = inv0(sc, "getInitParameterNames");
            if (en instanceof java.util.Enumeration) {
                java.util.Enumeration e = (java.util.Enumeration) en;
                while (e.hasMoreElements() && ip.size() < 128) {
                    Object k = e.nextElement();
                    if (k instanceof String) ip.put(k, limStr(inv1(sc, "getInitParameter", String.class, k)));
                }
            }
        }
        if (ip.isEmpty()) {
            Object di = inv0(t, "getDeploymentInfo");
            if (di != null && di != t) {
                Object m = inv0(di, "getInitParams");
                if (m instanceof Map) putLimMap((Map) m, ip);
            }
        }
        Map at = new LinkedHashMap();
        if (sc != null) {
            Object en = inv0(sc, "getAttributeNames");
            if (en instanceof java.util.Enumeration) {
                java.util.Enumeration e = (java.util.Enumeration) en;
                while (e.hasMoreElements() && at.size() < 128) {
                    Object k = e.nextElement();
                    if (k instanceof String) at.put(k, limStr(inv1(sc, "getAttribute", String.class, k)));
                }
            }
        }
        if (at.isEmpty()) {
            Object m = inv0(t, "getAttributes");
            if (m instanceof Map) putLimMap((Map) m, at);
        }
        List wf = new ArrayList();
        Object w = inv0(t, "findWelcomeFiles");
        if (w == null) w = inv0(t, "getWelcomeFiles");
        if (w == null && sc != null) w = inv0(sc, "getWelcomeFiles");
        if (w != null && w.getClass().isArray()) {
            int n = Array.getLength(w);
            for (int i = 0; i < n && wf.size() < 128; i++) {
                Object x = Array.get(w, i);
                if (x != null) wf.add(String.valueOf(x));
            }
        } else if (w instanceof List) {
            List l = (List) w;
            for (int i = 0; i < l.size() && wf.size() < 128; i++) {
                Object x = l.get(i);
                if (x != null) wf.add(String.valueOf(x));
            }
        }
        Object maj = inv0(t, "getEffectiveMajorVersion");
        if (maj == null) maj = inv0(t, "getMajorVersion");
        if (maj == null && sc != null) {
            maj = inv0(sc, "getEffectiveMajorVersion");
            if (maj == null) maj = inv0(sc, "getMajorVersion");
        }
        Object min = inv0(t, "getEffectiveMinorVersion");
        if (min == null) min = inv0(t, "getMinorVersion");
        if (min == null && sc != null) {
            min = inv0(sc, "getEffectiveMinorVersion");
            if (min == null) min = inv0(sc, "getMinorVersion");
        }
        if (!ip.isEmpty()) { sb.append(",\"init_params\":"); jmap(sb, ip); }
        if (!at.isEmpty()) { sb.append(",\"attributes\":"); jmap(sb, at); }
        if (!wf.isEmpty()) { sb.append(",\"welcome_files\":"); jarr(sb, wf); }
        int majV = intVal(maj, 0);
        int minV = intVal(min, 0);
        if (majV > 0) sb.append(",\"effective_major_version\":").append(majV).append(",\"effective_minor_version\":").append(minV < 0 ? 0 : minV);
    }

    private static List inspectIfaces(Class cls) {
        List out = new ArrayList();
        Set seen = new HashSet();
        Class cur = cls;
        while (cur != null && cur != Object.class) {
            Class[] ifs = cur.getInterfaces();
            for (int i = 0; i < ifs.length; i++) if (seen.add(ifs[i].getName())) out.add(ifs[i].getName());
            cur = cur.getSuperclass();
        }
        return out;
    }

    private static Set captureActive() {
        Set s = new HashSet();
        String selfName = UndertowContainerPlugin.class.getName();
        ClassLoader pl = UndertowContainerPlugin.class.getClassLoader();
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

    private static Object unsafeFld(Object target, String name) {
        if (target == null) return null;
        try {
            Class uc = Class.forName("sun.misc.Unsafe");
            Field uf = uc.getDeclaredField("theUnsafe");
            uf.setAccessible(true);
            Object u = uf.get(null);
            Class cur = target.getClass();
            Field f = null;
            while (cur != null && f == null) {
                try { f = cur.getDeclaredField(name); } catch (Throwable ignored) {}
                cur = cur.getSuperclass();
            }
            if (f == null) return null;
            Method offM = uc.getMethod("objectFieldOffset", new Class[]{Field.class});
            Long off = (Long) offM.invoke(u, new Object[]{f});
            Method getM = uc.getMethod("getObject", new Class[]{Object.class, Long.TYPE});
            return getM.invoke(u, new Object[]{target, off});
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static boolean isActive(String c1, String c2, Set active) {
        return (c1 != null && c1.length() > 0 && active.contains(c1)) || (c2 != null && c2.length() > 0 && active.contains(c2));
    }

    private static boolean matches(String reqN, String reqC, String compN, String compC, String instC) {
        boolean hn = reqN != null && reqN.length() > 0;
        boolean hc = reqC != null && reqC.length() > 0;
        if (!hn && !hc) return false;
        if (hn && !reqN.equals(compN)) return false;
        if (hc && !reqC.equals(compC) && !reqC.equals(instC)) return false;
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

    private static void addMapList(Map map, String k, String v) {
        if (v == null || v.length() == 0) return;
        List l = (List) map.get(k);
        if (l == null) { l = new ArrayList(); map.put(k, l); }
        if (!l.contains(v)) l.add(v);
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

    private static List toStrList(Object raw) {
        List objs = toObjList(raw);
        List out = new ArrayList(objs.size());
        for (int i = 0; i < objs.size(); i++) {
            String s = str(objs.get(i));
            if (s.length() > 0) out.add(s);
        }
        return out;
    }

    private static Map copyStrMap(Map in) {
        Map out = new LinkedHashMap();
        for (Iterator it = in.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            if (e.getKey() != null) out.put(String.valueOf(e.getKey()), e.getValue() != null ? String.valueOf(e.getValue()) : "");
        }
        return out;
    }

    private static Class loadCls(String name, ClassLoader cl) {
        if (name == null || name.length() == 0) return null;
        if (cl != null) { try { return Class.forName(name, false, cl); } catch (Throwable ignored) {} }
        ClassLoader tc = Thread.currentThread().getContextClassLoader();
        if (tc != null && tc != cl) { try { return Class.forName(name, false, tc); } catch (Throwable ignored) {} }
        try { return Class.forName(name); } catch (Throwable ignored) { return null; }
    }

    private static Object inv0(Object target, String name) {
        if (target == null) return null;
        try { return target.getClass().getMethod(name, new Class[0]).invoke(target, new Object[0]); }
        catch (Throwable ignored) {
            Class cur = target.getClass();
            while (cur != null) {
                Method[] ms = cur.getDeclaredMethods();
                for (int i = 0; i < ms.length; i++) {
                    if (name.equals(ms[i].getName()) && ms[i].getParameterTypes().length == 0) {
                        try { ms[i].setAccessible(true); return ms[i].invoke(target, new Object[0]); } catch (Throwable ignored2) {}
                    }
                }
                cur = cur.getSuperclass();
            }
            return null;
        }
    }

    private static Object inv1(Object target, String name, Class pType, Object arg) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(name, new Class[]{pType});
            m.setAccessible(true);
            return m.invoke(target, new Object[]{arg});
        } catch (Throwable ignored) { return null; }
    }

    private static Object fld(Object target, String name) {
        if (target == null) return null;
        Class cur = target.getClass();
        while (cur != null) {
            try { Field f = cur.getDeclaredField(name); f.setAccessible(true); return f.get(target); } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static String normCtx(String p) {
        if (p == null) return "/";
        String t = p.trim();
        if (t.length() == 0 || "/".equals(t)) return "/";
        if (t.charAt(0) != '/') t = "/" + t;
        while (t.length() > 1 && t.endsWith("/")) t = t.substring(0, t.length() - 1);
        return t;
    }

    private static String normFilterCtx(String p) { return (p == null || p.trim().length() == 0) ? "" : normCtx(p); }
    private static String str(Object o) { return o == null ? "" : String.valueOf(o); }
    private static boolean boolVal(Object o) { return (o instanceof Boolean) && ((Boolean) o).booleanValue(); }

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
        for (int i = 0; i < list.size(); i++) { if (i > 0) sb.append(','); sb.append(js(String.valueOf(list.get(i)))); }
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
            else if (c < 0x20) { String h = Integer.toHexString(c); sb.append("\\u00").append(h.length() < 2 ? "0" : "").append(h); }
            else sb.append(c);
        }
        return sb.append('"').toString();
    }

    private static byte[] utf8(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }
}
