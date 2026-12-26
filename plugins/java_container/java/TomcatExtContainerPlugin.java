import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class TomcatExtContainerPlugin {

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
            List services = discoverServices();
            if (services.isEmpty()) {
                putErr(out, "container_not_detected", "No active Tomcat StandardService detected");
                return;
            }
            Set active = captureActive();
            if ("list".equals(op)) {
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(services, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, services, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverServices() {
        List out = new ArrayList();
        Set seen = new HashSet();
        collectFromLoader(Thread.currentThread().getContextClassLoader(), out, seen);
        collectFromLoader(TomcatExtContainerPlugin.class.getClassLoader(), out, seen);
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            try { collectFromLoader(t.getContextClassLoader(), out, seen); } catch (Throwable ignored) {}
            Object target = fld(t, "target");
            if (target == null) target = fld(t, "runnable");
            Object outer = target != null ? fld(target, "this$0") : null;
            collectServiceFromNode(outer, out, seen);
        }
        return out;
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
            Object ctx = res != null ? inv0(res, "getContext") : null;
            if (ctx == null && res != null) ctx = fld(res, "context");
            if (ctx == null) ctx = inv0(cl, "getContext");
            if (ctx == null) ctx = fld(cl, "context");
            collectServiceFromNode(ctx, out, seen);
            ClassLoader p = cl.getParent();
            if (p != null && !visited.contains(p)) q.add(p);
        }
    }

    private static void collectServiceFromNode(Object node, List out, Set seen) {
        Object cur = node;
        int depth = 0;
        while (cur != null && depth++ < 8) {
            String cn = cur.getClass().getName();
            if (cn.endsWith("StandardService") || hasInterface(cur.getClass(), "org.apache.catalina.Service")) {
                addUnique(cur, out, seen);
                return;
            }
            if (cn.endsWith("StandardServer")) {
                List svcs = toObjList(inv0(cur, "findServices"));
                for (int i = 0; i < svcs.size(); i++) addUnique(svcs.get(i), out, seen);
                return;
            }
            if (cn.indexOf("Protocol") >= 0 || cn.indexOf("Endpoint") >= 0) {
                Object handler = fld(cur, "handler");
                Object proto = handler != null ? fld(handler, "proto") : null;
                if (proto != null) {
                    addUnique(proto, out, seen);
                    return;
                }
            }
            Object next = inv0(cur, "getParent");
            if (next == null) next = inv0(cur, "getService");
            if (next == cur) break;
            cur = next;
        }
    }

    private static void handleRemove(Map args, Map out, List services, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));
        if (!"upgrade".equals(type)) {
            putErr(out, "invalid_type", "Unsupported tomcat_ext component type: " + type);
            return;
        }
        String[] err = new String[2];
        boolean removed = removeUpgrade(services, name, clsName, force, active, err);
        if (!removed) {
            putErr(out, err[0] != null ? err[0] : "component_not_found",
                    err[1] != null ? err[1] : ("Target upgrade protocol not found"));
            return;
        }
        out.put("ok", "1");
        out.put("z", "0");
        out.put("removed", "1");
        out.put("d", utf8(buildSnapshot(services, true, true, active)));
    }

    private static boolean removeUpgrade(List services, String name, String clsName, boolean force, Set active, String[] err) {
        List protocols = collectProtocols(services);
        for (int i = 0; i < protocols.size(); i++) {
            Object proto = protocols.get(i);
            Object mapObj = fld(proto, "httpUpgradeProtocols");
            if (mapObj instanceof Map) {
                Map map = (Map) mapObj;
                List keys = new ArrayList(map.keySet());
                for (int k = 0; k < keys.size(); k++) {
                    Object key = keys.get(k);
                    Object val = map.get(key);
                    if (val == null) continue;
                    String kn = String.valueOf(key);
                    String vc = val.getClass().getName();
                    if (!matches(name, clsName, kn, vc, vc)) continue;
                    if (!force && isActive(vc, vc, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active upgrade protocol without force=true";
                        return false;
                    }
                    map.remove(key);
                    Object neg = fld(proto, "negotiatedProtocols");
                    if (neg instanceof Map) ((Map) neg).values().remove(val);
                    Object upgs = fld(proto, "upgradeProtocols");
                    if (upgs instanceof List) ((List) upgs).remove(val);
                    return true;
                }
            }
            Object upgsObj = fld(proto, "upgradeProtocols");
            if (upgsObj instanceof List) {
                List upgs = (List) upgsObj;
                for (int u = 0; u < upgs.size(); u++) {
                    Object val = upgs.get(u);
                    if (val == null) continue;
                    String vc = val.getClass().getName();
                    if (!matches(name, clsName, simpleName(vc) + "#" + u, vc, vc)) continue;
                    if (!force && isActive(vc, vc, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active upgrade protocol without force=true";
                        return false;
                    }
                    upgs.remove(u);
                    return true;
                }
            }
        }
        return false;
    }

    private static String buildSnapshot(List services, boolean includeRemoved, boolean removed, Set active) {
        StringBuilder compJson = new StringBuilder(2048);
        int[] compCount = new int[]{0};
        List protocols = collectProtocols(services);
        Set seenProtocols = new HashSet();
        for (int i = 0; i < protocols.size(); i++) {
            Object proto = protocols.get(i);
            if (proto == null || !seenProtocols.add(new Integer(System.identityHashCode(proto)))) continue;
            Set seenInstances = new HashSet();
            int idx = 0;
            Object mapObj = fld(proto, "httpUpgradeProtocols");
            if (mapObj instanceof Map) {
                Map map = (Map) mapObj;
                for (Iterator it = map.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    Object val = e.getValue();
                    if (val == null || !seenInstances.add(new Integer(System.identityHashCode(val)))) continue;
                    String kn = e.getKey() != null ? String.valueOf(e.getKey()) : simpleName(val.getClass().getName());
                    Class vc = val.getClass();
                    String vcn = vc.getName();
                    appendComp(compJson, compCount, "upgrade", "/", "connector", kn, vcn, vcn, idx++, vc, active);
                }
            }
            Object upgsObj = fld(proto, "upgradeProtocols");
            if (upgsObj instanceof List) {
                List upgs = (List) upgsObj;
                for (int u = 0; u < upgs.size(); u++) {
                    Object val = upgs.get(u);
                    if (val == null || !seenInstances.add(new Integer(System.identityHashCode(val)))) continue;
                    Class vc = val.getClass();
                    String vcn = vc.getName();
                    appendComp(compJson, compCount, "upgrade", "/", "connector", simpleName(vcn) + "#" + u, vcn, vcn, idx++, vc, active);
                }
            }
        }
        StringBuilder sb = new StringBuilder(compJson.length() + 256);
        sb.append("{\"container_type\":\"tomcat_ext\",\"server_info\":\"Tomcat Upgrade\"");
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":\"tomcat_ext\"}],\"components\":[")
                .append(compJson).append("]}");
        return sb.toString();
    }

    private static List collectProtocols(List services) {
        List out = new ArrayList();
        for (int i = 0; i < services.size(); i++) {
            Object s = services.get(i);
            if (s == null) continue;
            if (hasInterface(s.getClass(), "org.apache.coyote.ProtocolHandler")) {
                out.add(s);
                continue;
            }
            List conns = toObjList(inv0(s, "findConnectors"));
            for (int c = 0; c < conns.size(); c++) {
                Object p = inv0(conns.get(c), "getProtocolHandler");
                if (p != null) out.add(p);
            }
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

    private static String simpleName(String fqcn) {
        int idx = fqcn.lastIndexOf('.');
        return idx >= 0 ? fqcn.substring(idx + 1) : fqcn;
    }

    private static boolean matches(String tName, String tCls, String name, String cls, String inst) {
        boolean nm = tName.length() == 0 || tName.equals(name);
        boolean cm = tCls.length() == 0 || tCls.equals(cls) || tCls.equals(inst);
        return (tName.length() > 0 || tCls.length() > 0) && nm && cm;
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

    private static List toObjList(Object o) {
        List out = new ArrayList();
        if (o == null) return out;
        if (o instanceof List) out.addAll((List) o);
        else if (o instanceof Iterable) {
            for (Iterator it = ((Iterable) o).iterator(); it.hasNext();) out.add(it.next());
        } else if (o.getClass().isArray()) {
            int n = Array.getLength(o);
            for (int i = 0; i < n; i++) out.add(Array.get(o, i));
        }
        return out;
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
