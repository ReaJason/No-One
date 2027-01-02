import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Enumeration;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class SpringMvcContainerPlugin {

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
        boolean isLayer = "1".equals(getArg(args, "layer", "0"));
        try {
            List appContexts = discoverAppContexts();
            if (appContexts.isEmpty()) {
                if (isLayer && "list".equals(op)) {
                    out.put("ok", "1");
                out.put("z", "0");
                    out.put("d", utf8("{\"container_type\":\"spring_mvc\",\"server_info\":\"Spring WebMVC\",\"contexts\":[],\"components\":[]}"));
                } else {
                    putErr(out, "container_not_detected", "No active Spring WebMVC ApplicationContext detected");
                }
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                String filterCtx = normFilterCtx(getArg(args, "c", getArg(args, "ctx", getArg(args, "context_path", ""))));
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(appContexts, filterCtx, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, appContexts, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverAppContexts() {
        List out = new ArrayList();
        Set seen = new HashSet();
        ClassLoader cl = Thread.currentThread().getContextClassLoader();

        try {
            Class rch = loadCls("org.springframework.web.context.request.RequestContextHolder", cl);
            if (rch != null) {
                Object attrs = rch.getMethod("getRequestAttributes", new Class[0]).invoke(null, new Object[0]);
                Object req = attrs != null ? inv0(attrs, "getRequest") : null;
                if (req != null) {
                    addAppCtx(inv1(req, "getAttribute", String.class, "org.springframework.web.servlet.DispatcherServlet.CONTEXT"), out, seen);
                    harvestServletContext(inv0(req, "getServletContext"), out, seen);
                }
            }
        } catch (Throwable ignored) {}

        try {
            Class clCls = loadCls("org.springframework.web.context.ContextLoader", cl);
            if (clCls != null) {
                addAppCtx(clCls.getMethod("getCurrentWebApplicationContext", new Class[0]).invoke(null, new Object[0]), out, seen);
                Object perThread = staticFld(clCls, "currentContextPerThread");
                if (perThread instanceof Map) {
                    for (Iterator it = ((Map) perThread).values().iterator(); it.hasNext();) addAppCtx(it.next(), out, seen);
                }
            }
        } catch (Throwable ignored) {}

        try {
            Class sa = loadCls("org.springframework.boot.SpringApplication", cl);
            if (sa != null) {
                Object hook = staticFld(sa, "shutdownHook");
                if (hook != null) {
                    List ctxs = toObjList(fld(hook, "contexts"));
                    for (int i = 0; i < ctxs.size(); i++) addAppCtx(ctxs.get(i), out, seen);
                }
            }
        } catch (Throwable ignored) {}

        try {
            Class lbv = loadCls("org.springframework.context.support.LiveBeansView", cl);
            if (lbv != null) {
                Object inst = lbv.newInstance();
                List ctxs = toObjList(fld(inst, "applicationContexts"));
                for (int i = 0; i < ctxs.size(); i++) addAppCtx(ctxs.get(i), out, seen);
            }
        } catch (Throwable ignored) {}

        harvestContainerServletContexts(cl, out, seen);
        return out;
    }

    private static void harvestContainerServletContexts(ClassLoader cl, List out, Set seen) {
        harvestLoaderServletCtx(cl, out, seen);
        harvestLoaderServletCtx(SpringMvcContainerPlugin.class.getClassLoader(), out, seen);

        try {
            Class jch = loadCls("org.eclipse.jetty.server.handler.ContextHandler", cl);
            if (jch != null) harvestServletContext(jch.getMethod("getCurrentContext", new Class[0]).invoke(null, new Object[0]), out, seen);
        } catch (Throwable ignored) {}

        try {
            Class usrc = loadCls("io.undertow.servlet.handlers.ServletRequestContext", cl);
            if (usrc != null) {
                Object cur = usrc.getMethod("current", new Class[0]).invoke(null, new Object[0]);
                Object dep = cur != null ? inv0(cur, "getDeployment") : null;
                if (dep != null) harvestServletContext(inv0(dep, "getServletContext"), out, seen);
            }
        } catch (Throwable ignored) {}

        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { harvestLoaderServletCtx(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
            String tn = t.getName();
            if (tn != null && tn.indexOf("ContainerBackgroundProcessor") >= 0) {
                Object target = fld(t, "target");
                if (target == null) target = fld(t, "runnable");
                Object outer = target != null ? fld(target, "this$0") : null;
                walkCatalinaForSpring(outer, out, seen);
            }
        }
    }

    private static void harvestLoaderServletCtx(ClassLoader cl, List out, Set seen) {
        Set v = new HashSet();
        while (cl != null && v.add(cl)) {
            Object res = inv0(cl, "getResources");
            if (res == null) res = fld(cl, "resources");
            Object ctx = res != null ? inv0(res, "getContext") : null;
            if (ctx == null && res != null) ctx = fld(res, "context");
            if (ctx == null) ctx = inv0(cl, "getContext");
            if (ctx == null) ctx = fld(cl, "_context");
            if (ctx != null) {
                harvestCatalinaContext(ctx, out, seen);
                harvestServletContext(inv0(ctx, "getServletContext"), out, seen);
            }
            cl = cl.getParent();
        }
    }

    private static void walkCatalinaForSpring(Object container, List out, Set seen) {
        if (container == null) return;
        if (inv0(container, "getServletContext") != null) {
            harvestCatalinaContext(container, out, seen);
            harvestServletContext(inv0(container, "getServletContext"), out, seen);
            return;
        }
        List ch = toObjList(inv0(container, "findChildren"));
        for (int i = 0; i < ch.size(); i++) walkCatalinaForSpring(ch.get(i), out, seen);
    }

    private static void harvestCatalinaContext(Object catCtx, List out, Set seen) {
        List wrappers = toObjList(inv0(catCtx, "findChildren"));
        for (int i = 0; i < wrappers.size(); i++) {
            Object w = wrappers.get(i);
            Object svl = fld(w, "instance");
            if (svl != null) addAppCtx(inv0(svl, "getWebApplicationContext"), out, seen);
        }
    }

    private static void harvestServletContext(Object sc, List out, Set seen) {
        if (sc == null) return;
        Object names = inv0(sc, "getAttributeNames");
        if (!(names instanceof Enumeration)) return;
        Enumeration en = (Enumeration) names;
        while (en.hasMoreElements()) {
            String attr = str(en.nextElement());
            if (attr.length() == 0) continue;
            addAppCtx(inv1(sc, "getAttribute", String.class, attr), out, seen);
        }
    }

    private static void addAppCtx(Object ctx, List out, Set seen) {
        if (ctx == null || !hasInterface(ctx.getClass(), "org.springframework.context.ApplicationContext")) return;
        if (seen.add(new Integer(System.identityHashCode(ctx)))) out.add(ctx);
        Object parent = inv0(ctx, "getParent");
        if (parent != null) addAppCtx(parent, out, seen);
    }

    private static void handleRemove(Map args, Map out, List appContexts, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String filterCtx = normFilterCtx(getArg(args, "fc", getArg(args, "fctx", getArg(args, "filter_context_path", ""))));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        String[] err = new String[2];
        boolean ok = false;
        if ("interceptor".equals(type)) {
            for (int i = 0; i < appContexts.size() && !ok && err[0] == null; i++) {
                ok = removeInterceptor(appContexts.get(i), name, clsName, force, active, err);
            }
        } else if ("controller".equals(type)) {
            for (int i = 0; i < appContexts.size() && !ok && err[0] == null; i++) {
                ok = removeController(appContexts.get(i), name, clsName, force, active, err);
            }
        } else {
            putErr(out, "invalid_type", "Unsupported Spring WebMVC component type: " + type);
            return;
        }
        if (!ok) {
            putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : ("Target " + type + " not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(appContexts, filterCtx, true, true, active)));
    }

    private static String buildSnapshot(List appContexts, String filterCtx, boolean includeRemoved, boolean removed, Set active) {
        String serverInfo = detectSpringVersion(appContexts);
        StringBuilder ctxJson = new StringBuilder(128);
        StringBuilder compJson = new StringBuilder(4096);
        Set emittedPaths = new HashSet();
        Set seenMappings = new HashSet();
        int ctxCount = 0;
        int[] compCount = new int[]{0};

        for (int i = 0; i < appContexts.size(); i++) {
            Object ctx = appContexts.get(i);
            String path = appCtxPath(ctx);
            if (filterCtx.length() > 0 && !filterCtx.equals(path)) continue;
            if (emittedPaths.add(path)) {
                if (ctxCount++ > 0) ctxJson.append(',');
                ctxJson.append("{\"path\":").append(js(path))
                        .append(",\"doc_base\":\"\"")
                        .append(",\"state\":\"ACTIVE\"")
                        .append(",\"display_name\":").append(js(str(inv0(ctx, "getDisplayName"))))
                        .append('}');
            }
            Map mappings = findHandlerMappings(ctx);
            for (Iterator it = mappings.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String beanName = String.valueOf(e.getKey());
                Object hm = e.getValue();
                if (hm == null || !seenMappings.add(new Integer(System.identityHashCode(hm)))) continue;
                appendInterceptors(compJson, compCount, hm, beanName, path, active);
                appendControllers(compJson, compCount, ctx, hm, beanName, path, active);
            }
        }

        StringBuilder sb = new StringBuilder(ctxJson.length() + compJson.length() + 256);
        sb.append("{\"container_type\":\"spring_mvc\",\"server_info\":").append(js(serverInfo));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[").append(ctxJson).append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static Map findHandlerMappings(Object ctx) {
        Map out = new LinkedHashMap();
        Class hmIf = loadCls("org.springframework.web.servlet.HandlerMapping", ctx.getClass().getClassLoader());
        if (hmIf == null) return out;
        try {
            Method m = ctx.getClass().getMethod("getBeansOfType", new Class[]{Class.class, Boolean.TYPE, Boolean.TYPE});
            Object res = m.invoke(ctx, new Object[]{hmIf, Boolean.TRUE, Boolean.FALSE});
            if (res instanceof Map) out.putAll((Map) res);
        } catch (Throwable ignored) {
            try {
                Method m = ctx.getClass().getMethod("getBeansOfType", new Class[]{Class.class});
                Object res = m.invoke(ctx, new Object[]{hmIf});
                if (res instanceof Map) out.putAll((Map) res);
            } catch (Throwable ignored2) {}
        }
        return out;
    }

    private static void appendInterceptors(StringBuilder sb, int[] cnt, Object hm, String beanName, String path, Set active) {
        List adapted = toObjList(fld(hm, "adaptedInterceptors"));
        for (int i = 0; i < adapted.size(); i++) {
            Object item = adapted.get(i);
            if (item == null) continue;
            Object real = item;
            List urls = null;
            if ("org.springframework.web.servlet.handler.MappedInterceptor".equals(item.getClass().getName())) {
                Object inner = inv0(item, "getInterceptor");
                if (inner != null) real = inner;
                urls = extractMappedInterceptorPatterns(item);
            }
            if ("org.springframework.web.servlet.handler.WebRequestHandlerInterceptorAdapter".equals(real.getClass().getName())) {
                Object inner = fld(real, "requestInterceptor");
                if (inner != null) real = inner;
            }
            Class rc = real.getClass();
            String cn = rc.getName();
            appendComp(sb, cnt, "interceptor", path, "application", beanName + "#" + i,
                    cn, cn, i, urls, null, null, true, rc, active);
        }
    }

    private static List extractMappedInterceptorPatterns(Object mi) {
        List out = new ArrayList();
        List p1 = toObjList(inv0(mi, "getPathPatterns"));
        for (int i = 0; i < p1.size(); i++) {
            Object p = p1.get(i);
            String s = str(inv0(p, "getPatternString"));
            if (s.length() == 0) s = str(p);
            if (s.length() > 0 && !out.contains(s)) out.add(s);
        }
        List p2 = toObjList(fld(mi, "includePatterns"));
        for (int i = 0; i < p2.size(); i++) {
            Object p = p2.get(i);
            String s = str(inv0(p, "getPatternString"));
            if (s.length() == 0) s = str(p);
            if (s.length() > 0 && !out.contains(s)) out.add(s);
        }
        return out;
    }

    private static void appendControllers(StringBuilder sb, int[] cnt, Object ctx, Object hm, String beanName, String path, Set active) {
        Object methodsObj = inv0(hm, "getHandlerMethods");
        if (methodsObj instanceof Map) {
            int idx = 0;
            for (Iterator it = ((Map) methodsObj).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object info = e.getKey();
                Object handlerMethod = e.getValue();
                if (info == null || handlerMethod == null) continue;
                Class beanType = (Class) inv0(handlerMethod, "getBeanType");
                Object bean = inv0(handlerMethod, "getBean");
                if (bean instanceof String && ctx != null) {
                    try {
                        Object resolved = inv1(ctx, "getBean", String.class, bean);
                        if (resolved != null) bean = resolved;
                    } catch (Throwable ignored) {}
                }
                Class tc = (bean != null && !(bean instanceof String)) ? bean.getClass() : beanType;
                String cn = beanType != null ? beanType.getName() : (tc != null ? tc.getName() : "");
                String ic = (bean != null && !(bean instanceof String)) ? bean.getClass().getName() : cn;
                Method m = (Method) inv0(handlerMethod, "getMethod");
                String mName = m != null ? m.getName() : String.valueOf(idx);
                List urls = extractRequestMappingPatterns(info);
                List httpMethods = extractRequestMappingMethods(info);
                appendComp(sb, cnt, "controller", path, "application", simpleName(cn) + "#" + mName,
                        cn, ic, idx++, urls, httpMethods, null, true, tc, active);
            }
        }

        Map urlHandlers = new LinkedHashMap();
        Object hMap = inv0(hm, "getHandlerMap");
        if (hMap instanceof Map) urlHandlers.putAll((Map) hMap);
        Object ppMap = fld(hm, "pathPatternHandlerMap");
        if (ppMap instanceof Map) {
            for (Iterator it = ((Map) ppMap).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String pat = str(inv0(e.getKey(), "getPatternString"));
                if (pat.length() == 0) pat = str(e.getKey());
                if (pat.length() > 0 && !urlHandlers.containsKey(pat)) urlHandlers.put(pat, e.getValue());
            }
        }
        if (!urlHandlers.isEmpty()) {
            int idx = 0;
            for (Iterator it = urlHandlers.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String urlPat = str(e.getKey());
                Object rawH = e.getValue();
                if (rawH == null) continue;
                Object h = inv0(rawH, "getHandler");
                if (h == null) h = rawH;
                if (h instanceof String && ctx != null) {
                    Object resolved = inv1(ctx, "getBean", String.class, h);
                    if (resolved != null) h = resolved;
                }
                Class tc = (h instanceof String) ? null : h.getClass();
                String cn = tc != null ? tc.getName() : String.valueOf(h);
                List urls = new ArrayList(1);
                urls.add(urlPat);
                appendComp(sb, cnt, "controller", path, "application", urlPat,
                        cn, cn, idx++, urls, null, null, false, tc, active);
            }
        }
    }

    private static List extractRequestMappingPatterns(Object info) {
        List out = new ArrayList();
        List pv = toObjList(inv0(info, "getPatternValues"));
        for (int i = 0; i < pv.size(); i++) {
            String s = str(pv.get(i));
            if (s.length() > 0 && !out.contains(s)) out.add(s);
        }
        if (!out.isEmpty()) return out;
        Object pc = inv0(info, "getPatternsCondition");
        List pats = pc != null ? toObjList(inv0(pc, "getPatterns")) : new ArrayList();
        for (int i = 0; i < pats.size(); i++) {
            String s = str(pats.get(i));
            if (s.length() > 0 && !out.contains(s)) out.add(s);
        }
        Object ppc = inv0(info, "getPathPatternsCondition");
        List ppats = ppc != null ? toObjList(inv0(ppc, "getPatterns")) : new ArrayList();
        for (int i = 0; i < ppats.size(); i++) {
            String s = str(inv0(ppats.get(i), "getPatternString"));
            if (s.length() == 0) s = str(ppats.get(i));
            if (s.length() > 0 && !out.contains(s)) out.add(s);
        }
        return out;
    }

    private static List extractRequestMappingMethods(Object info) {
        List out = new ArrayList();
        Object mc = inv0(info, "getMethodsCondition");
        List ms = mc != null ? toObjList(inv0(mc, "getMethods")) : new ArrayList();
        for (int i = 0; i < ms.size(); i++) {
            String s = str(ms.get(i));
            if (s.length() > 0) out.add(s);
        }
        return out;
    }

    private static boolean removeInterceptor(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Map mappings = findHandlerMappings(ctx);
        boolean removed = false;
        for (Iterator it = mappings.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String beanName = String.valueOf(e.getKey());
            Object hm = e.getValue();
            Object raw = fld(hm, "adaptedInterceptors");
            if (!(raw instanceof List)) continue;
            List list = (List) raw;
            for (int i = list.size() - 1; i >= 0; i--) {
                Object item = list.get(i);
                if (item == null) continue;
                Object real = item;
                if ("org.springframework.web.servlet.handler.MappedInterceptor".equals(item.getClass().getName())) {
                    Object inner = inv0(item, "getInterceptor");
                    if (inner != null) real = inner;
                }
                if ("org.springframework.web.servlet.handler.WebRequestHandlerInterceptorAdapter".equals(real.getClass().getName())) {
                    Object inner = fld(real, "requestInterceptor");
                    if (inner != null) real = inner;
                }
                String cn = real.getClass().getName();
                String compName = beanName + "#" + i;
                if (matches(name, clsName, compName, cn, item.getClass().getName())) {
                    if (!force && isActive(cn, item.getClass().getName(), active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active Spring Interceptor without force=true: " + cn;
                        return false;
                    }
                    list.remove(i);
                    removed = true;
                }
            }
        }
        return removed;
    }

    private static boolean removeController(Object ctx, String name, String clsName, boolean force, Set active, String[] err) {
        Map mappings = findHandlerMappings(ctx);
        boolean removed = false;
        for (Iterator it = mappings.values().iterator(); it.hasNext();) {
            Object hm = it.next();
            Object methodsObj = inv0(hm, "getHandlerMethods");
            if (methodsObj instanceof Map) {
                List toUnreg = new ArrayList();
                int idx = 0;
                for (Iterator mit = ((Map) methodsObj).entrySet().iterator(); mit.hasNext(); idx++) {
                    Map.Entry e = (Map.Entry) mit.next();
                    Object info = e.getKey();
                    Object handlerMethod = e.getValue();
                    Class beanType = (Class) inv0(handlerMethod, "getBeanType");
                    Object bean = inv0(handlerMethod, "getBean");
                    if (bean instanceof String) {
                        Object resolved = inv1(ctx, "getBean", String.class, bean);
                        if (resolved != null) bean = resolved;
                    }
                    String cn = beanType != null ? beanType.getName() : "";
                    String ic = (bean != null && !(bean instanceof String)) ? bean.getClass().getName() : cn;
                    Method m = (Method) inv0(handlerMethod, "getMethod");
                    String compName = simpleName(cn) + "#" + (m != null ? m.getName() : String.valueOf(idx));
                    if (matches(name, clsName, compName, cn, ic)) {
                        if (!force && isActive(cn, ic, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active Spring Controller without force=true: " + compName;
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

            String[] mapFields = new String[]{"handlerMap", "urlMap", "pathPatternHandlerMap"};
            for (int f = 0; f < mapFields.length; f++) {
                Object mObj = fld(hm, mapFields[f]);
                if (!(mObj instanceof Map)) continue;
                Map map = (Map) mObj;
                List rmKeys = new ArrayList();
                for (Iterator mit = map.entrySet().iterator(); mit.hasNext();) {
                    Map.Entry e = (Map.Entry) mit.next();
                    String pat = str(inv0(e.getKey(), "getPatternString"));
                    if (pat.length() == 0) pat = str(e.getKey());
                    Object rawH = e.getValue();
                    Object h = inv0(rawH, "getHandler");
                    if (h == null) h = rawH;
                    if (h instanceof String) {
                        Object resolved = inv1(ctx, "getBean", String.class, h);
                        if (resolved != null) h = resolved;
                    }
                    String cn = (h != null && !(h instanceof String)) ? h.getClass().getName() : str(h);
                    if (matches(name, clsName, pat, cn, cn)) {
                        if (!force && isActive(cn, cn, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active Spring URL Controller without force=true: " + pat;
                            return false;
                        }
                        rmKeys.add(e.getKey());
                    }
                }
                for (int i = 0; i < rmKeys.size(); i++) {
                    map.remove(rmKeys.get(i));
                    removed = true;
                }
            }
        }
        return removed;
    }

    private static String appCtxPath(Object ctx) {
        Object sc = inv0(ctx, "getServletContext");
        if (sc != null) {
            String p = str(inv0(sc, "getContextPath"));
            return normCtx(p);
        }
        return "/";
    }

    private static String detectSpringVersion(List appContexts) {
        ClassLoader cl = !appContexts.isEmpty() ? appContexts.get(0).getClass().getClassLoader() : SpringMvcContainerPlugin.class.getClassLoader();
        try {
            Class sv = loadCls("org.springframework.core.SpringVersion", cl);
            if (sv != null) {
                String v = str(sv.getMethod("getVersion", new Class[0]).invoke(null, new Object[0]));
                if (v.length() > 0) return "Spring WebMVC/" + v;
            }
        } catch (Throwable ignored) {}
        return "Spring WebMVC";
    }

    private static void appendComp(
            StringBuilder sb, int[] cnt, String type, String ctxPath, String scope,
            String name, String clsName, String instCls, int order,
            List urls, List disps, Map params, boolean declared, Class targetCls, Set active) {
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
        String selfName = SpringMvcContainerPlugin.class.getName();
        ClassLoader pl = SpringMvcContainerPlugin.class.getClassLoader();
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

    private static Object staticFld(Class cls, String name) {
        if (cls == null) return null;
        try { Field f = cls.getDeclaredField(name); f.setAccessible(true); return f.get(null); }
        catch (Throwable ignored) { return null; }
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
