import java.util.ArrayList;
import java.util.Iterator;
import java.util.List;
import java.util.Map;

public final class JavaContainerProbePlugin {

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
        boolean probeOnly = "probe".equals(op) || "1".equals(getArg(args, "probe_only", "0"));
        if (!probeOnly && !"list".equals(op) && !"remove".equals(op)) {
            putErr(out, "invalid_action", "Unsupported java.container action: " + op);
            return;
        }

        ClassLoader[] loaders = collectLoaders();
        String primary = detectPrimary(loaders);
        List layers = detectLayers(primary, loaders);
        if (!probeOnly && primary.length() == 0 && layers.isEmpty()) {
            putErr(out, "container_not_detected", "No active Java web container detected in target JVM");
            return;
        }

        StringBuilder sb = new StringBuilder(256);
        sb.append("{\"container_type\":").append(js(primary));
        sb.append(",\"server_info\":\"probe\"");
        sb.append(",\"probe\":true");
        sb.append(",\"layers\":[");
        for (int i = 0; i < layers.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(js((String) layers.get(i)));
        }
        sb.append("],\"contexts\":[],\"components\":[]}");
        out.put("ok", "1");
        out.put("z", "0");
        out.put("probe", "1");
        out.put("d", utf8(sb.toString()));
    }

    private static String detectPrimary(ClassLoader[] loaders) {
        if (prop("inforsuite.home").length() > 0 || prop("com.cvicse.inforsuite.aas.instanceRoot").length() > 0
                || hasClass(loaders, "com.cvicse.inforsuite.enterprise.web.WebModule")
                || hasClass(loaders, "com.cvicse.loong.enterprise.web.WebModule")
                || hasField(loaders, "org.apache.catalina.core.StandardContext", "iasFilterMaps")) return "inforsuite";
        if (prop("com.sun.aas.instanceRoot").length() > 0
                || hasClass(loaders, "com.sun.enterprise.web.WebModule")) return "glassfish";
        if (prop("tongweb.root").length() > 0 || prop("tongweb.base").length() > 0 || prop("tongweb.home").length() > 0
                || hasClass(loaders, "com.tongweb.catalina.core.StandardContext")
                || hasClass(loaders, "com.tongweb.web.thor.core.ThorStandardContext")
                || hasClass(loaders, "com.tongweb.server.core.StandardContext")
                || hasClass(loaders, "com.tongweb.server.Server")) return "tongweb";
        if (prop("bes.home").length() > 0 || prop("com.bes.instanceRoot").length() > 0 || prop("com.bes.installRoot").length() > 0
                || hasClass(loaders, "com.bes.enterprise.webtier.core.StandardContext")) return "bes";
        if (prop("apusic.home").length() > 0 || prop("com.apusic.domain.home").length() > 0
                || hasClass(loaders, "com.apusic.web.container.WebContainer")) return "apusic";
        if (prop("weblogic.Name").length() > 0 || hasClass(loaders, "weblogic.Server")
                || hasClass(loaders, "weblogic.servlet.internal.WebAppServletContext")) return "weblogic";
        if (prop("wlp.install.dir").length() > 0 || prop("was.install.root").length() > 0
                || hasClass(loaders, "com.ibm.ws.runtime.component.ApplicationMgr")
                || hasClass(loaders, "com.ibm.ws.webcontainer.webapp.WebApp")) return "websphere";
        if (prop("resin.home").length() > 0 || hasClass(loaders, "com.caucho.server.resin.Resin")
                || hasClass(loaders, "com.caucho.server.webapp.WebApp")
                || hasClass(loaders, "com.caucho.server.http.Application")) {
            return (!hasClass(loaders, "com.caucho.server.webapp.WebApp")
                    && hasClass(loaders, "com.caucho.server.http.Application")) ? "resin2" : "resin";
        }
        if (prop("catalina.base").length() > 0
                || hasClass(loaders, "org.apache.catalina.startup.Tomcat")) return "tomcat";
        if (prop("jetty.home").length() > 0 || hasClass(loaders, "org.eclipse.jetty.server.Server")
                || hasClass(loaders, "org.mortbay.jetty.Server")
                || hasClass(loaders, "org.mortbay.jetty.servlet.WebApplicationContext")) {
            return (!hasClass(loaders, "org.eclipse.jetty.server.Server")
                    && !hasClass(loaders, "org.mortbay.jetty.handler.ContextHandler")
                    && hasClass(loaders, "org.mortbay.jetty.servlet.WebApplicationContext")) ? "jetty5" : "jetty";
        }
        if (hasClass(loaders, "io.undertow.Undertow")
                || hasClass(loaders, "io.undertow.servlet.handlers.ServletRequestContext")) return "undertow";
        if (hasClass(loaders, "org.apache.catalina.core.StandardContext")) return "tomcat";
        if (hasClass(loaders, "org.springframework.web.reactive.DispatcherHandler")
                || hasClass(loaders, "org.springframework.web.server.WebFilter")) return "spring_webflux";
        if (hasClass(loaders, "io.netty.channel.ChannelPipeline")) return "netty";
        if (hasClass(loaders, "org.apache.dubbo.rpc.Protocol")
                || hasClass(loaders, "com.alibaba.dubbo.rpc.Protocol")
                || hasClass(loaders, "io.grpc.InternalChannelz")
                || hasClass(loaders, "io.grpc.internal.Channelz")
                || hasClass(loaders, "io.grpc.Server")) return "rpc";
        if (hasClass(loaders, "com.xxl.job.core.executor.XxlJobExecutor")
                || hasClass(loaders, "org.quartz.impl.SchedulerRepository")
                || hasClass(loaders, "org.quartz.Scheduler")) return "scheduler";
        return "";
    }

    private static List detectLayers(String primary, ClassLoader[] loaders) {
        List out = new ArrayList();
        if (!"spring_mvc".equals(primary) && hasClass(loaders, "org.springframework.web.servlet.DispatcherServlet")) {
            out.add("spring_mvc");
        }
        if (!"netty".equals(primary) && hasClass(loaders, "io.netty.channel.ChannelPipeline")) {
            out.add("netty");
        }
        if (("tomcat".equals(primary) || hasClass(loaders, "org.apache.catalina.core.StandardContext"))
                && hasClass(loaders, "org.apache.coyote.UpgradeProtocol")) {
            out.add("tomcat_ext");
        }
        if (hasClass(loaders, "org.eclipse.jetty.server.Server")
                || ("jetty".equals(primary) && hasClass(loaders, "org.eclipse.jetty.server.Handler"))) {
            out.add("jetty_ext");
        }
        if (!"rpc".equals(primary) && (hasClass(loaders, "org.apache.dubbo.rpc.Protocol")
                || hasClass(loaders, "com.alibaba.dubbo.rpc.Protocol")
                || hasClass(loaders, "org.apache.dubbo.rpc.protocol.tri.TripleProtocol")
                || hasClass(loaders, "io.grpc.InternalChannelz")
                || hasClass(loaders, "io.grpc.internal.Channelz")
                || hasClass(loaders, "io.grpc.Server"))) {
            out.add("rpc");
        }
        if (!"scheduler".equals(primary) && (hasClass(loaders, "com.xxl.job.core.executor.XxlJobExecutor")
                || hasClass(loaders, "org.quartz.impl.SchedulerRepository")
                || hasClass(loaders, "org.quartz.Scheduler"))) {
            out.add("scheduler");
        }
        if (primary.length() > 0 || !out.isEmpty()) {
            out.add("agent");
        }
        return out;
    }

    private static String prop(String k) {
        try {
            String v = System.getProperty(k);
            return v != null ? v : "";
        } catch (Throwable t) {
            return "";
        }
    }

    private static boolean hasClass(ClassLoader[] loaders, String name) {
        return resolveClass(loaders, name) != null;
    }

    private static boolean hasField(ClassLoader[] loaders, String clsName, String fldName) {
        try {
            Class c = resolveClass(loaders, clsName);
            if (c == null) return false;
            c.getDeclaredField(fldName);
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    private static ClassLoader[] collectLoaders() {
        List q = new ArrayList();
        addLoader(q, Thread.currentThread().getContextClassLoader());
        addLoader(q, JavaContainerProbePlugin.class.getClassLoader());
        Thread[] threads = allThreads();
        for (int i = 0; i < threads.length; i++) {
            Thread thread = threads[i];
            if (thread == null) continue;
            addLoader(q, thread.getContextClassLoader());
            addLoader(q, thread.getClass().getClassLoader());
        }
        for (int i = 0; i < q.size(); i++) {
            ClassLoader cl = (ClassLoader) q.get(i);
            addLoader(q, cl.getParent());
            addLoader(q, cl.getClass().getClassLoader());
        }
        return (ClassLoader[]) q.toArray(new ClassLoader[q.size()]);
    }

    private static Class resolveClass(ClassLoader[] loaders, String name) {
        for (int i = 0; i < loaders.length; i++) {
            ClassLoader cl = loaders[i];
            try { return Class.forName(name, false, cl); } catch (Throwable ignored) {}
        }
        try { return Class.forName(name); }
        catch (Throwable ignored) { return null; }
    }

    private static void addLoader(List loaders, ClassLoader loader) {
        if (loader != null && !loaders.contains(loader)) loaders.add(loader);
    }

    private static Thread[] allThreads() {
        ThreadGroup group = Thread.currentThread().getThreadGroup();
        while (group != null && group.getParent() != null) group = group.getParent();
        if (group == null) return new Thread[0];
        Thread[] buffer = new Thread[Math.max(32, group.activeCount() * 2)];
        int count = group.enumerate(buffer, true);
        Thread[] threads = new Thread[count];
        System.arraycopy(buffer, 0, threads, 0, count);
        return threads;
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
            else if (c < 0x20) {
                String h = Integer.toHexString(c);
                sb.append("\\u00").append(h.length() < 2 ? "0" : "").append(h);
            } else sb.append(c);
        }
        return sb.append('"').toString();
    }

    private static byte[] utf8(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }
}
