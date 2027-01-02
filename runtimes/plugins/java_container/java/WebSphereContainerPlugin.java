import java.lang.ref.Reference;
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

public final class WebSphereContainerPlugin {

    private static final Map CACHED_WEBAPPS = Collections.synchronizedMap(new HashMap());

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) { CACHED_WEBAPPS.clear(); return true; }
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
                putErr(out, "container_not_detected", "No active WebSphere / Open Liberty WebApp instances detected");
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

        try {
            Class rsCls = loadCls("com.ibm.wsspi.webcontainer.WebContainerRequestState", cl);
            if (rsCls != null) {
                Object state = rsCls.getMethod("getInstance", new Class[]{Boolean.TYPE}).invoke(null, new Object[]{Boolean.FALSE});
                harvestState(state, out, seen);
            }
        } catch (Throwable ignored) {}

        try {
            Class wcCls = loadCls("com.ibm.ws.webcontainer.WebContainer", cl);
            if (wcCls != null) {
                Object wc = wcCls.getMethod("getWebContainer", new Class[0]).invoke(null, new Object[0]);
                walkWsGraph(wc, out, seen, new HashSet(), 0);
            }
        } catch (Throwable ignored) {}

        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            Object wstl = fld(t, "wsThreadLocals");
            if (wstl != null && wstl.getClass().isArray()) {
                int n = Array.getLength(wstl);
                for (int j = 0; j < n; j++) walkWsGraph(Array.get(wstl, j), out, seen, new HashSet(), 0);
            }
            scanThreadLocals(t, "threadLocals", out, seen);
            scanThreadLocals(t, "inheritableThreadLocals", out, seen);
        }

        synchronized (CACHED_WEBAPPS) {
            for (Iterator it = CACHED_WEBAPPS.values().iterator(); it.hasNext();) {
                registerWebApp(it.next(), out, seen);
            }
        }
        return out;
    }

    private static void registerWebApp(Object wa, List out, Set seen) {
        if (!isWsWebApp(wa)) return;
        addUnique(wa, out, seen);
        CACHED_WEBAPPS.put(ctxPath(wa), wa);
    }

    private static void harvestState(Object state, List out, Set seen) {
        if (state == null) return;
        Object req = inv0(state, "getCurrentThreadsIExtendedRequest");
        if (req == null) req = fld(state, "currentThreadsIExtendedRequest");
        if (req != null) {
            Object dc = inv0(req, "getWebAppDispatcherContext");
            if (dc == null) dc = fld(req, "_dispatchContext");
            Object wa = dc != null ? inv0(dc, "getWebApp") : null;
            if (wa == null && dc != null) wa = fld(dc, "_webapp");
            registerWebApp(wa, out, seen);
        }
    }

    private static void scanThreadLocals(Thread t, String fieldName, List out, Set seen) {
        Object map = fld(t, fieldName);
        Object table = map != null ? fld(map, "table") : null;
        if (table == null || !table.getClass().isArray()) return;
        int n = Array.getLength(table);
        for (int i = 0; i < n; i++) {
            Object entry = Array.get(table, i);
            if (entry == null) continue;
            Object val = fld(entry, "value");
            if (val instanceof Reference) val = ((Reference) val).get();
            if (val == null) continue;
            String cn = val.getClass().getName();
            if (cn.indexOf("WebContainerRequestState") >= 0) harvestState(val, out, seen);
            else if (cn.startsWith("com.ibm.ws.")) walkWsGraph(val, out, seen, new HashSet(), 0);
        }
    }

    private static void walkWsGraph(Object obj, List out, Set seen, Set visited, int depth) {
        if (obj == null || depth > 5 || !visited.add(new Integer(System.identityHashCode(obj)))) return;
        if (isWsWebApp(obj)) { registerWebApp(obj, out, seen); return; }
        String cn = obj.getClass().getName();
        if (obj.getClass().isArray()) {
            int n = Array.getLength(obj);
            for (int i = 0; i < n && i < 64; i++) walkWsGraph(Array.get(obj, i), out, seen, visited, depth + 1);
            return;
        }
        if (obj instanceof Map) {
            for (Iterator it = ((Map) obj).values().iterator(); it.hasNext();) walkWsGraph(it.next(), out, seen, visited, depth + 1);
            return;
        }
        if (obj instanceof Collection) {
            for (Iterator it = ((Collection) obj).iterator(); it.hasNext();) walkWsGraph(it.next(), out, seen, visited, depth + 1);
            return;
        }
        if (!cn.startsWith("com.ibm.ws.") && !cn.startsWith("com.ibm.wsspi.")) return;
        Object wa = inv0(obj, "getWebApp");
        if (isWsWebApp(wa)) { registerWebApp(wa, out, seen); return; }
        Class cur = obj.getClass();
        while (cur != null && cur != Object.class) {
            Field[] fs = cur.getDeclaredFields();
            for (int i = 0; i < fs.length; i++) {
                if ((fs[i].getModifiers() & 8) != 0 || fs[i].getType().isPrimitive()) continue;
                try { fs[i].setAccessible(true); walkWsGraph(fs[i].get(obj), out, seen, visited, depth + 1); }
                catch (Throwable ignored) {}
            }
            cur = cur.getSuperclass();
        }
    }

    private static boolean isWsWebApp(Object o) {
        if (o == null) return false;
        Class cur = o.getClass();
        while (cur != null) {
            if ("com.ibm.ws.webcontainer.webapp.WebApp".equals(cur.getName())) return true;
            cur = cur.getSuperclass();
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
        if (wa == null) { putErr(out, "context_not_found", "WebApp context not found: " + ctxPath); return; }

        String[] err = new String[2];
        boolean ok;
        if ("filter".equals(type)) ok = removeFilter(wa, name, clsName, false, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(wa, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(wa, name, clsName, force, active, err);
        else if ("websocket".equals(type)) {
            ok = removeJsrWs(wa, name, clsName, force, active, err);
            if (!ok && err[0] == null) ok = removeFilter(wa, name, clsName, true, force, active, err);
        }
        else { putErr(out, "invalid_type", "Unsupported WebSphere component type: " + type); return; }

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
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":").append(js(str(inv0(wa, "getDocumentRoot"))))
                    .append(",\"state\":\"STARTED\"")
                    .append(",\"display_name\":").append(js(str(inv0(wa, "getServletContextName"))))
                    ;
            appendCtxMeta(ctxJson, wa);
            ctxJson.append('}');

            appendServlets(compJson, compCount, wa, path, active);
            appendFilters(compJson, compCount, wa, path, active);
            appendListeners(compJson, compCount, wa, path, active);
            appendJsrWebSockets(compJson, compCount, wa, path, active);
        }

        String info = !webApps.isEmpty() ? str(inv0(webApps.get(0), "getServerInfo")) : "";
        if (info.length() == 0) info = prop("wlp.install.dir").length() > 0 ? "Open Liberty" : "IBM WebSphere";
        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"websphere\",\"server_info\":").append(js(info));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object wa, String path, Set active) {
        Object cfg = inv0(wa, "getConfiguration");
        if (cfg == null) cfg = fld(wa, "config");
        if (cfg == null) return;

        Map urlsByName = new HashMap();
        Object mappings = inv0(cfg, "getServletMappings");
        if (mappings == null) mappings = fld(cfg, "servletMappings");
        if (mappings instanceof Map) {
            for (Iterator it = ((Map) mappings).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String key = str(e.getKey());
                Object val = e.getValue();
                if (val instanceof Collection) {
                    for (Iterator vit = ((Collection) val).iterator(); vit.hasNext();) addMapList(urlsByName, key, str(vit.next()));
                } else if (val != null) {
                    String sn = str(inv0(val, "getServletName"));
                    if (sn.length() > 0) addMapList(urlsByName, sn, key);
                    else addMapList(urlsByName, str(val), key);
                }
            }
        }

        Map infos = new LinkedHashMap();
        Object rawInfos = fld(cfg, "servletInfo");
        if (!(rawInfos instanceof Map)) rawInfos = fld(cfg, "servletInfos");
        if (rawInfos instanceof Map) infos.putAll((Map) rawInfos);
        Object iter = inv0(cfg, "getServletInfos");
        if (iter instanceof Iterator) {
            for (Iterator it = (Iterator) iter; it.hasNext();) {
                Object si = it.next();
                String sn = str(inv0(si, "getServletName"));
                if (sn.length() > 0 && !infos.containsKey(sn)) infos.put(sn, si);
            }
        }

        int idx = 0;
        for (Iterator it = infos.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object si = e.getValue();
            if (si == null) continue;
            String sc = str(inv0(si, "getClassName"));
            Object wrapper = inv0(si, "getServletWrapper");
            Object inst = wrapper != null ? inv0(wrapper, "getTarget") : inv0(si, "getServlet");
            if (inst == null && wrapper != null) inst = fld(wrapper, "theServlet");
            Class tc = inst != null ? inst.getClass() : (Class) inv0(si, "getServletClass");
            if (tc == null) tc = loadCtxCls(wa, sc);
            if (sc.length() == 0 && tc != null) sc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            List urls = (List) urlsByName.get(sn);
            if (urls == null) {
                List m = toObjList(inv0(si, "getMappings"));
                if (!m.isEmpty()) {
                    urls = new ArrayList();
                    for (int k = 0; k < m.size(); k++) urls.add(str(m.get(k)));
                }
            }
            Object pm = inv0(si, "getInitParams");
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            appendComp(sb, cnt, "servlet", path, "context", sn, sc, ic, idx++,
                    urls, null, params, intVal(inv0(si, "getStartUpWeight"), -1),
                    boolVal(inv0(si, "isAsyncSupported")), true, false, "", tc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object wa, String path, Set active) {
        Object cfg = inv0(wa, "getConfiguration");
        if (cfg == null) cfg = fld(wa, "config");
        Object fm = inv0(wa, "getFilterManager");
        if (fm == null) fm = fld(wa, "filterManager");

        Map infos = new LinkedHashMap();
        if (cfg != null) {
            Object raw = fld(cfg, "filterInfo");
            if (!(raw instanceof Map)) raw = fld(cfg, "filterInfos");
            if (raw instanceof Map) infos.putAll((Map) raw);
        }
        Map wrappers = (fm != null && fld(fm, "_filterWrappers") instanceof Map) ? (Map) fld(fm, "_filterWrappers") : Collections.EMPTY_MAP;

        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        List ordered = new ArrayList();

        List uriMaps = cfg != null ? toObjList(inv0(cfg, "getUriFilterMappings")) : new ArrayList();
        if (uriMaps.isEmpty() && fm != null) uriMaps = toObjList(fld(fm, "_uriFilterMappings"));
        for (int i = 0; i < uriMaps.size(); i++) {
            Object m = uriMaps.get(i);
            Object fc = inv0(m, "getFilterConfig");
            String fn = fc != null ? str(inv0(fc, "getName")) : str(inv0(m, "getFilterName"));
            if (fn.length() == 0) continue;
            if (!ordered.contains(fn)) ordered.add(fn);
            if (fc != null && !infos.containsKey(fn)) infos.put(fn, fc);
            String pat = str(inv0(m, "getUrlPattern"));
            if (pat.length() == 0) pat = str(fld(m, "uri"));
            if (pat.length() > 0) addMapList(urlsByName, fn, pat);
        }

        List svlMaps = cfg != null ? toObjList(inv0(cfg, "getServletFilterMappings")) : new ArrayList();
        for (int i = 0; i < svlMaps.size(); i++) {
            Object m = svlMaps.get(i);
            Object fc = inv0(m, "getFilterConfig");
            String fn = fc != null ? str(inv0(fc, "getName")) : "";
            if (fn.length() == 0) continue;
            if (!ordered.contains(fn)) ordered.add(fn);
            if (!infos.containsKey(fn)) infos.put(fn, fc);
            String sn = str(inv0(m, "getServletName"));
            if (sn.length() > 0) addMapList(svlsByName, fn, sn);
        }

        for (Iterator it = infos.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (k != null && !ordered.contains(String.valueOf(k))) ordered.add(String.valueOf(k));
        }
        for (Iterator it = wrappers.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (k != null && !ordered.contains(String.valueOf(k))) ordered.add(String.valueOf(k));
        }

        for (int i = 0; i < ordered.size(); i++) {
            String fn = (String) ordered.get(i);
            Object fi = infos.get(fn);
            Object fw = wrappers.get(fn);
            if (fi == null && fw != null) fi = inv0(fw, "getFilterConfig");
            String fcName = fi != null ? str(inv0(fi, "getFilterClassName")) : "";
            Object inst = fw != null ? inv0(fw, "getFilterInstance") : null;
            if (inst == null && fw != null) inst = fld(fw, "_filterInstance");
            if (inst == null && fi != null) inst = fld(fi, "filterInstance");
            Class tc = inst != null ? inst.getClass() : (fi != null ? (Class) inv0(fi, "getFilterClass") : null);
            if (tc == null) tc = loadCtxCls(wa, fcName);
            if (fcName.length() == 0 && tc != null) fcName = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            String compType = isRawWs(tc) ? "websocket" : "filter";
            appendComp(sb, cnt, compType, path, "context", fn, fcName, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), null, -1,
                    fi != null && boolVal(inv0(fi, "isAsyncSupported")),
                    infos.containsKey(fn), false, "", tc, active);
        }
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object wa, String path, Set active) {
        Object cfg = inv0(wa, "getConfiguration");
        if (cfg == null) cfg = fld(wa, "config");
        Set seen = new HashSet();
        int idx = 0;
        String[][] slots = new String[][]{
            {"servletRequestListeners", "request"},
            {"servletRequestAttributeListeners", "request"},
            {"servletContextListeners", "context"},
            {"servletContextAttributeListeners", "context"},
            {"httpSessionListeners", "session"},
            {"httpSessionAttributeListeners", "session"}
        };
        Object[] owners = new Object[]{wa, cfg};
        for (int o = 0; o < owners.length; o++) {
            if (owners[o] == null) continue;
            for (int s = 0; s < slots.length; s++) {
                List list = toObjList(fld(owners[o], slots[s][0]));
                for (int i = 0; i < list.size(); i++) {
                    Object real = unwrapWsListener(list.get(i));
                    if (real == null || (real instanceof String) || !seen.add(new Integer(System.identityHashCode(real)))) continue;
                    Class lc = real.getClass();
                    String cn = lc.getName();
                    appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                            null, null, null, -1, false, true, false, slots[s][1], lc, active);
                }
            }
        }
    }

    private static Object unwrapWsListener(Object item) {
        if (item == null) return null;
        Object l = inv0(item, "getListener");
        if (l != null) return unwrapWsListener(l);
        Object mo = inv0(item, "getObject");
        if (mo != null) return mo;
        l = fld(item, "listener");
        if (l != null) return unwrapWsListener(l);
        return item;
    }

    private static void appendJsrWebSockets(StringBuilder sb, int[] cnt, Object wa, String path, Set active) {
        Object sc = inv0(wa, "getServletContext");
        if (sc == null) sc = wa;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return;
        int idx = 0;
        String[] fields = new String[]{"configExactMatchMap", "configTemplateMatchMap", "endpoints", "registeredEndpoints"};
        Set seen = new HashSet();
        for (int f = 0; f < fields.length; f++) {
            Object raw = fld(wsCont, fields[f]);
            if (raw instanceof Map) {
                for (Iterator it = ((Map) raw).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    Object val = e.getValue();
                    if (val == null) continue;
                    Object cfg = inv0(val, "getConfig");
                    if (cfg == null) cfg = inv0(val, "getEndpointConfig");
                    if (cfg == null) cfg = val;
                    Class ep = (Class) inv0(cfg, "getEndpointClass");
                    String wp = str(inv0(cfg, "getPath"));
                    if (wp.length() == 0) wp = String.valueOf(e.getKey());
                    String cn = ep != null ? ep.getName() : cfg.getClass().getName();
                    if (!seen.add(wp + "|" + cn)) continue;
                    List urls = new ArrayList(1);
                    if (wp.length() > 0) urls.add(wp);
                    appendComp(sb, cnt, "websocket", path, "context", wp.length() > 0 ? wp : cn,
                            cn, cn, idx++, urls, null, null, -1, true, true, false, "", ep != null ? ep : cfg.getClass(), active);
                }
            }
        }
    }

    private static boolean removeJsrWs(Object wa, String name, String clsName, boolean force, Set active, String[] err) {
        Object sc = inv0(wa, "getServletContext");
        if (sc == null) sc = wa;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return false;
        boolean removed = false;
        String[] fields = new String[]{"configExactMatchMap", "configTemplateMatchMap", "endpoints", "registeredEndpoints"};
        for (int f = 0; f < fields.length; f++) {
            Object raw = fld(wsCont, fields[f]);
            if (raw instanceof Map) {
                Map map = (Map) raw;
                List rm = new ArrayList();
                for (Iterator it = map.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    Object cfg = inv0(e.getValue(), "getConfig");
                    if (cfg == null) cfg = inv0(e.getValue(), "getEndpointConfig");
                    if (cfg == null) cfg = e.getValue();
                    if (cfg == null) continue;
                    Class ep = (Class) inv0(cfg, "getEndpointClass");
                    String cn = ep != null ? ep.getName() : cfg.getClass().getName();
                    String wp = str(inv0(cfg, "getPath"));
                    if (wp.length() == 0) wp = String.valueOf(e.getKey());
                    if (matches(name, clsName, wp, cn, cn)) {
                        if (!force && isActive(cn, cn, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active WebSocket endpoint without force=true: " + cn;
                            return false;
                        }
                        rm.add(e.getKey());
                    }
                }
                for (int i = 0; i < rm.size(); i++) { map.remove(rm.get(i)); removed = true; }
            }
        }
        return removed;
    }

    private static boolean removeFilter(Object wa, String name, String clsName, boolean rawWsOnly, boolean force, Set active, String[] err) {
        Object cfg = inv0(wa, "getConfiguration");
        if (cfg == null) cfg = fld(wa, "config");
        Object fm = inv0(wa, "getFilterManager");
        if (fm == null) fm = fld(wa, "filterManager");

        Map infos = (cfg != null && fld(cfg, "filterInfo") instanceof Map) ? (Map) fld(cfg, "filterInfo")
                : ((cfg != null && fld(cfg, "filterInfos") instanceof Map) ? (Map) fld(cfg, "filterInfos") : null);
        Map wrappers = (fm != null && fld(fm, "_filterWrappers") instanceof Map) ? (Map) fld(fm, "_filterWrappers") : null;
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        if (infos != null) {
            for (Iterator it = infos.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String fn = String.valueOf(e.getKey());
                Object fi = e.getValue();
                String fc = fi != null ? str(inv0(fi, "getFilterClassName")) : "";
                Object fw = wrappers != null ? wrappers.get(fn) : null;
                Object inst = fw != null ? inv0(fw, "getFilterInstance") : null;
                if (inst == null && fw != null) inst = fld(fw, "_filterInstance");
                Class tc = inst != null ? inst.getClass() : loadCtxCls(wa, fc);
                String ic = inst != null ? inst.getClass().getName() : "";
                if (rawWsOnly && !isRawWs(tc)) continue;
                if (matches(name, clsName, fn, fc, ic)) {
                    targetName = fn; targetCls = fc; targetInst = ic; break;
                }
            }
        }
        if (targetName == null && wrappers != null) {
            for (Iterator it = wrappers.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String fn = String.valueOf(e.getKey());
                Object fw = e.getValue();
                Object inst = fw != null ? inv0(fw, "getFilterInstance") : null;
                if (inst == null && fw != null) inst = fld(fw, "_filterInstance");
                Class tc = inst != null ? inst.getClass() : null;
                String ic = tc != null ? tc.getName() : "";
                if (rawWsOnly && !isRawWs(tc)) continue;
                if (matches(name, clsName, fn, ic, ic)) {
                    targetName = fn; targetCls = ic; targetInst = ic; break;
                }
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active WebSphere filter without force=true: " + targetName;
            return false;
        }
        if (infos != null) infos.remove(targetName);
        if (wrappers != null) wrappers.remove(targetName);
        if (cfg != null) {
            pruneWsFilterMappings(inv0(cfg, "getUriFilterMappings"), targetName);
            pruneWsFilterMappings(fld(cfg, "uriFilterMappings"), targetName);
            pruneWsFilterMappings(fld(cfg, "uriFilterMappingInfos"), targetName);
            pruneWsFilterMappings(inv0(cfg, "getServletFilterMappings"), targetName);
            pruneWsFilterMappings(fld(cfg, "servletFilterMappings"), targetName);
            pruneWsFilterMappings(fld(cfg, "servletFilterMappingInfos"), targetName);
        }
        if (fm != null) {
            pruneWsFilterMappings(fld(fm, "_uriFilterMappings"), targetName);
            pruneWsFilterMappings(fld(fm, "_servletFilterMappings"), targetName);
            String[] caches = new String[]{"chainCache", "_chainCache", "forwardChainCache", "includeChainCache", "errorChainCache"};
            for (int i = 0; i < caches.length; i++) {
                Object c = fld(fm, caches[i]);
                if (c instanceof Map) ((Map) c).clear();
            }
        }
        return true;
    }

    private static void pruneWsFilterMappings(Object raw, String targetName) {
        if (!(raw instanceof List)) return;
        List list = (List) raw;
        for (int i = list.size() - 1; i >= 0; i--) {
            Object m = list.get(i);
            Object fc = inv0(m, "getFilterConfig");
            String fn = fc != null ? str(inv0(fc, "getName")) : str(inv0(m, "getFilterName"));
            if (targetName.equals(fn)) list.remove(i);
        }
    }

    private static boolean removeServlet(Object wa, String name, String clsName, boolean force, Set active, String[] err) {
        Object cfg = inv0(wa, "getConfiguration");
        if (cfg == null) cfg = fld(wa, "config");
        if (cfg == null) return false;
        Map infos = (fld(cfg, "servletInfo") instanceof Map) ? (Map) fld(cfg, "servletInfo")
                : ((fld(cfg, "servletInfos") instanceof Map) ? (Map) fld(cfg, "servletInfos") : null);
        if (infos == null) return false;
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        for (Iterator it = infos.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object si = e.getValue();
            String sc = si != null ? str(inv0(si, "getClassName")) : "";
            Object wrapper = si != null ? inv0(si, "getServletWrapper") : null;
            Object inst = wrapper != null ? inv0(wrapper, "getTarget") : null;
            String ic = inst != null ? inst.getClass().getName() : "";
            if (matches(name, clsName, sn, sc, ic)) {
                targetName = sn; targetCls = sc; targetInst = ic; break;
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active WebSphere servlet without force=true: " + targetName;
            return false;
        }
        inv1(wa, "removeServlet", String.class, targetName);
        infos.remove(targetName);
        Object mappings = fld(cfg, "servletMappings");
        if (mappings instanceof Map) ((Map) mappings).remove(targetName);
        return true;
    }

    private static boolean removeListener(Object wa, String name, String clsName, boolean force, Set active, String[] err) {
        Object cfg = inv0(wa, "getConfiguration");
        if (cfg == null) cfg = fld(wa, "config");
        String[] slots = new String[]{
            "servletRequestListeners", "servletRequestAttributeListeners",
            "servletContextListeners", "servletContextAttributeListeners",
            "httpSessionListeners", "httpSessionAttributeListeners"
        };
        Object[] owners = new Object[]{wa, cfg};
        boolean removed = false;
        for (int o = 0; o < owners.length; o++) {
            if (owners[o] == null) continue;
            for (int s = 0; s < slots.length; s++) {
                Object raw = fld(owners[o], slots[s]);
                if (!(raw instanceof List)) continue;
                List list = (List) raw;
                for (int i = list.size() - 1; i >= 0; i--) {
                    Object real = unwrapWsListener(list.get(i));
                    if (real == null || (real instanceof String)) continue;
                    String cn = real.getClass().getName();
                    if (matches(name, clsName, cn + "#" + i, cn, cn) || (name.length() == 0 && clsName.equals(cn))) {
                        if (!force && isActive(cn, cn, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active WebSphere listener without force=true: " + cn;
                            return false;
                        }
                        list.remove(i);
                        removed = true;
                    }
                }
            }
        }
        return removed;
    }

    private static String ctxPath(Object wa) {
        String p = str(inv0(wa, "getContextPath"));
        if (p.length() == 0) {
            Object cfg = inv0(wa, "getConfiguration");
            if (cfg != null) p = str(inv0(cfg, "getContextRoot"));
        }
        return normCtx(p);
    }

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
        String selfName = WebSphereContainerPlugin.class.getName();
        ClassLoader pl = WebSphereContainerPlugin.class.getClassLoader();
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

    private static String prop(String k) {
        try { String v = System.getProperty(k); return v != null ? v : ""; } catch (Throwable t) { return ""; }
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
