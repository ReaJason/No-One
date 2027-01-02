import java.lang.ref.Reference;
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

public final class GlassFishContainerPlugin {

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
                putErr(out, "container_not_detected", "No active GlassFish / Payara WebModule contexts detected");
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
        collectFromLoader(Thread.currentThread().getContextClassLoader(), out, seen);
        collectFromLoader(GlassFishContainerPlugin.class.getClassLoader(), out, seen);
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { collectFromLoader(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
            String tn = t.getName();
            if (tn == null || tn.indexOf("ContainerBackgroundProcessor") < 0) continue;
            Object target = threadTarget(t);
            Object outer = extractProcessorContainer(target);
            if (outer != null) walkContainer(outer, out, seen);
        }
        return out;
    }

    private static Object threadTarget(Thread t) {
        Object target = fld(t, "target");
        if (target == null) target = fld(t, "runnable");
        if (target == null) target = unsafeFld(t, "target");
        if (target == null) {
            Object holder = fld(t, "holder");
            if (holder == null) holder = unsafeFld(t, "holder");
            if (holder != null) {
                target = fld(holder, "task");
                if (target == null) target = unsafeFld(holder, "task");
            }
        } else if (fld(target, "task") != null) {
            target = fld(target, "task");
        }
        return target;
    }

    private static Object extractProcessorContainer(Object target) {
        if (target == null) return null;
        Object outer = fld(target, "this$0");
        if (outer == null) {
            Object atom = fld(target, "containerBackgroundProcessorAtomic");
            if (atom != null) {
                Object proc = (atom instanceof Reference) ? ((Reference) atom).get() : null;
                if (proc == null && atom.getClass().getName().indexOf("Atomic") >= 0) proc = inv0(atom, "get");
                if (proc == null) proc = atom;
                outer = fld(proc, "base");
                if (outer == null) outer = fld(proc, "this$0");
            }
        }
        if (outer == null) outer = fld(target, "base");
        if (outer instanceof Reference) outer = ((Reference) outer).get();
        return outer;
    }

