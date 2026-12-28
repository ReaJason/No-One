import java.io.BufferedReader;
import java.io.File;
import java.io.FileInputStream;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.lang.management.GarbageCollectorMXBean;
import java.lang.management.ManagementFactory;
import java.lang.management.MemoryMXBean;
import java.lang.management.MemoryUsage;
import java.lang.management.OperatingSystemMXBean;
import java.lang.management.RuntimeMXBean;
import java.lang.management.ThreadMXBean;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.net.InetAddress;
import java.net.NetworkInterface;
import java.security.Signature;
import java.util.ArrayList;
import java.util.Enumeration;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Properties;
import java.util.TimeZone;
import javax.crypto.Cipher;
import javax.crypto.KeyAgreement;
import javax.crypto.Mac;
import javax.management.MBeanInfo;
import javax.management.MBeanOperationInfo;
import javax.management.MBeanServer;
import javax.management.ObjectName;

/**
 * NoOne Thin Diagnostic Collector Plugin (diag.sys_info v1.0.0) for Java 5 - 27+.
 *
 * - Compiles to a SINGLE .class file (major version 49.0, -source 1.5 -target 1.5, zero inner classes).
 * - Uses JDK 1.5 standard library APIs directly (ManagementFactory, System.getenv, NetworkInterface, JCA).
 * - Uses minimal reflection only for JDK 6+ / JDK 9+ optional APIs (isUp/isLoopback, File.*Space, findDeadlockedThreads, ProcessHandle).
 * - Collects raw target-side facts ONLY; all hashing, parsing, normalization, and derivation happen in Go.
 */
