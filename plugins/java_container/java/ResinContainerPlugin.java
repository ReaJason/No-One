import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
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

public final class ResinContainerPlugin {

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
            List webApps = discoverWebApps();
            if (webApps.isEmpty()) {
                putErr(out, "container_not_detected", "No active Resin 3-4 WebApp contexts detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                String filterCtx = normFilterCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", ""))));
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(webApps, filterCtx, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, webApps, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverWebApps() {
        List out = new ArrayList();
        Set seen = new HashSet();
        ClassLoader cl = Thread.currentThread().getContextClassLoader();
        harvestHostHook(out, seen);
        harvestLoader(cl, out, seen);
        harvestLoader(ResinContainerPlugin.class.getClassLoader(), out, seen);

        List loaders = collectLoaders(cl);
        for (int l = 0; l < loaders.size(); l++) {
            ClassLoader cur = (ClassLoader) loaders.get(l);
            try {
                Class si = loadCls("com.caucho.server.dispatch.ServletInvocation", cur);
                if (si != null) {
                    Object req = si.getMethod("getContextRequest", new Class[0]).invoke(null, new Object[0]);
                    if (req != null) {
                        Object wa = inv0(req, "getWebApp");
                        if (!isResinWebApp(wa)) wa = inv0(req, "getServletContext");
                        if (!isResinWebApp(wa)) wa = inv0(req, "getApplication");
                        if (isResinWebApp(wa)) {
                            addUnique(wa, out, seen);
                            Object parent = inv0(wa, "getParent");
                            if (parent != null) walkResinContainer(parent, out, seen, new HashSet(), 0);
                        }
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Class waCls = loadCls("com.caucho.server.webapp.WebApp", cur);
                if (waCls != null) {
                    Object wa = invStatic0(waCls, "getCurrent");
                    if (wa == null) wa = invStatic0(waCls, "getLocal");
                    if (isResinWebApp(wa)) {
                        addUnique(wa, out, seen);
                        Object parent = inv0(wa, "getParent");
                        if (parent != null) walkResinContainer(parent, out, seen, new HashSet(), 0);
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Class srvCls = loadCls("com.caucho.server.cluster.Server", cur);
                if (srvCls != null) {
                    Object srv = invStatic0(srvCls, "getCurrent");
                    if (srv == null) srv = invStatic0(srvCls, "getLocal");
                    if (srv != null) walkResinContainer(srv, out, seen, new HashSet(), 0);
                }
            } catch (Throwable ignored) {}
            try {
                Class resinCls = loadCls("com.caucho.server.resin.Resin", cur);
                if (resinCls != null) {
                    Object resin = invStatic0(resinCls, "getCurrent");
                    if (resin == null) resin = invStatic0(resinCls, "getLocal");
                    if (resin == null) {
                        Object rl = staticFld(resinCls, "_resinLocal");
                        if (rl != null) resin = inv1(rl, "get", ClassLoader.class, cur);
                    }
                    if (resin != null) {
                        walkResinContainer(inv0(resin, "getServer"), out, seen, new HashSet(), 0);
                        walkResinContainer(fld(resin, "_servletSystem"), out, seen, new HashSet(), 0);
                    }
                }
            } catch (Throwable ignored) {}
        }

        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { harvestLoader(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
        }
        return out;
    }

    private static void harvestHostHook(List out, Set seen) {
        ClassLoader pl = ResinContainerPlugin.class.getClassLoader();
        if (pl == null) return;
        Object hook = fld(pl, "hostHook");
        if (hook == null) hook = pl.getClass().getClassLoader();
        if (hook == null) return;
        Object tl = fld(hook, "rawWriterHelper");
        if (tl instanceof ThreadLocal) harvestRawHelper(((ThreadLocal) tl).get(), out, seen);
        Object sessions = fld(hook, "rawSessions");
        if (sessions instanceof Map) {
            try {
                Object[] keys = ((Map) sessions).keySet().toArray();
                for (int i = 0; i < keys.length; i++) harvestRawHelper(keys[i], out, seen);
            } catch (Throwable ignored) {}
        }
    }

    private static void harvestRawHelper(Object helper, List out, Set seen) {
        if (helper == null) return;
        Object req = fld(helper, "servletRequest");
        if (req == null) return;
        Object wa = inv0(req, "getWebApp");
        if (wa == null) wa = inv0(req, "getServletContext");
        if (isResinWebApp(wa)) {
            addUnique(wa, out, seen);
            Object parent = inv0(wa, "getParent");
            if (parent != null) walkResinContainer(parent, out, seen, new HashSet(), 0);
        }
    }

    private static List collectLoaders(ClassLoader cl) {
        List q = new ArrayList();
        Set v = new HashSet();
        if (cl != null && v.add(cl)) q.add(cl);
        ClassLoader pl = ResinContainerPlugin.class.getClassLoader();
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

    private static void harvestLoader(ClassLoader start, List out, Set seen) {
        if (start == null) return;
        List q = new ArrayList();
        Set v = new HashSet();
        q.add(start);
        for (int idx = 0; idx < q.size(); idx++) {
            ClassLoader cl = (ClassLoader) q.get(idx);
            if (cl == null || !v.add(cl)) continue;
            Object owner = inv0(cl, "getOwner");
            if (owner == null) owner = fld(cl, "_owner");
            if (isResinWebApp(owner)) {
                addUnique(owner, out, seen);
                Object parent = inv0(owner, "getParent");
                if (parent != null) walkResinContainer(parent, out, seen, new HashSet(), 0);
            } else if (owner != null && owner.getClass().getName().startsWith("com.caucho.server.")) {
                walkResinContainer(owner, out, seen, new HashSet(), 0);
            }
            Object attrs = fld(cl, "_attributes");
            if (attrs instanceof Map) {
                try {
                    Object[] vals = ((Map) attrs).values().toArray();
                    for (int a = 0; a < vals.length; a++) {
                        Object val = vals[a];
                        if (val == null) continue;
                        if (isResinWebApp(val)) addUnique(val, out, seen);
                        else if (val.getClass().getName().startsWith("com.caucho.server.")) {
                            walkResinContainer(val, out, seen, new HashSet(), 0);
                            walkResinContainer(fld(val, "_servletSystem"), out, seen, new HashSet(), 0);
                        }
                    }
                } catch (Throwable ignored) {}
            }
            ClassLoader p = cl.getParent();
            if (p != null && !v.contains(p)) q.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !v.contains(d)) q.add(d);
        }
    }

    private static void walkResinContainer(Object node, List out, Set seen, Set visited, int depth) {
        if (node == null || depth > 8 || !visited.add(new Integer(System.identityHashCode(node)))) return;
        if (isResinWebApp(node)) { addUnique(node, out, seen); return; }
        String[] methods = new String[]{"getHostList", "getHosts", "getWebAppList", "getWebApps", "getApplications", "getControllers", "getEntryList"};
        for (int m = 0; m < methods.length; m++) {
            List list = toObjList(inv0(node, methods[m]));
            for (int i = 0; i < list.size(); i++) walkResinContainer(list.get(i), out, seen, visited, depth + 1);
        }
        walkResinContainer(inv0(node, "getDeployInstance"), out, seen, visited, depth + 1);
        walkResinContainer(inv0(node, "getWebApp"), out, seen, visited, depth + 1);
        walkResinContainer(inv0(node, "getWebAppContainer"), out, seen, visited, depth + 1);
        walkResinContainer(inv0(node, "getHostContainer"), out, seen, visited, depth + 1);
        walkResinContainer(inv0(node, "getWebAppGenerator"), out, seen, visited, depth + 1);
        walkResinContainer(inv0(node, "getHostGenerator"), out, seen, visited, depth + 1);
        String[] fields = new String[]{"_webappMap", "_webAppList", "_webApps", "_webAppContainer", "_hostContainer", "_hosts", "_hostList", "_entries", "_controllerList", "_controllers", "_deployInstance", "_webAppDeploy", "_hostDeploy", "_server", "_resin"};
        for (int f = 0; f < fields.length; f++) {
            Object raw = fld(node, fields[f]);
            if (raw instanceof Map) {
                for (Iterator it = ((Map) raw).values().iterator(); it.hasNext();) {
                    Object entry = it.next();
                    Object wa = inv0(entry, "getWebApp");
                    walkResinContainer(wa != null ? wa : entry, out, seen, visited, depth + 1);
                }
            } else if (raw instanceof Collection || (raw != null && raw.getClass().isArray())) {
                List list = toObjList(raw);
                for (int i = 0; i < list.size(); i++) walkResinContainer(list.get(i), out, seen, visited, depth + 1);
            } else if (raw != null) {
                walkResinContainer(raw, out, seen, visited, depth + 1);
            }
        }
    }

    private static Object invStatic0(Class cls, String name) {
        if (cls == null) return null;
        try {
            Method m = cls.getMethod(name, new Class[0]);
            m.setAccessible(true);
            return m.invoke(null, new Object[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static boolean isResinWebApp(Object o) {
        if (o == null) return false;
        Class c = o.getClass();
        while (c != null && c != Object.class) {
            if ("com.caucho.server.webapp.WebApp".equals(c.getName())) return true;
            c = c.getSuperclass();
        }
        return false;
    }

    private static void handleRemove(Map args, Map out, List webApps, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String ctxPath = normCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", "/"))));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String filterCtx = normFilterCtx(getArg(args, "fc", getArg(args, "fctx", getArg(args, "filter_context_path", ""))));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        Object wa = null;
        for (int i = 0; i < webApps.size(); i++) {
            if (ctxPath.equals(ctxPath(webApps.get(i)))) { wa = webApps.get(i); break; }
        }
        if (wa == null) { putErr(out, "context_not_found", "Resin WebApp not found: " + ctxPath); return; }

        String[] err = new String[2];
        boolean ok;
        if ("filter".equals(type)) ok = removeFilter(wa, name, clsName, false, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(wa, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(wa, name, clsName, force, active, err);
        else if ("websocket".equals(type)) ok = removeFilter(wa, name, clsName, true, force, active, err);
        else { putErr(out, "invalid_type", "Unsupported Resin component type: " + type); return; }

        if (!ok) {
            putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : ("Target " + type + " not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(webApps, filterCtx, true, true, active)));
    }

    private static String buildSnapshot(List webApps, String filterCtx, boolean includeRemoved, boolean removed, Set active) {
        StringBuilder ctxJson = new StringBuilder(256);
        StringBuilder compJson = new StringBuilder(4096);
        int ctxCount = 0;
        int[] compCount = new int[]{0};

        for (int i = 0; i < webApps.size(); i++) {
            Object wa = webApps.get(i);
            String path = ctxPath(wa);
            if (filterCtx.length() > 0 && !filterCtx.equals(path)) continue;
            if (ctxCount++ > 0) ctxJson.append(',');
            String docBase = str(inv0(wa, "getRootDirectory"));
            if (docBase.length() == 0) docBase = str(inv0(wa, "getAppDir"));
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":").append(js(docBase))
                    .append(",\"state\":").append(js(str(inv0(wa, "getState")).length() > 0 ? str(inv0(wa, "getState")) : "ACTIVE"))
                    .append(",\"display_name\":").append(js(str(inv0(wa, "getServletContextName"))))
                    ;
            appendCtxMeta(ctxJson, wa);
            ctxJson.append('}');

            appendServlets(compJson, compCount, wa, path, active);
            appendFilters(compJson, compCount, wa, path, active);
            appendListeners(compJson, compCount, wa, path, active);
        }

        String info = !webApps.isEmpty() ? str(inv0(webApps.get(0), "getServerInfo")) : "";
        if (info.length() == 0) info = "Resin";
        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"resin\",\"server_info\":").append(js(info));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object wa, String path, Set active) {
        Object sm = fld(wa, "_servletManager");
        Object mapper = fld(wa, "_servletMapper");
        Map cfgs = new LinkedHashMap();
        if (sm != null && fld(sm, "_servlets") instanceof Map) cfgs.putAll((Map) fld(sm, "_servlets"));

        Map urlsByName = new HashMap();
        if (mapper != null) {
            List maps = toObjList(fld(mapper, "_servletMap"));
            if (maps.isEmpty()) maps = toObjList(fld(mapper, "_urlPatterns"));
            for (int i = 0; i < maps.size(); i++) {
                Object m = maps.get(i);
                String sn = str(inv0(m, "getServletName"));
                if (sn.length() == 0) sn = str(fld(m, "_servletName"));
                if (sn.length() == 0) continue;
                collectPatterns(m, urlsByName, sn);
            }
            Object smap = fld(mapper, "_servletMap");
            if (smap != null && fld(smap, "_regexps") != null) {
                List regs = toObjList(fld(smap, "_regexps"));
                for (int i = 0; i < regs.size(); i++) {
                    Object r = regs.get(i);
                    String pat = str(fld(r, "_urlPattern"));
                    Object val = fld(r, "_value");
                    String sn = val != null ? str(inv0(val, "getServletName")) : "";
                    if (sn.length() == 0 && val instanceof String) sn = (String) val;
                    if (sn.length() > 0 && pat.length() > 0) addMapList(urlsByName, sn, pat);
                }
            }
        }

        int idx = 0;
        for (Iterator it = cfgs.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object cfg = e.getValue();
            if (cfg == null) continue;
            String sc = str(inv0(cfg, "getServletClassName"));
            if (sc.length() == 0) sc = str(fld(cfg, "_servletClassName"));
            Object inst = fld(cfg, "_servlet");
            if (inst == null) inst = fld(cfg, "_instance");
            Class tc = inst != null ? inst.getClass() : (Class) inv0(cfg, "getServletClass");
            if (tc == null) tc = loadCtxCls(wa, sc);
            if (sc.length() == 0 && tc != null) sc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = inv0(cfg, "getInitParamMap");
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            appendComp(sb, cnt, "servlet", path, "context", sn, sc, ic, idx++,
                    (List) urlsByName.get(sn), null, params, intVal(inv0(cfg, "getLoadOnStartup"), -1),
                    boolVal(inv0(cfg, "isAsyncSupported")), true, false, "", tc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object wa, String path, Set active) {
        Object fm = fld(wa, "_filterManager");
        Object mapper = fld(wa, "_filterMapper");

        Map cfgs = new LinkedHashMap();
        if (fm != null && fld(fm, "_filters") instanceof Map) cfgs.putAll((Map) fld(fm, "_filters"));
        Map instMap = (fm != null && fld(fm, "_instances") instanceof Map) ? (Map) fld(fm, "_instances") : Collections.EMPTY_MAP;

        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        List ordered = new ArrayList();
        if (mapper != null) {
            List fms = toObjList(fld(mapper, "_filterMap"));
            for (int i = 0; i < fms.size(); i++) {
                Object m = fms.get(i);
                String fn = str(inv0(m, "getFilterName"));
                if (fn.length() == 0) fn = str(fld(m, "_filterName"));
                if (fn.length() == 0) continue;
                if (!ordered.contains(fn)) ordered.add(fn);
                if (!cfgs.containsKey(fn) && inv0(m, "getFilterConfig") != null) cfgs.put(fn, inv0(m, "getFilterConfig"));
                collectPatterns(m, urlsByName, fn);
                List svls = toObjList(inv0(m, "getServletNames"));
                for (int k = 0; k < svls.size(); k++) addMapList(svlsByName, fn, str(svls.get(k)));
                String singleSvl = str(inv0(m, "getServletName"));
                if (singleSvl.length() > 0) addMapList(svlsByName, fn, singleSvl);
            }
        }
        for (Iterator it = cfgs.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (k != null && !ordered.contains(String.valueOf(k))) ordered.add(String.valueOf(k));
        }

        for (int i = 0; i < ordered.size(); i++) {
            String fn = (String) ordered.get(i);
            Object cfg = cfgs.get(fn);
            String fc = cfg != null ? str(inv0(cfg, "getFilterClassName")) : "";
            if (fc.length() == 0 && cfg != null) fc = str(fld(cfg, "_filterClassName"));
            Object inst = instMap.get(fn);
            if (inst == null && cfg != null) inst = fld(cfg, "_filter");
            if (inst == null && cfg != null) inst = fld(cfg, "_instance");
            Class tc = inst != null ? inst.getClass() : (cfg != null ? (Class) inv0(cfg, "getFilterClass") : null);
            if (tc == null) tc = loadCtxCls(wa, fc);
            if (fc.length() == 0 && tc != null) fc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = cfg != null ? inv0(cfg, "getInitParamMap") : null;
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            String compType = isRawWs(tc) ? "websocket" : "filter";
            appendComp(sb, cnt, compType, path, "context", fn, fc, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), params, -1,
                    cfg != null && boolVal(inv0(cfg, "isAsyncSupported")),
                    cfgs.containsKey(fn), false, "", tc, active);
        }
    }

    private static void collectPatterns(Object mapping, Map out, String key) {
        List pats = toObjList(inv0(mapping, "getURLPatterns"));
        for (int i = 0; i < pats.size(); i++) addMapList(out, key, str(pats.get(i)));
        String single = str(inv0(mapping, "getURLPattern"));
        if (single.length() > 0) addMapList(out, key, single);
        Object up = inv0(mapping, "getUrlPattern");
        if (up != null) {
            List sub = toObjList(fld(up, "_urlPatterns"));
            for (int i = 0; i < sub.size(); i++) addMapList(out, key, str(sub.get(i)));
        }
        List direct = toObjList(fld(mapping, "_urlPatterns"));
        for (int i = 0; i < direct.size(); i++) addMapList(out, key, str(direct.get(i)));
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object wa, String path, Set active) {
        Set seen = new HashSet();
        int idx = 0;
        String[][] slots = new String[][]{
            {"_requestListeners", "request"},
            {"_requestAttributeListeners", "request"},
            {"_contextListeners", "context"},
            {"_contextAttributeListeners", "context"},
            {"_sessionListeners", "session"},
            {"_sessionAttributeListeners", "session"},
            {"_listeners", "event"}
        };
        for (int s = 0; s < slots.length; s++) {
            List list = toObjList(fld(wa, slots[s][0]));
            for (int i = 0; i < list.size(); i++) {
                Object l = list.get(i);
                if (l == null || !seen.add(new Integer(System.identityHashCode(l)))) continue;
                Class lc = l.getClass();
                String cn = lc.getName();
                appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                        null, null, null, -1, false, true, false, slots[s][1], lc, active);
            }
        }
    }

    private static boolean removeFilter(Object wa, String name, String clsName, boolean rawWsOnly, boolean force, Set active, String[] err) {
        Object fm = fld(wa, "_filterManager");
        if (fm == null) return false;
        Map filters = (fld(fm, "_filters") instanceof Map) ? (Map) fld(fm, "_filters") : null;
        Map instMap = (fld(fm, "_instances") instanceof Map) ? (Map) fld(fm, "_instances") : null;
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        if (filters != null) {
            for (Iterator it = filters.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String fn = String.valueOf(e.getKey());
                Object cfg = e.getValue();
                String fc = cfg != null ? str(inv0(cfg, "getFilterClassName")) : "";
                if (fc.length() == 0 && cfg != null) fc = str(fld(cfg, "_filterClassName"));
                Object inst = instMap != null ? instMap.get(fn) : null;
                if (inst == null && cfg != null) inst = fld(cfg, "_filter");
                Class tc = inst != null ? inst.getClass() : loadCtxCls(wa, fc);
                String ic = inst != null ? inst.getClass().getName() : "";
                if (rawWsOnly && !isRawWs(tc)) continue;
                if (matches(name, clsName, fn, fc, ic)) {
                    targetName = fn; targetCls = fc; targetInst = ic; break;
                }
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Resin filter without force=true: " + targetName;
            return false;
        }
        filters.remove(targetName);
        if (instMap != null) instMap.remove(targetName);
        String[] mappers = new String[]{"_filterMapper", "_dispatchFilterMapper", "_forwardFilterMapper", "_includeFilterMapper", "_errorFilterMapper"};
        for (int i = 0; i < mappers.length; i++) {
            Object mp = fld(wa, mappers[i]);
            Object rawList = mp != null ? fld(mp, "_filterMap") : null;
            if (rawList instanceof List) {
                List list = (List) rawList;
                for (int j = list.size() - 1; j >= 0; j--) {
                    Object item = list.get(j);
                    String fn = str(inv0(item, "getFilterName"));
                    if (fn.length() == 0) fn = str(fld(item, "_filterName"));
                    if (targetName.equals(fn)) list.remove(j);
                }
            }
        }
        inv0(wa, "clearCache");
        return true;
    }

    private static boolean removeServlet(Object wa, String name, String clsName, boolean force, Set active, String[] err) {
        Object sm = fld(wa, "_servletManager");
        if (sm == null) return false;
        Map servlets = (fld(sm, "_servlets") instanceof Map) ? (Map) fld(sm, "_servlets") : null;
        if (servlets == null) return false;
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        for (Iterator it = servlets.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object cfg = e.getValue();
            String sc = cfg != null ? str(inv0(cfg, "getServletClassName")) : "";
            Object inst = cfg != null ? fld(cfg, "_servlet") : null;
            String ic = inst != null ? inst.getClass().getName() : "";
            if (matches(name, clsName, sn, sc, ic)) {
                targetName = sn; targetCls = sc; targetInst = ic; break;
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Resin servlet without force=true: " + targetName;
            return false;
        }
        servlets.remove(targetName);
        if (fld(sm, "_servletList") instanceof List) {
            List list = (List) fld(sm, "_servletList");
            for (int i = list.size() - 1; i >= 0; i--) {
                if (targetName.equals(str(inv0(list.get(i), "getServletName")))) list.remove(i);
            }
        }
        Object mapper = fld(wa, "_servletMapper");
        if (mapper != null) {
            if (fld(mapper, "_servletNames") instanceof Map) ((Map) fld(mapper, "_servletNames")).remove(targetName);
            Object smap = fld(mapper, "_servletMap");
            if (smap instanceof List) {
                List list = (List) smap;
                for (int i = list.size() - 1; i >= 0; i--) {
                    if (targetName.equals(str(inv0(list.get(i), "getServletName")))) list.remove(i);
                }
            } else if (smap != null && fld(smap, "_regexps") instanceof List) {
                List regs = (List) fld(smap, "_regexps");
                for (int i = regs.size() - 1; i >= 0; i--) {
                    Object val = fld(regs.get(i), "_value");
                    if (targetName.equals(str(val)) || targetName.equals(str(inv0(val, "getServletName")))) regs.remove(i);
                }
            }
        }
        inv0(wa, "clearCache");
        return true;
    }

    private static boolean removeListener(Object wa, String name, String clsName, boolean force, Set active, String[] err) {
        String[] slots = new String[]{"_requestListeners", "_requestAttributeListeners", "_contextListeners", "_contextAttributeListeners", "_sessionListeners", "_sessionAttributeListeners", "_listeners"};
        boolean removed = false;
        for (int s = 0; s < slots.length; s++) {
            Object raw = fld(wa, slots[s]);
            if (raw instanceof List) {
                List list = (List) raw;
                for (int i = list.size() - 1; i >= 0; i--) {
                    Object l = list.get(i);
                    if (l == null) continue;
                    String cn = l.getClass().getName();
                    if (matches(name, clsName, cn + "#" + i, cn, cn) || (name.length() == 0 && clsName.equals(cn))) {
                        if (!force && isActive(cn, cn, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active Resin listener without force=true: " + cn;
                            return false;
                        }
                        list.remove(i);
                        removed = true;
                    }
                }
            } else if (raw != null && raw.getClass().isArray()) {
                int n = Array.getLength(raw);
                List kept = new ArrayList();
                boolean hit = false;
                for (int i = 0; i < n; i++) {
                    Object l = Array.get(raw, i);
                    if (l != null) {
                        String cn = l.getClass().getName();
                        if (!hit && (matches(name, clsName, cn + "#" + i, cn, cn) || (name.length() == 0 && clsName.equals(cn)))) {
                            if (!force && isActive(cn, cn, active)) {
                                err[0] = "cannot_remove_active_endpoint";
                                err[1] = "Refusing to remove active Resin listener without force=true: " + cn;
                                return false;
                            }
                            hit = true;
                            continue;
                        }
                    }
                    kept.add(l);
                }
                if (hit) {
                    Object na = Array.newInstance(raw.getClass().getComponentType(), kept.size());
                    for (int i = 0; i < kept.size(); i++) Array.set(na, i, kept.get(i));
                    setFld(wa, slots[s], na);
                    removed = true;
                }
            }
        }
        if (removed) inv0(wa, "clearCache");
        return removed;
    }

    private static String ctxPath(Object wa) { return normCtx(str(inv0(wa, "getContextPath"))); }

    private static Class loadCtxCls(Object wa, String name) {
        if (name == null || name.length() == 0) return null;
        ClassLoader cl = (ClassLoader) inv0(wa, "getClassLoader");
        return loadCls(name, cl);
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
            List urls, List svls, Map params, int loadOnStartup,
            boolean async, boolean declared, boolean basic, String listenerKind, Class targetCls, Set active) {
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
        String selfName = ResinContainerPlugin.class.getName();
        ClassLoader pl = ResinContainerPlugin.class.getClassLoader();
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

    private static Object fld(Object target, String name) {
        if (target == null) return null;
        Class cur = target.getClass();
        while (cur != null) {
            try { Field f = cur.getDeclaredField(name); f.setAccessible(true); return f.get(target); } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Object staticFld(Class cls, String name) {
        if (cls == null) return null;
        try { Field f = cls.getDeclaredField(name); f.setAccessible(true); return f.get(null); }
        catch (Throwable ignored) { return null; }
    }

    private static Object inv1(Object target, String name, Class pType, Object arg) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(name, new Class[]{pType});
            m.setAccessible(true);
            return m.invoke(target, new Object[]{arg});
        } catch (Throwable ignored) { return null; }
    }

    private static void setFld(Object target, String name, Object val) {
        if (target == null) return;
        Class cur = target.getClass();
        while (cur != null) {
            try { Field f = cur.getDeclaredField(name); f.setAccessible(true); f.set(target, val); return; } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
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
