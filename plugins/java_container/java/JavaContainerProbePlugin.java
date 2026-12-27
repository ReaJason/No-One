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

        String primary = detectPrimary();
        List layers = detectLayers(primary);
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

    private static String detectPrimary() {
        if (prop("inforsuite.home").length() > 0 || prop("com.cvicse.inforsuite.aas.instanceRoot").length() > 0
                || hasClass("com.cvicse.inforsuite.enterprise.web.WebModule")
                || hasClass("com.cvicse.loong.enterprise.web.WebModule")
                || hasField("org.apache.catalina.core.StandardContext", "iasFilterMaps")) return "inforsuite";
        if (prop("com.sun.aas.instanceRoot").length() > 0 || hasClass("com.sun.enterprise.web.WebModule")) return "glassfish";
        if (prop("tongweb.root").length() > 0 || prop("tongweb.base").length() > 0 || prop("tongweb.home").length() > 0
                || hasClass("com.tongweb.catalina.core.StandardContext")
                || hasClass("com.tongweb.web.thor.core.ThorStandardContext")
                || hasClass("com.tongweb.server.core.StandardContext")
                || hasClass("com.tongweb.server.Server")) return "tongweb";
        if (prop("bes.home").length() > 0 || prop("com.bes.instanceRoot").length() > 0 || prop("com.bes.installRoot").length() > 0
                || hasClass("com.bes.enterprise.webtier.core.StandardContext")) return "bes";
        if (prop("apusic.home").length() > 0 || prop("com.apusic.domain.home").length() > 0
                || hasClass("com.apusic.web.container.WebContainer")) return "apusic";
        if (prop("weblogic.Name").length() > 0 || hasClass("weblogic.Server")
                || hasClass("weblogic.servlet.internal.WebAppServletContext")) return "weblogic";
        if (prop("wlp.install.dir").length() > 0 || prop("was.install.root").length() > 0
                || hasClass("com.ibm.ws.runtime.component.ApplicationMgr")
                || hasClass("com.ibm.ws.webcontainer.webapp.WebApp")) return "websphere";
        if (prop("resin.home").length() > 0 || hasClass("com.caucho.server.resin.Resin")
                || hasClass("com.caucho.server.webapp.WebApp")
                || hasClass("com.caucho.server.http.Application")) {
            return (!hasClass("com.caucho.server.webapp.WebApp") && hasClass("com.caucho.server.http.Application")) ? "resin2" : "resin";
        }
        if (prop("catalina.base").length() > 0 || hasClass("org.apache.catalina.startup.Tomcat")) return "tomcat";
        if (prop("jetty.home").length() > 0 || hasClass("org.eclipse.jetty.server.Server")
                || hasClass("org.mortbay.jetty.Server")
                || hasClass("org.mortbay.jetty.servlet.WebApplicationContext")) {
            return (!hasClass("org.eclipse.jetty.server.Server")
                    && !hasClass("org.mortbay.jetty.handler.ContextHandler")
                    && hasClass("org.mortbay.jetty.servlet.WebApplicationContext")) ? "jetty5" : "jetty";
        }
        if (hasClass("io.undertow.Undertow") || hasClass("io.undertow.servlet.handlers.ServletRequestContext")) return "undertow";
        if (hasClass("org.apache.catalina.core.StandardContext")) return "tomcat";
        if (hasClass("org.springframework.web.reactive.DispatcherHandler")
                || hasClass("org.springframework.web.server.WebFilter")) return "spring_webflux";
        if (hasClass("io.netty.channel.ChannelPipeline")) return "netty";
        if (hasClass("org.apache.dubbo.rpc.Protocol")
                || hasClass("com.alibaba.dubbo.rpc.Protocol")
                || hasClass("io.grpc.InternalChannelz")
                || hasClass("io.grpc.internal.Channelz")
                || hasClass("io.grpc.Server")) return "rpc";
        if (hasClass("com.xxl.job.core.executor.XxlJobExecutor")
                || hasClass("org.quartz.impl.SchedulerRepository")
                || hasClass("org.quartz.Scheduler")) return "scheduler";
        return "";
    }

    private static List detectLayers(String primary) {
        List out = new ArrayList();
        if (!"spring_mvc".equals(primary) && hasClass("org.springframework.web.servlet.DispatcherServlet")) {
            out.add("spring_mvc");
        }
        if (!"netty".equals(primary) && hasClass("io.netty.channel.ChannelPipeline")) {
            out.add("netty");
        }
        if (("tomcat".equals(primary) || hasClass("org.apache.catalina.core.StandardContext"))
                && hasClass("org.apache.coyote.UpgradeProtocol")) {
            out.add("tomcat_ext");
        }
        if (("jetty".equals(primary) || hasClass("org.eclipse.jetty.server.Server"))
                && (hasClass("org.eclipse.jetty.server.Server") || hasClass("org.eclipse.jetty.server.Handler"))) {
            out.add("jetty_ext");
        }
        if (!"rpc".equals(primary) && (hasClass("org.apache.dubbo.rpc.Protocol")
                || hasClass("com.alibaba.dubbo.rpc.Protocol")
                || hasClass("org.apache.dubbo.rpc.protocol.tri.TripleProtocol")
                || hasClass("io.grpc.InternalChannelz")
                || hasClass("io.grpc.internal.Channelz")
                || hasClass("io.grpc.Server"))) {
            out.add("rpc");
        }
        if (!"scheduler".equals(primary) && (hasClass("com.xxl.job.core.executor.XxlJobExecutor")
                || hasClass("org.quartz.impl.SchedulerRepository")
                || hasClass("org.quartz.Scheduler"))) {
            out.add("scheduler");
        }
        if (primary.length() > 0 || !out.isEmpty() || hasClass("java.lang.instrument.Instrumentation")) {
            if (primary.length() > 0 || !out.isEmpty()) out.add("agent");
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

    private static boolean hasClass(String name) {
        return resolveClass(name) != null;
    }

    private static boolean hasField(String clsName, String fldName) {
        try {
            Class c = resolveClass(clsName);
            if (c == null) return false;
            c.getDeclaredField(fldName);
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    private static Class resolveClass(String name) {
        List q = new ArrayList();
        ClassLoader tc = Thread.currentThread().getContextClassLoader();
        if (tc != null) q.add(tc);
        ClassLoader pl = JavaContainerProbePlugin.class.getClassLoader();
        if (pl != null && !q.contains(pl)) q.add(pl);
        for (int i = 0; i < q.size(); i++) {
            ClassLoader cl = (ClassLoader) q.get(i);
            try { return Class.forName(name, false, cl); } catch (Throwable ignored) {}
            ClassLoader p = cl.getParent();
            if (p != null && !q.contains(p)) q.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !q.contains(d)) q.add(d);
        }
        try { return Class.forName(name); }
        catch (Throwable ignored) { return null; }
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
