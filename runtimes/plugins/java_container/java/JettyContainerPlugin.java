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

public final class JettyContainerPlugin {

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
            List servers = new ArrayList();
            List contexts = discoverJetty(servers);
            if (contexts.isEmpty() && servers.isEmpty()) {
                putErr(out, "container_not_detected", "No active Jetty 6-12 contexts or servers detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                String filterCtx = normFilterCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", ""))));
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(servers, contexts, filterCtx, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, servers, contexts, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverJetty(List servers) {
        List contexts = new ArrayList();
        Set seenCtx = new HashSet();
        Set seenSrv = new HashSet();
        ClassLoader cl = Thread.currentThread().getContextClassLoader();

        String[] ctxClasses = new String[]{
            "org.eclipse.jetty.server.handler.ContextHandler",
            "org.eclipse.jetty.ee8.nested.ContextHandler",
            "org.eclipse.jetty.ee9.nested.ContextHandler",
            "org.eclipse.jetty.ee10.servlet.ServletContextHandler",
            "org.eclipse.jetty.ee11.servlet.ServletContextHandler",
            "org.mortbay.jetty.handler.ContextHandler"
        };
        for (int i = 0; i < ctxClasses.length; i++) {
            try {
                Class c = loadCls(ctxClasses[i], cl);
                if (c == null) continue;
                Object sc = c.getMethod("getCurrentContext", new Class[0]).invoke(null, new Object[0]);
                if (sc != null) {
                    Object ch = inv0(sc, "getContextHandler");
                    if (ch == null) ch = fld(sc, "this$0");
                    if (ch != null) harvestFromHandler(ch, servers, seenSrv, contexts, seenCtx);
                }
            } catch (Throwable ignored) {}
        }

        String[] connClasses = new String[]{
            "org.eclipse.jetty.server.HttpConnection",
            "org.eclipse.jetty.server.internal.HttpConnection",
            "org.mortbay.jetty.HttpConnection"
        };
        for (int i = 0; i < connClasses.length; i++) {
            try {
                Class hc = loadCls(connClasses[i], cl);
                if (hc == null) continue;
                Object conn = hc.getMethod("getCurrentConnection", new Class[0]).invoke(null, new Object[0]);
                harvestConnection(conn, servers, seenSrv, contexts, seenCtx);
            } catch (Throwable ignored) {}
        }

        harvestLoader(cl, servers, seenSrv, contexts, seenCtx);
        harvestLoader(JettyContainerPlugin.class.getClassLoader(), servers, seenSrv, contexts, seenCtx);

        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { harvestLoader(t.getContextClassLoader(), servers, seenSrv, contexts, seenCtx); } catch (Throwable ignored) {}
            scanThreadLocals(t, "threadLocals", servers, seenSrv, contexts, seenCtx);
            scanThreadLocals(t, "inheritableThreadLocals", servers, seenSrv, contexts, seenCtx);
        }
        return contexts;
    }

    private static void harvestLoader(ClassLoader start, List servers, Set seenSrv, List contexts, Set seenCtx) {
        if (start == null) return;
        List q = new ArrayList();
        Set v = new HashSet();
        q.add(start);
        for (int idx = 0; idx < q.size(); idx++) {
            ClassLoader cl = (ClassLoader) q.get(idx);
            if (cl == null || !v.add(cl)) continue;
            Object ctx = inv0(cl, "getContext");
            if (ctx == null) ctx = fld(cl, "_context");
            if (isJettyCtx(ctx)) {
                harvestFromHandler(ctx, servers, seenSrv, contexts, seenCtx);
                return;
            }
            ClassLoader p = cl.getParent();
            if (p != null && !v.contains(p)) q.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !v.contains(d)) q.add(d);
        }
    }

    private static void scanThreadLocals(Thread t, String fieldName, List servers, Set seenSrv, List contexts, Set seenCtx) {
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
            if (isJettyCtx(val)) {
                harvestFromHandler(val, servers, seenSrv, contexts, seenCtx);
            } else if (cn.indexOf("jetty") >= 0) {
                if (cn.endsWith("Context")) {
                    Object ch = inv0(val, "getContextHandler");
                    if (ch == null) ch = fld(val, "this$0");
                    if (isJettyCtx(ch)) harvestFromHandler(ch, servers, seenSrv, contexts, seenCtx);
                } else {
                    harvestConnection(val, servers, seenSrv, contexts, seenCtx);
                }
            }
        }
    }

    private static void harvestConnection(Object conn, List servers, Set seenSrv, List contexts, Set seenCtx) {
        if (conn == null) return;
        Object connector = inv0(conn, "getConnector");
        if (connector == null) connector = fld(conn, "_connector");
        if (connector == null) {
            Object ch = inv0(conn, "getHttpChannel");
            if (ch == null) ch = fld(conn, "_channel");
            if (ch != null) connector = inv0(ch, "getConnector");
        }
        Object srv = connector != null ? inv0(connector, "getServer") : inv0(conn, "getServer");
        if (srv != null) harvestServer(srv, servers, seenSrv, contexts, seenCtx);
    }

    private static void harvestFromHandler(Object h, List servers, Set seenSrv, List contexts, Set seenCtx) {
        if (isJettyCtx(h)) addUnique(h, contexts, seenCtx);
        Object srv = inv0(h, "getServer");
        if (srv == null) srv = fld(h, "_server");
        if (srv != null) harvestServer(srv, servers, seenSrv, contexts, seenCtx);
    }

    private static void harvestServer(Object srv, List servers, Set seenSrv, List contexts, Set seenCtx) {
        if (srv == null) return;
        addUnique(srv, servers, seenSrv);
        walkHandlers(srv, contexts, seenCtx, new HashSet());
    }

    private static void walkHandlers(Object node, List out, Set seen, Set visited) {
        if (node == null || !visited.add(new Integer(System.identityHashCode(node)))) return;
        if (isJettyCtx(node)) addUnique(node, out, seen);
        String[] methods = new String[]{"getHandlers", "getChildHandlers"};
        for (int m = 0; m < methods.length; m++) {
            List list = toObjList(inv0(node, methods[m]));
            for (int i = 0; i < list.size(); i++) walkHandlers(list.get(i), out, seen, visited);
        }
        walkHandlers(inv0(node, "getHandler"), out, seen, visited);
        walkHandlers(fld(node, "_handler"), out, seen, visited);
        List fList = toObjList(fld(node, "_handlers"));
        for (int i = 0; i < fList.size(); i++) walkHandlers(fList.get(i), out, seen, visited);
    }

    private static boolean isJettyCtx(Object o) {
        if (o == null) return false;
        Class cur = o.getClass();
        while (cur != null) {
            String n = cur.getName();
            if ("org.eclipse.jetty.server.handler.ContextHandler".equals(n)
                    || "org.mortbay.jetty.handler.ContextHandler".equals(n)
                    || (n.startsWith("org.eclipse.jetty.ee") && (n.endsWith(".ContextHandler") || n.endsWith(".ServletContextHandler") || n.endsWith(".WebAppContext")))) {
                return true;
            }
            cur = cur.getSuperclass();
        }
        return false;
    }

    private static void handleRemove(Map args, Map out, List servers, List contexts, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String ctxPath = normCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", "/"))));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String filterCtx = normFilterCtx(getArg(args, "fc", getArg(args, "fctx", getArg(args, "filter_context_path", ""))));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        String[] err = new String[2];
        boolean ok = false;
        if ("customizer".equals(type)) {
            ok = removeCustomizer(servers, name, clsName, force, active, err);
        } else {
            Object target = null;
            for (int i = 0; i < contexts.size(); i++) {
                if (ctxPath.equals(ctxPath(contexts.get(i)))) { target = contexts.get(i); break; }
            }
            if (target == null) { putErr(out, "context_not_found", "Context not found: " + ctxPath); return; }
            if ("filter".equals(type)) ok = removeFilter(target, name, clsName, false, force, active, err);
            else if ("servlet".equals(type)) ok = removeServlet(target, name, clsName, force, active, err);
            else if ("listener".equals(type)) ok = removeListener(target, name, clsName, force, active, err);
            else if ("websocket".equals(type)) {
                ok = removeJsrWs(target, name, clsName, force, active, err);
                if (!ok && err[0] == null) ok = removeFilter(target, name, clsName, true, force, active, err);
            } else {
                putErr(out, "invalid_type", "Unsupported Jetty component type: " + type);
                return;
            }
        }
        if (!ok) {
            putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : ("Target " + type + " not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(servers, contexts, filterCtx, true, true, active)));
    }

    private static String buildSnapshot(List servers, List contexts, String filterCtx, boolean includeRemoved, boolean removed, Set active) {
        String serverInfo = detectServerInfo(servers, contexts);
        StringBuilder ctxJson = new StringBuilder(256);
        StringBuilder compJson = new StringBuilder(4096);
        int ctxCount = 0;
        int[] compCount = new int[]{0};

        if (filterCtx.length() == 0) {
            appendCustomizers(compJson, compCount, servers, active);
        }

        for (int i = 0; i < contexts.size(); i++) {
            Object ctx = contexts.get(i);
            String path = ctxPath(ctx);
            if (filterCtx.length() > 0 && !filterCtx.equals(path)) continue;
            if (ctxCount++ > 0) ctxJson.append(',');
            String docBase = str(inv0(ctx, "getResourceBase"));
            if (docBase.length() == 0) docBase = str(inv0(ctx, "getWar"));
            ctxJson.append("{\"path\":").append(js(path))
                    .append(",\"doc_base\":").append(js(docBase))
                    .append(",\"state\":").append(js(ctxState(ctx)))
                    .append(",\"display_name\":").append(js(str(inv0(ctx, "getDisplayName"))))
                    ;
            appendCtxMeta(ctxJson, ctx);
            ctxJson.append('}');

            Object sh = resolveServletHandler(ctx);
            if (sh != null) {
                appendServlets(compJson, compCount, ctx, sh, path, active);
                appendFilters(compJson, compCount, ctx, sh, path, active);
            }
            appendListeners(compJson, compCount, ctx, path, active);
            appendJsrWebSockets(compJson, compCount, ctx, path, active);
        }

        if (ctxCount == 0 && !servers.isEmpty() && filterCtx.length() == 0) {
            ctxJson.append("{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":\"Jetty Server\"}");
        }

        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"jetty\",\"server_info\":").append(js(serverInfo));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendCustomizers(StringBuilder sb, int[] cnt, List servers, Set active) {
        Set seenLists = new HashSet();
        int order = 0;
        for (int s = 0; s < servers.size(); s++) {
            List conns = toObjList(inv0(servers.get(s), "getConnectors"));
            for (int c = 0; c < conns.size(); c++) {
                Object conn = conns.get(c);
                if (conn == null) continue;
                String connLabel = str(inv0(conn, "getName"));
                if (connLabel.length() == 0) connLabel = simpleName(conn.getClass().getName());
                List cfgs = collectHttpConfigs(conn);
                for (int h = 0; h < cfgs.size(); h++) {
                    Object custObj = inv0(cfgs.get(h), "getCustomizers");
                    if (!(custObj instanceof List) || !seenLists.add(new Integer(System.identityHashCode(custObj)))) continue;
                    List custs = (List) custObj;
                    for (int k = 0; k < custs.size(); k++) {
                        Object cust = custs.get(k);
                        if (cust == null) continue;
                        Class cc = cust.getClass();
                        String cn = cc.getName();
                        appendComp(sb, cnt, "customizer", "/", "connector", connLabel + "#" + k,
                                cn, cn, order++, null, null, null, null, -1,
                                false, true, false, "", cc, active);
                    }
                }
            }
        }
    }

    private static List collectHttpConfigs(Object conn) {
        List out = new ArrayList();
        Object direct = inv0(conn, "getHttpConfiguration");
        if (direct == null) direct = fld(conn, "_httpConfiguration");
        if (direct != null) out.add(direct);
        List factories = toObjList(inv0(conn, "getConnectionFactories"));
        for (int i = 0; i < factories.size(); i++) {
            Object f = factories.get(i);
            Object hc = f != null ? inv0(f, "getHttpConfiguration") : null;
            if (hc == null && f != null) hc = fld(f, "_config");
            if (hc != null && !out.contains(hc)) out.add(hc);
        }
        return out;
    }

    private static void appendServlets(StringBuilder sb, int[] cnt, Object ctx, Object sh, String path, Set active) {
        Map mapByServlet = new HashMap();
        List mappings = toObjList(inv0(sh, "getServletMappings"));
        for (int i = 0; i < mappings.size(); i++) {
            Object sm = mappings.get(i);
            String sn = str(inv0(sm, "getServletName"));
            if (sn.length() == 0) continue;
            collectStrArr(inv0(sm, "getPathSpecs"), mapByServlet, sn);
            String single = str(inv0(sm, "getPathSpec"));
            if (single.length() > 0) addMapList(mapByServlet, sn, single);
        }
        List holders = toObjList(inv0(sh, "getServlets"));
        for (int i = 0; i < holders.size(); i++) {
            Object h = holders.get(i);
            if (h == null) continue;
            String name = str(inv0(h, "getName"));
            String clsName = str(inv0(h, "getClassName"));
            Object inst = inv0(h, "getServletInstance");
            if (inst == null) inst = fld(h, "_servlet");
            Class held = (Class) inv0(h, "getHeldClass");
            if (held == null) held = (Class) fld(h, "_class");
            Class tc = inst != null ? inst.getClass() : (held != null ? held : loadCtxCls(ctx, clsName));
            if (clsName.length() == 0 && tc != null) clsName = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = inv0(h, "getInitParameters");
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            appendComp(sb, cnt, "servlet", path, "context", name, clsName, ic, i,
                    (List) mapByServlet.get(name), null, null, params,
                    intVal(inv0(h, "getInitOrder"), -1), boolVal(inv0(h, "isAsyncSupported")),
                    true, false, "", tc, active);
        }
    }

    private static void appendFilters(StringBuilder sb, int[] cnt, Object ctx, Object sh, String path, Set active) {
        Map holdersByName = new LinkedHashMap();
        List holders = toObjList(inv0(sh, "getFilters"));
        for (int i = 0; i < holders.size(); i++) {
            Object h = holders.get(i);
            String fn = str(inv0(h, "getName"));
            if (fn.length() > 0) holdersByName.put(fn, h);
        }
        Map urlsByName = new HashMap();
        Map svlsByName = new HashMap();
        Map dispByName = new HashMap();
        List ordered = new ArrayList();
        List mappings = toObjList(inv0(sh, "getFilterMappings"));
        for (int i = 0; i < mappings.size(); i++) {
            Object fm = mappings.get(i);
            String fn = str(inv0(fm, "getFilterName"));
            if (fn.length() == 0) continue;
            if (!ordered.contains(fn)) ordered.add(fn);
            collectStrArr(inv0(fm, "getPathSpecs"), urlsByName, fn);
            String single = str(inv0(fm, "getPathSpec"));
            if (single.length() > 0) addMapList(urlsByName, fn, single);
            collectStrArr(inv0(fm, "getServletNames"), svlsByName, fn);
            String singleSvl = str(inv0(fm, "getServletName"));
            if (singleSvl.length() > 0) addMapList(svlsByName, fn, singleSvl);
            decodeDispatches(fm, dispByName, fn);
        }
        for (Iterator it = holdersByName.keySet().iterator(); it.hasNext();) {
            Object k = it.next();
            if (!ordered.contains(k)) ordered.add(k);
        }

        for (int i = 0; i < ordered.size(); i++) {
            String fn = (String) ordered.get(i);
            Object h = holdersByName.get(fn);
            String clsName = h != null ? str(inv0(h, "getClassName")) : "";
            Object inst = h != null ? inv0(h, "getFilter") : null;
            if (inst == null && h != null) inst = fld(h, "_filter");
            Class held = h != null ? (Class) inv0(h, "getHeldClass") : null;
            if (held == null && h != null) held = (Class) fld(h, "_class");
            Class tc = inst != null ? inst.getClass() : (held != null ? held : loadCtxCls(ctx, clsName));
            if (clsName.length() == 0 && tc != null) clsName = tc.getName();
            String ic = inst != null ? inst.getClass().getName() : "";
            Object pm = h != null ? inv0(h, "getInitParameters") : null;
            Map params = (pm instanceof Map) ? copyStrMap((Map) pm) : null;
            String compType = isRawWs(tc) ? "websocket" : "filter";
            appendComp(sb, cnt, compType, path, "context", fn, clsName, ic, i,
                    (List) urlsByName.get(fn), (List) svlsByName.get(fn), (List) dispByName.get(fn),
                    params, -1, h != null && boolVal(inv0(h, "isAsyncSupported")),
                    holdersByName.containsKey(fn), false, "", tc, active);
        }
    }

    private static void decodeDispatches(Object fm, Map out, String fn) {
        Object d = fld(fm, "_dispatches");
        if (!(d instanceof Number)) return;
        int m = ((Number) d).intValue();
        if (m == 0 || (m & 1) != 0) addMapList(out, fn, "REQUEST");
        if ((m & 2) != 0) addMapList(out, fn, "FORWARD");
        if ((m & 4) != 0) addMapList(out, fn, "INCLUDE");
        if ((m & 8) != 0) addMapList(out, fn, "ERROR");
        if ((m & 16) != 0) addMapList(out, fn, "ASYNC");
    }

    private static void appendListeners(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        List list = toObjList(inv0(ctx, "getEventListeners"));
        int idx = 0;
        for (int i = 0; i < list.size(); i++) {
            Object l = list.get(i);
            if (l == null) continue;
            Class lc = l.getClass();
            String cn = lc.getName();
            appendComp(sb, cnt, "listener", path, "context", cn + "#" + idx, cn, cn, idx++,
                    null, null, null, null, -1, false, true, false, "event", lc, active);
        }
    }

    private static void appendJsrWebSockets(StringBuilder sb, int[] cnt, Object ctx, String path, Set active) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) return;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return;
        Object mappings = fld(wsCont, "webSocketMappings");
        Object mapObj = mappings != null ? fld(mappings, "mappings") : fld(wsCont, "mappings");
        if (!(mapObj instanceof Map)) return;
        int idx = 0;
        for (Iterator it = ((Map) mapObj).entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String pat = str(inv0(e.getKey(), "getDeclaration"));
            if (pat.length() == 0) pat = String.valueOf(e.getKey());
            Object val = e.getValue();
            if (val == null) continue;
            Object epCfg = fld(val, "config");
            Class epCls = epCfg != null ? (Class) inv0(epCfg, "getEndpointClass") : null;
            Class tc = epCls != null ? epCls : val.getClass();
            String cn = tc.getName();
            List urls = new ArrayList(1);
            urls.add(pat);
            appendComp(sb, cnt, "websocket", path, "context", pat, cn, cn, idx++,
                    urls, null, null, null, -1, true, true, false, "", tc, active);
        }
    }

    private static boolean removeCustomizer(List servers, String name, String clsName, boolean force, Set active, String[] err) {
        for (int s = 0; s < servers.size(); s++) {
            List conns = toObjList(inv0(servers.get(s), "getConnectors"));
            for (int c = 0; c < conns.size(); c++) {
                Object conn = conns.get(c);
                if (conn == null) continue;
                String connLabel = str(inv0(conn, "getName"));
                if (connLabel.length() == 0) connLabel = simpleName(conn.getClass().getName());
                List cfgs = collectHttpConfigs(conn);
                for (int h = 0; h < cfgs.size(); h++) {
                    Object custObj = inv0(cfgs.get(h), "getCustomizers");
                    if (!(custObj instanceof List)) continue;
                    List custs = (List) custObj;
                    for (int k = 0; k < custs.size(); k++) {
                        Object cust = custs.get(k);
                        if (cust == null) continue;
                        String cn = cust.getClass().getName();
                        String compName = connLabel + "#" + k;
                        if (!matches(name, clsName, compName, cn, cn)) continue;
                        if (!force && isActive(cn, cn, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active Jetty Customizer without force=true: " + cn;
                            return false;
                        }
                        custs.remove(k);
                        return true;
                    }
                }
            }
        }
        return false;
    }

    private static boolean removeFilter(Object ctx, String name, String clsName, boolean rawWsOnly, boolean force, Set active, String[] err) {
        Object sh = resolveServletHandler(ctx);
        if (sh == null) return false;
        List holders = toObjList(inv0(sh, "getFilters"));
        Object targetHolder = null;
        String targetName = null;
        String targetCls = "";
        String targetInstCls = "";
        List keptHolders = new ArrayList();

        for (int i = 0; i < holders.size(); i++) {
            Object h = holders.get(i);
            String fn = str(inv0(h, "getName"));
            String fc = str(inv0(h, "getClassName"));
            Object inst = inv0(h, "getFilter");
            if (inst == null) inst = fld(h, "_filter");
            Class held = (Class) inv0(h, "getHeldClass");
            if (held == null) held = (Class) fld(h, "_class");
            Class tc = inst != null ? inst.getClass() : (held != null ? held : loadCtxCls(ctx, fc));
            String ic = inst != null ? inst.getClass().getName() : (tc != null ? tc.getName() : "");
            if (targetHolder == null && (!rawWsOnly || isRawWs(tc)) && matches(name, clsName, fn, fc, ic)) {
                targetHolder = h;
                targetName = fn;
                targetCls = fc;
                targetInstCls = ic;
                continue;
            }
            keptHolders.add(h);
        }
        if (targetHolder == null) return false;
        if (!force && isActive(targetCls, targetInstCls, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Jetty filter without force=true: " + targetName;
            return false;
        }
        List mappings = toObjList(inv0(sh, "getFilterMappings"));
        List keptMaps = new ArrayList();
        for (int i = 0; i < mappings.size(); i++) {
            Object fm = mappings.get(i);
            if (!targetName.equals(str(inv0(fm, "getFilterName")))) keptMaps.add(fm);
        }
        applyArrayOrList(sh, "getFilters", "setFilters", "_filters", keptHolders);
        applyArrayOrList(sh, "getFilterMappings", "setFilterMappings", "_filterMappings", keptMaps);
        Object nm = fld(sh, "_filterNameMap");
        if (nm instanceof Map) ((Map) nm).remove(targetName);
        clearJettyChainsCache(sh);
        inv0(targetHolder, "stop");
        return true;
    }

    private static void clearJettyChainsCache(Object sh) {
        inv0(sh, "invalidateChainsCache");
        Object cc = fld(sh, "_chainCache");
        if (cc != null && cc.getClass().isArray()) {
            int n = Array.getLength(cc);
            for (int i = 0; i < n; i++) {
                Object m = Array.get(cc, i);
                if (m instanceof Map) ((Map) m).clear();
            }
        }
    }

    private static boolean removeServlet(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object sh = resolveServletHandler(ctx);
        if (sh == null) return false;
        List holders = toObjList(inv0(sh, "getServlets"));
        Object targetHolder = null;
        String targetName = null;
        String targetCls = "";
        String targetInstCls = "";
        List keptHolders = new ArrayList();

        for (int i = 0; i < holders.size(); i++) {
            Object h = holders.get(i);
            String sn = str(inv0(h, "getName"));
            String sc = str(inv0(h, "getClassName"));
            Object inst = inv0(h, "getServletInstance");
            if (inst == null) inst = fld(h, "_servlet");
            String ic = inst != null ? inst.getClass().getName() : "";
            if (targetHolder == null && matches(name, clsName, sn, sc, ic)) {
                targetHolder = h;
                targetName = sn;
                targetCls = sc;
                targetInstCls = ic;
                continue;
            }
            keptHolders.add(h);
        }
        if (targetHolder == null) return false;
        if (!force && isActive(targetCls, targetInstCls, active)) {
            err[0] = "cannot_remove_active_endpoint";
            err[1] = "Refusing to remove active Jetty servlet without force=true: " + targetName;
            return false;
        }
        List mappings = toObjList(inv0(sh, "getServletMappings"));
        List keptMaps = new ArrayList();
        for (int i = 0; i < mappings.size(); i++) {
            Object sm = mappings.get(i);
            if (!targetName.equals(str(inv0(sm, "getServletName")))) keptMaps.add(sm);
        }
        applyArrayOrList(sh, "getServlets", "setServlets", "_servlets", keptHolders);
        applyArrayOrList(sh, "getServletMappings", "setServletMappings", "_servletMappings", keptMaps);
        Object nm = fld(sh, "_servletNameMap");
        if (nm instanceof Map) ((Map) nm).remove(targetName);
        inv0(targetHolder, "stop");
        return true;
    }

    private static boolean removeListener(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        List cur = toObjList(inv0(ctx, "getEventListeners"));
        List kept = new ArrayList();
        Object target = null;
        for (int i = 0; i < cur.size(); i++) {
            Object l = cur.get(i);
            if (l == null) continue;
            String cn = l.getClass().getName();
            if (target == null && matches(name, clsName, cn + "#" + i, cn, cn)) {
                if (!force && isActive(cn, cn, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Jetty listener without force=true: " + cn;
                    return false;
                }
                target = l;
                continue;
            }
            kept.add(l);
        }
        if (target == null) return false;
        Class elCls = loadCls("java.util.EventListener", ctx.getClass().getClassLoader());
        if (elCls != null && inv1Ok(ctx, "removeEventListener", elCls, target)) return true;
        applyArrayOrList(ctx, "getEventListeners", "setEventListeners", "_eventListeners", kept);
        return true;
    }

    private static boolean removeJsrWs(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc == null) return false;
        Object wsCont = inv1(sc, "getAttribute", String.class, "jakarta.websocket.server.ServerContainer");
        if (wsCont == null) wsCont = inv1(sc, "getAttribute", String.class, "javax.websocket.server.ServerContainer");
        if (wsCont == null) return false;
        Object mappings = fld(wsCont, "webSocketMappings");
        Object mapObj = mappings != null ? fld(mappings, "mappings") : fld(wsCont, "mappings");
        if (!(mapObj instanceof Map)) return false;
        Map map = (Map) mapObj;
        List rm = new ArrayList();
        for (Iterator it = map.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String pat = str(inv0(e.getKey(), "getDeclaration"));
            if (pat.length() == 0) pat = String.valueOf(e.getKey());
            Object val = e.getValue();
            Object epCfg = val != null ? fld(val, "config") : null;
            Class epCls = epCfg != null ? (Class) inv0(epCfg, "getEndpointClass") : null;
            String cn = epCls != null ? epCls.getName() : (val != null ? val.getClass().getName() : "");
            if (matches(name, clsName, pat, cn, cn)) {
                if (!force && isActive(cn, cn, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active WebSocket endpoint without force=true: " + cn;
                    return false;
                }
                rm.add(e.getKey());
            }
        }
        for (int i = 0; i < rm.size(); i++) map.remove(rm.get(i));
        return !rm.isEmpty();
    }

    private static void applyArrayOrList(Object target, String getter, String setter, String listField, List items) {
        Object sample = inv0(target, getter);
        if (sample != null && sample.getClass().isArray()) {
            Class elem = sample.getClass().getComponentType();
            Object arr = Array.newInstance(elem, items.size());
            for (int i = 0; i < items.size(); i++) Array.set(arr, i, items.get(i));
            if (inv1Ok(target, setter, arr.getClass(), arr)) return;
        }
        Object lf = fld(target, listField);
        if (lf instanceof List) {
            List list = (List) lf;
            list.clear();
            list.addAll(items);
        }
    }

    private static Object resolveServletHandler(Object ctx) {
        Object sh = inv0(ctx, "getServletHandler");
        if (sh != null) return sh;
        sh = fld(ctx, "_servletHandler");
        if (sh != null) return sh;
        Object cur = inv0(ctx, "getHandler");
        Set v = new HashSet();
        while (cur != null && v.add(new Integer(System.identityHashCode(cur)))) {
            if (cur.getClass().getName().endsWith("ServletHandler")) return cur;
            cur = inv0(cur, "getHandler");
        }
        return null;
    }

    private static String detectServerInfo(List servers, List contexts) {
        Object srv = !servers.isEmpty() ? servers.get(0) : (!contexts.isEmpty() ? inv0(contexts.get(0), "getServer") : null);
        if (srv != null) {
            try {
                Object ver = srv.getClass().getMethod("getVersion", new Class[0]).invoke(null, new Object[0]);
                if (ver != null && String.valueOf(ver).length() > 0) return "Jetty/" + ver;
            } catch (Throwable ignored) {}
        }
        if (!contexts.isEmpty()) {
            Object sc = inv0(contexts.get(0), "getServletContext");
            String info = sc != null ? str(inv0(sc, "getServerInfo")) : "";
            if (info.length() > 0) return info;
        }
        return "Eclipse Jetty";
    }

    private static String ctxPath(Object ctx) { return normCtx(str(inv0(ctx, "getContextPath"))); }

    private static String ctxState(Object ctx) {
        String s = str(inv0(ctx, "getState"));
        if (s.length() > 0) return s;
        return boolVal(inv0(ctx, "isStarted")) ? "STARTED" : "STOPPED";
    }

    private static Class loadCtxCls(Object ctx, String name) {
        if (name == null || name.length() == 0) return null;
        ClassLoader cl = (ClassLoader) inv0(ctx, "getClassLoader");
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
        String selfName = JettyContainerPlugin.class.getName();
        ClassLoader pl = JettyContainerPlugin.class.getClassLoader();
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

    private static boolean inv1Ok(Object target, String name, Class pType, Object arg) {
        if (target == null) return false;
        try {
            Method m = target.getClass().getMethod(name, new Class[]{pType});
            m.setAccessible(true);
            m.invoke(target, new Object[]{arg});
            return true;
        } catch (Throwable ignored) { return false; }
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
