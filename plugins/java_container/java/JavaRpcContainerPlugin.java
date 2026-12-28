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
import java.util.HashMap;
import java.util.HashSet;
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
            ClassLoader cl = findRpcClassLoader();
            if (cl == null) {
                putErr(out, "container_not_detected", "No Dubbo or gRPC runtime detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(cl, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, cl, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = t.getCause() != null ? t.getCause() : t;
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static ClassLoader findRpcClassLoader() {
        ClassLoader ctx = Thread.currentThread().getContextClassLoader();
        if (hasRpc(ctx)) return ctx;
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            if (hasRpc(t.getContextClassLoader())) return t.getContextClassLoader();
            if (hasRpc(t.getClass().getClassLoader())) return t.getClass().getClassLoader();
        }
        ClassLoader self = JavaRpcContainerPlugin.class.getClassLoader();
        if (hasRpc(self)) return self;
        return null;
    }

    private static boolean hasRpc(ClassLoader cl) {
        if (cl == null) return false;
        return hasClass(cl, "org.apache.dubbo.rpc.Protocol")
                || hasClass(cl, "com.alibaba.dubbo.rpc.Protocol")
                || hasClass(cl, "io.grpc.InternalChannelz")
                || hasClass(cl, "io.grpc.internal.Channelz");
    }

    private static boolean hasClass(ClassLoader cl, String name) {
        try {
            Class.forName(name, false, cl);
            return true;
        } catch (Throwable ignored) { return false; }
    }

    private static void handleRemove(Map args, Map out, ClassLoader cl, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));
        boolean ok = false;
        String[] err = new String[2];
        if ("dubbo_filter".equals(type) || "triple_service".equals(type)) {
            ok = removeDubbo(cl, type, name, clsName, force, active, err);
        } else if ("grpc_interceptor".equals(type) || "grpc_service".equals(type)) {
            ok = removeGrpc(cl, type, name, clsName, force, active, err);
        } else {
            putErr(out, "invalid_type", "Unsupported rpc component type: " + type);
            return;
        }
        if (!ok) {
            putErr(out, err[0] != null ? err[0] : "component_not_found",
                    err[1] != null ? err[1] : ("Target " + type + " not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(cl, true, true, active)));
    }

    private static String buildSnapshot(ClassLoader cl, boolean includeRemoved, boolean removed, Set active) {
        StringBuilder compJson = new StringBuilder(2048);
        int[] cnt = new int[]{0};
        appendDubbo(cl, compJson, cnt, active);
        appendGrpc(cl, compJson, cnt, active);
        StringBuilder sb = new StringBuilder(compJson.length() + 256);
        sb.append("{\"container_type\":\"rpc\",\"server_info\":\"Java RPC (Dubbo / gRPC)\"");
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":\"rpc\"}],\"components\":[")
                .append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendDubbo(ClassLoader cl, StringBuilder sb, int[] cnt, Set active) {
        List protocols = collectDubboProtocols(cl);
        Set seen = new HashSet();
        int idx = 0;
        for (int i = 0; i < protocols.size(); i++) {
            Object proto = protocols.get(i);
            if (proto == null || !seen.add(new Integer(System.identityHashCode(proto)))) continue;
            boolean isTri = proto.getClass().getName().indexOf("Triple") >= 0;
            Map expMap = dubboExporterMap(proto);
            if (expMap == null) continue;
            for (Iterator it = expMap.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String key = String.valueOf(e.getKey());
                Object exporter = e.getValue();
                Object invoker = fld(exporter, "invoker");
                if (invoker == null && fld(exporter, "exporter") != null) invoker = fld(fld(exporter, "exporter"), "invoker");
                Object cur = invoker;
                int depth = 0;
                while (cur != null && depth++ < 16) {
                    if (Proxy.isProxyClass(cur.getClass())) {
                        InvocationHandler ih = Proxy.getInvocationHandler(cur);
                        Object shellObj = fld(ih, "shell");
                        if (shellObj != null) {
                            String compType = isTri ? "triple_service" : "dubbo_filter";
                            Class sc = shellObj.getClass();
                            appendComp(sb, cnt, compType, "/", "application", key, sc.getName(), ih.getClass().getName(), idx++, sc, active);
                        }
                        cur = fld(ih, "delegateInvoker");
                        continue;
                    }
                    Object next = fld(cur, "invoker");
                    if (next == null) next = fld(cur, "next");
                    if (next == null) next = fld(cur, "nextNode");
                    if (next == cur) break;
                    cur = next;
                }
            }
        }
        appendDubboFilterExtensions(cl, sb, cnt, active);
        appendDubboPathResolvers(cl, sb, cnt, active);
    }

    private static void appendDubboPathResolvers(ClassLoader cl, StringBuilder sb, int[] cnt, Set active) {
        List resolvers = collectDubboPathResolvers(cl);
        Set seen = new HashSet();
        int idx = 0;
        for (int i = 0; i < resolvers.size(); i++) {
            Object resolver = resolvers.get(i);
            if (resolver == null || !seen.add(new Integer(System.identityHashCode(resolver)))) continue;
            Object mapping = pathResolverMap(resolver);
            if (!(mapping instanceof Map)) continue;
            for (Iterator it = ((Map) mapping).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String pathKey = String.valueOf(e.getKey());
                Object inv = e.getValue();
                if (inv != null && Proxy.isProxyClass(inv.getClass())) {
                    InvocationHandler ih = Proxy.getInvocationHandler(inv);
                    Object shellObj = fld(ih, "shell");
                    if (shellObj != null) {
                        appendComp(sb, cnt, "triple_service", "/", "application", pathKey,
                                shellObj.getClass().getName(), ih.getClass().getName(), idx++, shellObj.getClass(), active);
                    }
                }
            }
        }
    }

    private static void appendDubboFilterExtensions(ClassLoader cl, StringBuilder sb, int[] cnt, Set active) {
        String[] loaderNames = new String[]{"org.apache.dubbo.common.extension.ExtensionLoader", "com.alibaba.dubbo.common.extension.ExtensionLoader"};
        String[] filterIfaces = new String[]{"org.apache.dubbo.rpc.Filter", "com.alibaba.dubbo.rpc.Filter"};
        for (int i = 0; i < loaderNames.length; i++) {
            try {
                Class lc = Class.forName(loaderNames[i], false, cl);
                Class fc = Class.forName(filterIfaces[i], false, cl);
                List loaders = collectDubboExtensionLoaders(cl, lc, fc);
                for (int l = 0; l < loaders.size(); l++) {
                    Object cached = fld(loaders.get(l), "cachedInstances");
                    if (!(cached instanceof Map)) continue;
                    int idx = 0;
                    for (Iterator it = ((Map) cached).entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        String name = String.valueOf(e.getKey());
                        Object val = fld(e.getValue(), "value");
                        if (val == null) val = e.getValue();
                        if (val == null) continue;
                        if (Proxy.isProxyClass(val.getClass())) {
                            InvocationHandler ih = Proxy.getInvocationHandler(val);
                            Object shellObj = fld(ih, "shell");
                            if (shellObj != null) {
                                appendComp(sb, cnt, "dubbo_filter", "/", "application", name,
                                        shellObj.getClass().getName(), ih.getClass().getName(), idx++, shellObj.getClass(), active);
                            }
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }
    }

    private static List collectDubboExtensionLoaders(ClassLoader cl, Class lc, Class iface) {
        List out = new ArrayList();
        Set seen = new HashSet();
        try {
            Object loader = lc.getMethod("getExtensionLoader", new Class[]{Class.class}).invoke(null, new Object[]{iface});
            addExtensionLoader(out, seen, loader);
        } catch (Throwable ignored) {}
        try {
            Class fwCls = Class.forName("org.apache.dubbo.rpc.model.FrameworkModel", false, cl);
            Object models = fwCls.getMethod("getAllInstances", new Class[0]).invoke(null, new Object[0]);
            if (models instanceof Collection) {
                for (Iterator it = ((Collection) models).iterator(); it.hasNext();) {
                    Object fw = it.next();
                    addScopeExtensionLoader(out, seen, fw, iface);
                    Object apps = invokeOptional(fw, "getAllApplicationModels");
                    if (!(apps instanceof Collection)) apps = invokeOptional(fw, "getApplicationModels");
                    if (apps instanceof Collection) {
                        for (Iterator ait = ((Collection) apps).iterator(); ait.hasNext();) {
                            Object app = ait.next();
                            addScopeExtensionLoader(out, seen, app, iface);
                            Object modules = invokeOptional(app, "getModuleModels");
                            if (modules instanceof Collection) {
                                for (Iterator mit = ((Collection) modules).iterator(); mit.hasNext();) {
                                    addScopeExtensionLoader(out, seen, mit.next(), iface);
                                }
                            }
                            addScopeExtensionLoader(out, seen, invokeOptional(app, "getDefaultModule"), iface);
                            addScopeExtensionLoader(out, seen, invokeOptional(app, "getInternalModule"), iface);
                        }
                    }
                    addScopeExtensionLoader(out, seen, invokeOptional(fw, "getInternalApplicationModel"), iface);
                }
            }
        } catch (Throwable ignored) {}
        return out;
    }

    private static void addScopeExtensionLoader(List out, Set seen, Object scope, Class iface) {
        if (scope == null) return;
        try {
            Object loader = scope.getClass().getMethod("getExtensionLoader", new Class[]{Class.class})
                    .invoke(scope, new Object[]{iface});
            addExtensionLoader(out, seen, loader);
        } catch (Throwable ignored) {}
    }

    private static Object invokeOptional(Object target, String name) {
        if (target == null) return null;
        try {
            return target.getClass().getMethod(name, new Class[0]).invoke(target, new Object[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void addExtensionLoader(List out, Set seen, Object loader) {
        if (loader != null && seen.add(Integer.valueOf(System.identityHashCode(loader)))) {
            out.add(loader);
        }
    }

    private static boolean removeDubbo(ClassLoader cl, String type, String name, String clsName, boolean force, Set active, String[] err) {
        boolean removed = false;
        boolean wantTriple = "triple_service".equals(type);
        boolean wantFilter = "dubbo_filter".equals(type);
        List protocols = collectDubboProtocols(cl);
        for (int i = 0; i < protocols.size(); i++) {
            Object proto = protocols.get(i);
            boolean isTri = proto.getClass().getName().indexOf("Triple") >= 0;
            if ((wantTriple && !isTri) || (wantFilter && isTri)) continue;
            Map expMap = dubboExporterMap(proto);
            if (expMap == null) continue;
            for (Iterator it = expMap.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String key = String.valueOf(e.getKey());
                Object exporter = e.getValue();
                Object owner = exporter;
                Field f = findField(owner.getClass(), "invoker");
                if (f == null && fld(owner, "exporter") != null) {
                    owner = fld(owner, "exporter");
                    f = findField(owner.getClass(), "invoker");
                }
                if (f == null) continue;
                try {
                    f.setAccessible(true);
                    Object cur = f.get(owner);
                    if (cur != null && Proxy.isProxyClass(cur.getClass())) {
                        InvocationHandler ih = Proxy.getInvocationHandler(cur);
                        Object shellObj = fld(ih, "shell");
                        String sc = shellObj != null ? shellObj.getClass().getName() : "";
                        if (matchesShell(name, clsName, key, sc, ih.getClass().getName())) {
                            if (!force && isActive(sc, ih.getClass().getName(), active)) {
                                err[0] = "cannot_remove_active_endpoint";
                                err[1] = "Refusing to remove active RPC endpoint without force=true";
                                return false;
                            }
                            Object del = fld(ih, "delegateInvoker");
                            Field shellFld = findField(ih.getClass(), "shell");
                            if (shellFld != null) setField(ih, shellFld, null);
                            if (del != null) {
                                setField(owner, f, del);
                            } else {
                                it.remove();
                            }
                            removed = true;
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }
        if (wantFilter) {
            String[] loaderNames = new String[]{"org.apache.dubbo.common.extension.ExtensionLoader", "com.alibaba.dubbo.common.extension.ExtensionLoader"};
            String[] filterIfaces = new String[]{"org.apache.dubbo.rpc.Filter", "com.alibaba.dubbo.rpc.Filter"};
            for (int i = 0; i < loaderNames.length; i++) {
                try {
                    Class lc = Class.forName(loaderNames[i], false, cl);
                    Class fc = Class.forName(filterIfaces[i], false, cl);
                    List loaders = collectDubboExtensionLoaders(cl, lc, fc);
                    for (int l = 0; l < loaders.size(); l++) {
                        Object cached = fld(loaders.get(l), "cachedInstances");
                        if (!(cached instanceof Map)) continue;
                        List keys = new ArrayList();
                        for (Iterator it = ((Map) cached).entrySet().iterator(); it.hasNext();) {
                            Map.Entry e = (Map.Entry) it.next();
                            String extName = String.valueOf(e.getKey());
                            Object val = fld(e.getValue(), "value");
                            if (val == null) val = e.getValue();
                            if (val != null && Proxy.isProxyClass(val.getClass())) {
                                InvocationHandler ih = Proxy.getInvocationHandler(val);
                                Object shellObj = fld(ih, "shell");
                                String sc = shellObj != null ? shellObj.getClass().getName() : "";
                                if (matchesShell(name, clsName, extName, sc, ih.getClass().getName())) {
                                    Field shellFld = findField(ih.getClass(), "shell");
                                    try {
                                        if (shellFld != null) setField(ih, shellFld, null);
                                    } catch (Throwable ignored) {}
                                    keys.add(e.getKey());
                                }
                            }
                        }
                        for (int k = 0; k < keys.size(); k++) {
                            Object prior = ((Map) cached).remove(keys.get(k));
                            if (prior != null) removed = true;
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }
        if (wantTriple) {
            List resolvers = collectDubboPathResolvers(cl);
            for (int i = 0; i < resolvers.size(); i++) {
                Object resolver = resolvers.get(i);
                Object mapping = pathResolverMap(resolver);
                if (!(mapping instanceof Map)) continue;
                for (Iterator it = ((Map) mapping).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String pathKey = String.valueOf(e.getKey());
                    Object inv = e.getValue();
                    if (inv != null && Proxy.isProxyClass(inv.getClass())) {
                        InvocationHandler ih = Proxy.getInvocationHandler(inv);
                        Object shellObj = fld(ih, "shell");
                        String sc = shellObj != null ? shellObj.getClass().getName() : "";
                        if (matchesShell(name, clsName, pathKey, sc, ih.getClass().getName())) {
                            if (!force && isActive(sc, ih.getClass().getName(), active)) {
                                err[0] = "cannot_remove_active_endpoint";
                                err[1] = "Refusing to remove active Triple path without force=true";
                                return false;
                            }
                            try {
                                Field shellFld = findField(ih.getClass(), "shell");
                                if (shellFld != null) setField(ih, shellFld, null);
                            } catch (Throwable ignored) {}
                            it.remove();
                            removed = true;
                        }
                    }
                }
            }
        }
        return removed;
    }

    private static Object pathResolverMap(Object resolver) {
        Object mapping = fld(resolver, "mapping");
        if (mapping instanceof Map) return mapping;
        return fld(resolver, "path2Invoker");
    }

    private static Map dubboExporterMap(Object proto) {
        Object current = proto;
        for (int depth = 0; current != null && depth < 8; depth++) {
            Object raw = fld(current, "exporterMap");
            if (raw instanceof Map) return (Map) raw;
            if (raw != null) {
                Object inner = fld(raw, "exporterMap");
                if (inner instanceof Map) return (Map) inner;
            }
            Object next = fld(current, "protocol");
            if (next == null || next == current) break;
            current = next;
        }
        return null;
    }

    private static List collectDubboProtocols(ClassLoader cl) {
        List out = new ArrayList();
        Set seen = new HashSet();
        String[] clsNames = new String[]{
                "org.apache.dubbo.rpc.protocol.dubbo.DubboProtocol",
                "org.apache.dubbo.rpc.protocol.injvm.InjvmProtocol",
                "org.apache.dubbo.rpc.protocol.tri.TripleProtocol",
                "com.alibaba.dubbo.rpc.protocol.dubbo.DubboProtocol",
                "com.alibaba.dubbo.rpc.protocol.injvm.InjvmProtocol"
        };
        for (int i = 0; i < clsNames.length; i++) {
            try {
                Class pc = Class.forName(clsNames[i], false, cl);
                Method[] ms = pc.getDeclaredMethods();
                for (int m = 0; m < ms.length; m++) {
                    if (Modifier.isStatic(ms[m].getModifiers()) && ms[m].getParameterTypes().length == 0
                            && pc.isAssignableFrom(ms[m].getReturnType())) {
                        ms[m].setAccessible(true);
                        Object inst = ms[m].invoke(null, new Object[0]);
                        if (inst != null && seen.add(new Integer(System.identityHashCode(inst)))) out.add(inst);
                    }
                }
            } catch (Throwable ignored) {}
        }
        collectExtensionObjects(cl, "org.apache.dubbo.rpc.Protocol", out, seen);
        collectExtensionObjects(cl, "com.alibaba.dubbo.rpc.Protocol", out, seen);
        return out;
    }

    private static List collectDubboPathResolvers(ClassLoader cl) {
        List out = new ArrayList();
        Set seen = new HashSet();
        List protos = collectDubboProtocols(cl);
        for (int i = 0; i < protos.size(); i++) {
            Object pr = fld(protos.get(i), "pathResolver");
            if (pr != null && seen.add(new Integer(System.identityHashCode(pr)))) out.add(pr);
        }
        collectExtensionObjects(cl, "org.apache.dubbo.rpc.PathResolver", out, seen);
        collectExtensionObjects(cl, "org.apache.dubbo.rpc.protocol.tri.PathResolver", out, seen);
        return out;
    }

    private static void collectExtensionObjects(ClassLoader cl, String ifaceName, List out, Set seen) {
        String[] loaderNames = new String[]{"org.apache.dubbo.common.extension.ExtensionLoader", "com.alibaba.dubbo.common.extension.ExtensionLoader"};
        try {
            Class iface = Class.forName(ifaceName, false, cl);
            for (int l = 0; l < loaderNames.length; l++) {
                try {
                    Class lc = Class.forName(loaderNames[l], false, cl);
                    List loaders = collectDubboExtensionLoaders(cl, lc, iface);
                    for (int i = 0; i < loaders.size(); i++) {
                        collectCachedHolders(loaders.get(i), out, seen);
                    }
                } catch (Throwable ignored) {
                }
            }
        } catch (Throwable ignored) {
        }
    }

    private static void collectCachedHolders(Object loader, List out, Set seen) {
        if (loader == null) return;
        Object cached = fld(loader, "cachedInstances");
        if (!(cached instanceof Map)) return;
        for (Iterator it = ((Map) cached).values().iterator(); it.hasNext();) {
            Object holder = it.next();
            Object val = fld(holder, "value");
            if (val == null) val = holder;
            if (val != null && seen.add(new Integer(System.identityHashCode(val)))) out.add(val);
        }
    }

    private static void appendGrpc(ClassLoader cl, StringBuilder sb, int[] cnt, Set active) {
        List servers = collectGrpcServers(cl);
        for (int s = 0; s < servers.size(); s++) {
            Object server = servers.get(s);
            for (int rf = 0; rf < 2; rf++) {
                Object reg = fld(server, rf == 0 ? "registry" : "fallbackRegistry");
                Object methodsObj = reg != null ? fld(reg, "methods") : null;
                if (!(methodsObj instanceof Map)) continue;
                int idx = 0;
                for (Iterator it = ((Map) methodsObj).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String mName = String.valueOf(e.getKey());
                    Object smd = e.getValue();
                    Object h = inv0(smd, "getServerCallHandler");
                    if (h != null && Proxy.isProxyClass(h.getClass())) {
                        InvocationHandler ih = Proxy.getInvocationHandler(h);
                        Object shellObj = fld(ih, "shell");
                        if (shellObj != null) {
                            appendComp(sb, cnt, "grpc_interceptor", "/", "application", mName,
                                    shellObj.getClass().getName(), ih.getClass().getName(), idx++, shellObj.getClass(), active);
                        }
                    } else if (smd != null) {
                        Class sc = h != null ? h.getClass() : smd.getClass();
                        appendComp(sb, cnt, "grpc_service", "/", "application", mName, sc.getName(), sc.getName(), idx++, sc, active);
                    }
                }
            }
        }
    }

    private static boolean removeGrpc(ClassLoader cl, String type, String name, String clsName, boolean force, Set active, String[] err) {
        boolean removed = false;
        List servers = collectGrpcServers(cl);
        try {
            Class handlerIface = Class.forName("io.grpc.ServerCallHandler", false, cl);
            Class smdCls = Class.forName("io.grpc.ServerMethodDefinition", false, cl);
            Method withHandler = smdCls.getMethod("withServerCallHandler", new Class[]{handlerIface});
            for (int s = 0; s < servers.size(); s++) {
                Object server = servers.get(s);
                for (int rf = 0; rf < 2; rf++) {
                    Object reg = fld(server, rf == 0 ? "registry" : "fallbackRegistry");
                    Field methodsField = reg != null ? findField(reg.getClass(), "methods") : null;
                    if (methodsField == null) continue;
                    methodsField.setAccessible(true);
                    Object methodsObj = methodsField.get(reg);
                    if (!(methodsObj instanceof Map)) continue;
                    Map updated = new HashMap();
                    boolean dirty = false;
                    for (Iterator it = ((Map) methodsObj).entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        String mName = String.valueOf(e.getKey());
                        Object smd = e.getValue();
                        Object h = inv0(smd, "getServerCallHandler");
                        if ("grpc_interceptor".equals(type) && h != null && Proxy.isProxyClass(h.getClass())) {
                            InvocationHandler ih = Proxy.getInvocationHandler(h);
                            Object shellObj = fld(ih, "shell");
                            String sc = shellObj != null ? shellObj.getClass().getName() : "";
                            if (matches(name, clsName, mName, sc, ih.getClass().getName())) {
                                if (!force && isActive(sc, ih.getClass().getName(), active)) {
                                    err[0] = "cannot_remove_active_endpoint";
                                    err[1] = "Refusing to remove active gRPC interceptor without force=true";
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
                            if (matches(name, clsName, mName, sc, sc)) {
                                dirty = true;
                                removed = true;
                                continue;
                            }
                        }
                        updated.put(e.getKey(), smd);
                    }
                    if (dirty) setField(reg, methodsField, updated);
                }
            }
        } catch (Throwable ignored) {}
        return removed;
    }

    private static List collectGrpcServers(ClassLoader cl) {
        List out = new ArrayList();
        Set seen = new HashSet();
        String[] names = new String[]{"io.grpc.InternalChannelz", "io.grpc.internal.Channelz"};
        for (int i = 0; i < names.length; i++) {
            try {
                Class chz = Class.forName(names[i], false, cl);
                Object inst = chz.getMethod("instance", new Class[0]).invoke(null, new Object[0]);
                Object map = fld(inst, "servers");
                if (map instanceof Map) {
                    for (Iterator it = ((Map) map).values().iterator(); it.hasNext();) {
                        Object server = it.next();
                        if (server != null && seen.add(new Integer(System.identityHashCode(server)))) out.add(server);
                    }
                }
            } catch (Throwable ignored) {}
        }
        return out;
    }

    private static void appendComp(StringBuilder sb, int[] cnt, String type, String ctxPath, String scope,
                                   String name, String clsName, String instCls, int order, Class targetCls, Set active) {
        if (cnt[0]++ > 0) sb.append(',');
        String[] origin = inspectOrigin(targetCls);
        List ifaces = inspectIfaces(targetCls);
        boolean isAct = isActive(clsName, instCls, active);
        sb.append("{\"type\":").append(js(type))
                .append(",\"context_path\":").append(js(ctxPath))
                .append(",\"scope\":").append(js(scope))
                .append(",\"name\":").append(js(name))
                .append(",\"class_name\":").append(js(clsName))
                .append(",\"instance_class\":").append(js(instCls))
                .append(",\"order\":").append(order);
        if (!ifaces.isEmpty()) { sb.append(",\"interfaces\":"); jarr(sb, ifaces); }
        sb.append(",\"load_on_startup\":-1,\"async_supported\":false,\"declared\":true,\"is_basic\":false");
        if (origin[0].length() > 0) sb.append(",\"class_loader\":").append(js(origin[0]));
        if (origin[1].length() > 0) sb.append(",\"code_source\":").append(js(origin[1]));
        sb.append(",\"class_on_disk\":").append("1".equals(origin[2]))
                .append(",\"active_endpoint\":").append(isAct);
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
            } catch (Throwable ignored) {}
            String res = cls.getName().replace('.', '/') + ".class";
            try { resUrl = cl != null ? cl.getResource(res) : ClassLoader.getSystemResource(res); } catch (Throwable ignored) {}
        }
        if (resUrl != null) {
            java.io.InputStream in = null;
            try {
                in = resUrl.openStream();
                java.security.MessageDigest md = java.security.MessageDigest.getInstance("SHA-256");
                byte[] buf = new byte[4096];
                byte[] hdr = new byte[8];
                int n;
                while (sz < 4194304 && (n = in.read(buf, 0, Math.min(buf.length, 4194304 - sz))) != -1) {
                    if (n == 0) continue;
                    if (sz < 8) System.arraycopy(buf, 0, hdr, sz, Math.min(8 - sz, n));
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
        if (cls == null) return out;
        Set seen = new HashSet();
        Class c = cls;
        while (c != null && c != Object.class) {
            Class[] ifs = c.getInterfaces();
            for (int i = 0; i < ifs.length; i++) {
                if (seen.add(ifs[i].getName())) out.add(ifs[i].getName());
            }
            c = c.getSuperclass();
        }
        return out;
    }

    private static Set captureActive() {
        Set s = new HashSet();
        StackTraceElement[] st = Thread.currentThread().getStackTrace();
        for (int i = 0; i < st.length; i++) s.add(st[i].getClassName());
        return s;
    }

    private static boolean isActive(String c, String i, Set active) {
        return (c.length() > 0 && active.contains(c)) || (i.length() > 0 && active.contains(i));
    }

    private static boolean matches(String tName, String tCls, String name, String cls, String inst) {
        boolean nm = tName.length() == 0 || tName.equals(name);
        boolean cm = tCls.length() == 0 || tCls.equals(cls) || tCls.equals(inst);
        return (tName.length() > 0 || tCls.length() > 0) && nm && cm;
    }

    private static boolean matchesShell(String tName, String tCls, String name, String cls, String inst) {
        if (tCls.length() > 0) {
            return tCls.equals(cls) || tCls.equals(inst);
        }
        return tName.length() > 0 && tName.equals(name);
    }

    private static Thread[] allThreads() {
        ThreadGroup g = Thread.currentThread().getThreadGroup();
        while (g != null && g.getParent() != null) g = g.getParent();
        if (g == null) return new Thread[0];
        Thread[] buf = new Thread[Math.max(32, g.activeCount() * 2)];
        int n = g.enumerate(buf, true);
        Thread[] out = new Thread[n];
        System.arraycopy(buf, 0, out, 0, n);
        return out;
    }

    private static Field findField(Class c, String name) {
        while (c != null && c != Object.class) {
            try { return c.getDeclaredField(name); } catch (Throwable ignored) { c = c.getSuperclass(); }
        }
        return null;
    }

    private static Object fld(Object target, String name) {
        if (target == null) return null;
        Field f = findField(target.getClass(), name);
        if (f == null) return null;
        try {
            f.setAccessible(true);
            return f.get(target);
        } catch (Throwable ignored) {
            return unsafeReadField(f, target);
        }
    }

    private static Object unsafeReadField(Field f, Object target) {
        try {
            Class unsafeType = Class.forName("sun.misc.Unsafe");
            Field theUnsafe = unsafeType.getDeclaredField("theUnsafe");
            theUnsafe.setAccessible(true);
            Object unsafe = theUnsafe.get(null);
            Object base;
            long offset;
            if (Modifier.isStatic(f.getModifiers())) {
                base = unsafeType.getMethod("staticFieldBase", new Class[]{Field.class}).invoke(unsafe, new Object[]{f});
                offset = ((Long) unsafeType.getMethod("staticFieldOffset", new Class[]{Field.class})
                        .invoke(unsafe, new Object[]{f})).longValue();
            } else {
                base = target;
                offset = ((Long) unsafeType.getMethod("objectFieldOffset", new Class[]{Field.class})
                        .invoke(unsafe, new Object[]{f})).longValue();
            }
            return unsafeType.getMethod("getObject", new Class[]{Object.class, Long.TYPE})
                    .invoke(unsafe, new Object[]{base, Long.valueOf(offset)});
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void setField(Object target, Field f, Object val) throws Exception {
        try {
            f.setAccessible(true);
            if (Modifier.isFinal(f.getModifiers())) {
                try {
                    Field m = Field.class.getDeclaredField("modifiers");
                    m.setAccessible(true);
                    m.setInt(f, f.getModifiers() & ~Modifier.FINAL);
                } catch (Throwable ignored) {}
            }
            f.set(target, val);
            return;
        } catch (Throwable ignored) {
        }
        Class unsafeType = Class.forName("sun.misc.Unsafe");
        Field theUnsafe = unsafeType.getDeclaredField("theUnsafe");
        theUnsafe.setAccessible(true);
        Object unsafe = theUnsafe.get(null);
        Object base = target;
        long offset;
        if (Modifier.isStatic(f.getModifiers())) {
            base = unsafeType.getMethod("staticFieldBase", new Class[]{Field.class}).invoke(unsafe, new Object[]{f});
            offset = ((Long) unsafeType.getMethod("staticFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{f})).longValue();
        } else {
            offset = ((Long) unsafeType.getMethod("objectFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{f})).longValue();
        }
        unsafeType.getMethod("putObject", new Class[]{Object.class, Long.TYPE, Object.class})
                .invoke(unsafe, new Object[]{base, Long.valueOf(offset), val});
    }

    private static Object inv0(Object target, String name) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(name, new Class[0]);
            m.setAccessible(true);
            return m.invoke(target, new Object[0]);
        } catch (Throwable ignored) { return null; }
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
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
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

    private static void jarr(StringBuilder sb, List xs) {
        sb.append('[');
        for (int i = 0; i < xs.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(js(String.valueOf(xs.get(i))));
        }
        sb.append(']');
    }
}
