import javax.tools.JavaCompiler;
import javax.tools.ToolProvider;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.lang.instrument.ClassDefinition;
import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.net.URL;
import java.net.URLClassLoader;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.jar.Attributes;
import java.util.jar.JarEntry;
import java.util.jar.JarOutputStream;
import java.util.jar.Manifest;
import java.util.zip.GZIPInputStream;

public final class JavaContainerSplitHarness {

    private static byte[] readAllBytes(File file) throws Exception {
        FileInputStream in = new FileInputStream(file);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }

    private static void writeText(File root, String relPath, String content) throws Exception {
        File target = new File(root, relPath);
        File parent = target.getParentFile();
        if (parent != null && !parent.exists() && !parent.mkdirs()) {
            throw new RuntimeException("mkdirs failed: " + parent);
        }
        FileOutputStream out = new FileOutputStream(target);
        out.write(content.getBytes("UTF-8"));
        out.close();
    }

    private static File compileSources(File workRoot, String envName, String[][] files) throws Exception {
        File srcDir = new File(workRoot, envName + "-src");
        File outDir = new File(workRoot, envName + "-classes");
        if (!outDir.exists() && !outDir.mkdirs()) throw new RuntimeException("mkdirs failed: " + outDir);
        List args = new ArrayList();
        args.add("-g:none");
        args.add("-d");
        args.add(outDir.getAbsolutePath());
        for (int i = 0; i < files.length; i++) {
            writeText(srcDir, files[i][0], files[i][1]);
            args.add(new File(srcDir, files[i][0]).getAbsolutePath());
        }
        JavaCompiler compiler = ToolProvider.getSystemJavaCompiler();
        if (compiler == null) throw new RuntimeException("System JavaCompiler unavailable");
        int rc = compiler.run(null, null, null, (String[]) args.toArray(new String[args.size()]));
        if (rc != 0) throw new RuntimeException("javac failed for fixture " + envName + " rc=" + rc);
        return outDir;
    }

    private static final class IsolatedPluginLoader extends ClassLoader {
        IsolatedPluginLoader(ClassLoader parent) { super(parent); }
        Object instantiate(byte[] bytes) throws Exception {
            Class cls = defineClass(null, bytes, 0, bytes.length);
            return cls.newInstance();
        }
    }

    private static Object loadPluginUnderActiveAdapter(ClassLoader envLoader, Class activeAdapterClass, byte[] pluginBytes) throws Exception {
        if (activeAdapterClass != null && ClassLoader.class.isAssignableFrom(activeAdapterClass)) {
            ClassLoader adapterInstance = (ClassLoader) activeAdapterClass.getConstructor(new Class[]{ClassLoader.class})
                    .newInstance(new Object[]{envLoader});
            byte[] bridgeBytes = readAllBytes(new File(connectorBridgeDir, "ConnectorBridgeLoader.class"));
            Class childLoaderCls = (Class) activeAdapterClass.getMethod("define", new Class[]{byte[].class})
                    .invoke(adapterInstance, new Object[]{bridgeBytes});
            ClassLoader connectorLoader = (ClassLoader) childLoaderCls.getConstructor(new Class[]{ClassLoader.class})
                    .newInstance(new Object[]{adapterInstance});
            Class pluginCls = (Class) childLoaderCls.getMethod("define", new Class[]{byte[].class})
                    .invoke(connectorLoader, new Object[]{pluginBytes});
            return pluginCls.newInstance();
        }
        return new IsolatedPluginLoader(envLoader).instantiate(pluginBytes);
    }

    private static File connectorBridgeDir;

