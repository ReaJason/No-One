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

public final class Resin2ContainerPlugin {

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
            List apps = discoverApps();
            if (apps.isEmpty()) {
                putErr(out, "container_not_detected", "No active Resin 2 Application contexts detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                String filterCtx = normFilterCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", ""))));
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(apps, filterCtx, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, apps, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverApps() {
        List out = new ArrayList();
        Set seen = new HashSet();
        harvestLoader(Thread.currentThread().getContextClassLoader(), out, seen);
        harvestLoader(Resin2ContainerPlugin.class.getClassLoader(), out, seen);
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { harvestLoader(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
            Object target = fld(t, "target");
            if (target == null) target = t;
            Object srv = fld(target, "server");
            if (srv == null) srv = fld(target, "this$0");
            walkResin2(srv, out, seen, new HashSet(), 0);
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
            Object app = inv1(cl, "getAttribute", String.class, "caucho.application");
            if (isResin2App(app)) {
                addUnique(app, out, seen);
                walkResin2(fld(app, "server"), out, seen, new HashSet(), 0);
            }
            ClassLoader p = cl.getParent();
            if (p != null && !v.contains(p)) q.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !v.contains(d)) q.add(d);
        }
    }

    private static void walkResin2(Object node, List out, Set seen, Set visited, int depth) {
        if (node == null || depth > 4 || !visited.add(new Integer(System.identityHashCode(node)))) return;
        if (isResin2App(node)) { addUnique(node, out, seen); return; }
        if (!node.getClass().getName().startsWith("com.caucho.")) return;
        String[] fields = new String[]{"applications", "_applications", "hosts", "_hosts", "hostTable", "appTable"};
        for (int i = 0; i < fields.length; i++) {
            Object raw = fld(node, fields[i]);
            if (raw instanceof Map) {
                for (Iterator it = ((Map) raw).values().iterator(); it.hasNext();) walkResin2(it.next(), out, seen, visited, depth + 1);
            } else {
                List list = toObjList(raw);
                for (int j = 0; j < list.size(); j++) walkResin2(list.get(j), out, seen, visited, depth + 1);
            }
        }
    }

    private static boolean isResin2App(Object o) {
        return o != null && "com.caucho.server.http.Application".equals(o.getClass().getName());
    }

    private static void handleRemove(Map args, Map out, List apps, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String ctxPath = normCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", "/"))));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String filterCtx = normFilterCtx(getArg(args, "fc", getArg(args, "fctx", getArg(args, "filter_context_path", ""))));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        Object app = null;
        for (int i = 0; i < apps.size(); i++) {
            if (ctxPath.equals(ctxPath(apps.get(i)))) { app = apps.get(i); break; }
        }
        if (app == null) { putErr(out, "context_not_found", "Resin 2 Application not found: " + ctxPath); return; }

        String[] err = new String[2];
        boolean ok;
        if ("filter".equals(type)) ok = removeFilter(app, name, clsName, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(app, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(app, name, clsName, force, active, err);
        else { putErr(out, "invalid_type", "Unsupported Resin 2 component type: " + type); return; }

        if (!ok) {
            putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : ("Target " + type + " not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(apps, filterCtx, true, true, active)));
    }

    private static String buildSnapshot(List apps, String filterCtx, boolean includeRemoved, boolean removed, Set active) {
        StringBuilder ctxJson = new StringBuilder(256);
        StringBuilder compJson = new StringBuilder(4096);
        int ctxCount = 0;
        int[] compCount = new int[]{0};

        for (int i = 0; i < apps.size(); i++) {
            Object app = apps.get(i);
            String path = ctxPath(app);
            if (filterCtx.length() > 0 && !filterCtx.equals(path)) continue;
            if (ctxCount++ > 0) ctxJson.append(',');
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":").append(js(str(inv0(app, "getAppDir"))))
                    .append(",\"state\":\"STARTED\"")
                    .append(",\"display_name\":").append(js(str(inv0(app, "getServletContextName"))))
                    ;
            appendCtxMeta(ctxJson, app);
            ctxJson.append('}');

            appendServlets(compJson, compCount, app, path, active);
            appendFilters(compJson, compCount, app, path, active);
            appendListeners(compJson, compCount, app, path, active);
        }

        String info = !apps.isEmpty() ? str(inv0(apps.get(0), "getServerInfo")) : "";
        if (info.length() == 0) info = "Resin/2.1";
        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"resin\",\"server_info\":").append(js(info));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object app, String path, Set active) {
        Map cfgs = new LinkedHashMap();
        Object raw = fld(app, "_servlets");
        if (!(raw instanceof Map)) raw = fld(app, "servlets");
        if (raw instanceof Map) cfgs.putAll((Map) raw);

        Map urlsByName = new HashMap();
        List smap = toObjList(fld(app, "_servletMap"));
        if (smap.isEmpty()) smap = toObjList(fld(app, "servletMap"));
        for (int i = 0; i < smap.size(); i++) {
            Object m = smap.get(i);
            String sn = str(inv0(m, "getServletName"));
            if (sn.length() == 0) sn = str(fld(m, "servletName"));
            if (sn.length() == 0) sn = str(fld(m, "_servletName"));
            String pat = str(inv0(m, "getURLPattern"));
            if (pat.length() == 0) pat = str(fld(m, "urlPattern"));
            if (pat.length() == 0) pat = str(fld(m, "_urlPattern"));
            if (sn.length() > 0 && pat.length() > 0) addMapList(urlsByName, sn, pat);
        }

        int idx = 0;
        for (Iterator it = cfgs.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object cfg = e.getValue();
            if (cfg == null) continue;
            String sc = str(inv0(cfg, "getClassName"));
            if (sc.length() == 0) sc = str(inv0(cfg, "getServletClassName"));
            if (sc.length() == 0) sc = str(fld(cfg, "_className"));
            Object inst = fld(cfg, "_servlet");
            if (inst == null) inst = fld(cfg, "servlet");
            Class tc = inst != null ? inst.getClass() : loadCtxCls(app, sc);
            if (sc.length() == 0 && tc != null) sc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            appendComp(sb, cnt, "servlet", path, "context", sn, sc, ic, idx++,
                    (List) urlsByName.get(sn), null, -1, true, false, "", tc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object app, String path, Set active) {
        Map cfgs = new LinkedHashMap();
        Object raw = fld(app, "_filters");
        if (!(raw instanceof Map)) raw = fld(app, "filters");
        if (raw instanceof Map) cfgs.putAll((Map) raw);

        List flist = toObjList(fld(app, "_filterList"));
        if (flist.isEmpty()) flist = toObjList(fld(app, "filterList"));
        for (int i = 0; i < flist.size(); i++) {
            Object fc = flist.get(i);
            String fn = str(inv0(fc, "getFilterName"));
            if (fn.length() > 0 && !cfgs.containsKey(fn)) cfgs.put(fn, fc);
        }

        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        List ordered = new ArrayList();
        List fmap = toObjList(fld(app, "_filterMap"));
        if (fmap.isEmpty()) fmap = toObjList(fld(app, "filterMap"));
        for (int i = 0; i < fmap.size(); i++) {
            Object fm = fmap.get(i);
            String fn = str(inv0(fm, "getFilterName"));
            if (fn.length() == 0) fn = str(fld(fm, "_filterName"));
            if (fn.length() == 0) fn = str(fld(fm, "filterName"));
            if (fn.length() == 0) continue;
            if (!ordered.contains(fn)) ordered.add(fn);
            String pat = str(inv0(fm, "getURLPattern"));
            if (pat.length() == 0) pat = str(fld(fm, "_urlPattern"));
            if (pat.length() == 0) pat = str(fld(fm, "urlPattern"));
            if (pat.length() > 0) addMapList(urlsByName, fn, pat);
            String svl = str(inv0(fm, "getServletName"));
            if (svl.length() == 0) svl = str(fld(fm, "_servletName"));
            if (svl.length() > 0) addMapList(svlsByName, fn, svl);
        }
        for (Iterator it = cfgs.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (k != null && !ordered.contains(String.valueOf(k))) ordered.add(String.valueOf(k));
        }

        for (int i = 0; i < ordered.size(); i++) {
            String fn = (String) ordered.get(i);
            Object cfg = cfgs.get(fn);
            String fc = cfg != null ? str(inv0(cfg, "getFilterClassName")) : "";
            if (fc.length() == 0 && cfg != null) fc = str(inv0(cfg, "getClassName"));
            if (fc.length() == 0 && cfg != null) fc = str(fld(cfg, "_className"));
            Object inst = cfg != null ? inv0(cfg, "getFilter") : null;
            if (inst == null && cfg != null) inst = fld(cfg, "_filter");
            if (inst == null && cfg != null) inst = fld(cfg, "filter");
            Class tc = inst != null ? inst.getClass() : loadCtxCls(app, fc);
            if (fc.length() == 0 && tc != null) fc = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            appendComp(sb, cnt, "filter", path, "context", fn, fc, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), -1,
                    cfgs.containsKey(fn), false, "", tc, active);
        }
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object app, String path, Set active) {
        Set seen = new HashSet();
        int idx = 0;
        String[] fields = new String[]{"_listeners", "listeners", "_contextListeners", "_sessionListeners", "_requestListeners"};
        for (int f = 0; f < fields.length; f++) {
            List list = toObjList(fld(app, fields[f]));
            for (int i = 0; i < list.size(); i++) {
                Object l = list.get(i);
                if (l == null || !seen.add(new Integer(System.identityHashCode(l)))) continue;
                Class lc = l.getClass();
                String cn = lc.getName();
                appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                        null, null, -1, true, false, "event", lc, active);
            }
        }
    }

    private static boolean removeFilter(Object app, String name, String clsName, boolean force, Set active, String[] err) {
        Map filters = (fld(app, "_filters") instanceof Map) ? (Map) fld(app, "_filters")
                : ((fld(app, "filters") instanceof Map) ? (Map) fld(app, "filters") : null);
        List flist = (fld(app, "_filterList") instanceof List) ? (List) fld(app, "_filterList")
                : ((fld(app, "filterList") instanceof List) ? (List) fld(app, "filterList") : null);
        String targetName = null;
        String targetCls = "";
        String targetInst = "";

        if (filters != null) {
            for (Iterator it = filters.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String fn = String.valueOf(e.getKey());
                Object cfg = e.getValue();
                String fc = cfg != null ? str(inv0(cfg, "getFilterClassName")) : "";
                if (fc.length() == 0 && cfg != null) fc = str(inv0(cfg, "getClassName"));
                Object inst = cfg != null ? fld(cfg, "_filter") : null;
                if (inst == null && cfg != null) inst = fld(cfg, "filter");
                String ic = inst != null ? inst.getClass().getName() : "";
                if (matches(name, clsName, fn, fc, ic)) {
                    targetName = fn; targetCls = fc; targetInst = ic; break;
                }
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Resin 2 filter without force=true: " + targetName;
            return false;
        }
        filters.remove(targetName);
        if (flist != null) {
            for (int i = flist.size() - 1; i >= 0; i--) {
                if (targetName.equals(str(inv0(flist.get(i), "getFilterName")))) flist.remove(i);
            }
        }
        Object fmap = fld(app, "_filterMap");
        if (!(fmap instanceof List)) fmap = fld(app, "filterMap");
        if (fmap instanceof List) {
            List list = (List) fmap;
            for (int i = list.size() - 1; i >= 0; i--) {
                Object fm = list.get(i);
                String fn = str(inv0(fm, "getFilterName"));
                if (fn.length() == 0) fn = str(fld(fm, "_filterName"));
                if (fn.length() == 0) fn = str(fld(fm, "filterName"));
                if (targetName.equals(fn)) list.remove(i);
            }
        }
        inv0(app, "clearCache");
        return true;
    }

    private static boolean removeServlet(Object app, String name, String clsName, boolean force, Set active, String[] err) {
        Map servlets = (fld(app, "_servlets") instanceof Map) ? (Map) fld(app, "_servlets")
                : ((fld(app, "servlets") instanceof Map) ? (Map) fld(app, "servlets") : null);
        if (servlets == null) return false;
        String targetName = null;
        String targetCls = "";
        String targetInst = "";
        for (Iterator it = servlets.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String sn = String.valueOf(e.getKey());
            Object cfg = e.getValue();
            String sc = cfg != null ? str(inv0(cfg, "getClassName")) : "";
            Object inst = cfg != null ? fld(cfg, "_servlet") : null;
            String ic = inst != null ? inst.getClass().getName() : "";
            if (matches(name, clsName, sn, sc, ic)) {
                targetName = sn; targetCls = sc; targetInst = ic; break;
            }
        }
        if (targetName == null) return false;
        if (!force && isActive(targetCls, targetInst, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Resin 2 servlet without force=true: " + targetName;
            return false;
        }
        servlets.remove(targetName);
        Object smap = fld(app, "_servletMap");
        if (!(smap instanceof List)) smap = fld(app, "servletMap");
        if (smap instanceof List) {
            List list = (List) smap;
            for (int i = list.size() - 1; i >= 0; i--) {
                Object m = list.get(i);
                String sn = str(inv0(m, "getServletName"));
                if (sn.length() == 0) sn = str(fld(m, "servletName"));
                if (sn.length() == 0) sn = str(fld(m, "_servletName"));
                if (targetName.equals(sn)) list.remove(i);
            }
        }
        inv0(app, "clearCache");
        return true;
    }

    private static boolean removeListener(Object app, String name, String clsName, boolean force, Set active, String[] err) {
        String[] fields = new String[]{"_listeners", "listeners", "_contextListeners", "_sessionListeners", "_requestListeners"};
        boolean removed = false;
        for (int f = 0; f < fields.length; f++) {
            Object raw = fld(app, fields[f]);
            if (!(raw instanceof List)) continue;
            List list = (List) raw;
            for (int i = list.size() - 1; i >= 0; i--) {
                Object l = list.get(i);
                if (l == null) continue;
                String cn = l.getClass().getName();
                if (matches(name, clsName, cn + "#" + i, cn, cn) || (name.length() == 0 && clsName.equals(cn))) {
                    if (!force && isActive(cn, cn, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active Resin 2 listener without force=true: " + cn;
                        return false;
                    }
                    list.remove(i);
                    removed = true;
                }
            }
        }
        if (removed) inv0(app, "clearCache");
        return removed;
    }

    private static String ctxPath(Object app) { return normCtx(str(inv0(app, "getContextPath"))); }

    private static Class loadCtxCls(Object app, String name) {
        if (name == null || name.length() == 0) return null;
        ClassLoader cl = (ClassLoader) inv0(app, "getClassLoader");
        if (cl != null) { try { return Class.forName(name, false, cl); } catch (Throwable ignored) {} }
        try { return Class.forName(name, false, Thread.currentThread().getContextClassLoader()); } catch (Throwable ignored) {}
        try { return Class.forName(name); } catch (Throwable ignored) { return null; }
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
        String selfName = Resin2ContainerPlugin.class.getName();
        ClassLoader pl = Resin2ContainerPlugin.class.getClassLoader();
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
