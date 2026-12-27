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

public final class WebLogicContainerPlugin {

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
                putErr(out, "container_not_detected", "No active WebLogic WebAppServletContext instances detected");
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

        try {
            MBeanServer mbs = ManagementFactory.getPlatformMBeanServer();
            Object inter = fld(mbs, "mbsInterceptor");
            if (inter == null) inter = fld(mbs, "defaultMBeanServerInterceptor");
            Object repo = inter != null ? fld(inter, "repository") : fld(mbs, "repository");
            if (repo != null) {
                Object byName = fld(repo, "objectsByObjectName");
                if (byName instanceof Map) {
                    for (Iterator it = ((Map) byName).values().iterator(); it.hasNext();) {
                        extractMBeanCtx(it.next(), out, seen);
                    }
                }
                Object domTb = fld(repo, "domainTb");
                if (domTb instanceof Map) {
                    for (Iterator it = ((Map) domTb).values().iterator(); it.hasNext();) {
                        Object sub = it.next();
                        if (sub instanceof Map) {
                            for (Iterator sit = ((Map) sub).values().iterator(); sit.hasNext();) {
                                extractMBeanCtx(sit.next(), out, seen);
                            }
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}

        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            Object we = fld(t, "workEntry");
            if (we == null) we = fld(t, "currentWork");
            if (we != null) {
                Object c = fld(we, "context");
                if (isWlCtx(c)) addUnique(c, out, seen);
                Object ch = fld(we, "connectionHandler");
                Object req = ch != null ? fld(ch, "request") : fld(we, "request");
                Object rc = req != null ? inv0(req, "getContext") : null;
                if (rc == null && req != null) rc = fld(req, "context");
                if (isWlCtx(rc)) addUnique(rc, out, seen);
            }
            try {
                ClassLoader cl = t.getContextClassLoader();
                while (cl != null) {
                    Object lc = fld(cl, "context");
                    if (isWlCtx(lc)) addUnique(lc, out, seen);
                    cl = cl.getParent();
                }
            } catch (Throwable ignored) {}
        }
        return out;
    }

    private static void extractMBeanCtx(Object entry, List out, Set seen) {
        if (entry == null) return;
        Object obj = fld(entry, "object");
        if (obj == null) obj = entry;
        Object res = fld(obj, "managedResource");
        if (res == null) res = fld(obj, "resource");
        if (res == null) res = inv0(obj, "getManagedResource");
        if (res == null) return;
        if (isWlCtx(res)) { addUnique(res, out, seen); return; }
        Object ctx = fld(res, "context");
        if (isWlCtx(ctx)) addUnique(ctx, out, seen);
    }

    private static boolean isWlCtx(Object o) {
        if (o == null) return false;
        Class cur = o.getClass();
        while (cur != null) {
            if ("weblogic.servlet.internal.WebAppServletContext".equals(cur.getName())) return true;
            cur = cur.getSuperclass();
        }
        return false;
    }

    private static void handleRemove(Map args, Map out, List contexts, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String ctxPath = normCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", "/"))));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String filterCtx = normFilterCtx(getArg(args, "fc", getArg(args, "fctx", getArg(args, "filter_context_path", ""))));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        Object targetCtx = null;
        for (int i = 0; i < contexts.size(); i++) {
            if (ctxPath.equals(ctxPath(contexts.get(i)))) { targetCtx = contexts.get(i); break; }
        }
        if (targetCtx == null) { putErr(out, "context_not_found", "Context not found: " + ctxPath); return; }

        String[] err = new String[2];
        boolean ok;
        if ("filter".equals(type)) ok = removeFilter(targetCtx, name, clsName, false, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(targetCtx, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(targetCtx, name, clsName, force, active, err);
        else if ("websocket".equals(type)) {
            ok = removeJsrWs(targetCtx, name, clsName, force, active, err);
            if (!ok && err[0] == null) ok = removeFilter(targetCtx, name, clsName, true, force, active, err);
        }
        else { putErr(out, "invalid_type", "Unsupported WebLogic component type: " + type); return; }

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
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":").append(js(str(inv0(ctx, "getDocroot"))))
                    .append(",\"state\":").append(js(boolVal(inv0(ctx, "isStarted")) ? "STARTED" : "ACTIVE"))
                    .append(",\"display_name\":").append(js(str(inv0(ctx, "getServletContextName"))))
                    ;
            appendCtxMeta(ctxJson, ctx);
            ctxJson.append('}');

            appendServlets(compJson, compCount, ctx, path, active);
            appendFilters(compJson, compCount, ctx, path, active);
            appendListeners(compJson, compCount, ctx, path, active);
            appendJsrWebSockets(compJson, compCount, ctx, path, active);
        }

        String info = !contexts.isEmpty() ? str(inv0(contexts.get(0), "getServerInfo")) : "";
        if (info.length() == 0) info = "Oracle WebLogic Server";
        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"weblogic\",\"server_info\":").append(js(info));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Map urlsByName = new HashMap();
        Map stubsByName = new LinkedHashMap();
        Object rawStubs = fld(ctx, "servletStubs");
        if (rawStubs instanceof Map) stubsByName.putAll((Map) rawStubs);

        Object sm = inv0(ctx, "getServletMapping");
        if (sm == null) sm = fld(ctx, "servletMapping");
        if (sm != null) {
            List vals = collectServletMappingHelpers(sm);
            for (int i = 0; i < vals.size(); i++) {
                Object helper = vals.get(i);
                if (helper == null) continue;
                String pat = str(fld(helper, "pattern"));
                if (pat.length() == 0) pat = str(inv0(helper, "getPattern"));
                Object stub = fld(helper, "servletStub");
                if (stub == null) stub = inv0(helper, "getServletStub");
                if (stub == null) stub = fld(helper, "stub");
                if (stub == null) stub = helper;
                String sn = str(inv0(stub, "getServletName"));
                if (sn.length() > 0) {
                    if (!stubsByName.containsKey(sn)) stubsByName.put(sn, stub);
                    if (pat.length() > 0) addMapList(urlsByName, sn, pat);
                }
            }
        }

        int idx = 0;
        for (Iterator it = stubsByName.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object stub = e.getValue();
            if (stub == null) continue;
            String sc = str(inv0(stub, "getClassName"));
            Object lc = fld(stub, "lifecycle");
            Object inst = lc != null ? fld(lc, "theServlet") : fld(stub, "servlet");
            Class tc = inst != null ? inst.getClass() : loadCtxCls(ctx, sc);
            if (sc.length() == 0 && tc != null) sc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = inv0(stub, "getInitParametersMap");
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            appendComp(sb, cnt, "servlet", path, "context", sn, sc, ic, idx++,
                    (List) urlsByName.get(sn), null, params, -1,
                    boolVal(fld(stub, "asyncSupported")), true, false, "", tc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object fm = inv0(ctx, "getFilterManager");
        if (fm == null) fm = fld(ctx, "filterManager");
        if (fm == null) return;

        Map wrappers = new LinkedHashMap();
        Object rawFilters = fld(fm, "filters");
        if (rawFilters instanceof Map) wrappers.putAll((Map) rawFilters);

        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        List ordered = new ArrayList();
        List patList = toObjList(fld(fm, "filterPatternList"));
        for (int i = 0; i < patList.size(); i++) {
            Object fp = patList.get(i);
            if (fp == null) continue;
            Object target = inv0(fp, "getFilterTarget");
            if (target == null) target = fld(fp, "filter");
            if (target == null) target = fp;
            String fn = str(inv0(target, "getFilterName"));
            if (fn.length() == 0) fn = str(fld(fp, "filterName"));
            if (fn.length() == 0) continue;
            if (!ordered.contains(fn)) ordered.add(fn);
            if (!wrappers.containsKey(fn) && target != fp) wrappers.put(fn, target);
            Object mp = inv0(fp, "getMapPattern");
            String pat = mp != null ? str(inv0(mp, "getPattern")) : str(inv0(fp, "getUrlPattern"));
            if (pat.length() == 0) pat = str(fld(fp, "pattern"));
            if (pat.length() > 0) addMapList(urlsByName, fn, pat);
            String svl = str(inv0(fp, "getServletName"));
            if (svl.length() > 0) addMapList(svlsByName, fn, svl);
        }
        for (Iterator it = wrappers.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (k != null && !ordered.contains(String.valueOf(k))) ordered.add(String.valueOf(k));
        }

        for (int i = 0; i < ordered.size(); i++) {
            String fn = (String) ordered.get(i);
            Object fw = wrappers.get(fn);
            String fc = fw != null ? str(inv0(fw, "getFilterClassName")) : "";
            Object inst = fw != null ? inv0(fw, "getFilter") : null;
            if (inst == null && fw != null) inst = fld(fw, "filter");
            Class tc = inst != null ? inst.getClass() : loadCtxCls(ctx, fc);
            if (fc.length() == 0 && tc != null) fc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = fw != null ? inv0(fw, "getInitParameters") : null;
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            String compType = isRawWs(tc) ? "websocket" : "filter";
            appendComp(sb, cnt, compType, path, "context", fn, fc, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), params, -1,
                    false, rawFilters instanceof Map && ((Map) rawFilters).containsKey(fn), false, "", tc, active);
        }
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object em = inv0(ctx, "getEventsManager");
        if (em == null) em = fld(ctx, "eventsManager");
        if (em == null) return;
        Set seen = new HashSet();
        int idx = 0;
        String[][] slots = new String[][]{
            {"requestListeners", "request"},
            {"reqAttrListeners", "request"},
            {"ctxListeners", "context"},
            {"ctxAttrListeners", "context"},
            {"sessListeners", "session"},
            {"sessAttrListeners", "session"}
        };
        for (int s = 0; s < slots.length; s++) {
            List list = toObjList(fld(em, slots[s][0]));
            for (int i = 0; i < list.size(); i++) {
                Object item = list.get(i);
                Object real = unwrapListener(item);
                if (real == null || !seen.add(new Integer(System.identityHashCode(real)))) continue;
                Class lc = real.getClass();
                String cn = lc.getName();
                appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                        null, null, null, -1, false, true, false, slots[s][1], lc, active);
            }
        }
    }

    private static Object unwrapListener(Object item) {
        if (item == null) return null;
        Object inner = inv0(item, "getListener");
        if (inner == null) inner = fld(item, "listener");
        return inner != null ? inner : item;
    }

    private static void appendJsrWebSockets(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) sc = ctx;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return;
        int idx = 0;
        String[] fields = new String[]{"endpoints", "registeredEndpoints", "configExactMatchMap", "configTemplateMatchMap"};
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

    private static boolean removeJsrWs(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) sc = ctx;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return false;
        boolean removed = false;
        String[] fields = new String[]{"endpoints", "registeredEndpoints", "configExactMatchMap", "configTemplateMatchMap"};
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

    private static boolean removeFilter(Object ctx, String name, String clsName, boolean rawWsOnly, boolean force, Set active, String[] err) {
        Object fm = inv0(ctx, "getFilterManager");
        if (fm == null) fm = fld(ctx, "filterManager");
        if (fm == null) return false;
        Map filters = (fld(fm, "filters") instanceof Map) ? (Map) fld(fm, "filters") : null;
        List patList = (fld(fm, "filterPatternList") instanceof List) ? (List) fld(fm, "filterPatternList") : null;
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        if (filters != null) {
            for (Iterator it = filters.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String fn = String.valueOf(e.getKey());
                Object fw = e.getValue();
                String fc = fw != null ? str(inv0(fw, "getFilterClassName")) : "";
                Object inst = fw != null ? inv0(fw, "getFilter") : null;
                if (inst == null && fw != null) inst = fld(fw, "filter");
                Class tc = inst != null ? inst.getClass() : loadCtxCls(ctx, fc);
                String ic = inst != null ? inst.getClass().getName() : "";
                if (rawWsOnly && !isRawWs(tc)) continue;
                if (matches(name, clsName, fn, fc, ic)) {
                    targetName = fn; targetCls = fc; targetInst = ic; break;
                }
            }
        }
        if (targetName == null && patList != null) {
            for (int i = 0; i < patList.size(); i++) {
                Object fp = patList.get(i);
                Object fw = inv0(fp, "getFilterTarget");
                if (fw == null) fw = fld(fp, "filter");
                if (fw == null) continue;
                String fn = str(inv0(fw, "getFilterName"));
                String fc = str(inv0(fw, "getFilterClassName"));
                Object inst = inv0(fw, "getFilter");
                Class tc = inst != null ? inst.getClass() : loadCtxCls(ctx, fc);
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
            err[1] = "Refusing to remove active WebLogic filter without force=true: " + targetName;
            return false;
        }
        if (filters != null) filters.remove(targetName);
        if (patList != null) {
            for (int i = patList.size() - 1; i >= 0; i--) {
                Object fp = patList.get(i);
                Object fw = inv0(fp, "getFilterTarget");
                if (fw == null) fw = fld(fp, "filter");
                String fn = fw != null ? str(inv0(fw, "getFilterName")) : str(fld(fp, "filterName"));
                if (targetName.equals(fn)) patList.remove(i);
            }
        }
        return true;
    }

    private static boolean removeServlet(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Map stubs = (fld(ctx, "servletStubs") instanceof Map) ? (Map) fld(ctx, "servletStubs") : null;
        Object sm = inv0(ctx, "getServletMapping");
        if (sm == null) sm = fld(ctx, "servletMapping");
        String targetName = null;
        Object targetStub = null;
        String targetCls = "";
        String targetInst = "";

        if (stubs != null) {
            for (Iterator it = stubs.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String sn = String.valueOf(e.getKey());
                Object stub = e.getValue();
                String sc = stub != null ? str(inv0(stub, "getClassName")) : "";
                Object lc = stub != null ? fld(stub, "lifecycle") : null;
                Object inst = lc != null ? fld(lc, "theServlet") : (stub != null ? fld(stub, "servlet") : null);
                String ic = inst != null ? inst.getClass().getName() : "";
                if (matches(name, clsName, sn, sc, ic)) {
                    targetName = sn; targetStub = stub; targetCls = sc; targetInst = ic; break;
                }
            }
        }
        if (targetName == null && sm != null) {
            List vals = collectServletMappingHelpers(sm);
            for (int i = 0; i < vals.size(); i++) {
                Object helper = vals.get(i);
                Object stub = fld(helper, "servletStub");
                if (stub == null) stub = inv0(helper, "getServletStub");
                if (stub == null) stub = fld(helper, "stub");
                if (stub == null) continue;
                String sn = str(inv0(stub, "getServletName"));
                String sc = str(inv0(stub, "getClassName"));
                Object lc = fld(stub, "lifecycle");
                Object inst = lc != null ? fld(lc, "theServlet") : fld(stub, "servlet");
                String ic = inst != null ? inst.getClass().getName() : sc;
                if (matches(name, clsName, sn, sc, ic)) {
                    targetName = sn; targetStub = stub; targetCls = sc; targetInst = ic; break;
                }
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active WebLogic servlet without force=true: " + targetName;
            return false;
        }
        if (stubs != null) stubs.remove(targetName);
        if (sm != null) {
            List vals = collectServletMappingHelpers(sm);
            for (int i = 0; i < vals.size(); i++) {
                Object helper = vals.get(i);
                Object stub = fld(helper, "servletStub");
                if (stub == null) stub = inv0(helper, "getServletStub");
                if (stub == null) stub = fld(helper, "stub");
                if (stub == targetStub || (stub != null && targetName.equals(str(inv0(stub, "getServletName"))))) {
                    String pat = str(fld(helper, "pattern"));
                    if (pat.length() == 0) pat = str(inv0(helper, "getPattern"));
                    if (pat.length() > 0) {
                        inv1(sm, "removePattern", String.class, pat);
                        inv1(sm, "remove", String.class, pat);
                    }
                }
            }
        }
        return true;
    }

    private static List collectServletMappingHelpers(Object sm) {
        List vals = toObjList(inv0(sm, "values"));
        if (vals.isEmpty()) vals = toObjList(inv0(sm, "getValues"));
        if (vals.isEmpty()) vals = toObjList(fld(sm, "matchMap"));
        Object slashStar = fld(sm, "slashStarObject");
        if (slashStar != null && !vals.contains(slashStar)) vals.add(slashStar);
        List out = new ArrayList(vals.size());
        for (int i = 0; i < vals.size(); i++) {
            Object item = vals.get(i);
            if (item instanceof Map.Entry) item = ((Map.Entry) item).getValue();
            if (item != null) out.add(item);
        }
        return out;
    }

    private static boolean removeListener(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object em = inv0(ctx, "getEventsManager");
        if (em == null) em = fld(ctx, "eventsManager");
        if (em == null) return false;
        String[] slots = new String[]{"requestListeners", "reqAttrListeners", "ctxListeners", "ctxAttrListeners", "sessListeners", "sessAttrListeners"};
        boolean removed = false;
        for (int s = 0; s < slots.length; s++) {
            Object raw = fld(em, slots[s]);
            if (!(raw instanceof List)) continue;
            List list = (List) raw;
            for (int i = list.size() - 1; i >= 0; i--) {
                Object real = unwrapListener(list.get(i));
                if (real == null) continue;
                String cn = real.getClass().getName();
                if (matches(name, clsName, cn + "#" + i, cn, cn) || (name.length() == 0 && clsName.equals(cn))) {
                    if (!force && isActive(cn, cn, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active WebLogic listener without force=true: " + cn;
                        return false;
                    }
                    list.remove(i);
                    removed = true;
                }
            }
        }
        return removed;
    }

    private static String ctxPath(Object ctx) { return normCtx(str(inv0(ctx, "getContextPath"))); }

    private static Class loadCtxCls(Object ctx, String name) {
        if (name == null || name.length() == 0) return null;
        ClassLoader cl = (ClassLoader) inv0(ctx, "getServletClassLoader");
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
        String selfName = WebLogicContainerPlugin.class.getName();
        ClassLoader pl = WebLogicContainerPlugin.class.getClassLoader();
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