    private static ByteArrayOutputStream buildConnectorChildLoaderBytes() throws Exception {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] b = readAllBytes(new File(connectorBridgeDir, "ConnectorBridgeLoader.class"));
        out.write(b);
        return out;
    }

    private static Map execPlugin(Object plugin, Map args) {
        Map out = new LinkedHashMap();
        if (!plugin.equals(new Object[]{"exec", args, out})) {
            throw new RuntimeException("Plugin ABI rejected: " + plugin.getClass().getName());
        }
        return out;
    }

    private static String decodeSnapshotJson(Map out) throws Exception {
        if (!"1".equals(String.valueOf(out.get("ok")))) {
            throw new RuntimeException("Expected ok=1, got: " + out);
        }
        byte[] raw = (byte[]) out.get("d");
        if (raw == null) throw new RuntimeException("Missing snapshot payload d: " + out);
        if ("g".equals(String.valueOf(out.get("z")))) {
            GZIPInputStream gz = new GZIPInputStream(new ByteArrayInputStream(raw));
            ByteArrayOutputStream buf = new ByteArrayOutputStream();
            byte[] tmp = new byte[4096];
            int n;
            while ((n = gz.read(tmp)) != -1) buf.write(tmp, 0, n);
            gz.close();
            return new String(buf.toByteArray(), "UTF-8");
        }
        return new String(raw, "UTF-8");
    }

    private static void assertContains(String label, String text, String needle) {
        if (text == null || text.indexOf(needle) < 0) {
            throw new RuntimeException(label + ": expected '" + needle + "' in:\n" + text);
        }
    }

    private static void assertNotContains(String label, String text, String needle) {
        if (text != null && text.indexOf(needle) >= 0) {
            throw new RuntimeException(label + ": unexpected '" + needle + "' in:\n" + text);
        }
    }

    private static void assertErrorCode(String label, Map out, String expectedCode) {
        if (!"0".equals(String.valueOf(out.get("ok"))) || !expectedCode.equals(String.valueOf(out.get("error_code")))) {
            throw new RuntimeException(label + ": expected error_code=" + expectedCode + ", got: " + out);
        }
    }

    private static void assertProbe(byte[] probeBytes, ClassLoader envLoader, String wantPrimary, String wantLayer) throws Exception {
        Object probe = new IsolatedPluginLoader(envLoader).instantiate(probeBytes);
        Map args = new LinkedHashMap();
        args.put("a", "probe");
        String json = decodeSnapshotJson(execPlugin(probe, args));
        assertContains("probe(" + wantPrimary + ")", json, "\"container_type\":\"" + wantPrimary + "\"");
        if (wantLayer != null && wantLayer.length() > 0) {
            assertContains("probeLayer(" + wantLayer + ")", json, "\"" + wantLayer + "\"");
        }
    }

    private static String catalinaFamilySources(String pkg, String ctxClass, boolean inforSuite, boolean glassFish) {
        String filterMapField = inforSuite ? "public FilterMap[] iasFilterMaps = new FilterMap[0];" : "public FilterMap[] filterMaps = new FilterMap[0];";
        String findFilterMapsBody = inforSuite ? "return iasFilterMaps;" : "return filterMaps;";
        return "package " + pkg + ";\n" +
            "import java.net.*;\n" +
            "import java.util.*;\n" +
            "public class " + ctxClass + " implements Context {\n" +
            "  public String path = \"/app\";\n" +
            "  public Map filterDefs = new LinkedHashMap();\n" +
            "  public Map filterConfigs = new LinkedHashMap();\n" +
            "  " + filterMapField + "\n" +
            "  public List children = new ArrayList();\n" +
            "  public Map servletMappings = new LinkedHashMap();\n" +
            "  public Object[] applicationEventListenersObjects = new Object[0];\n" +
            "  public Pipeline pipeline = new Pipeline();\n" +
            "  public Host parent;\n" +
            "  public ServletCtx servletContext = new ServletCtx();\n" +
            "  public String getPath() { return path; }\n" +
            "  public String getDocBase() { return \"/var/www/app\"; }\n" +
            "  public String getStateName() { return \"STARTED\"; }\n" +
            "  public String getDisplayName() { return \"App\"; }\n" +
            "  public Object getParent() { return parent; }\n" +
            "  public Pipeline getPipeline() { return pipeline; }\n" +
            "  public Object getServletContext() { return servletContext; }\n" +
            "  public Object[] findFilterDefs() { return filterDefs.values().toArray(new FilterDef[0]); }\n" +
            "  public Object[] findFilterMaps() { " + findFilterMapsBody + " }\n" +
            "  public void removeFilterDef(FilterDef d) { filterDefs.remove(d.getFilterName()); }\n" +
            "  public void removeFilterMap(FilterMap m) {\n" +
            "    FilterMap[] src = " + (inforSuite ? "iasFilterMaps" : "filterMaps") + ";\n" +
            "    List kept = new ArrayList();\n" +
            "    for (int i = 0; i < src.length; i++) if (src[i] != m) kept.add(src[i]);\n" +
            "    " + (inforSuite ? "iasFilterMaps" : "filterMaps") + " = (FilterMap[]) kept.toArray(new FilterMap[0]);\n" +
            "  }\n" +
            "  public Object[] findChildren() { return children.toArray(); }\n" +
            "  public void removeChild(Object c) { children.remove(c); }\n" +
            "  public String[] findServletMappings() { return (String[]) servletMappings.keySet().toArray(new String[0]); }\n" +
            "  public String findServletMapping(String p) { return (String) servletMappings.get(p); }\n" +
            "  public void removeServletMapping(String p) { servletMappings.remove(p); }\n" +
            "  public Object[] findApplicationListeners() { return new String[0]; }\n" +
            "  public Object[] getApplicationEventListeners() { return applicationEventListenersObjects; }\n" +
            "  public void setApplicationEventListeners(Object[] a) { applicationEventListenersObjects = a; }\n" +
            "  public Object[] getApplicationLifecycleListeners() { return new Object[0]; }\n" +
            (glassFish ? "  public Map getFilterConfigs() { return filterConfigs; }\n" : "") +
            "  public static class FilterDef {\n" +
            "    private final String name; private final String cls; private final Object inst;\n" +
            "    public FilterDef(String n, Object i) { name = n; inst = i; cls = i.getClass().getName(); }\n" +
            "    public String getFilterName() { return name; }\n" +
            "    public String getFilterClass() { return cls; }\n" +
            "    public Object getFilter() { return inst; }\n" +
            "  }\n" +
            "  public static class AppFilterConfig {\n" +
            "    public Object filter; private final FilterDef def;\n" +
            "    public AppFilterConfig(FilterDef d) { def = d; filter = d.getFilter(); }\n" +
            "    public FilterDef getFilterDef() { return def; }\n" +
            "    public String getFilterName() { return def.getFilterName(); }\n" +
            "    public String getFilterClass() { return def.getFilterClass(); }\n" +
            "  }\n" +
            "  public static class FilterMap {\n" +
            "    private final String fn; private final String pat;\n" +
            "    public FilterMap(String f, String p) { fn = f; pat = p; }\n" +
            "    public String getFilterName() { return fn; }\n" +
            "    public String[] getURLPatterns() { return new String[]{pat}; }\n" +
            "    public String getURLPattern() { return pat; }\n" +
            "    public String[] getServletNames() { return new String[0]; }\n" +
            "  }\n" +
            "  public static class Wrapper {\n" +
            "    private final String name; public Object instance;\n" +
            "    public Wrapper(String n, Object i) { name = n; instance = i; }\n" +
            "    public String getName() { return name; }\n" +
            "    public String getServletClass() { return instance.getClass().getName(); }\n" +
            "    public int getLoadOnStartup() { return 1; }\n" +
            "  }\n" +
            "  public static class Pipeline {\n" +
            "    public List valves = new ArrayList();\n" +
            "    public Valve basic;\n" +
            "    public Valve getBasic() { return basic; }\n" +
            "    public Valve[] getValves() { return (Valve[]) valves.toArray(new Valve[0]); }\n" +
            "    public void removeValve(Valve v) { valves.remove(v); }\n" +
            "  }\n" +
            "  public static class Host {\n" +
            "    public Pipeline pipeline = new Pipeline();\n" +
            "    private final Object child;\n" +
            "    public Host(Object c) { child = c; }\n" +
            "    public Pipeline getPipeline() { return pipeline; }\n" +
            "    public Object[] findChildren() { return new Object[]{child}; }\n" +
            "    public Object getParent() { return null; }\n" +
            "  }\n" +
            "  public static class ServletCtx {\n" +
            "    public Map attrs = new LinkedHashMap();\n" +
            "    public Map initParams = new LinkedHashMap();\n" +
            "    public Object getAttribute(String k) { return attrs.get(k); }\n" +
            "    public Enumeration getAttributeNames() { return Collections.enumeration(attrs.keySet()); }\n" +
            "    public String getInitParameter(String k) { return (String) initParams.get(k); }\n" +
            "    public Enumeration getInitParameterNames() { return Collections.enumeration(initParams.keySet()); }\n" +
            "    public int getEffectiveMajorVersion() { return 4; }\n" +
            "    public int getEffectiveMinorVersion() { return 0; }\n" +
            "  }\n" +
            "  public static class WsContainer {\n" +
            "    public Map configExactMatchMap = new LinkedHashMap();\n" +
            "  }\n" +
            "  public static class WsEndpointConfig {\n" +
            "    private final String path; private final Class ep;\n" +
            "    public WsEndpointConfig(String p, Class c) { path = p; ep = c; }\n" +
            "    public String getPath() { return path; }\n" +
            "    public Class getEndpointClass() { return ep; }\n" +
            "  }\n" +
            "  public static class ActiveShellFilter extends ClassLoader {\n" +
            "    public ActiveShellFilter() { super(); }\n" +
            "    public ActiveShellFilter(ClassLoader p) { super(p); }\n" +
            "    public Class define(byte[] b) { return defineClass(null, b, 0, b.length); }\n" +
            "  }\n" +
            "  public static class RemovableFilter {}\n" +
            "  public static class RawWsFilter { public void onReadBinary(Object h, byte[] m) {} }\n" +
            "  public static class SampleServlet {}\n" +
            "  public static class SampleListener {}\n" +
            "  public static class BasicValve implements Valve {}\n" +
            "  public static class ExtraValve implements Valve {}\n" +
            "  public static class JsrWsEndpoint {}\n" +
            "  public static class EnvLoader extends URLClassLoader {\n" +
            "    public final Object context;\n" +
            "    public EnvLoader(java.net.URL[] u, ClassLoader p, Object c) { super(u, p); context = c; }\n" +
            "    public Object getContext() { return context; }\n" +
            "  }\n" +
            "  public static ClassLoader createRuntime(java.net.URL[] urls, ClassLoader parent) {\n" +
            "    " + ctxClass + " ctx = new " + ctxClass + "();\n" +
            "    Host host = new Host(ctx); ctx.parent = host;\n" +
            "    ctx.servletContext.initParams.put(\"mode\", \"lab\");\n" +
            "    ctx.servletContext.attrs.put(\"appTag\", \"meta-ok\");\n" +
            "    BasicValve basic = new BasicValve(); ExtraValve extra = new ExtraValve(); ExtraValve hostValve = new ExtraValve();\n" +
            "    ctx.pipeline.basic = basic; ctx.pipeline.valves.add(extra); ctx.pipeline.valves.add(basic);\n" +
            "    host.pipeline.basic = basic; host.pipeline.valves.add(hostValve); host.pipeline.valves.add(basic);\n" +
            "    FilterDef fdActive = new FilterDef(\"activeFilter\", new ActiveShellFilter());\n" +
            "    FilterDef fdRem = new FilterDef(\"remFilter\", new RemovableFilter());\n" +
            "    FilterDef fdWs = new FilterDef(\"rawWs\", new RawWsFilter());\n" +
            "    ctx.filterDefs.put(\"activeFilter\", fdActive); ctx.filterConfigs.put(\"activeFilter\", new AppFilterConfig(fdActive));\n" +
            "    ctx.filterDefs.put(\"remFilter\", fdRem); ctx.filterConfigs.put(\"remFilter\", new AppFilterConfig(fdRem));\n" +
            "    ctx.filterDefs.put(\"rawWs\", fdWs); ctx.filterConfigs.put(\"rawWs\", new AppFilterConfig(fdWs));\n" +
            "    FilterMap[] fms = new FilterMap[]{new FilterMap(\"activeFilter\", \"/*\"), new FilterMap(\"remFilter\", \"/rem/*\"), new FilterMap(\"rawWs\", \"/ws\")};\n" +
            "    " + (inforSuite ? "ctx.iasFilterMaps = fms;" : "ctx.filterMaps = fms;") + "\n" +
            "    ctx.children.add(new Wrapper(\"sampleServlet\", new SampleServlet()));\n" +
            "    ctx.servletMappings.put(\"/sample\", \"sampleServlet\");\n" +
            "    ctx.applicationEventListenersObjects = new Object[]{new SampleListener()};\n" +
            "    WsContainer wsc = new WsContainer(); wsc.configExactMatchMap.put(\"/jsrws\", new WsEndpointConfig(\"/jsrws\", JsrWsEndpoint.class));\n" +
            "    ctx.servletContext.attrs.put(\"javax.websocket.server.ServerContainer\", wsc);\n" +
            "    return new EnvLoader(urls, parent, ctx);\n" +
            "  }\n" +
            "}\n";
    }

    private static void verifyCatalinaVariant(
            File workRoot, byte[] probeBytes, byte[] pluginBytes,
            String variant, String ifacePkg, String implPkg, String ctxClass,
            boolean inforSuite, boolean glassFish) throws Exception {
        List files = new ArrayList();
        files.add(new String[]{ifacePkg.replace('.', '/') + "/Context.java", "package " + ifacePkg + "; public interface Context {}"});
        files.add(new String[]{ifacePkg.replace('.', '/') + "/Valve.java", "package " + ifacePkg + "; public interface Valve {}"});
        if (!ifacePkg.equals(implPkg)) {
            files.add(new String[]{implPkg.replace('.', '/') + "/Context.java", "package " + implPkg + "; public interface Context extends " + ifacePkg + ".Context {}"});
            files.add(new String[]{implPkg.replace('.', '/') + "/Valve.java", "package " + implPkg + "; public interface Valve extends " + ifacePkg + ".Valve {}"});
        }
        if ("tomcat".equals(variant)) {
            files.add(new String[]{"org/apache/catalina/startup/Tomcat.java", "package org.apache.catalina.startup; public class Tomcat {}"});
        } else if (inforSuite) {
            files.add(new String[]{"org/apache/catalina/core/StandardContext.java", "package org.apache.catalina.core; public class StandardContext { public Object iasFilterMaps; }"});
        }
        files.add(new String[]{implPkg.replace('.', '/') + "/" + ctxClass + ".java", catalinaFamilySources(implPkg, ctxClass, inforSuite, glassFish)});

        File dir = compileSources(workRoot, variant, (String[][]) files.toArray(new String[files.size()][]));
        URL[] urls = new URL[]{dir.toURI().toURL()};
        URLClassLoader baseLoader = new URLClassLoader(urls, null);
        Class implCls = Class.forName(implPkg + "." + ctxClass, true, baseLoader);
        ClassLoader envLoader = (ClassLoader) implCls.getMethod("createRuntime", new Class[]{URL[].class, ClassLoader.class})
                .invoke(null, new Object[]{urls, baseLoader});
        Class activeCls = Class.forName(implPkg + "." + ctxClass + "$ActiveShellFilter", true, envLoader);

        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(envLoader);
        try {
            assertProbe(probeBytes, envLoader, variant, "agent");
            Object plugin = loadPluginUnderActiveAdapter(envLoader, activeCls, pluginBytes);

            Map listArgs = new LinkedHashMap();
            listArgs.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, listArgs));
            assertContains(variant, snap, "\"container_type\":\"" + variant + "\"");
            assertContains(variant, snap, "\"type\":\"filter\"");
            assertContains(variant, snap, "\"type\":\"servlet\"");
            assertContains(variant, snap, "\"type\":\"listener\"");
            assertContains(variant, snap, "\"type\":\"valve\"");
            assertContains(variant, snap, "\"type\":\"websocket\"");
            assertContains(variant, snap, "\"name\":\"activeFilter\"");
            assertContains(variant, snap, "\"active_endpoint\":true");
            assertContains(variant, snap, "\"class_sha256\":\"");
            assertContains(variant, snap, "\"class_size\":");
            assertContains(variant, snap, "\"class_major_version\":");
            assertContains(variant, snap, "\"init_params\":{\"mode\":\"lab\"}");
            assertContains(variant, snap, "\"attributes\":{");
            assertContains(variant, snap, "\"appTag\":\"meta-ok\"");
            assertContains(variant, snap, "\"effective_major_version\":4");

            Map ctxFilterArgs = new LinkedHashMap();
            ctxFilterArgs.put("a", "list");
            ctxFilterArgs.put("c", "/app");
            String filteredSnap = decodeSnapshotJson(execPlugin(plugin, ctxFilterArgs));
            assertNotContains(variant + " ctx filter", filteredSnap, "\"scope\":\"host\"");

            Map badArgs = new LinkedHashMap();
            badArgs.put("a", "remove");
            badArgs.put("t", "filter");
            badArgs.put("c", "/app");
            badArgs.put("n", "missingFilter");
            assertErrorCode(variant + " missing", execPlugin(plugin, badArgs), "component_not_found");

            Map activeArgs = new LinkedHashMap();
            activeArgs.put("a", "remove");
            activeArgs.put("t", "filter");
            activeArgs.put("c", "/app");
            activeArgs.put("n", "activeFilter");
            assertErrorCode(variant + " active lockout", execPlugin(plugin, activeArgs), "cannot_remove_active_endpoint");

            if ("tomcat".equals(variant)) {
                Map basicArgs = new LinkedHashMap();
                basicArgs.put("a", "remove");
                basicArgs.put("t", "valve");
                basicArgs.put("c", "/app");
                basicArgs.put("sc", "context");
                basicArgs.put("cls", implPkg + "." + ctxClass + "$BasicValve");
                assertErrorCode(variant + " basic valve", execPlugin(plugin, basicArgs), "cannot_remove_basic_valve");
            }

            Map remArgs = new LinkedHashMap();
            remArgs.put("a", "remove");
            remArgs.put("t", "filter");
            remArgs.put("c", "/app");
            remArgs.put("n", "remFilter");
            Map remOut = execPlugin(plugin, remArgs);
            if (!"1".equals(String.valueOf(remOut.get("removed")))) {
                throw new RuntimeException(variant + ": expected removed=1, got " + remOut);
            }
            String after = decodeSnapshotJson(remOut);
            assertNotContains(variant + " after remove", after, "\"name\":\"remFilter\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            baseLoader.close();
        }
    }

    private static void verifyJetty(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"org/eclipse/jetty/server/Server.java",
                "package org.eclipse.jetty.server;\n" +
                "import java.util.*;\n" +
                "public class Server {\n" +
                "  public Object handler;\n" +
                "  public Object[] connectors = new Object[0];\n" +
                "  public static String getVersion() { return \"9.4.57\"; }\n" +
                "  public Object getHandler() { return handler; }\n" +
                "  public Object[] getConnectors() { return connectors; }\n" +
                "}\n"},
            {"org/eclipse/jetty/server/handler/ContextHandler.java",
                "package org.eclipse.jetty.server.handler;\n" +
                "public class ContextHandler {\n" +
                "  public String getContextPath() { return \"/jettyapp\"; }\n" +
                "  public String getResourceBase() { return \"/var/jetty\"; }\n" +
                "  public boolean isStarted() { return true; }\n" +
                "  public String getDisplayName() { return \"JettyApp\"; }\n" +
                "}\n"},
            {"org/eclipse/jetty/servlet/ServletContextHandler.java",
                "package org.eclipse.jetty.servlet;\n" +
                "import java.net.*; import java.util.*;\n" +
                "import org.eclipse.jetty.server.Server;\n" +
                "import org.eclipse.jetty.server.handler.ContextHandler;\n" +
                "public class ServletContextHandler extends ContextHandler {\n" +
                "  public Server server = new Server();\n" +
                "  public ServletHandler servletHandler = new ServletHandler();\n" +
                "  public List _eventListeners = new ArrayList();\n" +
                "  public Server getServer() { return server; }\n" +
                "  public ServletHandler getServletHandler() { return servletHandler; }\n" +
                "  public Object[] getEventListeners() { return _eventListeners.toArray(); }\n" +
                "  public Object getServletContext() { return null; }\n" +
                "  public static class CustomizerObj {}\n" +
                "  public static class HttpCfg {\n" +
                "    public List _customizers = new ArrayList();\n" +
                "    public List getCustomizers() { return _customizers; }\n" +
                "  }\n" +
                "  public static class Conn {\n" +
                "    public HttpCfg _httpConfiguration = new HttpCfg();\n" +
                "    public String getName() { return \"http\"; }\n" +
                "    public HttpCfg getHttpConfiguration() { return _httpConfiguration; }\n" +
                "    public Object[] getConnectionFactories() { return new Object[0]; }\n" +
                "  }\n" +
                "  public static class FilterHolder {\n" +
                "    private final String n; public Object _filter;\n" +
                "    public FilterHolder(String name, Object f) { n = name; _filter = f; }\n" +
                "    public String getName() { return n; }\n" +
                "    public String getClassName() { return _filter.getClass().getName(); }\n" +
                "    public Object getFilter() { return _filter; }\n" +
                "  }\n" +
                "  public static class FilterMapping {\n" +
                "    private final String fn; private final String pat;\n" +
                "    public FilterMapping(String f, String p) { fn = f; pat = p; }\n" +
                "    public String getFilterName() { return fn; }\n" +
                "    public String[] getPathSpecs() { return new String[]{pat}; }\n" +
                "  }\n" +
                "  public static class ServletHolder {\n" +
                "    private final String n; public Object _servlet;\n" +
                "    public ServletHolder(String name, Object s) { n = name; _servlet = s; }\n" +
                "    public String getName() { return n; }\n" +
                "    public String getClassName() { return _servlet.getClass().getName(); }\n" +
                "    public Object getServletInstance() { return _servlet; }\n" +
                "  }\n" +
                "  public static class ServletMapping {\n" +
                "    private final String sn; private final String pat;\n" +
                "    public ServletMapping(String s, String p) { sn = s; pat = p; }\n" +
                "    public String getServletName() { return sn; }\n" +
                "    public String[] getPathSpecs() { return new String[]{pat}; }\n" +
                "  }\n" +
                "  public static class ServletHandler {\n" +
                "    public List filters = new ArrayList();\n" +
                "    public List filterMappings = new ArrayList();\n" +
                "    public List servlets = new ArrayList();\n" +
                "    public List servletMappings = new ArrayList();\n" +
                "    public FilterHolder[] _filters = new FilterHolder[0];\n" +
                "    public FilterMapping[] _filterMappings = new FilterMapping[0];\n" +
                "    public FilterHolder[] getFilters() { return (FilterHolder[]) filters.toArray(new FilterHolder[0]); }\n" +
                "    public FilterMapping[] getFilterMappings() { return (FilterMapping[]) filterMappings.toArray(new FilterMapping[0]); }\n" +
                "    public void setFilters(FilterHolder[] a) { filters = new ArrayList(Arrays.asList(a)); _filters = a; }\n" +
                "    public void setFilterMappings(FilterMapping[] a) { filterMappings = new ArrayList(Arrays.asList(a)); _filterMappings = a; }\n" +
                "    public ServletHolder[] getServlets() { return (ServletHolder[]) servlets.toArray(new ServletHolder[0]); }\n" +
                "    public ServletMapping[] getServletMappings() { return (ServletMapping[]) servletMappings.toArray(new ServletMapping[0]); }\n" +
                "  }\n" +
                "  public static class SampleFilter {}\n" +
                "  public static class RawWsFilter { public void onReadBinary(Object h, byte[] m) {} }\n" +
                "  public static class SampleServlet {}\n" +
                "  public static class SampleListener {}\n" +
                "  public static class EnvLoader extends URLClassLoader {\n" +
                "    public final Object _context;\n" +
                "    public EnvLoader(URL[] u, ClassLoader p, Object c) { super(u, p); _context = c; }\n" +
                "    public Object getContext() { return _context; }\n" +
                "  }\n" +
                "  public static ClassLoader createRuntime(URL[] u, ClassLoader p) {\n" +
                "    ServletContextHandler ctx = new ServletContextHandler();\n" +
                "    ctx.server.handler = ctx;\n" +
                "    Conn conn = new Conn(); conn._httpConfiguration._customizers.add(new CustomizerObj());\n" +
                "    ctx.server.connectors = new Object[]{conn};\n" +
                "    ctx.servletHandler.filters.add(new FilterHolder(\"remFilter\", new SampleFilter()));\n" +
                "    ctx.servletHandler.filters.add(new FilterHolder(\"wsFilter\", new RawWsFilter()));\n" +
                "    ctx.servletHandler._filters = ctx.servletHandler.getFilters();\n" +
                "    ctx.servletHandler.filterMappings.add(new FilterMapping(\"remFilter\", \"/*\"));\n" +
                "    ctx.servletHandler.filterMappings.add(new FilterMapping(\"wsFilter\", \"/ws\"));\n" +
                "    ctx.servletHandler._filterMappings = ctx.servletHandler.getFilterMappings();\n" +
                "    ctx.servletHandler.servlets.add(new ServletHolder(\"s1\", new SampleServlet()));\n" +
                "    ctx.servletHandler.servletMappings.add(new ServletMapping(\"s1\", \"/s1\"));\n" +
                "    ctx._eventListeners.add(new SampleListener());\n" +
                "    return new EnvLoader(u, p, ctx);\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "jetty", files);
        URL[] urls = new URL[]{dir.toURI().toURL()};
        URLClassLoader base = new URLClassLoader(urls, null);
        Class cls = Class.forName("org.eclipse.jetty.servlet.ServletContextHandler", true, base);
        ClassLoader env = (ClassLoader) cls.getMethod("createRuntime", new Class[]{URL[].class, ClassLoader.class}).invoke(null, new Object[]{urls, base});
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "jetty", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("jetty", snap, "\"container_type\":\"jetty\"");
            assertContains("jetty", snap, "\"type\":\"customizer\"");
            assertContains("jetty", snap, "\"type\":\"filter\"");
            assertContains("jetty", snap, "\"type\":\"websocket\"");
            assertContains("jetty", snap, "\"type\":\"servlet\"");
            assertContains("jetty", snap, "\"type\":\"listener\"");

            Map ctxArgs = new LinkedHashMap(); ctxArgs.put("a", "list"); ctxArgs.put("c", "/jettyapp");
            String ctxSnap = decodeSnapshotJson(execPlugin(plugin, ctxArgs));
            assertNotContains("jetty ctx filter", ctxSnap, "\"type\":\"customizer\"");

            Map remCust = new LinkedHashMap(); remCust.put("a", "remove"); remCust.put("t", "customizer"); remCust.put("n", "http#0");
            String afterCust = decodeSnapshotJson(execPlugin(plugin, remCust));
            assertNotContains("jetty remove customizer", afterCust, "\"type\":\"customizer\"");

            Map remF = new LinkedHashMap(); remF.put("a", "remove"); remF.put("t", "filter"); remF.put("c", "/jettyapp"); remF.put("n", "remFilter");
            String afterF = decodeSnapshotJson(execPlugin(plugin, remF));
            assertNotContains("jetty remove filter", afterF, "\"name\":\"remFilter\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            base.close();
        }
    }

    private static void verifyJetty5(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"org/mortbay/jetty/servlet/WebApplicationContext.java",
                "package org.mortbay.jetty.servlet;\n" +
                "import java.net.*; import java.util.*;\n" +
                "public class WebApplicationContext {\n" +
                "  public Handler _webAppHandler = new Handler();\n" +
                "  public List _contextListeners = new ArrayList();\n" +
                "  public String getContextPath() { return \"/j5\"; }\n" +
                "  public String getResourceBase() { return \"/var/j5\"; }\n" +
                "  public boolean isStarted() { return true; }\n" +
                "  public String getHttpContextName() { return \"J5\"; }\n" +
                "  public Handler getWebApplicationHandler() { return _webAppHandler; }\n" +
                "  public static class Holder {\n" +
                "    private final String n; public Object _filter; public Object _servlet;\n" +
                "    public Holder(String name, Object obj, boolean isF) { n = name; if (isF) _filter = obj; else _servlet = obj; }\n" +
                "    public String getName() { return n; }\n" +
                "    public String getClassName() { return (_filter != null ? _filter : _servlet).getClass().getName(); }\n" +
                "    public Object getFilter() { return _filter; }\n" +
                "  }\n" +
                "  public static class PathEntry {\n" +
                "    public String _pathSpec; public Holder _holder;\n" +
                "    public PathEntry(String p, Holder h) { _pathSpec = p; _holder = h; }\n" +
                "  }\n" +
                "  public static class Handler {\n" +
                "    public List _filters = new ArrayList();\n" +
                "    public List _pathFilters = new ArrayList();\n" +
                "    public Map _formFilterMap = new LinkedHashMap();\n" +
                "    public List _servlets = new ArrayList();\n" +
                "    public Map _servletMap = new LinkedHashMap();\n" +
                "  }\n" +
                "  public static class F1 {}\n" +
                "  public static class S1 {}\n" +
                "  public static class L1 {}\n" +
                "  public static class EnvLoader extends URLClassLoader {\n" +
                "    public Object _context;\n" +
                "    public EnvLoader(URL[] u, ClassLoader p, Object c) { super(u, p); _context = c; }\n" +
                "  }\n" +
                "  public static ClassLoader createRuntime(URL[] u, ClassLoader p) {\n" +
                "    WebApplicationContext c = new WebApplicationContext();\n" +
                "    Holder fh = new Holder(\"f1\", new F1(), true);\n" +
                "    c._webAppHandler._filters.add(fh);\n" +
                "    c._webAppHandler._pathFilters.add(new PathEntry(\"/*\", fh));\n" +
                "    Holder sh = new Holder(\"s1\", new S1(), false);\n" +
                "    c._webAppHandler._servlets.add(sh);\n" +
                "    c._webAppHandler._servletMap.put(\"/s1\", sh);\n" +
                "    c._contextListeners.add(new L1());\n" +
                "    return new EnvLoader(u, p, c);\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "jetty5", files);
        URL[] urls = new URL[]{dir.toURI().toURL()};
        URLClassLoader base = new URLClassLoader(urls, null);
        Class cls = Class.forName("org.mortbay.jetty.servlet.WebApplicationContext", true, base);
        ClassLoader env = (ClassLoader) cls.getMethod("createRuntime", new Class[]{URL[].class, ClassLoader.class}).invoke(null, new Object[]{urls, base});
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "jetty5", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("jetty5", snap, "\"container_type\":\"jetty\"");
            assertContains("jetty5", snap, "\"name\":\"f1\"");
            assertContains("jetty5", snap, "\"name\":\"s1\"");
            assertContains("jetty5", snap, "\"type\":\"listener\"");
            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "filter"); rem.put("c", "/j5"); rem.put("n", "f1");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("jetty5 remove", after, "\"name\":\"f1\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            base.close();
        }
    }

    private static void verifyUndertow(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"io/undertow/Undertow.java", "package io.undertow; public class Undertow {}"},
            {"io/undertow/servlet/handlers/ServletRequestContext.java",
                "package io.undertow.servlet.handlers;\n" +
                "import java.util.*;\n" +
                "public class ServletRequestContext {\n" +
                "  private static final ServletRequestContext CUR = new ServletRequestContext();\n" +
                "  public final DeploymentImpl deployment = new DeploymentImpl();\n" +
                "  public static ServletRequestContext current() { return CUR; }\n" +
                "  public Object getDeployment() { return deployment; }\n" +
                "  public static class Handle { private final Object i; public Handle(Object o) { i = o; } public Object getInstance() { return i; } }\n" +
                "  public static class FilterInfo {\n" +
                "    private final String n; private final Class c;\n" +
                "    public FilterInfo(String name, Class cls) { n = name; c = cls; }\n" +
                "    public String getName() { return n; }\n" +
                "    public Class getFilterClass() { return c; }\n" +
                "  }\n" +
                "  public static class ManagedFilter {\n" +
                "    private final FilterInfo fi; public final Handle handle;\n" +
                "    public ManagedFilter(String n, Object inst) { fi = new FilterInfo(n, inst.getClass()); handle = new Handle(inst); }\n" +
                "    public FilterInfo getFilterInfo() { return fi; }\n" +
                "  }\n" +
                "  public static class FilterMappingInfo {\n" +
                "    private final String fn; private final String m;\n" +
                "    public FilterMappingInfo(String f, String map) { fn = f; m = map; }\n" +
                "    public String getFilterName() { return fn; }\n" +
                "    public String getMappingType() { return \"URL\"; }\n" +
                "    public String getMapping() { return m; }\n" +
                "  }\n" +
                "  public static class ManagedFilters {\n" +
                "    public Map managedFilterMap = new LinkedHashMap();\n" +
                "    public Map getFilters() { return managedFilterMap; }\n" +
                "  }\n" +
                "  public static class ServletInfo {\n" +
                "    private final String n; private final Class c;\n" +
                "    public ServletInfo(String name, Class cls) { n = name; c = cls; }\n" +
                "    public String getName() { return n; }\n" +
                "    public Class getServletClass() { return c; }\n" +
                "    public List getMappings() { return Collections.singletonList(\"/ut\"); }\n" +
                "  }\n" +
                "  public static class ManagedServlet {\n" +
                "    private final ServletInfo si;\n" +
                "    public ManagedServlet(ServletInfo s) { si = s; }\n" +
                "    public ServletInfo getServletInfo() { return si; }\n" +
                "  }\n" +
                "  public static class ServletHandlerWrapper {\n" +
                "    private final ManagedServlet ms;\n" +
                "    public ServletHandlerWrapper(ManagedServlet m) { ms = m; }\n" +
                "    public ManagedServlet getManagedServlet() { return ms; }\n" +
                "  }\n" +
                "  public static class ManagedServlets {\n" +
                "    public Map servletPaths = new LinkedHashMap();\n" +
                "    public Map getServletHandlers() { return servletPaths; }\n" +
                "  }\n" +
                "  public static class ListenerInfo {\n" +
                "    private final Class c; public ListenerInfo(Class cls) { c = cls; }\n" +
                "    public Class getListenerClass() { return c; }\n" +
                "  }\n" +
                "  public static class AppListeners { public List allListeners = new ArrayList(); }\n" +
                "  public static class Paths { public boolean invalidated; public void invalidate() { invalidated = true; } }\n" +
                "  public static class DepInfo {\n" +
                "    public Map filters = new LinkedHashMap();\n" +
                "    public List filterMappings = new ArrayList();\n" +
                "    public Map servlets = new LinkedHashMap();\n" +
                "    public List listeners = new ArrayList();\n" +
                "    public String getContextPath() { return \"/\"; }\n" +
                "    public String getDeploymentName() { return \"ROOT.war\"; }\n" +
                "    public List getFilterMappings() { return filterMappings; }\n" +
                "    public List getListeners() { return listeners; }\n" +
                "  }\n" +
                "  public static class F1 {}\n" +
                "  public static class S1 {}\n" +
                "  public static class L1 {}\n" +
                "  public static class DeploymentImpl {\n" +
                "    public DepInfo info = new DepInfo();\n" +
                "    public ManagedFilters filters = new ManagedFilters();\n" +
                "    public ManagedServlets servlets = new ManagedServlets();\n" +
                "    public AppListeners appListeners = new AppListeners();\n" +
                "    public Paths paths = new Paths();\n" +
                "    public DeploymentImpl() {\n" +
                "      ManagedFilter mf = new ManagedFilter(\"uf1\", new F1());\n" +
                "      filters.managedFilterMap.put(\"uf1\", mf);\n" +
                "      info.filters.put(\"uf1\", mf.getFilterInfo());\n" +
                "      info.filterMappings.add(new FilterMappingInfo(\"uf1\", \"/*\"));\n" +
                "      ServletInfo si = new ServletInfo(\"us1\", S1.class);\n" +
                "      info.servlets.put(\"us1\", si);\n" +
                "      servlets.servletPaths.put(\"us1\", new ServletHandlerWrapper(new ManagedServlet(si)));\n" +
                "      ListenerInfo li = new ListenerInfo(L1.class);\n" +
                "      appListeners.allListeners.add(li); info.listeners.add(li);\n" +
                "    }\n" +
                "    public DepInfo getDeploymentInfo() { return info; }\n" +
                "    public ManagedFilters getFilters() { return filters; }\n" +
                "    public ManagedServlets getServlets() { return servlets; }\n" +
                "    public AppListeners getApplicationListeners() { return appListeners; }\n" +
                "    public Paths getServletPaths() { return paths; }\n" +
                "    public Object getServletContext() { return null; }\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "undertow", files);
        URLClassLoader env = new URLClassLoader(new URL[]{dir.toURI().toURL()}, null);
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "undertow", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("undertow", snap, "\"container_type\":\"undertow\"");
            assertContains("undertow", snap, "\"name\":\"uf1\"");
            assertContains("undertow", snap, "\"name\":\"us1\"");
            assertContains("undertow", snap, "\"type\":\"listener\"");
            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "filter"); rem.put("c", "/"); rem.put("n", "uf1");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("undertow remove", after, "\"name\":\"uf1\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            env.close();
        }
    }

    private static void verifyWebLogic(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"weblogic/servlet/internal/WebAppServletContext.java",
                "package weblogic.servlet.internal;\n" +
                "import java.net.*; import java.util.*;\n" +
                "public class WebAppServletContext {\n" +
                "  public FilterMgr filterManager = new FilterMgr();\n" +
                "  public EventsMgr eventsManager = new EventsMgr();\n" +
                "  public Map servletStubs = new LinkedHashMap();\n" +
                "  public String getContextPath() { return \"/wls\"; }\n" +
                "  public String getDocroot() { return \"/u01/wls\"; }\n" +
                "  public boolean isStarted() { return true; }\n" +
                "  public String getApplicationName() { return \"WlsApp\"; }\n" +
                "  public FilterMgr getFilterManager() { return filterManager; }\n" +
                "  public EventsMgr getEventsManager() { return eventsManager; }\n" +
                "  public Map getServletStubs() { return servletStubs; }\n" +
                "  public static class FilterWrapper {\n" +
                "    private final String n; public final Object filter;\n" +
                "    public FilterWrapper(String name, Object f) { n = name; filter = f; }\n" +
                "    public String getFilterName() { return n; }\n" +
                "    public String getFilterClassName() { return filter.getClass().getName(); }\n" +
                "    public Object getFilter() { return filter; }\n" +
                "  }\n" +
                "  public static class FilterPattern {\n" +
                "    public final FilterWrapper filter; public final String pattern;\n" +
                "    public FilterPattern(FilterWrapper fw, String p) { filter = fw; pattern = p; }\n" +
                "    public FilterWrapper getFilterTarget() { return filter; }\n" +
                "    public String getUrlPattern() { return pattern; }\n" +
                "  }\n" +
                "  public static class FilterMgr {\n" +
                "    public Map filters = new LinkedHashMap();\n" +
                "    public List filterPatternList = new ArrayList();\n" +
                "  }\n" +
                "  public static class Stub {\n" +
                "    public final Object servlet;\n" +
                "    public Stub(Object s) { servlet = s; }\n" +
                "    public String getClassName() { return servlet.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class EventsMgr { public List requestListeners = new ArrayList(); }\n" +
                "  public static class F1 {}\n" +
                "  public static class S1 {}\n" +
                "  public static class L1 {}\n" +
                "  public static class EnvLoader extends URLClassLoader {\n" +
                "    public final Object context;\n" +
                "    public EnvLoader(URL[] u, ClassLoader p, Object c) { super(u, p); context = c; }\n" +
                "  }\n" +
                "  public static ClassLoader createRuntime(URL[] u, ClassLoader p) {\n" +
                "    WebAppServletContext c = new WebAppServletContext();\n" +
                "    FilterWrapper fw = new FilterWrapper(\"wlf1\", new F1());\n" +
                "    c.filterManager.filters.put(\"wlf1\", fw);\n" +
                "    c.filterManager.filterPatternList.add(new FilterPattern(fw, \"/*\"));\n" +
                "    c.servletStubs.put(\"wls1\", new Stub(new S1()));\n" +
                "    c.eventsManager.requestListeners.add(new L1());\n" +
                "    return new EnvLoader(u, p, c);\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "weblogic", files);
        URL[] urls = new URL[]{dir.toURI().toURL()};
        URLClassLoader base = new URLClassLoader(urls, null);
        Class cls = Class.forName("weblogic.servlet.internal.WebAppServletContext", true, base);
        ClassLoader env = (ClassLoader) cls.getMethod("createRuntime", new Class[]{URL[].class, ClassLoader.class}).invoke(null, new Object[]{urls, base});
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "weblogic", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("weblogic", snap, "\"container_type\":\"weblogic\"");
            assertContains("weblogic", snap, "\"name\":\"wlf1\"");
            assertContains("weblogic", snap, "\"name\":\"wls1\"");
            assertContains("weblogic", snap, "\"type\":\"listener\"");
            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "filter"); rem.put("c", "/wls"); rem.put("n", "wlf1");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("weblogic remove", after, "\"name\":\"wlf1\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            base.close();
        }
    }

    private static void verifyWebSphere(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"com/ibm/ws/webcontainer/webapp/WebApp.java",
                "package com.ibm.ws.webcontainer.webapp;\n" +
                "import java.util.*;\n" +
                "public class WebApp {\n" +
                "  public Cfg config = new Cfg();\n" +
                "  public FilterMgr filterManager = new FilterMgr();\n" +
                "  public List servletRequestListeners = new ArrayList();\n" +
                "  public Map servletByName = new LinkedHashMap();\n" +
                "  public WebApp() {\n" +
                "    FilterInfo fi = new FilterInfo(\"wsf1\", new F1());\n" +
                "    config.filterInfo.put(\"wsf1\", fi);\n" +
                "    config.uriMappings.add(new UriMapping(fi, \"/*\"));\n" +
                "    filterManager._filterWrappers.put(\"wsf1\", new FilterWrap(fi));\n" +
                "    config.servletInfo.put(\"wss1\", new ServletInfo(\"wss1\", new S1()));\n" +
                "    servletRequestListeners.add(new L1());\n" +
                "  }\n" +
                "  public String getContextPath() { return \"/was\"; }\n" +
                "  public String getDocumentRoot() { return \"/opt/IBM\"; }\n" +
                "  public Cfg getConfiguration() { return config; }\n" +
                "  public FilterMgr getFilterManager() { return filterManager; }\n" +
                "  public static class FilterInfo {\n" +
                "    private final String n; public final Object filterInstance;\n" +
                "    public FilterInfo(String name, Object i) { n = name; filterInstance = i; }\n" +
                "    public String getName() { return n; }\n" +
                "    public String getFilterClassName() { return filterInstance.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class FilterWrap {\n" +
                "    private final FilterInfo fi;\n" +
                "    public FilterWrap(FilterInfo f) { fi = f; }\n" +
                "    public FilterInfo getFilterConfig() { return fi; }\n" +
                "    public Object getFilterInstance() { return fi.filterInstance; }\n" +
                "  }\n" +
                "  public static class UriMapping {\n" +
                "    private final FilterInfo fi; public final String uri;\n" +
                "    public UriMapping(FilterInfo f, String u) { fi = f; uri = u; }\n" +
                "    public FilterInfo getFilterConfig() { return fi; }\n" +
                "    public String getUrlPattern() { return uri; }\n" +
                "  }\n" +
                "  public static class ServletInfo {\n" +
                "    private final String n; public final Object target;\n" +
                "    public ServletInfo(String name, Object s) { n = name; target = s; }\n" +
                "    public String getName() { return n; }\n" +
                "    public String getClassName() { return target.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class Cfg {\n" +
                "    public Map filterInfo = new LinkedHashMap();\n" +
                "    public List uriMappings = new ArrayList();\n" +
                "    public Map servletInfo = new LinkedHashMap();\n" +
                "    public List getUriFilterMappings() { return uriMappings; }\n" +
                "    public Iterator getServletInfos() { return servletInfo.values().iterator(); }\n" +
                "  }\n" +
                "  public static class FilterMgr { public Map _filterWrappers = new LinkedHashMap(); }\n" +
                "  public static class F1 {}\n" +
                "  public static class S1 {}\n" +
                "  public static class L1 {}\n" +
                "}\n"},
            {"com/ibm/wsspi/webcontainer/WebContainerRequestState.java",
                "package com.ibm.wsspi.webcontainer;\n" +
                "import com.ibm.ws.webcontainer.webapp.WebApp;\n" +
                "public class WebContainerRequestState {\n" +
                "  private static final WebContainerRequestState INST = new WebContainerRequestState();\n" +
                "  private final Req req = new Req();\n" +
                "  public static WebContainerRequestState getInstance(boolean create) { return INST; }\n" +
                "  public Req getCurrentThreadsIExtendedRequest() { return req; }\n" +
                "  public static class Req {\n" +
                "    private final Dc dc = new Dc();\n" +
                "    public Dc getWebAppDispatcherContext() { return dc; }\n" +
                "  }\n" +
                "  public static class Dc {\n" +
                "    private final WebApp wa = new WebApp();\n" +
                "    public WebApp getWebApp() { return wa; }\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "websphere", files);
        URLClassLoader env = new URLClassLoader(new URL[]{dir.toURI().toURL()}, null);
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "websphere", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("websphere", snap, "\"container_type\":\"websphere\"");
            assertContains("websphere", snap, "\"name\":\"wsf1\"");
            assertContains("websphere", snap, "\"type\":\"listener\"");
            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "filter"); rem.put("c", "/was"); rem.put("n", "wsf1");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("websphere remove", after, "\"name\":\"wsf1\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            env.close();
        }
    }

    private static void verifyResin(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"com/caucho/server/webapp/WebApp.java",
                "package com.caucho.server.webapp;\n" +
                "import java.util.*;\n" +
                "public class WebApp {\n" +
                "  public FilterMgr _filterManager = new FilterMgr();\n" +
                "  public FilterMapper _filterMapper = new FilterMapper();\n" +
                "  public ServletMgr _servletManager = new ServletMgr();\n" +
                "  public List _requestListeners = new ArrayList();\n" +
                "  public WebApp() {\n" +
                "    FilterCfg fc = new FilterCfg(\"rf1\", new F1());\n" +
                "    _filterManager._filters.put(\"rf1\", fc);\n" +
                "    _filterManager._instances.put(\"rf1\", fc._filter);\n" +
                "    _filterMapper._filterMap.add(new FilterMap(\"rf1\", \"/*\"));\n" +
                "    _servletManager._servlets.put(\"rs1\", new ServletCfg(\"rs1\", new S1()));\n" +
                "    _requestListeners.add(new L1());\n" +
                "  }\n" +
                "  public String getContextPath() { return \"/resin\"; }\n" +
                "  public String getRootDirectory() { return \"/var/resin\"; }\n" +
                "  public static class FilterCfg {\n" +
                "    private final String n; public final Object _filter;\n" +
                "    public FilterCfg(String name, Object f) { n = name; _filter = f; }\n" +
                "    public String getFilterName() { return n; }\n" +
                "    public String getFilterClassName() { return _filter.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class FilterMap {\n" +
                "    public final String _filterName; private final String pat;\n" +
                "    public FilterMap(String f, String p) { _filterName = f; pat = p; }\n" +
                "    public String getFilterName() { return _filterName; }\n" +
                "    public String getURLPattern() { return pat; }\n" +
                "  }\n" +
                "  public static class FilterMgr { public Map _filters = new LinkedHashMap(); public Map _instances = new LinkedHashMap(); }\n" +
                "  public static class FilterMapper { public List _filterMap = new ArrayList(); }\n" +
                "  public static class ServletCfg {\n" +
                "    private final String n; public final Object _servlet;\n" +
                "    public ServletCfg(String name, Object s) { n = name; _servlet = s; }\n" +
                "    public String getServletName() { return n; }\n" +
                "    public String getServletClassName() { return _servlet.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class ServletMgr { public Map _servlets = new LinkedHashMap(); }\n" +
                "  public static class F1 {}\n" +
                "  public static class S1 {}\n" +
                "  public static class L1 {}\n" +
                "}\n"},
            {"com/caucho/server/dispatch/ServletInvocation.java",
                "package com.caucho.server.dispatch;\n" +
                "import com.caucho.server.webapp.WebApp;\n" +
                "public class ServletInvocation {\n" +
                "  private static final Req REQ = new Req();\n" +
                "  public static Req getContextRequest() { return REQ; }\n" +
                "  public static class Req {\n" +
                "    private final WebApp wa = new WebApp();\n" +
                "    public WebApp getWebApp() { return wa; }\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "resin", files);
        URLClassLoader env = new URLClassLoader(new URL[]{dir.toURI().toURL()}, null);
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "resin", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("resin", snap, "\"container_type\":\"resin\"");
            assertContains("resin", snap, "\"name\":\"rf1\"");
            assertContains("resin", snap, "\"name\":\"rs1\"");
            assertContains("resin", snap, "\"type\":\"listener\"");
            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "filter"); rem.put("c", "/resin"); rem.put("n", "rf1");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("resin remove", after, "\"name\":\"rf1\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            env.close();
        }
    }

    private static void verifyResin2(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"com/caucho/server/http/Application.java",
                "package com.caucho.server.http;\n" +
                "import java.net.*; import java.util.*;\n" +
                "public class Application {\n" +
                "  public Map _filters = new LinkedHashMap();\n" +
                "  public List _filterMap = new ArrayList();\n" +
                "  public Map _servlets = new LinkedHashMap();\n" +
                "  public String getContextPath() { return \"/r2\"; }\n" +
                "  public static class FCfg {\n" +
                "    private final String n; public final Object _filter;\n" +
                "    public FCfg(String name, Object f) { n = name; _filter = f; }\n" +
                "    public String getFilterName() { return n; }\n" +
                "    public String getFilterClassName() { return _filter.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class FMap {\n" +
                "    public final String _filterName; public final String _urlPattern;\n" +
                "    public FMap(String f, String p) { _filterName = f; _urlPattern = p; }\n" +
                "  }\n" +
                "  public static class SCfg {\n" +
                "    public final Object _servlet;\n" +
                "    public SCfg(Object s) { _servlet = s; }\n" +
                "    public String getClassName() { return _servlet.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class F1 {}\n" +
                "  public static class S1 {}\n" +
                "  public static class EnvLoader extends URLClassLoader {\n" +
                "    private final Object app;\n" +
                "    public EnvLoader(URL[] u, ClassLoader p, Object a) { super(u, p); app = a; }\n" +
                "    public Object getAttribute(String k) { return \"caucho.application\".equals(k) ? app : null; }\n" +
                "  }\n" +
                "  public static ClassLoader createRuntime(URL[] u, ClassLoader p) {\n" +
                "    Application a = new Application();\n" +
                "    a._filters.put(\"r2f1\", new FCfg(\"r2f1\", new F1()));\n" +
                "    a._filterMap.add(new FMap(\"r2f1\", \"/*\"));\n" +
                "    a._servlets.put(\"r2s1\", new SCfg(new S1()));\n" +
                "    return new EnvLoader(u, p, a);\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "resin2", files);
        URL[] urls = new URL[]{dir.toURI().toURL()};
        URLClassLoader base = new URLClassLoader(urls, null);
        Class cls = Class.forName("com.caucho.server.http.Application", true, base);
        ClassLoader env = (ClassLoader) cls.getMethod("createRuntime", new Class[]{URL[].class, ClassLoader.class}).invoke(null, new Object[]{urls, base});
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "resin2", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("resin2", snap, "\"container_type\":\"resin\"");
            assertContains("resin2", snap, "\"name\":\"r2f1\"");
            assertContains("resin2", snap, "\"name\":\"r2s1\"");
            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "filter"); rem.put("c", "/r2"); rem.put("n", "r2f1");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("resin2 remove", after, "\"name\":\"r2f1\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            base.close();
        }
    }

    private static void verifyApusic(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"com/apusic/web/container/WebContainer.java",
                "package com.apusic.web.container;\n" +
                "import java.net.*; import java.util.*;\n" +
                "public class WebContainer {\n" +
                "  public Map filters = new LinkedHashMap();\n" +
                "  public FMapper filterMapper = new FMapper();\n" +
                "  public Map servlets = new LinkedHashMap();\n" +
                "  public List listeners = new ArrayList();\n" +
                "  public String getContextPath() { return \"/apusic\"; }\n" +
                "  public static class FHolder {\n" +
                "    public final Object filter;\n" +
                "    public FHolder(Object f) { filter = f; }\n" +
                "    public String getFilterClass() { return filter.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class FMapping {\n" +
                "    public final String filterName; public final String urlPattern;\n" +
                "    public FMapping(String f, String p) { filterName = f; urlPattern = p; }\n" +
                "  }\n" +
                "  public static class FMapper { public List filterMappings = new ArrayList(); }\n" +
                "  public static class SHolder {\n" +
                "    public final Object servlet;\n" +
                "    public SHolder(Object s) { servlet = s; }\n" +
                "    public String getServletClass() { return servlet.getClass().getName(); }\n" +
                "  }\n" +
                "  public static class F1 {}\n" +
                "  public static class S1 {}\n" +
                "  public static class L1 {}\n" +
                "  public static class EnvLoader extends URLClassLoader {\n" +
                "    public final Object webContainer;\n" +
                "    public EnvLoader(URL[] u, ClassLoader p, Object c) { super(u, p); webContainer = c; }\n" +
                "  }\n" +
                "  public static ClassLoader createRuntime(URL[] u, ClassLoader p) {\n" +
                "    WebContainer c = new WebContainer();\n" +
                "    c.filters.put(\"af1\", new FHolder(new F1()));\n" +
                "    c.filterMapper.filterMappings.add(new FMapping(\"af1\", \"/*\"));\n" +
                "    c.servlets.put(\"as1\", new SHolder(new S1()));\n" +
                "    c.listeners.add(new L1());\n" +
                "    return new EnvLoader(u, p, c);\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "apusic", files);
        URL[] urls = new URL[]{dir.toURI().toURL()};
        URLClassLoader base = new URLClassLoader(urls, null);
        Class cls = Class.forName("com.apusic.web.container.WebContainer", true, base);
        ClassLoader env = (ClassLoader) cls.getMethod("createRuntime", new Class[]{URL[].class, ClassLoader.class}).invoke(null, new Object[]{urls, base});
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "apusic", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("apusic", snap, "\"container_type\":\"apusic\"");
            assertContains("apusic", snap, "\"name\":\"af1\"");
            assertContains("apusic", snap, "\"name\":\"as1\"");
            assertContains("apusic", snap, "\"type\":\"listener\"");
            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "filter"); rem.put("c", "/apusic"); rem.put("n", "af1");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("apusic remove", after, "\"name\":\"af1\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            base.close();
        }
    }

    private static void verifySpringMvc(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"org/springframework/web/servlet/DispatcherServlet.java", "package org.springframework.web.servlet; public class DispatcherServlet {}"},
            {"org/springframework/web/servlet/HandlerMapping.java", "package org.springframework.web.servlet; public interface HandlerMapping {}"},
            {"org/springframework/context/ApplicationContext.java", "package org.springframework.context; public interface ApplicationContext {}"},
            {"org/springframework/web/context/ContextLoader.java",
                "package org.springframework.web.context;\n" +
                "import java.lang.reflect.Method; import java.util.*;\n" +
                "import org.springframework.context.ApplicationContext;\n" +
                "import org.springframework.web.servlet.HandlerMapping;\n" +
                "public class ContextLoader {\n" +
                "  private static final WebCtx CTX = new WebCtx();\n" +
                "  public static Object getCurrentWebApplicationContext() { return CTX; }\n" +
                "  public static class SampleInterceptor {}\n" +
                "  public static class SampleController { public void handle() {} }\n" +
                "  public static class MappingInfo {\n" +
                "    private final String pat;\n" +
                "    public MappingInfo(String p) { pat = p; }\n" +
                "    public Set getPatternValues() { return Collections.singleton(pat); }\n" +
                "  }\n" +
                "  public static class HandlerMethodObj {\n" +
                "    private final Object bean; private final Method method;\n" +
                "    public HandlerMethodObj(Object b, Method m) { bean = b; method = m; }\n" +
                "    public Object getBean() { return bean; }\n" +
                "    public Class getBeanType() { return bean.getClass(); }\n" +
                "    public Method getMethod() { return method; }\n" +
                "  }\n" +
                "  public static class RmMapping implements HandlerMapping {\n" +
                "    public List adaptedInterceptors = new ArrayList();\n" +
                "    public Map handlerMethods = new LinkedHashMap();\n" +
                "    public RmMapping() {\n" +
                "      adaptedInterceptors.add(new SampleInterceptor());\n" +
                "      try {\n" +
                "        SampleController c = new SampleController();\n" +
                "        handlerMethods.put(new MappingInfo(\"/ctrl\"), new HandlerMethodObj(c, SampleController.class.getMethod(\"handle\", new Class[0])));\n" +
                "      } catch (Exception e) { throw new RuntimeException(e); }\n" +
                "    }\n" +
                "    public Map getHandlerMethods() { return handlerMethods; }\n" +
                "    public void unregisterMapping(Object info) { handlerMethods.remove(info); }\n" +
                "  }\n" +
                "  public static class WebCtx implements ApplicationContext {\n" +
                "    public final RmMapping rm = new RmMapping();\n" +
                "    public String getDisplayName() { return \"SpringMvcCtx\"; }\n" +
                "    public Map getBeansOfType(Class t) {\n" +
                "      Map m = new LinkedHashMap(); m.put(\"requestMappingHandlerMapping\", rm); return m;\n" +
                "    }\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "spring_mvc", files);
        URLClassLoader env = new URLClassLoader(new URL[]{dir.toURI().toURL()}, null);
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "", "spring_mvc");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("spring_mvc", snap, "\"container_type\":\"spring_mvc\"");
            assertContains("spring_mvc", snap, "\"type\":\"interceptor\"");
            assertContains("spring_mvc", snap, "\"type\":\"controller\"");
            assertContains("spring_mvc", snap, "SampleController#handle");

            Map remI = new LinkedHashMap(); remI.put("a", "remove"); remI.put("t", "interceptor");
            remI.put("cls", "org.springframework.web.context.ContextLoader$SampleInterceptor");
            String afterI = decodeSnapshotJson(execPlugin(plugin, remI));
            assertNotContains("spring_mvc remove interceptor", afterI, "\"type\":\"interceptor\"");

            Map remC = new LinkedHashMap(); remC.put("a", "remove"); remC.put("t", "controller");
            remC.put("n", "ContextLoader$SampleController#handle");
            String afterC = decodeSnapshotJson(execPlugin(plugin, remC));
            assertNotContains("spring_mvc remove controller", afterC, "\"type\":\"controller\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            env.close();
        }
    }

    private static void verifySpringWebFlux(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"org/springframework/web/reactive/DispatcherHandler.java",
                "package org.springframework.web.reactive;\n" +
                "import java.util.*;\n" +
                "public class DispatcherHandler {\n" +
                "  public List handlerMappings = new ArrayList();\n" +
                "  public List getHandlerMappings() { return handlerMappings; }\n" +
                "}\n"},
            {"org/springframework/context/ApplicationContext.java", "package org.springframework.context; public interface ApplicationContext {}"},
            {"org/springframework/web/reactive/result/method/annotation/RequestMappingHandlerMapping.java",
                "package org.springframework.web.reactive.result.method.annotation;\n" +
                "import java.lang.reflect.Method; import java.util.*;\n" +
                "public class RequestMappingHandlerMapping {\n" +
                "  public Map methods = new LinkedHashMap();\n" +
                "  public Map getHandlerMethods() { return methods; }\n" +
                "  public void unregisterMapping(Object info) { methods.remove(info); }\n" +
                "  public static class SampleReactiveController { public void post() {} }\n" +
                "  public static class PatCond { public Set getPatterns() { return Collections.singleton(\"/wf-method\"); } }\n" +
                "  public static class Info { public PatCond getPatternsCondition() { return new PatCond(); } }\n" +
                "  public static class HM {\n" +
                "    private final Object b; private final Method m;\n" +
                "    public HM(Object bean, Method method) { b = bean; m = method; }\n" +
                "    public Object getBean() { return b; }\n" +
                "    public Class getBeanType() { return b.getClass(); }\n" +
                "    public Method getMethod() { return m; }\n" +
                "  }\n" +
                "}\n"},
            {"org/springframework/web/reactive/function/server/support/RouterFunctionMapping.java",
                "package org.springframework.web.reactive.function.server.support;\n" +
                "public class RouterFunctionMapping {\n" +
                "  public Object routerFunction = new RouteLeaf();\n" +
                "  public Object getRouterFunction() { return routerFunction; }\n" +
                "  public static class SampleHandlerFn {}\n" +
                "  public static class RouteLeaf {\n" +
                "    public Object predicate = \"GET && /wf-fn\";\n" +
                "    public Object handlerFunction = new SampleHandlerFn();\n" +
                "  }\n" +
                "}\n"},
            {"org/springframework/web/server/handler/FilteringWebHandler.java",
                "package org.springframework.web.server.handler;\n" +
                "import java.util.*;\n" +
                "public class FilteringWebHandler {\n" +
                "  public List filters = new ArrayList();\n" +
                "  public Object delegate;\n" +
                "  public Object getDelegate() { return delegate; }\n" +
                "  public static class SampleWebFilter {}\n" +
                "}\n"},
            {"org/springframework/context/support/LiveBeansView.java",
                "package org.springframework.context.support;\n" +
                "import java.util.*;\n" +
                "import org.springframework.context.ApplicationContext;\n" +
                "import org.springframework.web.reactive.DispatcherHandler;\n" +
                "import org.springframework.web.server.handler.FilteringWebHandler;\n" +
                "import org.springframework.web.reactive.result.method.annotation.RequestMappingHandlerMapping;\n" +
                "import org.springframework.web.reactive.function.server.support.RouterFunctionMapping;\n" +
                "public class LiveBeansView {\n" +
                "  private static final Ctx SINGLETON = new Ctx();\n" +
                "  public Set applicationContexts = Collections.singleton(SINGLETON);\n" +
                "  public static class Ctx implements ApplicationContext {\n" +
                "    public final FilteringWebHandler fwh = new FilteringWebHandler();\n" +
                "    public final DispatcherHandler dh = new DispatcherHandler();\n" +
                "    public final RequestMappingHandlerMapping rm = new RequestMappingHandlerMapping();\n" +
                "    public final RouterFunctionMapping rfm = new RouterFunctionMapping();\n" +
                "    public Ctx() {\n" +
                "      fwh.delegate = dh;\n" +
                "      fwh.filters.add(new FilteringWebHandler.SampleWebFilter());\n" +
                "      dh.handlerMappings.add(rm);\n" +
                "      dh.handlerMappings.add(rfm);\n" +
                "      try {\n" +
                "        RequestMappingHandlerMapping.SampleReactiveController c = new RequestMappingHandlerMapping.SampleReactiveController();\n" +
                "        rm.methods.put(new RequestMappingHandlerMapping.Info(), new RequestMappingHandlerMapping.HM(c, c.getClass().getMethod(\"post\", new Class[0])));\n" +
                "      } catch (Exception e) { throw new RuntimeException(e); }\n" +
                "    }\n" +
                "    public String getDisplayName() { return \"WebFluxApp\"; }\n" +
                "    public Object getBean(String name) { return \"webHandler\".equals(name) ? fwh : null; }\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "spring_webflux", files);
        URLClassLoader env = new URLClassLoader(new URL[]{dir.toURI().toURL()}, null);
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "spring_webflux", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("spring_webflux", snap, "\"container_type\":\"spring_webflux\"");
            assertContains("spring_webflux", snap, "\"type\":\"webflux_filter\"");
            assertContains("spring_webflux", snap, "\"type\":\"webflux_handler_method\"");
            assertContains("spring_webflux", snap, "\"type\":\"webflux_handler_function\"");

            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "webflux_filter");
            rem.put("cls", "org.springframework.web.server.handler.FilteringWebHandler$SampleWebFilter");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("spring_webflux remove filter", after, "\"type\":\"webflux_filter\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            env.close();
        }
    }

    private static void verifyNetty(File workRoot, byte[] probeBytes, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"io/netty/channel/Channel.java", "package io.netty.channel; public interface Channel {}"},
            {"io/netty/channel/ServerChannel.java", "package io.netty.channel; public interface ServerChannel extends Channel {}"},
            {"io/netty/channel/ChannelPipeline.java", "package io.netty.channel; public class ChannelPipeline { public Object head; }"},
            {"com/xxl/job/core/server/EmbedServer.java", "package com.xxl.job.core.server; public class EmbedServer {}"},
            {"io/netty/bootstrap/ServerBootstrap.java",
                "package io.netty.bootstrap;\n" +
                "import io.netty.channel.*;\n" +
                "public class ServerBootstrap {\n" +
                "  public static class OriginalInit {}\n" +
                "  public static class ShellChannelHandler {}\n" +
                "  public static class XxlInjectorInit {\n" +
                "    public static Class handlerClass = ShellChannelHandler.class;\n" +
                "    public static Object originalChildHandler = new OriginalInit();\n" +
                "    public String handlerName = \"nooneXxlHandler\";\n" +
                "  }\n" +
                "  public static class ServerBootstrapAcceptor {\n" +
                "    public Object childHandler = new XxlInjectorInit();\n" +
                "  }\n" +
                "  public static class Node {\n" +
                "    public String name; private final Object h; public Node next;\n" +
                "    public Node(String n, Object handler) { name = n; h = handler; }\n" +
                "    public Object handler() { return h; }\n" +
                "  }\n" +
                "  public static class SrvCh implements ServerChannel {\n" +
                "    public final ChannelPipeline pipeline = new ChannelPipeline();\n" +
                "    public SrvCh() {\n" +
                "      Node head = new Node(\"head\", new Object());\n" +
                "      Node acc = new Node(\"ServerBootstrap$ServerBootstrapAcceptor#0\", new ServerBootstrapAcceptor());\n" +
                "      head.next = acc;\n" +
                "      pipeline.head = head;\n" +
                "    }\n" +
                "    public ChannelPipeline pipeline() { return pipeline; }\n" +
                "  }\n" +
                "  public static class ReactorConfigurer {}\n" +
                "  public static class SrvCfg { public Object doOnChannelInit = new ReactorConfigurer(); }\n" +
                "  public static class DispSrv {\n" +
                "    public final SrvCfg cfg = new SrvCfg();\n" +
                "    public final SrvCh ch = new SrvCh();\n" +
                "    public SrvCfg config() { return cfg; }\n" +
                "    public SrvCh channel() { return ch; }\n" +
                "  }\n" +
                "  public static class NettyWebServerThread extends Thread {\n" +
                "    public final Object disposableServer = new DispSrv();\n" +
                "    public NettyWebServerThread() { super(\"NettyWebServer-fixture\"); setDaemon(true); }\n" +
                "    public void run() { try { Thread.sleep(60000L); } catch (InterruptedException ignored) {} }\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "netty", files);
        URLClassLoader env = new URLClassLoader(new URL[]{dir.toURI().toURL()}, null);
        Class srvCls = Class.forName("io.netty.bootstrap.ServerBootstrap$NettyWebServerThread", true, env);
        Thread nettyThread = (Thread) srvCls.newInstance();
        nettyThread.setContextClassLoader(env);
        nettyThread.start();
        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            assertProbe(probeBytes, env, "netty", "agent");
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("netty", snap, "\"container_type\":\"netty\"");
            assertContains("netty", snap, "\"display_name\":\"XXL-Job EmbedServer\"");
            assertContains("netty", snap, "\"name\":\"doOnChannelInit\"");
            assertContains("netty", snap, "\"name\":\"nooneXxlHandler\"");

            Map rem1 = new LinkedHashMap(); rem1.put("a", "remove"); rem1.put("t", "netty_handler"); rem1.put("n", "nooneXxlHandler");
            String after1 = decodeSnapshotJson(execPlugin(plugin, rem1));
            assertNotContains("netty remove xxl", after1, "\"name\":\"nooneXxlHandler\"");

            Map rem2 = new LinkedHashMap(); rem2.put("a", "remove"); rem2.put("t", "netty_handler"); rem2.put("n", "doOnChannelInit");
            String after2 = decodeSnapshotJson(execPlugin(plugin, rem2));
            assertNotContains("netty remove reactor", after2, "\"name\":\"doOnChannelInit\"");
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            nettyThread.interrupt();
            nettyThread.join(2000L);
            env.close();
        }
    }

    public static final class RecordingInstrumentation implements Instrumentation {
        public final List removedTransformers = new ArrayList();
        public final List retransformedClasses = new ArrayList();
        public void addTransformer(ClassFileTransformer t, boolean canRetransform) {}
        public void addTransformer(ClassFileTransformer t) {}
        public boolean removeTransformer(ClassFileTransformer t) { removedTransformers.add(t); return true; }
        public boolean isRetransformClassesSupported() { return true; }
        public void retransformClasses(Class[] classes) {
            for (int i = 0; i < classes.length; i++) retransformedClasses.add(classes[i].getName());
        }
        public boolean isRedefineClassesSupported() { return false; }
        public void redefineClasses(ClassDefinition[] definitions) {}
        public boolean isModifiableClass(Class theClass) { return true; }
        public Class[] getAllLoadedClasses() { return new Class[]{String.class}; }
        public Class[] getInitiatedClasses(ClassLoader loader) { return new Class[0]; }
        public long getObjectSize(Object objectToSize) { return 0L; }
        public void appendToBootstrapClassLoaderSearch(java.util.jar.JarFile jarfile) {}
        public void appendToSystemClassLoaderSearch(java.util.jar.JarFile jarfile) {}
        public boolean isNativeMethodPrefixSupported() { return false; }
        public void setNativeMethodPrefix(ClassFileTransformer transformer, String prefix) {}
    }

    private static void verifyJavaAgent(File workRoot, byte[] pluginBytes) throws Exception {
        String[][] files = new String[][]{
            {"sample/agent/SampleHookAgent.java",
                "package sample.agent;\n" +
                "import java.lang.instrument.*;\n" +
                "import java.security.ProtectionDomain;\n" +
                "public class SampleHookAgent {\n" +
                "  public static Instrumentation INST;\n" +
                "  public static final Cfg CONFIG = new Cfg();\n" +
                "  public static volatile ClassFileTransformer transformer = new HookTransformer();\n" +
                "  public static class Cfg {\n" +
                "    public final String[] dottedTargetClasses = new String[]{\"java.lang.String\"};\n" +
                "    public final String[] targetMethods = new String[]{\"length\"};\n" +
                "  }\n" +
                "  public static class HookTransformer implements ClassFileTransformer {\n" +
                "    public final String shellClassName = \"sample.agent.InjectedHookAdapter\";\n" +
                "    public byte[] transform(ClassLoader l, String n, Class c, ProtectionDomain pd, byte[] b) { return b; }\n" +
                "  }\n" +
                "}\n"}
        };
        File dir = compileSources(workRoot, "agent", files);
        File agentJar = new File(workRoot, "sample-agent.jar");
        Manifest mf = new Manifest();
        mf.getMainAttributes().put(Attributes.Name.MANIFEST_VERSION, "1.0");
        mf.getMainAttributes().putValue("Agent-Class", "sample.agent.SampleHookAgent");
        mf.getMainAttributes().putValue("Can-Retransform-Classes", "true");
        JarOutputStream jos = new JarOutputStream(new FileOutputStream(agentJar), mf);
        String[] entries = new String[]{
            "sample/agent/SampleHookAgent.class",
            "sample/agent/SampleHookAgent$Cfg.class",
            "sample/agent/SampleHookAgent$HookTransformer.class"
        };
        for (int i = 0; i < entries.length; i++) {
            jos.putNextEntry(new JarEntry(entries[i]));
            jos.write(readAllBytes(new File(dir, entries[i])));
            jos.closeEntry();
        }
        jos.close();

        URLClassLoader env = new URLClassLoader(new URL[]{agentJar.toURI().toURL()}, JavaContainerSplitHarness.class.getClassLoader());
        Class agentCls = Class.forName("sample.agent.SampleHookAgent", true, env);
        RecordingInstrumentation recInst = new RecordingInstrumentation();
        agentCls.getField("INST").set(null, recInst);

        ClassLoader prev = Thread.currentThread().getContextClassLoader();
        Thread.currentThread().setContextClassLoader(env);
        try {
            Object plugin = new IsolatedPluginLoader(env).instantiate(pluginBytes);
            Map args = new LinkedHashMap(); args.put("a", "list");
            String snap = decodeSnapshotJson(execPlugin(plugin, args));
            assertContains("agent", snap, "\"container_type\":\"agent\"");
            assertContains("agent", snap, "\"type\":\"agent\"");
            assertContains("agent", snap, "\"class_name\":\"sample.agent.InjectedHookAdapter\"");
            assertContains("agent", snap, "java.lang.String#length");

            Map rem = new LinkedHashMap(); rem.put("a", "remove"); rem.put("t", "agent");
            rem.put("cls", "sample.agent.InjectedHookAdapter");
            String after = decodeSnapshotJson(execPlugin(plugin, rem));
            assertNotContains("agent remove", after, "InjectedHookAdapter");
            if (recInst.removedTransformers.size() != 1 || !recInst.retransformedClasses.contains("java.lang.String")) {
                throw new RuntimeException("agent remove did not invoke removeTransformer + retransformClasses: removed="
                        + recInst.removedTransformers + " retransformed=" + recInst.retransformedClasses);
            }
        } finally {
            Thread.currentThread().setContextClassLoader(prev);
            env.close();
        }
    }

    public static void main(String[] args) throws Exception {
        if (args.length < 2) {
            throw new IllegalArgumentException("Usage: JavaContainerSplitHarness <plugins_dist_dir> <work_dir>");
        }
        File pluginsDir = new File(args[0]);
        File workRoot = new File(args[1]);
        if (!workRoot.exists() && !workRoot.mkdirs()) throw new RuntimeException("mkdirs failed: " + workRoot);

        connectorBridgeDir = compileSources(workRoot, "bridge", new String[][]{
            {"ConnectorBridgeLoader.java",
                "public class ConnectorBridgeLoader extends ClassLoader {\n" +
                "  public ConnectorBridgeLoader(ClassLoader p) { super(p); }\n" +
                "  public Class define(byte[] b) { return defineClass(null, b, 0, b.length); }\n" +
                "}\n"}
        });

        byte[] probeBytes = readAllBytes(new File(pluginsDir, "JavaContainerProbePlugin.class"));

        verifyCatalinaVariant(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "TomcatContainerPlugin.class")),
                "tomcat", "org.apache.catalina", "org.apache.catalina.core", "StandardContext", false, false);
        verifyCatalinaVariant(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "GlassFishContainerPlugin.class")),
                "glassfish", "org.apache.catalina", "com.sun.enterprise.web", "WebModule", false, true);
        verifyCatalinaVariant(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "InforSuiteContainerPlugin.class")),
                "inforsuite", "org.apache.catalina", "com.cvicse.inforsuite.enterprise.web", "WebModule", true, false);
        verifyCatalinaVariant(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "TongWebContainerPlugin.class")),
                "tongweb", "com.tongweb.catalina", "com.tongweb.catalina.core", "StandardContext", false, false);
        verifyCatalinaVariant(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "BesContainerPlugin.class")),
                "bes", "com.bes.enterprise.webtier", "com.bes.enterprise.webtier.core", "StandardContext", false, false);

        verifyJetty(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "JettyContainerPlugin.class")));
        verifyJetty5(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "Jetty5ContainerPlugin.class")));
        verifyUndertow(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "UndertowContainerPlugin.class")));
        verifyWebLogic(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "WebLogicContainerPlugin.class")));
        verifyWebSphere(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "WebSphereContainerPlugin.class")));
        verifyResin(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "ResinContainerPlugin.class")));
        verifyResin2(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "Resin2ContainerPlugin.class")));
        verifyApusic(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "ApusicContainerPlugin.class")));
        verifySpringMvc(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "SpringMvcContainerPlugin.class")));
        verifySpringWebFlux(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "SpringWebFluxContainerPlugin.class")));
        verifyNetty(workRoot, probeBytes, readAllBytes(new File(pluginsDir, "NettyContainerPlugin.class")));
        verifyJavaAgent(workRoot, readAllBytes(new File(pluginsDir, "JavaAgentContainerPlugin.class")));
        String[] extraContainers = new String[]{
            "TomcatExtContainerPlugin.class",
            "JettyExtContainerPlugin.class",
            "JavaRpcContainerPlugin.class",
            "JavaSchedulerContainerPlugin.class"
        };
        for (int i = 0; i < extraContainers.length; i++) {
            Object extraPlugin = new IsolatedPluginLoader(JavaContainerSplitHarness.class.getClassLoader())
                    .instantiate(readAllBytes(new File(pluginsDir, extraContainers[i])));
            Map extraArgs = new LinkedHashMap();
            extraArgs.put("a", "list");
            Map extraOut = execPlugin(extraPlugin, extraArgs);
            String okVal = String.valueOf(extraOut.get("ok"));
            if ("1".equals(okVal)) {
                String extraSnap = decodeSnapshotJson(extraOut);
                assertContains(extraContainers[i], extraSnap, "\"items\"");
            } else if ("0".equals(okVal)) {
                Object rawEc = extraOut.get("error_code") != null ? extraOut.get("error_code") : extraOut.get("ec");
                String ecVal = rawEc instanceof byte[]
                        ? new String((byte[]) rawEc, "UTF-8")
                        : String.valueOf(rawEc);
                if (!"container_not_detected".equals(ecVal)) {
                    throw new RuntimeException(extraContainers[i] + " unexpected error: " + extraOut);
                }
            } else {
                throw new RuntimeException(extraContainers[i] + " unexpected output: " + extraOut);
            }
        }

        System.out.println("Verified all 22 split java.container plugins (probe, discovery, lockout protection, and live removal)");
    }
}
