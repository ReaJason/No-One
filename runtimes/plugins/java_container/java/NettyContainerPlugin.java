import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.net.URL;
import java.nio.channels.SelectionKey;
import java.nio.channels.Selector;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Collection;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class NettyContainerPlugin {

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
            List serverConfigs = new ArrayList();
            List acceptors = new ArrayList();
            List childChannels = new ArrayList();
            discoverNetty(serverConfigs, acceptors, childChannels);
            if (serverConfigs.isEmpty() && acceptors.isEmpty() && childChannels.isEmpty()) {
                if (isLayer && "list".equals(op)) {
                    out.put("ok", "1");
                out.put("z", "0");
                    out.put("d", utf8("{\"container_type\":\"netty\",\"server_info\":\"Netty\",\"contexts\":[],\"components\":[]}"));
                } else {
                    putErr(out, "container_not_detected", "No active Netty channels or Reactor Netty servers detected");
                }
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(serverConfigs, acceptors, childChannels, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, serverConfigs, acceptors, childChannels, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static void discoverNetty(List serverConfigs, List acceptors, List childChannels) {
        Set seenCfg = new HashSet();
        Set seenAcc = new HashSet();
        Set seenChild = new HashSet();
        List loops = new ArrayList();
        Set seenLoop = new HashSet();

        discoverSpringNettyServers(serverConfigs, seenCfg, acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);

        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            String cn = t.getClass().getName();
            String tn = t.getName();

            if (cn.indexOf("NettyWebServer") >= 0 || (tn != null && tn.indexOf("NettyWebServer") >= 0)) {
                Object ds = fld(t, "val$disposableServer");
                if (ds == null) ds = fld(t, "disposableServer");
                if (ds == null) {
                    Object nc = fld(t, "val$nettyContext");
                    if (nc != null) ds = inv0(nc, "getContext");
                }
                if (ds == null) {
                    Object outer = fld(t, "this$0");
                    if (outer != null) ds = fld(outer, "disposableServer");
                    if (ds == null && outer != null) {
                        Object nc = fld(outer, "nettyContext");
                        if (nc != null) ds = inv0(nc, "getContext");
                    }
                }
                harvestDisposableServer(ds, serverConfigs, seenCfg, acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
            }

            Object loop = extractEventLoop(t);
            if (loop != null) enqueueEventLoopOrGroup(loop, loops, seenLoop);
        }

        for (int i = 0; i < loops.size(); i++) {
            scanEventLoop(loops.get(i), acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
        }
    }

    private static void discoverSpringNettyServers(
            List serverConfigs, Set seenCfg, List acceptors, Set seenAcc,
            List childChannels, Set seenChild, List loops, Set seenLoop) {
        List loaders = candidateLoaders();
        for (int l = 0; l < loaders.size(); l++) {
            ClassLoader cl = (ClassLoader) loaders.get(l);
            try {
                Class sa = Class.forName("org.springframework.boot.SpringApplication", false, cl);
                Object hook = staticFld(sa, "shutdownHook");
                Object rawCtxs = hook != null ? fld(hook, "contexts") : null;
                if (rawCtxs instanceof Collection) {
                    for (Iterator it = ((Collection) rawCtxs).iterator(); it.hasNext();) {
                        harvestSpringAppCtx(it.next(), serverConfigs, seenCfg, acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Class lbv = Class.forName("org.springframework.context.support.LiveBeansView", false, cl);
                Object inst = lbv.newInstance();
                Object rawCtxs = fld(inst, "applicationContexts");
                if (rawCtxs instanceof Collection) {
                    for (Iterator it = ((Collection) rawCtxs).iterator(); it.hasNext();) {
                        harvestSpringAppCtx(it.next(), serverConfigs, seenCfg, acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
                    }
                }
            } catch (Throwable ignored) {}
        }
    }

    private static void harvestSpringAppCtx(
            Object ctx, List serverConfigs, Set seenCfg, List acceptors, Set seenAcc,
            List childChannels, Set seenChild, List loops, Set seenLoop) {
        if (ctx == null) return;
        Object ws = inv0(ctx, "getWebServer");
        if (ws == null) return;
        Object ds = fld(ws, "disposableServer");
        if (ds == null) {
            Object nc = fld(ws, "nettyContext");
            if (nc != null) ds = inv0(nc, "getContext");
        }
        harvestDisposableServer(ds, serverConfigs, seenCfg, acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
    }

    private static void harvestDisposableServer(
            Object ds, List serverConfigs, Set seenCfg, List acceptors, Set seenAcc,
            List childChannels, Set seenChild, List loops, Set seenLoop) {
        if (ds == null) return;
        Object cfg = inv0(ds, "config");
        if (cfg == null) cfg = fld(ds, "config");
        if (cfg != null && seenCfg.add(new Integer(System.identityHashCode(cfg)))) serverConfigs.add(cfg);
        harvestChannel(inv0(ds, "channel"), acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
    }

    private static List candidateLoaders() {
        List q = new ArrayList();
        Set v = new HashSet();
        ClassLoader tc = Thread.currentThread().getContextClassLoader();
        if (tc != null && v.add(tc)) q.add(tc);
        ClassLoader pl = NettyContainerPlugin.class.getClassLoader();
        if (pl != null && v.add(pl)) q.add(pl);
        for (int i = 0; i < q.size(); i++) {
            ClassLoader cur = (ClassLoader) q.get(i);
            ClassLoader p = cur.getParent();
            if (p != null && v.add(p)) q.add(p);
            ClassLoader d = cur.getClass().getClassLoader();
            if (d != null && v.add(d)) q.add(d);
        }
        return q;
    }

    private static void enqueueEventLoopOrGroup(Object obj, List loops, Set seenLoop) {
        if (obj == null) return;
        Integer id = new Integer(System.identityHashCode(obj));
        if (!seenLoop.add(id)) return;
        loops.add(obj);
        Object parent = inv0(obj, "parent");
        if (parent != null && parent != obj) enqueueEventLoopOrGroup(parent, loops, seenLoop);
        if (obj instanceof Iterable) {
            try {
                for (Iterator it = ((Iterable) obj).iterator(); it.hasNext();) {
                    Object child = it.next();
                    if (child != null && seenLoop.add(new Integer(System.identityHashCode(child)))) loops.add(child);
                }
            } catch (Throwable ignored) {}
        }
        Object children = fld(obj, "children");
        if (children != null && children.getClass().isArray()) {
            int n = Array.getLength(children);
            for (int i = 0; i < n; i++) {
                Object child = Array.get(children, i);
                if (child != null && seenLoop.add(new Integer(System.identityHashCode(child)))) loops.add(child);
            }
        }
    }

    private static void scanEventLoop(
            Object loop, List acceptors, Set seenAcc, List childChannels, Set seenChild, List loops, Set seenLoop) {
        List selectors = new ArrayList();
        Set seenSelector = new HashSet();
        addSelector(fld(loop, "unwrappedSelector"), selectors, seenSelector);
        Object ioHandler = fld(loop, "ioHandler");
        if (ioHandler != null) {
            addSelector(fld(ioHandler, "unwrappedSelector"), selectors, seenSelector);
            addSelector(fld(ioHandler, "selector"), selectors, seenSelector);
        }
        addSelector(fld(loop, "selector"), selectors, seenSelector);
        for (int s = 0; s < selectors.size(); s++) {
            Object sel = selectors.get(s);
            Object keys = (sel instanceof Selector) ? safeSelectorKeys((Selector) sel) : null;
            if (!(keys instanceof Collection)) keys = fld(sel, "keys");
            if (!(keys instanceof Collection)) keys = inv0(sel, "keys");
            if (keys instanceof Collection) {
                try {
                    Object[] arr = ((Collection) keys).toArray();
                    for (int k = 0; k < arr.length; k++) {
                        if (arr[k] instanceof SelectionKey) {
                            Object channel = resolveSelectionChannel(((SelectionKey) arr[k]).attachment());
                            harvestChannel(channel, acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }
        Object chMap = fld(loop, "channels");
        if (chMap != null) {
            Object vals = inv0(chMap, "values");
            if (vals instanceof Collection) {
                try {
                    Object[] arr = ((Collection) vals).toArray();
                    for (int k = 0; k < arr.length; k++) {
                        harvestChannel(arr[k], acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
                    }
                } catch (Throwable ignored) {}
            } else {
                Object rawArr = fld(chMap, "values");
                if (rawArr != null && rawArr.getClass().isArray()) {
                    int n = Array.getLength(rawArr);
                    for (int k = 0; k < n; k++) {
                        harvestChannel(Array.get(rawArr, k), acceptors, seenAcc, childChannels, seenChild, loops, seenLoop);
                    }
                }
            }
        }
    }

    private static void addSelector(Object selector, List selectors, Set seen) {
        if (selector == null || !seen.add(new Integer(System.identityHashCode(selector)))) return;
        selectors.add(selector);
    }

    private static Object resolveSelectionChannel(Object attachment) {
        if (attachment == null) return null;
        if (hasInterface(attachment.getClass(), "io.netty.channel.Channel")) return attachment;
        Object handle = fld(attachment, "handle");
        if (handle == null) return null;
        Object current = handle;
        for (int depth = 0; current != null && depth < 8; depth++) {
            if (hasInterface(current.getClass(), "io.netty.channel.Channel")) return current;
            Object channel = inv0(current, "channel");
            if (channel != null && hasInterface(channel.getClass(), "io.netty.channel.Channel")) return channel;
            Object next = fld(current, "this$0");
            if (next == null) next = fld(current, "channel");
            if (next == null || next == current) return null;
            current = next;
        }
        return null;
    }

    private static Object safeSelectorKeys(Selector sel) {
        try { return sel.keys(); } catch (Throwable ignored) { return null; }
    }

    private static Object extractEventLoop(Thread t) {
        Object tl = fld(t, "threadLocalMap");
        String tn = t.getName();
        String cn = t.getClass().getName();
        boolean likelyNetty = (tl != null) || cn.indexOf("FastThreadLocalThread") >= 0
                || (tn != null && (tn.indexOf("EventLoop") >= 0 || tn.indexOf("nioEventLoop") >= 0
                || tn.indexOf("epollEventLoop") >= 0 || tn.indexOf("reactor-http") >= 0));
        if (!likelyNetty) return null;
        Object target = fld(t, "target");
        if (target == null) target = unsafeFld(t, "target");
        if (target != null) {
            Object run = fld(target, "runnable");
            if (run == null) run = target;
            Object ev = fld(run, "val$eventExecutor");
            if (ev == null) ev = fld(run, "this$0");
            if (ev == null) {
                Field[] fs = run.getClass().getDeclaredFields();
                for (int i = 0; i < fs.length; i++) {
                    try {
                        fs[i].setAccessible(true);
                        Object cand = fs[i].get(run);
                        if (cand != null && cand.getClass().getName().indexOf("EventLoop") >= 0) { ev = cand; break; }
                    } catch (Throwable ignored) {}
                }
            }
            if (ev != null && ev.getClass().getName().indexOf("EventLoop") >= 0) return ev;
        }
        return null;
    }

    private static void harvestChannel(
            Object ch, List acceptors, Set seenAcc, List childChannels, Set seenChild, List loops, Set seenLoop) {
        if (ch == null || !hasInterface(ch.getClass(), "io.netty.channel.Channel")) return;
        enqueueEventLoopOrGroup(inv0(ch, "eventLoop"), loops, seenLoop);
        Object pipe = inv0(ch, "pipeline");
        if (pipe == null) pipe = fld(ch, "pipeline");
        if (pipe == null) return;

        List handlers = collectPipelineEntries(pipe);
        boolean isServer = hasInterface(ch.getClass(), "io.netty.channel.ServerChannel");
        for (int i = 0; i < handlers.size(); i++) {
            Object[] pair = (Object[]) handlers.get(i);
            Object h = pair[1];
            if (h != null && h.getClass().getName().indexOf("ServerBootstrapAcceptor") >= 0) {
                isServer = true;
                if (seenAcc.add(new Integer(System.identityHashCode(h)))) acceptors.add(h);
                enqueueEventLoopOrGroup(fld(h, "childGroup"), loops, seenLoop);
            }
        }
        if (!isServer && seenChild.add(new Integer(System.identityHashCode(ch)))) {
            childChannels.add(ch);
        }
    }

    private static List collectPipelineEntries(Object pipe) {
        List out = new ArrayList();
        Object cur = fld(pipe, "head");
        Object tail = fld(pipe, "tail");
        int guard = 0;
        while (cur != null && cur != tail && guard++ < 128) {
            Object next = fld(cur, "next");
            if (next == null || next == tail) break;
            String hn = str(inv0(next, "name"));
            if (hn.length() == 0) hn = str(fld(next, "name"));
            Object h = inv0(next, "handler");
            if (h == null) h = fld(next, "handler");
            if (h != null) out.add(new Object[]{hn, h});
            cur = next;
        }
        if (out.isEmpty()) {
            Object map = inv0(pipe, "toMap");
            if (map instanceof Map) {
                for (Iterator it = ((Map) map).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    if (e.getValue() != null) out.add(new Object[]{str(e.getKey()), e.getValue()});
                }
            }
        }
        return out;
    }

    private static void handleRemove(Map args, Map out, List serverConfigs, List acceptors, List childChannels, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        if (!"netty_handler".equals(type)) {
            putErr(out, "invalid_type", "Unsupported Netty component type: " + type);
            return;
        }
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        String[] err = new String[2];
        boolean removed = false;

        for (int i = 0; i < serverConfigs.size(); i++) {
            Object cfg = serverConfigs.get(i);
            Object doci = fld(cfg, "doOnChannelInit");
            if (doci == null) continue;
            boolean[] removedState = new boolean[1];
            boolean[] refused = new boolean[1];
            String[] refusedClass = new String[1];
            Object updated = removeConfigurer(doci, name, clsName, force, active, removedState, refused, refusedClass);
            if (refused[0]) {
                putErr(out, "cannot_remove_active_endpoint", "Refusing to remove active Netty ChannelPipelineConfigurer without force=true: " + refusedClass[0]);
                return;
            }
            if (removedState[0]) removed = true;
            if (updated != doci) {
                setFld(cfg, "doOnChannelInit", updated);
            }
        }

        for (int i = 0; i < acceptors.size(); i++) {
            Object acc = acceptors.get(i);
            Object ch = fld(acc, "childHandler");
            if (ch == null) continue;
            Object orig = findWrappedChildHandler(ch);
            Class hc = findInjectedHandlerClass(ch);
            String hName = str(fld(ch, "handlerName"));
            if (hName.length() == 0) hName = "childHandler#" + i;
            String cn = hc != null ? hc.getName() : ch.getClass().getName();
            String ic = ch.getClass().getName();
            if (orig != null && matches(name, clsName, hName, cn, ic)) {
                if (!force && isActive(cn, ic, active)) {
                    putErr(out, "cannot_remove_active_endpoint", "Refusing to remove active Netty acceptor initializer without force=true: " + cn);
                    return;
                }
                setFld(acc, "childHandler", orig);
                removed = true;
            }
        }

        for (int i = 0; i < childChannels.size(); i++) {
            Object pipe = inv0(childChannels.get(i), "pipeline");
            if (pipe == null) continue;
            List entries = collectPipelineEntries(pipe);
            for (int j = 0; j < entries.size(); j++) {
                Object[] pair = (Object[]) entries.get(j);
                String hn = (String) pair[0];
                Object h = pair[1];
                String cn = h.getClass().getName();
                if (matches(name, clsName, hn, cn, cn)) {
                    if (!force && isActive(cn, cn, active)) {
                        putErr(out, "cannot_remove_active_endpoint", "Refusing to remove active Netty pipeline handler without force=true: " + hn);
                        return;
                    }
                    inv1ByName(pipe, "remove", h);
                    removed = true;
                }
            }
        }

        if (!removed) {
            putErr(out, err[0] != null ? err[0] : "component_not_found", err[1] != null ? err[1] : "Target netty_handler not found");
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(serverConfigs, acceptors, childChannels, true, true, active)));
    }

    private static Object emptyChannelConfigurer(ClassLoader cl) {
        try {
            Class c = Class.forName("reactor.netty.ChannelPipelineConfigurer", false, cl);
            try {
                return c.getMethod("emptyConfigurer", new Class[0]).invoke(null, new Object[0]);
            } catch (NoSuchMethodException unavailable) {
                return c.getMethod("emptyUpdate", new Class[0]).invoke(null, new Object[0]);
            }
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object removeConfigurer(
            Object node, String name, String clsName, boolean force, Set active,
            boolean[] removed, boolean[] refused, String[] refusedClass) {
        Object[] children = compositeChildren(node);
        if (children != null) {
            Object array = fld(node, "configurers");
            int length = Array.getLength(array);
            for (int i = 0; i < length; i++) {
                Object child = Array.get(array, i);
                Object updated = removeConfigurer(child, name, clsName, force, active, removed, refused, refusedClass);
                if (refused[0]) return node;
                if (updated != child) Array.set(array, i, updated);
            }
            return node;
        }
        Object[] info = describeConfigurer(node);
        if (info == null) return node;
        String compName = (String) info[0];
        String cn = (String) info[1];
        String ic = (String) info[2];
        if (!matches(name, clsName, compName, cn, ic)) return node;
        if (!force && isActive(cn, ic, active)) {
            refused[0] = true;
            refusedClass[0] = cn;
            return node;
        }
        removed[0] = true;
        return emptyChannelConfigurer(node.getClass().getClassLoader());
    }

    private static String buildSnapshot(List serverConfigs, List acceptors, List childChannels, boolean includeRemoved, boolean removed, Set active) {
        String info = detectNettyVersion(acceptors, childChannels);
        StringBuilder compJson = new StringBuilder(4096);
        int[] cnt = new int[]{0};
        Set emitted = new HashSet();
        int order = 0;

        for (int i = 0; i < serverConfigs.size(); i++) {
            Object doci = fld(serverConfigs.get(i), "doOnChannelInit");
            if (doci == null) continue;
            List configurers = new ArrayList();
            collectConfigurers(doci, configurers, new HashSet());
            for (int j = 0; j < configurers.size(); j++) {
                Object[] desc = (Object[]) configurers.get(j);
                String compName = (String) desc[0];
                String cn = (String) desc[1];
                String ic = (String) desc[2];
                Class tc = (Class) desc[3];
                if (!emitted.add("connector|" + compName + "|" + cn)) continue;
                appendComp(compJson, cnt, "netty_handler", "/", "connector", compName, cn, ic, order++, true, tc, active);
            }
        }

        for (int i = 0; i < acceptors.size(); i++) {
            Object ch = fld(acceptors.get(i), "childHandler");
            if (ch == null) continue;
            Object orig = findWrappedChildHandler(ch);
            Class hc = findInjectedHandlerClass(ch);
            if (orig != null || hc != null) {
                String hName = str(fld(ch, "handlerName"));
                if (hName.length() == 0) hName = "childHandler#" + i;
                Class tc = hc != null ? hc : ch.getClass();
                String cn = tc.getName();
                String ic = ch.getClass().getName();
                if (emitted.add("connector|" + hName + "|" + cn)) {
                    appendComp(compJson, cnt, "netty_handler", "/", "connector", hName, cn, ic, order++, false, tc, active);
                }
                if (orig != null) {
                    Class oc = orig.getClass();
                    if (emitted.add("connector|childInitializer|" + oc.getName())) {
                        appendComp(compJson, cnt, "netty_handler", "/", "connector", "childInitializer", oc.getName(), oc.getName(), order++, true, oc, active);
                    }
                }
            } else {
                Class cc = ch.getClass();
                if (emitted.add("connector|childInitializer|" + cc.getName())) {
                    appendComp(compJson, cnt, "netty_handler", "/", "connector", "childInitializer", cc.getName(), cc.getName(), order++, true, cc, active);
                }
            }
        }

        for (int i = 0; i < childChannels.size(); i++) {
            Object pipe = inv0(childChannels.get(i), "pipeline");
            if (pipe == null) continue;
            List entries = collectPipelineEntries(pipe);
            for (int j = 0; j < entries.size(); j++) {
                Object[] pair = (Object[]) entries.get(j);
                String hn = (String) pair[0];
                Object h = pair[1];
                Class hc = h.getClass();
                String cn = hc.getName();
                if (!emitted.add("pipeline|" + hn + "|" + cn)) continue;
                appendComp(compJson, cnt, "netty_handler", "/", "pipeline", hn, cn, cn, order++, true, hc, active);
            }
        }

        String disp = hasClass("com.xxl.job.core.server.EmbedServer") ? "XXL-Job EmbedServer" : "Netty Server";
        StringBuilder sb = new StringBuilder(compJson.length() + 256);
        sb.append("{\"container_type\":\"netty\",\"server_info\":").append(js(info));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":").append(js(disp)).append("}]");
        sb.append(",\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static void collectConfigurers(Object node, List out, Set seen) {
        if (node == null || !seen.add(new Integer(System.identityHashCode(node)))) return;
        Object[] children = compositeChildren(node);
        if (children != null) {
            for (int i = 0; i < children.length; i++) collectConfigurers(children[i], out, seen);
            return;
        }
        Object[] desc = describeConfigurer(node);
        if (desc != null) out.add(desc);
    }

    private static Object[] compositeChildren(Object node) {
        if (node == null || node.getClass().getName().indexOf("CompositeChannelPipelineConfigurer") < 0) return null;
        Object array = fld(node, "configurers");
        if (array == null || !array.getClass().isArray()) return null;
        int length = Array.getLength(array);
        Object[] children = new Object[length];
        for (int i = 0; i < length; i++) children[i] = Array.get(array, i);
        return children;
    }

    private static Object[] describeConfigurer(Object doci) {
        String rawCn = doci.getClass().getName();
        if (rawCn.indexOf("ChannelPipelineConfigurer$") >= 0 && rawCn.indexOf("Lambda") >= 0) return null;
        if (Proxy.isProxyClass(doci.getClass())) {
            InvocationHandler ih = Proxy.getInvocationHandler(doci);
            Class hc = ih != null ? findInjectedHandlerClass(ih) : null;
            Class tc = hc != null ? hc : (ih != null ? ih.getClass() : doci.getClass());
            String cn = tc.getName();
            String ic = ih != null ? ih.getClass().getName() : rawCn;
            return new Object[]{"doOnChannelInit", cn, ic, tc};
        }
        if (rawCn.startsWith("reactor.netty.ChannelPipelineConfigurer")) return null;
        Class hc = findInjectedHandlerClass(doci);
        Class tc = hc != null ? hc : doci.getClass();
        return new Object[]{"doOnChannelInit", tc.getName(), rawCn, tc};
    }

    private static Class findInjectedHandlerClass(Object holder) {
        if (holder == null) return null;
        Object raw = fld(holder, "handlerClass");
        if (!(raw instanceof Class)) raw = staticFld(holder.getClass(), "handlerClass");
        if (raw instanceof Class) return (Class) raw;
        String hcn = holder.getClass().getName();
        if (hcn.startsWith("io.netty.") || hcn.startsWith("reactor.") || hcn.startsWith("org.springframework.boot.")) return null;
        Class cur = holder.getClass();
        while (cur != null && cur != Object.class && !cur.getName().startsWith("io.netty.")) {
            Field[] fs = cur.getDeclaredFields();
            for (int i = 0; i < fs.length; i++) {
                if (fs[i].getType() != Class.class) continue;
                try {
                    Object v = readField(fs[i], holder);
                    if (v instanceof Class && hasInterface((Class) v, "io.netty.channel.ChannelHandler")) {
                        return (Class) v;
                    }
                } catch (Throwable ignored) {}
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Object findWrappedChildHandler(Object holder) {
        if (holder == null) return null;
        Object orig = fld(holder, "originalChildHandler");
        if (orig == null) orig = staticFld(holder.getClass(), "originalChildHandler");
        if (orig == null) orig = fld(holder, "childHandler");
        if (orig != null) return orig;
        String hcn = holder.getClass().getName();
        if (hcn.startsWith("io.netty.") || hcn.startsWith("reactor.") || hcn.startsWith("org.springframework.boot.")) return null;
        Class cur = holder.getClass();
        while (cur != null && cur != Object.class && !cur.getName().startsWith("io.netty.")) {
            Field[] fs = cur.getDeclaredFields();
            for (int i = 0; i < fs.length; i++) {
                if (fs[i].getType().isPrimitive() || fs[i].getType() == Class.class || fs[i].getType() == String.class) continue;
                try {
                    Object v = readField(fs[i], holder);
                    if (v != null && v != holder && hasInterface(v.getClass(), "io.netty.channel.ChannelHandler")) {
                        return v;
                    }
                } catch (Throwable ignored) {}
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static String detectNettyVersion(List acceptors, List childChannels) {
        ClassLoader cl = !acceptors.isEmpty() ? acceptors.get(0).getClass().getClassLoader()
                : (!childChannels.isEmpty() ? childChannels.get(0).getClass().getClassLoader() : NettyContainerPlugin.class.getClassLoader());
        try {
            Class vCls = Class.forName("io.netty.util.Version", false, cl);
            Object map = vCls.getMethod("identify", new Class[]{ClassLoader.class}).invoke(null, new Object[]{cl});
            if (map instanceof Map && !((Map) map).isEmpty()) {
                Object first = ((Map) map).values().iterator().next();
                String av = str(inv0(first, "artifactVersion"));
                if (av.length() > 0) return "Netty/" + av;
            }
        } catch (Throwable ignored) {}
        return "Netty";
    }

    private static void appendComp(
            StringBuilder sb, int[] cnt, String type, String ctxPath, String scope,
            String name, String clsName, String instCls, int order, boolean declared, Class targetCls, Set active) {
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
        String selfName = NettyContainerPlugin.class.getName();
        ClassLoader pl = NettyContainerPlugin.class.getClassLoader();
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

    private static boolean hasClass(String name) {
        try { Class.forName(name, false, Thread.currentThread().getContextClassLoader()); return true; }
        catch (Throwable t) { try { Class.forName(name); return true; } catch (Throwable t2) { return false; } }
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
            try {
                Field f = cur.getDeclaredField(name);
                return readField(f, target);
            } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Object staticFld(Class cls, String name) {
        if (cls == null) return null;
        try { return readField(cls.getDeclaredField(name), null); }
        catch (Throwable ignored) { return null; }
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

    private static void setFld(Object target, String name, Object val) {
        if (target == null) return;
        Class cur = target.getClass();
        while (cur != null) {
            try { Field f = cur.getDeclaredField(name); f.setAccessible(true); f.set(target, val); return; } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
    }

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
