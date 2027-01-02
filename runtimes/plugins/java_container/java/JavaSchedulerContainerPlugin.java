import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.CodeSource;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Collection;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class JavaSchedulerContainerPlugin {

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
            ClassLoader cl = findSchedulerClassLoader();
            if (cl == null) {
                putErr(out, "container_not_detected", "No XXL-JOB or Quartz runtime detected");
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

    private static ClassLoader findSchedulerClassLoader() {
        ClassLoader ctx = Thread.currentThread().getContextClassLoader();
        if (hasSched(ctx)) return ctx;
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread t = threads[i];
            if (t == null) continue;
            if (hasSched(t.getContextClassLoader())) return t.getContextClassLoader();
            if (hasSched(t.getClass().getClassLoader())) return t.getClass().getClassLoader();
        }
        ClassLoader self = JavaSchedulerContainerPlugin.class.getClassLoader();
        if (hasSched(self)) return self;
        return null;
    }

    private static boolean hasSched(ClassLoader cl) {
        if (cl == null) return false;
        return hasClass(cl, "com.xxl.job.core.executor.XxlJobExecutor")
                || hasClass(cl, "org.quartz.impl.SchedulerRepository");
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
        if ("xxljob_job_handler".equals(type)) {
            ok = removeXxlJob(cl, name, clsName, force, active, err);
        } else if ("quartz_job".equals(type)) {
            ok = removeQuartz(cl, name, clsName, force, active, err);
        } else {
            putErr(out, "invalid_type", "Unsupported scheduler component type: " + type);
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
        appendXxlJob(cl, compJson, cnt, active);
        appendQuartz(cl, compJson, cnt, active);
        StringBuilder sb = new StringBuilder(compJson.length() + 256);
        sb.append("{\"container_type\":\"scheduler\",\"server_info\":\"Java Scheduler (XXL-JOB / Quartz)\"");
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"STARTED\",\"display_name\":\"scheduler\"}],\"components\":[")
                .append(compJson).append("]}");
        return sb.toString();
    }

    private static void appendXxlJob(ClassLoader cl, StringBuilder sb, int[] cnt, Set active) {
        try {
            Class execCls = Class.forName("com.xxl.job.core.executor.XxlJobExecutor", false, cl);
            Field f = findField(execCls, "jobHandlerRepository");
            if (f == null) return;
            f.setAccessible(true);
            Object repo = f.get(null);
            if (!(repo instanceof Map)) return;
            int idx = 0;
            for (Iterator it = ((Map) repo).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String name = String.valueOf(e.getKey());
                Object handler = e.getValue();
                if (handler == null) continue;
                Object target = fld(handler, "target");
                Class tc = target != null ? target.getClass() : handler.getClass();
                appendComp(sb, cnt, "xxljob_job_handler", "/", "application", name,
                        tc.getName(), handler.getClass().getName(), idx++, tc, active);
            }
        } catch (Throwable ignored) {}
    }

    private static boolean removeXxlJob(ClassLoader cl, String name, String clsName, boolean force, Set active, String[] err) {
        try {
            Class execCls = Class.forName("com.xxl.job.core.executor.XxlJobExecutor", false, cl);
            Field f = findField(execCls, "jobHandlerRepository");
            if (f == null) return false;
            f.setAccessible(true);
            Object repo = f.get(null);
            if (!(repo instanceof Map)) return false;
            boolean removed = false;
            for (Iterator it = ((Map) repo).entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String key = String.valueOf(e.getKey());
                Object handler = e.getValue();
                Object target = fld(handler, "target");
                String tc = target != null ? target.getClass().getName() : handler.getClass().getName();
                String hc = handler.getClass().getName();
                if (matches(name, clsName, key, tc, hc)) {
                    if (!force && isActive(tc, hc, active)) {
                        err[0] = "cannot_remove_active_endpoint";
                        err[1] = "Refusing to remove active XXL-JOB handler without force=true";
                        return false;
                    }
                    it.remove();
                    removed = true;
                }
            }
            return removed;
        } catch (Throwable ignored) { return false; }
    }

    private static void appendQuartz(ClassLoader cl, StringBuilder sb, int[] cnt, Set active) {
        try {
            Class repoCls = Class.forName("org.quartz.impl.SchedulerRepository", false, cl);
            Object repo = repoCls.getMethod("getInstance", new Class[0]).invoke(null, new Object[0]);
            Object scheds = repoCls.getMethod("lookupAll", new Class[0]).invoke(repo, new Object[0]);
            if (!(scheds instanceof Collection)) return;
            Class schedulerCls = Class.forName("org.quartz.Scheduler", false, cl);
            Class jobKeyCls = Class.forName("org.quartz.JobKey", false, cl);
            Method getJobDetail = schedulerCls.getMethod("getJobDetail", new Class[]{jobKeyCls});
            int idx = 0;
            for (Iterator it = ((Collection) scheds).iterator(); it.hasNext();) {
                Object sched = it.next();
                List keys = quartzJobKeys(cl, sched);
                for (Iterator kit = keys.iterator(); kit.hasNext();) {
                    Object jk = kit.next();
                    Object detail = getJobDetail.invoke(sched, new Object[]{jk});
                    if (detail == null) continue;
                    Class jc = (Class) inv0(detail, "getJobClass");
                    String kn = String.valueOf(inv0(jk, "getName"));
                    String gn = String.valueOf(inv0(jk, "getGroup"));
                    String jcn = jc != null ? jc.getName() : "";
                    appendComp(sb, cnt, "quartz_job", "/" + gn, "application", kn, jcn, jcn, idx++, jc, active);
                }
            }
        } catch (Throwable ignored) {}
    }

    private static boolean removeQuartz(ClassLoader cl, String name, String clsName, boolean force, Set active, String[] err) {
        try {
            Class repoCls = Class.forName("org.quartz.impl.SchedulerRepository", false, cl);
            Object repo = repoCls.getMethod("getInstance", new Class[0]).invoke(null, new Object[0]);
            Object scheds = repoCls.getMethod("lookupAll", new Class[0]).invoke(repo, new Object[0]);
            if (!(scheds instanceof Collection)) return false;
            Class schedulerCls = Class.forName("org.quartz.Scheduler", false, cl);
            Class jobKeyCls = Class.forName("org.quartz.JobKey", false, cl);
            Method getJobDetail = schedulerCls.getMethod("getJobDetail", new Class[]{jobKeyCls});
            Method deleteJob = schedulerCls.getMethod("deleteJob", new Class[]{jobKeyCls});
            boolean removed = false;
            for (Iterator it = ((Collection) scheds).iterator(); it.hasNext();) {
                Object sched = it.next();
                Set removedJobNames = new HashSet();
                List keys = quartzJobKeys(cl, sched);
                for (Iterator kit = keys.iterator(); kit.hasNext();) {
                    Object jk = kit.next();
                    Object detail = getJobDetail.invoke(sched, new Object[]{jk});
                    Class jc = detail != null ? (Class) inv0(detail, "getJobClass") : null;
                    String kn = String.valueOf(inv0(jk, "getName"));
                    String jcn = jc != null ? jc.getName() : "";
                    if (matches(name, clsName, kn, jcn, jcn)) {
                        if (!force && isActive(jcn, jcn, active)) {
                            err[0] = "cannot_remove_active_endpoint";
                            err[1] = "Refusing to remove active Quartz job without force=true";
                            return false;
                        }
                        Boolean res = (Boolean) deleteJob.invoke(sched, new Object[]{jk});
                        if (res != null && res.booleanValue()) {
                            removedJobNames.add(kn);
                            removed = true;
                        }
                    }
                }
                if (removedJobNames.isEmpty()) continue;
                Object lm = inv0(sched, "getListenerManager");
                Object tls = lm != null ? inv0(lm, "getTriggerListeners") : null;
                if (tls instanceof List) {
                    for (int i = 0; i < ((List) tls).size(); i++) {
                        Object tl = ((List) tls).get(i);
                        if (tl != null && java.lang.reflect.Proxy.isProxyClass(tl.getClass())) {
                            Object ih = java.lang.reflect.Proxy.getInvocationHandler(tl);
                            Object sh = fld(ih, "shell");
                            String ln = String.valueOf(inv0(tl, "getName"));
                            Object targetJobName = fld(ih, "targetJobName");
                            if (sh != null && targetJobName != null && removedJobNames.contains(String.valueOf(targetJobName))) {
                                lm.getClass().getMethod("removeTriggerListener", new Class[]{String.class}).invoke(lm, new Object[]{ln});
                            }
                        }
                    }
                }
            }
            return removed;
        } catch (Throwable ignored) { return false; }
    }

    private static List quartzJobKeys(ClassLoader cl, Object scheduler) throws Exception {
        List keys = new ArrayList();
        Class schedulerCls = Class.forName("org.quartz.Scheduler", false, cl);
        Class matcherCls = Class.forName("org.quartz.impl.matchers.GroupMatcher", false, cl);
        Object groups = schedulerCls.getMethod("getJobGroupNames", new Class[0])
                .invoke(scheduler, new Object[0]);
        if (!(groups instanceof List)) return keys;
        Method groupEquals = matcherCls.getMethod("groupEquals", new Class[]{String.class});
        Method getJobKeys = schedulerCls.getMethod("getJobKeys", new Class[]{matcherCls});
        for (Iterator it = ((List) groups).iterator(); it.hasNext();) {
            Object matcher = groupEquals.invoke(null, new Object[]{String.valueOf(it.next())});
            Object groupKeys = getJobKeys.invoke(scheduler, new Object[]{matcher});
            if (groupKeys instanceof Collection) keys.addAll((Collection) groupKeys);
        }
        return keys;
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
            if (java.lang.reflect.Modifier.isStatic(f.getModifiers())) {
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
