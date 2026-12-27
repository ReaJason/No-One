import java.io.InputStream;
import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.lang.management.ManagementFactory;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Enumeration;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.jar.Attributes;
import java.util.jar.Manifest;

public final class JavaAgentContainerPlugin {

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
            Set active = captureActive();
            List records = discoverAll(active);
            if (records.isEmpty() && !isLayer && "list".equals(op)) {
                putErr(out, "container_not_detected", "No active JVM Agent or bytecode hook detected");
                return;
            }
            if ("list".equals(op)) {
                out.put("ok", "1");
                out.put("z", "0");
                out.put("d", utf8(buildSnapshot(records, false, false, active)));
            } else if ("remove".equals(op)) {
                handleRemove(args, out, records, active);
            } else {
                putErr(out, "invalid_action", "Unsupported action: " + op);
            }
        } catch (Throwable t) {
            Throwable c = unwrap(t);
            putErr(out, "container_error", c.getClass().getName() + ": " + c.getMessage());
        }
    }

    private static List discoverAll(Set active) {
        List out = new ArrayList();
        Set seen = new HashSet();
        List loaders = collectLoaders();
        List instCandidates = new ArrayList();

        for (int l = 0; l < loaders.size(); l++) {
            ClassLoader cl = (ClassLoader) loaders.get(l);
            Enumeration urls;
            try { urls = cl.getResources("META-INF/MANIFEST.MF"); } catch (Throwable t) { continue; }
            while (urls != null && urls.hasMoreElements()) {
                URL u = (URL) urls.nextElement();
                InputStream in = null;
                try {
                    in = u.openStream();
                    Manifest mf = new Manifest(in);
                    Attributes attrs = mf.getMainAttributes();
                    if (attrs == null) continue;
                    String agentClsName = attrs.getValue("Agent-Class");
                    String premainClsName = attrs.getValue("Premain-Class");
                    String entryName = (agentClsName != null && agentClsName.trim().length() > 0)
                            ? agentClsName.trim()
                            : ((premainClsName != null && premainClsName.trim().length() > 0) ? premainClsName.trim() : "");
                    if (entryName.length() == 0) continue;
                    Class agentCls = loadCls(entryName, cl);
                    if (agentCls == null) continue;
                    Instrumentation foundInst = findInstOnClass(agentCls);
                    if (foundInst != null && !instCandidates.contains(foundInst)) instCandidates.add(foundInst);
                    Object[] rec = inspectAgentClass(agentCls, loaders);
                    if (rec != null && seen.add("agent|" + rec[0] + "|" + rec[1])) out.add(rec);
                } catch (Throwable ignored) {
                } finally {
                    if (in != null) { try { in.close(); } catch (Throwable ignored) {} }
                }
            }
        }

        Object[] activeHook = detectActiveHookAdapter(seen);
        if (activeHook != null) out.add(activeHook);

        Instrumentation globalInst = findInstrumentation(null);
        if (globalInst != null && !instCandidates.contains(globalInst)) instCandidates.add(globalInst);
        for (int i = 0; i < instCandidates.size(); i++) {
            discoverTransformers((Instrumentation) instCandidates.get(i), out, seen);
        }
        return out;
    }

    private static void discoverTransformers(Instrumentation inst, List out, Set seen) {
        if (inst == null) return;
        collectManagerTransformers(inst, fldUnsafe(inst, "mTransformerManager"), false, out, seen);
        Object retransformMgr = fldUnsafe(inst, "mRetransfomableTransformerManager");
        if (retransformMgr == null) retransformMgr = fldUnsafe(inst, "mRetransformableTransformerManager");
        collectManagerTransformers(inst, retransformMgr, true, out, seen);
    }

    private static void collectManagerTransformers(Instrumentation inst, Object mgr, boolean retransformable, List out, Set seen) {
        if (mgr == null) return;
        Object listObj = fldUnsafe(mgr, "mTransformerList");
        if (listObj == null || !listObj.getClass().isArray()) return;
        int n = Array.getLength(listObj);
        for (int i = 0; i < n; i++) {
            Object info = Array.get(listObj, i);
            if (info == null) continue;
            Object t = fldUnsafe(info, "mTransformer");
            if (!(t instanceof ClassFileTransformer)) continue;
            Class tCls = t.getClass();
            String cn = tCls.getName();
            String hash = Integer.toHexString(System.identityHashCode(t));
            if (!seen.add("transformer|" + cn + "|" + hash)) continue;
            String shellClsName = str(fld(t, "shellClassName"));
            String primaryCls = shellClsName.length() > 0 && shellClsName.indexOf("{{") < 0 ? shellClsName : cn;
            List targets = new ArrayList();
            Object cfg = staticFld(tCls, "CONFIG");
            if (cfg == null) cfg = fld(t, "config");
            if (cfg != null) {
                Object dotted = fld(cfg, "dottedTargetClasses");
                Object methods = fld(cfg, "targetMethods");
                if (dotted != null && dotted.getClass().isArray()) {
                    int dn = Array.getLength(dotted);
                    for (int d = 0; d < dn; d++) {
                        String tc = str(Array.get(dotted, d));
                        String tm = (methods != null && methods.getClass().isArray() && d < Array.getLength(methods))
                                ? str(Array.get(methods, d)) : "";
                        if (tc.length() > 0) targets.add(tm.length() > 0 ? (tc + "#" + tm) : tc);
                    }
                }
            }
            Map params = new LinkedHashMap();
            params.put("retransformable", retransformable ? "true" : "false");
            params.put("transformer_hash", hash);
            params.put("can_remove", "true");
            if (!targets.isEmpty()) params.put("hook_target", joinCsv(targets));
            Object prefix = fldUnsafe(info, "mPrefix");
            if (prefix != null && String.valueOf(prefix).length() > 0) {
                params.put("native_prefix", String.valueOf(prefix));
            }
            out.add(new Object[]{simpleName(primaryCls), primaryCls, cn, targets, params, tCls, null, t, "transformer", inst});
        }
    }

    private static Object[] inspectAgentClass(Class agentCls, List loaders) {
        String agentName = agentCls.getName();
        Object transformer = staticFld(agentCls, "transformer");
        Object cfg = staticFld(agentCls, "CONFIG");
        if (cfg == null && transformer != null) cfg = fld(transformer, "config");

        String shellClsName = "";
        if (transformer != null) shellClsName = str(fld(transformer, "shellClassName"));
        if (shellClsName.length() == 0) {
            try {
                Method m = agentCls.getDeclaredMethod("getClassName", new Class[0]);
                m.setAccessible(true);
                shellClsName = str(m.invoke(null, new Object[0]));
            } catch (Throwable ignored) {}
        }

        List targets = new ArrayList();
        if (cfg != null) {
            Object dotted = fld(cfg, "dottedTargetClasses");
            Object methods = fld(cfg, "targetMethods");
            if (dotted != null && dotted.getClass().isArray()) {
                int n = Array.getLength(dotted);
                for (int i = 0; i < n; i++) {
                    String tc = str(Array.get(dotted, i));
                    String tm = (methods != null && methods.getClass().isArray() && i < Array.getLength(methods)) ? str(Array.get(methods, i)) : "";
                    if (tc.length() > 0) targets.add(tm.length() > 0 ? (tc + "#" + tm) : tc);
                }
            }
        }

        boolean isActiveAgent = (transformer != null) || isListedInJvmArgs(agentCls);
        Class shellCls = null;
        if (shellClsName.length() > 0 && shellClsName.indexOf("{{") < 0) {
            for (int i = 0; i < loaders.size() && shellCls == null; i++) {
                shellCls = findLoaded((ClassLoader) loaders.get(i), shellClsName);
            }
            if (shellCls != null) isActiveAgent = true;
        } else {
            shellClsName = "";
        }

        if (!isActiveAgent) return null;

        Class targetCls = shellCls != null ? shellCls : agentCls;
        String primaryCls = shellClsName.length() > 0 ? shellClsName : agentName;
        String name = simpleName(primaryCls);
        Map params = new LinkedHashMap();
        params.put("agent_class", agentName);
        if (!targets.isEmpty()) params.put("hook_target", joinCsv(targets));
        return new Object[]{name, primaryCls, agentName, targets, params, targetCls, agentCls, transformer};
    }

    private static boolean isListedInJvmArgs(Class agentCls) {
        try {
            URL loc = null;
            ProtectionDomain pd = agentCls.getProtectionDomain();
            CodeSource cs = pd != null ? pd.getCodeSource() : null;
            if (cs != null) loc = cs.getLocation();
            String jarPath = loc != null ? loc.getPath() : "";
            int slash = jarPath.lastIndexOf('/');
            String jarBase = slash >= 0 ? jarPath.substring(slash + 1) : jarPath;
            List args = ManagementFactory.getRuntimeMXBean().getInputArguments();
            for (int i = 0; i < args.size(); i++) {
                String a = str(args.get(i));
                if (a.startsWith("-javaagent:") && jarBase.length() > 0 && a.indexOf(jarBase) >= 0) return true;
            }
        } catch (Throwable ignored) {}
        return false;
    }

    private static Object[] detectActiveHookAdapter(Set seen) {
        ClassLoader pluginCl = JavaAgentContainerPlugin.class.getClassLoader();
        ClassLoader adapterCl = pluginCl != null ? pluginCl.getClass().getClassLoader() : null;
        if (adapterCl == null) return null;
        Class adapterCls = adapterCl.getClass();
        String cn = adapterCls.getName();
        if (!ClassLoader.class.isAssignableFrom(adapterCls) || adapterCls.getInterfaces().length > 0) return null;
        Class sup = adapterCls.getSuperclass();
        if (sup != ClassLoader.class) return null;

        String hookSite = detectStackHookSite(cn);
        if (hookSite.length() == 0) return null;
        String name = simpleName(cn);
        if (!seen.add(name + "|" + cn)) return null;
        List targets = new ArrayList(1);
        targets.add(hookSite);
        Map params = new LinkedHashMap();
        params.put("hook_target", hookSite);
        return new Object[]{name, cn, cn, targets, params, adapterCls, null, null};
    }

    private static String detectStackHookSite(String adapterClsName) {
        StackTraceElement[] tr = Thread.currentThread().getStackTrace();
        for (int i = 0; i < tr.length - 1; i++) {
            if (adapterClsName.equals(tr[i].getClassName())) {
                for (int j = i + 1; j < tr.length; j++) {
                    String caller = tr[j].getClassName();
                    if (!adapterClsName.equals(caller) && !caller.startsWith("java.lang.reflect.") && !caller.startsWith("sun.reflect.")) {
                        return caller + "#" + tr[j].getMethodName();
                    }
                }
            }
        }
        return "";
    }

    private static void handleRemove(Map args, Map out, List records, Set active) {
        String type = getArg(args, "t", getArg(args, "type", ""));
        if (!"agent".equals(type) && !"transformer".equals(type)) {
            putErr(out, "invalid_type", "Unsupported JVM Agent component type: " + type);
            return;
        }
        String name = getArg(args, "n", getArg(args, "name", ""));
        String clsName = getArg(args, "cls", getArg(args, "class_name", ""));
        String rcRaw = getArg(args, "rc", getArg(args, "retransform_classes", ""));
        boolean force = "1".equals(getArg(args, "force", getArg(args, "f", "0")));

        for (int i = 0; i < records.size(); i++) {
            Object[] rec = (Object[]) records.get(i);
            String rType = (rec.length > 8 && rec[8] != null) ? (String) rec[8] : "agent";
            if (!type.equals(rType)) continue;
            String rName = (String) rec[0];
            String rCls = (String) rec[1];
            String rInst = (String) rec[2];
            if (!matches(name, clsName, rName, rCls, rInst)) continue;
            if (!force && isActive(rCls, rInst, active)) {
                putErr(out, "cannot_remove_active_endpoint", "Refusing to remove active JVM hook without force=true: " + rCls);
                return;
            }
            Class agentCls = (Class) rec[6];
            Object transformer = rec[7];
            Instrumentation inst = (rec.length > 9 && rec[9] instanceof Instrumentation)
                    ? (Instrumentation) rec[9]
                    : findInstrumentation(agentCls);
            if (inst == null || !(transformer instanceof ClassFileTransformer)) {
                putErr(out, "unsupported_operation", "JVM Instrumentation reference is not retained by " + rInst + "; unhooking transformed bytecode requires JVM restart");
                return;
            }
            inst.removeTransformer((ClassFileTransformer) transformer);
            if ("agent".equals(rType) && agentCls != null) setStaticFld(agentCls, "transformer", null);
            List targets = new ArrayList();
            if (rec[3] instanceof List) targets.addAll((List) rec[3]);
            if (rcRaw.length() > 0) {
                String[] parts = rcRaw.split(",");
                for (int p = 0; p < parts.length; p++) {
                    String s = parts[p].trim();
                    if (s.length() > 0 && !targets.contains(s)) targets.add(s);
                }
            }
            retransformTargets(inst, targets);
            List refreshed = discoverAll(active);
            out.put("ok", "1");
            out.put("z", "0");
            out.put("removed", "1");
            out.put("d", utf8(buildSnapshot(refreshed, true, true, active)));
            return;
        }
        putErr(out, "component_not_found", "Target JVM component not found");
    }

    private static Instrumentation findInstOnClass(Class cls) {
        if (cls == null) return null;
        Field[] fs = cls.getDeclaredFields();
        for (int i = 0; i < fs.length; i++) {
            if ((fs[i].getModifiers() & 8) != 0 && Instrumentation.class.isAssignableFrom(fs[i].getType())) {
                try { fs[i].setAccessible(true); Object v = fs[i].get(null); if (v != null) return (Instrumentation) v; }
                catch (Throwable ignored) {}
            }
        }
        return null;
    }

    private static Instrumentation findInstrumentation(Class agentCls) {
        Instrumentation inst = findInstOnClass(agentCls);
        if (inst != null) return inst;
        try {
            Class bb = Class.forName("net.bytebuddy.agent.Installer", false, ClassLoader.getSystemClassLoader());
            Object v = bb.getMethod("getInstrumentation", new Class[0]).invoke(null, new Object[0]);
            if (v instanceof Instrumentation) return (Instrumentation) v;
        } catch (Throwable ignored) {}
        return null;
    }

    private static void retransformTargets(Instrumentation inst, List targets) {
        if (targets == null || targets.isEmpty()) return;
        Set names = new HashSet();
        for (int i = 0; i < targets.size(); i++) {
            String t = str(targets.get(i));
            int h = t.indexOf('#');
            names.add(h > 0 ? t.substring(0, h) : t);
        }
        try {
            Method m = Instrumentation.class.getMethod("retransformClasses", new Class[]{Class[].class});
            Class[] loaded = inst.getAllLoadedClasses();
            for (int i = 0; i < loaded.length; i++) {
                if (loaded[i] != null && names.contains(loaded[i].getName())) {
                    try { m.invoke(inst, new Object[]{new Class[]{loaded[i]}}); } catch (Throwable ignored) {}
                }
            }
        } catch (Throwable ignored) {}
    }

    private static String buildSnapshot(List records, boolean includeRemoved, boolean removed, Set active) {
        StringBuilder compJson = new StringBuilder(1024);
        int[] cnt = new int[]{0};
        for (int i = 0; i < records.size(); i++) {
            Object[] rec = (Object[]) records.get(i);
            String name = (String) rec[0];
            String clsName = (String) rec[1];
            String instCls = (String) rec[2];
            List targets = (List) rec[3];
            Map params = (Map) rec[4];
            Class targetCls = (Class) rec[5];
            String recType = (rec.length > 8 && rec[8] != null) ? (String) rec[8] : "agent";
            appendComp(compJson, cnt, recType, "/", "jvm", name, clsName, instCls, i, targets, params, targetCls, active);
        }
        String jvmVer = System.getProperty("java.vm.name", "JVM") + " " + System.getProperty("java.version", "");
        StringBuilder sb = new StringBuilder(compJson.length() + 256);
        sb.append("{\"container_type\":\"agent\",\"server_info\":").append(js(jvmVer.trim()));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[");
        if (!records.isEmpty()) {
            sb.append("{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"ACTIVE\",\"display_name\":\"JVM Instrumentation\"}");
        }
        sb.append("],\"components\":[").append(compJson).append("]}");
        return sb.toString();
    }

    private static List collectLoaders() {
        List out = new ArrayList();
        addLoader(ClassLoader.getSystemClassLoader(), out);
        addLoader(Thread.currentThread().getContextClassLoader(), out);
        addLoader(JavaAgentContainerPlugin.class.getClassLoader(), out);
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            if (threads[i] != null) {
                try { addLoader(threads[i].getContextClassLoader(), out); } catch (Throwable ignored) {}
            }
        }
        return out;
    }

    private static void addLoader(ClassLoader start, List out) {
        if (start == null) return;
        int idx = out.size();
        if (!out.contains(start)) out.add(start);
        else return;
        while (idx < out.size()) {
            ClassLoader cl = (ClassLoader) out.get(idx++);
            ClassLoader p = cl.getParent();
            if (p != null && !out.contains(p)) out.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !out.contains(d)) out.add(d);
        }
    }

    private static Class findLoaded(ClassLoader cl, String name) {
        if (cl == null || name == null || name.length() == 0) return null;
        if (name.equals(cl.getClass().getName())) return cl.getClass();
        try {
            Method m = ClassLoader.class.getDeclaredMethod("findLoadedClass", new Class[]{String.class});
            m.setAccessible(true);
            Object c = m.invoke(cl, new Object[]{name});
            if (c instanceof Class) return (Class) c;
        } catch (Throwable ignored) {}
        try {
            return Class.forName(name, false, cl);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void appendComp(
            StringBuilder sb, int[] cnt, String type, String ctxPath, String scope,
            String name, String clsName, String instCls, int order,
            List targets, Map params, Class targetCls, Set active) {
        if (cnt[0]++ > 0) sb.append(',');
        String[] origin = inspectOrigin(targetCls, clsName);
        List ifaces = inspectIfaces(targetCls);
        boolean isAct = isActive(clsName, instCls, active);
        sb.append("{\"type\":").append(js(type))
                .append(",\"context_path\":").append(js(ctxPath))
                .append(",\"scope\":").append(js(scope))
                .append(",\"name\":").append(js(name))
                .append(",\"class_name\":").append(js(clsName));
        if (instCls.length() > 0) sb.append(",\"instance_class\":").append(js(instCls));
        sb.append(",\"order\":").append(order);
        if (targets != null && !targets.isEmpty()) { sb.append(",\"url_patterns\":"); jarr(sb, targets); }
        if (!ifaces.isEmpty()) { sb.append(",\"interfaces\":"); jarr(sb, ifaces); }
        if (params != null && !params.isEmpty()) { sb.append(",\"init_params\":"); jmap(sb, params); }
        sb.append(",\"load_on_startup\":-1,\"async_supported\":false,\"declared\":false,\"is_basic\":false");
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
        String selfName = JavaAgentContainerPlugin.class.getName();
        ClassLoader pl = JavaAgentContainerPlugin.class.getClassLoader();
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

    private static Class loadCls(String name, ClassLoader cl) {
        if (name == null || name.length() == 0) return null;
        if (cl != null) { try { return Class.forName(name, false, cl); } catch (Throwable ignored) {} }
        try { return Class.forName(name); } catch (Throwable ignored) { return null; }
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

    private static Object fldUnsafe(Object target, String name) {
        if (target == null) return null;
        Field f = null;
        Class cur = target.getClass();
        while (cur != null && f == null) {
            try { f = cur.getDeclaredField(name); } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
        if (f == null) return null;
        try { f.setAccessible(true); return f.get(target); } catch (Throwable ignored) {}
        try {
            Class uCls = Class.forName("sun.misc.Unsafe", false, null);
            Field uf = uCls.getDeclaredField("theUnsafe");
            uf.setAccessible(true);
            Object u = uf.get(null);
            long off = ((Number) uCls.getMethod("objectFieldOffset", new Class[]{Field.class}).invoke(u, new Object[]{f})).longValue();
            return uCls.getMethod("getObject", new Class[]{Object.class, Long.TYPE}).invoke(u, new Object[]{target, new Long(off)});
        } catch (Throwable ignored) { return null; }
    }

    private static Object staticFld(Class cls, String name) {
        if (cls == null) return null;
        try { Field f = cls.getDeclaredField(name); f.setAccessible(true); return f.get(null); }
        catch (Throwable ignored) { return null; }
    }

    private static void setStaticFld(Class cls, String name, Object val) {
        try { Field f = cls.getDeclaredField(name); f.setAccessible(true); f.set(null, val); }
        catch (Throwable ignored) {}
    }

    private static String joinCsv(List list) {
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(list.get(i));
        }
        return sb.toString();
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
