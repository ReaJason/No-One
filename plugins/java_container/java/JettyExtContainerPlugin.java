import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class JettyExtContainerPlugin {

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
            List servers = discoverServers();
            if (servers.isEmpty()) {
                putErr(out, "container_not_detected", "No active Jetty Server or Handler detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(servers, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, servers, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverServers() {
        List out = new ArrayList();
        Set seen = new HashSet();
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
                Class c = Class.forName(ctxClasses[i], false, cl);
                Object sc = c.getMethod("getCurrentContext", new Class[0]).invoke(null, new Object[0]);
                if (sc != null) {
                    Object ch = inv0(sc, "getContextHandler");
                    if (ch == null) ch = fld(sc, "this$0");
                    collectJettyNode(ch != null ? ch : sc, out, seen);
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
                Class hc = Class.forName(connClasses[i], false, cl);
                Object conn = hc.getMethod("getCurrentConnection", new Class[0]).invoke(null, new Object[0]);
                if (conn != null) collectJettyNode(conn, out, seen);
            } catch (Throwable ignored) {}
        }
        collectFromLoader(cl, out, seen);
        collectFromLoader(JettyExtContainerPlugin.class.getClassLoader(), out, seen);
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { collectFromLoader(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
            Object target = fld(t, "target");
            if (target == null) target = fld(t, "runnable");
            if (target != null) {
                collectJettyNode(target, out, seen);
                Object outer = fld(target, "this$0");
                collectJettyNode(outer, out, seen);
            }
            scanThreadLocals(t, "threadLocals", out, seen);
            scanThreadLocals(t, "inheritableThreadLocals", out, seen);
        }
        return out;
    }

    private static void scanThreadLocals(Thread t, String fieldName, List out, Set seen) {
        try {
            Object map = fld(t, fieldName);
            Object tbl = map != null ? fld(map, "table") : null;
            if (tbl == null || !tbl.getClass().isArray()) return;
            int n = Array.getLength(tbl);
            for (int i = 0; i < n; i++) {
                Object entry = Array.get(tbl, i);
                if (entry == null) continue;
                Object val = fld(entry, "value");
                if (val == null) continue;
                String cn = val.getClass().getName();
                if (cn.indexOf("jetty") >= 0) {
                    collectJettyNode(val, out, seen);
                    Object conn = inv0(val, "getConnector");
                    if (conn != null) collectJettyNode(conn, out, seen);
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void collectFromLoader(ClassLoader start, List out, Set seen) {
        if (start == null) return;
        List q = new ArrayList();
        Set visited = new HashSet();
        q.add(start);
        for (int idx = 0; idx < q.size(); idx++) {
            ClassLoader cl = (ClassLoader) q.get(idx);
            if (cl == null || !visited.add(cl)) continue;
            Object ctx = fld(cl, "_context");
            if (ctx != null) collectJettyNode(ctx, out, seen);
            ClassLoader p = cl.getParent();
            if (p != null && !visited.contains(p)) q.add(p);
        }
    }

    private static void collectJettyNode(Object node, List out, Set seen) {
        Object cur = node;
        int depth = 0;
        while (cur != null && depth++ < 10) {
            if (hasInterface(cur.getClass(), "org.eclipse.jetty.server.Handler")
                    || hasInterface(cur.getClass(), "org.eclipse.jetty.server.HandlerContainer")
                    || cur.getClass().getName().endsWith(".Server")) {
                Object srv = inv0(cur, "getServer");
                if (srv != null && srv != cur) {
                    cur = srv;
                    continue;
                }
                addUnique(cur, out, seen);
                return;
            }
            Object next = inv0(cur, "getServer");
            if (next == null) next = fld(cur, "_server");
            if (next == null) next = inv0(cur, "getConnector");
            if (next == null) next = fld(cur, "_connector");
            if (next == null) next = inv0(cur, "getHttpChannel");
            if (next == null) next = fld(cur, "_channel");
            if (next == null) next = fld(cur, "_selectorManager");
            if (next == null) next = fld(cur, "_producer");
            if (next == null) next = inv0(cur, "getContextHandler");
            if (next == null) next = fld(cur, "this$0");
            if (next == null) next = fld(cur, "val$selector");
            if (next == null) {
                Object listeners = fld(cur, "_listeners");
                if (listeners instanceof List) {
                    List ls = (List) listeners;
                    for (int i = 0; i < ls.size(); i++) {
                        Object item = ls.get(i);
                        if (item != null && item != cur) collectJettyNode(item, out, seen);
                    }
                }
            }
            if (next == cur) break;
            cur = next;
        }
    }

    private static void handleRemove(Map args, Map out, List servers, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));
        if (!"handler".equals(type)) {
            putErr(out, "invalid_type", "Unsupported jetty_ext component type: " + type);
            return;
        }
        String[] err = new String[2];
        if (!removeHandler(servers, name, clsName, force, active, err)) {
            putErr(out, err[0] != null ? err[0] : "component_not_found",
                    err[1] != null ? err[1] : ("Target Jetty Handler not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(servers, true, true, active)));
    }

    private static boolean removeHandler(List servers, String name, String clsName, boolean force, Set active, String[] err) {
        for (int i = 0; i < servers.size(); i++) {
            Object server = servers.get(i);
            Object current = inv0(server, "getHandler");
            if (current == null) current = fld(server, "_handler");
            if (current != null && matches(name, clsName, simpleName(current.getClass().getName()) + "#0",
                    current.getClass().getName(), current.getClass().getName())) {
                if (!force && isActive(current.getClass().getName(), current.getClass().getName(), active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Jetty handler without force=true";
                    return false;
                }
                Object next = fld(current, "nextHandler");
                if (next == null) next = inv0(current, "getHandler");
                setHandlerOn(server, next);
                return true;
            }
            if (removeFromWrapperChain(current, name, clsName, force, active, err)) {
                return true;
            }
            if (removeFromCollection(server, name, clsName, force, active, err)) {
                return true;
            }
        }
        return false;
    }

    private static boolean removeFromWrapperChain(Object head, String name, String clsName, boolean force, Set active, String[] err) {
        Object cur = head;
        int idx = 1;
        while (cur != null && idx < 64) {
            Object next = fld(cur, "nextHandler");
            if (next == null) next = inv0(cur, "getHandler");
            if (next == null) break;
            String ncn = next.getClass().getName();
            if (matches(name, clsName, simpleName(ncn) + "#" + idx, ncn, ncn)) {
                if (!force && isActive(ncn, ncn, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Jetty handler without force=true";
                    return false;
                }
                Object afterNext = fld(next, "nextHandler");
                if (afterNext == null) afterNext = inv0(next, "getHandler");
                setFieldOrHandler(cur, afterNext);
                return true;
            }
            cur = next;
            idx++;
        }
        return false;
    }

    private static boolean removeFromCollection(Object container, String name, String clsName, boolean force, Set active, String[] err) {
        Object[] arr = toArrayObj(inv0(container, "getHandlers"));
        if (arr == null) return false;
        for (int i = 0; i < arr.length; i++) {
            Object h = arr[i];
            if (h == null) continue;
            String hcn = h.getClass().getName();
            if (matches(name, clsName, simpleName(hcn) + "#" + i, hcn, hcn)) {
                if (!force && isActive(hcn, hcn, active)) {
                    err[0] = "cannot_remove_active_endpoint";
                    err[1] = "Refusing to remove active Jetty handler without force=true";
                    return false;
                }
                try {
                    Method rm = container.getClass().getMethod("removeHandler",
                            new Class[]{Class.forName("org.eclipse.jetty.server.Handler", false, container.getClass().getClassLoader())});
                    rm.invoke(container, new Object[]{h});
                    return true;
                } catch (Throwable ignored) {}
            }
            if (removeFromCollection(h, name, clsName, force, active, err)) return true;
        }
        return false;
    }

    private static void setHandlerOn(Object target, Object next) {
        if (target == null) return;
        try {
            Class hCls = Class.forName("org.eclipse.jetty.server.Handler", false, target.getClass().getClassLoader());
            Method m = target.getClass().getMethod("setHandler", new Class[]{hCls});
            m.invoke(target, new Object[]{next});
            return;
        } catch (Throwable ignored) {}
        setFld(target, "_handler", next);
    }

    private static void setFieldOrHandler(Object target, Object next) {
        if (setFld(target, "nextHandler", next)) return;
        setHandlerOn(target, next);
    }

    private static String buildSnapshot(List servers, boolean includeRemoved, boolean removed, Set active) {
        StringBuilder compJson = new StringBuilder(2048);
        int[] compCount = new int[]{0};
        Set visited = new HashSet();
        for (int i = 0; i < servers.size(); i++) {
            Object server = servers.get(i);
            Object root = inv0(server, "getHandler");
            if (root == null) root = fld(server, "_handler");
            walkHandlers(root, "server", compJson, compCount, visited, active);
        }
        StringBuilder sb = new StringBuilder(compJson.length() + 256);
        sb.append("{\"container_type\":\"jetty_ext\",\"server_info\":\"Jetty Handler\"");
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":\"jetty_ext\"}],\"components\":[")
                .append(compJson).append("]}");
        return sb.toString();
    }

    private static void walkHandlers(Object h, String scope, StringBuilder sb, int[] cnt, Set visited, Set active) {
        if (h == null || !visited.add(new Integer(System.identityHashCode(h)))) return;
        Class hc = h.getClass();
        String cn = hc.getName();
        int idx = cnt[0];
        appendComp(sb, cnt, "handler", "/", scope, simpleName(cn) + "#" + idx, cn, cn, idx, hc, active);
        Object next = fld(h, "nextHandler");
        if (next != null) walkHandlers(next, scope, sb, cnt, visited, active);
        Object wrapped = inv0(h, "getHandler");
        if (wrapped != null && wrapped != next) walkHandlers(wrapped, scope, sb, cnt, visited, active);
        Object[] arr = toArrayObj(inv0(h, "getHandlers"));
        if (arr != null) {
            for (int i = 0; i < arr.length; i++) walkHandlers(arr[i], scope, sb, cnt, visited, active);
        }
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

    private static Object[] toArrayObj(Object o) {
        if (o == null) return null;
        if (o instanceof Object[]) return (Object[]) o;
        if (o.getClass().isArray()) {
            int n = Array.getLength(o);
            Object[] arr = new Object[n];
            for (int i = 0; i < n; i++) arr[i] = Array.get(o, i);
            return arr;
        }
        return null;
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

    private static String simpleName(String fqcn) {
        int idx = fqcn.lastIndexOf('.');
        return idx >= 0 ? fqcn.substring(idx + 1) : fqcn;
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

    private static boolean hasInterface(Class c, String target) {
        if (c == null) return false;
        if (target.equals(c.getName())) return true;
        Class[] ifs = c.getInterfaces();
        for (int i = 0; i < ifs.length; i++) {
            if (hasInterface(ifs[i], target)) return true;
        }
        return hasInterface(c.getSuperclass(), target);
    }

    private static void addUnique(Object o, List out, Set seen) {
        if (o != null && seen.add(new Integer(System.identityHashCode(o)))) out.add(o);
    }

    private static Object inv0(Object target, String name) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(name, new Class[0]);
            m.setAccessible(true);
            return m.invoke(target, new Object[0]);
        } catch (Throwable ignored) { return null; }
    }

    private static Object fld(Object target, String name) {
        if (target == null) return null;
        Class c = target.getClass();
        while (c != null && c != Object.class) {
            try {
                Field f = c.getDeclaredField(name);
                f.setAccessible(true);
                return f.get(target);
            } catch (Throwable ignored) { c = c.getSuperclass(); }
        }
        return null;
    }

    private static boolean setFld(Object target, String name, Object val) {
        if (target == null) return false;
        Class c = target.getClass();
        while (c != null && c != Object.class) {
            try {
                Field f = c.getDeclaredField(name);
                f.setAccessible(true);
                f.set(target, val);
                return true;
            } catch (Throwable ignored) { c = c.getSuperclass(); }
        }
        return false;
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

    private static Throwable unwrap(Throwable t) {
        return t.getCause() != null ? t.getCause() : t;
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
