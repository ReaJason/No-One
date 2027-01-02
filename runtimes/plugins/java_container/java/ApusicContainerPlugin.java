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

public final class ApusicContainerPlugin {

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
                putErr(out, "container_not_detected", "No active Apusic WebContainer contexts detected");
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
        harvestLoader(Thread.currentThread().getContextClassLoader(), out, seen);
        harvestLoader(ApusicContainerPlugin.class.getClassLoader(), out, seen);

        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { harvestLoader(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
            Object target = fld(t, "target");
            if (target == null) target = t;
            Object outer = fld(target, "this$0");
            if (outer == null) outer = target;
            String cn = outer.getClass().getName();
            if (cn.indexOf("HouseKeeper") >= 0 || cn.indexOf("apusic") >= 0) {
                Object c = fld(outer, "container");
                if (isApusicCtx(c)) addUnique(c, out, seen);
                Object vh = fld(outer, "vhost");
                if (vh != null) harvestVhost(vh, out, seen);
            }
            Object vh = fld(t, "vhost");
            if (vh != null) harvestVhost(vh, out, seen);
        }
        return out;
    }

    private static void harvestLoader(ClassLoader start, List out, Set seen) {
        if (start == null) return;
        List q = new ArrayList();
        Set v = new HashSet();
        q.add(start);
        for (int idx = 0; idx < q.size(); idx++) {
            ClassLoader cl = (ClassLoader) q.get(idx);
            if (cl == null || !v.add(cl)) continue;
            Object c = fld(cl, "container");
            if (c == null) c = fld(cl, "webContainer");
            if (c == null) c = inv0(cl, "getWebContainer");
            if (isApusicCtx(c)) addUnique(c, out, seen);
            Object del = fld(cl, "delegate");
            if (isApusicCtx(del)) addUnique(del, out, seen);
            else if (del != null) {
                Object dc = fld(del, "container");
                if (isApusicCtx(dc)) addUnique(dc, out, seen);
            }
            Object jl = fld(cl, "jspLoader");
            if (jl instanceof ClassLoader && !v.contains(jl)) q.add(jl);
            ClassLoader p = cl.getParent();
            if (p != null && !v.contains(p)) q.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !v.contains(d)) q.add(d);
        }
    }

    private static void harvestVhost(Object vh, List out, Set seen) {
        Object b2c = fld(vh, "base2context");
        if (b2c instanceof Map) {
            for (Iterator it = ((Map) b2c).values().iterator(); it.hasNext();) {
                List list = toObjList(it.next());
                for (int i = 0; i < list.size(); i++) {
                    if (isApusicCtx(list.get(i))) addUnique(list.get(i), out, seen);
                }
            }
        }
        Object ctxs = fld(vh, "contexts");
        if (ctxs instanceof Map) {
            for (Iterator it = ((Map) ctxs).values().iterator(); it.hasNext();) {
                Object val = it.next();
                if (isApusicCtx(val)) addUnique(val, out, seen);
                else if (val != null) {
                    Object wc = fld(val, "defaultContext");
                    if (isApusicCtx(wc)) addUnique(wc, out, seen);
                    List list = toObjList(fld(val, "contexts"));
                    for (int i = 0; i < list.size(); i++) {
                        if (isApusicCtx(list.get(i))) addUnique(list.get(i), out, seen);
                    }
                }
            }
        }
    }

    private static boolean isApusicCtx(Object o) {
        return o != null && "com.apusic.web.container.WebContainer".equals(o.getClass().getName());
    }

    private static void handleRemove(Map args, Map out, List contexts, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String ctxPath = normCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", "/"))));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String filterCtx = normFilterCtx(getArg(args, "fc", getArg(args, "fctx", getArg(args, "filter_context_path", ""))));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        Object ctx = null;
        for (int i = 0; i < contexts.size(); i++) {
            if (ctxPath.equals(ctxPath(contexts.get(i)))) { ctx = contexts.get(i); break; }
        }
        if (ctx == null) { putErr(out, "context_not_found", "Apusic context not found: " + ctxPath); return; }

        String[] err = new String[2];
        boolean ok;
        if ("filter".equals(type)) ok = removeFilter(ctx, name, clsName, false, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(ctx, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(ctx, name, clsName, force, active, err);
        else if ("websocket".equals(type)) {
            ok = removeJsrWs(ctx, name, clsName, force, active, err);
            if (!ok && err[0] == null) ok = removeFilter(ctx, name, clsName, true, force, active, err);
        }
        else { putErr(out, "invalid_type", "Unsupported Apusic component type: " + type); return; }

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
        StringBuilder ctxJson = new StringBuilder(256);
        StringBuilder compJson = new StringBuilder(4096);
        int ctxCount = 0;
        int[] compCount = new int[]{0};

        for (int i = 0; i < contexts.size(); i++) {
            Object ctx = contexts.get(i);
            String path = ctxPath(ctx);
            if (filterCtx.length() > 0 && !filterCtx.equals(path)) continue;
            if (ctxCount++ > 0) ctxJson.append(',');
            String docBase = str(inv0(ctx, "getBasePath"));
            if (docBase.length() == 0) docBase = str(inv0(ctx, "getBaseContext"));
            String disp = str(inv0(ctx, "getDisplayName"));
            if (disp.length() == 0) disp = str(inv0(ctx, "getServletContextName"));
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":").append(js(docBase))
                    .append(",\"state\":\"STARTED\"")
                    .append(",\"display_name\":").append(js(disp))
                    ;
            appendCtxMeta(ctxJson, ctx);
            ctxJson.append('}');

            appendServlets(compJson, compCount, ctx, path, active);
            appendFilters(compJson, compCount, ctx, path, active);
            appendListeners(compJson, compCount, ctx, path, active);
            appendJsrWs(compJson, compCount, ctx, path, active);
        }

        String info = !contexts.isEmpty() ? str(inv0(contexts.get(0), "getServerInfo")) : "";
        if (info.length() == 0) info = "Apusic Application Server";
        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"apusic\",\"server_info\":").append(js(info));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static Object unwrapCompInst(Object h, String legacyGetter, String legacyField) {
        if (h == null) return null;
        Object inst = fld(h, "singleton");
        if (inst == null) inst = inv0(h, legacyGetter);
        if (inst == null) inst = fld(h, legacyField);
        if (inst == null) inst = inv0(h, "getComponent");
        return inst;
    }

    private static String unwrapCompClass(Object h, String modelGetter, String legacyGetter) {
        if (h == null) return "";
        String cn = str(inv0(h, legacyGetter));
        if (cn.length() == 0) cn = str(inv0(h, "getClassName"));
        if (cn.length() == 0) cn = str(fld(h, "className"));
        if (cn.length() == 0) {
            Object m = inv0(h, "getModel");
            if (m == null) m = fld(h, "model");
            if (m != null) cn = str(inv0(m, modelGetter));
        }
        if (cn.length() == 0) {
            Object cc = inv0(h, "getComponentClass");
            if (cc == null) cc = fld(h, "componentClass");
            if (cc instanceof Class) cn = ((Class) cc).getName();
        }
        return cn;
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object wa = fld(ctx, "webapp");
        Object sm = fld(ctx, "servletMapper");
        Map holders = new LinkedHashMap();
        if (wa != null && fld(wa, "servlets") instanceof Map) holders.putAll((Map) fld(wa, "servlets"));
        if (fld(ctx, "servlets") instanceof Map) holders.putAll((Map) fld(ctx, "servlets"));

        Map urlsByName = new HashMap();
        if (sm != null) {
            List maps = toObjList(inv0(sm, "getAllServletMappings"));
            if (maps.isEmpty()) maps = toObjList(fld(sm, "servletMappings"));
            for (int i = 0; i < maps.size(); i++) {
                Object m = maps.get(i);
                String sn = str(inv0(m, "getServletName"));
                if (sn.length() == 0) sn = str(fld(m, "servletName"));
                String pat = str(inv0(m, "getUrlPattern"));
                if (pat.length() == 0) pat = str(fld(m, "urlPattern"));
                if (sn.length() > 0 && pat.length() > 0) addMapList(urlsByName, sn, pat);
            }
        }
        if (wa != null) {
            List maps = toObjList(fld(wa, "servletMappings"));
            for (int i = 0; i < maps.size(); i++) {
                Object m = maps.get(i);
                String sn = str(inv0(m, "getServletName"));
                List pats = toObjList(inv0(m, "getUrlPatterns"));
                for (int k = 0; k < pats.size(); k++) addMapList(urlsByName, sn, str(pats.get(k)));
                String single = str(inv0(m, "getUrlPattern"));
                if (single.length() > 0) addMapList(urlsByName, sn, single);
            }
        }

        int idx = 0;
        for (Iterator it = holders.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object h = e.getValue();
            if (h == null) continue;
            String sc = unwrapCompClass(h, "getServletClass", "getServletClass");
            Object inst = unwrapCompInst(h, "getServlet", "servlet");
            Object cc = inv0(h, "getComponentClass");
            Class tc = inst != null ? inst.getClass() : ((cc instanceof Class) ? (Class) cc : loadCtxCls(ctx, sc));
            if (sc.length() == 0 && tc != null) sc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            List urls = (List) urlsByName.get(sn);
            if ((urls == null || urls.isEmpty()) && sm != null) {
                List direct = toObjList(inv1(sm, "getMappings", String.class, sn));
                if (!direct.isEmpty()) urls = direct;
            }
            appendComp(sb, cnt, "servlet", path, "context", sn, sc, ic, idx++,
                    urls, null, -1, true, false, "", tc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object wa = fld(ctx, "webapp");
        Object fm = fld(ctx, "filterMapper");
        Map holders = new LinkedHashMap();
        if (wa != null && fld(wa, "filters") instanceof Map) holders.putAll((Map) fld(wa, "filters"));
        if (fm != null && fld(fm, "filters") instanceof Map) holders.putAll((Map) fld(fm, "filters"));
        if (fld(ctx, "filters") instanceof Map) holders.putAll((Map) fld(ctx, "filters"));

        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        List ordered = new ArrayList();
        List maps = new ArrayList();
        if (wa != null) {
            maps.addAll(toObjList(inv0(wa, "getAllFilterMappings")));
            if (maps.isEmpty()) {
                maps.addAll(toObjList(fld(wa, "beforeFilterMappings")));
                maps.addAll(toObjList(fld(wa, "filterMappings")));
                maps.addAll(toObjList(fld(wa, "afterFilterMappings")));
            }
        }
        if (maps.isEmpty() && fm != null) {
            maps.addAll(toObjList(inv0(fm, "getAllFilterMappings")));
            if (maps.isEmpty()) {
                maps.addAll(toObjList(fld(fm, "beforeFilterMappings")));
                maps.addAll(toObjList(fld(fm, "afterFilterMappings")));
                maps.addAll(toObjList(fld(fm, "filterMappings")));
            }
        }
        for (int i = 0; i < maps.size(); i++) {
            Object m = maps.get(i);
            String fn = str(inv0(m, "getFilterName"));
            if (fn.length() == 0) fn = str(fld(m, "filterName"));
            if (fn.length() == 0) continue;
            if (!ordered.contains(fn)) ordered.add(fn);
            List pats = toObjList(inv0(m, "getUrlPatterns"));
            for (int k = 0; k < pats.size(); k++) addMapList(urlsByName, fn, str(pats.get(k)));
            String single = str(inv0(m, "getUrlPattern"));
            if (single.length() == 0) single = str(fld(m, "urlPattern"));
            if (single.length() > 0) addMapList(urlsByName, fn, single);
            String svl = str(inv0(m, "getServletName"));
            if (svl.length() == 0) svl = str(fld(m, "servletName"));
            if (svl.length() > 0) addMapList(svlsByName, fn, svl);
        }
        for (Iterator it = holders.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (k != null && !ordered.contains(String.valueOf(k))) ordered.add(String.valueOf(k));
        }

        for (int i = 0; i < ordered.size(); i++) {
            String fn = (String) ordered.get(i);
            Object h = holders.get(fn);
            String fc = unwrapCompClass(h, "getFilterClass", "getFilterClass");
            Object inst = unwrapCompInst(h, "getFilter", "filter");
            Object cc = h != null ? inv0(h, "getComponentClass") : null;
            Class tc = inst != null ? inst.getClass() : ((cc instanceof Class) ? (Class) cc : loadCtxCls(ctx, fc));
            if (fc.length() == 0 && tc != null) fc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            String compType = isRawWs(tc) ? "websocket" : "filter";
            appendComp(sb, cnt, compType, path, "context", fn, fc, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), -1,
                    holders.containsKey(fn), false, "", tc, active);
        }
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Set seen = new HashSet();
        int idx = 0;
        Object bc = fld(ctx, "broadcaster");
        if (bc != null) {
            String[] bFields = new String[]{
                "listeners", "l_request", "l_request_attribute",
                "l_context", "l_context_attribute",
                "l_session", "l_session_attribute", "l_session_id_listener"
            };
            for (int f = 0; f < bFields.length; f++) {
                List list = toObjList(fld(bc, bFields[f]));
                for (int i = 0; i < list.size(); i++) {
                    Object l = list.get(i);
                    if (l == null || (l instanceof String) || !seen.add(new Integer(System.identityHashCode(l)))) continue;
                    Class lc = l.getClass();
                    String cn = lc.getName();
                    appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                            null, null, -1, true, false, "event", lc, active);
                }
            }
        }
        String[] fields = new String[]{"addedListenerSet", "listeners", "requestListeners", "contextListeners", "sessionListeners"};
        for (int f = 0; f < fields.length; f++) {
            List list = toObjList(fld(ctx, fields[f]));
            for (int i = 0; i < list.size(); i++) {
                Object l = list.get(i);
                if (l == null || (l instanceof String) || !seen.add(new Integer(System.identityHashCode(l)))) continue;
                Class lc = l.getClass();
                String cn = lc.getName();
                appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                        null, null, -1, true, false, "event", lc, active);
            }
        }
    }

    private static boolean removeFilter(Object ctx, String name, String clsName, boolean rawWsOnly, boolean force, Set active, String[] err) {
        Object wa = fld(ctx, "webapp");
        Object fm = fld(ctx, "filterMapper");
        Map[] maps = new Map[]{
            (fld(ctx, "filters") instanceof Map) ? (Map) fld(ctx, "filters") : null,
            (wa != null && fld(wa, "filters") instanceof Map) ? (Map) fld(wa, "filters") : null,
            (fm != null && fld(fm, "filters") instanceof Map) ? (Map) fld(fm, "filters") : null
        };
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        for (int m = 0; m < maps.length && targetName == null; m++) {
            if (maps[m] == null) continue;
            for (Iterator it = maps[m].entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String fn = String.valueOf(e.getKey());
                Object h = e.getValue();
                String fc = unwrapCompClass(h, "getFilterClass", "getFilterClass");
                Object inst = unwrapCompInst(h, "getFilter", "filter");
                Object cc = h != null ? inv0(h, "getComponentClass") : null;
                Class tc = inst != null ? inst.getClass() : ((cc instanceof Class) ? (Class) cc : loadCtxCls(ctx, fc));
                String ic = inst != null ? inst.getClass().getName() : "";
                if (fc.length() == 0 && tc != null) fc = tc.getName();
                if (rawWsOnly && !isRawWs(tc)) continue;
                if (matches(name, clsName, fn, fc, ic)) {
                    targetName = fn; targetCls = fc; targetInst = ic; break;
                }
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Apusic filter without force=true: " + targetName;
            return false;
        }
        for (int m = 0; m < maps.length; m++) {
            if (maps[m] != null) maps[m].remove(targetName);
        }
        Object[] owners = new Object[]{wa, fm};
        String[] slots = new String[]{"beforeFilterMappings", "afterFilterMappings", "filterMappings", "patternMappings", "nameMappings"};
        for (int o = 0; o < owners.length; o++) {
            if (owners[o] == null) continue;
            for (int s = 0; s < slots.length; s++) {
                pruneFilterMappingsSlot(owners[o], slots[s], targetName);
            }
        }
        if (fm != null) {
            if (wa != null) {
                Object all = inv0(wa, "getAllFilterMappings");
                if (all != null) inv1ByName(fm, "populate", all);
            }
            inv0(fm, "resetCache");
            Object cache = fld(fm, "cache");
            if (cache instanceof Map) ((Map) cache).clear();
            else if (cache != null) inv0(cache, "clear");
        }
        return true;
    }

    private static void pruneFilterMappingsSlot(Object owner, String slotName, String targetName) {
        Object raw = fld(owner, slotName);
        if (raw == null) return;
        if (raw instanceof Collection) {
            for (Iterator it = ((Collection) raw).iterator(); it.hasNext();) {
                Object item = it.next();
                String fn = str(inv0(item, "getFilterName"));
                if (fn.length() == 0) fn = str(fld(item, "filterName"));
                if (targetName.equals(fn)) it.remove();
            }
        } else if (raw.getClass().isArray()) {
            int n = Array.getLength(raw);
            List kept = new ArrayList();
            for (int i = 0; i < n; i++) {
                Object item = Array.get(raw, i);
                String fn = str(inv0(item, "getFilterName"));
                if (fn.length() == 0) fn = str(fld(item, "filterName"));
                if (item != null && !targetName.equals(fn)) kept.add(item);
            }
            if (kept.size() != n) {
                Object na = Array.newInstance(raw.getClass().getComponentType(), kept.size());
                for (int i = 0; i < kept.size(); i++) Array.set(na, i, kept.get(i));
                setFld(owner, slotName, na);
            }
        }
    }

    private static boolean removeServlet(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object wa = fld(ctx, "webapp");
        Map[] maps = new Map[]{
            (fld(ctx, "servlets") instanceof Map) ? (Map) fld(ctx, "servlets") : null,
            (wa != null && fld(wa, "servlets") instanceof Map) ? (Map) fld(wa, "servlets") : null
        };
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        for (int m = 0; m < maps.length && targetName == null; m++) {
            if (maps[m] == null) continue;
            for (Iterator it = maps[m].entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String sn = String.valueOf(e.getKey());
                Object h = e.getValue();
                String sc = unwrapCompClass(h, "getServletClass", "getServletClass");
                Object inst = unwrapCompInst(h, "getServlet", "servlet");
                Object cc = h != null ? inv0(h, "getComponentClass") : null;
                if (sc.length() == 0 && cc instanceof Class) sc = ((Class) cc).getName();
                String ic = inst != null ? inst.getClass().getName() : "";
                if (matches(name, clsName, sn, sc, ic)) {
                    targetName = sn; targetCls = sc; targetInst = ic; break;
                }
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Apusic servlet without force=true: " + targetName;
            return false;
        }
        Object sm = fld(ctx, "servletMapper");
        if (sm != null) {
            List pats = toObjList(inv1(sm, "getMappings", String.class, targetName));
            for (int i = 0; i < pats.size(); i++) {
                inv2(sm, "removeMapping", String.class, String.class, targetName, str(pats.get(i)));
            }
            if (fld(sm, "servletMappings") instanceof List) {
                List list = (List) fld(sm, "servletMappings");
                for (int i = list.size() - 1; i >= 0; i--) {
                    String sn = str(inv0(list.get(i), "getServletName"));
                    if (sn.length() == 0) sn = str(fld(list.get(i), "servletName"));
                    if (targetName.equals(sn)) list.remove(i);
                }
            }
            Object rawArr = fld(sm, "mappings");
            if (rawArr != null && rawArr.getClass().isArray()) {
                int n = Array.getLength(rawArr);
                List kept = new ArrayList();
                for (int i = 0; i < n; i++) {
                    Object item = Array.get(rawArr, i);
                    String sn = str(fld(item, "servletName"));
                    if (item != null && !targetName.equals(sn)) kept.add(item);
                }
                if (kept.size() != n) {
                    Object na = Array.newInstance(rawArr.getClass().getComponentType(), kept.size());
                    for (int i = 0; i < kept.size(); i++) Array.set(na, i, kept.get(i));
                    setFld(sm, "mappings", na);
                }
            }
            Object cache = fld(sm, "cache");
            if (cache instanceof Map) ((Map) cache).clear();
            else if (cache != null) inv0(cache, "clear");
        }
        for (int m = 0; m < maps.length; m++) {
            if (maps[m] != null) maps[m].remove(targetName);
        }
        return true;
    }

    private static boolean removeListener(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Set seen = new HashSet();
        List all = new ArrayList();
        Object bc = fld(ctx, "broadcaster");
        String[] bFields = new String[]{
            "listeners", "l_request", "l_request_attribute",
            "l_context", "l_context_attribute",
            "l_session", "l_session_attribute", "l_session_id_listener"
        };
        if (bc != null) {
            for (int f = 0; f < bFields.length; f++) {
                List list = toObjList(fld(bc, bFields[f]));
                for (int i = 0; i < list.size(); i++) {
                    Object l = list.get(i);
                    if (l != null && !(l instanceof String) && seen.add(new Integer(System.identityHashCode(l)))) all.add(l);
                }
            }
        }
        String[] cFields = new String[]{"addedListenerSet", "listeners", "requestListeners", "contextListeners", "sessionListeners"};
        for (int f = 0; f < cFields.length; f++) {
            List list = toObjList(fld(ctx, cFields[f]));
            for (int i = 0; i < list.size(); i++) {
                Object l = list.get(i);
                if (l != null && !(l instanceof String) && seen.add(new Integer(System.identityHashCode(l)))) all.add(l);
            }
        }
        String targetCn = null;
        for (int i = 0; i < all.size(); i++) {
            String cn = all.get(i).getClass().getName();
            if (matches(name, clsName, cn + "#" + i, cn, cn) || (name.length() == 0 && clsName.equals(cn))) {
                if (!force && isActive(cn, cn, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Apusic listener without force=true: " + cn;
                    return false;
                }
                targetCn = cn;
                break;
            }
        }
        if (targetCn == null) return false;
        boolean removed = false;
        if (bc != null) {
            for (int f = 0; f < bFields.length; f++) {
                Object raw = fld(bc, bFields[f]);
                if (raw != null && raw.getClass().isArray()) {
                    int n = Array.getLength(raw);
                    List kept = new ArrayList();
                    for (int i = 0; i < n; i++) {
                        Object item = Array.get(raw, i);
                        if (item != null && targetCn.equals(item.getClass().getName())) removed = true;
                        else kept.add(item);
                    }
                    if (kept.size() != n) {
                        Object na = Array.newInstance(raw.getClass().getComponentType(), kept.size());
                        for (int i = 0; i < kept.size(); i++) Array.set(na, i, kept.get(i));
                        setFld(bc, bFields[f], na);
                    }
                }
            }
        }
        for (int f = 0; f < cFields.length; f++) {
            Object raw = fld(ctx, cFields[f]);
            if (raw instanceof Collection) {
                for (Iterator it = ((Collection) raw).iterator(); it.hasNext();) {
                    Object item = it.next();
                    if (item != null && targetCn.equals(item.getClass().getName())) {
                        it.remove();
                        removed = true;
                    }
                }
            }
        }
        Object wa = fld(ctx, "webapp");
        Object waListeners = wa != null ? fld(wa, "listeners") : null;
        if (waListeners instanceof String[]) {
            String[] arr = (String[]) waListeners;
            List kept = new ArrayList();
            for (int i = 0; i < arr.length; i++) {
                if (!targetCn.equals(arr[i])) kept.add(arr[i]);
            }
            if (kept.size() != arr.length) setFld(wa, "listeners", kept.toArray(new String[kept.size()]));
        }
        return removed;
    }

    private static String ctxPath(Object ctx) { return normCtx(str(inv0(ctx, "getContextPath"))); }

    private static Class loadCtxCls(Object ctx, String name) {
        if (name == null || name.length() == 0) return null;
        ClassLoader cl = (ClassLoader) inv0(ctx, "getClassLoader");
        if (cl != null) { try { return Class.forName(name, false, cl); } catch (Throwable ignored) {} }
        try { return Class.forName(name, false, Thread.currentThread().getContextClassLoader()); } catch (Throwable ignored) {}
        try { return Class.forName(name); } catch (Throwable ignored) { return null; }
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

    private static void appendJsrWs(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) sc = ctx;
        Object wc = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wc == null) wc = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wc == null) return;
        int idx = 0;
        String[] fs = new String[]{"configExactMatchMap", "configTemplateMatchMap", "endpoints", "registeredEndpoints"};
        Set seen = new HashSet();
        for (int f = 0; f < fs.length; f++) {
            Object raw = fld(wc, fs[f]);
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
                            cn, cn, idx++, urls, null, -1, true, false, "", ep != null ? ep : cfg.getClass(), active);
                }
            }
        }
    }

    private static boolean removeJsrWs(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) sc = ctx;
        Object wc = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wc == null) wc = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wc == null) return false;
        boolean rmOk = false;
        String[] fs = new String[]{"configExactMatchMap", "configTemplateMatchMap", "endpoints", "registeredEndpoints"};
        for (int f = 0; f < fs.length; f++) {
            Object raw = fld(wc, fs[f]);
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
                            err[1] = "Refusing to remove active WebSocket without force=true: " + cn;
                            return false;
                        }
                        rm.add(e.getKey());
                    }
                }
                for (int i = 0; i < rm.size(); i++) { map.remove(rm.get(i)); rmOk = true; }
            }
        }
        return rmOk;
    }

    private static void appendComp(
            StringBuilder sb, int[] cnt, String type, String ctxPath, String scope,
            String name, String clsName, String instCls, int order,
            List urls, List svls, int loadOnStartup,
            boolean declared, boolean basic, String listenerKind, Class targetCls, Set active) {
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
        sb.append(",\"load_on_startup\":").append(loadOnStartup)
                .append(",\"async_supported\":false")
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
        String selfName = ApusicContainerPlugin.class.getName();
        ClassLoader pl = ApusicContainerPlugin.class.getClassLoader();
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
        Class cur = target.getClass();
        while (cur != null) {
            Method[] ms = cur.getDeclaredMethods();
            for (int i = 0; i < ms.length; i++) {
                if (name.equals(ms[i].getName()) && ms[i].getParameterTypes().length == 1
                        && ms[i].getParameterTypes()[0].equals(pType)) {
                    try { ms[i].setAccessible(true); return ms[i].invoke(target, new Object[]{arg}); } catch (Throwable ignored) {}
                }
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static void inv2(Object target, String name, Class p1, Class p2, Object a1, Object a2) {
        if (target == null) return;
        Class cur = target.getClass();
        while (cur != null) {
            Method[] ms = cur.getDeclaredMethods();
            for (int i = 0; i < ms.length; i++) {
                Class[] ps = ms[i].getParameterTypes();
                if (name.equals(ms[i].getName()) && ps.length == 2 && ps[0].equals(p1) && ps[1].equals(p2)) {
                    try { ms[i].setAccessible(true); ms[i].invoke(target, new Object[]{a1, a2}); return; } catch (Throwable ignored) {}
                }
            }
            cur = cur.getSuperclass();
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
                    try { ms[i].setAccessible(true); ms[i].invoke(target, new Object[]{arg}); return; } catch (Throwable ignored) {}
                }
            }
            cur = cur.getSuperclass();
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
