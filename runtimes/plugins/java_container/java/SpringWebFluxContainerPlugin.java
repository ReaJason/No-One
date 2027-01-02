import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Collections;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class SpringWebFluxContainerPlugin {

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
            List filteringHandlers = new ArrayList();
            List dispatcherHandlers = new ArrayList();
            List appContexts = new ArrayList();
            discoverWebFlux(filteringHandlers, dispatcherHandlers, appContexts);
            if (filteringHandlers.isEmpty() && dispatcherHandlers.isEmpty()) {
                putErr(out, "container_not_detected", "No active Spring WebFlux pipeline detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(filteringHandlers, dispatcherHandlers, appContexts, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, filteringHandlers, dispatcherHandlers, appContexts, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static void discoverWebFlux(List filteringHandlers, List dispatcherHandlers, List appContexts) {
        Set seenFilter = new HashSet();
        Set seenDisp = new HashSet();
        Set seenCtx = new HashSet();
        ClassLoader cl = Thread.currentThread().getContextClassLoader();

        try {
            Class sa = loadCls("org.springframework.boot.SpringApplication", cl);
            if (sa != null) {
                Object hook = staticFld(sa, "shutdownHook");
                if (hook != null) {
                    List ctxs = toObjList(fld(hook, "contexts"));
                    for (int i = 0; i < ctxs.size(); i++) harvestAppCtx(ctxs.get(i), filteringHandlers, seenFilter, dispatcherHandlers, seenDisp, appContexts, seenCtx);
                }
            }
        } catch (Throwable ignored) {}

        try {
            Class lbv = loadCls("org.springframework.context.support.LiveBeansView", cl);
            if (lbv != null) {
                Object inst = lbv.newInstance();
                List ctxs = toObjList(fld(inst, "applicationContexts"));
                for (int i = 0; i < ctxs.size(); i++) harvestAppCtx(ctxs.get(i), filteringHandlers, seenFilter, dispatcherHandlers, seenDisp, appContexts, seenCtx);
            }
        } catch (Throwable ignored) {}

        Thread[] threads = allThreads();
        Set visited = new HashSet();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            String cn = t.getClass().getName();
            String tn = t.getName();
            if (cn.indexOf("NettyWebServer") >= 0 || (tn != null && (tn.indexOf("NettyWebServer") >= 0 || tn.indexOf("container") >= 0))) {
                walkWebFluxGraph(t, filteringHandlers, seenFilter, dispatcherHandlers, seenDisp, appContexts, seenCtx, visited, 0);
            }
        }
    }

    private static void harvestAppCtx(Object ctx, List fh, Set seenF, List dh, Set seenD, List ctxs, Set seenC) {
        if (ctx == null || !seenC.add(new Integer(System.identityHashCode(ctx)))) return;
        ctxs.add(ctx);
        try {
            Object wh = inv1(ctx, "getBean", String.class, "webHandler");
            unwrapWebHandler(wh, fh, seenF, dh, seenD, ctxs, seenC);
        } catch (Throwable ignored) {}
        try {
            Object hh = inv1(ctx, "getBean", String.class, "httpHandler");
            unwrapWebHandler(hh, fh, seenF, dh, seenD, ctxs, seenC);
        } catch (Throwable ignored) {}
    }

    private static void unwrapWebHandler(Object h, List fh, Set seenF, List dh, Set seenD, List ctxs, Set seenC) {
        Set v = new HashSet();
        Object cur = h;
        while (cur != null && v.add(new Integer(System.identityHashCode(cur)))) {
            String cn = cur.getClass().getName();
            if ("org.springframework.web.server.handler.FilteringWebHandler".equals(cn)
                    || "org.springframework.cloud.gateway.handler.FilteringWebHandler".equals(cn)) {
                if (seenF.add(new Integer(System.identityHashCode(cur)))) fh.add(cur);
            } else if ("org.springframework.web.reactive.DispatcherHandler".equals(cn)) {
                if (seenD.add(new Integer(System.identityHashCode(cur)))) dh.add(cur);
                Object ac = fld(cur, "applicationContext");
                if (ac != null) harvestAppCtx(ac, fh, seenF, dh, seenD, ctxs, seenC);
            }
            Object next = inv0(cur, "getDelegate");
            if (next == null) next = fld(cur, "delegate");
            if (next == null) next = fld(cur, "httpHandler");
            if (next == null) next = fld(cur, "handler");
            cur = next;
        }
    }

    private static void walkWebFluxGraph(Object obj, List fh, Set seenF, List dh, Set seenD, List ctxs, Set seenC, Set visited, int depth) {
        if (obj == null || depth > 12 || !visited.add(new Integer(System.identityHashCode(obj)))) return;
        Class objClass = obj.getClass();
        if (objClass.isArray()) {
            int length = Array.getLength(obj);
            for (int i = 0; i < length; i++) {
                walkWebFluxGraph(Array.get(obj, i), fh, seenF, dh, seenD, ctxs, seenC, visited, depth + 1);
            }
            return;
        }
        if (obj instanceof Collection) {
            try {
                for (Iterator it = ((Collection) obj).iterator(); it.hasNext();) {
                    walkWebFluxGraph(it.next(), fh, seenF, dh, seenD, ctxs, seenC, visited, depth + 1);
                }
            } catch (Throwable ignored) {}
            return;
        }
        if (obj instanceof Map) {
            try {
                for (Iterator it = ((Map) obj).entrySet().iterator(); it.hasNext();) {
                    Map.Entry entry = (Map.Entry) it.next();
                    walkWebFluxGraph(entry.getKey(), fh, seenF, dh, seenD, ctxs, seenC, visited, depth + 1);
                    walkWebFluxGraph(entry.getValue(), fh, seenF, dh, seenD, ctxs, seenC, visited, depth + 1);
                }
            } catch (Throwable ignored) {}
            return;
        }
        String cn = objClass.getName();
        if ("org.springframework.web.server.handler.FilteringWebHandler".equals(cn)
                || "org.springframework.cloud.gateway.handler.FilteringWebHandler".equals(cn)
                || "org.springframework.web.reactive.DispatcherHandler".equals(cn)
                || cn.endsWith("HttpWebHandlerAdapter")) {
            unwrapWebHandler(obj, fh, seenF, dh, seenD, ctxs, seenC);
            return;
        }
        if (!cn.startsWith("org.springframework.") && !cn.startsWith("reactor.netty.") && !(obj instanceof Thread)) return;
        Class cur = objClass;
        while (cur != null && cur != Object.class) {
            Field[] fs = cur.getDeclaredFields();
            for (int i = 0; i < fs.length; i++) {
                if ((fs[i].getModifiers() & 8) != 0 || fs[i].getType().isPrimitive()) continue;
                walkWebFluxGraph(readField(fs[i], obj), fh, seenF, dh, seenD, ctxs, seenC, visited, depth + 1);
            }
            cur = cur.getSuperclass();
        }
    }

    private static void handleRemove(Map args, Map out, List fh, List dh, List ctxs, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        String[] err = new String[2];
        boolean ok;
        if ("webflux_filter".equals(type)) ok = removeWebFilter(fh, name, clsName, force, active, err);
        else if ("scg_global_filter".equals(type)) ok = removeScgGlobalFilter(fh, name, clsName, force, active, err);
        else if ("webflux_handler_method".equals(type)) ok = removeHandlerMethod(dh, ctxs, name, clsName, force, active, err);
        else if ("webflux_handler_function".equals(type)) ok = removeHandlerFunction(dh, name, clsName, force, active, err);
        else {
            putErr(out, "invalid_type", "Unsupported Spring WebFlux component type: " + type);
            return;
        }
        if (!ok) {
            putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : ("Target " + type + " not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(fh, dh, ctxs, true, true, active)));
    }

    private static String buildSnapshot(List fh, List dh, List ctxs, boolean includeRemoved, boolean removed, Set active) {
        String info = detectServerInfo(ctxs);
        String dispName = !ctxs.isEmpty() ? str(inv0(ctxs.get(0), "getDisplayName")) : "Spring WebFlux";
        StringBuilder compJson = new StringBuilder(4096);
        int[] compCount = new int[]{0};

        for (int i = 0; i < fh.size(); i++) {
            appendWebFilters(compJson, compCount, fh.get(i), active);
        }
        Object appCtx = !ctxs.isEmpty() ? ctxs.get(0) : null;
        for (int i = 0; i < dh.size(); i++) {
            List mappings = toObjList(inv0(dh.get(i), "getHandlerMappings"));
            if (mappings.isEmpty()) mappings = toObjList(fld(dh.get(i), "handlerMappings"));
            for (int m = 0; m < mappings.size(); m++) {
                Object hm = mappings.get(m);
                if (hm == null) continue;
                String cn = hm.getClass().getName();
                if (cn.endsWith("RequestMappingHandlerMapping") || inv0(hm, "getHandlerMethods") instanceof Map) {
                    appendHandlerMethods(compJson, compCount, appCtx, hm, active);
                } else if (cn.endsWith("RouterFunctionMapping") || inv0(hm, "getRouterFunction") != null) {
                    appendHandlerFunctions(compJson, compCount, hm, active);
                }
            }
        }

        StringBuilder sb = new StringBuilder(compJson.length() + 256);
        sb.append("{\"container_type\":\"spring_webflux\",\"server_info\":").append(js(info));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":").append(js(dispName)).append("}]");
        sb.append(",\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendWebFilters(StringBuilder sb, int[] cnt, Object filteringWh, Set active) {
        if ("org.springframework.cloud.gateway.handler.FilteringWebHandler".equals(filteringWh.getClass().getName())) {
            List gfs = toObjList(fld(filteringWh, "globalFilters"));
            for (int i = 0; i < gfs.size(); i++) {
                Object gf = gfs.get(i);
                if (gf == null) continue;
                Class wc = gf.getClass();
                String cn = wc.getName();
                String ic = cn;
                if (java.lang.reflect.Proxy.isProxyClass(wc)) {
                    Object ih = java.lang.reflect.Proxy.getInvocationHandler(gf);
                    Object sh = fld(ih, "shell");
                    if (sh != null) {
                        wc = sh.getClass();
                        cn = wc.getName();
                        ic = ih.getClass().getName();
                    }
                } else {
                    Object del = fld(gf, "delegate");
                    if (del != null) {
                        wc = del.getClass();
                        cn = wc.getName();
                        if (java.lang.reflect.Proxy.isProxyClass(wc)) {
                            Object ih = java.lang.reflect.Proxy.getInvocationHandler(del);
                            Object sh = fld(ih, "shell");
                            if (sh != null) {
                                wc = sh.getClass();
                                cn = wc.getName();
                                ic = ih.getClass().getName();
                            }
                        }
                    }
                }
                appendComp(sb, cnt, "scg_global_filter", "/", "pipeline", simpleName(cn) + "#" + i,
                        cn, ic, i, null, null, true, wc, active);
            }
            return;
        }
        List filters = extractWebFilterList(filteringWh);
        for (int i = 0; i < filters.size(); i++) {
            Object wf = filters.get(i);
            if (wf == null) continue;
            Class wc = wf.getClass();
            String cn = wc.getName();
            appendComp(sb, cnt, "webflux_filter", "/", "pipeline", simpleName(cn) + "#" + i,
                    cn, cn, i, null, null, true, wc, active);
        }
    }

    private static List extractWebFilterList(Object filteringWh) {
        Object chain = fld(filteringWh, "chain");
        if (chain != null) {
            List f = toObjList(inv0(chain, "getFilters"));
            if (!f.isEmpty()) return f;
            f = toObjList(fld(chain, "allFilters"));
            if (!f.isEmpty()) return f;
        }
        return toObjList(fld(filteringWh, "filters"));
    }

    private static void appendHandlerMethods(StringBuilder sb, int[] cnt, Object ctx, Object hm, Set active) {
        Object mapObj = inv0(hm, "getHandlerMethods");
        if (!(mapObj instanceof Map)) return;
        int idx = 0;
        for (Iterator it = ((Map) mapObj).entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            Object info = e.getKey();
            Object handlerMethod = e.getValue();
            if (info == null || handlerMethod == null) continue;
            Class beanType = (Class) inv0(handlerMethod, "getBeanType");
            Object bean = inv0(handlerMethod, "getBean");
            if (bean instanceof String && ctx != null) {
                Object resolved = inv1(ctx, "getBean", String.class, bean);
                if (resolved != null) bean = resolved;
            }
            Class tc = (bean != null && !(bean instanceof String)) ? bean.getClass() : beanType;
            String cn = beanType != null ? beanType.getName() : (tc != null ? tc.getName() : "");
            String ic = (bean != null && !(bean instanceof String)) ? bean.getClass().getName() : cn;
            Method m = (Method) inv0(handlerMethod, "getMethod");
            String mName = m != null ? m.getName() : String.valueOf(idx);

            List urls = new ArrayList();
            Object pc = inv0(info, "getPatternsCondition");
            List pats = pc != null ? toObjList(inv0(pc, "getPatterns")) : new ArrayList();
            for (int i = 0; i < pats.size(); i++) {
                String pat = str(inv0(pats.get(i), "getPatternString"));
                if (pat.length() == 0) pat = str(pats.get(i));
                if (pat.length() > 0 && !urls.contains(pat)) urls.add(pat);
            }
            List methods = new ArrayList();
            Object mc = inv0(info, "getMethodsCondition");
            List ms = mc != null ? toObjList(inv0(mc, "getMethods")) : new ArrayList();
            for (int i = 0; i < ms.size(); i++) methods.add(str(ms.get(i)));

            appendComp(sb, cnt, "webflux_handler_method", "/", "application", simpleName(cn) + "#" + mName,
                    cn, ic, idx++, urls, methods, true, tc, active);
        }
    }

    private static void appendHandlerFunctions(StringBuilder sb, int[] cnt, Object routerMapping, Set active) {
        Object rf = inv0(routerMapping, "getRouterFunction");
        if (rf == null) rf = fld(routerMapping, "routerFunction");
        if (rf == null) return;
        int[] order = new int[]{0};
        walkRouterFunction(sb, cnt, rf, "", order, active);
    }

    private static void walkRouterFunction(StringBuilder sb, int[] cnt, Object rf, String prefix, int[] order, Set active) {
        if (rf == null) return;
        Object first = fld(rf, "first");
        Object second = fld(rf, "second");
        if (first != null && second != null) {
            walkRouterFunction(sb, cnt, first, prefix, order, active);
            walkRouterFunction(sb, cnt, second, prefix, order, active);
            return;
        }
        Object nested = fld(rf, "routerFunction");
        Object pred = fld(rf, "predicate");
        if (nested != null && nested != rf) {
            String p = combinePred(prefix, str(pred));
            walkRouterFunction(sb, cnt, nested, p, order, active);
            return;
        }
        Object hf = fld(rf, "handlerFunction");
        Object target = hf != null ? hf : rf;
        Class tc = target.getClass();
        String cn = tc.getName();
        String fullPred = combinePred(prefix, str(pred));
        List urls = new ArrayList();
        List methods = new ArrayList();
        parsePredicate(fullPred, urls, methods);
        String label = !urls.isEmpty() ? (String) urls.get(0) : (simpleName(cn) + "#" + order[0]);
        if (!methods.isEmpty() && !urls.isEmpty()) label = methods.get(0) + " " + urls.get(0);
        int idx = order[0]++;
        appendComp(sb, cnt, "webflux_handler_function", "/", "application", label,
                cn, cn, idx, urls, methods, true, tc, active);
    }

    private static String combinePred(String prefix, String cur) {
        if (prefix == null || prefix.length() == 0) return cur != null ? cur : "";
        if (cur == null || cur.length() == 0) return prefix;
        return prefix + " && " + cur;
    }

    private static void parsePredicate(String pred, List urls, List methods) {
        if (pred == null || pred.length() == 0) return;
        String cleaned = pred.replace('(', ' ').replace(')', ' ').replace('&', ' ').replace('|', ' ');
        int len = cleaned.length();
        int i = 0;
        while (i < len) {
            while (i < len && cleaned.charAt(i) <= ' ') i++;
            int start = i;
            while (i < len && cleaned.charAt(i) > ' ') i++;
            if (start < i) {
                String tok = cleaned.substring(start, i);
                if (tok.charAt(0) == '/') {
                    if (!urls.contains(tok)) urls.add(tok);
                } else if ("GET".equals(tok) || "POST".equals(tok) || "PUT".equals(tok) || "DELETE".equals(tok) || "PATCH".equals(tok) || "HEAD".equals(tok) || "OPTIONS".equals(tok)) {
                    if (!methods.contains(tok)) methods.add(tok);
                }
            }
        }
    }

    private static boolean removeWebFilter(List fhList, String name, String clsName, boolean force, Set active, String[] err) {
        for (int f = 0; f < fhList.size(); f++) {
            Object fwh = fhList.get(f);
            List cur = extractWebFilterList(fwh);
            List kept = new ArrayList();
            boolean hit = false;
            for (int i = 0; i < cur.size(); i++) {
                Object wf = cur.get(i);
                if (wf == null) continue;
                String cn = wf.getClass().getName();
                if (!hit && matches(name, clsName, simpleName(cn) + "#" + i, cn, cn)) {
                    if (!force && isActive(cn, cn, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active WebFlux WebFilter without force=true: " + cn;
                        return false;
                    }
                    hit = true;
                    continue;
                }
                kept.add(wf);
            }
            if (!hit) continue;
            Object chain = fld(fwh, "chain");
            if (chain != null) {
                Object targetHandler = inv0(chain, "getHandler");
                if (targetHandler == null) targetHandler = fld(chain, "handler");
                Object rebuilt = instantiateWebFilterChain(chain.getClass(), targetHandler, kept);
                if (rebuilt != null) {
                    setFld(fwh, "chain", rebuilt);
                    return true;
                }
            }
            Object rawArr = fld(fwh, "filters");
            if (rawArr != null && rawArr.getClass().isArray()) {
                Object na = Array.newInstance(rawArr.getClass().getComponentType(), kept.size());
                for (int i = 0; i < kept.size(); i++) Array.set(na, i, kept.get(i));
                setFld(fwh, "filters", na);
                return true;
            }
            if (rawArr instanceof List) {
                try {
                    List list = (List) rawArr;
                    list.clear();
                    list.addAll(kept);
                } catch (Throwable ignored) {
                    setFld(fwh, "filters", Collections.unmodifiableList(new ArrayList(kept)));
                }
                return true;
            }
        }
        return false;
    }

    private static boolean removeScgGlobalFilter(List fhList, String name, String clsName, boolean force, Set active, String[] err) {
        for (int f = 0; f < fhList.size(); f++) {
            Object fwh = fhList.get(f);
            if (!"org.springframework.cloud.gateway.handler.FilteringWebHandler".equals(fwh.getClass().getName())) continue;
            List cur = toObjList(fld(fwh, "globalFilters"));
            List kept = new ArrayList();
            boolean hit = false;
            for (int i = 0; i < cur.size(); i++) {
                Object gf = cur.get(i);
                if (gf == null) continue;
                String cn = gf.getClass().getName();
                String ic = cn;
                if (java.lang.reflect.Proxy.isProxyClass(gf.getClass())) {
                    Object ih = java.lang.reflect.Proxy.getInvocationHandler(gf);
                    Object sh = fld(ih, "shell");
                    if (sh != null) {
                        cn = sh.getClass().getName();
                        ic = ih.getClass().getName();
                    }
                } else {
                    Object del = fld(gf, "delegate");
                    if (del != null) {
                        Class dc = del.getClass();
                        cn = dc.getName();
                        if (java.lang.reflect.Proxy.isProxyClass(dc)) {
                            Object ih = java.lang.reflect.Proxy.getInvocationHandler(del);
                            Object sh = fld(ih, "shell");
                            if (sh != null) {
                                cn = sh.getClass().getName();
                                ic = ih.getClass().getName();
                            }
                        }
                    }
                }
                if (!hit && matches(name, clsName, simpleName(cn) + "#" + i, cn, ic)) {
                    if (!force && isActive(cn, ic, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active SCG GlobalFilter without force=true: " + cn;
                        return false;
                    }
                    hit = true;
                    continue;
                }
                kept.add(gf);
            }
            if (!hit) continue;
            Object raw = fld(fwh, "globalFilters");
            if (raw instanceof List) {
                try {
                    ((List) raw).clear();
                    ((List) raw).addAll(kept);
                } catch (Throwable ignored) {
                    setFld(fwh, "globalFilters", new ArrayList(kept));
                }
                return true;
            }
        }
        return false;
    }

    private static Object instantiateWebFilterChain(Class chainCls, Object handler, List filters) {
        Constructor[] cs = chainCls.getDeclaredConstructors();
        for (int i = 0; i < cs.length; i++) {
            Class[] pt = cs[i].getParameterTypes();
            if (pt.length == 2 && List.class.isAssignableFrom(pt[1])) {
                try { cs[i].setAccessible(true); return cs[i].newInstance(new Object[]{handler, filters}); }
                catch (Throwable ignored) {}
            }
        }
        for (int i = 0; i < cs.length; i++) {
            Class[] pt = cs[i].getParameterTypes();
            if (pt.length == 2 && pt[1].isArray()) {
                try {
                    Object arr = Array.newInstance(pt[1].getComponentType(), filters.size());
                    for (int j = 0; j < filters.size(); j++) Array.set(arr, j, filters.get(j));
                    cs[i].setAccessible(true);
                    return cs[i].newInstance(new Object[]{handler, arr});
                } catch (Throwable ignored) {}
            }
        }
        return null;
    }

    private static boolean removeHandlerMethod(List dhList, List ctxs, String name, String clsName, boolean force, Set active, String[] err) {
        Object ctx = !ctxs.isEmpty() ? ctxs.get(0) : null;
        boolean removed = false;
        for (int d = 0; d < dhList.size(); d++) {
            List mappings = toObjList(inv0(dhList.get(d), "getHandlerMappings"));
            for (int m = 0; m < mappings.size(); m++) {
                Object hm = mappings.get(m);
                Object mapObj = inv0(hm, "getHandlerMethods");
                if (!(mapObj instanceof Map)) continue;
                List toUnreg = new ArrayList();
                int idx = 0;
                for (Iterator it = ((Map) mapObj).entrySet().iterator(); it.hasNext(); idx++) {
                    Map.Entry e = (Map.Entry) it.next();
                    Object info = e.getKey();
                    Object handlerMethod = e.getValue();
                    Class beanType = (Class) inv0(handlerMethod, "getBeanType");
                    Object bean = inv0(handlerMethod, "getBean");
                    if (bean instanceof String && ctx != null) {
                        Object resolved = inv1(ctx, "getBean", String.class, bean);
                        if (resolved != null) bean = resolved;
                    }
                    String cn = beanType != null ? beanType.getName() : "";
                    String ic = (bean != null && !(bean instanceof String)) ? bean.getClass().getName() : cn;
                    Method meth = (Method) inv0(handlerMethod, "getMethod");
                    String compName = simpleName(cn) + "#" + (meth != null ? meth.getName() : String.valueOf(idx));
                    if (matches(name, clsName, compName, cn, ic)) {
                        if (!force && isActive(cn, ic, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active WebFlux HandlerMethod without force=true: " + compName;
                            return false;
                        }
                        toUnreg.add(info);
                    }
                }
                for (int i = 0; i < toUnreg.size(); i++) {
                    inv1ByName(hm, "unregisterMapping", toUnreg.get(i));
                    removed = true;
                }
            }
        }
        return removed;
    }

    private static boolean removeHandlerFunction(List dhList, String name, String clsName, boolean force, Set active, String[] err) {
        for (int d = 0; d < dhList.size(); d++) {
            List mappings = toObjList(inv0(dhList.get(d), "getHandlerMappings"));
            for (int m = 0; m < mappings.size(); m++) {
                Object hm = mappings.get(m);
                if (hm == null || !hm.getClass().getName().endsWith("RouterFunctionMapping")) continue;
                Object root = inv0(hm, "getRouterFunction");
                if (root == null) root = fld(hm, "routerFunction");
                if (root == null) continue;
                boolean[] hit = new boolean[]{false};
                int[] order = new int[]{0};
                Object rebuilt = pruneRouterTree(root, "", order, name, clsName, force, active, hit, err);
                if (err[0] != null) return false;
                if (hit[0]) {
                    setFld(hm, "routerFunction", rebuilt);
                    return true;
                }
            }
        }
        return false;
    }

    private static Object pruneRouterTree(Object rf, String prefix, int[] order, String name, String clsName, boolean force, Set active, boolean[] hit, String[] err) {
        if (rf == null) return null;
        Object first = fld(rf, "first");
        Object second = fld(rf, "second");
        if (first != null && second != null) {
            Object nf = pruneRouterTree(first, prefix, order, name, clsName, force, active, hit, err);
            if (err[0] != null) return rf;
            Object ns = pruneRouterTree(second, prefix, order, name, clsName, force, active, hit, err);
            if (err[0] != null) return rf;
            if (nf == first && ns == second) return rf;
            if (nf == null) return ns;
            if (ns == null) return nf;
            Object combined = inv1ByNameRet(nf, "andOther", ns);
            return combined != null ? combined : rf;
        }
        Object nested = fld(rf, "routerFunction");
        Object pred = fld(rf, "predicate");
        if (nested != null && nested != rf) {
            String p = combinePred(prefix, str(pred));
            Object nn = pruneRouterTree(nested, p, order, name, clsName, force, active, hit, err);
            if (nn == null) return null;
            if (nn != nested) setFld(rf, "routerFunction", nn);
            return rf;
        }
        Object hf = fld(rf, "handlerFunction");
        Object target = hf != null ? hf : rf;
        String cn = target.getClass().getName();
        String fullPred = combinePred(prefix, str(pred));
        List urls = new ArrayList();
        List methods = new ArrayList();
        parsePredicate(fullPred, urls, methods);
        String label = !urls.isEmpty() ? (String) urls.get(0) : (simpleName(cn) + "#" + order[0]);
        if (!methods.isEmpty() && !urls.isEmpty()) label = methods.get(0) + " " + urls.get(0);
        order[0]++;
        if (!hit[0] && matches(name, clsName, label, cn, rf.getClass().getName())) {
            if (!force && isActive(cn, rf.getClass().getName(), active)) {
                err[0] = "cannot_remove_active_endpoint";
                err[1] = "Refusing to remove active WebFlux HandlerFunction without force=true: " + cn;
                return rf;
            }
            hit[0] = true;
            return null;
        }
        return rf;
    }

    private static String detectServerInfo(List ctxs) {
        ClassLoader cl = !ctxs.isEmpty() ? ctxs.get(0).getClass().getClassLoader() : SpringWebFluxContainerPlugin.class.getClassLoader();
        try {
            Class sv = loadCls("org.springframework.core.SpringVersion", cl);
            if (sv != null) {
                String v = str(sv.getMethod("getVersion", new Class[0]).invoke(null, new Object[0]));
                if (v.length() > 0) return "Spring WebFlux/" + v;
            }
        } catch (Throwable ignored) {}
        return "Spring WebFlux";
    }

    private static void appendComp(
            StringBuilder sb, int[] cnt, String type, String ctxPath, String scope,
            String name, String clsName, String instCls, int order,
            List urls, List disps, boolean declared, Class targetCls, Set active) {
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
        if (disps != null && !disps.isEmpty()) { sb.append(",\"dispatchers\":"); jarr(sb, disps); }
        if (!ifaces.isEmpty()) { sb.append(",\"interfaces\":"); jarr(sb, ifaces); }
        sb.append(",\"load_on_startup\":-1,\"async_supported\":true")
                .append(",\"declared\":").append(declared)
                .append(",\"is_basic\":false");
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
        String selfName = SpringWebFluxContainerPlugin.class.getName();
        ClassLoader pl = SpringWebFluxContainerPlugin.class.getClassLoader();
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

    private static void inv1ByName(Object target, String name, Object arg) {
        inv1ByNameRet(target, name, arg);
    }

    private static Object inv1ByNameRet(Object target, String name, Object arg) {
        if (target == null || arg == null) return null;
        Class cur = target.getClass();
        while (cur != null) {
            Method[] ms = cur.getDeclaredMethods();
            for (int i = 0; i < ms.length; i++) {
                if (name.equals(ms[i].getName()) && ms[i].getParameterTypes().length == 1
                        && ms[i].getParameterTypes()[0].isAssignableFrom(arg.getClass())) {
                    try { ms[i].setAccessible(true); return ms[i].invoke(target, new Object[]{arg}); } catch (Throwable ignored) {}
                }
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Object fld(Object target, String name) {
        if (target == null) return null;
        Class cur = target.getClass();
        while (cur != null) {
            try {
                return readField(cur.getDeclaredField(name), target);
            } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Object readField(Field field, Object target) {
        try {
            field.setAccessible(true);
            return field.get(((field.getModifiers() & 8) != 0) ? null : target);
        } catch (Throwable inaccessible) {
            return unsafeReadField(field, target);
        }
    }

    private static Object unsafeReadField(Field field, Object target) {
        try {
            Class uc = Class.forName("sun.misc.Unsafe");
            Field uf = uc.getDeclaredField("theUnsafe");
            uf.setAccessible(true);
            Object unsafe = uf.get(null);
            Method getObject = uc.getMethod("getObject", new Class[]{Object.class, Long.TYPE});
            Object base;
            long offset;
            if ((field.getModifiers() & 8) != 0) {
                base = uc.getMethod("staticFieldBase", new Class[]{Field.class}).invoke(unsafe, new Object[]{field});
                offset = ((Long) uc.getMethod("staticFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{field})).longValue();
            } else {
                base = target;
                offset = ((Long) uc.getMethod("objectFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{field})).longValue();
            }
            return getObject.invoke(unsafe, new Object[]{base, new Long(offset)});
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object staticFld(Class cls, String name) {
        if (cls == null) return null;
        try { Field f = cls.getDeclaredField(name); f.setAccessible(true); return f.get(null); }
        catch (Throwable ignored) { return null; }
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
            } catch (Throwable ignored) {
                try {
                    Field f = cur.getDeclaredField(name);
                    if (unsafeWriteField(f, target, val)) return;
                } catch (Throwable ignored2) {}
            }
            cur = cur.getSuperclass();
        }
    }

    private static boolean unsafeWriteField(Field field, Object target, Object val) {
        try {
            Class uc = Class.forName("sun.misc.Unsafe");
            Field uf = uc.getDeclaredField("theUnsafe");
            uf.setAccessible(true);
            Object unsafe = uf.get(null);
            Object base = target;
            long offset;
            if ((field.getModifiers() & 8) != 0) {
                base = uc.getMethod("staticFieldBase", new Class[]{Field.class}).invoke(unsafe, new Object[]{field});
                offset = ((Long) uc.getMethod("staticFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{field})).longValue();
            } else {
                offset = ((Long) uc.getMethod("objectFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{field})).longValue();
            }
            uc.getMethod("putObject", new Class[]{Object.class, Long.TYPE, Object.class})
                    .invoke(unsafe, new Object[]{base, Long.valueOf(offset), val});
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String simpleName(String s) { int d = s.lastIndexOf('.'); return d >= 0 ? s.substring(d + 1) : s; }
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