public final class DiagSysInfoPlugin {

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            Hashtable legacyArgs = flattenArgs((Map) ctx[1]);
            Hashtable legacyOut = new Hashtable();
            runProbe(legacyArgs, legacyOut);
            for (Iterator it = legacyOut.entrySet().iterator(); it.hasNext();) {
                Map.Entry entry = (Map.Entry) it.next();
                ((Map) ctx[2]).put(String.valueOf(entry.getKey()), entry.getValue());
            }
            return true;
        }
        if (!(ctx[1] instanceof Hashtable) || !(ctx[2] instanceof Hashtable)) return false;
        runProbe((Hashtable) ctx[1], (Hashtable) ctx[2]);
        return true;
    }

    private static Hashtable flattenArgs(Map args) {
        Hashtable out = new Hashtable();
        for (Iterator it = args.entrySet().iterator(); it.hasNext();) {
            Map.Entry entry = (Map.Entry) it.next();
            Object value = entry.getValue();
            if (value instanceof List) {
                StringBuffer text = new StringBuffer();
                for (int i = 0; i < ((List) value).size(); i++) {
                    if (i > 0) text.append(',');
                    text.append(String.valueOf(((List) value).get(i)));
                }
                out.put(entry.getKey(), utf8(text.toString()));
            } else if (value instanceof Boolean) out.put(entry.getKey(), utf8(((Boolean) value).booleanValue() ? "1" : "0"));
            else if (value instanceof byte[]) out.put(entry.getKey(), value);
            else if (value != null) out.put(entry.getKey(), utf8(String.valueOf(value)));
        }
        return out;
    }

    private static void runProbe(Hashtable args, Hashtable out) {
        List<String> warnings = new ArrayList<String>();
        String scope = getArg(args, "scope", "basic");
        String customSecs = getArg(args, "sections", "");
        boolean isHs = "handshake".equals(scope);
        boolean isFull = "full".equals(scope);
        boolean isCustom = "custom".equals(scope);

        boolean incProc = !isHs && (!isCustom || hasSec(customSecs, "process"));
        boolean incCont = !isHs && (!isCustom || hasSec(customSecs, "container"));
        boolean incMem = !isHs && (!isCustom || hasSec(customSecs, "memory"));
        boolean incFs = !isHs && (!isCustom || hasSec(customSecs, "filesystem"));
        boolean incNet = ovBool(args, "include_network", !isHs && (!isCustom || hasSec(customSecs, "network")));
        boolean incExt = ovBool(args, "include_extensions", !isHs && (!isCustom || hasSec(customSecs, "extensions")));
        boolean incEnv = ovBool(args, "include_env", !isHs && (!isCustom || hasSec(customSecs, "env")));
        boolean incProps = ovBool(args, "include_properties", !isHs && (!isCustom || hasSec(customSecs, "properties")));
        boolean incSec = !isHs && (!isCustom || hasSec(customSecs, "security_context"));
        boolean incMounts = ovBool(args, "include_mounts", isFull);
        boolean incDet = ovBool(args, "include_runtime_details", !isHs);
        boolean incGc = ovBool(args, "include_gc_threads", !isHs);

        String osName = prop("os.name", "");
        boolean isLinux = osName.toLowerCase().indexOf("linux") >= 0;
        boolean isWin = osName.toLowerCase().indexOf("win") >= 0;
        String javaVer = prop("java.version", "1.5");
        boolean hasJakarta = hasClass("jakarta.servlet.Servlet");
        boolean hasJavax = hasClass("javax.servlet.Servlet");
        boolean hasWebFlux = hasClass("org.springframework.web.server.WebFilter")
                || hasClass("reactor.netty.http.server.HttpServer")
                || hasClass("reactor.ipc.netty.http.server.HttpServer");
        boolean hasSpring = hasClass("org.springframework.web.servlet.DispatcherServlet");
        boolean hasDubbo = hasClass("org.apache.dubbo.rpc.Filter") || hasClass("com.alibaba.dubbo.rpc.Filter");
        boolean hasGrpc = hasClass("io.grpc.Server")
                || hasClass("io.grpc.InternalChannelz")
                || hasClass("io.grpc.internal.Channelz");
        boolean hasScg = hasClass("org.springframework.cloud.gateway.handler.FilteringWebHandler")
                || hasClass("org.springframework.cloud.gateway.filter.GlobalFilter");
        boolean hasXxlJob = hasClass("com.xxl.job.core.executor.XxlJobExecutor");
        boolean hasQuartz = hasClass("org.quartz.impl.SchedulerRepository") || hasClass("org.quartz.Scheduler");
        boolean hasNetty = hasClass("io.netty.channel.ChannelPipeline");
        boolean hasWs = hasClass("jakarta.websocket.Session") || hasClass("javax.websocket.Session");
        String framework = hasWebFlux ? "spring-webflux" : (hasSpring ? "spring-mvc" : (hasDubbo ? "dubbo" : (hasJakarta || hasJavax ? "servlet" : "standalone")));
        if (hasWebFlux && hasSpring) {
            StringBuilder stack = new StringBuilder();
            StackTraceElement[] trace = Thread.currentThread().getStackTrace();
            for (int i = 0; i < trace.length; i++) {
                stack.append(trace[i].getClassName()).append(';');
            }
            framework = stack.indexOf("org.springframework.web.reactive.DispatcherHandler") >= 0 ? "spring-webflux" : "spring-mvc";
        }
        String sapi = "spring-webflux".equals(framework) ? "webflux" : (hasDubbo ? "dubbo-rpc" : (hasJakarta ? "servlet-jakarta" : (hasJavax ? "servlet-javax" : "jvm-standalone")));
        String tmpDir = prop("java.io.tmpdir", "/tmp");
        boolean tmpWritable = false;
        try { tmpWritable = new File(tmpDir).canWrite(); } catch (Throwable ignored) {}
        String catBase = prop("catalina.base", "");

        RuntimeMXBean rtBean = ManagementFactory.getRuntimeMXBean();
        ThreadMXBean thBean = ManagementFactory.getThreadMXBean();

        StringBuilder sb = new StringBuilder(2048);
        sb.append("{\"runtime\":{");
        kv(sb, "language", "java", false);
        kv(sb, "language_version", javaVer, true);
        kv(sb, "implementation", prop("java.vm.name", "JVM"), true);
        kv(sb, "vendor", prop("java.vendor", ""), true);
        kv(sb, "framework", framework, true);
        String contStr = detectContainer();
        if (contStr != null) kv(sb, "container", contStr, true);
        kv(sb, "sapi_or_host", sapi, true);
        String dm = prop("sun.arch.data.model", "");
        if ("64".equals(dm) || "32".equals(dm)) sb.append(",\"bitness\":").append(dm);
        sb.append(",\"reactive\":").append(hasWebFlux);
        kv(sb, "charset", prop("file.encoding", "UTF-8"), true);
        kv(sb, "timezone", TimeZone.getDefault().getID(), true);
        if (catBase.length() > 0) sb.append(",\"config_paths\":[").append(js(catBase + File.separator + "conf")).append(']');
        if (incDet) {
            sb.append(",\"details\":{\"jvm\":{");
            kv(sb, "vm_version", prop("java.vm.version", javaVer), false);
            kv(sb, "class_version", prop("java.class.version", ""), true);
            sb.append(",\"loaded_class_count\":").append(ManagementFactory.getClassLoadingMXBean().getLoadedClassCount());
            if (incGc) {
                sb.append(",\"thread_peak\":").append(thBean.getPeakThreadCount());
                sb.append(",\"thread_daemon\":").append(thBean.getDaemonThreadCount());
                if (isFull) {
                    int dl = probeDeadlocks(thBean);
                    if (dl >= 0) sb.append(",\"deadlocked_thread_count\":").append(dl);
                }
            }
            kv(sb, "servlet_api", hasJakarta ? "jakarta.servlet" : (hasJavax ? "javax.servlet" : "none"), true);
            String contVar = detectContainerVariant(hasWebFlux, hasNetty);
            if (contVar != null) kv(sb, "container_variant", contVar, true);
            sb.append(",\"dubbo_detected\":").append(hasDubbo);
            sb.append(",\"webflux_detected\":").append(hasWebFlux);
            sb.append(",\"grpc_detected\":").append(hasGrpc);
            String grpcVersion = hasGrpc ? detectVersion(
                    new String[]{"io.grpc.internal.GrpcUtil", "io.grpc.InternalChannelz", "io.grpc.internal.Channelz", "io.grpc.Server"},
                    new String[]{"io.grpc/grpc-core", "io.grpc/grpc-api"}) : "";
            if (grpcVersion.length() > 0) kv(sb, "grpc_version", grpcVersion, true);
            sb.append(",\"scg_detected\":").append(hasScg);
            String scgVersion = hasScg ? detectVersion(
                    new String[]{"org.springframework.cloud.gateway.handler.FilteringWebHandler",
                            "org.springframework.cloud.gateway.filter.GlobalFilter"},
                    new String[]{"org.springframework.cloud/spring-cloud-gateway-server",
                            "org.springframework.cloud/spring-cloud-gateway-server-webflux"}) : "";
            if (scgVersion.length() > 0) kv(sb, "scg_version", scgVersion, true);
            sb.append(",\"xxljob_detected\":").append(hasXxlJob);
            String xxlVersion = hasXxlJob ? detectVersion(
                    new String[]{"com.xxl.job.core.executor.XxlJobExecutor"},
                    new String[]{"com.xuxueli/xxl-job-core"}) : "";
            if (xxlVersion.length() > 0) kv(sb, "xxljob_version", xxlVersion, true);
            sb.append(",\"quartz_detected\":").append(hasQuartz);
            String quartzVersion = hasQuartz ? detectVersion(
                    new String[]{"org.quartz.core.QuartzScheduler", "org.quartz.impl.SchedulerRepository", "org.quartz.Scheduler"},
                    new String[]{"org.quartz-scheduler/quartz"}) : "";
            if (quartzVersion.length() > 0) kv(sb, "quartz_version", quartzVersion, true);
            sb.append(",\"netty_detected\":").append(hasNetty);
            boolean clClassesReadable = probeFieldAccessible(ClassLoader.class, "classes");
            boolean threadLocalsReadable = probeFieldAccessible(Thread.class, "threadLocals");
            boolean moduleRestricted = hasMethod(Class.class, "getModule", new Class[0])
                    && (!clClassesReadable || !threadLocalsReadable);
            sb.append(",\"module_access_restricted\":").append(moduleRestricted);
            sb.append(",\"classloader_classes_readable\":").append(clClassesReadable);
            sb.append(",\"thread_locals_readable\":").append(threadLocalsReadable);
            sb.append(",\"diagnostic_command\":").append(probeDiagnosticCommand());
            sb.append(",\"heap_dump\":").append(probeHeapDump());
            sb.append(",\"deadlock_detection\":").append(probeDeadlockSupport(thBean));
            sb.append(",\"lock_details\":").append(probeLockDetailsSupport(thBean));
            sb.append(",\"thread_cpu_time\":").append(probeThreadCpuTime(thBean));
            List<String> jargs = rtBean.getInputArguments();
            if (jargs != null && !jargs.isEmpty()) { sb.append(",\"input_args\":"); jarr(sb, jargs); }
            sb.append("}}");
        }
        sb.append('}');

        // host
        int[] winVer = (isWin && !isHs) ? probeWindowsVersion() : null;
        String rawOsVer = prop("os.version", "");
        String hostOsVer = (winVer != null && winVer[2] > 0)
                ? (winVer[0] + "." + winVer[1] + "." + winVer[2])
                : rawOsVer;
        sb.append(",\"host\":{");
        kv(sb, "hostname", detectHostname(warnings), false);
        kv(sb, "os_name", osName, true);
        kv(sb, "os_version", hostOsVer, true);
        if (winVer != null && winVer[2] > 0) {
            kv(sb, "kernel_version", String.valueOf(winVer[2]), true);
            sb.append(",\"os_build\":").append(winVer[2]);
        }
        String osArchVal = prop("os.arch", "unknown");
        kv(sb, "arch", osArchVal, true);
        if (isWin && !isHs) {
            kv(sb, "pe_arch", detectWinPeArch(osArchVal), true);
        }
        if (!isHs) {
            sb.append(",\"cpu_cores\":").append(Runtime.getRuntime().availableProcessors());
            OperatingSystemMXBean osBean = null;
            try {
                osBean = ManagementFactory.getOperatingSystemMXBean();
            } catch (Throwable t) {
                warnings.add("host.operating_system:unavailable");
            }
            if (osBean != null) {
                if (!isLinux) {
                    double la = probeLoadAvg(osBean);
                    if (la >= 0.0) sb.append(",\"load_avg\":[").append(la).append(']');
                }
                long[] osMem = probeOsMem(osBean);
                if (osMem != null) {
                    if (osMem[0] > 0) sb.append(",\"total_memory_bytes\":").append(osMem[0]);
                    if (osMem[1] >= 0) sb.append(",\"free_memory_bytes\":").append(osMem[1]);
                }
            }
        }
        sb.append('}');

        // process
        if (incProc) {
            sb.append(",\"process\":{");
            boolean f = true;
            long pid = probePid(rtBean, warnings);
            if (pid > 0) { sb.append("\"pid\":").append(pid); f = false; }
            String user = prop("user.name", "");
            if (user.length() > 0) { kv(sb, "user", user, !f); f = false; }
            if (!f) sb.append(',');
            sb.append("\"start_time_unix_ms\":").append(rtBean.getStartTime())
                .append(",\"uptime_sec\":").append(rtBean.getUptime() / 1000L)
                .append(",\"thread_count\":").append(thBean.getThreadCount())
                .append('}');
        }

        if (incCont) sb.append(",\"container\":{\"is_container\":false,\"runtime\":\"none\"}");
        if (incMem) appendMemory(sb, incGc);

        // capabilities
        sb.append(",\"capabilities\":{\"memory_resident\":true,\"collectible_plugin_loader\":true,\"non_blocking_only\":").append(hasWebFlux)
            .append(",\"websocket_upgrade\":").append(hasWs || hasWebFlux)
            .append(",\"http2_supported\":").append(hasClass("java.net.http.HttpClient"))
            .append(",\"http2_trailers\":false,\"downstream_chunked_streaming\":true")
            .append(",\"outbound_http\":true,\"outbound_tcp\":true,\"dns_resolve\":true,\"exec_subprocess\":true,\"fs_read\":true,\"fs_write_temp\":").append(tmpWritable)
            .append(",\"crypto_native\":");
        jarr(sb, probeCrypto());
        sb.append('}');

        // filesystem
        if (incFs) {
            String wd = prop("user.dir", "");
            File[] roots = null;
            try { roots = File.listRoots(); } catch (Throwable ignored) {}
            sb.append(",\"filesystem\":{");
            kv(sb, "path_separator", File.separator, false);
            kv(sb, "line_separator", prop("line.separator", "\n"), true);
            if (wd.length() > 0) kv(sb, "working_dir", wd, true);
            kv(sb, "app_root", catBase.length() > 0 ? (catBase + File.separator + "webapps") : wd, true);
            kv(sb, "temp_dir", tmpDir, true);
            sb.append(",\"temp_writable\":").append(tmpWritable);
            if (catBase.length() > 0) sb.append(",\"known_log_dirs\":[").append(js(catBase + File.separator + "logs")).append(']');
            appendFileRoots(sb, roots);
            if (incMounts) appendMounts(sb, roots);
            sb.append('}');
        }

        if (incNet) appendNetwork(sb, isFull, warnings);
        if (incExt) appendExtensions(sb, isFull, hasSpring, hasWebFlux, hasDubbo, hasJakarta, hasJavax);

        if (incEnv) {
            sb.append(",\"env\":{");
            try {
                boolean f = true;
                Map<String, String> envMap = System.getenv();
                if (envMap != null) {
                    for (Map.Entry<String, String> entry : envMap.entrySet()) {
                        String key = entry.getKey();
                        String value = entry.getValue();
                        if (key != null && key.length() > 0 && value != null) {
                            kv(sb, key, value, !f);
                            f = false;
                        }
                    }
                }
            } catch (Throwable ignored) {
                warnings.add("env:unavailable");
            }
            sb.append('}');
        }

        if (incProps) appendProperties(sb, warnings);

        if (incSec) {
            boolean hasSm = false;
            try { hasSm = (System.getSecurityManager() != null); } catch (Throwable ignored) {}
            List<String> tokenPrivs = new ArrayList<String>();
            boolean[] tokenKnown = new boolean[]{false};
            String[] integrityOut = new String[]{""};
            if (isWin) {
                collectWindowsTokenContext(tokenPrivs, tokenKnown, integrityOut);
            }
            sb.append(",\"security_context\":{\"sandbox_restrictions\":").append(hasSm ? "[\"java_security_manager\"]" : "[]")
                .append(",\"token_privileges\":");
            jarr(sb, tokenPrivs);
            sb.append(",\"token_privileges_known\":").append(tokenKnown[0]);
            if (integrityOut[0] != null && integrityOut[0].length() > 0) {
                kv(sb, "integrity_level", integrityOut[0], true);
            }
            sb.append('}');
        }

        if (isLinux && !isHs) appendRawLinux(sb, incCont, incProc);
        if (!warnings.isEmpty()) { sb.append(",\"warnings\":"); jarr(sb, warnings); }
        sb.append('}');

        out.put("data", utf8(sb.toString()));
    }

    private static void appendProperties(StringBuilder sb, List<String> warnings) {
        sb.append(",\"properties\":{");
        try {
            Properties props = System.getProperties();
            if (props != null) {
                boolean first = true;
                Enumeration<?> en;
                try {
                    en = props.propertyNames();
                } catch (Throwable ignored) {
                    en = props.keys();
                }
                while (en.hasMoreElements()) {
                    Object rawKey = en.nextElement();
                    if (rawKey == null) continue;
                    String key = String.valueOf(rawKey);
                    if (key.length() == 0) continue;
                    Object rawVal = (rawKey instanceof String) ? props.getProperty(key) : null;
                    if (rawVal == null) rawVal = props.get(rawKey);
                    if (rawVal == null) continue;
                    kv(sb, key, String.valueOf(rawVal), !first);
                    first = false;
                }
            }
        } catch (Throwable ignored) {
            warnings.add("properties:unavailable");
        }
        sb.append('}');
    }

    private static void appendRawLinux(StringBuilder sb, boolean incCont, boolean incProc) {
        sb.append(",\"raw_linux\":{\"dockerenv\":").append(new File("/.dockerenv").exists());
        String s;
        if (incCont) {
            if ((s = readSmall("/proc/1/cgroup", 4096)) != null) kv(sb, "cgroup1", s, true);
            if ((s = readSmall("/sys/fs/cgroup/memory.max", 128)) != null) kv(sb, "cg_v2_max", s, true);
            if ((s = readSmall("/sys/fs/cgroup/memory.current", 128)) != null) kv(sb, "cg_v2_cur", s, true);
            if ((s = readSmall("/sys/fs/cgroup/memory/memory.limit_in_bytes", 128)) != null) kv(sb, "cg_v1_max", s, true);
            if ((s = readSmall("/sys/fs/cgroup/memory/memory.usage_in_bytes", 128)) != null) kv(sb, "cg_v1_cur", s, true);
            if ((s = readSmall("/var/run/secrets/kubernetes.io/serviceaccount/namespace", 128)) != null) kv(sb, "k8s_ns_file", s, true);
        }
        if ((s = readSmall("/proc/loadavg", 128)) != null) kv(sb, "loadavg", s, true);
        if ((s = readSmall("/proc/uptime", 128)) != null) kv(sb, "uptime", s, true);
        if (incProc && (s = readSmall("/proc/self/status", 4096)) != null) kv(sb, "self_status", s, true);
        sb.append('}');
    }

    private static void appendMemory(StringBuilder sb, boolean incGc) {
        MemoryMXBean mb = ManagementFactory.getMemoryMXBean();
        MemoryUsage heap = mb.getHeapMemoryUsage();
        MemoryUsage nonHeap = mb.getNonHeapMemoryUsage();
        long max = heap.getMax() > 0 ? heap.getMax() : Runtime.getRuntime().maxMemory();

        sb.append(",\"memory\":{\"model\":\"process_heap\",\"heap_used_bytes\":").append(heap.getUsed())
            .append(",\"heap_committed_bytes\":").append(heap.getCommitted());
        if (max > 0 && max < Long.MAX_VALUE) sb.append(",\"heap_max_bytes\":").append(max);
        if (nonHeap.getUsed() >= 0) sb.append(",\"non_heap_used_bytes\":").append(nonHeap.getUsed());

        if (incGc) {
            List<String> names = new ArrayList<String>();
            long cnt = 0L, tm = 0L;
            for (GarbageCollectorMXBean gc : ManagementFactory.getGarbageCollectorMXBeans()) {
                if (gc.getName() != null) names.add(gc.getName());
                if (gc.getCollectionCount() > 0) cnt += gc.getCollectionCount();
                if (gc.getCollectionTime() > 0) tm += gc.getCollectionTime();
            }
            sb.append(",\"gc\":{\"collectors\":"); jarr(sb, names);
            sb.append(",\"total_count\":").append(cnt).append(",\"total_pause_ms\":").append(tm).append('}');
        }
        sb.append('}');
    }

    private static void appendFileRoots(StringBuilder sb, File[] roots) {
        if (roots == null || roots.length == 0) return;
        List<String> paths = new ArrayList<String>();
        for (int i = 0; i < roots.length; i++) {
            if (roots[i] == null) continue;
            String p = roots[i].getPath();
            if (p != null && p.length() > 0) paths.add(p);
        }
        if (paths.isEmpty()) return;
        sb.append(",\"file_roots\":");
        jarr(sb, paths);
    }

    private static void appendMounts(StringBuilder sb, File[] roots) {
        if (roots == null || roots.length == 0) return;
        sb.append(",\"mounts\":[");
        int count = 0;
        for (int i = 0; i < roots.length; i++) {
            if (roots[i] == null) continue;
            String p = roots[i].getPath();
            if (p == null || p.length() == 0) continue;
            if (count++ > 0) sb.append(',');
            sb.append("{\"path\":").append(js(p));
            try {
                Object t = File.class.getMethod("getTotalSpace").invoke(roots[i]);
                Object f = File.class.getMethod("getUsableSpace").invoke(roots[i]);
                sb.append(",\"total_bytes\":").append(t).append(",\"free_bytes\":").append(f);
            } catch (Throwable ignored) {}
            sb.append('}');
        }
        sb.append(']');
    }

    private static void appendNetwork(StringBuilder sb, boolean isFull, List<String> warnings) {
        List<String> localIps = new ArrayList<String>();
        StringBuilder ifJson = new StringBuilder();
        try {
            Enumeration<NetworkInterface> en = NetworkInterface.getNetworkInterfaces();
            while (en != null && en.hasMoreElements()) {
                NetworkInterface ni = en.nextElement();
                boolean isUp = invokeBool(ni, "isUp", true);
                boolean isLo = invokeBool(ni, "isLoopback", false);
                List<String> ips = new ArrayList<String>();
                Enumeration<InetAddress> addrs = ni.getInetAddresses();
                while (addrs != null && addrs.hasMoreElements()) {
                    String ip = addrs.nextElement().getHostAddress();
                    int pct = ip.indexOf('%');
                    if (pct >= 0) ip = ip.substring(0, pct);
                    ips.add(ip);
                    if (!isLo && isUp) localIps.add(ip);
                }
                if (isFull && !ips.isEmpty()) {
                    if (ifJson.length() > 0) ifJson.append(',');
                    ifJson.append("{\"name\":").append(js(ni.getName())).append(",\"ips\":"); jarr(ifJson, ips);
                    ifJson.append(",\"is_loopback\":").append(isLo).append(",\"is_up\":").append(isUp).append('}');
                }
            }
        } catch (Throwable t) {
            warnings.add("network.interfaces:unavailable");
        }
        sb.append(",\"network\":{\"local_ips\":"); jarr(sb, localIps);
        if (isFull && ifJson.length() > 0) sb.append(",\"interfaces\":[").append(ifJson).append(']');
        sb.append('}');
    }

    private static void appendExtensions(StringBuilder sb, boolean isFull, boolean sp, boolean wf, boolean db, boolean jk, boolean jx) {
        List<String> drivers = new ArrayList<String>(), mods = new ArrayList<String>(), fws = new ArrayList<String>();
        String[][] tbl = {
            {"mysql", "com.mysql.cj.jdbc.Driver"}, {"mysql", "com.mysql.jdbc.Driver"},
            {"postgresql", "org.postgresql.Driver"}, {"oracle", "oracle.jdbc.OracleDriver"},
            {"sqlserver", "com.microsoft.sqlserver.jdbc.SQLServerDriver"}, {"mariadb", "org.mariadb.jdbc.Driver"},
            {"sqlite", "org.sqlite.JDBC"}, {"redis", "redis.clients.jedis.Jedis"},
            {"redis", "io.lettuce.core.RedisClient"}, {"mongodb", "com.mongodb.client.MongoClients"},
            {"kafka", "org.apache.kafka.clients.producer.KafkaProducer"}
        };
        for (String[] row : tbl) {
            if (hasClass(row[1])) { drivers.add(row[0]); mods.add(row[1]); }
        }
        if (sp) fws.add("spring-mvc");
        if (wf) fws.add("spring-webflux");
        if (db) fws.add("dubbo");
        if (jk) fws.add("jakarta-servlet");
        if (jx) fws.add("javax-servlet");
        sb.append(",\"extensions\":{\"loaded_count\":").append(drivers.size() + fws.size())
            .append(",\"db_drivers\":"); jarr(sb, drivers);
        sb.append(",\"web_frameworks\":"); jarr(sb, fws);
        if (isFull && !mods.isEmpty()) { sb.append(",\"modules\":"); jarr(sb, mods); }
        sb.append('}');
    }

    private static long probePid(RuntimeMXBean rtBean, List<String> warnings) {
        try {
            Class<?> ph = Class.forName("java.lang.ProcessHandle");
            return ((Long) ph.getMethod("pid").invoke(ph.getMethod("current").invoke(null))).longValue();
        } catch (Throwable ignored) {}
        String n = rtBean.getName();
        int at = n != null ? n.indexOf('@') : -1;
        if (at > 0) {
            try { return Long.parseLong(n.substring(0, at)); } catch (Throwable ignored) {}
        }
        warnings.add("process.pid:unavailable");
        return -1L;
    }

    private static int probeDeadlocks(ThreadMXBean tb) {
        try {
            long[] ids = (long[]) ThreadMXBean.class.getMethod("findDeadlockedThreads").invoke(tb);
            return ids == null ? 0 : ids.length;
        } catch (Throwable ignored) { return -1; }
    }

    private static double probeLoadAvg(OperatingSystemMXBean osb) {
        try { return ((Double) OperatingSystemMXBean.class.getMethod("getSystemLoadAverage").invoke(osb)).doubleValue(); }
        catch (Throwable ignored) { return -1.0; }
    }

    private static long[] probeOsMem(OperatingSystemMXBean osb) {
        try {
            Class<?> sunIf = Class.forName("com.sun.management.OperatingSystemMXBean");
            if (!sunIf.isInstance(osb)) return null;
            long t = -1L, f = -1L;
            try { t = ((Long) sunIf.getMethod("getTotalMemorySize").invoke(osb)).longValue(); } catch (Throwable ignored) {}
            if (t <= 0) { try { t = ((Long) sunIf.getMethod("getTotalPhysicalMemorySize").invoke(osb)).longValue(); } catch (Throwable ignored) {} }
            try { f = ((Long) sunIf.getMethod("getFreeMemorySize").invoke(osb)).longValue(); } catch (Throwable ignored) {}
            if (f < 0) { try { f = ((Long) sunIf.getMethod("getFreePhysicalMemorySize").invoke(osb)).longValue(); } catch (Throwable ignored) {} }
            return t > 0 ? new long[]{t, f} : null;
        } catch (Throwable ignored) { return null; }
    }

    private static List<String> probeCrypto() {
        List<String> out = new ArrayList<String>();
        try { Cipher.getInstance("AES/GCM/NoPadding"); out.add("aes-256-gcm"); } catch (Throwable ignored) {}
        try { Cipher.getInstance("ChaCha20-Poly1305"); out.add("chacha20-poly1305"); } catch (Throwable ignored) {}
        try { Mac.getInstance("HmacSHA256"); out.add("hmac-sha256"); } catch (Throwable ignored) {}
        try { KeyAgreement.getInstance("X25519"); out.add("x25519"); } catch (Throwable ignored) {}
        try { KeyAgreement.getInstance("ECDH"); out.add("p256"); } catch (Throwable ignored) {}
        try { Signature.getInstance("Ed25519"); out.add("ed25519"); } catch (Throwable ignored) {}
        return out;
    }

    private static String detectContainer() {
        if (prop("inforsuite.home", "").length() > 0 || prop("com.cvicse.inforsuite.aas.instanceRoot", "").length() > 0
                || hasClass("com.cvicse.inforsuite.enterprise.web.WebModule") || hasClass("com.cvicse.loong.enterprise.web.WebModule")
                || hasField("org.apache.catalina.core.StandardContext", "iasFilterMaps")) return "InforSuite";
        if (prop("com.sun.aas.instanceRoot", "").length() > 0 || hasClass("com.sun.enterprise.web.WebModule")) return "GlassFish";
        if (prop("tongweb.root", "").length() > 0 || prop("tongweb.base", "").length() > 0 || prop("tongweb.home", "").length() > 0
                || hasClass("com.tongweb.catalina.core.StandardContext") || hasClass("com.tongweb.web.thor.core.ThorStandardContext")
                || hasClass("com.tongweb.server.core.StandardContext") || hasClass("com.tongweb.server.Server")) return "TongWeb";
        if (prop("bes.home", "").length() > 0 || prop("com.bes.instanceRoot", "").length() > 0 || prop("com.bes.installRoot", "").length() > 0
                || hasClass("com.bes.enterprise.webtier.core.StandardContext")) return "BES";
        if (prop("apusic.home", "").length() > 0 || prop("com.apusic.domain.home", "").length() > 0
                || hasClass("com.apusic.web.container.WebContainer")) return "Apusic";
        if (prop("weblogic.Name", "").length() > 0 || hasClass("weblogic.Server") || hasClass("weblogic.servlet.internal.WebAppServletContext")) return "WebLogic";
        if (prop("wlp.install.dir", "").length() > 0) return "Open Liberty";
        if (prop("was.install.root", "").length() > 0 || hasClass("com.ibm.ws.runtime.component.ApplicationMgr") || hasClass("com.ibm.ws.webcontainer.webapp.WebApp")) return "WebSphere";
        if (prop("resin.home", "").length() > 0 || hasClass("com.caucho.server.resin.Resin") || hasClass("com.caucho.server.webapp.WebApp") || hasClass("com.caucho.server.http.Application")) return "Resin";
        if (prop("catalina.base", "").length() > 0 || hasClass("org.apache.catalina.startup.Tomcat")) return "Apache Tomcat";
        if (prop("jetty.home", "").length() > 0 || hasClass("org.eclipse.jetty.server.Server") || hasClass("org.mortbay.jetty.Server") || hasClass("org.mortbay.jetty.servlet.WebApplicationContext")) return "Eclipse Jetty";
        if (hasClass("io.undertow.Undertow") || hasClass("io.undertow.servlet.handlers.ServletRequestContext")) return "Undertow";
        if (hasClass("org.apache.catalina.core.StandardContext")) return "Apache Tomcat";
        if (hasClass("org.apache.dubbo.rpc.Protocol") || hasClass("com.alibaba.dubbo.rpc.Protocol")) return "Apache Dubbo";
        if (hasClass("io.grpc.Server") || hasClass("io.grpc.InternalChannelz") || hasClass("io.grpc.internal.Channelz")) return "gRPC";
        if (hasClass("com.xxl.job.core.executor.XxlJobExecutor")) return "XXL-JOB";
        if (hasClass("org.quartz.impl.SchedulerRepository") || hasClass("org.quartz.Scheduler")) return "Quartz";
        if (hasClass("reactor.netty.http.server.HttpServer")
                || hasClass("reactor.ipc.netty.http.server.HttpServer")) return "Reactor Netty";
        if (hasClass("io.netty.channel.ChannelPipeline")) return "Netty";
        return null;
    }

    private static String detectContainerVariant(boolean hasWebFlux, boolean hasNetty) {
        if (prop("inforsuite.home", "").length() > 0 || prop("com.cvicse.inforsuite.aas.instanceRoot", "").length() > 0
                || hasClass("com.cvicse.inforsuite.enterprise.web.WebModule") || hasClass("com.cvicse.loong.enterprise.web.WebModule")
                || hasField("org.apache.catalina.core.StandardContext", "iasFilterMaps")) return "inforsuite";
        if (prop("com.sun.aas.instanceRoot", "").length() > 0 || hasClass("com.sun.enterprise.web.WebModule")) return "glassfish";
        if (prop("tongweb.root", "").length() > 0 || prop("tongweb.base", "").length() > 0 || prop("tongweb.home", "").length() > 0
                || hasClass("com.tongweb.catalina.core.StandardContext") || hasClass("com.tongweb.web.thor.core.ThorStandardContext")
                || hasClass("com.tongweb.server.core.StandardContext") || hasClass("com.tongweb.server.Server")) return "tongweb";
        if (prop("bes.home", "").length() > 0 || prop("com.bes.instanceRoot", "").length() > 0 || prop("com.bes.installRoot", "").length() > 0
                || hasClass("com.bes.enterprise.webtier.core.StandardContext")) return "bes";
        if (prop("apusic.home", "").length() > 0 || prop("com.apusic.domain.home", "").length() > 0
                || hasClass("com.apusic.web.container.WebContainer")) return "apusic";
        if (prop("weblogic.Name", "").length() > 0 || hasClass("weblogic.Server") || hasClass("weblogic.servlet.internal.WebAppServletContext")) return "weblogic";
        if (prop("wlp.install.dir", "").length() > 0 || prop("was.install.root", "").length() > 0 || hasClass("com.ibm.ws.runtime.component.ApplicationMgr") || hasClass("com.ibm.ws.webcontainer.webapp.WebApp")) return "websphere";
        if (prop("resin.home", "").length() > 0 || hasClass("com.caucho.server.resin.Resin") || hasClass("com.caucho.server.webapp.WebApp") || hasClass("com.caucho.server.http.Application")) {
            return (!hasClass("com.caucho.server.webapp.WebApp") && hasClass("com.caucho.server.http.Application")) ? "resin2" : "resin";
        }
        if (prop("catalina.base", "").length() > 0 || hasClass("org.apache.catalina.startup.Tomcat")) return "tomcat";
        if (prop("jetty.home", "").length() > 0 || hasClass("org.eclipse.jetty.server.Server") || hasClass("org.mortbay.jetty.Server") || hasClass("org.mortbay.jetty.servlet.WebApplicationContext")) {
            return (!hasClass("org.eclipse.jetty.server.Server") && !hasClass("org.mortbay.jetty.handler.ContextHandler") && hasClass("org.mortbay.jetty.servlet.WebApplicationContext")) ? "jetty5" : "jetty";
        }
        if (hasClass("io.undertow.Undertow") || hasClass("io.undertow.servlet.handlers.ServletRequestContext")) return "undertow";
        if (hasClass("org.apache.catalina.core.StandardContext")) return "tomcat";
        if (hasClass("org.apache.dubbo.rpc.Protocol") || hasClass("com.alibaba.dubbo.rpc.Protocol")) return "rpc";
        if (hasClass("io.grpc.Server") || hasClass("io.grpc.InternalChannelz") || hasClass("io.grpc.internal.Channelz")) return "rpc";
        if (hasClass("com.xxl.job.core.executor.XxlJobExecutor")) return "scheduler";
        if (hasClass("org.quartz.impl.SchedulerRepository") || hasClass("org.quartz.Scheduler")) return "scheduler";
        if (hasWebFlux) return "spring_webflux";
        if (hasNetty) return "netty";
        return null;
    }

    private static boolean hasField(String clsName, String fldName) {
        try {
            Class<?> c = resolveCls(clsName);
            if (c == null) return false;
            c.getDeclaredField(fldName);
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    private static boolean hasMethod(Class<?> owner, String name, Class<?>[] params) {
        if (owner == null) return false;
        try {
            owner.getMethod(name, params);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean probeFieldAccessible(Class<?> owner, String fieldName) {
        try {
            Field f = owner.getDeclaredField(fieldName);
            f.setAccessible(true);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean probeDiagnosticCommand() {
        try {
            MBeanServer server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = new ObjectName("com.sun.management:type=DiagnosticCommand");
            if (!server.isRegistered(name)) return false;
            MBeanInfo info = server.getMBeanInfo(name);
            if (info == null) return false;
            MBeanOperationInfo[] ops = info.getOperations();
            if (ops == null) return false;
            for (int i = 0; i < ops.length; i++) {
                if ("gcClassHistogram".equals(ops[i].getName())) return true;
            }
        } catch (Throwable ignored) {}
        return false;
    }

    private static boolean probeHeapDump() {
        try {
            MBeanServer server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = new ObjectName("com.sun.management:type=HotSpotDiagnostic");
            if (server.isRegistered(name)) return true;
        } catch (Throwable ignored) {}
        try {
            Class.forName("com.sun.management.HotSpotDiagnosticMXBean", false, ManagementFactory.class.getClassLoader());
            return true;
        } catch (Throwable ignored) {}
        return false;
    }

    private static boolean probeDeadlockSupport(ThreadMXBean tb) {
        if (tb == null) return false;
        Class<?> tc = tb.getClass();
        return hasMethod(tc, "findDeadlockedThreads", new Class[0])
                || hasMethod(tc, "findMonitorDeadlockedThreads", new Class[0]);
    }

    private static boolean probeLockDetailsSupport(ThreadMXBean tb) {
        if (tb == null) return false;
        return hasMethod(tb.getClass(), "getThreadInfo", new Class[]{long[].class, Boolean.TYPE, Boolean.TYPE});
    }

    private static boolean probeThreadCpuTime(ThreadMXBean tb) {
        if (tb == null) return false;
        try {
            return tb.isThreadCpuTimeSupported() && tb.isThreadCpuTimeEnabled();
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String detectHostname(List<String> w) {
        try { String h = InetAddress.getLocalHost().getHostName(); if (h != null && h.length() > 0) return h; }
        catch (Throwable ignored) { w.add("host.hostname:fallback"); }
        return "";
    }

    private static boolean invokeBool(Object target, String method, boolean def) {
        try { return ((Boolean) target.getClass().getMethod(method).invoke(target)).booleanValue(); }
        catch (Throwable ignored) { return def; }
    }

    private static boolean hasClass(String n) {
        return resolveCls(n) != null;
    }

    private static String detectVersion(String[] classNames, String[] pomPaths) {
        for (int i = 0; i < classNames.length; i++) {
            Class<?> cls = resolveCls(classNames[i]);
            if (cls == null) continue;
            String version = packageVersion(cls);
            if (version.length() > 0) return version;
            for (int p = 0; p < pomPaths.length; p++) {
                version = pomVersion(cls, pomPaths[p]);
                if (version.length() > 0) return version;
            }
            version = reflectedVersion(cls);
            if (version.length() > 0) return version;
        }
        return "";
    }

    private static String packageVersion(Class<?> cls) {
        try {
            Package pkg = cls.getPackage();
            if (pkg != null) {
                String version = pkg.getImplementationVersion();
                if (version != null && version.length() > 0) return version;
                version = pkg.getSpecificationVersion();
                if (version != null && version.length() > 0) return version;
            }
        } catch (Throwable ignored) {}
        return "";
    }

    private static String pomVersion(Class<?> cls, String pomPath) {
        String resource = "META-INF/maven/" + pomPath + "/pom.properties";
        InputStream in = null;
        try {
            ClassLoader cl = cls.getClassLoader();
            if (cl != null) in = cl.getResourceAsStream(resource);
            if (in == null) in = cls.getResourceAsStream("/" + resource);
            if (in == null) {
                ClassLoader tc = Thread.currentThread().getContextClassLoader();
                if (tc != null) in = tc.getResourceAsStream(resource);
            }
            if (in == null) return "";
            Properties props = new Properties();
            props.load(in);
            String version = props.getProperty("version");
            return version != null ? version : "";
        } catch (Throwable ignored) {
            return "";
        } finally {
            if (in != null) { try { in.close(); } catch (Throwable ignored) {} }
        }
    }

    private static String reflectedVersion(Class<?> cls) {
        Class<?> cur = cls;
        while (cur != null && cur != Object.class) {
            String[] fields = new String[]{"VERSION", "VERSION_STRING", "IMPLEMENTATION_VERSION"};
            for (int i = 0; i < fields.length; i++) {
                try {
                    Field f = cur.getDeclaredField(fields[i]);
                    if (!Modifier.isStatic(f.getModifiers()) || f.getType() != String.class) continue;
                    f.setAccessible(true);
                    Object value = f.get(null);
                    if (value instanceof String && ((String) value).length() > 0) return (String) value;
                } catch (Throwable ignored) {}
            }
            try {
                Method[] methods = cur.getDeclaredMethods();
                for (int i = 0; i < methods.length; i++) {
                    Method m = methods[i];
                    if (!Modifier.isStatic(m.getModifiers()) || m.getParameterTypes().length != 0
                            || m.getReturnType() != String.class) continue;
                    if (!"getVersion".equals(m.getName()) && !"version".equals(m.getName())) continue;
                    m.setAccessible(true);
                    Object value = m.invoke(null, new Object[0]);
                    if (value instanceof String && ((String) value).length() > 0) return (String) value;
                }
            } catch (Throwable ignored) {}
            cur = cur.getSuperclass();
        }
        return "";
    }

    private static Class<?> resolveCls(String name) {
        List<ClassLoader> q = new ArrayList<ClassLoader>();
        ClassLoader tc = Thread.currentThread().getContextClassLoader();
        if (tc != null) q.add(tc);
        ClassLoader pl = DiagSysInfoPlugin.class.getClassLoader();
        if (pl != null && !q.contains(pl)) q.add(pl);
        for (int i = 0; i < q.size(); i++) {
            ClassLoader cl = q.get(i);
            try { return Class.forName(name, false, cl); } catch (Throwable ignored) {}
            ClassLoader p = cl.getParent();
            if (p != null && !q.contains(p)) q.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !q.contains(d)) q.add(d);
        }
        try { return Class.forName(name); } catch (Throwable ignored) { return null; }
    }

    private static String readSmall(String p, int max) {
        FileInputStream fis = null;
        try {
            File f = new File(p);
            if (!f.exists() || !f.canRead()) return null;
            fis = new FileInputStream(f);
            byte[] buf = new byte[max];
            int tot = 0, n;
            while (tot < max && (n = fis.read(buf, tot, max - tot)) > 0) tot += n;
            return new String(buf, 0, tot, "UTF-8");
        } catch (Throwable ignored) { return null; }
        finally { if (fis != null) { try { fis.close(); } catch (Throwable ignored) {} } }
    }

    private static String prop(String k, String def) {
        try { String v = System.getProperty(k); return (v != null && v.length() > 0) ? v : def; } catch (Throwable t) { return def; }
    }

    private static String getArg(Hashtable a, String k, String def) {
        byte[] b = (byte[]) a.get(k);
        if (b == null || b.length == 0) return def;
        try { return new String(b, "UTF-8"); } catch (Throwable t) { return def; }
    }

    private static boolean ovBool(Hashtable a, String k, boolean def) {
        String v = getArg(a, k, "");
        return "1".equals(v) || "true".equals(v) ? true : ("0".equals(v) || "false".equals(v) ? false : def);
    }

    private static boolean hasSec(String csv, String n) { return ("," + csv + ",").indexOf("," + n + ",") >= 0; }
    private static void kv(StringBuilder sb, String k, String v, boolean c) { if (c) sb.append(','); sb.append(js(k)).append(':').append(js(v)); }
    private static void jarr(StringBuilder sb, List<String> v) {
        sb.append('[');
        for (int i = 0; i < v.size(); i++) { if (i > 0) sb.append(','); sb.append(js(v.get(i))); }
        sb.append(']');
    }

    private static String js(String s) {
        if (s == null) return "null";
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

    private static String detectWinPeArch(String osArch) {
        String model = prop("sun.arch.data.model", "");
        if ("64".equals(model)) return "x86_64";
        if ("32".equals(model)) return "x86";
        String s = osArch == null ? "" : osArch.toLowerCase();
        if (s.indexOf("64") >= 0) return "x86_64";
        return "x86";
    }

    private static int[] probeWindowsVersion() {
        int[] ver = probeWindowsVersionFfm();
        if (ver != null && ver[2] > 0) return ver;
        String out = runBoundedWinCmd(new String[]{"cmd.exe", "/c", "ver"}, 2000L);
        if (out != null && out.length() > 0) {
            int lb = out.indexOf('[');
            int rb = out.indexOf(']', lb >= 0 ? lb : 0);
            String sub = (lb >= 0 && rb > lb) ? out.substring(lb + 1, rb) : out;
            int sp = sub.lastIndexOf(' ');
            if (sp >= 0) sub = sub.substring(sp + 1);
            String[] parts = sub.trim().split("\\.");
            if (parts.length >= 3) {
                try {
                    int maj = Integer.parseInt(parts[0].trim());
                    int min = Integer.parseInt(parts[1].trim());
                    int bld = Integer.parseInt(parts[2].trim());
                    if (bld > 0) return new int[]{maj, min, bld};
                } catch (Throwable ignored) {}
            }
        }
        return null;
    }

    private static int[] probeWindowsVersionFfm() {
        Object arena = null;
        try {
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
            Class fdCls = Class.forName("java.lang.foreign.FunctionDescriptor");
            Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
            Class mlCls = Class.forName("java.lang.foreign.MemoryLayout");
            Class msCls = Class.forName("java.lang.foreign.MemorySegment");
            Class arenaCls = Class.forName("java.lang.foreign.Arena");
            Class optCls = Class.forName("java.lang.foreign.Linker$Option");
            Class mhCls = Class.forName("java.lang.invoke.MethodHandle");
            Class optOptCls = Class.forName("java.util.Optional");

            arena = arenaCls.getMethod("ofConfined", new Class[0]).invoke(null, new Object[0]);
            Object ntdll = slCls.getMethod("libraryLookup", new Class[]{String.class, arenaCls}).invoke(null, new Object[]{"ntdll", arena});
            Object opt = slCls.getMethod("find", new Class[]{String.class}).invoke(ntdll, new Object[]{"RtlGetVersion"});
            if (!Boolean.TRUE.equals(optOptCls.getMethod("isPresent", new Class[0]).invoke(opt, new Object[0]))) return null;
            Object sym = optOptCls.getMethod("get", new Class[0]).invoke(opt, new Object[0]);

            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            Object ptrL = vlCls.getField("ADDRESS").get(null);
            Object i32L = vlCls.getField("JAVA_INT").get(null);
            Object arr = Array.newInstance(mlCls, 1);
            Array.set(arr, 0, ptrL);
            Object desc = fdCls.getMethod("of", new Class[]{mlCls, arr.getClass()}).invoke(null, new Object[]{i32L, arr});
            Object emptyOpts = Array.newInstance(optCls, 0);
            Object mh = linkerCls.getMethod("downcallHandle", new Class[]{msCls, fdCls, emptyOpts.getClass()})
                    .invoke(linker, new Object[]{sym, desc, emptyOpts});

            Object seg = arenaCls.getMethod("allocate", new Class[]{Long.TYPE, Long.TYPE}).invoke(arena, new Object[]{new Long(284L), new Long(4L)});
            Class ofIntCls = Class.forName("java.lang.foreign.ValueLayout$OfInt");
            msCls.getMethod("set", new Class[]{ofIntCls, Long.TYPE, Integer.TYPE}).invoke(seg, new Object[]{i32L, new Long(0L), new Integer(284)});
            int rc = ((Integer) mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class})
                    .invoke(mh, new Object[]{new Object[]{seg}})).intValue();
            if (rc != 0) return null;
            Method getIntM = msCls.getMethod("get", new Class[]{ofIntCls, Long.TYPE});
            int maj = ((Integer) getIntM.invoke(seg, new Object[]{i32L, new Long(4L)})).intValue();
            int min = ((Integer) getIntM.invoke(seg, new Object[]{i32L, new Long(8L)})).intValue();
            int bld = ((Integer) getIntM.invoke(seg, new Object[]{i32L, new Long(12L)})).intValue();
            if (bld > 0) return new int[]{maj, min, bld};
        } catch (Throwable ignored) {
        } finally {
            if (arena != null) {
                try { Class.forName("java.lang.foreign.Arena").getMethod("close", new Class[0]).invoke(arena, new Object[0]); } catch (Throwable ignored) {}
            }
        }
        return null;
    }

    private static void collectWindowsTokenContext(List<String> privs, boolean[] knownOut, String[] integrityOut) {
        String privOut = runBoundedWinCmd(new String[]{"whoami", "/priv", "/fo", "csv", "/nh"}, 2500L);
        if (privOut != null && privOut.trim().length() > 0) {
            knownOut[0] = true;
            String[] lines = privOut.split("\\r?\\n");
            for (int i = 0; i < lines.length; i++) {
                String line = lines[i].trim();
                if (line.length() == 0) continue;
                int seIdx = line.indexOf("Se");
                int pIdx = line.indexOf("Privilege", seIdx >= 0 ? seIdx : 0);
                if (seIdx >= 0 && pIdx > seIdx) {
                    String name = line.substring(seIdx, pIdx + 9);
                    int q = name.indexOf('"');
                    if (q > 0) name = name.substring(0, q);
                    if ((line.indexOf("Enabled") >= 0 || line.indexOf("\u5df2\u542f\u7528") >= 0) && !privs.contains(name)) {
                        privs.add(name);
                    }
                }
            }
        }
        String grpOut = runBoundedWinCmd(new String[]{"whoami", "/groups", "/fo", "csv", "/nh"}, 2500L);
        if (grpOut != null) {
            if (grpOut.indexOf("S-1-16-16384") >= 0) integrityOut[0] = "System";
            else if (grpOut.indexOf("S-1-16-12288") >= 0) integrityOut[0] = "High";
            else if (grpOut.indexOf("S-1-16-8448") >= 0 || grpOut.indexOf("S-1-16-8192") >= 0) integrityOut[0] = "Medium";
            else if (grpOut.indexOf("S-1-16-4096") >= 0) integrityOut[0] = "Low";
            else if (grpOut.indexOf("S-1-16-0") >= 0) integrityOut[0] = "Untrusted";
        }
    }

    private static String runBoundedWinCmd(String[] argv, long timeoutMs) {
        Process p = null;
        try {
            p = new ProcessBuilder(argv).redirectErrorStream(true).start();
            try { p.getOutputStream().close(); } catch (Throwable ignored) {}
            BufferedReader br = new BufferedReader(new InputStreamReader(p.getInputStream()));
            StringBuilder sb = new StringBuilder();
            long deadline = System.currentTimeMillis() + timeoutMs;
            while (System.currentTimeMillis() < deadline) {
                while (br.ready()) {
                    String line = br.readLine();
                    if (line == null) break;
                    sb.append(line).append('\n');
                }
                try {
                    p.exitValue();
                    String tail;
                    while ((tail = br.readLine()) != null) sb.append(tail).append('\n');
                    return sb.toString();
                } catch (IllegalThreadStateException running) {
                    Thread.sleep(20L);
                }
            }
        } catch (Throwable ignored) {
        } finally {
            if (p != null) { try { p.destroy(); } catch (Throwable ignored) {} }
        }
        return null;
    }
}
