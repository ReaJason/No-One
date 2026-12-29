import java.io.ByteArrayOutputStream;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.lang.reflect.Proxy;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class JavaRpcContainerPlugin {
    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (!(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        dispatch((Map) ctx[1], (Map) ctx[2]);
        return true;
    }

    private static void dispatch(Map args, Map out) {
        String op = getArg(args, "a", "");
        if (op.length() == 0) op = getArg(args, "action", "list");
        try {
            ClassLoader cl = Thread.currentThread().getContextClassLoader();
            if (!hasRpc(cl)) {
                cl = null;
                ThreadGroup group = Thread.currentThread().getThreadGroup();
                while (group.getParent() != null) group = group.getParent();
                Thread[] threads = new Thread[group.activeCount() * 2 + 32];
                int count = group.enumerate(threads, true);
                for (int i = 0; i < count; i++) {
                    Thread thread = threads[i];
                    if (hasRpc(thread.getContextClassLoader())) {
                        cl = thread.getContextClassLoader();
                        break;
                    }
                    if (hasRpc(thread.getClass().getClassLoader())) {
                        cl = thread.getClass().getClassLoader();
                        break;
                    }
                }
                if (cl == null) {
                    ClassLoader self = JavaRpcContainerPlugin.class.getClassLoader();
                    if (hasRpc(self)) cl = self;
                }
            }
            if (cl == null) {
                putErr(out, "container_not_detected", "No Dubbo or gRPC runtime detected");
                return;
            }
            Set active = new HashSet();
            StackTraceElement[] st = Thread.currentThread().getStackTrace();
            for (int i = 0; i < st.length; i++) active.add(st[i].getClassName());
            if ("list".equals(op)) {
                String snapshot = buildSnapshot(cl, false, false, active);
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(snapshot));
            } else if ("remove".equals(op)) {
                String type = getArg(args, "t", getArg(args, "type", ""));
                String name = getArg(args, "n", getArg(args, "name", ""));
                String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
                boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));
                boolean ok = false;
                String[] err = new String[2];
                if ("dubbo_filter".equals(type) || "triple_service".equals(type) || "dubbo_exporter".equals(type) || "dubbo_service".equals(type)) {
                    ok = removeDubbo(cl, type, name, clsName, force, active, err);
                } else if ("grpc_interceptor".equals(type) || "grpc_service".equals(type)) {
                    ok = removeGrpc(cl, type, name, clsName, force, active, err);
                } else {
                    putErr(out, "invalid_type", "Unsupported rpc component type: " + type);
                    return;
                }
                if (!ok) {
                    putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : ("Target " + type + " not found"));
                    return;
                }
                out.put("ok", "1");
                out.put("z", "0");
                out.put("removed", "1");
                out.put("d", utf8(buildSnapshot(cl, true, true, active)));
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = t.getCause() != null ? t.getCause() : t;
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static boolean hasRpc(ClassLoader cl) {
        if (cl == null) return false;
        return loadClass(cl, "org.apache.dubbo.rpc.Protocol") != null || loadClass(cl, "com.alibaba.dubbo.rpc.Protocol") != null || loadClass(cl, "io.grpc.InternalChannelz") != null || loadClass(cl, "io.grpc.internal.Channelz") != null;
    }

    private static String buildSnapshot(ClassLoader cl, boolean includeRemoved, boolean removed, Set active) {
        StringBuilder compJson = new StringBuilder(2048);
        int[] cnt = new int[]{0};
        appendDubbo(cl, compJson, cnt, active);
        List registries = grpcMethods(cl);
        for (int s = 0; s < registries.size(); s++) {
            Object[] registry = (Object[]) registries.get(s);
            Map methods = (Map) registry[2];
            int idx = 0;
            for (Iterator it = methods.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String mName = String.valueOf(e.getKey());
                Object smd = e.getValue();
                Object h = inv0(smd, "getServerCallHandler");
                if (h != null && Proxy.isProxyClass(h.getClass())) {
                    InvocationHandler ih = Proxy.getInvocationHandler(h);
                    Object shellObj = fld(ih, "shell");
                    if (shellObj != null) {
                        appendComp(compJson, cnt, "grpc_interceptor", mName, shellObj.getClass().getName(), ih.getClass().getName(), idx++, shellObj.getClass(), active);
                    }
                } else if (smd != null) {
                    Class sc = h != null ? h.getClass() : smd.getClass();
                    appendComp(compJson, cnt, "grpc_service", mName, sc.getName(), sc.getName(), idx++, sc, active);
                }
            }
        }
        StringBuilder sb = new StringBuilder(compJson.length() + 256);
        sb.append("{\"container_type\":\"rpc\",\"server_info\":\"Java RPC (Dubbo / gRPC)\"");
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":\"rpc\"}],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendDubbo(ClassLoader cl, StringBuilder sb, int[] cnt, Set active) {
        List entries = dubboExporterEntries(cl);
        Map seenInvokerComponents = new IdentityHashMap();
        Set seenServiceComponents = idSet();
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = (Object[]) entries.get(i);
            String key = (String) entry[0];
            Object exporter = entry[1];
            Object[] invokerEntry = dubboExporterInvoker(exporter);
            if (invokerEntry == null || "1".equals(urlParameter(inv0(invokerEntry[2], "getUrl"), "nnep_bridge"))) continue;
            String targetKey = dubboComponentTargetKey(exporter, invokerEntry[2]);
            List handlers = dubboHandlers(invokerEntry[2]);
            for (int h = 0; h < handlers.size(); h++) {
                InvocationHandler ih = (InvocationHandler) handlers.get(h);
                Object shellObj = handlerShell(ih);
                if (shellObj == null) continue;
                String compType = handlerComponentType(ih);
                if ("dubbo_service".equals(compType)) {
                    if (!seenServiceComponents.add(ih)) continue;
                } else {
                    if (!"dubbo_filter".equals(compType) && !"triple_service".equals(compType) && !"dubbo_exporter".equals(compType)) {
                        continue;
                    }
                    Set keys = (Set) seenInvokerComponents.get(shellObj);
                    if (keys == null) {
                        keys = new HashSet();
                        seenInvokerComponents.put(shellObj, keys);
                    }
                    if (!keys.add(compType + "\u0000" + targetKey)) continue;
                }
                Class shellClass = shellObj.getClass();
                appendComp(sb, cnt, compType, key, shellClass.getName(), ih.getClass().getName(), cnt[0], shellClass, active);
            }
        }
        List filters = dubboFilterEntries(cl);
        for (int i = 0; i < filters.size(); i++) {
            Object[] entry = (Object[]) filters.get(i);
            Object val = entry[2];
            if (!Proxy.isProxyClass(val.getClass())) continue;
            InvocationHandler ih = Proxy.getInvocationHandler(val);
            Object shell = handlerShell(ih);
            if (shell == null) continue;
            Class sc = shell.getClass();
            appendComp(sb, cnt, "dubbo_filter", String.valueOf(entry[1]), sc.getName(), ih.getClass().getName(), i, sc, active);
        }
        List resolvers = collectDubboPathResolvers(cl);
        Set seen = idSet();
        int idx = 0;
        for (int i = 0; i < resolvers.size(); i++) {
            Object resolver = resolvers.get(i);
            if (resolver == null || !seen.add(resolver)) continue;
            Object mapping = fld(resolver, "mapping");
            if (!(mapping instanceof Map)) mapping = fld(resolver, "path2Invoker");
            if (!(mapping instanceof Map)) continue;
            for (Iterator it = ((Map) mapping).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String pathKey = String.valueOf(e.getKey());
                Object cur = e.getValue();
                Set visited = idSet();
                int depth = 0;
                while (cur != null && Proxy.isProxyClass(cur.getClass()) && visited.add(cur) && depth++ < 16) {
                    InvocationHandler ih = Proxy.getInvocationHandler(cur);
                    Object shell = handlerShell(ih);
                    if (shell != null) {
                        Class sc = shell.getClass();
                        appendComp(sb, cnt, "triple_service", pathKey, sc.getName(), ih.getClass().getName(), idx++, sc, active);
                    }
                    cur = handlerDelegate(ih, false);
                }
            }
        }
    }

    private static String dubboComponentTargetKey(Object exporter, Object invoker) {
        if (invoker == null) return "exporter:" + System.identityHashCode(exporter);
        Object url = inv0(invoker, "getUrl");
        String iface = urlParameter(url, "interface");
        String group = urlParameter(url, "group");
        String version = urlParameter(url, "version");
        if (iface.length() == 0) {
            Object interfaceType = inv0(invoker, "getInterface");
            if (interfaceType instanceof Class) iface = ((Class) interfaceType).getName();
        }
        return iface.length() > 0 ? iface + "\u0000" + group + "\u0000" + version : "exporter:" + System.identityHashCode(exporter);
    }

    private static String urlParameter(Object url, String name) {
        if (url == null) return "";
        Object value = inv1(url, "getParameter", String.class, name);
        return value == null ? "" : String.valueOf(value);
    }

    private static List dubboFilterEntries(ClassLoader cl) {
        List out = new ArrayList();
        Set seen = idSet();
        addExtensionEntries(cl, "org.apache.dubbo.rpc.Filter", out, seen);
        addExtensionEntries(cl, "com.alibaba.dubbo.rpc.Filter", out, seen);
        return out;
    }

    private static void addExtensionEntries(ClassLoader cl, String ifaceName, List out, Set seen) {
        String[] loaderNames = new String[]{"org.apache.dubbo.common.extension.ExtensionLoader", "com.alibaba.dubbo.common.extension.ExtensionLoader"};
        Class iface = loadClass(cl, ifaceName);
        if (iface == null) return;
        for (int i = 0; i < loaderNames.length; i++) {
            Class lc = loadClass(cl, loaderNames[i]);
            if (lc == null) continue;
            List loaders = new ArrayList();
            Set loaderSeen = idSet();
            Set scopesSeen = idSet();
            List pending = new ArrayList();
            Object initial = inv1(lc, "getExtensionLoader", Class.class, iface);
            if (initial != null && loaderSeen.add(initial)) loaders.add(initial);
            Class fwCls = loadClass(cl, "org.apache.dubbo.rpc.model.FrameworkModel");
            if (fwCls != null) {
                addScopes(pending, inv0(fwCls, "getAllInstances"));
                for (int p = 0; p < pending.size(); p++) {
                    Object scope = pending.get(p);
                    if (scope == null || !scopesSeen.add(scope)) continue;
                    Object found = inv1(scope, "getExtensionLoader", Class.class, iface);
                    if (found != null && loaderSeen.add(found)) loaders.add(found);
                    addScopes(pending, inv0(scope, "getAllApplicationModels"));
                    addScopes(pending, inv0(scope, "getApplicationModels"));
                    addScopes(pending, inv0(scope, "getModuleModels"));
                    addScopes(pending, inv0(scope, "getDefaultModule"));
                    addScopes(pending, inv0(scope, "getInternalModule"));
                    addScopes(pending, inv0(scope, "getInternalApplicationModel"));
                }
            }
            for (int l = 0; l < loaders.size(); l++) {
                Object cached = fld(loaders.get(l), "cachedInstances");
                if (!(cached instanceof Map)) continue;
                for (Iterator it = ((Map) cached).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    Object val = fld(e.getValue(), "value");
                    if (val == null) val = e.getValue();
                    if (val != null && seen.add(val)) {
                        out.add(new Object[]{cached, e.getKey(), val});
                    }
                }
            }
        }
    }

    private static void addScopes(List pending, Object value) {
        if (value instanceof Collection) {
            pending.addAll((Collection) value);
        } else if (value != null) {
            pending.add(value);
        }
    }

    private static Object handlerShell(InvocationHandler ih) {
        return ih == null ? null : inv0(ih, "getShellComponent");
    }

    private static boolean hasNoArgMethod(Class type, String name) {
        if (type == null) return false;
        try {
            type.getMethod(name, new Class[0]);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean isInactiveHandler(InvocationHandler ih) {
        return ih != null && handlerShell(ih) == null && (hasNoArgMethod(ih.getClass(), "getShellComponent") || findField(ih.getClass(), "shell") != null || findField(ih.getClass(), "state") != null);
    }

    private static String handlerComponentType(InvocationHandler ih) {
        if (ih == null) return "";
        Object type = inv0(ih, "getComponentType");
        return type instanceof String ? (String) type : "";
    }

    private static Object handlerDelegate(InvocationHandler ih, boolean service) {
        return ih == null ? null : inv0(ih, service ? "getOriginalService" : "getDelegateInvoker");
    }

    private static List dubboHandlers(Object invoker) {
        List out = new ArrayList();
        Set visited = idSet();
        Object cur = invoker;
        int depth = 0;
        while (cur != null && visited.add(cur) && depth++ < 64) {
            if (Proxy.isProxyClass(cur.getClass())) {
                InvocationHandler ih = Proxy.getInvocationHandler(cur);
                out.add(ih);
                cur = handlerDelegate(ih, false);
                continue;
            }
            if (isAbstractProxyInvoker(cur)) {
                Object service = fld(cur, "proxy");
                while (service != null && Proxy.isProxyClass(service.getClass()) && visited.add(service)) {
                    InvocationHandler ih = Proxy.getInvocationHandler(service);
                    out.add(ih);
                    service = handlerDelegate(ih, true);
                }
                break;
            }
            Field downstream = dubboDownstreamField(cur);
            cur = downstream == null ? null : readField(cur, downstream);
        }
        return out;
    }

    private static boolean restoreHandler(InvocationHandler ih, String[] err) {
        if (ih == null) return false;
        try {
            Method method = ih.getClass().getMethod("restoreComponent", new Class[0]);
            Object result = invokeMethod(method, ih, new Object[0]);
            if (Boolean.TRUE.equals(result)) return true;
            if (err != null) {
                err[1] = "restoreComponent failed: returned " + result;
            }
            return false;
        } catch (Throwable error) {
            if (err != null) {
                err[1] = "restoreComponent failed " + error.getClass().getName() + ": " + error.getMessage();
            }
            return false;
        }
    }

    private static boolean replaceHandlerDelegate(InvocationHandler ih, Object replacement) {
        if (ih == null) return false;
        try {
            Method method = ih.getClass().getMethod("replaceDelegateInvoker", new Class[]{Object.class});
            Object result = invokeMethod(method, ih, new Object[]{replacement});
            if (!Boolean.FALSE.equals(result)) return true;
        } catch (Throwable ignored) {
        }
        try {
            Method method = ih.getClass().getMethod("replaceOriginalService", new Class[]{Object.class});
            Object result = invokeMethod(method, ih, new Object[]{replacement});
            if (!Boolean.FALSE.equals(result)) return true;
        } catch (Throwable ignored) {
        }
        return false;
    }

    private static void syncDubboInvokerWrapper(Object invoker, Object serviceValue) {
        if (invoker == null || serviceValue == null) return;
        Field wrapperField = findField(invoker.getClass(), "val$wrapper");
        if (wrapperField == null) return;
        try {
            Class valueClass = serviceValue.getClass();
            Class targetType = valueClass;
            if (Proxy.isProxyClass(valueClass) || valueClass.getName().indexOf('$') >= 0) {
                Object interfaceType = inv0(invoker, "getInterface");
                if (!(interfaceType instanceof Class) || !((Class) interfaceType).isInterface()) {
                    interfaceType = fld(invoker, "type");
                }
                if (!(interfaceType instanceof Class) || !((Class) interfaceType).isInterface()) return;
                targetType = (Class) interfaceType;
            }
            Object desired = inv1(wrapperField.getType(), "getWrapper", Class.class, targetType);
            if (desired != null && readField(invoker, wrapperField) != desired) {
                setField(invoker, wrapperField, desired);
            }
        } catch (Throwable ignored) {
        }
    }

    private static boolean isAbstractProxyInvoker(Object invoker) {
        if (invoker == null) return false;
        for (Class type = invoker.getClass(); type != null && type != Object.class; type = type.getSuperclass()) {
            if (type.getName().endsWith("AbstractProxyInvoker")) return true;
        }
        return false;
    }

    private static Object[] dubboExporterInvoker(Object exporter) {
        Object holder = exporter;
        Set seen = idSet();
        while (holder != null && seen.add(holder)) {
            Field field = findField(holder.getClass(), "invoker");
            if (field != null) {
                return new Object[]{holder, field, readField(holder, field)};
            }
            holder = fld(holder, "exporter");
        }
        return null;
    }

    private static Field dubboDownstreamField(Object invoker) {
        if (invoker == null) return null;
        String[] names = new String[]{"nextNode", "val$next", "next", "filterInvoker", "invoker", "delegateInvoker"};
        for (int i = 0; i < names.length; i++) {
            Field field = findField(invoker.getClass(), names[i]);
            if (field != null) return field;
        }
        return null;
    }

    private static boolean removeDubbo(ClassLoader cl, String type, String name, String clsName, boolean force, Set active, String[] err) {
        boolean wantTriple = "triple_service".equals(type);
        boolean wantFilter = "dubbo_filter".equals(type);
        Set matchedTripleShells = new HashSet();
        Set matchedExporterKeys = new HashSet();
        List targets = new ArrayList();
        List pathEntries = new ArrayList();
        Set seenHandlers = idSet();
        Set restoredHandlers = idSet();
        List entries = dubboExporterEntries(cl);
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = (Object[]) entries.get(i);
            String key = (String) entry[0];
            Object exporter = entry[1];
            Object[] invokerEntry = dubboExporterInvoker(exporter);
            if (invokerEntry == null || "1".equals(urlParameter(inv0(invokerEntry[2], "getUrl"), "nnep_bridge"))) continue;
            String targetKey = dubboComponentTargetKey(exporter, invokerEntry[2]);
            List handlers = dubboHandlers(invokerEntry[2]);
            for (int h = 0; h < handlers.size(); h++) {
                InvocationHandler ih = (InvocationHandler) handlers.get(h);
                Object shellObj = handlerShell(ih);
                if (shellObj == null || !type.equals(handlerComponentType(ih))) continue;
                String sc = shellObj.getClass().getName();
                if (clsName.length() > 0 ? clsName.equals(sc) || clsName.equals(ih.getClass().getName()) : name.length() > 0 && name.equals(key)) {
                    if (seenHandlers.add(ih)) {
                        targets.add(new Object[]{ih, null, null});
                    }
                    if (wantTriple) {
                        matchedTripleShells.add(sc);
                    }
                    matchedExporterKeys.add(type + "\u0000" + sc + "\u0000" + targetKey);
                }
            }
        }
        if (!matchedExporterKeys.isEmpty()) {
            for (int i = 0; i < entries.size(); i++) {
                Object[] entry = (Object[]) entries.get(i);
                Object exporter = entry[1];
                Object[] invokerEntry = dubboExporterInvoker(exporter);
                if (invokerEntry == null || "1".equals(urlParameter(inv0(invokerEntry[2], "getUrl"), "nnep_bridge"))) continue;
                String targetKey = dubboComponentTargetKey(exporter, invokerEntry[2]);
                List handlers = dubboHandlers(invokerEntry[2]);
                for (int h = 0; h < handlers.size(); h++) {
                    InvocationHandler ih = (InvocationHandler) handlers.get(h);
                    Object shellObj = handlerShell(ih);
                    if (shellObj == null || !type.equals(handlerComponentType(ih))) continue;
                    String sc = shellObj.getClass().getName();
                    if (!matchedExporterKeys.contains(type + "\u0000" + sc + "\u0000" + targetKey)) continue;
                    if (seenHandlers.add(ih)) {
                        targets.add(new Object[]{ih, null, null});
                    }
                    if (wantTriple) {
                        matchedTripleShells.add(sc);
                    }
                }
            }
        }
        if (wantFilter) {
            List filters = dubboFilterEntries(cl);
            for (int i = 0; i < filters.size(); i++) {
                Object[] item = (Object[]) filters.get(i);
                Object val = item[2];
                if (!Proxy.isProxyClass(val.getClass())) continue;
                InvocationHandler ih = Proxy.getInvocationHandler(val);
                String compType = handlerComponentType(ih);
                if (compType.length() > 0 && !"dubbo_filter".equals(compType)) continue;
                Object shellObj = handlerShell(ih);
                String sc = shellObj != null ? shellObj.getClass().getName() : "";
                if (clsName.length() > 0 ? clsName.equals(sc) || clsName.equals(ih.getClass().getName()) : name.length() > 0 && name.equals(String.valueOf(item[1]))) {
                    targets.add(new Object[]{ih, item[0], item[1]});
                }
            }
        }
        if (wantTriple) {
            List resolvers = collectDubboPathResolvers(cl);
            for (int i = 0; i < resolvers.size(); i++) {
                Object resolver = resolvers.get(i);
                Object mapping = fld(resolver, "mapping");
                if (!(mapping instanceof Map)) mapping = fld(resolver, "path2Invoker");
                if (!(mapping instanceof Map)) continue;
                for (Iterator it = ((Map) mapping).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String pathKey = String.valueOf(e.getKey());
                    Object cur = e.getValue();
                    Set visited = idSet();
                    int depth = 0;
                    while (cur != null && Proxy.isProxyClass(cur.getClass()) && visited.add(cur) && depth++ < 16) {
                        InvocationHandler ih = Proxy.getInvocationHandler(cur);
                        String compType = handlerComponentType(ih);
                        if (compType.length() > 0 && !"triple_service".equals(compType)) {
                            cur = handlerDelegate(ih, false);
                            continue;
                        }
                        Object shellObj = handlerShell(ih);
                        String sc = shellObj != null ? shellObj.getClass().getName() : "";
                        if (clsName.length() == 0 && isInactiveHandler(ih)) {
                            cur = handlerDelegate(ih, false);
                            continue;
                        }
                        if (clsName.length() > 0 ? clsName.equals(sc) || clsName.equals(ih.getClass().getName()) : name.length() > 0 && name.equals(pathKey)) {
                            if (sc.length() > 0) matchedTripleShells.add(sc);
                            if (seenHandlers.add(ih)) {
                                targets.add(new Object[]{ih, null, null});
                            }
                            Object entryKey = e.getKey();
                            boolean recorded = false;
                            for (int p = 0; p < pathEntries.size(); p++) {
                                Object[] pe = (Object[]) pathEntries.get(p);
                                if (pe[0] == mapping && (pe[1] == entryKey || (entryKey != null && entryKey.equals(pe[1])))) {
                                    recorded = true;
                                    break;
                                }
                            }
                            if (!recorded) pathEntries.add(new Object[]{mapping, entryKey});
                        }
                        cur = handlerDelegate(ih, false);
                    }
                }
            }
        }
        for (int i = 0; i < targets.size(); i++) {
            Object[] target = (Object[]) targets.get(i);
            InvocationHandler ih = (InvocationHandler) target[0];
            Object shellObj = handlerShell(ih);
            String sc = shellObj != null ? shellObj.getClass().getName() : "";
            if (!force && shellObj != null && isActive(sc, ih.getClass().getName(), active)) {
                err[0] = "cannot_remove_active_endpoint";
                err[1] = "Refusing to remove active RPC endpoint without force=true";
                return false;
            }
        }
        boolean removed = false;
        boolean restoreFailed = false;
        for (int i = 0; i < targets.size(); i++) {
            Object[] target = (Object[]) targets.get(i);
            InvocationHandler ih = (InvocationHandler) target[0];
            if (restoreHandler(ih, err)) {
                restoredHandlers.add(ih);
                if (target[1] != null) {
                    Map mapping = (Map) target[1];
                    Object key = target[2];
                    if (wantFilter) {
                        mapping.remove(key);
                    } else {
                        Object prev = handlerDelegate(ih, false);
                        if (prev != null) {
                            mapping.put(key, prev);
                        } else {
                            mapping.remove(key);
                        }
                    }
                }
                removed = true;
            } else {
                restoreFailed = true;
            }
        }
        for (int i = 0; i < entries.size(); i++) {
            Object[] source = (Object[]) entries.get(i);
            Object exporter = source[1];
            Object[] chainEntry = dubboExporterInvoker(exporter);
            if (chainEntry == null) continue;
            if (wantTriple && !matchedTripleShells.isEmpty()) {
                List handlers = dubboHandlers(chainEntry[2]);
                for (int h = 0; h < handlers.size(); h++) {
                    InvocationHandler ih = (InvocationHandler) handlers.get(h);
                    Object shell = handlerShell(ih);
                    if (shell != null && matchedTripleShells.contains(shell.getClass().getName())) {
                        if (restoreHandler(ih, err)) {
                            restoredHandlers.add(ih);
                        } else {
                            restoreFailed = true;
                        }
                    }
                }
            }
            if ("1".equals(urlParameter(inv0(chainEntry[2], "getUrl"), "nnep_bridge"))) continue;
            try {
                Object current = chainEntry[2];
                Object repaired = unwrapInactive(current, false);
                if (repaired != current) setField(chainEntry[0], (Field) chainEntry[1], repaired);
                repairDubboInvokerNode(repaired, idSet());
            } catch (Throwable ignored) {
            }
        }
        if (!restoredHandlers.isEmpty()) {
            for (int i = 0; i < pathEntries.size(); i++) {
                Object[] pathEntry = (Object[]) pathEntries.get(i);
                repairPathResolverEntry((Map) pathEntry[0], pathEntry[1], restoredHandlers);
            }
        }
        if (restoreFailed) {
            err[0] = "remove_restore_failed";
            if (err[1] == null) {
                err[1] = "Failed to restore RPC component " + type + " " + clsName;
            }
            return false;
        }
        return removed;
    }

    private static Object unwrapPathResolverChain(Object value, Set restoredHandlers) {
        Object current = value;
        Set seen = idSet();
        int depth = 0;
        while (current != null && Proxy.isProxyClass(current.getClass()) && seen.add(current) && depth++ < 16) {
            InvocationHandler ih = Proxy.getInvocationHandler(current);
            if (!restoredHandlers.contains(ih) && !isInactiveHandler(ih)) break;
            Object next = handlerDelegate(ih, false);
            if (next == current) return null;
            current = next;
        }
        return current;
    }

    private static void repairPathResolverEntry(Map mapping, Object key, Set restoredHandlers) {
        Object currentTop = mapping.get(key);
        Object repairedTop = unwrapPathResolverChain(currentTop, restoredHandlers);
        if (repairedTop == null) {
            mapping.remove(key);
            return;
        }
        if (repairedTop != currentTop) {
            mapping.put(key, repairedTop);
        }
        Set seen = idSet();
        Object cur = repairedTop;
        int depth = 0;
        while (cur != null && Proxy.isProxyClass(cur.getClass()) && seen.add(cur) && depth++ < 16) {
            InvocationHandler ih = Proxy.getInvocationHandler(cur);
            Object delegate = handlerDelegate(ih, false);
            if (delegate == null) break;
            Object next = unwrapPathResolverChain(delegate, restoredHandlers);
            if (next != delegate) {
                replaceHandlerDelegate(ih, next);
            }
            cur = next;
        }
    }

    private static Object unwrapInactive(Object value, boolean service) {
        Object current = value;
        Set seen = idSet();
        while (current != null && Proxy.isProxyClass(current.getClass()) && seen.add(current)) {
            InvocationHandler ih = Proxy.getInvocationHandler(current);
            if (!isInactiveHandler(ih)) break;
            Object next = handlerDelegate(ih, service);
            if (next == null || next == current) break;
            current = next;
        }
        return current;
    }

    private static void repairDubboInvokerNode(Object invoker, Set seen) {
        if (invoker == null || !seen.add(invoker)) return;
        if (Proxy.isProxyClass(invoker.getClass())) {
            Object unwrapped = unwrapInactive(invoker, false);
            if (unwrapped != invoker) {
                repairDubboInvokerNode(unwrapped, seen);
                return;
            }
            InvocationHandler ih = Proxy.getInvocationHandler(invoker);
            Object delegate = handlerDelegate(ih, false);
            Object repaired = unwrapInactive(delegate, false);
            if (delegate != null && repaired != delegate) {
                replaceHandlerDelegate(ih, repaired);
            }
            repairDubboInvokerNode(repaired, seen);
            return;
        }
        if (isAbstractProxyInvoker(invoker)) {
            Field proxyField = findField(invoker.getClass(), "proxy");
            Object service = fld(invoker, "proxy");
            Object repaired = unwrapInactive(service, true);
            if (proxyField != null && repaired != service) {
                try {
                    setField(invoker, proxyField, repaired);
                } catch (Throwable ignored) {
                }
            }
            syncDubboInvokerWrapper(invoker, repaired);
            Set serviceSeen = idSet();
            Object current = repaired;
            while (current != null && Proxy.isProxyClass(current.getClass()) && serviceSeen.add(current)) {
                Object unwrapped = unwrapInactive(current, true);
                if (unwrapped != current) {
                    current = unwrapped;
                    continue;
                }
                InvocationHandler ih = Proxy.getInvocationHandler(current);
                Object delegate = handlerDelegate(ih, true);
                if (delegate == null) break;
                Object next = unwrapInactive(delegate, true);
                if (next != delegate) replaceHandlerDelegate(ih, next);
                current = next;
            }
            return;
        }
        Field field = dubboDownstreamField(invoker);
        if (field == null) return;
        try {
            Object current = readField(invoker, field);
            Object repaired = unwrapInactive(current, false);
            if (repaired != current) setField(invoker, field, repaired);
            repairDubboInvokerNode(repaired, seen);
        } catch (Throwable ignored) {
        }
    }

    private static List dubboExporterEntries(ClassLoader cl) {
        List protocols = collectDubboProtocols(cl);
        List all = new ArrayList();
        Set seen = idSet();
        for (int i = 0; i < protocols.size(); i++) {
            Object current = protocols.get(i);
            while (current != null && seen.add(current)) {
                all.add(current);
                current = fld(current, "protocol");
            }
        }
        List entries = new ArrayList();
        Set seenSources = idSet();
        Set seenExporters = idSet();
        for (int pass = 0; pass < 2; pass++) {
            for (int i = 0; i < all.size(); i++) {
                Object protocol = all.get(i);
                if (protocol != null && (pass == 1 || protocol.getClass().getName().endsWith("DubboProtocol"))) {
                    collectDubboExporters(protocol, entries, seenSources, seenExporters);
                }
            }
        }
        return entries;
    }

    private static void collectDubboExporters(Object source, List entries, Set seenSources, Set seenExporters) {
        if (source == null) return;
        if (source instanceof Map) {
            for (Iterator it = ((Map) source).entrySet().iterator(); it.hasNext();) {
                Map.Entry entry = (Map.Entry) it.next();
                Object exporter = entry.getValue();
                if (exporter != null && seenExporters.add(exporter)) {
                    entries.add(new Object[]{String.valueOf(entry.getKey()), exporter});
                }
            }
            return;
        }
        if (source instanceof Collection) {
            for (Iterator it = ((Collection) source).iterator(); it.hasNext();) {
                Object exporter = it.next();
                if (exporter == null || !seenExporters.add(exporter)) continue;
                Object[] entry = dubboExporterInvoker(exporter);
                Object url = entry == null ? null : inv0(entry[2], "getUrl");
                entries.add(new Object[]{String.valueOf(url != null ? url : exporter), exporter});
            }
            return;
        }
        if (!seenSources.add(source)) return;
        collectDubboExporters(fld(source, "exporterMap"), entries, seenSources, seenExporters);
        collectDubboExporters(fld(source, "exporters"), entries, seenSources, seenExporters);
        collectDubboExporters(inv0(source, "getExporterMap"), entries, seenSources, seenExporters);
        collectDubboExporters(inv0(source, "getExporters"), entries, seenSources, seenExporters);
        Object delegate = fld(source, "protocol");
        if (delegate != null && delegate != source) {
            collectDubboExporters(delegate, entries, seenSources, seenExporters);
        }
    }

    private static List collectDubboProtocols(ClassLoader cl) {
        List out = new ArrayList();
        Set seen = idSet();
        collectExtensionObjects(cl, "org.apache.dubbo.rpc.Protocol", out, seen);
        collectExtensionObjects(cl, "com.alibaba.dubbo.rpc.Protocol", out, seen);
        return out;
    }

    private static List collectDubboPathResolvers(ClassLoader cl) {
        List out = new ArrayList();
        Set seen = idSet();
        collectExtensionObjects(cl, "org.apache.dubbo.rpc.PathResolver", out, seen);
        collectExtensionObjects(cl, "org.apache.dubbo.rpc.protocol.tri.PathResolver", out, seen);
        return out;
    }

    private static void collectExtensionObjects(ClassLoader cl, String ifaceName, List out, Set seen) {
        List entries = new ArrayList();
        addExtensionEntries(cl, ifaceName, entries, seen);
        for (int i = 0; i < entries.size(); i++) {
            out.add(((Object[]) entries.get(i))[2]);
        }
    }

    private static boolean removeGrpc(ClassLoader cl, String type, String name, String clsName, boolean force, Set active, String[] err) {
        boolean removed = false;
        List registries = grpcMethods(cl);
        Class handlerIface = loadClass(cl, "io.grpc.ServerCallHandler");
        Class smdCls = loadClass(cl, "io.grpc.ServerMethodDefinition");
        if (handlerIface == null || smdCls == null) return false;
        try {
            Method withHandler = smdCls.getMethod("withServerCallHandler", new Class[]{handlerIface});
            for (int s = 0; s < registries.size(); s++) {
                Object[] registry = (Object[]) registries.get(s);
                Object reg = registry[0];
                Field methodsField = (Field) registry[1];
                Map methods = (Map) registry[2];
                Map updated = new HashMap();
                boolean dirty = false;
                for (Iterator it = methods.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String mName = String.valueOf(e.getKey());
                    Object smd = e.getValue();
                    Object h = inv0(smd, "getServerCallHandler");
                    if ("grpc_interceptor".equals(type) && h != null && Proxy.isProxyClass(h.getClass())) {
                        InvocationHandler ih = Proxy.getInvocationHandler(h);
                        Object shellObj = fld(ih, "shell");
                        String sc = shellObj != null ? shellObj.getClass().getName() : "";
                        if ((name.length() > 0 || clsName.length() > 0) && (name.length() == 0 || name.equals(mName)) && (clsName.length() == 0 || clsName.equals(sc) || clsName.equals(ih.getClass().getName()))) {
                            if (!force && isActive(sc, ih.getClass().getName(), active)) {
                                err[0] = "cannot_remove_active_endpoint";
                                err[1] = "Refusing to remove active RPC endpoint without force=true";
                                return false;
                            }
                            Object orig = fld(ih, "delegateHandler");
                            if (orig != null) {
                                updated.put(e.getKey(), withHandler.invoke(smd, new Object[]{orig}));
                            }
                            dirty = true;
                            removed = true;
                            continue;
                        }
                    } else if ("grpc_service".equals(type)) {
                        String sc = h != null ? h.getClass().getName() : smd.getClass().getName();
                        if ((name.length() > 0 || clsName.length() > 0) && (name.length() == 0 || name.equals(mName)) && (clsName.length() == 0 || clsName.equals(sc))) {
                            dirty = true;
                            removed = true;
                            continue;
                        }
                    }
                    updated.put(e.getKey(), smd);
                }
                if (dirty) setField(reg, methodsField, updated);
            }
        } catch (Throwable ignored) {
        }
        return removed;
    }

    private static List grpcMethods(ClassLoader cl) {
        List out = new ArrayList();
        Set seen = idSet();
        String[] names = new String[]{"io.grpc.InternalChannelz", "io.grpc.internal.Channelz"};
        for (int i = 0; i < names.length; i++) {
            Class chz = loadClass(cl, names[i]);
            if (chz == null) continue;
            Object inst = inv0(chz, "instance");
            Object map = fld(inst, "servers");
            if (map instanceof Map) {
                for (Iterator it = ((Map) map).values().iterator(); it.hasNext();) {
                    Object server = it.next();
                    if (server == null || !seen.add(server)) continue;
                    for (int rf = 0; rf < 2; rf++) {
                        Object reg = fld(server, rf == 0 ? "registry" : "fallbackRegistry");
                        if (reg == null) continue;
                        Field field = findField(reg.getClass(), "methods");
                        if (field == null) continue;
                        Object methods = readField(reg, field);
                        if (methods instanceof Map) {
                            out.add(new Object[]{reg, field, methods});
                        }
                    }
                }
            }
        }
        return out;
    }

    private static void appendComp(StringBuilder sb, int[] cnt, String type, String name, String clsName, String instCls, int order, Class targetCls, Set active) {
        if (cnt[0]++ > 0) sb.append(',');
        String[] origin = inspectOrigin(targetCls);
        List ifaces = new ArrayList();
        if (targetCls != null) {
            Set seenIfaces = new HashSet();
            Class owner = targetCls;
            while (owner != null && owner != Object.class) {
                Class[] declared = owner.getInterfaces();
                for (int i = 0; i < declared.length; i++) {
                    if (seenIfaces.add(declared[i].getName())) ifaces.add(declared[i].getName());
                }
                owner = owner.getSuperclass();
            }
        }
        boolean isAct = isActive(clsName, instCls, active);
        sb.append("{\"type\":").append(js(type)).append(",\"context_path\":\"/\",\"scope\":\"application\",\"name\":").append(js(name)).append(",\"class_name\":").append(js(clsName)).append(",\"instance_class\":").append(js(instCls)).append(",\"order\":").append(order);
        if (!ifaces.isEmpty()) {
            sb.append(",\"interfaces\":[");
            for (int i = 0; i < ifaces.size(); i++) {
                if (i > 0) sb.append(',');
                sb.append(js(String.valueOf(ifaces.get(i))));
            }
            sb.append(']');
        }
        sb.append(",\"load_on_startup\":-1,\"async_supported\":false,\"declared\":true,\"is_basic\":false");
        if (origin[0].length() > 0) sb.append(",\"class_loader\":").append(js(origin[0]));
        if (origin[1].length() > 0) sb.append(",\"code_source\":").append(js(origin[1]));
        sb.append(",\"class_on_disk\":").append("1".equals(origin[2])).append(",\"active_endpoint\":").append(isAct);
        if (origin[3].length() > 0) sb.append(",\"class_sha256\":").append(js(origin[3]));
        if (!"0".equals(origin[4])) sb.append(",\"class_size\":").append(origin[4]);
        if (!"0".equals(origin[5])) sb.append(",\"class_major_version\":").append(origin[5]);
        sb.append('}');
    }

    private static String[] inspectOrigin(Class cls) {
        String loader = "", csStr = "", sha = "";
        int sz = 0, maj = 0;
        URL resUrl = null;
        if (cls != null) {
            ClassLoader cl = cls.getClassLoader();
            loader = cl != null ? cl.getClass().getName() : "BootstrapClassLoader";
            try {
                ProtectionDomain pd = cls.getProtectionDomain();
                CodeSource cs = pd != null ? pd.getCodeSource() : null;
                URL loc = cs != null ? cs.getLocation() : null;
                if (loc != null) csStr = loc.toString();
            } catch (Throwable ignored) {
            }
            String res = cls.getName().replace('.', '/') + ".class";
            try {
                resUrl = cl != null ? cl.getResource(res) : ClassLoader.getSystemResource(res);
            } catch (Throwable ignored) {
            }
        }
        if (resUrl != null) {
            java.io.InputStream in = null;
            try {
                in = resUrl.openStream();
                ByteArrayOutputStream bos = new ByteArrayOutputStream();
                byte[] buf = new byte[4096];
                int n;
                while ((n = in.read(buf)) != -1) {
                    bos.write(buf, 0, n);
                }
                byte[] data = bos.toByteArray();
                sz = data.length;
                if (data.length >= 8 && data[0] == (byte) 0xCA && data[1] == (byte) 0xFE && data[2] == (byte) 0xBA && data[3] == (byte) 0xBE) {
                    maj = ((data[6] & 255) << 8) | (data[7] & 255);
                }
                java.security.MessageDigest md = java.security.MessageDigest.getInstance("SHA-256");
                sha = new java.math.BigInteger(1, md.digest(data)).toString(16);
                while (sha.length() < 64) {
                    sha = "0" + sha;
                }
            } catch (Throwable ignored) {
            } finally {
                if (in != null) {
                    try {
                        in.close();
                    } catch (Throwable ignored) {
                    }
                }
            }
        }
        return new String[]{loader, csStr, resUrl != null ? "1" : "0", sha, Integer.toString(sz), Integer.toString(maj)};
    }

    private static boolean isActive(String c, String i, Set active) {
        return (c.length() > 0 && active.contains(c)) || (i.length() > 0 && active.contains(i));
    }

    private static Set idSet() {
        return Collections.newSetFromMap(new IdentityHashMap());
    }

    private static Field findField(Class c, String name) {
        while (c != null && c != Object.class) {
            try {
                return c.getDeclaredField(name);
            } catch (Throwable ignored) {
                c = c.getSuperclass();
            }
        }
        return null;
    }

    private static Class loadClass(ClassLoader cl, String name) {
        try {
            return Class.forName(name, false, cl);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object fld(Object target, String name) {
        if (target == null) return null;
        Field f = findField(target.getClass(), name);
        if (f == null) return null;
        return readField(target, f);
    }

    private static Object readField(Object target, Field f) {
        try {
            f.setAccessible(true);
            return f.get(target);
        } catch (Throwable ignored) {
            try {
                return unsafeAccess(target, f, null, false);
            } catch (Throwable ignored2) {
                return null;
            }
        }
    }

    private static void setField(Object target, Field f, Object val) throws Exception {
        try {
            f.setAccessible(true);
            f.set(target, val);
            return;
        } catch (Throwable ignored) {
        }
        unsafeAccess(target, f, val, true);
    }

    private static Object unsafeAccess(Object target, Field f, Object val, boolean write) throws Exception {
        Class unsafeType = Class.forName("sun.misc.Unsafe");
        Field theUnsafe = unsafeType.getDeclaredField("theUnsafe");
        theUnsafe.setAccessible(true);
        Object unsafe = theUnsafe.get(null);
        Object base = target;
        long offset;
        if (Modifier.isStatic(f.getModifiers())) {
            base = unsafeType.getMethod("staticFieldBase", new Class[]{Field.class}).invoke(unsafe, new Object[]{f});
            offset = ((Long) unsafeType.getMethod("staticFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{f})).longValue();
        } else {
            offset = ((Long) unsafeType.getMethod("objectFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{f})).longValue();
        }
        Long boxedOffset = Long.valueOf(offset);
        if (write) {
            unsafeType.getMethod("putObject", new Class[]{Object.class, Long.TYPE, Object.class}).invoke(unsafe, new Object[]{base, boxedOffset, val});
            return null;
        }
        if (f.getType() == Boolean.TYPE) {
            return unsafeType.getMethod("getBoolean", new Class[]{Object.class, Long.TYPE}).invoke(unsafe, new Object[]{base, boxedOffset});
        }
        return unsafeType.getMethod("getObject", new Class[]{Object.class, Long.TYPE}).invoke(unsafe, new Object[]{base, boxedOffset});
    }

    private static Object invokeMethod(Method method, Object target, Object[] args) throws Throwable {
        try {
            return method.invoke(target, args);
        } catch (java.lang.reflect.InvocationTargetException ite) {
            throw ite.getTargetException();
        } catch (Throwable ignored) {
        }
        try {
            method.setAccessible(true);
            return method.invoke(target, args);
        } catch (java.lang.reflect.InvocationTargetException ite) {
            throw ite.getTargetException();
        } catch (Throwable ignored) {
        }
        Class lookupCls = Class.forName("java.lang.invoke.MethodHandles$Lookup");
        Object implLookup = unsafeAccess(null, lookupCls.getDeclaredField("IMPL_LOOKUP"), null, false);
        Object mh = lookupCls.getMethod("unreflect", new Class[]{Method.class}).invoke(implLookup, new Object[]{method});
        Object[] fullArgs;
        if (Modifier.isStatic(method.getModifiers())) {
            fullArgs = args;
        } else {
            fullArgs = new Object[args.length + 1];
            fullArgs[0] = target;
            System.arraycopy(args, 0, fullArgs, 1, args.length);
        }
        try {
            return mh.getClass().getMethod("invokeWithArguments", new Class[]{Object[].class})
                    .invoke(mh, new Object[]{fullArgs});
        } catch (java.lang.reflect.InvocationTargetException ite) {
            throw ite.getTargetException();
        }
    }

    private static Object inv0(Object target, String name) {
        boolean statik = target instanceof Class;
        Class type = statik ? (Class) target : target == null ? null : target.getClass();
        if (type == null) return null;
        try {
            Method method = type.getMethod(name, new Class[0]);
            return invokeMethod(method, statik ? null : target, new Object[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object inv1(Object target, String name, Class argType, Object arg) {
        boolean statik = target instanceof Class;
        Class type = statik ? (Class) target : target == null ? null : target.getClass();
        if (type == null) return null;
        try {
            Method method = type.getMethod(name, new Class[]{argType});
            return invokeMethod(method, statik ? null : target, new Object[]{arg});
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String getArg(Map m, String k, String def) {
        if (m == null) return def;
        Object v = m.get(k);
        return v == null ? def : String.valueOf(v);
    }

    private static void putErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }

    private static byte[] utf8(String s) {
        try {
            return s.getBytes("UTF-8");
        } catch (Throwable t) {
            return s.getBytes();
        }
    }

    private static String js(String s) {
        if (s == null) return "\"\"";
        StringBuilder sb = new StringBuilder(s.length() + 8);
        sb.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"' || c == '\\') sb.append('\\').append(c);
            else if (c == '\n') sb.append("\\n");
            else if (c == '\r') sb.append("\\r");
            else if (c == '\t') sb.append("\\t");
            else if (c < 32) sb.append("\\u00").append(Character.forDigit((c >>> 4) & 15, 16)).append(Character.forDigit(c & 15, 16));
            else sb.append(c);
        }
        return sb.append('"').toString();
    }
}
