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

public final class Jetty5ContainerPlugin {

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
                putErr(out, "container_not_detected", "No active Jetty 5 contexts detected");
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
        try {
            Class hc = loadCls("org.mortbay.http.HttpConnection", cl);
            if (hc != null) {
                Object conn = hc.getMethod("getHttpConnection", new Class[0]).invoke(null, new Object[0]);
                if (conn != null) {
                    harvestCtx(inv0(conn, "getHttpContext"), out, seen);
                    harvestServer(inv0(conn, "getHttpServer"), out, seen);
                }
            }
        } catch (Throwable ignored) {}
        harvestLoader(cl, out, seen);
        harvestLoader(Jetty5ContainerPlugin.class.getClassLoader(), out, seen);
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { harvestLoader(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
            Object target = fld(t, "target");
            if (target != null) {
                Object outer = fld(target, "this$0");
                if (outer != null) {
                    harvestServer(inv0(outer, "getHttpServer"), out, seen);
                    harvestServer(outer, out, seen);
                }
            }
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
            Object ctx = fld(cl, "_context");
            if (ctx != null) {
                harvestCtx(ctx, out, seen);
                harvestServer(inv0(ctx, "getHttpServer"), out, seen);
            }
            ClassLoader p = cl.getParent();
            if (p != null && !v.contains(p)) q.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !v.contains(d)) q.add(d);
        }
    }

    private static void harvestServer(Object srv, List out, Set seen) {
        if (srv == null) return;
        List ctxs = toObjList(inv0(srv, "getContexts"));
        for (int i = 0; i < ctxs.size(); i++) harvestCtx(ctxs.get(i), out, seen);
    }

    private static void harvestCtx(Object ctx, List out, Set seen) {
        if (ctx != null && resolveHandler(ctx) != null) addUnique(ctx, out, seen);
    }

    private static Object resolveHandler(Object ctx) {
        if (ctx == null) return null;
        Object h = inv0(ctx, "getWebApplicationHandler");
        if (h != null) return h;
        h = inv0(ctx, "getServletHandler");
        if (h != null) return h;
        h = fld(ctx, "_webAppHandler");
        if (h != null) return h;
        h = fld(ctx, "_servletHandler");
        if (h != null) return h;
        List hs = toObjList(inv0(ctx, "getHandlers"));
        for (int i = 0; i < hs.size(); i++) {
            Object item = hs.get(i);
            if (item != null && (fld(item, "_servlets") != null || inv0(item, "getServlets") != null)) return item;
        }
        return null;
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
        if ("filter".equals(type)) ok = removeFilter(targetCtx, name, clsName, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(targetCtx, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(targetCtx, name, clsName, force, active, err);
        else { putErr(out, "invalid_type", "Unsupported Jetty 5 component type: " + type); return; }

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
            String docBase = str(inv0(ctx, "getResourceBase"));
            if (docBase.length() == 0) docBase = str(inv0(ctx, "getWAR"));
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":").append(js(docBase))
                    .append(",\"state\":").append(js(boolVal(inv0(ctx, "isStarted")) ? "STARTED" : "STOPPED"))
                    .append(",\"display_name\":").append(js(str(inv0(ctx, "getHttpContextName"))))
                    ;
            appendCtxMeta(ctxJson, ctx);
            ctxJson.append('}');

            Object h = resolveHandler(ctx);
            if (h != null) {
                appendServlets(compJson, compCount, ctx, h, path, active);
                appendFilters(compJson, compCount, ctx, h, path, active);
            }
            appendListeners(compJson, compCount, ctx, h, path, active);
        }

        String info = "Jetty/5.1";
        if (!contexts.isEmpty()) {
            Object srv = inv0(contexts.get(0), "getHttpServer");
            String v = srv != null ? str(inv0(srv, "getVersion")) : "";
            if (v.length() > 0) info = v;
        }
        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"jetty\",\"server_info\":").append(js(info));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object ctx, Object h, String path, Set active) {
        Map mapByName = new HashMap();
        Object sm = fld(h, "_servletMap");
        if (sm instanceof Map) {
            for (Iterator it = ((Map) sm).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String pat = str(e.getKey());
                String sn = str(inv0(e.getValue(), "getName"));
                if (sn.length() > 0 && pat.length() > 0) addMapList(mapByName, sn, pat);
            }
        }
        List holders = toObjList(inv0(h, "getServlets"));
        if (holders.isEmpty()) holders = toObjList(fld(h, "_servlets"));
        if (holders.isEmpty() && fld(h, "_nameMap") instanceof Map) holders = new ArrayList(((Map) fld(h, "_nameMap")).values());
        for (int i = 0; i < holders.size(); i++) {
            Object sh = holders.get(i);
            if (sh == null) continue;
            String name = str(inv0(sh, "getName"));
            String clsName = str(inv0(sh, "getClassName"));
            Object inst = fld(sh, "_servlet");
            Class held = (Class) fld(sh, "_class");
            Class tc = inst != null ? inst.getClass() : (held != null ? held : loadCtxCls(ctx, clsName));
            if (clsName.length() == 0 && tc != null) clsName = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = inv0(sh, "getInitParameters");
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            appendComp(sb, cnt, "servlet", path, "context", name, clsName, ic, i,
                    (List) mapByName.get(name), null, params, intVal(inv0(sh, "getInitOrder"), -1),
                    true, false, "", tc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object ctx, Object h, String path, Set active) {
        Map urlsByName = new HashMap();
        List pf = toObjList(fld(h, "_pathFilters"));
        for (int i = 0; i < pf.size(); i++) {
            Object entry = pf.get(i);
            if (entry == null) continue;
            String pat = str(inv0(entry, "getKey"));
            if (pat.length() == 0) pat = str(fld(entry, "_pathSpec"));
            if (pat.length() == 0) pat = str(fld(entry, "key"));
            Object holder = inv0(entry, "getHolder");
            if (holder == null) holder = fld(entry, "_holder");
            if (holder == null) holder = inv0(entry, "getValue");
            String fn = holder != null ? str(inv0(holder, "getName")) : "";
            if (fn.length() > 0 && pat.length() > 0) addMapList(urlsByName, fn, pat);
        }
        Map svlsByName = new HashMap();
        Object sf = fld(h, "_servletFilters");
        if (sf instanceof Map) {
            for (Iterator it = ((Map) sf).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String svl = str(e.getKey());
                List fhs = (e.getValue() instanceof Collection) ? new ArrayList((Collection) e.getValue()) : toObjList(new Object[]{e.getValue()});
                for (int j = 0; j < fhs.size(); j++) {
                    Object holder = inv0(fhs.get(j), "getHolder");
                    if (holder == null) holder = fld(fhs.get(j), "_holder");
                    if (holder == null) holder = fhs.get(j);
                    String fn = holder != null ? str(inv0(holder, "getName")) : "";
                    if (fn.length() > 0) addMapList(svlsByName, fn, svl);
                }
            }
        }
        List holders = toObjList(inv0(h, "getFilters"));
        if (holders.isEmpty()) holders = toObjList(fld(h, "_filters"));
        for (int i = 0; i < holders.size(); i++) {
            Object fh = holders.get(i);
            if (fh == null) continue;
            String fn = str(inv0(fh, "getName"));
            String fc = str(inv0(fh, "getClassName"));
            Object inst = inv0(fh, "getFilter");
            if (inst == null) inst = fld(fh, "_filter");
            Class held = (Class) fld(fh, "_class");
            Class tc = inst != null ? inst.getClass() : (held != null ? held : loadCtxCls(ctx, fc));
            if (fc.length() == 0 && tc != null) fc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = inv0(fh, "getInitParameters");
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            appendComp(sb, cnt, "filter", path, "context", fn, fc, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), params, -1,
                    true, false, "", tc, active);
        }
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object ctx, Object h, String path, Set active) {
        Set seen = new HashSet();
        int idx = 0;
        idx = emitListeners(sb, cnt, path, fld(ctx, "_contextListeners"), "context", seen, idx, active);
        if (h != null) {
            idx = emitListeners(sb, cnt, path, fld(h, "_requestListeners"), "request", seen, idx, active);
            idx = emitListeners(sb, cnt, path, fld(h, "_requestAttributeListeners"), "request", seen, idx, active);
            idx = emitListeners(sb, cnt, path, fld(h, "_sessionListeners"), "session", seen, idx, active);
            emitListeners(sb, cnt, path, fld(h, "_contextAttributeListeners"), "context", seen, idx, active);
        }
    }

    private static int emitListeners(StringBuilder sb, int[] cnt, String path, Object raw, String kind, Set seen, int idx, Set active) {
        List list = toObjList(raw);
        for (int i = 0; i < list.size(); i++) {
            Object l = list.get(i);
            if (l == null || !seen.add(new Integer(System.identityHashCode(l)))) continue;
            Class lc = l.getClass();
            String cn = lc.getName();
            appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                    null, null, null, -1, true, false, kind, lc, active);
        }
        return idx;
    }

    private static boolean removeFilter(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object h = resolveHandler(ctx);
        if (h == null) return false;
        Object rawList = fld(h, "_filters");
        List holders = (rawList instanceof List) ? (List) rawList : toObjList(inv0(h, "getFilters"));
        Object target = null;
        String targetName = null;
        for (int i = 0; i < holders.size(); i++) {
            Object fh = holders.get(i);
            String fn = str(inv0(fh, "getName"));
            String fc = str(inv0(fh, "getClassName"));
            Object inst = fld(fh, "_filter");
            String ic = inst != null ? inst.getClass().getName() : "";
            if (matches(name, clsName, fn, fc, ic)) {
                if (!force && isActive(fc, ic, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Jetty 5 filter without force=true: " + fn;
                    return false;
                }
                target = fh;
                targetName = fn;
                if (rawList instanceof List) ((List) rawList).remove(i);
                break;
            }
        }
        if (target == null) return false;
        if (fld(h, "_filterMap") instanceof Map) ((Map) fld(h, "_filterMap")).remove(targetName);
        pruneHolderEntries(fld(h, "_pathFilters"), target, targetName);
        Object sf = fld(h, "_servletFilters");
        if (sf instanceof Map) {
            for (Iterator it = ((Map) sf).values().iterator(); it.hasNext();) {
                Object v = it.next();
                if (v == target) it.remove();
                else pruneHolderEntries(v, target, targetName);
            }
        }
        clearCacheObj(fld(h, "_chainCache"));
        clearCacheObj(fld(h, "_namedChainCache"));
        inv0(target, "stop");
        return true;
    }

    private static void pruneHolderEntries(Object raw, Object targetHolder, String targetName) {
        if (!(raw instanceof Collection)) return;
        for (Iterator it = ((Collection) raw).iterator(); it.hasNext();) {
            Object e = it.next();
            if (e == targetHolder) { it.remove(); continue; }
            Object h = inv0(e, "getHolder");
            if (h == null) h = fld(e, "_holder");
            if (h == null) h = inv0(e, "getValue");
            if (h == targetHolder || targetName.equals(str(inv0(h, "getName")))) it.remove();
        }
    }

    private static void clearCacheObj(Object c) {
        if (c instanceof Map) ((Map) c).clear();
        else if (c != null && c.getClass().isArray()) {
            int n = Array.getLength(c);
            for (int i = 0; i < n; i++) {
                Object item = Array.get(c, i);
                if (item instanceof Map) ((Map) item).clear();
                else Array.set(c, i, null);
            }
        }
    }

    private static boolean removeServlet(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object h = resolveHandler(ctx);
        if (h == null) return false;
        Object rawList = fld(h, "_servlets");
        Map nameMap = (fld(h, "_nameMap") instanceof Map) ? (Map) fld(h, "_nameMap") : null;
        List holders = (rawList instanceof List) ? new ArrayList((List) rawList) : (nameMap != null ? new ArrayList(nameMap.values()) : toObjList(inv0(h, "getServlets")));
        Object target = null;
        String targetName = null;
        for (int i = 0; i < holders.size(); i++) {
            Object sh = holders.get(i);
            String sn = str(inv0(sh, "getName"));
            String sc = str(inv0(sh, "getClassName"));
            Object inst = fld(sh, "_servlet");
            String ic = inst != null ? inst.getClass().getName() : "";
            if (matches(name, clsName, sn, sc, ic)) {
                if (!force && isActive(sc, ic, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Jetty 5 servlet without force=true: " + sn;
                    return false;
                }
                target = sh;
                targetName = sn;
                break;
            }
        }
        if (target == null) return false;
        if (rawList instanceof List) ((List) rawList).remove(target);
        if (nameMap != null) nameMap.remove(targetName);
        Object sm = fld(h, "_servletMap");
        if (sm instanceof Map) {
            List rm = new ArrayList();
            for (Iterator it = ((Map) sm).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                if (e.getValue() == target || targetName.equals(str(inv0(e.getValue(), "getName")))) rm.add(e.getKey());
            }
            for (int i = 0; i < rm.size(); i++) ((Map) sm).remove(rm.get(i));
        }
        inv0(target, "stop");
        return true;
    }

    private static boolean removeListener(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object h = resolveHandler(ctx);
        boolean removed = removeFromList(fld(ctx, "_contextListeners"), name, clsName, force, active, err);
        if (err[0] != null) return false;
        if (h != null) {
            String[] fields = new String[]{"_requestListeners", "_requestAttributeListeners", "_sessionListeners", "_contextAttributeListeners"};
            Object jsr = fld(h, "_jsr154Filter");
            for (int i = 0; i < fields.length; i++) {
                boolean hit = removeFromList(fld(h, fields[i]), name, clsName, force, active, err);
                if (err[0] != null) return false;
                if (hit) {
                    removed = true;
                    if (jsr != null) removeFromList(fld(jsr, fields[i]), name, clsName, true, active, err);
                }
            }
        }
        return removed;
    }

    private static boolean removeFromList(Object raw, String name, String clsName, boolean force, Set active, String[] err) {
        if (!(raw instanceof List)) return false;
        List list = (List) raw;
        for (int i = 0; i < list.size(); i++) {
            Object l = list.get(i);
            if (l == null) continue;
            String cn = l.getClass().getName();
            if (matches(name, clsName, cn + "#" + i, cn, cn)) {
                if (!force && isActive(cn, cn, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Jetty 5 listener without force=true: " + cn;
                    return false;
                }
                list.remove(i);
                return true;
            }
        }
        return false;
    }

    private static String ctxPath(Object ctx) { return normCtx(str(inv0(ctx, "getContextPath"))); }

    private static Class loadCtxCls(Object ctx, String name) {
        if (name == null || name.length() == 0) return null;
        ClassLoader cl = (ClassLoader) inv0(ctx, "getClassLoader");
        return loadCls(name, cl);
    }

    private static void appendComp(
            StringBuilder sb, int[] cnt, String type, String ctxPath, String scope,
            String name, String clsName, String instCls, int order,
            List urls, List svls, Map params, int loadOnStartup,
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
        if (params != null && !params.isEmpty()) { sb.append(",\"init_params\":"); jmap(sb, params); }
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
        String selfName = Jetty5ContainerPlugin.class.getName();
        ClassLoader pl = Jetty5ContainerPlugin.class.getClassLoader();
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

    private static Object inv1(Object target, String name, Class pType, Object arg) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(name, new Class[]{pType});
            m.setAccessible(true);
            return m.invoke(target, new Object[]{arg});
        } catch (Throwable ignored) { return null; }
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