    private static void collectFromLoader(ClassLoader start, List out, Set seen) {
        if (start == null) return;
        List q = new ArrayList();
        Set visited = new HashSet();
        q.add(start);
        for (int idx = 0; idx < q.size(); idx++) {
            ClassLoader cl = (ClassLoader) q.get(idx);
            if (cl == null || !visited.add(cl)) continue;
            Object res = inv0(cl, "getResources");
            if (res == null) res = fld(cl, "resources");
            Object c = res != null ? inv0(res, "getContext") : null;
            if (c == null && res != null) c = fld(res, "context");
            if (c == null) c = inv0(cl, "getContext");
            if (c == null) c = fld(cl, "context");
            if (c == null) c = fld(cl, "webModule");
            if (isGfCtx(c)) {
                addCtxAndSiblings(c, out, seen);
                return;
            }
            ClassLoader p = cl.getParent();
            if (p != null && !visited.contains(p)) q.add(p);
            ClassLoader def = cl.getClass().getClassLoader();
            if (def != null && !visited.contains(def)) q.add(def);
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
        if (isGfCtx(container)) {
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
            for (Iterator it = ((Map) map).values().iterator(); it.hasNext();) walkContainer(it.next(), out, seen);
        }
    }

    private static boolean isGfCtx(Object o) {
        if (o == null) return false;
        Class c = o.getClass();
        return hasInterface(c, "org.apache.catalina.Context") || "com.sun.enterprise.web.WebModule".equals(c.getName());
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
        if (targetCtx == null) { putErr(out, "context_not_found", "Context not found: " + ctxPath); return; }
        String[] err = new String[2];
        boolean ok;
        if ("valve".equals(type)) ok = removeValve(targetCtx, scope, name, clsName, force, active, err);
        else if ("filter".equals(type)) ok = removeFilter(targetCtx, name, clsName, false, force, active, err);
        else if ("servlet".equals(type)) ok = removeServlet(targetCtx, name, clsName, force, active, err);
        else if ("listener".equals(type)) ok = removeListener(targetCtx, name, clsName, force, active, err);
        else if ("websocket".equals(type)) {
            ok = removeJsrWs(targetCtx, name, clsName, force, active, err);
            if (!ok && err[0] == null) ok = removeFilter(targetCtx, name, clsName, true, force, active, err);
        } else {
            putErr(out, "invalid_type", "Unsupported GlassFish component type: " + type);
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
        sb.append("{\"container_type\":\"glassfish\",\"server_info\":").append(js(serverInfo));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendValves(StringBuilder sb, int[] cnt, Object container, String path, String scope, Set active) {
        Object pipe = inv0(container, "getPipeline");
        if (pipe == null) return;
        Object basic = inv0(pipe, "getBasic");
        List valves = collectPipeValves(pipe);
        for (int i = 0; i < valves.size(); i++) {
            Object v = valves.get(i);
            if (v == null) continue;
            Object inner = fld(v, "valve");
            Object real = inner != null ? inner : v;
            Class vc = real.getClass();
            appendComp(sb, cnt, "valve", path, scope, simpleName(vc.getName()) + "#" + i,
                    vc.getName(), vc.getName(), i, null, null, null, null, -1,
                    false, true, v == basic || real == basic, "", vc, active);
        }
    }

    private static List collectPipeValves(Object pipe) {
        List out = new ArrayList();
        Set seen = new HashSet();
        Object tc = fld(pipe, "firstTcValve");
        int guard = 0;
        while (tc != null && guard++ < 64 && seen.add(new Integer(System.identityHashCode(tc)))) {
            out.add(tc);
            tc = inv0(tc, "getNext");
        }
        List gfValves = toObjList(inv0(pipe, "getValves"));
        for (int i = 0; i < gfValves.size(); i++) {
            Object v = gfValves.get(i);
            if (v == null) continue;
            Object inner = fld(v, "valve");
            if (seen.add(new Integer(System.identityHashCode(v)))
                    && (inner == null || seen.add(new Integer(System.identityHashCode(inner))))) {
                out.add(v);
            }
        }
        return out;
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Map mapByServlet = new HashMap();
        List pats = toObjList(inv0(ctx, "findServletMappings"));
        for (int i = 0; i < pats.size(); i++) {
            String pat = str(pats.get(i));
            String sn = str(inv1(ctx, "findServletMapping", String.class, pat));
            if (sn.length() > 0) addMapList(mapByServlet, sn, pat);
        }
        List ch = toObjList(inv0(ctx, "findChildren"));
        for (int i = 0; i < ch.size(); i++) {
            Object w = ch.get(i);
            if (w == null) continue;
            String name = str(inv0(w, "getName"));
            String clsName = str(inv0(w, "getServletClass"));
            Object inst = fld(w, "instance");
            if (inst == null && intVal(inv0(w, "getLoadOnStartup"), -1) >= 0) inst = inv0(w, "getServlet");
            Class tc = inst != null ? inst.getClass() : loadCtxCls(ctx, clsName);
            if (clsName.length() == 0 && tc != null) clsName = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            appendComp(sb, cnt, "servlet", path, "context", name, clsName, ic, i,
                    (List) mapByServlet.get(name), null, null, null,
                    intVal(inv0(w, "getLoadOnStartup"), -1), boolVal(inv0(w, "isAsyncSupported")),
                    true, false, "", tc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Map defsByName = new LinkedHashMap();
        List defs = toObjList(inv0(ctx, "findFilterDefs"));
        for (int i = 0; i < defs.size(); i++) {
            Object d = defs.get(i);
            String fn = str(inv0(d, "getFilterName"));
            if (fn.length() > 0) defsByName.put(fn, d);
        }
        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        Map dispByName = new HashMap();
        List ordered = new ArrayList();
        List maps = toObjList(inv0(ctx, "findFilterMaps"));
        for (int i = 0; i < maps.size(); i++) {
            Object fm = maps.get(i);
            String fn = str(inv0(fm, "getFilterName"));
            if (fn.length() == 0) continue;
            if (!ordered.contains(fn)) ordered.add(fn);
            collectStrArr(inv0(fm, "getURLPatterns"), urlsByName, fn);
            String su = str(inv0(fm, "getURLPattern"));
            if (su.length() > 0) addMapList(urlsByName, fn, su);
            collectStrArr(inv0(fm, "getServletNames"), svlsByName, fn);
            String ss = str(inv0(fm, "getServletName"));
            if (ss.length() > 0) addMapList(svlsByName, fn, ss);
            collectStrArr(inv0(fm, "getDispatcherNames"), dispByName, fn);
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
            Object inst = def != null ? inv0(def, "getFilter") : null;
            if (inst == null && cfg != null) {
                inst = fld(cfg, "filter");
                if (inst == null) inst = inv0(cfg, "getFilter");
            }
            if (def == null && cfg != null) def = fld(cfg, "filterDef");
            String clsName = def != null ? str(inv0(def, "getFilterClass")) : "";
            if (clsName.length() == 0 && def != null) clsName = str(inv0(def, "getFilterClassName"));
            Class tc = inst != null ? inst.getClass() : loadCtxCls(ctx, clsName);
            if (clsName.length() == 0 && tc != null) clsName = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            String compType = isRawWs(tc) ? "websocket" : "filter";
            appendComp(sb, cnt, compType, path, "context", fn, clsName, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), (List) dispByName.get(fn),
                    null, -1, false, defsByName.containsKey(fn), false, "", tc, active);
        }
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Set seen = new HashSet();
        int idx = 0;
        List ev = toObjList(inv0(ctx, "getApplicationListeners"));
        if (ev.isEmpty()) ev = toObjList(inv0(ctx, "getApplicationEventListeners"));
        for (int i = 0; i < ev.size(); i++) {
            Object l = ev.get(i);
            if (l == null || (l instanceof String) || !seen.add(new Integer(System.identityHashCode(l)))) continue;
            Class lc = l.getClass();
            String cn = lc.getName();
            appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                    null, null, null, null, -1, false, true, false, "event", lc, active);
        }
        List lf = toObjList(inv0(ctx, "getApplicationLifecycleListeners"));
        for (int i = 0; i < lf.size(); i++) {
            Object l = lf.get(i);
            if (l == null || (l instanceof String) || !seen.add(new Integer(System.identityHashCode(l)))) continue;
            Class lc = l.getClass();
            String cn = lc.getName();
            appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                    null, null, null, null, -1, false, true, false, "lifecycle", lc, active);
        }
    }

    private static void appendJsrWebSockets(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) return;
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
                    idx = emitWsEntry(sb, cnt, path, String.valueOf(e.getKey()), e.getValue(), seen, idx, active);
                }
            } else if (raw instanceof Collection) {
                for (Iterator it = ((Collection) raw).iterator(); it.hasNext();) {
                    idx = emitWsEntry(sb, cnt, path, "", it.next(), seen, idx, active);
                }
            }
        }
    }

    private static int emitWsEntry(StringBuilder sb, int[] cnt, String path, String keyPath, Object val, Set seen, int idx, Set active) {
        if (val == null) return idx;
        Object cfg = inv0(val, "getConfig");
        if (cfg == null) cfg = inv0(val, "getEndpointConfig");
        if (cfg == null) cfg = val;
        Class epCls = (Class) inv0(cfg, "getEndpointClass");
        String wsPath = str(inv0(cfg, "getPath"));
        if (wsPath.length() == 0) wsPath = keyPath;
        String cn = epCls != null ? epCls.getName() : cfg.getClass().getName();
        if (!seen.add(wsPath + "|" + cn)) return idx;
        List urls = new ArrayList(1);
        if (wsPath.length() > 0) urls.add(wsPath);
        appendComp(sb, cnt, "websocket", path, "context", wsPath.length() > 0 ? wsPath : cn,
                cn, cn, idx + 1, urls, null, null, null, -1, true, true, false, "", epCls != null ? epCls : cfg.getClass(), active);
        return idx + 1;
    }

    private static boolean removeValve(Object targetCtx, String scope, String name, String clsName, boolean force, Set active, String[] err) {
        Object container = targetCtx;
        if ("host".equals(scope)) container = inv0(targetCtx, "getParent");
        else if ("engine".equals(scope)) {
            Object h = inv0(targetCtx, "getParent");
            container = h != null ? inv0(h, "getParent") : null;
        }
        if (container == null) return false;
        Object pipe = inv0(container, "getPipeline");
        if (pipe == null) return false;
        Object basic = inv0(pipe, "getBasic");
        List valves = collectPipeValves(pipe);
        for (int i = 0; i < valves.size(); i++) {
            Object v = valves.get(i);
            if (v == null) continue;
            Object inner = fld(v, "valve");
            Object real = inner != null ? inner : v;
            String vc = real.getClass().getName();
            String vn = simpleName(vc) + "#" + i;
            if (!matches(name, clsName, vn, vc, v.getClass().getName())) continue;
            if (v == basic || real == basic) {
                err[0] = "cannot_remove_basic_valve";
                err[1] = "Basic pipeline valve cannot be removed: " + vc;
                return false;
            }
            if (!force && isActive(vc, v.getClass().getName(), active)) {
                err[0] = "cannot_remove_active_endpoint";
                err[1] = "Refusing to remove active endpoint valve without force=true: " + vc;
                return false;
            }
            unlinkTcValve(pipe, v, real);
            inv1ByName(pipe, "removeValve", v);
            if (real != v) inv1ByName(pipe, "removeValve", real);
            return true;
        }
        return false;
    }

    private static void unlinkTcValve(Object pipe, Object v, Object real) {
        Object prev = null;
        Object cur = fld(pipe, "firstTcValve");
        int guard = 0;
        while (cur != null && guard++ < 64) {
            Object next = inv0(cur, "getNext");
            if (cur == v || cur == real) {
                if (prev == null) setFld(pipe, "firstTcValve", next);
                else setNextValve(prev, next);
                if (fld(pipe, "lastTcValve") == cur) setFld(pipe, "lastTcValve", prev);
                setNextValve(cur, null);
                return;
            }
            prev = cur;
            cur = next;
        }
    }

    private static void setNextValve(Object valve, Object next) {
        if (valve == null) return;
        Class cur = valve.getClass();
        while (cur != null) {
            Method[] ms = cur.getDeclaredMethods();
            for (int i = 0; i < ms.length; i++) {
                if ("setNext".equals(ms[i].getName()) && ms[i].getParameterTypes().length == 1) {
                    try { ms[i].setAccessible(true); ms[i].invoke(valve, new Object[]{next}); return; } catch (Throwable ignored) {}
                }
            }
            cur = cur.getSuperclass();
        }
    }

    private static boolean removeFilter(Object ctx, String name, String clsName, boolean rawWsOnly, boolean force, Set active, String[] err) {
        List defs = toObjList(inv0(ctx, "findFilterDefs"));
        Map cfgs = (fld(ctx, "filterConfigs") instanceof Map) ? (Map) fld(ctx, "filterConfigs") : null;
        String targetName = null;
        Object targetDef = null;
        Object targetCfg = null;
        String targetClsName = "";
        Class targetCls = null;

        for (int i = 0; i < defs.size(); i++) {
            Object d = defs.get(i);
            String fn = str(inv0(d, "getFilterName"));
            String fc = str(inv0(d, "getFilterClass"));
            if (fc.length() == 0) fc = str(inv0(d, "getFilterClassName"));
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
        List maps = toObjList(inv0(ctx, "findFilterMaps"));
        for (int i = 0; i < maps.size(); i++) {
            Object fm = maps.get(i);
            if (targetName.equals(str(inv0(fm, "getFilterName")))) inv1ByName(ctx, "removeFilterMap", fm);
        }
        if (targetDef != null) inv1ByName(ctx, "removeFilterDef", targetDef);
        Object defsMap = fld(ctx, "filterDefs");
        if (defsMap instanceof Map) ((Map) defsMap).remove(targetName);
        if (cfgs != null) cfgs.remove(targetName);
        if (targetCfg != null) inv0(targetCfg, "release");
        return true;
    }

    private static boolean removeServlet(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        List ch = toObjList(inv0(ctx, "findChildren"));
        for (int i = 0; i < ch.size(); i++) {
            Object w = ch.get(i);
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
            List pats = toObjList(inv0(ctx, "findServletMappings"));
            for (int j = 0; j < pats.size(); j++) {
                String pat = str(pats.get(j));
                if (sn.equals(str(inv1(ctx, "findServletMapping", String.class, pat)))) {
                    inv1(ctx, "removeServletMapping", String.class, pat);
                }
            }
            inv1ByName(ctx, "removeChild", w);
            inv0(w, "unload");
            inv0(w, "stop");
            return true;
        }
        return false;
    }

    private static boolean removeListener(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        String[] fields = new String[]{
            "eventListeners",
            "contextListeners",
            "sessionListeners",
            "applicationListeners",
            "applicationEventListenersObjects",
            "applicationEventListenersList",
            "applicationEventListeners",
            "applicationLifecycleListenersObjects"
        };
        boolean removed = false;
        for (int i = 0; i < fields.length; i++) {
            removed = removeListenerFromField(ctx, fields[i], name, clsName, force, active, err) || removed;
            if (err[0] != null) return false;
        }
        return removed;
    }

    private static boolean removeListenerFromField(Object ctx, String fieldName, String name, String clsName, boolean force, Set active, String[] err) {
        Object raw = fld(ctx, fieldName);
        if (raw instanceof List) {
            List list = (List) raw;
            int idx = 0;
            for (int i = 0; i < list.size(); i++) {
                Object l = list.get(i);
                if (l == null || (l instanceof String)) continue;
                String cn = l.getClass().getName();
                int curIdx = idx++;
                if (matches(name, clsName, cn + "#" + curIdx, cn, cn)
                        || matches(name, clsName, cn + "#" + i, cn, cn)
                        || (clsName.length() > 0 && clsName.equals(cn) && (name.length() == 0 || name.startsWith(cn + "#")))) {
                    if (!force && isActive(cn, cn, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active endpoint listener without force=true: " + cn;
                        return false;
                    }
                    list.remove(i);
                    return true;
                }
            }
        } else if (raw != null && raw.getClass().isArray()) {
            int n = Array.getLength(raw);
            List kept = new ArrayList();
            boolean hit = false;
            for (int i = 0; i < n; i++) {
                Object l = Array.get(raw, i);
                if (l != null && !(l instanceof String)) {
                    String cn = l.getClass().getName();
                    if (!hit && matches(name, clsName, cn + "#" + i, cn, cn)) {
                        if (!force && isActive(cn, cn, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active endpoint listener without force=true: " + cn;
                            return false;
                        }
                        hit = true;
                        continue;
                    }
                }
                kept.add(l);
            }
            if (hit) {
                Object newArr = Array.newInstance(raw.getClass().getComponentType(), kept.size());
                for (int i = 0; i < kept.size(); i++) Array.set(newArr, i, kept.get(i));
                setFld(ctx, fieldName, newArr);
                return true;
            }
        }
        return false;
    }

    private static boolean removeJsrWs(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) return false;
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

    private static Object findTargetCtx(List contexts, String ctxPath, String scope) {
        for (int i = 0; i < contexts.size(); i++) {
            if (ctxPath.equals(ctxPath(contexts.get(i)))) return contexts.get(i);
        }
        return (("engine".equals(scope) || "host".equals(scope)) && !contexts.isEmpty()) ? contexts.get(0) : null;
    }

    private static String detectServerInfo(List contexts) {
        if (!contexts.isEmpty()) {
            Object sc = inv0(contexts.get(0), "getServletContext");
            String info = sc != null ? str(inv0(sc, "getServerInfo")) : "";
            if (info.length() > 0) return info;
        }
        return "Eclipse GlassFish";
    }

    private static String ctxPath(Object ctx) { return normCtx(str(inv0(ctx, "getPath"))); }
    private static String ctxState(Object ctx) {
        String s = str(inv0(ctx, "getStateName"));
        return s.length() > 0 ? s : "STARTED";
    }

    private static Class loadCtxCls(Object ctx, String name) {
        if (name == null || name.length() == 0) return null;
        Object loader = inv0(ctx, "getLoader");
        ClassLoader cl = loader != null ? (ClassLoader) inv0(loader, "getClassLoader") : null;
        if (cl == null) {
            Object sc = inv0(ctx, "getServletContext");
            if (sc != null) cl = (ClassLoader) inv0(sc, "getClassLoader");
        }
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
            for (int i = 0; i < ifs.length; i++) {
                if (seen.add(ifs[i].getName())) out.add(ifs[i].getName());
            }
            cur = cur.getSuperclass();
        }
        return out;
    }

    private static Set captureActive() {
        Set s = new HashSet();
        String selfName = GlassFishContainerPlugin.class.getName();
        ClassLoader pl = GlassFishContainerPlugin.class.getClassLoader();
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
        return (c1 != null && c1.length() > 0 && active.contains(c1))
                || (c2 != null && c2.length() > 0 && active.contains(c2));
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

    private static void collectStrArr(Object arr, Map map, String k) {
        List list = toObjList(arr);
        for (int i = 0; i < list.size(); i++) addMapList(map, k, str(list.get(i)));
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
            for (int i = 0; i < ifs.length; i++) if (hasInterface(ifs[i], iface)) return true;
            cur = cur.getSuperclass();
        }
        return false;
    }

    private static Object inv0(Object target, String name) {
        if (target == null) return null;
        Class cur = target.getClass();
        while (cur != null) {
            Method[] ms = cur.getDeclaredMethods();
            for (int i = 0; i < ms.length; i++) {
                if (name.equals(ms[i].getName()) && ms[i].getParameterTypes().length == 0) {
                    try { ms[i].setAccessible(true); return ms[i].invoke(target, new Object[0]); } catch (Throwable ignored) {}
                }
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Object inv1(Object target, String name, Class pType, Object arg) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(name, new Class[]{pType});
            m.setAccessible(true);
            return m.invoke(target, new Object[]{arg});
        } catch (Throwable ignored) { return null; }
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
        if (t.charAt(0) != '/' && !t.startsWith("host:")) t = "/" + t;
        while (t.length() > 1 && t.endsWith("/")) t = t.substring(0, t.length() - 1);
        return t;
    }

    private static String normFilterCtx(String p) { return (p == null || p.trim().length() == 0) ? "" : normCtx(p); }
    private static String simpleName(String s) { int d = s.lastIndexOf('.'); return d >= 0 ? s.substring(d + 1) : s; }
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
