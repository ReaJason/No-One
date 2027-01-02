import java.io.BufferedReader;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.Reader;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.math.BigDecimal;
import java.net.URI;
import java.net.URL;
import java.net.URLClassLoader;
import java.net.URLDecoder;
import java.security.MessageDigest;
import java.sql.Array;
import java.sql.Blob;
import java.sql.Clob;
import java.sql.Connection;
import java.sql.DatabaseMetaData;
import java.sql.Date;
import java.sql.Driver;
import java.sql.DriverManager;
import java.sql.PreparedStatement;
import java.sql.ResultSet;
import java.sql.ResultSetMetaData;
import java.sql.SQLException;
import java.sql.SQLWarning;
import java.sql.Savepoint;
import java.sql.Statement;
import java.sql.Time;
import java.sql.Timestamp;
import java.sql.Types;
import java.util.ArrayList;
import java.util.Calendar;
import java.util.Collection;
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
import java.util.TimeZone;
import java.util.WeakHashMap;
import java.util.jar.Attributes;
import java.util.jar.Manifest;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.zip.GZIPOutputStream;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;
import java.util.zip.ZipInputStream;

/**
 * NoOne Database Manager Plugin (db.manager v1.0.0) for Java 5+ (bytecode 49.0).
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO lambdas.
 */
public final class DbManagerPlugin extends ClassLoader implements Runnable {

    private static final int MAX_SESSIONS = 16;
    private static final int MAX_LOADER_CACHE = 16;
    private static final int MAX_MEM_JAR_BYTES = 16 * 1024 * 1024;
    private static final int MAX_MEM_JAR_ENTRIES = 65536;
    private static final long MAX_MEM_JAR_UNCOMP_BYTES = 64L * 1024L * 1024L;
    private static final long SESSION_IDLE_MS = 600000L;
    private static final long BORROW_SESSION_IDLE_MS = 60000L;
    private static final int MAX_CURSORS_PER_SESSION = 4;
    private static final long CURSOR_IDLE_MS = 180000L;
    private static final int DEF_MAX_ROWS = 200;
    private static final int MAX_MAX_ROWS = 1000;
    private static final int DEF_BYTE_BUDGET = 524288;
    private static final int MAX_BYTE_BUDGET = 524288;
    private static final int MIN_BYTE_BUDGET = 512;
    private static final int DEF_PREVIEW_BYTES = 16384;
    private static final int MAX_PREVIEW_BYTES = 65536;
    private static final int MAX_TIMEOUT_MS = 30000;
    private static final int TAIL_RESERVE_BYTES = 384;
    private static final int JDBC_TYPE_ROWID = -8;
    private static final int JDBC_TYPE_NVARCHAR = -9;
    private static final int JDBC_TYPE_NCHAR = -15;
    private static final int JDBC_TYPE_LONGNVARCHAR = -16;
    private static final int JDBC_TYPE_SQLXML = 2009;
    private static final int JDBC_TYPE_NCLOB = 2011;
    private static final int JDBC_TYPE_TIME_TZ = 2013;
    private static final int JDBC_TYPE_TIMESTAMP_TZ = 2014;

    private static final int SESS_ID = 0;
    private static final int SESS_CONN = 1;
    private static final int SESS_SERVER = 2;
    private static final int SESS_CAPS = 3;
    private static final int SESS_IN_TX = 4;
    private static final int SESS_RO = 5;
    private static final int SESS_LAST_USED = 6;
    private static final int SESS_ACTIVE_STMT = 7;
    private static final int SESS_BUSY = 8;
    private static final int SESS_CANCELLED = 9;
    private static final int SESS_CURSORS = 10;
    private static final int SESS_LOCK = 11;
    private static final int SESS_ENGINE = 12;
    private static final int SESS_DRIVER = 13;
    private static final int SESS_LOADER = 14;
    private static final int SESS_TX_FAILED = 15;
    private static final int SESS_CLOSING = 16;
    private static final int SESS_BORROWED = 17;
    private static final int SESS_ORIG_AC = 18;
    private static final int SESS_ORIG_RO = 19;
    private static final int SESS_ORIG_ISO = 20;
    private static final int SESS_IDLE_MS = 21;
    private static final int SESS_SIZE = 22;

    private static final int CUR_ID = 0;
    private static final int CUR_STMT = 1;
    private static final int CUR_RS = 2;
    private static final int CUR_COLS = 3;
    private static final int CUR_LOOKAHEAD = 4;
    private static final int CUR_EOF = 5;
    private static final int CUR_LAST_USED = 6;
    private static final int CUR_SIZE = 7;

    private static final int COL_NAME = 0;
    private static final int COL_LABEL = 1;
    private static final int COL_KIND = 2;
    private static final int COL_NATIVE = 3;
    private static final int COL_JDBC_TYPE = 4;
    private static final int COL_PRECISION = 5;
    private static final int COL_SCALE = 6;
    private static final int COL_NULLABLE = 7;
    private static final int COL_SCHEMA = 8;
    private static final int COL_TABLE = 9;
    private static final int COL_SIZE = 10;

    private static final int MEM_SHA = 0;
    private static final int MEM_LABEL = 1;
    private static final int MEM_SIZE = 2;
    private static final int MEM_MANIFEST_VER = 3;
    private static final int MEM_SERVICES = 4;
    private static final int MEM_CLASS_MAJORS = 5;
    private static final int MEM_CLASSES = 6;
    private static final int MEM_RESOURCES = 7;
    private static final int MEM_ERRORS = 8;
    private static final int MEM_SIZE_FIELDS = 9;

    private static final Object STATE_LOCK = new Object();
    private static final Map SESSIONS = new LinkedHashMap();
    private static final Map LOADER_CACHE = new LinkedHashMap();
    private static final Map MEM_JAR_CACHE = new LinkedHashMap();
    private static final Map DRIVER_CACHE = new WeakHashMap();
    private static long sessionSeq = 0L;
    private static long cursorSeq = 0L;
    private static Thread borrowReaperThread = null;
    private static boolean borrowReaperStopping = false;

    private static final Pattern H2_RUNSCRIPT_PAT = Pattern.compile(
        "\\bRUNSCRIPT\\b(?:\\s+CHARSET\\s+(?:'[^']*'|\"[^\"]*\"|\\S+))?\\s+FROM\\s+(?:'([^']*)'|\"([^\"]*)\"|([^\\s;\\\\]+))",
        Pattern.CASE_INSENSITIVE);
    private static final Pattern H2_SCRIPT_TO_PAT = Pattern.compile(
        "\\b(?:SCRIPT|BACKUP)\\b(?:\\s+[A-Z0-9_]+)*\\s+TO\\s+(?:'([^']*)'|\"([^\"]*)\"|([^\\s;\\\\]+))",
        Pattern.CASE_INSENSITIVE);
    private static final Pattern H2_FILE_READ_CALL_PAT = Pattern.compile(
        "\\b(?:CSVREAD|CSVWRITE|FILE_READ)\\s*\\(\\s*(?:'([^']*)'|\"([^\"]*)\")",
        Pattern.CASE_INSENSITIVE);
    private static final Pattern H2_FILE_WRITE_CALL_PAT = Pattern.compile(
        "\\bFILE_WRITE\\s*\\([^,)]*,\\s*(?:'([^']*)'|\"([^\"]*)\")",
        Pattern.CASE_INSENSITIVE);
    private static final Pattern H2_DANGEROUS_KW_PAT = Pattern.compile(
        "\\b(?:RUNSCRIPT|CSVREAD|CSVWRITE|FILE_READ|FILE_WRITE)\\b|\\b(?:SCRIPT|BACKUP)\\s+(?:TO|SIMPLE|DROP|NOPASSWORDS|NODATA|BLOCKSIZE)\\b",
        Pattern.CASE_INSENSITIVE);

    private final Map memClasses;
    private final Map memResources;

    public DbManagerPlugin() {
        super();
        this.memClasses = null;
        this.memResources = null;
    }

    DbManagerPlugin(ClassLoader parent, Map memClasses, Map memResources) {
        super(parent);
        this.memClasses = memClasses;
        this.memResources = memResources;
    }

    protected Class findClass(String name) throws ClassNotFoundException {
        if (this.memClasses != null && name != null && !name.startsWith("java.")) {
            byte[] raw = (byte[]) this.memClasses.get(name);
            if (raw != null) {
                int dot = name.lastIndexOf('.');
                if (dot > 0) {
                    String pkgName = name.substring(0, dot);
                    if (getPackage(pkgName) == null) {
                        try {
                            definePackage(pkgName, null, null, null, null, null, null, null);
                        } catch (IllegalArgumentException ignored) {}
                    }
                }
                return defineClass(name, raw, 0, raw.length);
            }
        }
        throw new ClassNotFoundException(name);
    }

    protected URL findResource(String name) {
        return super.findResource(name);
    }

    public InputStream getResourceAsStream(String name) {
        if (this.memResources != null && name != null) {
            String norm = name.startsWith("/") ? name.substring(1) : name;
            byte[] raw = (byte[]) this.memResources.get(norm);
            if (raw != null) {
                return new ByteArrayInputStream(raw);
            }
        }
        return super.getResourceAsStream(name);
    }

    private static final char[] B64_CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
    private static final int[] B64_DEC = new int[128];

    static {
        for (int i = 0; i < B64_DEC.length; i++) {
            B64_DEC[i] = -1;
        }
        for (int i = 0; i < B64_CHARS.length; i++) {
            B64_DEC[B64_CHARS[i]] = i;
        }
    }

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
            closeAllResources();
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
                emitError(out, nativeTypes, mapThrowableCode(t, false), formatThrowable(t), extractSqlState(t), extractVendorCode(t));
            }
            return true;
        }
        return false;
    }

    private void dispatch(Map args, Map out, boolean nativeTypes) {
        String action = argStr(args, "a", "").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "action (a) is required", null, null);
            return;
        }
        if ("hello".equals(action)) {
            handleHello(out, nativeTypes);
        } else if ("drivers".equals(action)) {
            handleDrivers(args, out, nativeTypes);
        } else if ("test".equals(action)) {
            handleTest(args, out, nativeTypes);
        } else if ("open".equals(action)) {
            handleOpen(args, out, nativeTypes);
        } else if ("ping".equals(action)) {
            handlePing(args, out, nativeTypes);
        } else if ("close".equals(action)) {
            handleCloseSession(args, out, nativeTypes);
        } else if ("query".equals(action)) {
            handleQuery(args, out, nativeTypes);
        } else if ("exec".equals(action)) {
            handleExec(args, out, nativeTypes);
        } else if ("tx".equals(action)) {
            handleTx(args, out, nativeTypes);
        } else if ("fetch".equals(action)) {
            handleFetch(args, out, nativeTypes);
        } else if ("close_cursor".equals(action)) {
            handleCloseCursor(args, out, nativeTypes);
        } else if ("cancel".equals(action)) {
            handleCancel(args, out, nativeTypes);
        } else if ("meta_fallback".equals(action)) {
            handleMetaFallback(args, out, nativeTypes);
        } else {
            emitError(out, nativeTypes, "invalid_argument", "unsupported action: " + action, null, null);
        }
    }

    private void handleHello(Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        StringBuilder sb = new StringBuilder(512);
        sb.append("{\"kind\":\"hello\",\"runtime\":");
        appendRuntimeJson(sb);
        sb.append(",\"session\":{\"mode\":\"stateful\",\"transaction\":\"none\",\"read_only\":false}");
        sb.append(",\"capabilities\":");
        appendCapabilitiesJson(sb, defaultCapabilities(true));
        sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
        emitSuccess(out, nativeTypes, "", sb.toString());
    }

    private void handleDrivers(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        Map connSpec = argMap(args, "c");
        List rawLibs = argStringList(args, "libs");
        if (rawLibs.isEmpty() && connSpec != null) {
            rawLibs = argStringList(connSpec, "libs");
        }
        String engine = connSpec != null ? argStr(connSpec, "engine", "").trim().toLowerCase(Locale.ENGLISH) : "";
        String explicitDriver = connSpec != null ? argStr(connSpec, "driver", "").trim() : "";
        if (explicitDriver.length() == 0 && connSpec != null) {
            explicitDriver = argStr(connSpec, "backend", "").trim();
        }

        int jvmMajor = getJvmClassMajor();
        List missingShas = new ArrayList();
        List memJarRecs = resolveMemJarRecords(args, connSpec, jvmMajor, missingShas);
        if (!missingShas.isEmpty()) {
            emitError(out, nativeTypes, "mem_jar_cache_miss", "memory jar not cached on target: " + missingShas.get(0), null, null);
            return;
        }
        Map memLabels = extractMemJarLabels(args, connSpec);
        List jarFiles = collectJarFiles(rawLibs);
        List jarReports = new ArrayList();
        Map serviceDrivers = new LinkedHashMap();
        List scanTargets = new ArrayList();
        if (explicitDriver.length() > 0) {
            scanTargets.add(explicitDriver);
        }
        String[] engineCands = engineDriverCandidates(engine);
        for (int i = 0; i < engineCands.length; i++) {
            if (!scanTargets.contains(engineCands[i])) {
                scanTargets.add(engineCands[i]);
            }
        }

        for (int i = 0; i < rawLibs.size(); i++) {
            String p = (String) rawLibs.get(i);
            File f = new File(p);
            if (!f.exists()) {
                Map missing = new LinkedHashMap();
                missing.put("path", p);
                missing.put("size", new Long(0L));
                missing.put("manifest_version", "");
                missing.put("services", new ArrayList());
                missing.put("class_majors", new LinkedHashMap());
                missing.put("compatible", Boolean.FALSE);
                List errs = new ArrayList();
                errs.add("path does not exist: " + p);
                missing.put("errors", errs);
                jarReports.add(missing);
            }
        }

        for (int i = 0; i < jarFiles.size(); i++) {
            File jf = (File) jarFiles.get(i);
            Map rep = inspectJar(jf, scanTargets, jvmMajor);
            jarReports.add(rep);
            List svcs = (List) rep.get("services");
            Map majors = (Map) rep.get("class_majors");
            if (svcs != null) {
                for (int j = 0; j < svcs.size(); j++) {
                    String drv = (String) svcs.get(j);
                    Integer maj = majors != null ? (Integer) majors.get(drv) : null;
                    boolean compat = maj == null || maj.intValue() <= jvmMajor;
                    serviceDrivers.put(drv, Boolean.valueOf(compat));
                }
            }
        }

        for (int i = 0; i < memJarRecs.size(); i++) {
            Object[] rec = (Object[]) memJarRecs.get(i);
            String sha = (String) rec[MEM_SHA];
            String labelOverride = memLabels != null ? (String) memLabels.get(sha) : null;
            Map rep = inspectMemJarRecord(rec, scanTargets, jvmMajor, labelOverride);
            jarReports.add(rep);
            List svcs = (List) rep.get("services");
            Map majors = (Map) rep.get("class_majors");
            if (svcs != null) {
                for (int j = 0; j < svcs.size(); j++) {
                    String drv = (String) svcs.get(j);
                    Integer maj = majors != null ? (Integer) majors.get(drv) : null;
                    boolean compat = maj == null || maj.intValue() <= jvmMajor;
                    serviceDrivers.put(drv, Boolean.valueOf(compat));
                }
            }
        }

        ClassLoader libsLoader = null;
        if (!jarFiles.isEmpty() || !memJarRecs.isEmpty()) {
            try {
                libsLoader = getOrCreateDriverClassLoader(jarFiles, memJarRecs);
            } catch (Throwable ignored) {
                libsLoader = null;
            }
        }

        List runtimeLoaders = collectRuntimeClassLoaders();
        Map runtimeServiceJars = new LinkedHashMap();
        List runtimeServiceDrivers = new ArrayList();
        collectServiceDriversFromLoaders(runtimeLoaders, runtimeServiceDrivers, runtimeServiceJars);
        for (int i = 0; i < runtimeServiceDrivers.size(); i++) {
            String drv = (String) runtimeServiceDrivers.get(i);
            if (!serviceDrivers.containsKey(drv)) {
                serviceDrivers.put(drv, Boolean.TRUE);
            }
        }

        List candidateNames = new ArrayList();
        if (explicitDriver.length() > 0) {
            addUnique(candidateNames, explicitDriver);
        }
        for (Iterator it = serviceDrivers.keySet().iterator(); it.hasNext();) {
            addUnique(candidateNames, (String) it.next());
        }
        for (int i = 0; i < engineCands.length; i++) {
            addUnique(candidateNames, engineCands[i]);
        }
        if (engine.length() == 0) {
            String[] allKnown = allKnownDrivers();
            for (int i = 0; i < allKnown.length; i++) {
                addUnique(candidateNames, allKnown[i]);
            }
        }

        StringBuilder sb = new StringBuilder(1024);
        sb.append("{\"kind\":\"drivers\",\"runtime\":");
        appendRuntimeJson(sb);
        sb.append(",\"jars\":[");
        for (int i = 0; i < jarReports.size(); i++) {
            if (i > 0) {
                sb.append(',');
            }
            Map rep = (Map) jarReports.get(i);
            sb.append("{\"path\":");
            appendJsonStr(sb, String.valueOf(rep.get("path")));
            sb.append(",\"size\":").append(rep.get("size"));
            sb.append(",\"manifest_version\":");
            appendJsonStr(sb, String.valueOf(rep.get("manifest_version")));
            sb.append(",\"services\":");
            appendJsonStringList(sb, (List) rep.get("services"));
            sb.append(",\"class_majors\":{");
            Map cm = (Map) rep.get("class_majors");
            int cIdx = 0;
            if (cm != null) {
                for (Iterator it = cm.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    if (cIdx++ > 0) {
                        sb.append(',');
                    }
                    appendJsonStr(sb, String.valueOf(e.getKey()));
                    sb.append(':').append(e.getValue());
                }
            }
            sb.append("},\"compatible\":").append(Boolean.TRUE.equals(rep.get("compatible")) ? "true" : "false");
            sb.append(",\"errors\":");
            appendJsonStringList(sb, (List) rep.get("errors"));
            sb.append('}');
        }
        sb.append("],\"candidates\":[");
        ClassLoader tccl = Thread.currentThread().getContextClassLoader();
        ClassLoader selfCl = DbManagerPlugin.class.getClassLoader();
        ClassLoader sysCl = ClassLoader.getSystemClassLoader();
        List candidateInfos = new ArrayList();
        Map loadedDriversMap = new HashMap();
        for (int i = 0; i < candidateNames.size(); i++) {
            String drv = (String) candidateNames.get(i);
            if (isIgnoredDriverClass(drv)) {
                continue;
            }
            int jarMaj = findDriverMajorInReports(jarReports, drv);
            boolean compat = jarMaj <= 0 || jarMaj <= jvmMajor;
            boolean loaded = false;
            String source = "none";
            ClassLoader matchedCl = null;
            if (compat) {
                if (libsLoader != null && canLoadClass(drv, libsLoader)) {
                    loaded = true;
                    source = "libs";
                    matchedCl = libsLoader;
                } else if (canLoadClass(drv, tccl)) {
                    loaded = true;
                    source = "tccl";
                    matchedCl = tccl;
                } else if (canLoadClass(drv, selfCl)) {
                    loaded = true;
                    source = "plugin";
                    matchedCl = selfCl;
                } else {
                    for (int li = 0; li < runtimeLoaders.size(); li++) {
                        ClassLoader rl = (ClassLoader) runtimeLoaders.get(li);
                        if (rl == null || rl == tccl || rl == selfCl || rl == sysCl) {
                            continue;
                        }
                        if (canLoadClass(drv, rl)) {
                            loaded = true;
                            source = "webapp";
                            matchedCl = rl;
                            break;
                        }
                    }
                    if (!loaded && canLoadClass(drv, sysCl)) {
                        loaded = true;
                        source = "system";
                        matchedCl = sysCl;
                    }
                }
            } else {
                source = "libs";
            }
            String jarPath = "";
            if (matchedCl != null) {
                jarPath = resolveClassJarPath(drv, matchedCl);
            }
            if (jarPath.length() == 0) {
                String fromSvc = (String) runtimeServiceJars.get(drv);
                if (fromSvc != null && fromSvc.length() > 0) {
                    jarPath = fromSvc;
                }
            }
            if (jarPath.length() == 0 && "libs".equals(source)) {
                jarPath = findDriverJarInReports(jarReports, drv);
            }
            if (loaded) {
                loadedDriversMap.put(drv, Boolean.TRUE);
            }
            candidateInfos.add(new Object[]{drv, Boolean.valueOf(loaded), source, Boolean.valueOf(compat), jarPath});
        }
        int emittedCands = 0;
        for (int i = 0; i < candidateInfos.size(); i++) {
            Object[] info = (Object[]) candidateInfos.get(i);
            String drv = (String) info[0];
            String canonical = canonicalDriverAlias(drv);
            if (canonical != null && !drv.equals(explicitDriver) && loadedDriversMap.containsKey(canonical)) {
                continue;
            }
            if (emittedCands++ > 0) {
                sb.append(',');
            }
            boolean loaded = Boolean.TRUE.equals(info[1]);
            String source = (String) info[2];
            boolean compat = Boolean.TRUE.equals(info[3]);
            String jarPath = (String) info[4];
            sb.append("{\"driver\":");
            appendJsonStr(sb, drv);
            sb.append(",\"loaded\":").append(loaded ? "true" : "false");
            sb.append(",\"source\":");
            appendJsonStr(sb, source);
            sb.append(",\"compatible\":").append(compat ? "true" : "false");
            if (jarPath.length() > 0) {
                sb.append(",\"jar_path\":");
                appendJsonStr(sb, jarPath);
            }
            sb.append('}');
        }
        sb.append("],\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
        emitSuccess(out, nativeTypes, "", sb.toString());
    }

    private void handleTest(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        Map c = argMap(args, "c");
        if (c == null) {
            emitError(out, nativeTypes, "invalid_argument", "connection spec (c) is required", null, null);
            return;
        }
        boolean reqRo = argBool(args, "ro", argBool(c, "read_only", false));
        Object[] opened = null;
        try {
            opened = openConnection(args, c, reqRo, out, nativeTypes);
            if (opened == null) {
                return;
            }
            Map server = (Map) opened[1];
            Map caps = (Map) opened[2];
            List warnings = (List) opened[3];
            boolean roActual = ((Boolean) opened[4]).booleanValue();
            boolean borrowed = Boolean.TRUE.equals(opened[7]);

            StringBuilder sb = new StringBuilder(512);
            sb.append("{\"kind\":\"ok\",\"server\":");
            appendStringMapJson(sb, server);
            sb.append(",\"session\":{\"mode\":\"stateful\",\"transaction\":\"none\",\"read_only\":")
                .append(roActual ? "true" : "false");
            if (borrowed) {
                sb.append(",\"borrowed_from_pool\":true");
            }
            sb.append('}');
            sb.append(",\"capabilities\":");
            appendCapabilitiesJson(sb, caps);
            if (warnings != null && !warnings.isEmpty()) {
                sb.append(",\"warnings\":");
                appendJsonStringList(sb, warnings);
            }
            sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
            emitSuccess(out, nativeTypes, "", sb.toString());
        } finally {
            if (opened != null && opened[0] instanceof Connection) {
                returnOpenedConnectionSafe(opened);
            }
        }
    }

    private void handleOpen(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        Map c = argMap(args, "c");
        if (c == null) {
            emitError(out, nativeTypes, "invalid_argument", "connection spec (c) is required", null, null);
            return;
        }
        boolean reqRo = argBool(args, "ro", argBool(c, "read_only", false));
        Object[] opened = openConnection(args, c, reqRo, out, nativeTypes);
        if (opened == null) {
            return;
        }
        Connection conn = (Connection) opened[0];
        Map server = (Map) opened[1];
        Map caps = (Map) opened[2];
        List warnings = (List) opened[3];
        boolean roActual = ((Boolean) opened[4]).booleanValue();
        String driverClass = (String) opened[5];
        ClassLoader usedLoader = (ClassLoader) opened[6];
        boolean borrowed = Boolean.TRUE.equals(opened[7]);
        Boolean origAc = (Boolean) opened[8];
        Boolean origRo = (Boolean) opened[9];
        Integer origIso = (Integer) opened[10];
        long idleMs = SESSION_IDLE_MS;
        if (borrowed) {
            long reqIdle = argLong(c, "borrow_idle_ms", BORROW_SESSION_IDLE_MS);
            if (reqIdle < 50L) reqIdle = 50L;
            if (reqIdle > BORROW_SESSION_IDLE_MS) reqIdle = BORROW_SESSION_IDLE_MS;
            idleMs = reqIdle;
        }
        String engine = argStr(c, "engine", "").trim().toLowerCase(Locale.ENGLISH);

        String sid;
        Object[] sess = new Object[SESS_SIZE];
        List expiredSessions;
        Object[] evictedSession = null;
        synchronized (STATE_LOCK) {
            expiredSessions = collectExpiredIdleSessionsLocked();
            if (SESSIONS.size() >= MAX_SESSIONS) {
                evictedSession = evictOneSessionLocked();
                if (evictedSession == null) {
                    returnOpenedConnectionSafe(opened);
                    emitError(out, nativeTypes, "exec_failed", "maximum active database sessions reached (" + MAX_SESSIONS + ")", null, null);
                    return;
                }
            }
            sessionSeq++;
            sid = "s" + sessionSeq + "_" + Long.toHexString(System.currentTimeMillis());
            sess[SESS_ID] = sid;
            sess[SESS_CONN] = conn;
            sess[SESS_SERVER] = server;
            sess[SESS_CAPS] = caps;
            sess[SESS_IN_TX] = Boolean.FALSE;
            sess[SESS_RO] = Boolean.valueOf(roActual);
            sess[SESS_LAST_USED] = new Long(System.currentTimeMillis());
            sess[SESS_ACTIVE_STMT] = null;
            sess[SESS_BUSY] = Boolean.FALSE;
            sess[SESS_CANCELLED] = Boolean.FALSE;
            sess[SESS_CURSORS] = new LinkedHashMap();
            sess[SESS_LOCK] = new Object();
            sess[SESS_ENGINE] = engine;
            sess[SESS_DRIVER] = driverClass;
            sess[SESS_LOADER] = usedLoader;
            sess[SESS_TX_FAILED] = Boolean.FALSE;
            sess[SESS_CLOSING] = Boolean.FALSE;
            sess[SESS_BORROWED] = Boolean.valueOf(borrowed);
            sess[SESS_ORIG_AC] = origAc;
            sess[SESS_ORIG_RO] = origRo;
            sess[SESS_ORIG_ISO] = origIso;
            sess[SESS_IDLE_MS] = new Long(idleMs);
            SESSIONS.put(sid, sess);
            if (borrowed) {
                ensureBorrowReaperLocked();
            }
        }
        closeSessionList(expiredSessions);
        if (evictedSession != null) {
            closeSessionResources(evictedSession);
        }

        StringBuilder sb = new StringBuilder(512);
        sb.append("{\"kind\":\"ok\",\"server\":");
        appendStringMapJson(sb, server);
        sb.append(",\"session\":");
        appendSessionJson(sb, sess);
        sb.append(",\"capabilities\":");
        appendCapabilitiesJson(sb, caps);
        if (warnings != null && !warnings.isEmpty()) {
            sb.append(",\"warnings\":");
            appendJsonStringList(sb, warnings);
        }
        sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
        emitSuccess(out, nativeTypes, sid, sb.toString());
    }

    private void handlePing(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String sid = argStr(args, "sid", "").trim();
        Object[] sess = lookupSession(sid);
        if (sess == null) {
            emitError(out, nativeTypes, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        int timeoutMs = clamp(argInt(args, "to", 5000), 1000, MAX_TIMEOUT_MS);
        int timeoutSec = (timeoutMs + 999) / 1000;
        if (!acquireSessionBusy(sess)) {
            emitError(out, nativeTypes, "transaction_state_error", "another statement is currently executing on this session", null, null);
            return;
        }
        try {
            Connection conn = (Connection) sess[SESS_CONN];
            boolean alive = checkConnectionAlive(conn, timeoutSec);
            if (!alive) {
                removeAndCloseSession(sid);
                emitError(out, nativeTypes, "connection_lost", "database connection is closed or unreachable", null, null);
                return;
            }
            touchSession(sess);
            StringBuilder sb = new StringBuilder(256);
            sb.append("{\"kind\":\"ok\",\"server\":");
            appendStringMapJson(sb, (Map) sess[SESS_SERVER]);
            sb.append(",\"session\":");
            appendSessionJson(sb, sess);
            sb.append(",\"capabilities\":");
            appendCapabilitiesJson(sb, (Map) sess[SESS_CAPS]);
            sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
            emitSuccess(out, nativeTypes, sid, sb.toString());
        } catch (Throwable t) {
            emitError(out, nativeTypes, mapThrowableCode(t, false), formatThrowable(t), extractSqlState(t), extractVendorCode(t));
        } finally {
            releaseSessionBusy(sess);
        }
    }

    private void handleCloseSession(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String sid = argStr(args, "sid", "").trim();
        if (sid.length() > 0) {
            removeAndCloseSession(sid);
        }
        StringBuilder sb = new StringBuilder(128);
        sb.append("{\"kind\":\"ok\",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
        emitSuccess(out, nativeTypes, "", sb.toString());
    }

    private void handleTx(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String sid = argStr(args, "sid", "").trim();
        String op = argStr(args, "op", "").trim().toLowerCase(Locale.ENGLISH);
        if (sid.length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "sid is required for tx action", null, null);
            return;
        }
        Object[] sess = lookupSession(sid);
        if (sess == null) {
            emitError(out, nativeTypes, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        if (!acquireSessionBusy(sess)) {
            emitError(out, nativeTypes, "transaction_state_error", "another statement is currently executing on this session", null, null);
            return;
        }
        try {
            Connection conn = (Connection) sess[SESS_CONN];
            boolean inTx = Boolean.TRUE.equals(sess[SESS_IN_TX]);
            if ("begin".equals(op)) {
                if (inTx) {
                    emitError(out, nativeTypes, "transaction_state_error", "transaction is already active", null, null);
                    return;
                }
                conn.setAutoCommit(false);
                sess[SESS_IN_TX] = Boolean.TRUE;
                sess[SESS_TX_FAILED] = Boolean.FALSE;
            } else if ("commit".equals(op)) {
                if (!inTx) {
                    emitError(out, nativeTypes, "transaction_state_error", "no active transaction to commit", null, null);
                    return;
                }
                closeAllSessionCursors(sess);
                if (Boolean.TRUE.equals(sess[SESS_TX_FAILED])) {
                    boolean cleaned = false;
                    try {
                        conn.rollback();
                        cleaned = true;
                    } catch (Throwable ignored) {}
                    sess[SESS_IN_TX] = Boolean.FALSE;
                    sess[SESS_TX_FAILED] = Boolean.FALSE;
                    if (cleaned) {
                        restoreAutoCommitAfterExplicitTx(conn, sess);
                        touchSession(sess);
                    } else {
                        removeAndCloseSession(sid);
                    }
                    emitError(out, nativeTypes, "transaction_state_error",
                        "transaction was aborted by an earlier error and was rolled back", "25P02", null);
                    return;
                }
                boolean committed = false;
                try {
                    conn.commit();
                    committed = true;
                } finally {
                    sess[SESS_IN_TX] = Boolean.FALSE;
                    sess[SESS_TX_FAILED] = Boolean.FALSE;
                    if (committed) {
                        restoreAutoCommitAfterExplicitTx(conn, sess);
                    } else {
                        boolean cleaned = false;
                        try {
                            conn.rollback();
                            cleaned = true;
                        } catch (Throwable ignored) {}
                        if (cleaned) {
                            restoreAutoCommitAfterExplicitTx(conn, sess);
                        } else {
                            removeAndCloseSession(sid);
                        }
                    }
                }
            } else if ("rollback".equals(op)) {
                if (!inTx) {
                    emitError(out, nativeTypes, "transaction_state_error", "no active transaction to rollback", null, null);
                    return;
                }
                closeAllSessionCursors(sess);
                boolean rbOk = false;
                try {
                    conn.rollback();
                    rbOk = true;
                } finally {
                    sess[SESS_IN_TX] = Boolean.FALSE;
                    sess[SESS_TX_FAILED] = Boolean.FALSE;
                    if (rbOk) {
                        restoreAutoCommitAfterExplicitTx(conn, sess);
                    } else {
                        removeAndCloseSession(sid);
                    }
                }
            } else {
                emitError(out, nativeTypes, "invalid_argument", "unsupported tx op: " + op, null, null);
                return;
            }
            touchSession(sess);
            StringBuilder sb = new StringBuilder(256);
            sb.append("{\"kind\":\"ok\",\"session\":");
            appendSessionJson(sb, sess);
            sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
            emitSuccess(out, nativeTypes, sid, sb.toString());
        } catch (Throwable t) {
            emitError(out, nativeTypes, mapThrowableCode(t, false), formatThrowable(t), extractSqlState(t), extractVendorCode(t));
        } finally {
            releaseSessionBusy(sess);
        }
    }

    private void handleCancel(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String sid = argStr(args, "sid", "").trim();
        if (sid.length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "sid is required for cancel action", null, null);
            return;
        }
        Object[] sess = lookupSession(sid);
        if (sess == null) {
            emitError(out, nativeTypes, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        Statement active;
        synchronized (sess[SESS_LOCK]) {
            active = (Statement) sess[SESS_ACTIVE_STMT];
            if (active != null) {
                sess[SESS_CANCELLED] = Boolean.TRUE;
            }
        }
        boolean cancelled = false;
        if (active != null) {
            try {
                active.cancel();
                cancelled = true;
            } catch (Throwable t) {
                String cname = t.getClass().getName();
                if (cname.indexOf("NotSupported") >= 0 || cname.indexOf("UnsupportedOperation") >= 0) {
                    emitError(out, nativeTypes, "capability_unsupported", formatThrowable(t), extractSqlState(t), extractVendorCode(t));
                    return;
                }
                emitError(out, nativeTypes, mapThrowableCode(t, false), formatThrowable(t), extractSqlState(t), extractVendorCode(t));
                return;
            }
        }
        StringBuilder sb = new StringBuilder(128);
        sb.append("{\"kind\":\"ok\",\"cancelled\":").append(cancelled ? "true" : "false").append(",\"session\":");
        appendSessionJson(sb, sess);
        sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
        emitSuccess(out, nativeTypes, sid, sb.toString());
    }

    private void handleQuery(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String sql = argStr(args, "q", "");
        if (sql.trim().length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "query SQL (q) is required", null, null);
            return;
        }
        List params = argList(args, "p");
        int maxRows = clamp(argInt(args, "mx", DEF_MAX_ROWS), 0, MAX_MAX_ROWS);
        int byteBudget = clamp(argInt(args, "bb", DEF_BYTE_BUDGET), MIN_BYTE_BUDGET, MAX_BYTE_BUDGET);
        int previewBytes = clamp(argInt(args, "pb", DEF_PREVIEW_BYTES), 64, MAX_PREVIEW_BYTES);
        int timeoutMs = clamp(argInt(args, "to", 0), 0, MAX_TIMEOUT_MS);

        String sid = argStr(args, "sid", "").trim();
        Object[] sess = null;
        Connection conn = null;
        Object[] ephemeralOpened = null;
        Map server = null;
        Map caps = null;

        if (sid.length() > 0) {
            sess = lookupSession(sid);
            if (sess == null) {
                emitError(out, nativeTypes, "session_not_found", "session not found: " + sid, null, null);
                return;
            }
            if (!acquireSessionBusy(sess)) {
                emitError(out, nativeTypes, "transaction_state_error", "another statement is currently executing on this session", null, null);
                return;
            }
            conn = (Connection) sess[SESS_CONN];
            server = (Map) sess[SESS_SERVER];
            caps = (Map) sess[SESS_CAPS];
        } else {
            Map c = argMap(args, "c");
            if (c == null) {
                emitError(out, nativeTypes, "invalid_argument", "sid or connection spec (c) is required", null, null);
                return;
            }
            boolean reqRo = argBool(args, "ro", argBool(c, "read_only", false));
            Object[] opened = openConnection(args, c, reqRo, out, nativeTypes);
            if (opened == null) {
                return;
            }
            conn = (Connection) opened[0];
            server = (Map) opened[1];
            caps = (Map) opened[2];
            ephemeralOpened = opened;
            if (timeoutMs <= 0) {
                timeoutMs = clamp(argInt(c, "query_timeout_ms", 0), 0, MAX_TIMEOUT_MS);
            }
        }

        Statement stmt = null;
        ResultSet rs = null;
        boolean keepCursor = false;
        try {
            if (params != null && !params.isEmpty()) {
                PreparedStatement ps = conn.prepareStatement(sql);
                stmt = ps;
                bindParams(ps, params);
            } else {
                stmt = conn.createStatement();
            }
            configureStatement(stmt, timeoutMs, maxRows, sess != null);
            if (sess != null) {
                setSessionActiveStmt(sess, stmt);
            }

            boolean isResultSet = (stmt instanceof PreparedStatement)
                ? ((PreparedStatement) stmt).execute()
                : stmt.execute(sql);
            List warnings = collectWarnings(stmt);

            if (isResultSet) {
                rs = stmt.getResultSet();
                List cols = readColumnMeta(rs.getMetaData());
                Object[] page = readResultSetPage(rs, cols, null, false, maxRows, byteBudget, previewBytes);
                List rows = (List) page[0];
                Object[] lookahead = (Object[]) page[1];
                boolean eof = ((Boolean) page[2]).booleanValue();
                boolean hasMore = ((Boolean) page[3]).booleanValue();
                boolean truncated = ((Boolean) page[4]).booleanValue();
                boolean budgetExhausted = ((Boolean) page[5]).booleanValue();

                String cursorId = "";
                if (hasMore && sess != null) {
                    cursorId = registerCursor(sess, stmt, rs, cols, lookahead, eof);
                    keepCursor = true;
                }

                String json = buildRowsJson("rows", server, sess, caps, cols, rows, hasMore, cursorId,
                    truncated, budgetExhausted, warnings, System.currentTimeMillis() - t0);
                if (sess != null) {
                    touchSession(sess);
                }
                emitSuccess(out, nativeTypes, sid, json);
            } else {
                long aff = stmt.getUpdateCount();
                if (aff < 0L) {
                    aff = 0L;
                }
                StringBuilder sb = new StringBuilder(256);
                sb.append("{\"kind\":\"update\",\"affected_rows\":").append(aff);
                if (sess != null) {
                    sb.append(",\"session\":");
                    appendSessionJson(sb, sess);
                }
                if (!warnings.isEmpty()) {
                    sb.append(",\"warnings\":");
                    appendJsonStringList(sb, warnings);
                }
                sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
                if (sess != null) {
                    touchSession(sess);
                }
                emitSuccess(out, nativeTypes, sid, sb.toString());
            }
        } catch (Throwable t) {
            markTxFailedIfAborted(sess, t, false);
            boolean wasCancelled = sess != null && isSessionCancelled(sess);
            String code = wasCancelled ? "cancelled" : mapThrowableCode(t, false);
            emitError(out, nativeTypes, code, formatThrowable(t), extractSqlState(t), extractVendorCode(t));
        } finally {
            if (sess != null) {
                clearSessionActiveStmt(sess);
                releaseSessionBusy(sess);
            }
            if (!keepCursor) {
                quietCloseRs(rs);
                quietCloseStmt(stmt);
            }
            if (ephemeralOpened != null) {
                returnOpenedConnectionSafe(ephemeralOpened);
            }
        }
    }

    private void handleExec(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        List batchStmts = argStringList(args, "st");
        String singleSql = argStr(args, "q", "");
        if (batchStmts.isEmpty() && singleSql.trim().length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "q or st is required for exec action", null, null);
            return;
        }
        List params = argList(args, "p");
        boolean atomic = argBool(args, "atomic", false);
        boolean hasMinAff = args.get("min_aff") != null;
        boolean hasMaxAff = args.get("max_aff") != null;
        long minAff = hasMinAff ? argLong(args, "min_aff", 0L) : 0L;
        long maxAff = hasMaxAff ? argLong(args, "max_aff", Long.MAX_VALUE) : Long.MAX_VALUE;
        int maxRows = clamp(argInt(args, "mx", DEF_MAX_ROWS), 0, MAX_MAX_ROWS);
        int byteBudget = clamp(argInt(args, "bb", DEF_BYTE_BUDGET), MIN_BYTE_BUDGET, MAX_BYTE_BUDGET);
        int previewBytes = clamp(argInt(args, "pb", DEF_PREVIEW_BYTES), 64, MAX_PREVIEW_BYTES);
        int timeoutMs = clamp(argInt(args, "to", 0), 0, MAX_TIMEOUT_MS);

        String sid = argStr(args, "sid", "").trim();
        Object[] sess = null;
        Connection conn = null;
        Object[] ephemeralOpened = null;
        Map server = null;
        Map caps = null;

        if (sid.length() > 0) {
            sess = lookupSession(sid);
            if (sess == null) {
                emitError(out, nativeTypes, "session_not_found", "session not found: " + sid, null, null);
                return;
            }
            if (!acquireSessionBusy(sess)) {
                emitError(out, nativeTypes, "transaction_state_error", "another statement is currently executing on this session", null, null);
                return;
            }
            conn = (Connection) sess[SESS_CONN];
            server = (Map) sess[SESS_SERVER];
            caps = (Map) sess[SESS_CAPS];
        } else {
            Map c = argMap(args, "c");
            if (c == null) {
                emitError(out, nativeTypes, "invalid_argument", "sid or connection spec (c) is required", null, null);
                return;
            }
            boolean reqRo = argBool(args, "ro", argBool(c, "read_only", false));
            Object[] opened = openConnection(args, c, reqRo, out, nativeTypes);
            if (opened == null) {
                return;
            }
            conn = (Connection) opened[0];
            server = (Map) opened[1];
            caps = (Map) opened[2];
            ephemeralOpened = opened;
            if (timeoutMs <= 0) {
                timeoutMs = clamp(argInt(c, "query_timeout_ms", 0), 0, MAX_TIMEOUT_MS);
            }
        }

        try {
            if (!batchStmts.isEmpty()) {
                List stBounds = argList(args, "st_bounds");
                executeBatch(conn, sess, sid, batchStmts, stBounds, atomic, maxRows, byteBudget, previewBytes, timeoutMs, t0, out, nativeTypes);
            } else {
                executeSingleExec(conn, sess, sid, server, caps, singleSql, params, hasMinAff, minAff, hasMaxAff, maxAff,
                    maxRows, byteBudget, previewBytes, timeoutMs, t0, out, nativeTypes);
            }
        } finally {
            if (sess != null) {
                clearSessionActiveStmt(sess);
                releaseSessionBusy(sess);
            }
            if (ephemeralOpened != null) {
                returnOpenedConnectionSafe(ephemeralOpened);
            }
        }
    }

    private void executeSingleExec(
        Connection conn, Object[] sess, String sid, Map server, Map caps,
        String sql, List params, boolean hasMinAff, long minAff, boolean hasMaxAff, long maxAff,
        int maxRows, int byteBudget, int previewBytes, int timeoutMs, long t0,
        Map out, boolean nativeTypes
    ) {
        boolean needGuard = hasMinAff || hasMaxAff;
        boolean inExplicitTx = sess != null && Boolean.TRUE.equals(sess[SESS_IN_TX]);
        boolean startedTempTx = false;
        Savepoint sp = null;
        Statement stmt = null;
        ResultSet rs = null;

        try {
            if (needGuard) {
                if (!inExplicitTx) {
                    if (!(sess != null && Boolean.TRUE.equals(sess[SESS_BORROWED]) && Boolean.TRUE.equals(sess[SESS_RO]))) {
                        conn.setAutoCommit(false);
                        startedTempTx = true;
                    }
                } else {
                    try {
                        sp = conn.setSavepoint();
                    } catch (Throwable spErr) {
                        emitError(out, nativeTypes, "capability_unsupported",
                            "cannot enforce affected-row guard inside active transaction: savepoint creation failed (" + formatThrowable(spErr) + ")",
                            extractSqlState(spErr), extractVendorCode(spErr));
                        return;
                    }
                    if (sp == null) {
                        emitError(out, nativeTypes, "capability_unsupported",
                            "cannot enforce affected-row guard inside active transaction: driver returned null savepoint",
                            null, null);
                        return;
                    }
                }
            }

            if (params != null && !params.isEmpty()) {
                PreparedStatement ps = conn.prepareStatement(sql);
                stmt = ps;
                bindParams(ps, params);
            } else {
                stmt = conn.createStatement();
            }
            configureStatement(stmt, timeoutMs, maxRows, false);
            if (sess != null) {
                setSessionActiveStmt(sess, stmt);
            }

            boolean isResultSet = (stmt instanceof PreparedStatement)
                ? ((PreparedStatement) stmt).execute()
                : stmt.execute(sql);
            List warnings = collectWarnings(stmt);

            if (isResultSet) {
                rs = stmt.getResultSet();
                List cols = readColumnMeta(rs.getMetaData());
                Object[] page = readResultSetPage(rs, cols, null, false, maxRows, byteBudget, previewBytes);
                List rows = (List) page[0];
                boolean hasMore = ((Boolean) page[3]).booleanValue();
                boolean truncated = ((Boolean) page[4]).booleanValue();
                boolean budgetExhausted = ((Boolean) page[5]).booleanValue();

                long affCheck = rows.size();
                if (needGuard && ((hasMinAff && affCheck < minAff) || (hasMaxAff && affCheck > maxAff))) {
                    boolean rbOk = rollbackGuard(conn, sess, sid, startedTempTx, sp);
                    startedTempTx = false;
                    sp = null;
                    String msg = "affected rows " + affCheck + " outside expected bounds [" + (hasMinAff ? String.valueOf(minAff) : "*") + ", " + (hasMaxAff ? String.valueOf(maxAff) : "*") + "]";
                    if (!rbOk) {
                        msg = msg + "; rollback failed and connection was closed";
                    }
                    emitError(out, nativeTypes, "constraint_violation", msg, null, null);
                    return;
                }
                commitGuard(conn, startedTempTx, sp);
                startedTempTx = false;
                sp = null;

                String json = buildRowsJson("rows", server, sess, caps, cols, rows, hasMore, "",
                    truncated, budgetExhausted, warnings, System.currentTimeMillis() - t0);
                if (sess != null) {
                    touchSession(sess);
                }
                emitSuccess(out, nativeTypes, sid, json);
            } else {
                long aff = stmt.getUpdateCount();
                if (aff < 0L) {
                    aff = 0L;
                }
                if (needGuard && ((hasMinAff && aff < minAff) || (hasMaxAff && aff > maxAff))) {
                    boolean rbOk = rollbackGuard(conn, sess, sid, startedTempTx, sp);
                    startedTempTx = false;
                    sp = null;
                    String msg = "affected rows " + aff + " outside expected bounds [" + (hasMinAff ? String.valueOf(minAff) : "*") + ", " + (hasMaxAff ? String.valueOf(maxAff) : "*") + "]";
                    if (!rbOk) {
                        msg = msg + "; rollback failed and connection was closed";
                    }
                    emitError(out, nativeTypes, "constraint_violation", msg, null, null);
                    return;
                }
                commitGuard(conn, startedTempTx, sp);
                startedTempTx = false;
                sp = null;

                StringBuilder sb = new StringBuilder(256);
                sb.append("{\"kind\":\"update\",\"affected_rows\":").append(aff);
                if (sess != null) {
                    sb.append(",\"session\":");
                    appendSessionJson(sb, sess);
                }
                if (!warnings.isEmpty()) {
                    sb.append(",\"warnings\":");
                    appendJsonStringList(sb, warnings);
                }
                sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
                if (sess != null) {
                    touchSession(sess);
                }
                emitSuccess(out, nativeTypes, sid, sb.toString());
            }
        } catch (Throwable t) {
            boolean recovered = false;
            if (startedTempTx || sp != null) {
                boolean rbOk = rollbackGuard(conn, sess, sid, startedTempTx, sp);
                if (sp != null && rbOk) {
                    recovered = true;
                }
            }
            markTxFailedIfAborted(sess, t, recovered);
            boolean wasCancelled = sess != null && isSessionCancelled(sess);
            String code = wasCancelled ? "cancelled" : mapThrowableCode(t, false);
            emitError(out, nativeTypes, code, formatThrowable(t), extractSqlState(t), extractVendorCode(t));
        } finally {
            quietCloseRs(rs);
            quietCloseStmt(stmt);
        }
    }

    private void executeBatch(
        Connection conn, Object[] sess, String sid, List stmts, List stBounds, boolean atomic,
        int maxRows, int byteBudget, int previewBytes, int timeoutMs, long t0,
        Map out, boolean nativeTypes
    ) {
        boolean inExplicitTx = sess != null && Boolean.TRUE.equals(sess[SESS_IN_TX]);
        boolean hasAnyBounds = false;
        if (stBounds != null) {
            for (int bi = 0; bi < stBounds.size(); bi++) {
                Object bObj = stBounds.get(bi);
                if (bObj instanceof Map) {
                    Map bm = (Map) bObj;
                    if (bm.get("min_aff") != null || bm.get("max_aff") != null) {
                        hasAnyBounds = true;
                        break;
                    }
                }
            }
        }
        boolean needAtomic = atomic || hasAnyBounds;
        boolean startedTempTx = false;
        Savepoint batchSp = null;
        StringBuilder resultsJson = new StringBuilder(512);
        resultsJson.append('[');
        long totalAffected = 0L;
        int usedBytes = 128;
        int emittedResults = 0;
        boolean batchTruncated = false;
        boolean batchBudgetExhausted = false;

        try {
            if (needAtomic) {
                if (!inExplicitTx) {
                    if (!(sess != null && Boolean.TRUE.equals(sess[SESS_BORROWED]) && Boolean.TRUE.equals(sess[SESS_RO]))) {
                        conn.setAutoCommit(false);
                        startedTempTx = true;
                    }
                } else {
                    try {
                        batchSp = conn.setSavepoint();
                    } catch (Throwable spErr) {
                        emitError(out, nativeTypes, "capability_unsupported",
                            "cannot execute atomic batch inside active transaction: savepoint creation failed (" + formatThrowable(spErr) + ")",
                            extractSqlState(spErr), extractVendorCode(spErr));
                        return;
                    }
                    if (batchSp == null) {
                        emitError(out, nativeTypes, "capability_unsupported",
                            "cannot execute atomic batch inside active transaction: driver returned null savepoint",
                            null, null);
                        return;
                    }
                }
            }
            for (int i = 0; i < stmts.size(); i++) {
                String sql = (String) stmts.get(i);
                Map boundMap = (stBounds != null && i < stBounds.size() && stBounds.get(i) instanceof Map) ? (Map) stBounds.get(i) : null;
                boolean stHasMin = boundMap != null && boundMap.get("min_aff") != null;
                boolean stHasMax = boundMap != null && boundMap.get("max_aff") != null;
                long stMin = stHasMin ? argLong(boundMap, "min_aff", 0L) : 0L;
                long stMax = stHasMax ? argLong(boundMap, "max_aff", Long.MAX_VALUE) : Long.MAX_VALUE;
                long stStart = System.currentTimeMillis();
                Statement stmt = null;
                ResultSet rs = null;
                try {
                    stmt = conn.createStatement();
                    configureStatement(stmt, timeoutMs, maxRows, false);
                    if (sess != null) {
                        setSessionActiveStmt(sess, stmt);
                    }
                    boolean isRs = stmt.execute(sql);
                    List warnings = collectWarnings(stmt);
                    StringBuilder item = new StringBuilder(128);
                    if (isRs) {
                        rs = stmt.getResultSet();
                        List cols = readColumnMeta(rs.getMetaData());
                        if (batchBudgetExhausted) {
                            long affCheck = 0L;
                            if (stHasMin || stHasMax) {
                                while (rs.next()) {
                                    affCheck++;
                                    if (!stHasMax && affCheck >= stMin) {
                                        break;
                                    }
                                    if (stHasMax && affCheck > stMax) {
                                        break;
                                    }
                                }
                                if ((stHasMin && affCheck < stMin) || (stHasMax && affCheck > stMax)) {
                                    rollbackGuard(conn, sess, sid, startedTempTx, batchSp);
                                    startedTempTx = false;
                                    batchSp = null;
                                    emitErrorWithIndex(out, nativeTypes, "constraint_violation",
                                        "statement #" + i + " affected rows " + affCheck + " outside expected bounds [" + (stHasMin ? String.valueOf(stMin) : "*") + ", " + (stHasMax ? String.valueOf(stMax) : "*") + "]",
                                        null, null, i);
                                    return;
                                }
                            }
                            continue;
                        }
                        int remBudget = byteBudget - usedBytes - TAIL_RESERVE_BYTES;
                        if (remBudget < MIN_BYTE_BUDGET) {
                            batchTruncated = true;
                            batchBudgetExhausted = true;
                            if (stHasMin || stHasMax) {
                                long affCheck = 0L;
                                while (rs.next()) {
                                    affCheck++;
                                    if (!stHasMax && affCheck >= stMin) {
                                        break;
                                    }
                                    if (stHasMax && affCheck > stMax) {
                                        break;
                                    }
                                }
                                if ((stHasMin && affCheck < stMin) || (stHasMax && affCheck > stMax)) {
                                    rollbackGuard(conn, sess, sid, startedTempTx, batchSp);
                                    startedTempTx = false;
                                    batchSp = null;
                                    emitErrorWithIndex(out, nativeTypes, "constraint_violation",
                                        "statement #" + i + " affected rows " + affCheck + " outside expected bounds [" + (stHasMin ? String.valueOf(stMin) : "*") + ", " + (stHasMax ? String.valueOf(stMax) : "*") + "]",
                                        null, null, i);
                                    return;
                                }
                            }
                            continue;
                        }
                        Object[] page = readResultSetPage(rs, cols, null, false, maxRows, remBudget, previewBytes);
                        List rows = (List) page[0];
                        boolean hasMore = ((Boolean) page[3]).booleanValue();
                        boolean truncated = ((Boolean) page[4]).booleanValue();
                        boolean budgetExhausted = ((Boolean) page[5]).booleanValue();
                        if (truncated) {
                            batchTruncated = true;
                        }
                        if (budgetExhausted) {
                            batchBudgetExhausted = true;
                        }
                        long affCheck = rows.size();
                        if ((stHasMin && affCheck < stMin) || (stHasMax && affCheck > stMax)) {
                            rollbackGuard(conn, sess, sid, startedTempTx, batchSp);
                            startedTempTx = false;
                            batchSp = null;
                            emitErrorWithIndex(out, nativeTypes, "constraint_violation",
                                "statement #" + i + " affected rows " + affCheck + " outside expected bounds [" + (stHasMin ? String.valueOf(stMin) : "*") + ", " + (stHasMax ? String.valueOf(stMax) : "*") + "]",
                                null, null, i);
                            return;
                        }
                        item.append("{\"index\":").append(i).append(",\"ok\":true,\"kind\":\"rows\",\"columns\":");
                        appendColumnsJson(item, cols);
                        item.append(",\"rows\":");
                        appendRowsArrayJson(item, rows);
                        item.append(",\"row_count\":").append(rows.size());
                        item.append(",\"has_more\":").append(hasMore ? "true" : "false");
                        item.append(",\"truncated\":").append(truncated ? "true" : "false");
                        item.append(",\"budget_exhausted\":").append(budgetExhausted ? "true" : "false");
                        if (!warnings.isEmpty()) {
                            item.append(",\"warnings\":");
                            appendJsonStringList(item, warnings);
                        }
                        item.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - stStart).append('}');
                    } else {
                        long aff = stmt.getUpdateCount();
                        if (aff < 0L) {
                            aff = 0L;
                        }
                        if ((stHasMin && aff < stMin) || (stHasMax && aff > stMax)) {
                            rollbackGuard(conn, sess, sid, startedTempTx, batchSp);
                            startedTempTx = false;
                            batchSp = null;
                            emitErrorWithIndex(out, nativeTypes, "constraint_violation",
                                "statement #" + i + " affected rows " + aff + " outside expected bounds [" + (stHasMin ? String.valueOf(stMin) : "*") + ", " + (stHasMax ? String.valueOf(stMax) : "*") + "]",
                                null, null, i);
                            return;
                        }
                        totalAffected += aff;
                        if (batchBudgetExhausted) {
                            continue;
                        }
                        item.append("{\"index\":").append(i).append(",\"ok\":true,\"kind\":\"update\",\"affected_rows\":")
                            .append(aff);
                        if (!warnings.isEmpty()) {
                            item.append(",\"warnings\":");
                            appendJsonStringList(item, warnings);
                        }
                        item.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - stStart).append('}');
                    }
                    String itemStr = item.toString();
                    int itemBytes = utf8ByteLength(itemStr) + (emittedResults > 0 ? 1 : 0);
                    if (usedBytes + itemBytes + TAIL_RESERVE_BYTES > byteBudget) {
                        batchTruncated = true;
                        batchBudgetExhausted = true;
                    } else {
                        if (emittedResults > 0) {
                            resultsJson.append(',');
                        }
                        resultsJson.append(itemStr);
                        usedBytes += itemBytes;
                        emittedResults++;
                    }
                } catch (Throwable stErr) {
                    if (needAtomic) {
                        boolean rbOk = rollbackGuard(conn, sess, sid, startedTempTx, batchSp);
                        boolean recovered = (batchSp != null) && rbOk;
                        startedTempTx = false;
                        batchSp = null;
                        markTxFailedIfAborted(sess, stErr, recovered);
                        boolean wasCancelled = sess != null && isSessionCancelled(sess);
                        String code = wasCancelled ? "cancelled" : mapThrowableCode(stErr, false);
                        emitErrorWithIndex(out, nativeTypes, code, "statement #" + i + ": " + formatThrowable(stErr),
                            extractSqlState(stErr), extractVendorCode(stErr), i);
                        return;
                    }
                    markTxFailedIfAborted(sess, stErr, false);
                    if (!batchBudgetExhausted) {
                        StringBuilder errItem = new StringBuilder(128);
                        errItem.append("{\"index\":").append(i).append(",\"ok\":false,\"kind\":\"error\",\"error_code\":");
                        appendJsonStr(errItem, mapThrowableCode(stErr, false));
                        errItem.append(",\"error_message\":");
                        appendJsonStr(errItem, formatThrowable(stErr));
                        String ss = extractSqlState(stErr);
                        if (ss != null && ss.length() > 0) {
                            errItem.append(",\"sql_state\":");
                            appendJsonStr(errItem, ss);
                        }
                        String vc = extractVendorCode(stErr);
                        if (vc != null && vc.length() > 0) {
                            errItem.append(",\"vendor_code\":");
                            appendJsonStr(errItem, vc);
                        }
                        errItem.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - stStart).append('}');
                        String errStr = errItem.toString();
                        int errBytes = utf8ByteLength(errStr) + (emittedResults > 0 ? 1 : 0);
                        if (usedBytes + errBytes + TAIL_RESERVE_BYTES > byteBudget) {
                            batchTruncated = true;
                            batchBudgetExhausted = true;
                        } else {
                            if (emittedResults > 0) {
                                resultsJson.append(',');
                            }
                            resultsJson.append(errStr);
                            usedBytes += errBytes;
                            emittedResults++;
                        }
                    }
                } finally {
                    quietCloseRs(rs);
                    quietCloseStmt(stmt);
                }
            }
            commitGuard(conn, startedTempTx, batchSp);
            startedTempTx = false;
            batchSp = null;
            resultsJson.append(']');

            StringBuilder sb = new StringBuilder(resultsJson.length() + 256);
            sb.append("{\"kind\":\"batch\",\"affected_rows\":").append(totalAffected);
            sb.append(",\"results\":").append(resultsJson.toString());
            if (batchTruncated) {
                sb.append(",\"truncated\":true");
            }
            if (batchBudgetExhausted) {
                sb.append(",\"budget_exhausted\":true");
            }
            if (sess != null) {
                sb.append(",\"session\":");
                appendSessionJson(sb, sess);
                touchSession(sess);
            }
            sb.append(",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
            emitSuccess(out, nativeTypes, sid, sb.toString());
        } catch (Throwable t) {
            boolean recovered = false;
            if (startedTempTx || batchSp != null) {
                boolean rbOk = rollbackGuard(conn, sess, sid, startedTempTx, batchSp);
                if (batchSp != null && rbOk) {
                    recovered = true;
                }
            }
            markTxFailedIfAborted(sess, t, recovered);
            emitError(out, nativeTypes, mapThrowableCode(t, false), formatThrowable(t), extractSqlState(t), extractVendorCode(t));
        }
    }

    private void handleFetch(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String sid = argStr(args, "sid", "").trim();
        String qid = argStr(args, "qid", "").trim();
        if (sid.length() == 0 || qid.length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "sid and qid are required for fetch", null, null);
            return;
        }
        Object[] sess = lookupSession(sid);
        if (sess == null) {
            emitError(out, nativeTypes, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        int maxRows = clamp(argInt(args, "mx", DEF_MAX_ROWS), 1, MAX_MAX_ROWS);
        int byteBudget = clamp(argInt(args, "bb", DEF_BYTE_BUDGET), MIN_BYTE_BUDGET, MAX_BYTE_BUDGET);
        int previewBytes = clamp(argInt(args, "pb", DEF_PREVIEW_BYTES), 64, MAX_PREVIEW_BYTES);

        if (!acquireSessionBusy(sess)) {
            emitError(out, nativeTypes, "transaction_state_error", "another statement is currently executing on this session", null, null);
            return;
        }
        Object[] cur = null;
        try {
            synchronized (sess[SESS_LOCK]) {
                Map cursors = (Map) sess[SESS_CURSORS];
                cur = (Object[]) cursors.get(qid);
                if (cur == null) {
                    emitError(out, nativeTypes, "cursor_not_found", "cursor not found: " + qid, null, null);
                    return;
                }
                long lastUsed = ((Long) cur[CUR_LAST_USED]).longValue();
                if (System.currentTimeMillis() - lastUsed > CURSOR_IDLE_MS) {
                    cursors.remove(qid);
                    closeCursorResources(cur);
                    emitError(out, nativeTypes, "cursor_expired", "cursor expired: " + qid, null, null);
                    return;
                }
            }

            Statement curStmt = (Statement) cur[CUR_STMT];
            if (curStmt != null) {
                setSessionActiveStmt(sess, curStmt);
            }
            ResultSet rs = (ResultSet) cur[CUR_RS];
            List cols = (List) cur[CUR_COLS];
            Object[] lookahead = (Object[]) cur[CUR_LOOKAHEAD];
            boolean eof = Boolean.TRUE.equals(cur[CUR_EOF]);

            Object[] page = readResultSetPage(rs, cols, lookahead, eof, maxRows, byteBudget, previewBytes);
            List rows = (List) page[0];
            Object[] nextLookahead = (Object[]) page[1];
            boolean nextEof = ((Boolean) page[2]).booleanValue();
            boolean hasMore = ((Boolean) page[3]).booleanValue();
            boolean truncated = ((Boolean) page[4]).booleanValue();
            boolean budgetExhausted = ((Boolean) page[5]).booleanValue();

            String outCursorId = "";
            if (hasMore) {
                cur[CUR_LOOKAHEAD] = nextLookahead;
                cur[CUR_EOF] = Boolean.valueOf(nextEof);
                cur[CUR_LAST_USED] = new Long(System.currentTimeMillis());
                outCursorId = qid;
            } else {
                removeAndCloseCursor(sess, qid);
            }
            touchSession(sess);
            String json = buildRowsJson("rows", (Map) sess[SESS_SERVER], sess, (Map) sess[SESS_CAPS],
                cols, rows, hasMore, outCursorId, truncated, budgetExhausted, null, System.currentTimeMillis() - t0);
            emitSuccess(out, nativeTypes, sid, json);
        } catch (Throwable t) {
            removeAndCloseCursor(sess, qid);
            boolean wasCancelled = isSessionCancelled(sess);
            String code = wasCancelled ? "cancelled" : mapThrowableCode(t, false);
            emitError(out, nativeTypes, code, formatThrowable(t), extractSqlState(t), extractVendorCode(t));
        } finally {
            clearSessionActiveStmt(sess);
            releaseSessionBusy(sess);
        }
    }

    private void handleCloseCursor(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String sid = argStr(args, "sid", "").trim();
        String qid = argStr(args, "qid", "").trim();
        if (sid.length() == 0 || qid.length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "sid and qid are required for close_cursor", null, null);
            return;
        }
        Object[] sess = lookupSession(sid);
        if (sess == null) {
            emitError(out, nativeTypes, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        removeAndCloseCursor(sess, qid);
        touchSession(sess);
        StringBuilder sb = new StringBuilder(128);
        sb.append("{\"kind\":\"ok\",\"elapsed_ms\":").append(System.currentTimeMillis() - t0).append('}');
        emitSuccess(out, nativeTypes, sid, sb.toString());
    }

    private void handleMetaFallback(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        Map cat = argMap(args, "cat");
        String op = argStr(args, "op", "").trim().toLowerCase(Locale.ENGLISH);
        if (op.length() == 0 && cat != null) {
            op = argStr(cat, "action", "").trim().toLowerCase(Locale.ENGLISH);
        }
        if (op.length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "op is required for meta_fallback", null, null);
            return;
        }
        String catalog = cat != null ? nullableArgStr(cat, "catalog") : null;
        String schema = cat != null ? nullableArgStr(cat, "schema") : null;
        String table = cat != null ? nullableArgStr(cat, "table") : null;
        String[] types = null;
        if (cat != null && cat.get("types") != null) {
            List tlist = argStringList(cat, "types");
            if (!tlist.isEmpty()) {
                types = new String[tlist.size()];
                for (int i = 0; i < tlist.size(); i++) {
                    types[i] = (String) tlist.get(i);
                }
            }
        }
        int maxRows = clamp(argInt(args, "mx", DEF_MAX_ROWS), 1, MAX_MAX_ROWS);
        int byteBudget = clamp(argInt(args, "bb", DEF_BYTE_BUDGET), MIN_BYTE_BUDGET, MAX_BYTE_BUDGET);
        int previewBytes = clamp(argInt(args, "pb", DEF_PREVIEW_BYTES), 64, MAX_PREVIEW_BYTES);

        String sid = argStr(args, "sid", "").trim();
        Object[] sess = null;
        Connection conn = null;
        Object[] ephemeralOpened = null;
        Map server = null;
        Map caps = null;

        if (sid.length() > 0) {
            sess = lookupSession(sid);
            if (sess == null) {
                emitError(out, nativeTypes, "session_not_found", "session not found: " + sid, null, null);
                return;
            }
            if (!acquireSessionBusy(sess)) {
                emitError(out, nativeTypes, "transaction_state_error", "another statement is currently executing on this session", null, null);
                return;
            }
            conn = (Connection) sess[SESS_CONN];
            server = (Map) sess[SESS_SERVER];
            caps = (Map) sess[SESS_CAPS];
        } else {
            Map c = argMap(args, "c");
            if (c == null) {
                emitError(out, nativeTypes, "invalid_argument", "sid or connection spec (c) is required", null, null);
                return;
            }
            Object[] opened = openConnection(args, c, true, out, nativeTypes);
            if (opened == null) {
                return;
            }
            conn = (Connection) opened[0];
            server = (Map) opened[1];
            caps = (Map) opened[2];
            ephemeralOpened = opened;
        }

        ResultSet rs = null;
        try {
            DatabaseMetaData md = conn.getMetaData();
            if ("columns".equals(op)) {
                Object[] built = buildRichMetaColumns(md, catalog, schema, table, maxRows, byteBudget);
                List cols = (List) built[0];
                List rows = (List) built[1];
                boolean hasMore = ((Boolean) built[2]).booleanValue();
                boolean truncated = ((Boolean) built[3]).booleanValue();
                boolean budgetExhausted = ((Boolean) built[4]).booleanValue();
                String json = buildRowsJson("meta", server, sess, caps, cols, rows, hasMore, "",
                    truncated, budgetExhausted, null, System.currentTimeMillis() - t0);
                if (sess != null) {
                    touchSession(sess);
                }
                emitSuccess(out, nativeTypes, sid, json);
                return;
            }
            if ("constraints".equals(op)) {
                if (table == null) {
                    emitError(out, nativeTypes, "invalid_argument", "cat.table is required for constraints meta_fallback", null, null);
                    return;
                }
                Object[] built = buildRichMetaConstraints(md, catalog, schema, table, maxRows, byteBudget);
                List cols = (List) built[0];
                List rows = (List) built[1];
                boolean hasMore = ((Boolean) built[2]).booleanValue();
                boolean truncated = ((Boolean) built[3]).booleanValue();
                boolean budgetExhausted = ((Boolean) built[4]).booleanValue();
                String json = buildRowsJson("meta", server, sess, caps, cols, rows, hasMore, "",
                    truncated, budgetExhausted, null, System.currentTimeMillis() - t0);
                if (sess != null) {
                    touchSession(sess);
                }
                emitSuccess(out, nativeTypes, sid, json);
                return;
            }
            boolean filterSchemasClientSide = false;
            if ("databases".equals(op)) {
                rs = md.getCatalogs();
            } else if ("schemas".equals(op)) {
                Object[] schRes = invokeGetSchemas(md, catalog, schema);
                rs = (ResultSet) schRes[0];
                filterSchemasClientSide = Boolean.TRUE.equals(schRes[1]) && (catalog != null || schema != null);
            } else if ("tables".equals(op)) {
                rs = md.getTables(catalog, schema, table != null ? table : "%", types);
            } else if ("indexes".equals(op)) {
                if (table == null) {
                    emitError(out, nativeTypes, "invalid_argument", "cat.table is required for indexes meta_fallback", null, null);
                    return;
                }
                rs = md.getIndexInfo(catalog, schema, table, false, true);
            } else if ("foreign_keys".equals(op)) {
                if (table == null) {
                    emitError(out, nativeTypes, "invalid_argument", "cat.table is required for foreign_keys meta_fallback", null, null);
                    return;
                }
                rs = md.getImportedKeys(catalog, schema, table);
            } else {
                emitError(out, nativeTypes, "invalid_argument", "unsupported meta_fallback op: " + op, null, null);
                return;
            }

            List cols = readColumnMeta(rs.getMetaData());
            Object[] page;
            if (filterSchemasClientSide) {
                page = readFilteredSchemasPage(rs, cols, catalog, schema, maxRows, byteBudget, previewBytes);
            } else {
                page = readResultSetPage(rs, cols, null, false, maxRows, byteBudget, previewBytes);
            }
            List rows = (List) page[0];
            boolean hasMore = ((Boolean) page[3]).booleanValue();
            boolean truncated = ((Boolean) page[4]).booleanValue();
            boolean budgetExhausted = ((Boolean) page[5]).booleanValue();

            String json = buildRowsJson("meta", server, sess, caps, cols, rows, hasMore, "",
                truncated, budgetExhausted, null, System.currentTimeMillis() - t0);
            if (sess != null) {
                touchSession(sess);
            }
            emitSuccess(out, nativeTypes, sid, json);
        } catch (Throwable t) {
            emitError(out, nativeTypes, mapThrowableCode(t, false), formatThrowable(t), extractSqlState(t), extractVendorCode(t));
        } finally {
            quietCloseRs(rs);
            if (sess != null) {
                releaseSessionBusy(sess);
            }
            if (ephemeralOpened != null) {
                returnOpenedConnectionSafe(ephemeralOpened);
            }
        }
    }

    private Object[] openConnection(Map args, Map c, boolean reqRo, Map out, boolean nativeTypes) {
        if (argBool(c, "borrow_from_pool", false)) {
            return openBorrowedPoolConnection(args, c, reqRo, out, nativeTypes);
        }
        String url = argStr(c, "url", "").trim();
        if (url.length() == 0) {
            url = argStr(c, "dsn", "").trim();
        }
        if (url.length() == 0) {
            url = argStr(c, "connstr", "").trim();
        }
        if (url.length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "connection url is required", null, null);
            return null;
        }

        String engine = argStr(c, "engine", "").trim().toLowerCase(Locale.ENGLISH);
        String explicitDriver = argStr(c, "driver", "").trim();
        if (explicitDriver.length() == 0) {
            explicitDriver = argStr(c, "backend", "").trim();
        }
        boolean driverExplicit = argBool(c, "driver_explicit", true);
        List rawLibs = argStringList(c, "libs");
        List jarFiles = collectJarFiles(rawLibs);
        int jvmMajor = getJvmClassMajor();
        List missingShas = new ArrayList();
        List memJarRecs = resolveMemJarRecords(c, null, jvmMajor, missingShas);
        if (!missingShas.isEmpty()) {
            emitError(out, nativeTypes, "mem_jar_cache_miss", "memory jar not cached on target: " + missingShas.get(0), null, null);
            return null;
        }
        Map memLabels = extractMemJarLabels(c, null);

        Properties props = new Properties();
        Map rawProps = argMap(c, "props");
        if (rawProps != null) {
            for (Iterator it = rawProps.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                if (e.getKey() != null && e.getValue() != null) {
                    props.setProperty(String.valueOf(e.getKey()), valToStr(e.getValue()));
                }
            }
        }
        String user = argStr(c, "user", "");
        String pass = argStr(c, "pass", "");
        if (user.length() > 0 && !props.containsKey("user")) {
            props.setProperty("user", user);
        }
        if (pass.length() > 0 && !props.containsKey("password")) {
            props.setProperty("password", pass);
        }
        if (reqRo && "sqlite".equals(engine) && !props.containsKey("open_mode")) {
            props.setProperty("open_mode", "1");
        }

        int connectTimeoutMs = clamp(argInt(c, "connect_timeout_ms", 10000), 500, MAX_TIMEOUT_MS);
        int loginTimeoutSec = (connectTimeoutMs + 999) / 1000;
        applyConnectTimeoutProperties(props, engine, url, connectTimeoutMs, loginTimeoutSec);
        url = normalizeMySQLCharsetConfig(props, engine, url);

        ClassLoader libsLoader = null;
        List serviceDrivers = new ArrayList();
        List checkClasses = new ArrayList();
        if (explicitDriver.length() > 0) {
            checkClasses.add(explicitDriver);
        }
        String[] precheckCands = engineDriverCandidates(engine);
        for (int i = 0; i < precheckCands.length; i++) {
            addUnique(checkClasses, precheckCands[i]);
        }
        if (!jarFiles.isEmpty() || !memJarRecs.isEmpty()) {
            for (int i = 0; i < jarFiles.size(); i++) {
                File jf = (File) jarFiles.get(i);
                Map rep = inspectJar(jf, checkClasses, jvmMajor);
                List svcs = (List) rep.get("services");
                Map majors = (Map) rep.get("class_majors");
                if (majors != null) {
                    for (int k = 0; k < checkClasses.size(); k++) {
                        String ck = (String) checkClasses.get(k);
                        if (majors.containsKey(ck)) {
                            int drvMajor = ((Integer) majors.get(ck)).intValue();
                            if (drvMajor > jvmMajor) {
                                emitError(out, nativeTypes, "driver_jvm_incompatible",
                                    "driver " + ck + " requires classfile major " + drvMajor
                                        + " (JDK " + majorToJdk(drvMajor) + "), target JVM supports up to "
                                        + jvmMajor + " (" + System.getProperty("java.version", "") + "); jar=" + jf.getAbsolutePath(),
                                    null, null);
                                return null;
                            }
                        }
                    }
                }
                if (svcs != null) {
                    for (int j = 0; j < svcs.size(); j++) {
                        String svc = (String) svcs.get(j);
                        if (majors != null && majors.containsKey(svc)) {
                            int svcMajor = ((Integer) majors.get(svc)).intValue();
                            if (svcMajor > jvmMajor) {
                                emitError(out, nativeTypes, "driver_jvm_incompatible",
                                    "driver " + svc + " requires classfile major " + svcMajor
                                        + " (JDK " + majorToJdk(svcMajor) + "), target JVM supports up to "
                                        + jvmMajor + " (" + System.getProperty("java.version", "") + "); jar=" + jf.getAbsolutePath(),
                                    null, null);
                                return null;
                            }
                        }
                        addUnique(serviceDrivers, svc);
                    }
                }
            }
            for (int i = 0; i < memJarRecs.size(); i++) {
                Object[] rec = (Object[]) memJarRecs.get(i);
                String sha = (String) rec[MEM_SHA];
                String labelOverride = memLabels != null ? (String) memLabels.get(sha) : null;
                Map rep = inspectMemJarRecord(rec, checkClasses, jvmMajor, labelOverride);
                String repPath = String.valueOf(rep.get("path"));
                List errs = (List) rep.get("errors");
                if (errs != null && !errs.isEmpty() && ((Map) rec[MEM_CLASSES]).isEmpty()) {
                    emitError(out, nativeTypes, "driver_load_failed",
                        "failed to parse memory jar " + repPath + ": " + errs.get(0), null, null);
                    return null;
                }
                List svcs = (List) rep.get("services");
                Map majors = (Map) rep.get("class_majors");
                if (majors != null) {
                    for (int k = 0; k < checkClasses.size(); k++) {
                        String ck = (String) checkClasses.get(k);
                        if (majors.containsKey(ck)) {
                            int drvMajor = ((Integer) majors.get(ck)).intValue();
                            if (drvMajor > jvmMajor) {
                                emitError(out, nativeTypes, "driver_jvm_incompatible",
                                    "driver " + ck + " requires classfile major " + drvMajor
                                        + " (JDK " + majorToJdk(drvMajor) + "), target JVM supports up to "
                                        + jvmMajor + " (" + System.getProperty("java.version", "") + "); jar=" + repPath,
                                    null, null);
                                return null;
                            }
                        }
                    }
                }
                if (svcs != null) {
                    for (int j = 0; j < svcs.size(); j++) {
                        String svc = (String) svcs.get(j);
                        if (majors != null && majors.containsKey(svc)) {
                            int svcMajor = ((Integer) majors.get(svc)).intValue();
                            if (svcMajor > jvmMajor) {
                                emitError(out, nativeTypes, "driver_jvm_incompatible",
                                    "driver " + svc + " requires classfile major " + svcMajor
                                        + " (JDK " + majorToJdk(svcMajor) + "), target JVM supports up to "
                                        + jvmMajor + " (" + System.getProperty("java.version", "") + "); jar=" + repPath,
                                    null, null);
                                return null;
                            }
                        }
                        addUnique(serviceDrivers, svc);
                    }
                }
            }
            try {
                libsLoader = getOrCreateDriverClassLoader(jarFiles, memJarRecs);
            } catch (Throwable t) {
                emitError(out, nativeTypes, "driver_load_failed", "failed to initialize driver ClassLoader: " + formatThrowable(t), null, null);
                return null;
            }
        }

        List runtimeLoaders = collectRuntimeClassLoaders();
        collectServiceDriversFromLoaders(runtimeLoaders, serviceDrivers, null);

        List orderedDrivers = new ArrayList();
        if (explicitDriver.length() > 0) {
            addUnique(orderedDrivers, explicitDriver);
        }
        for (int i = 0; i < serviceDrivers.size(); i++) {
            addUnique(orderedDrivers, (String) serviceDrivers.get(i));
        }
        String[] engCands = engineDriverCandidates(engine);
        for (int i = 0; i < engCands.length; i++) {
            addUnique(orderedDrivers, engCands[i]);
        }

        Connection conn = null;
        String matchedDriverName = "";
        ClassLoader matchedLoader = null;
        Throwable loadFailure = null;
        Throwable connectFailure = null;
        boolean foundAnyDriver = false;

        for (int i = 0; i < orderedDrivers.size(); i++) {
            String drvClass = (String) orderedDrivers.get(i);
            if (isIgnoredDriverClass(drvClass) && !explicitDriver.equals(drvClass)) {
                continue;
            }
            Object[] loadedDrv = loadDriverInstance(drvClass, libsLoader, runtimeLoaders, rawLibs.isEmpty() && memJarRecs.isEmpty());
            if (loadedDrv[1] != null) {
                Throwable lt = (Throwable) loadedDrv[1];
                if (isJvmIncompatibleError(lt)) {
                    emitError(out, nativeTypes, "driver_jvm_incompatible",
                        "driver " + drvClass + " incompatible with JVM " + System.getProperty("java.version", "") + ": " + formatThrowable(lt),
                        null, null);
                    return null;
                }
                if (isNativeLinkError(lt)) {
                    emitError(out, nativeTypes, mapNativeLinkCode(lt), formatThrowable(lt), null, null);
                    return null;
                }
                if (explicitDriver.equals(drvClass) && loadFailure == null) {
                    loadFailure = lt;
                }
                continue;
            }
            Driver drv = (Driver) loadedDrv[0];
            if (drv == null) {
                continue;
            }
            foundAnyDriver = true;
            ClassLoader drvCl = (ClassLoader) loadedDrv[2];
            if (!explicitDriver.equals(drvClass)) {
                boolean accepts = true;
                ClassLoader prevAcceptCl = Thread.currentThread().getContextClassLoader();
                try {
                    if (drvCl != null) {
                        try { Thread.currentThread().setContextClassLoader(drvCl); } catch (Throwable ignored) {}
                    }
                    accepts = drv.acceptsURL(url);
                } catch (Throwable ignored) {
                    accepts = true;
                } finally {
                    try { Thread.currentThread().setContextClassLoader(prevAcceptCl); } catch (Throwable ignored) {}
                }
                if (!accepts) {
                    continue;
                }
            }
            ClassLoader prevConnCl = Thread.currentThread().getContextClassLoader();
            try {
                if (drvCl != null) {
                    try { Thread.currentThread().setContextClassLoader(drvCl); } catch (Throwable ignored) {}
                }
                Connection candidateConn = drv.connect(url, props);
                if (candidateConn != null) {
                    conn = candidateConn;
                    matchedDriverName = drvClass;
                    matchedLoader = drvCl;
                    break;
                }
            } catch (Throwable ct) {
                if (isJvmIncompatibleError(ct)) {
                    emitError(out, nativeTypes, "driver_jvm_incompatible", formatThrowable(ct), extractSqlState(ct), extractVendorCode(ct));
                    return null;
                }
                if (isNativeLinkError(ct)) {
                    emitError(out, nativeTypes, mapNativeLinkCode(ct), formatThrowable(ct), null, null);
                    return null;
                }
                connectFailure = ct;
                if (explicitDriver.equals(drvClass)) {
                    break;
                }
            } finally {
                try { Thread.currentThread().setContextClassLoader(prevConnCl); } catch (Throwable ignored) {}
            }
        }

        if (conn == null && connectFailure == null) {
            try {
                conn = DriverManager.getConnection(url, props);
                if (conn != null) {
                    foundAnyDriver = true;
                    matchedDriverName = "DriverManager";
                }
            } catch (Throwable dmt) {
                String msg = String.valueOf(dmt.getMessage());
                if (msg.indexOf("No suitable driver") >= 0) {
                    if (loadFailure != null) {
                        if (!driverExplicit && rawLibs.isEmpty() && memJarRecs.isEmpty() && (loadFailure instanceof ClassNotFoundException)) {
                            emitError(out, nativeTypes, "driver_missing",
                                "JDBC driver class not found on target JVM: " + explicitDriver
                                    + " (engine=" + engine + "); upload the driver JAR or specify the driver JAR path",
                                null, null);
                            return null;
                        }
                        emitError(out, nativeTypes, "driver_load_failed",
                            "failed to load driver " + explicitDriver + ": " + formatThrowable(loadFailure), null, null);
                        return null;
                    }
                    if (!foundAnyDriver) {
                        emitError(out, nativeTypes, "driver_missing",
                            "no JDBC driver found for engine=" + engine + " url=" + url + " candidates=" + orderedDrivers,
                            extractSqlState(dmt), extractVendorCode(dmt));
                        return null;
                    }
                }
                connectFailure = dmt;
            }
        }

        if (conn == null) {
            if (connectFailure != null) {
                emitError(out, nativeTypes, mapThrowableCode(connectFailure, true), formatThrowable(connectFailure),
                    extractSqlState(connectFailure), extractVendorCode(connectFailure));
            } else if (loadFailure != null) {
                if (!driverExplicit && rawLibs.isEmpty() && memJarRecs.isEmpty() && (loadFailure instanceof ClassNotFoundException)) {
                    emitError(out, nativeTypes, "driver_missing",
                        "JDBC driver class not found on target JVM: " + explicitDriver
                            + " (engine=" + engine + "); upload the driver JAR or specify the driver JAR path",
                        null, null);
                } else {
                    emitError(out, nativeTypes, "driver_load_failed", formatThrowable(loadFailure), null, null);
                }
            } else {
                emitError(out, nativeTypes, "driver_missing", "no suitable JDBC driver accepted URL: " + url, null, null);
            }
            return null;
        }

        List warnings = new ArrayList();
        boolean roApplied = false;
        boolean isSqliteRo = reqRo && "sqlite".equals(engine);
        if (reqRo) {
            try {
                conn.setReadOnly(true);
                boolean verified = true;
                try {
                    verified = conn.isReadOnly();
                } catch (Throwable ignored) {
                    verified = true;
                }
                if (verified || isSqliteRo) {
                    roApplied = true;
                } else {
                    roApplied = false;
                    warnings.add("setReadOnly(true) did not take effect: connection.isReadOnly() returned false");
                }
            } catch (Throwable t) {
                warnings.add("setReadOnly(true) unsupported: " + formatThrowable(t));
            }
        }

        List afterSqls = argStringList(c, "after");
        if (!afterSqls.isEmpty()) {
            for (int i = 0; i < afterSqls.size(); i++) {
                String initSql = ((String) afterSqls.get(i)).trim();
                if (initSql.length() == 0) {
                    continue;
                }
                Statement st = null;
                try {
                    st = conn.createStatement();
                    st.execute(initSql);
                } catch (Throwable it) {
                    warnings.add("init SQL ignored (" + initSql + "): " + formatThrowable(it));
                } finally {
                    quietCloseStmt(st);
                }
            }
        }

        Map server = new LinkedHashMap();
        boolean supportsTx = true;
        try {
            DatabaseMetaData md = conn.getMetaData();
            server.put("product", safeMetaStr(md.getDatabaseProductName()));
            server.put("version", safeMetaStr(md.getDatabaseProductVersion()));
            server.put("driver", matchedDriverName.length() > 0 && !"DriverManager".equals(matchedDriverName)
                ? matchedDriverName : safeMetaStr(md.getDriverName()));
            server.put("driver_version", safeMetaStr(md.getDriverVersion()));
            server.put("backend", "jdbc");
            try {
                supportsTx = md.supportsTransactions();
            } catch (Throwable ignored) {
                supportsTx = true;
            }
        } catch (Throwable ignored) {
            server.put("product", engine);
            server.put("version", "");
            server.put("driver", matchedDriverName);
            server.put("driver_version", "");
            server.put("backend", "jdbc");
        }

        Map caps = defaultCapabilities(supportsTx);
        if (reqRo && !roApplied && !isSqliteRo) {
            caps.put("read_only_session", Boolean.FALSE);
        }
        String prodLow = safeMetaStr((String) server.get("product")).toLowerCase(Locale.ENGLISH);
        String drvLow = matchedDriverName.toLowerCase(Locale.ENGLISH);
        String urlLow = url.toLowerCase(Locale.ENGLISH);
        if (prodLow.indexOf("derby") >= 0 || drvLow.indexOf("derby") >= 0 || urlLow.startsWith("jdbc:derby:")) {
            caps.put("cancel", Boolean.FALSE);
        }

        return new Object[]{conn, server, caps, warnings, Boolean.valueOf(roApplied || isSqliteRo), matchedDriverName, matchedLoader, Boolean.FALSE, null, null, null};
    }

    private Object[] openBorrowedPoolConnection(Map args, Map c, boolean reqRo, Map out, boolean nativeTypes) {
        String engine = argStr(c, "engine", "").trim().toLowerCase(Locale.ENGLISH);
        Map loc = argMap(c, "pool_locator");
        String sourceType = loc != null ? argStr(loc, "source_type", "").trim() : argStr(c, "pool_source_type", "").trim();
        String contextLabel = loc != null ? argStr(loc, "context_label", "").trim() : argStr(c, "pool_context_label", "").trim();
        String beanName = loc != null ? argStr(loc, "bean_name", "").trim() : argStr(c, "pool_bean_name", "").trim();
        String poolClass = loc != null ? argStr(loc, "pool_class", "").trim() : argStr(c, "pool_class", "").trim();
        String jdbcUrl = loc != null ? argStr(loc, "jdbc_url", "").trim() : argStr(c, "pool_jdbc_url", "").trim();
        if (jdbcUrl.length() == 0) {
            jdbcUrl = argStr(c, "url", "").trim();
        }
        String driverClassHint = loc != null ? argStr(loc, "driver_class", "").trim() : argStr(c, "driver", "").trim();
        String identityHash = loc != null ? argStr(loc, "identity_hash", "").trim() : argStr(c, "pool_identity_hash", "").trim();

        if (beanName.length() == 0 && poolClass.length() == 0 && jdbcUrl.length() == 0
            && identityHash.length() == 0 && contextLabel.length() == 0) {
            emitError(out, nativeTypes, "invalid_argument", "pool_locator is required when borrow_from_pool is enabled", null, null);
            return null;
        }

        List allowedRoots = extractAllowedRoots(args, c);
        if (!allowedRoots.isEmpty() && jdbcUrl.length() > 0) {
            String rootErr = checkJdbcUrlAllowedRoots(jdbcUrl, allowedRoots);
            if (rootErr != null) {
                emitError(out, nativeTypes, "path_outside_allowed_roots", rootErr, null, null);
                return null;
            }
        }

        Object[] found = relocatePoolDataSource(sourceType, contextLabel, beanName, poolClass, jdbcUrl, driverClassHint, identityHash);
        if (found == null || !(found[0] instanceof javax.sql.DataSource)) {
            emitError(out, nativeTypes, "connect_failed",
                "target live DataSource not found for pool_locator (bean=" + beanName + ", pool=" + poolClass + ", url=" + jdbcUrl + ")",
                null, null);
            return null;
        }

        javax.sql.DataSource ds = (javax.sql.DataSource) found[0];
        String resolvedUrl = found[5] != null ? String.valueOf(found[5]) : jdbcUrl;
        String resolvedDriver = found[6] != null ? String.valueOf(found[6]) : driverClassHint;
        if (!allowedRoots.isEmpty() && resolvedUrl.length() > 0) {
            String rootErr = checkJdbcUrlAllowedRoots(resolvedUrl, allowedRoots);
            if (rootErr != null) {
                emitError(out, nativeTypes, "path_outside_allowed_roots", rootErr, null, null);
                return null;
            }
        }

        Connection conn = null;
        Boolean origAc = null;
        Boolean origRo = null;
        Integer origIso = null;
        try {
            conn = ds.getConnection();
        } catch (Throwable t) {
            emitError(out, nativeTypes, mapThrowableCode(t, true), formatThrowable(t), extractSqlState(t), extractVendorCode(t));
            return null;
        }
        if (conn == null) {
            emitError(out, nativeTypes, "connect_failed", "borrowed DataSource.getConnection() returned null", null, null);
            return null;
        }

        try {
            try { origAc = Boolean.valueOf(conn.getAutoCommit()); } catch (Throwable ignored) {}
            try { origRo = Boolean.valueOf(conn.isReadOnly()); } catch (Throwable ignored) {}
            try { origIso = new Integer(conn.getTransactionIsolation()); } catch (Throwable ignored) {}

            String metaUrl = "";
            try {
                DatabaseMetaData mdPre = conn.getMetaData();
                if (mdPre != null) {
                    metaUrl = safeMetaStr(mdPre.getURL()).trim();
                }
            } catch (Throwable ignored) {}

            String effectiveUrl = metaUrl.length() > 0 ? metaUrl : resolvedUrl;
            if (!allowedRoots.isEmpty()) {
                if (effectiveUrl.length() == 0) {
                    returnConnectionSafe(conn, true, false, origAc, origRo, origIso);
                    emitError(out, nativeTypes, "path_outside_allowed_roots",
                        "borrowed DataSource JDBC URL is empty and cannot be verified against allowed_roots", null, null);
                    return null;
                }
                String rootErr = checkJdbcUrlAllowedRoots(effectiveUrl, allowedRoots);
                if (rootErr != null) {
                    returnConnectionSafe(conn, true, false, origAc, origRo, origIso);
                    emitError(out, nativeTypes, "path_outside_allowed_roots", rootErr, null, null);
                    return null;
                }
            }

            List warnings = new ArrayList();
            boolean roApplied = false;
            boolean isSqliteRo = reqRo && ("sqlite".equals(engine) || effectiveUrl.toLowerCase(Locale.ENGLISH).startsWith("jdbc:sqlite:"));
            if (reqRo) {
                try {
                    conn.setReadOnly(true);
                    boolean verified = true;
                    try {
                        verified = conn.isReadOnly();
                    } catch (Throwable ignored) {
                        verified = true;
                    }
                    if (verified || isSqliteRo) {
                        roApplied = true;
                    } else {
                        roApplied = false;
                        warnings.add("setReadOnly(true) did not take effect: connection.isReadOnly() returned false");
                    }
                } catch (Throwable t) {
                    warnings.add("setReadOnly(true) unsupported: " + formatThrowable(t));
                }
                try {
                    conn.setAutoCommit(false);
                } catch (Throwable t) {
                    warnings.add("setAutoCommit(false) for read_only pool borrow failed: " + formatThrowable(t));
                }
            }

            List afterSqls = argStringList(c, "after");
            if (!afterSqls.isEmpty()) {
                for (int i = 0; i < afterSqls.size(); i++) {
                    String initSql = ((String) afterSqls.get(i)).trim();
                    if (initSql.length() == 0) continue;
                    Statement st = null;
                    try {
                        st = conn.createStatement();
                        st.execute(initSql);
                    } catch (Throwable it) {
                        warnings.add("init SQL ignored (" + initSql + "): " + formatThrowable(it));
                    } finally {
                        quietCloseStmt(st);
                    }
                }
            }

            Map server = new LinkedHashMap();
            boolean supportsTx = true;
            String matchedDriverName = resolvedDriver;
            try {
                DatabaseMetaData md = conn.getMetaData();
                server.put("product", safeMetaStr(md.getDatabaseProductName()));
                server.put("version", safeMetaStr(md.getDatabaseProductVersion()));
                server.put("driver", matchedDriverName.length() > 0 ? matchedDriverName : safeMetaStr(md.getDriverName()));
                server.put("driver_version", safeMetaStr(md.getDriverVersion()));
                server.put("backend", "jdbc");
                try {
                    supportsTx = md.supportsTransactions();
                } catch (Throwable ignored) {
                    supportsTx = true;
                }
            } catch (Throwable ignored) {
                server.put("product", engine);
                server.put("version", "");
                server.put("driver", matchedDriverName);
                server.put("driver_version", "");
                server.put("backend", "jdbc");
            }

            Map caps = defaultCapabilities(supportsTx);
            if (reqRo && !roApplied && !isSqliteRo) {
                caps.put("read_only_session", Boolean.FALSE);
            }
            String prodLow = safeMetaStr((String) server.get("product")).toLowerCase(Locale.ENGLISH);
            String drvLow = matchedDriverName.toLowerCase(Locale.ENGLISH);
            String urlLow = effectiveUrl.toLowerCase(Locale.ENGLISH);
            if (prodLow.indexOf("derby") >= 0 || drvLow.indexOf("derby") >= 0 || urlLow.startsWith("jdbc:derby:")) {
                caps.put("cancel", Boolean.FALSE);
            }

            return new Object[]{
                conn, server, caps, warnings,
                Boolean.valueOf(roApplied || isSqliteRo),
                matchedDriverName, ds.getClass().getClassLoader(),
                Boolean.TRUE, origAc, origRo, origIso
            };
        } catch (Throwable t) {
            returnConnectionSafe(conn, true, false, origAc, origRo, origIso);
            emitError(out, nativeTypes, mapThrowableCode(t, true), formatThrowable(t), extractSqlState(t), extractVendorCode(t));
            return null;
        }
    }

    private static Object[] relocatePoolDataSource(
        String wantSourceType, String wantContextLabel, String wantBeanName,
        String wantPoolClass, String wantJdbcUrl, String wantDriverClass, String wantIdentityHash
    ) {
        List candidates = new ArrayList();
        IdentityHashMap seenDs = new IdentityHashMap();
        List loaders = collectRuntimeClassLoaders();
        List appContexts = new ArrayList();
        IdentityHashMap seenCtx = new IdentityHashMap();
        Map ctxLabels = new IdentityHashMap();
        List servletContexts = new ArrayList();

        // 1. Embedded Spring Boot ApplicationShutdownHooks (contexts / closedContexts)
        try {
            Class ash = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
            Field f = ash.getDeclaredField("hooks");
            f.setAccessible(true);
            Object hooks = f.get(null);
            if (hooks instanceof Map) {
                for (Iterator it = ((Map) hooks).keySet().iterator(); it.hasNext();) {
                    Object hook = it.next();
                    if (hook == null || hook.getClass().getName().indexOf("SpringApplicationShutdownHook") < 0) continue;
                    IdentityHashMap closedMap = new IdentityHashMap();
                    Object closedObj = readObjField(hook, "closedContexts");
                    if (closedObj instanceof Collection) {
                        for (Iterator cit = ((Collection) closedObj).iterator(); cit.hasNext();) {
                            Object cc = cit.next();
                            if (cc != null) closedMap.put(cc, Boolean.TRUE);
                        }
                    }
                    Object ctxsObj = readObjField(hook, "contexts");
                    if (ctxsObj instanceof Collection) {
                        for (Iterator cit = ((Collection) ctxsObj).iterator(); cit.hasNext();) {
                            Object ac = cit.next();
                            if (ac == null || closedMap.containsKey(ac)) continue;
                            if (Boolean.FALSE.equals(invokeNoArg(ac, "isActive"))) continue;
                            addDiscoveredSpringCtx(ac, "embedded-springboot", seenCtx, appContexts, ctxLabels, loaders);
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}

        // 2. SpringApplication.shutdownHook, LiveBeansView, RequestContextHolder, ContextLoader
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl == null) continue;
            try {
                Class sa = Class.forName("org.springframework.boot.SpringApplication", false, cl);
                Field shf = sa.getDeclaredField("shutdownHook");
                shf.setAccessible(true);
                Object hook = shf.get(null);
                if (hook != null) {
                    IdentityHashMap closedMap = new IdentityHashMap();
                    Object closedObj = readObjField(hook, "closedContexts");
                    if (closedObj instanceof Collection) {
                        for (Iterator cit = ((Collection) closedObj).iterator(); cit.hasNext();) {
                            Object cc = cit.next();
                            if (cc != null) closedMap.put(cc, Boolean.TRUE);
                        }
                    }
                    Object ctxsObj = readObjField(hook, "contexts");
                    if (ctxsObj instanceof Collection) {
                        for (Iterator cit = ((Collection) ctxsObj).iterator(); cit.hasNext();) {
                            Object ac = cit.next();
                            if (ac == null || closedMap.containsKey(ac)) continue;
                            if (Boolean.FALSE.equals(invokeNoArg(ac, "isActive"))) continue;
                            addDiscoveredSpringCtx(ac, "embedded-springboot", seenCtx, appContexts, ctxLabels, loaders);
                        }
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Class lbv = Class.forName("org.springframework.context.support.LiveBeansView", false, cl);
                Object inst = lbv.newInstance();
                Object ctxsObj = readObjField(inst, "applicationContexts");
                if (ctxsObj instanceof Collection) {
                    for (Iterator cit = ((Collection) ctxsObj).iterator(); cit.hasNext();) {
                        Object ac = cit.next();
                        if (ac != null) addDiscoveredSpringCtx(ac, "spring-livebeans", seenCtx, appContexts, ctxLabels, loaders);
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Class rch = Class.forName("org.springframework.web.context.request.RequestContextHolder", false, cl);
                Object attrs = rch.getMethod("getRequestAttributes", new Class[0]).invoke(null, new Object[0]);
                Object req = attrs != null ? invokeNoArg(attrs, "getRequest") : null;
                if (req != null) {
                    Object dispCtx = invokeOneStr(req, "getAttribute", "org.springframework.web.servlet.DispatcherServlet.CONTEXT");
                    if (dispCtx != null) addDiscoveredSpringCtx(dispCtx, "spring-request", seenCtx, appContexts, ctxLabels, loaders);
                    Object sc = invokeNoArg(req, "getServletContext");
                    if (sc != null) addUniqueObjRef(servletContexts, sc);
                }
            } catch (Throwable ignored) {}
            try {
                Class clCls = Class.forName("org.springframework.web.context.ContextLoader", false, cl);
                try {
                    Object wac = clCls.getMethod("getCurrentWebApplicationContext", new Class[0]).invoke(null, new Object[0]);
                    if (wac != null) addDiscoveredSpringCtx(wac, "spring-web", seenCtx, appContexts, ctxLabels, loaders);
                } catch (Throwable ignored) {}
                Object mapObj = readStaticObjField(clCls, "currentContextPerThread");
                if (mapObj instanceof Map) {
                    for (Iterator it = ((Map) mapObj).values().iterator(); it.hasNext();) {
                        Object wac = it.next();
                        if (wac != null) addDiscoveredSpringCtx(wac, "spring-web", seenCtx, appContexts, ctxLabels, loaders);
                    }
                }
                Object curCtx = readStaticObjField(clCls, "currentContext");
                if (curCtx != null) addDiscoveredSpringCtx(curCtx, "spring-web", seenCtx, appContexts, ctxLabels, loaders);
            } catch (Throwable ignored) {}
        }

        // 3. MBeanServer & Servlet/Tomcat/Jetty/Undertow/Netty WebServer discovery
        discoverRuntimeServletAndSpringContexts(loaders, servletContexts, seenCtx, appContexts, ctxLabels);

        // 4. ServletContext attributes
        for (int i = 0; i < servletContexts.size(); i++) {
            Object sc = servletContexts.get(i);
            if (sc == null) continue;
            String scPath = safeStrVal(invokeNoArg(sc, "getContextPath")).trim();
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
                            || cn.indexOf("ApplicationContext") >= 0 || implementsIface(val.getClass(), "org.springframework.context.ApplicationContext")) {
                            addDiscoveredSpringCtx(val, scLabel, seenCtx, appContexts, ctxLabels, loaders);
                        } else if (val instanceof javax.sql.DataSource) {
                            collectDataSourceEntry(val, "servlet_context", scLabel, attrName, seenDs, candidates, 0);
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }

        // 5. ApplicationContext DataSource / MyBatis / JPA beans
        for (int i = 0; i < appContexts.size(); i++) {
            Object ctx = appContexts.get(i);
            String label = safeStrVal(ctxLabels.get(ctx));
            ClassLoader acl = ctx.getClass().getClassLoader();
            try {
                Method gbt = ctx.getClass().getMethod("getBeansOfType", new Class[]{Class.class, Boolean.TYPE, Boolean.TYPE});
                gbt.setAccessible(true);
                Object res = gbt.invoke(ctx, new Object[]{javax.sql.DataSource.class, Boolean.FALSE, Boolean.FALSE});
                if (res instanceof Map) {
                    for (Iterator it = ((Map) res).entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        if (e.getValue() != null) {
                            collectDataSourceEntry(e.getValue(), "spring_bean", label, String.valueOf(e.getKey()), seenDs, candidates, 0);
                        }
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Class ssfCls = Class.forName("org.apache.ibatis.session.SqlSessionFactory", false, acl);
                Method gbt = ctx.getClass().getMethod("getBeansOfType", new Class[]{Class.class, Boolean.TYPE, Boolean.TYPE});
                gbt.setAccessible(true);
                Object res = gbt.invoke(ctx, new Object[]{ssfCls, Boolean.FALSE, Boolean.FALSE});
                if (res instanceof Map) {
                    for (Iterator it = ((Map) res).entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        Object cfg = invokeNoArg(e.getValue(), "getConfiguration");
                        Object env = cfg != null ? invokeNoArg(cfg, "getEnvironment") : null;
                        Object ds = env != null ? invokeNoArg(env, "getDataSource") : null;
                        if (ds != null) {
                            collectDataSourceEntry(ds, "spring_bean", label, String.valueOf(e.getKey()), seenDs, candidates, 0);
                        }
                    }
                }
            } catch (Throwable ignored) {}
            String[] emfClasses = new String[]{
                "javax.persistence.EntityManagerFactory",
                "jakarta.persistence.EntityManagerFactory",
                "org.hibernate.SessionFactory"
            };
            for (int ei = 0; ei < emfClasses.length; ei++) {
                try {
                    Class emfCls = Class.forName(emfClasses[ei], false, acl);
                    Method gbt = ctx.getClass().getMethod("getBeansOfType", new Class[]{Class.class, Boolean.TYPE, Boolean.TYPE});
                    gbt.setAccessible(true);
                    Object res = gbt.invoke(ctx, new Object[]{emfCls, Boolean.FALSE, Boolean.FALSE});
                    if (res instanceof Map) {
                        for (Iterator it = ((Map) res).entrySet().iterator(); it.hasNext();) {
                            Map.Entry e = (Map.Entry) it.next();
                            Object propsObj = invokeNoArg(e.getValue(), "getProperties");
                            if (propsObj instanceof Map) {
                                for (Iterator pit = ((Map) propsObj).values().iterator(); pit.hasNext();) {
                                    Object pv = pit.next();
                                    if (pv instanceof javax.sql.DataSource) {
                                        collectDataSourceEntry(pv, "spring_bean", label, String.valueOf(e.getKey()), seenDs, candidates, 0);
                                    }
                                }
                            }
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }

        // 6. JNDI DataSources
        Object ic = null;
        try {
            Class icCls = Class.forName("javax.naming.InitialContext");
            ic = icCls.newInstance();
            String[] jndiRoots = new String[]{"java:comp/env/jdbc", "java:comp/env", "jdbc", "java:/jdbc"};
            for (int i = 0; i < jndiRoots.length; i++) {
                collectJndiDataSources(ic, jndiRoots[i], seenDs, candidates, 0);
            }
        } catch (Throwable ignored) {
        } finally {
            if (ic != null) invokeNoArg(ic, "close");
        }

        // 7. Score candidates against PoolLocator
        Object[] best = null;
        int bestScore = 0;
        for (int i = 0; i < candidates.size(); i++) {
            Object[] cand = (Object[]) candidates.get(i);
            String cSrcType = (String) cand[1];
            String cCtxLabel = (String) cand[2];
            String cBeanName = (String) cand[3];
            String cPoolClass = (String) cand[4];
            String cJdbcUrl = (String) cand[5];
            String cDrvClass = (String) cand[6];
            String cIdHash = (String) cand[7];

            int score = 0;
            boolean anyKeyMatch = false;
            if (wantIdentityHash.length() > 0 && wantIdentityHash.equalsIgnoreCase(cIdHash)) {
                score += 1000;
                anyKeyMatch = true;
            }
            if (wantBeanName.length() > 0) {
                if (wantBeanName.equals(cBeanName)) {
                    score += 200;
                    anyKeyMatch = true;
                } else if (wantBeanName.equalsIgnoreCase(cBeanName)) {
                    score += 150;
                    anyKeyMatch = true;
                } else if (wantIdentityHash.length() == 0 || !wantIdentityHash.equalsIgnoreCase(cIdHash)) {
                    score -= 100;
                }
            }
            if (wantPoolClass.length() > 0) {
                if (wantPoolClass.equals(cPoolClass)) {
                    score += 100;
                    anyKeyMatch = true;
                } else {
                    score -= 50;
                }
            }
            if (wantJdbcUrl.length() > 0) {
                if (wantJdbcUrl.equals(cJdbcUrl)) {
                    score += 300;
                    anyKeyMatch = true;
                } else if (stripUrlParams(wantJdbcUrl).equalsIgnoreCase(stripUrlParams(cJdbcUrl))) {
                    score += 150;
                    anyKeyMatch = true;
                } else if (cJdbcUrl.length() > 0) {
                    score -= 150;
                }
            }
            if (wantContextLabel.length() > 0 && wantContextLabel.equals(cCtxLabel)) {
                score += 80;
            }
            if (wantSourceType.length() > 0 && wantSourceType.equals(cSrcType)) {
                score += 40;
            }
            if (wantDriverClass.length() > 0 && wantDriverClass.equals(cDrvClass)) {
                score += 30;
            }
            if (anyKeyMatch && score > bestScore) {
                bestScore = score;
                best = cand;
            }
        }
        return best;
    }

    private static void addDiscoveredSpringCtx(Object ctx, String labelPrefix, IdentityHashMap seenCtx, List appContexts, Map ctxLabels, List loaders) {
        if (ctx == null || seenCtx.containsKey(ctx)) return;
        seenCtx.put(ctx, Boolean.TRUE);
        appContexts.add(ctx);
        try { addUniqueLoader(loaders, ctx.getClass().getClassLoader()); } catch (Throwable ignored) {}
        String pfx = (labelPrefix != null && labelPrefix.length() > 0) ? labelPrefix : "spring";
        String scPath = "";
        try {
            Object sc = invokeNoArg(ctx, "getServletContext");
            if (sc != null) scPath = safeStrVal(invokeNoArg(sc, "getContextPath")).trim();
        } catch (Throwable ignored) {}
        String label = pfx;
        if (scPath.length() > 0) {
            label = pfx + ":" + scPath;
        } else {
            String appName = safeStrVal(invokeNoArg(ctx, "getApplicationName")).trim();
            if (appName.length() > 0) {
                label = pfx + ":" + appName;
            } else {
                String id = safeStrVal(invokeNoArg(ctx, "getId")).trim();
                if (id.length() > 0) label = pfx + ":" + id;
            }
        }
        ctxLabels.put(ctx, label);
        Object parent = invokeNoArg(ctx, "getParent");
        if (parent != null) {
            addDiscoveredSpringCtx(parent, labelPrefix + ":parent", seenCtx, appContexts, ctxLabels, loaders);
        }
    }

    private static void discoverRuntimeServletAndSpringContexts(List loaders, List servletContexts, IdentityHashMap seenCtx, List appContexts, Map ctxLabels) {
        try {
            Class factoryCls = Class.forName("javax.management.MBeanServerFactory");
            Method findMethod = factoryCls.getMethod("findMBeanServer", new Class[]{String.class});
            List servers = (List) findMethod.invoke(null, new Object[]{null});
            if (servers != null) {
                Class objNameCls = Class.forName("javax.management.ObjectName");
                Class queryExpCls = Class.forName("javax.management.QueryExp");
                String[] patterns = new String[]{"*:j2eeType=WebModule,*", "*:type=Context,*", "org.eclipse.jetty.*:*"};
                for (int si = 0; si < servers.size(); si++) {
                    Object mbs = servers.get(si);
                    if (mbs == null) continue;
                    Method queryNames = mbs.getClass().getMethod("queryNames", new Class[]{objNameCls, queryExpCls});
                    Method getAttr = mbs.getClass().getMethod("getAttribute", new Class[]{objNameCls, String.class});
                    for (int pi = 0; pi < patterns.length; pi++) {
                        try {
                            Object pat = objNameCls.getConstructor(new Class[]{String.class}).newInstance(new Object[]{patterns[pi]});
                            Set names = (Set) queryNames.invoke(mbs, new Object[]{pat, null});
                            if (names == null) continue;
                            for (Iterator it = names.iterator(); it.hasNext();) {
                                Object on = it.next();
                                try {
                                    Object sc = getAttr.invoke(mbs, new Object[]{on, "servletContext"});
                                    if (sc != null) addUniqueObjRef(servletContexts, sc);
                                } catch (Throwable ignored) {}
                                try {
                                    Object managed = getAttr.invoke(mbs, new Object[]{on, "managedResource"});
                                    if (managed != null) {
                                        Object sc = invokeNoArg(managed, "getServletContext");
                                        if (sc != null) addUniqueObjRef(servletContexts, sc);
                                    }
                                } catch (Throwable ignored) {}
                            }
                        } catch (Throwable ignored) {}
                    }
                }
            }
        } catch (Throwable ignored) {}

        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl == null) continue;
            harvestPoolLoaderServletCtx(cl, servletContexts);
            try {
                Class jch = Class.forName("org.eclipse.jetty.server.handler.ContextHandler", false, cl);
                Object sc = jch.getMethod("getCurrentContext", new Class[0]).invoke(null, new Object[0]);
                if (sc != null) addUniqueObjRef(servletContexts, sc);
            } catch (Throwable ignored) {}
            try {
                Class usrc = Class.forName("io.undertow.servlet.handlers.ServletRequestContext", false, cl);
                Object cur = usrc.getMethod("current", new Class[0]).invoke(null, new Object[0]);
                Object dep = cur != null ? invokeNoArg(cur, "getDeployment") : null;
                Object sc = dep != null ? invokeNoArg(dep, "getServletContext") : null;
                if (sc != null) addUniqueObjRef(servletContexts, sc);
            } catch (Throwable ignored) {}
        }

        try {
            ThreadGroup group = Thread.currentThread().getThreadGroup();
            while (group != null && group.getParent() != null) group = group.getParent();
            if (group != null) {
                int est = group.activeCount() + 16;
                if (est > 512) est = 512;
                Thread[] threads = new Thread[est];
                int n = group.enumerate(threads, true);
                IdentityHashMap visitedGraph = new IdentityHashMap();
                for (int i = 0; i < n; i++) {
                    Thread t = threads[i];
                    if (t == null) continue;
                    try { harvestPoolLoaderServletCtx(t.getContextClassLoader(), servletContexts); } catch (Throwable ignored) {}
                    String tn = t.getName();
                    String cn = t.getClass().getName();
                    if (tn != null && tn.indexOf("ContainerBackgroundProcessor") >= 0) {
                        Object target = readObjField(t, "target");
                        if (target == null) target = readObjField(t, "runnable");
                        Object outer = target != null ? readObjField(target, "this$0") : null;
                        walkCatalinaCtxs(outer, servletContexts, seenCtx, appContexts, ctxLabels, loaders, 0);
                    }
                    if (cn.indexOf("NettyWebServer") >= 0 || (tn != null && (tn.indexOf("NettyWebServer") >= 0 || tn.indexOf("http-nio") >= 0 || tn.indexOf("XNIO") >= 0))) {
                        walkObjForSpringCtx(t, seenCtx, appContexts, ctxLabels, loaders, visitedGraph, 0);
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void harvestPoolLoaderServletCtx(ClassLoader cl, List servletContexts) {
        IdentityHashMap visited = new IdentityHashMap();
        int hops = 0;
        while (cl != null && !visited.containsKey(cl) && hops++ < 12) {
            visited.put(cl, Boolean.TRUE);
            try {
                Object res = invokeNoArg(cl, "getResources");
                if (res == null) res = readObjField(cl, "resources");
                Object ctx = res != null ? invokeNoArg(res, "getContext") : null;
                if (ctx == null && res != null) ctx = readObjField(res, "context");
                if (ctx == null) ctx = invokeNoArg(cl, "getContext");
                if (ctx == null) ctx = readObjField(cl, "_context");
                if (ctx != null) {
                    Object sc = invokeNoArg(ctx, "getServletContext");
                    if (sc != null) addUniqueObjRef(servletContexts, sc);
                }
            } catch (Throwable ignored) {}
            try { cl = cl.getParent(); } catch (Throwable ignored) { cl = null; }
        }
    }

    private static void walkCatalinaCtxs(Object container, List servletContexts, IdentityHashMap seenCtx, List appContexts, Map ctxLabels, List loaders, int depth) {
        if (container == null || depth > 6) return;
        Object sc = invokeNoArg(container, "getServletContext");
        if (sc != null) {
            addUniqueObjRef(servletContexts, sc);
            Object children = invokeNoArg(container, "findChildren");
            if (children instanceof Object[]) {
                Object[] wrappers = (Object[]) children;
                for (int i = 0; i < wrappers.length; i++) {
                    Object svl = readObjField(wrappers[i], "instance");
                    if (svl != null) {
                        Object wac = invokeNoArg(svl, "getWebApplicationContext");
                        if (wac != null) addDiscoveredSpringCtx(wac, "embedded-tomcat", seenCtx, appContexts, ctxLabels, loaders);
                    }
                }
            }
            return;
        }
        Object children = invokeNoArg(container, "findChildren");
        if (children instanceof Object[]) {
            Object[] arr = (Object[]) children;
            for (int i = 0; i < arr.length; i++) {
                walkCatalinaCtxs(arr[i], servletContexts, seenCtx, appContexts, ctxLabels, loaders, depth + 1);
            }
        }
    }

    private static void walkObjForSpringCtx(Object obj, IdentityHashMap seenCtx, List appContexts, Map ctxLabels, List loaders, IdentityHashMap visited, int depth) {
        if (obj == null || depth > 10 || visited.containsKey(obj)) return;
        visited.put(obj, Boolean.TRUE);
        Class cls = obj.getClass();
        String cn = cls.getName();
        if (implementsIface(cls, "org.springframework.context.ApplicationContext")) {
            addDiscoveredSpringCtx(obj, "embedded-webserver", seenCtx, appContexts, ctxLabels, loaders);
            return;
        }
        if (cls.isArray()) {
            if (!cls.getComponentType().isPrimitive()) {
                int len = java.lang.reflect.Array.getLength(obj);
                for (int i = 0; i < len && i < 64; i++) {
                    walkObjForSpringCtx(java.lang.reflect.Array.get(obj, i), seenCtx, appContexts, ctxLabels, loaders, visited, depth + 1);
                }
            }
            return;
        }
        if (obj instanceof Collection) {
            int cnt = 0;
            for (Iterator it = ((Collection) obj).iterator(); it.hasNext() && cnt < 64; cnt++) {
                walkObjForSpringCtx(it.next(), seenCtx, appContexts, ctxLabels, loaders, visited, depth + 1);
            }
            return;
        }
        if (obj instanceof Map) {
            int cnt = 0;
            for (Iterator it = ((Map) obj).values().iterator(); it.hasNext() && cnt < 64; cnt++) {
                walkObjForSpringCtx(it.next(), seenCtx, appContexts, ctxLabels, loaders, visited, depth + 1);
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
                if (Modifier.isStatic(fs[i].getModifiers()) || fs[i].getType().isPrimitive()) continue;
                try {
                    fs[i].setAccessible(true);
                    walkObjForSpringCtx(fs[i].get(obj), seenCtx, appContexts, ctxLabels, loaders, visited, depth + 1);
                } catch (Throwable ignored) {}
            }
            cur = cur.getSuperclass();
        }
    }

    private static void collectJndiDataSources(Object ic, String prefix, IdentityHashMap seenDs, List candidates, int depth) {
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
                String bName = safeStrVal(invokeNoArg(binding, "getName"));
                Object bObj = invokeNoArg(binding, "getObject");
                if (bObj == null) continue;
                String full = prefix.endsWith("/") ? (prefix + bName) : (prefix + "/" + bName);
                if (bObj instanceof javax.sql.DataSource) {
                    collectDataSourceEntry(bObj, "jndi", "jndi", full, seenDs, candidates, 0);
                } else if (bObj.getClass().getName().indexOf("Context") >= 0 && bName.length() > 0 && depth < 2) {
                    collectJndiDataSources(ic, full, seenDs, candidates, depth + 1);
                }
            }
        } catch (Throwable ignored) {
        } finally {
            if (ne != null) invokeNoArg(ne, "close");
        }
    }

    private static void collectDataSourceEntry(Object ds, String sourceType, String contextLabel, String beanName,
                                               IdentityHashMap seen, List candidates, int depth) {
        if (ds == null || depth > 6 || seen.containsKey(ds)) return;
        seen.put(ds, Boolean.TRUE);

        // Unwrap Spring AOP proxy
        try {
            Object ts = invokeNoArg(ds, "getTargetSource");
            if (ts != null) {
                Object target = invokeNoArg(ts, "getTarget");
                if (target != null && target != ds) {
                    collectDataSourceEntry(target, sourceType, contextLabel, beanName, seen, candidates, depth + 1);
                    return;
                }
            }
        } catch (Throwable ignored) {}

        // Unwrap AbstractRoutingDataSource / DynamicRoutingDataSource
        boolean expanded = false;
        try {
            Object rMap = invokeNoArg(ds, "getResolvedDataSources");
            if (rMap == null) rMap = readObjField(ds, "resolvedDataSources");
            if (rMap instanceof Map) {
                for (Iterator it = ((Map) rMap).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String k = String.valueOf(e.getKey());
                    if (e.getValue() != null) {
                        expanded = true;
                        collectDataSourceEntry(e.getValue(), sourceType, contextLabel,
                            beanName.length() > 0 ? (beanName + ":" + k) : k, seen, candidates, depth + 1);
                    }
                }
            }
            Object defDs = readObjField(ds, "resolvedDefaultDataSource");
            if (defDs != null && defDs != ds) {
                expanded = true;
                collectDataSourceEntry(defDs, sourceType, contextLabel,
                    beanName.length() > 0 ? (beanName + ":default") : "default", seen, candidates, depth + 1);
            }
        } catch (Throwable ignored) {}
        try {
            Object dynMap = invokeNoArg(ds, "getDataSources");
            if (dynMap instanceof Map) {
                for (Iterator it = ((Map) dynMap).entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String k = String.valueOf(e.getKey());
                    if (e.getValue() != null) {
                        expanded = true;
                        collectDataSourceEntry(e.getValue(), sourceType, contextLabel,
                            beanName.length() > 0 ? (beanName + ":" + k) : k, seen, candidates, depth + 1);
                    }
                }
            }
        } catch (Throwable ignored) {}

        Object targetDs = invokeNoArg(ds, "getTargetDataSource");
        if (targetDs == null) targetDs = invokeNoArg(ds, "getRealDataSource");
        if (targetDs == null) targetDs = invokeNoArg(ds, "getDataSource");
        if (targetDs != null && targetDs != ds && targetDs instanceof javax.sql.DataSource) {
            collectDataSourceEntry(targetDs, sourceType, contextLabel, beanName, seen, candidates, depth + 1);
            if (expanded) return;
        }

        if (!(ds instanceof javax.sql.DataSource)) return;
        String clsName = ds.getClass().getName();
        String url = firstGetterValue(ds, new String[]{"getJdbcUrl", "getUrl", "getURL", "getConnectionUrl", "getConnectionURL"});
        String driverClass = firstGetterValue(ds, new String[]{"getDriverClassName", "getDriverClass", "getDataSourceClassName"});
        if (url.length() == 0) {
            Object pp = invokeNoArg(ds, "getPoolProperties");
            if (pp != null) {
                url = firstGetterValue(pp, new String[]{"getUrl", "getJdbcUrl"});
                if (driverClass.length() == 0) driverClass = firstGetterValue(pp, new String[]{"getDriverClassName"});
            }
        }
        if (url.length() == 0) url = firstFieldValueStr(ds, new String[]{"jdbcUrl", "url", "URL", "connectionUrl"});
        if (driverClass.length() == 0) driverClass = firstFieldValueStr(ds, new String[]{"driverClassName", "driverClass"});

        candidates.add(new Object[]{
            ds, sourceType, contextLabel != null ? contextLabel : "",
            beanName != null ? beanName : "", clsName, url, driverClass,
            Integer.toHexString(System.identityHashCode(ds))
        });
    }

    private static List extractAllowedRoots(Map args, Map c) {
        List raw = new ArrayList();
        if (args != null && args.get("allowed_roots") != null) {
            raw.addAll(argStringList(args, "allowed_roots"));
        }
        if (raw.isEmpty() && c != null && c.get("allowed_roots") != null) {
            raw.addAll(argStringList(c, "allowed_roots"));
        }
        List out = new ArrayList();
        for (int i = 0; i < raw.size(); i++) {
            String r = ((String) raw.get(i)).trim();
            if (r.length() == 0) continue;
            String cp = canonicalPath(new File(r));
            if (!out.contains(cp)) out.add(cp);
        }
        return out;
    }

    private static String checkJdbcUrlAllowedRoots(String rawUrl, List allowedRoots) {
        if (allowedRoots == null || allowedRoots.isEmpty()) return null;
        String trimmed = rawUrl != null ? rawUrl.trim() : "";
        if (trimmed.length() == 0) {
            return "empty JDBC URL cannot be validated against allowed_roots";
        }
        String low = trimmed.toLowerCase(Locale.ENGLISH);
        List pathsToCheck = new ArrayList();

        if (low.startsWith("jdbc:sqlite:")) {
            String sub = trimmed.substring("jdbc:sqlite:".length()).trim();
            if (!extractSqliteTargetPaths(sub, pathsToCheck)) {
                return "SQLite URL path cannot be resolved inside allowed_roots: " + trimmed;
            }
        } else if (low.startsWith("jdbc:h2:")) {
            String sub = trimmed.substring("jdbc:h2:".length()).trim();
            int semi = sub.indexOf(';');
            String mainPart = (semi >= 0 ? sub.substring(0, semi) : sub).trim();
            String lowMain = mainPart.toLowerCase(Locale.ENGLISH);
            if (!lowMain.startsWith("mem:") && !lowMain.startsWith("tcp://") && !lowMain.startsWith("ssl://")) {
                String target = mainPart;
                if (lowMain.startsWith("file:")) {
                    target = mainPart.substring(5).trim();
                } else if (lowMain.startsWith("nio:") || lowMain.startsWith("zip:") || lowMain.startsWith("split:")
                    || lowMain.startsWith("async:") || lowMain.startsWith("retry:")) {
                    int col = mainPart.indexOf(':');
                    target = col >= 0 ? mainPart.substring(col + 1).trim() : "";
                    if (target.toLowerCase(Locale.ENGLISH).startsWith("file:")) {
                        target = target.substring(5).trim();
                    }
                }
                if (target.length() == 0 || target.startsWith("~")) {
                    return "H2 URL path cannot be resolved inside allowed_roots: " + trimmed;
                }
                pathsToCheck.add(target);
            }
        } else if (low.startsWith("jdbc:hsqldb:")) {
            String sub = trimmed.substring("jdbc:hsqldb:".length()).trim();
            int semi = sub.indexOf(';');
            String mainPart = (semi >= 0 ? sub.substring(0, semi) : sub).trim();
            String lowMain = mainPart.toLowerCase(Locale.ENGLISH);
            if (!lowMain.startsWith("mem:") && !lowMain.startsWith("hsql://") && !lowMain.startsWith("hsqls://")
                && !lowMain.startsWith("http://") && !lowMain.startsWith("https://")) {
                if (!lowMain.startsWith("file:")) {
                    return "HSQLDB URL path cannot be resolved inside allowed_roots: " + trimmed;
                }
                String target = mainPart.substring(5).trim();
                if (target.length() == 0 || target.startsWith("~")) {
                    return "HSQLDB URL path cannot be resolved inside allowed_roots: " + trimmed;
                }
                pathsToCheck.add(target);
            }
        } else if (low.startsWith("jdbc:derby:")) {
            String sub = trimmed.substring("jdbc:derby:".length()).trim();
            int semi = sub.indexOf(';');
            String mainPart = (semi >= 0 ? sub.substring(0, semi) : sub).trim();
            String lowMain = mainPart.toLowerCase(Locale.ENGLISH);
            if (!lowMain.startsWith("memory:") && !":memory:".equals(lowMain) && !lowMain.startsWith("//")) {
                if (lowMain.startsWith("jar:") || lowMain.startsWith("classpath:")) {
                    return "Derby URL path cannot be resolved inside allowed_roots: " + trimmed;
                }
                String target = lowMain.startsWith("directory:") ? mainPart.substring("directory:".length()).trim() : mainPart;
                if (target.length() == 0 || target.startsWith("~")) {
                    return "Derby URL path cannot be resolved inside allowed_roots: " + trimmed;
                }
                pathsToCheck.add(target);
            }
        } else if (low.startsWith("file:")) {
            if (!extractSqliteTargetPaths(trimmed, pathsToCheck)) {
                return "file URI cannot be resolved inside allowed_roots: " + trimmed;
            }
        } else if (low.startsWith("jdbc:")) {
            String rest = trimmed.substring(5);
            int col = rest.indexOf(':');
            if (col > 0) {
                String subproto = rest.substring(0, col).trim().toLowerCase(Locale.ENGLISH);
                String after = rest.substring(col + 1).trim().toLowerCase(Locale.ENGLISH);
                boolean isSingleSlash = after.startsWith("/") && !after.startsWith("//");
                boolean isTripleSlash = after.startsWith("///");
                boolean isFileSubproto = "ucanaccess".equals(subproto) || "duckdb".equals(subproto)
                    || "csv".equals(subproto) || "dbf".equals(subproto) || "xls".equals(subproto);
                if (after.startsWith("file:") || after.startsWith("directory:") || isSingleSlash || isTripleSlash
                    || after.startsWith("./") || after.startsWith("../") || after.indexOf("file:") >= 0
                    || (isFileSubproto && !after.startsWith("mem:") && !after.startsWith(":memory:"))) {
                    return "JDBC URL cannot be safely resolved inside allowed_roots: " + trimmed;
                }
            }
        }

        // Check query/semicolon file properties (e.g. attachDbFilename, sslrootcert, trustCertificateKeyStoreUrl)
        int qIdx = trimmed.indexOf('?');
        if (qIdx >= 0 && qIdx + 1 < trimmed.length()) {
            String[] qPairs = trimmed.substring(qIdx + 1).split("&");
            for (int i = 0; i < qPairs.length; i++) {
                int eq = qPairs[i].indexOf('=');
                if (eq <= 0) continue;
                String k = urlDecodeSafe(qPairs[i].substring(0, eq)).trim().toLowerCase(Locale.ENGLISH);
                String v = urlDecodeSafe(qPairs[i].substring(eq + 1)).trim();
                if (isFilePropKey(k) && v.length() > 0) {
                    if (v.toLowerCase(Locale.ENGLISH).startsWith("file:")) {
                        if (!extractSqliteTargetPaths(v, pathsToCheck)) {
                            return "URL property " + k + " cannot be resolved inside allowed_roots";
                        }
                    } else {
                        pathsToCheck.add(v);
                    }
                }
            }
        }
        int semiIdx = trimmed.indexOf(';');
        if (semiIdx >= 0 && semiIdx + 1 < trimmed.length()) {
            String semiTail = trimmed.substring(semiIdx + 1);
            String scriptErr = checkJdbcScriptAndFileSuffix(semiTail, pathsToCheck);
            if (scriptErr != null) {
                return scriptErr;
            }
            String[] sPairs = semiTail.split(";");
            for (int i = 0; i < sPairs.length; i++) {
                int eq = sPairs[i].indexOf('=');
                if (eq <= 0) continue;
                String k = sPairs[i].substring(0, eq).trim().toLowerCase(Locale.ENGLISH);
                String v = sPairs[i].substring(eq + 1).trim();
                if (v.length() == 0) continue;
                boolean isPathAttr = "attachdbfilename".equals(k) || "initial file name".equals(k) || "dbq".equals(k)
                    || "filename".equals(k) || "script".equals(k) || "createfrom".equals(k)
                    || "restorefrom".equals(k) || "rollforwardrecoveryfrom".equals(k)
                    || "backup".equals(k) || "trace_file".equals(k) || "log_file".equals(k)
                    || ("trace_level_file".equals(k) && !isDigitsOnly(v))
                    || isFilePropKey(k);
                if (isPathAttr) {
                    if (v.toLowerCase(Locale.ENGLISH).startsWith("file:")) {
                        if (!extractSqliteTargetPaths(v, pathsToCheck)) {
                            return "URL attribute " + k + " cannot be resolved inside allowed_roots";
                        }
                    } else {
                        pathsToCheck.add(v);
                    }
                }
            }
        }

        for (int i = 0; i < pathsToCheck.size(); i++) {
            String p = String.valueOf(pathsToCheck.get(i)).trim();
            if (p.length() == 0 || ":memory:".equalsIgnoreCase(p)) continue;
            if (!isPathUnderAllowedRoots(p, allowedRoots)) {
                return "borrowed DataSource file path \"" + p + "\" is outside site allowed_roots";
            }
        }
        return null;
    }

    private static boolean isDigitsOnly(String s) {
        if (s == null || s.length() == 0) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < '0' || c > '9') return false;
        }
        return true;
    }

    private static String checkJdbcScriptAndFileSuffix(String semiTail, List pathsToCheck) {
        if (semiTail == null || semiTail.length() == 0) return null;
        int matchedPaths = 0;
        Matcher m1 = H2_RUNSCRIPT_PAT.matcher(semiTail);
        while (m1.find()) {
            String p = firstMatcherGroup(m1, 3);
            if (!appendUrlOrFileTarget(p, pathsToCheck)) {
                return "JDBC INIT RUNSCRIPT target cannot be resolved inside allowed_roots";
            }
            matchedPaths++;
        }
        Matcher m2 = H2_SCRIPT_TO_PAT.matcher(semiTail);
        while (m2.find()) {
            String p = firstMatcherGroup(m2, 3);
            if (!appendUrlOrFileTarget(p, pathsToCheck)) {
                return "JDBC INIT SCRIPT/BACKUP target cannot be resolved inside allowed_roots";
            }
            matchedPaths++;
        }
        Matcher m3 = H2_FILE_READ_CALL_PAT.matcher(semiTail);
        while (m3.find()) {
            String p = firstMatcherGroup(m3, 2);
            if (!appendUrlOrFileTarget(p, pathsToCheck)) {
                return "JDBC file-access function target cannot be resolved inside allowed_roots";
            }
            matchedPaths++;
        }
        Matcher m4 = H2_FILE_WRITE_CALL_PAT.matcher(semiTail);
        while (m4.find()) {
            String p = firstMatcherGroup(m4, 2);
            if (!appendUrlOrFileTarget(p, pathsToCheck)) {
                return "JDBC FILE_WRITE target cannot be resolved inside allowed_roots";
            }
            matchedPaths++;
        }
        if (matchedPaths == 0 && H2_DANGEROUS_KW_PAT.matcher(semiTail).find()) {
            return "JDBC URL file script directive cannot be reliably resolved inside allowed_roots";
        }
        return null;
    }

    private static String firstMatcherGroup(Matcher m, int maxGroup) {
        for (int g = 1; g <= maxGroup; g++) {
            String val = m.group(g);
            if (val != null && val.trim().length() > 0) {
                return val.trim();
            }
        }
        return "";
    }

    private static boolean appendUrlOrFileTarget(String target, List pathsToCheck) {
        if (target == null || target.trim().length() == 0) return false;
        String t = target.trim();
        String low = t.toLowerCase(Locale.ENGLISH);
        if (low.startsWith("classpath:") || low.startsWith("http:") || low.startsWith("https:")
            || low.startsWith("ftp:") || low.startsWith("jar:") || low.startsWith("zip:")) {
            return false;
        }
        if (low.startsWith("file:")) {
            return extractSqliteTargetPaths(t, pathsToCheck);
        }
        pathsToCheck.add(t);
        return true;
    }

    private static boolean extractSqliteTargetPaths(String raw, List outPaths) {
        String val = raw != null ? raw.trim() : "";
        if (val.length() == 0) return false;
        String low = val.toLowerCase(Locale.ENGLISH);
        if (":memory:".equals(low)) return true;
        if (low.startsWith(":resource:")) return false;
        if (low.startsWith("file:")) {
            try {
                URI u = new URI(val);
                if (u.getHost() != null && u.getHost().length() > 0 && !"localhost".equalsIgnoreCase(u.getHost())) {
                    return false;
                }
                String target = u.getPath();
                if (target == null || target.length() == 0) {
                    target = u.getSchemeSpecificPart();
                    int q = target != null ? target.indexOf('?') : -1;
                    if (q >= 0) target = target.substring(0, q);
                }
                if (target == null) return false;
                target = target.trim();
                if (":memory:".equalsIgnoreCase(target)) return true;
                if (target.length() == 0) {
                    String qry = u.getRawQuery();
                    return qry != null && qry.toLowerCase(Locale.ENGLISH).indexOf("mode=memory") >= 0;
                }
                if (target.length() >= 3 && target.charAt(0) == '/' && target.charAt(2) == ':') {
                    target = target.substring(1);
                }
                outPaths.add(target);
                return true;
            } catch (Throwable ignored) {
                return false;
            }
        }
        int qIdx = val.indexOf('?');
        if (qIdx >= 0) val = val.substring(0, qIdx).trim();
        if (":memory:".equalsIgnoreCase(val)) return true;
        if (val.length() == 0) return false;
        outPaths.add(val);
        return true;
    }

    private static boolean isFilePropKey(String k) {
        return "sslrootcert".equals(k) || "sslcert".equals(k) || "sslkey".equals(k) || "sslca".equals(k)
            || "ssl_ca".equals(k) || "ssl_cert".equals(k) || "ssl_key".equals(k)
            || "ca_cert_path".equals(k) || "trustcertificatekeystoreurl".equals(k)
            || "clientcertificatekeystoreurl".equals(k) || "keystore".equals(k) || "truststore".equals(k);
    }

    private static boolean isPathUnderAllowedRoots(String candidatePath, List allowedRoots) {
        String normCand = canonicalPath(new File(candidatePath));
        boolean win = File.separatorChar == '\\';
        String cmpCand = win ? normCand.toLowerCase(Locale.ENGLISH) : normCand;
        for (int i = 0; i < allowedRoots.size(); i++) {
            String r = (String) allowedRoots.get(i);
            String cmpRoot = win ? r.toLowerCase(Locale.ENGLISH) : r;
            if (cmpCand.equals(cmpRoot)) return true;
            String prefix = cmpRoot.endsWith(File.separator) ? cmpRoot : (cmpRoot + File.separator);
            if (cmpCand.startsWith(prefix)) return true;
        }
        return false;
    }

    private static String stripUrlParams(String url) {
        if (url == null) return "";
        int q = url.indexOf('?');
        int s = url.indexOf(';');
        int cut = url.length();
        if (q >= 0 && q < cut) cut = q;
        if (s >= 0 && s < cut) cut = s;
        return url.substring(0, cut).trim();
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

    private static Object readObjField(Object target, String fieldName) {
        if (target == null) return null;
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

    private static Object readStaticObjField(Class cls, String fieldName) {
        if (cls == null) return null;
        try {
            Field f = cls.getDeclaredField(fieldName);
            f.setAccessible(true);
            return f.get(null);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String firstGetterValue(Object target, String[] methods) {
        for (int i = 0; i < methods.length; i++) {
            Object v = invokeNoArg(target, methods[i]);
            if (v != null) {
                String s = String.valueOf(v).trim();
                if (s.length() > 0) return s;
            }
        }
        return "";
    }

    private static String firstFieldValueStr(Object target, String[] fields) {
        for (int i = 0; i < fields.length; i++) {
            Object v = readObjField(target, fields[i]);
            if (v instanceof String) {
                String s = ((String) v).trim();
                if (s.length() > 0) return s;
            }
        }
        return "";
    }

    private static boolean implementsIface(Class cls, String targetIface) {
        if (cls == null) return false;
        Class cur = cls;
        while (cur != null) {
            if (targetIface.equals(cur.getName())) return true;
            Class[] ifaces = cur.getInterfaces();
            for (int i = 0; i < ifaces.length; i++) {
                if (implementsIface(ifaces[i], targetIface)) return true;
            }
            cur = cur.getSuperclass();
        }
        return false;
    }

    private static void addUniqueObjRef(List list, Object obj) {
        if (obj == null) return;
        for (int i = 0; i < list.size(); i++) {
            if (list.get(i) == obj) return;
        }
        list.add(obj);
    }

    private static String safeStrVal(Object v) {
        return v == null ? "" : String.valueOf(v);
    }

    private static String urlDecodeSafe(String s) {
        try {
            return URLDecoder.decode(s, "UTF-8");
        } catch (Throwable ignored) {
            return s;
        }
    }

    private static void restoreAutoCommitAfterExplicitTx(Connection conn, Object[] sess) {
        if (conn == null) return;
        if (sess != null && Boolean.TRUE.equals(sess[SESS_BORROWED]) && Boolean.TRUE.equals(sess[SESS_RO])) {
            try { conn.setAutoCommit(false); } catch (Throwable ignored) {}
            return;
        }
        try { conn.setAutoCommit(true); } catch (Throwable ignored) {}
    }

    private static void returnOpenedConnectionSafe(Object[] opened) {
        if (opened == null || !(opened[0] instanceof Connection)) return;
        Connection conn = (Connection) opened[0];
        boolean borrowed = opened.length > 7 && Boolean.TRUE.equals(opened[7]);
        Boolean origAc = opened.length > 8 ? (Boolean) opened[8] : null;
        Boolean origRo = opened.length > 9 ? (Boolean) opened[9] : null;
        Integer origIso = opened.length > 10 ? (Integer) opened[10] : null;
        returnConnectionSafe(conn, borrowed, false, origAc, origRo, origIso);
    }

    private static void returnConnectionSafe(Connection conn, boolean borrowed, boolean wasInTx,
                                             Boolean origAc, Boolean origRo, Integer origIso) {
        if (conn == null) return;
        if (!borrowed) {
            if (wasInTx) {
                try { conn.rollback(); } catch (Throwable ignored) {}
            }
            quietCloseConn(conn);
            return;
        }
        // Strict return sequence for borrowed DataSource connections:
        // 1) rollback active/uncommitted transaction -> 2) restore original connection attributes -> 3) close (return to pool)
        try {
            if (!conn.getAutoCommit()) {
                conn.rollback();
            } else if (wasInTx) {
                conn.rollback();
            }
        } catch (Throwable ignored) {
            if (wasInTx) {
                try { conn.rollback(); } catch (Throwable ignored2) {}
            }
        }
        if (origAc != null) {
            try {
                if (conn.getAutoCommit() != origAc.booleanValue()) {
                    conn.setAutoCommit(origAc.booleanValue());
                }
            } catch (Throwable ignored) {}
        }
        if (origRo != null) {
            try {
                if (conn.isReadOnly() != origRo.booleanValue()) {
                    conn.setReadOnly(origRo.booleanValue());
                }
            } catch (Throwable ignored) {}
        }
        if (origIso != null) {
            try {
                if (conn.getTransactionIsolation() != origIso.intValue()) {
                    conn.setTransactionIsolation(origIso.intValue());
                }
            } catch (Throwable ignored) {}
        }
        quietCloseConn(conn);
    }

    private static Object[] loadDriverInstance(String className, ClassLoader libsLoader, List runtimeLoaders, boolean preferContainer) {
        List loaders = new ArrayList();
        ClassLoader tccl = null;
        try { tccl = Thread.currentThread().getContextClassLoader(); } catch (Throwable ignored) {}
        ClassLoader selfCl = DbManagerPlugin.class.getClassLoader();
        ClassLoader sysCl = null;
        try { sysCl = ClassLoader.getSystemClassLoader(); } catch (Throwable ignored) {}

        if (!preferContainer && libsLoader != null) {
            addUniqueLoader(loaders, libsLoader);
        }
        addUniqueLoader(loaders, tccl);
        addUniqueLoader(loaders, selfCl);
        if (preferContainer && libsLoader != null) {
            addUniqueLoader(loaders, libsLoader);
        }
        if (runtimeLoaders != null) {
            for (int i = 0; i < runtimeLoaders.size(); i++) {
                addUniqueLoader(loaders, (ClassLoader) runtimeLoaders.get(i));
            }
        }
        addUniqueLoader(loaders, sysCl);

        Throwable firstErr = null;
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl == null) {
                continue;
            }
            synchronized (STATE_LOCK) {
                Map byClass = (Map) DRIVER_CACHE.get(cl);
                Object cached = byClass != null ? byClass.get(className) : null;
                if (cached instanceof Driver) {
                    return new Object[]{cached, null, cl};
                }
            }
            ClassLoader prevTccl = Thread.currentThread().getContextClassLoader();
            try {
                try { Thread.currentThread().setContextClassLoader(cl); } catch (Throwable ignored) {}
                Class cls = Class.forName(className, true, cl);
                if (!Driver.class.isAssignableFrom(cls)) {
                    continue;
                }
                Driver drv = (Driver) cls.newInstance();
                synchronized (STATE_LOCK) {
                    Map byClass = (Map) DRIVER_CACHE.get(cl);
                    if (byClass == null) {
                        byClass = new HashMap();
                        DRIVER_CACHE.put(cl, byClass);
                    }
                    byClass.put(className, drv);
                }
                return new Object[]{drv, null, cl};
            } catch (ClassNotFoundException cnfe) {
                if (firstErr == null) {
                    firstErr = cnfe;
                }
            } catch (Throwable t) {
                return new Object[]{null, t, cl};
            } finally {
                try { Thread.currentThread().setContextClassLoader(prevTccl); } catch (Throwable ignored) {}
            }
        }
        return new Object[]{null, firstErr, null};
    }

    private static void addUniqueLoader(List loaders, ClassLoader cl) {
        if (cl == null || loaders.size() >= 32) {
            return;
        }
        for (int i = 0; i < loaders.size(); i++) {
            if (loaders.get(i) == cl) {
                return;
            }
        }
        loaders.add(cl);
    }

    private static List collectRuntimeClassLoaders() {
        List loaders = new ArrayList(8);
        try {
            addUniqueLoader(loaders, Thread.currentThread().getContextClassLoader());
        } catch (Throwable ignored) {}
        try {
            addUniqueLoader(loaders, DbManagerPlugin.class.getClassLoader());
        } catch (Throwable ignored) {}
        // Discover Tomcat/Servlet webapp classloaders via MBeanServer reflection
        try {
            Class factoryCls = Class.forName("javax.management.MBeanServerFactory");
            Method findMethod = factoryCls.getMethod("findMBeanServer", new Class[]{String.class});
            List servers = (List) findMethod.invoke(null, new Object[]{null});
            if (servers != null) {
                Class objNameCls = Class.forName("javax.management.ObjectName");
                Object loaderPattern = objNameCls.getConstructor(new Class[]{String.class})
                    .newInstance(new Object[]{"*:type=Loader,*"});
                Object webModPattern = objNameCls.getConstructor(new Class[]{String.class})
                    .newInstance(new Object[]{"*:j2eeType=WebModule,*"});
                for (int si = 0; si < servers.size(); si++) {
                    Object mbs = servers.get(si);
                    if (mbs == null) continue;
                    Class mbsCls = mbs.getClass();
                    Method queryNames = mbsCls.getMethod("queryNames", new Class[]{objNameCls, Class.forName("javax.management.QueryExp")});
                    Method getAttr = mbsCls.getMethod("getAttribute", new Class[]{objNameCls, String.class});
                    try {
                        java.util.Set names = (java.util.Set) queryNames.invoke(mbs, new Object[]{loaderPattern, null});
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
                        java.util.Set names = (java.util.Set) queryNames.invoke(mbs, new Object[]{webModPattern, null});
                        if (names != null) {
                            for (Iterator it = names.iterator(); it.hasNext();) {
                                Object on = it.next();
                                try {
                                    Object ldr = getAttr.invoke(mbs, new Object[]{on, "loader"});
                                    if (ldr instanceof ClassLoader) {
                                        addUniqueLoader(loaders, (ClassLoader) ldr);
                                    } else if (ldr != null) {
                                        Method getCl = ldr.getClass().getMethod("getClassLoader", new Class[0]);
                                        Object cl = getCl.invoke(ldr, new Object[0]);
                                        if (cl instanceof ClassLoader) {
                                            addUniqueLoader(loaders, (ClassLoader) cl);
                                        }
                                    }
                                } catch (Throwable ignored) {}
                            }
                        }
                    } catch (Throwable ignored) {}
                }
            }
        } catch (Throwable ignored) {}
        // Discover context classloaders from active threads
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
        return loaders;
    }

    private static void collectServiceDriversFromLoaders(List loaders, List outDrivers, Map driverJarPaths) {
        if (loaders == null) {
            return;
        }
        Map seenUrls = new HashMap();
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (cl == null) {
                continue;
            }
            try {
                Enumeration urls = cl.getResources("META-INF/services/java.sql.Driver");
                while (urls != null && urls.hasMoreElements()) {
                    URL u = (URL) urls.nextElement();
                    if (u == null) continue;
                    String uKey = u.toExternalForm();
                    if (seenUrls.containsKey(uKey)) continue;
                    seenUrls.put(uKey, Boolean.TRUE);
                    String jarPath = extractJarPathFromUrl(u);
                    BufferedReader br = null;
                    try {
                        br = new BufferedReader(new InputStreamReader(u.openStream(), "UTF-8"));
                        String line;
                        while ((line = br.readLine()) != null) {
                            int hash = line.indexOf('#');
                            if (hash >= 0) {
                                line = line.substring(0, hash);
                            }
                            line = line.trim();
                            if (line.length() > 0) {
                                addUnique(outDrivers, line);
                                if (driverJarPaths != null && jarPath.length() > 0 && !driverJarPaths.containsKey(line)) {
                                    driverJarPaths.put(line, jarPath);
                                }
                            }
                        }
                    } catch (Throwable ignored) {
                    } finally {
                        quietCloseReader(br);
                    }
                }
            } catch (Throwable ignored) {}
        }
        try {
            Enumeration reg = DriverManager.getDrivers();
            while (reg != null && reg.hasMoreElements()) {
                Object d = reg.nextElement();
                if (d != null) {
                    String cname = d.getClass().getName();
                    addUnique(outDrivers, cname);
                    if (driverJarPaths != null && !driverJarPaths.containsKey(cname)) {
                        String jp = resolveClassJarPath(cname, d.getClass().getClassLoader());
                        if (jp.length() > 0) {
                            driverJarPaths.put(cname, jp);
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static String resolveClassJarPath(String className, ClassLoader cl) {
        if (className == null || className.length() == 0 || cl == null) {
            return "";
        }
        try {
            URL res = cl.getResource(className.replace('.', '/') + ".class");
            if (res == null) {
                return "";
            }
            return extractJarPathFromUrl(res);
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String extractJarPathFromUrl(URL u) {
        if (u == null) {
            return "";
        }
        String raw = u.toExternalForm();
        if (raw == null || raw.length() == 0) {
            return "";
        }
        String pathPart = raw;
        if (pathPart.startsWith("jar:")) {
            pathPart = pathPart.substring(4);
            int bang = pathPart.indexOf("!/");
            if (bang > 0) {
                pathPart = pathPart.substring(0, bang);
            }
        } else if (pathPart.startsWith("war:")) {
            pathPart = pathPart.substring(4);
            int sep = pathPart.indexOf("*/");
            if (sep > 0) {
                pathPart = pathPart.substring(0, sep);
            }
        }
        if (pathPart.startsWith("file:")) {
            try {
                File f = new File(new java.net.URI(pathPart));
                return canonicalPath(f);
            } catch (Throwable ignored) {
                String p = pathPart.substring(5);
                if (p.startsWith("//")) {
                    p = p.substring(2);
                }
                try {
                    p = java.net.URLDecoder.decode(p, "UTF-8");
                } catch (Throwable ignored2) {}
                return p;
            }
        }
        return "";
    }

    private static String findDriverJarInReports(List jarReports, String driverClass) {
        for (int i = 0; i < jarReports.size(); i++) {
            Map rep = (Map) jarReports.get(i);
            Map cm = (Map) rep.get("class_majors");
            if (cm != null && cm.containsKey(driverClass)) {
                Object p = rep.get("path");
                if (p != null) {
                    return String.valueOf(p);
                }
            }
            List svcs = (List) rep.get("services");
            if (svcs != null && svcs.contains(driverClass)) {
                Object p = rep.get("path");
                if (p != null) {
                    return String.valueOf(p);
                }
            }
        }
        return "";
    }

    private static List collectJarFiles(List rawLibs) {
        List out = new ArrayList();
        Map seen = new HashMap();
        for (int i = 0; i < rawLibs.size(); i++) {
            String raw = ((String) rawLibs.get(i)).trim();
            if (raw.length() == 0) {
                continue;
            }
            File f = new File(raw);
            if (!f.exists()) {
                continue;
            }
            if (f.isDirectory()) {
                addJarsFromDir(f, out, seen);
            } else if (f.isFile()) {
                if (raw.toLowerCase(Locale.ENGLISH).endsWith(".jar")) {
                    addJarFile(f, out, seen);
                    File parent = f.getParentFile();
                    if (parent != null && parent.isDirectory()) {
                        addJarsFromDir(parent, out, seen);
                    }
                }
            }
        }
        List sortedPaths = new ArrayList();
        Map byPath = new HashMap();
        for (int i = 0; i < out.size(); i++) {
            File jf = (File) out.get(i);
            String cp = canonicalPath(jf);
            sortedPaths.add(cp);
            byPath.put(cp, jf);
        }
        Collections.sort(sortedPaths);
        List sorted = new ArrayList(sortedPaths.size());
        for (int i = 0; i < sortedPaths.size(); i++) {
            sorted.add(byPath.get(sortedPaths.get(i)));
        }
        return sorted;
    }

    private static void addJarsFromDir(File dir, List out, Map seen) {
        File[] files = dir.listFiles();
        if (files == null) {
            return;
        }
        for (int i = 0; i < files.length; i++) {
            File child = files[i];
            if (child.isFile() && child.getName().toLowerCase(Locale.ENGLISH).endsWith(".jar")) {
                addJarFile(child, out, seen);
            }
        }
    }

    private static void addJarFile(File f, List out, Map seen) {
        String cp = canonicalPath(f);
        if (!seen.containsKey(cp)) {
            seen.put(cp, Boolean.TRUE);
            out.add(f);
        }
    }

    private static String canonicalPath(File f) {
        try {
            return f.getCanonicalPath();
        } catch (Throwable ignored) {
            return f.getAbsolutePath();
        }
    }

    private static URLClassLoader getOrCreateClassLoader(List jarFiles) throws Exception {
        ClassLoader parent = Thread.currentThread().getContextClassLoader();
        if (parent == null) {
            parent = DbManagerPlugin.class.getClassLoader();
        }
        StringBuilder fp = new StringBuilder(256);
        fp.append(System.identityHashCode(parent)).append(':')
            .append(parent != null ? parent.getClass().getName() : "null").append('#');
        URL[] urls = new URL[jarFiles.size()];
        List paths = new ArrayList(jarFiles.size());
        for (int i = 0; i < jarFiles.size(); i++) {
            File f = (File) jarFiles.get(i);
            String cp = canonicalPath(f);
            paths.add(cp);
            if (i > 0) {
                fp.append('|');
            }
            fp.append(cp).append(':').append(f.length()).append(':').append(f.lastModified());
            urls[i] = f.toURI().toURL();
        }
        String key = fp.toString();
        URLClassLoader ucl;
        List evictedLoaders = null;
        synchronized (STATE_LOCK) {
            Object[] entry = (Object[]) LOADER_CACHE.get(key);
            if (entry != null && entry[2] == parent) {
                return (URLClassLoader) entry[0];
            }
            while (LOADER_CACHE.size() >= MAX_LOADER_CACHE) {
                Iterator it = LOADER_CACHE.entrySet().iterator();
                if (!it.hasNext()) {
                    break;
                }
                Map.Entry oldest = (Map.Entry) it.next();
                Object[] oldEntry = (Object[]) oldest.getValue();
                it.remove();
                if (oldEntry != null && oldEntry[0] instanceof ClassLoader) {
                    ClassLoader oldLoader = (ClassLoader) oldEntry[0];
                    DRIVER_CACHE.remove(oldLoader);
                    if (!isLoaderReferencedByActiveSessionLocked(oldLoader)) {
                        if (evictedLoaders == null) {
                            evictedLoaders = new ArrayList();
                        }
                        evictedLoaders.add(oldLoader);
                    }
                }
            }
            ucl = new URLClassLoader(urls, parent);
            LOADER_CACHE.put(key, new Object[]{ucl, paths, parent});
        }
        if (evictedLoaders != null) {
            for (int i = 0; i < evictedLoaders.size(); i++) {
                closeEvictedClassLoader((ClassLoader) evictedLoaders.get(i));
            }
        }
        return ucl;
    }

    private static ClassLoader getOrCreateDriverClassLoader(List jarFiles, List memJarRecs) throws Exception {
        if (memJarRecs == null || memJarRecs.isEmpty()) {
            if (jarFiles == null || jarFiles.isEmpty()) {
                return null;
            }
            return getOrCreateClassLoader(jarFiles);
        }
        ClassLoader parent = Thread.currentThread().getContextClassLoader();
        if (parent == null) {
            parent = DbManagerPlugin.class.getClassLoader();
        }
        ClassLoader baseParent = (jarFiles != null && !jarFiles.isEmpty()) ? getOrCreateClassLoader(jarFiles) : parent;
        StringBuilder fp = new StringBuilder(256);
        fp.append("mem#").append(System.identityHashCode(baseParent)).append(':')
            .append(baseParent != null ? baseParent.getClass().getName() : "null").append('#');
        for (int i = 0; i < memJarRecs.size(); i++) {
            Object[] rec = (Object[]) memJarRecs.get(i);
            if (i > 0) {
                fp.append('|');
            }
            fp.append(String.valueOf(rec[MEM_SHA]));
        }
        String key = fp.toString();
        ClassLoader loader;
        List evictedLoaders = null;
        synchronized (STATE_LOCK) {
            Object[] entry = (Object[]) LOADER_CACHE.get(key);
            if (entry != null && entry[2] == baseParent && entry[0] instanceof ClassLoader) {
                return (ClassLoader) entry[0];
            }
            while (LOADER_CACHE.size() >= MAX_LOADER_CACHE) {
                Iterator it = LOADER_CACHE.entrySet().iterator();
                if (!it.hasNext()) {
                    break;
                }
                Map.Entry oldest = (Map.Entry) it.next();
                Object[] oldEntry = (Object[]) oldest.getValue();
                it.remove();
                if (oldEntry != null && oldEntry[0] instanceof ClassLoader) {
                    ClassLoader oldLoader = (ClassLoader) oldEntry[0];
                    DRIVER_CACHE.remove(oldLoader);
                    if (!isLoaderReferencedByActiveSessionLocked(oldLoader)) {
                        if (evictedLoaders == null) {
                            evictedLoaders = new ArrayList();
                        }
                        evictedLoaders.add(oldLoader);
                    }
                }
            }
            Map mergedClasses = new LinkedHashMap();
            Map mergedResources = new LinkedHashMap();
            List shas = new ArrayList(memJarRecs.size());
            for (int i = 0; i < memJarRecs.size(); i++) {
                Object[] rec = (Object[]) memJarRecs.get(i);
                shas.add(rec[MEM_SHA]);
                Map clsMap = (Map) rec[MEM_CLASSES];
                if (clsMap != null) {
                    for (Iterator it = clsMap.entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        if (!mergedClasses.containsKey(e.getKey())) {
                            mergedClasses.put(e.getKey(), e.getValue());
                        }
                    }
                }
                Map resMap = (Map) rec[MEM_RESOURCES];
                if (resMap != null) {
                    for (Iterator it = resMap.entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        if (!mergedResources.containsKey(e.getKey())) {
                            mergedResources.put(e.getKey(), e.getValue());
                        }
                    }
                }
            }
            loader = new DbManagerPlugin(baseParent, mergedClasses, mergedResources);
            LOADER_CACHE.put(key, new Object[]{loader, shas, baseParent});
        }
        if (evictedLoaders != null) {
            for (int i = 0; i < evictedLoaders.size(); i++) {
                closeEvictedClassLoader((ClassLoader) evictedLoaders.get(i));
            }
        }
        return loader;
    }

    private static void closeEvictedClassLoader(ClassLoader oldLoader) {
        if (oldLoader == null) {
            return;
        }
        deregisterOwnedDrivers(oldLoader);
        shutdownOwnedDriverThreads(oldLoader);
        if (oldLoader instanceof URLClassLoader) {
            try {
                Method closeMethod = URLClassLoader.class.getMethod("close", new Class[0]);
                closeMethod.invoke(oldLoader, new Object[0]);
            } catch (Throwable ignored) {
            }
        }
    }

    private static Map extractMemJarLabels(Map primary, Map fallback) {
        Map out = new LinkedHashMap();
        Map m = argMap(primary, "mem_jar_labels");
        if (m == null && fallback != null) {
            m = argMap(fallback, "mem_jar_labels");
        }
        if (m != null) {
            for (Iterator it = m.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                if (e.getKey() != null && e.getValue() != null) {
                    out.put(valToStr(e.getKey()).trim().toLowerCase(Locale.ENGLISH), valToStr(e.getValue()).trim());
                }
            }
        }
        return out;
    }

    private static List resolveMemJarRecords(Map primary, Map fallback, int jvmMajor, List outMissingShas) {
        List out = new ArrayList();
        Map seenShas = new HashMap();
        Object rawShas = primary != null ? primary.get("mem_jar_shas") : null;
        if (rawShas == null && fallback != null) {
            rawShas = fallback.get("mem_jar_shas");
        }
        List shaList = new ArrayList();
        if (rawShas instanceof List) {
            List raw = (List) rawShas;
            for (int i = 0; i < raw.size(); i++) {
                String s = valToStr(raw.get(i)).trim().toLowerCase(Locale.ENGLISH);
                if (s.length() > 0) {
                    shaList.add(s);
                }
            }
        } else if (rawShas instanceof String || rawShas instanceof byte[]) {
            String[] parts = valToStr(rawShas).split("[,\\r\\n]+");
            for (int i = 0; i < parts.length; i++) {
                String s = parts[i].trim().toLowerCase(Locale.ENGLISH);
                if (s.length() > 0) {
                    shaList.add(s);
                }
            }
        }

        Object rawJars = primary != null ? primary.get("mem_jars") : null;
        if (rawJars == null && fallback != null) {
            rawJars = fallback.get("mem_jars");
        }
        if (rawJars instanceof Map) {
            Map m = (Map) rawJars;
            for (Iterator it = m.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String label = e.getKey() != null ? valToStr(e.getKey()).trim() : "memory.jar";
                byte[] jarBytes = extractRawBytes(e.getValue());
                if (jarBytes != null && jarBytes.length > 0) {
                    Object[] rec = parseOrCacheMemJar(label, jarBytes, jvmMajor);
                    String sha = (String) rec[MEM_SHA];
                    if (sha.length() == 0 || !seenShas.containsKey(sha)) {
                        if (sha.length() > 0) seenShas.put(sha, Boolean.TRUE);
                        out.add(rec);
                    }
                }
            }
        } else if (rawJars instanceof List) {
            List list = (List) rawJars;
            for (int i = 0; i < list.size(); i++) {
                Object item = list.get(i);
                String label = "memory-" + i + ".jar";
                byte[] jarBytes = null;
                if (item instanceof Map) {
                    Map im = (Map) item;
                    label = firstNonEmpty(argStr(im, "label", ""), argStr(im, "id", ""), argStr(im, "path", ""));
                    if (label.length() == 0) label = "memory-" + i + ".jar";
                    Object bv = im.get("bytes");
                    if (bv == null) bv = im.get("jar_bytes");
                    if (bv == null) bv = im.get("data");
                    jarBytes = extractRawBytes(bv);
                } else {
                    jarBytes = extractRawBytes(item);
                }
                if (jarBytes != null && jarBytes.length > 0) {
                    Object[] rec = parseOrCacheMemJar(label, jarBytes, jvmMajor);
                    String sha = (String) rec[MEM_SHA];
                    if (sha.length() == 0 || !seenShas.containsKey(sha)) {
                        if (sha.length() > 0) seenShas.put(sha, Boolean.TRUE);
                        out.add(rec);
                    }
                }
            }
        }

        for (int i = 0; i < shaList.size(); i++) {
            String sha = (String) shaList.get(i);
            if (seenShas.containsKey(sha)) {
                continue;
            }
            Object[] cached;
            synchronized (STATE_LOCK) {
                cached = (Object[]) MEM_JAR_CACHE.get(sha);
            }
            if (cached == null) {
                if (outMissingShas != null) {
                    outMissingShas.add(sha);
                }
            } else {
                seenShas.put(sha, Boolean.TRUE);
                out.add(cached);
            }
        }
        return out;
    }

    private static byte[] extractRawBytes(Object val) {
        if (val == null) {
            return null;
        }
        if (val instanceof byte[]) {
            return (byte[]) val;
        }
        if (val instanceof String) {
            String s = ((String) val).trim();
            if (s.length() > 0) {
                return base64Decode(s);
            }
        }
        return null;
    }

    private static Object[] parseOrCacheMemJar(String label, byte[] rawBytes, int jvmMajor) {
        String effLabel = (label != null && label.trim().length() > 0) ? label.trim() : "memory.jar";
        String sha = sha256HexBytes(rawBytes);
        if (sha.length() > 0) {
            synchronized (STATE_LOCK) {
                Object[] cached = (Object[]) MEM_JAR_CACHE.get(sha);
                if (cached != null) {
                    return cached;
                }
            }
        }

        String manifestVer = "";
        boolean multiRelease = false;
        List services = new ArrayList();
        Map allClassMajors = new LinkedHashMap();
        Map classesMap = new LinkedHashMap();
        Map resourcesMap = new LinkedHashMap();
        List errors = new ArrayList();

        if (rawBytes == null || rawBytes.length == 0) {
            errors.add("empty memory jar bytes");
        } else if (rawBytes.length > MAX_MEM_JAR_BYTES) {
            errors.add("memory jar exceeds 16 MiB limit (" + rawBytes.length + " bytes)");
        } else {
            int jvmFeature = jvmMajor >= 53 ? (jvmMajor - 44) : 8;
            Map versionedClasses = new LinkedHashMap();
            Map versionedSelectedVer = new HashMap();
            ZipInputStream zis = null;
            try {
                zis = new ZipInputStream(new ByteArrayInputStream(rawBytes));
                ZipEntry ze;
                int entryCount = 0;
                long totalUncomp = 0L;
                byte[] copyBuf = new byte[8192];
                while ((ze = zis.getNextEntry()) != null) {
                    entryCount++;
                    if (entryCount > MAX_MEM_JAR_ENTRIES) {
                        errors.add("memory jar entry count exceeds limit of " + MAX_MEM_JAR_ENTRIES);
                        break;
                    }
                    if (ze.isDirectory()) {
                        continue;
                    }
                    String name = ze.getName();
                    if (name == null) {
                        continue;
                    }
                    while (name.startsWith("/")) {
                        name = name.substring(1);
                    }
                    if (name.length() == 0) {
                        continue;
                    }
                    ByteArrayOutputStream entryOut = new ByteArrayOutputStream();
                    int n;
                    while ((n = zis.read(copyBuf)) > 0) {
                        totalUncomp += (long) n;
                        if (totalUncomp > MAX_MEM_JAR_UNCOMP_BYTES) {
                            errors.add("memory jar uncompressed size exceeds 64 MiB limit");
                            break;
                        }
                        entryOut.write(copyBuf, 0, n);
                    }
                    if (!errors.isEmpty()) {
                        break;
                    }
                    byte[] entryBytes = entryOut.toByteArray();
                    if ("META-INF/MANIFEST.MF".equalsIgnoreCase(name)) {
                        resourcesMap.put(name, entryBytes);
                        try {
                            Manifest mf = new Manifest(new ByteArrayInputStream(entryBytes));
                            Attributes attr = mf.getMainAttributes();
                            if (attr != null) {
                                manifestVer = firstNonEmpty(
                                    attr.getValue("Implementation-Version"),
                                    attr.getValue("Bundle-Version"),
                                    attr.getValue("Specification-Version"));
                                if ("true".equalsIgnoreCase(String.valueOf(attr.getValue("Multi-Release")).trim())) {
                                    multiRelease = true;
                                }
                            }
                        } catch (Throwable ignored) {}
                    } else if ("META-INF/services/java.sql.Driver".equals(name)) {
                        resourcesMap.put(name, entryBytes);
                        BufferedReader br = null;
                        try {
                            br = new BufferedReader(new InputStreamReader(new ByteArrayInputStream(entryBytes), "UTF-8"));
                            String line;
                            while ((line = br.readLine()) != null) {
                                int hash = line.indexOf('#');
                                if (hash >= 0) {
                                    line = line.substring(0, hash);
                                }
                                line = line.trim();
                                if (line.length() > 0) {
                                    addUnique(services, line);
                                }
                            }
                        } catch (Throwable t) {
                            errors.add("failed to read driver service file: " + formatThrowable(t));
                        } finally {
                            quietCloseReader(br);
                        }
                    } else if (name.startsWith("META-INF/versions/")) {
                        if (name.endsWith(".class") && !name.endsWith("module-info.class") && !name.endsWith("package-info.class")) {
                            String rest = name.substring("META-INF/versions/".length());
                            int slash = rest.indexOf('/');
                            if (slash > 0 && slash + 1 < rest.length()) {
                                int ver = -1;
                                try {
                                    ver = Integer.parseInt(rest.substring(0, slash));
                                } catch (Throwable ignored) {}
                                if (ver >= 9 && ver <= jvmFeature) {
                                    String rel = rest.substring(slash + 1);
                                    String clsName = rel.substring(0, rel.length() - 6).replace('/', '.');
                                    Integer prevVer = (Integer) versionedSelectedVer.get(clsName);
                                    if (prevVer == null || ver > prevVer.intValue()) {
                                        versionedSelectedVer.put(clsName, new Integer(ver));
                                        versionedClasses.put(clsName, entryBytes);
                                    }
                                }
                            }
                        }
                    } else if (name.endsWith(".class")) {
                        resourcesMap.put(name, entryBytes);
                        if (!name.endsWith("module-info.class") && !name.endsWith("package-info.class")) {
                            String clsName = name.substring(0, name.length() - 6).replace('/', '.');
                            classesMap.put(clsName, entryBytes);
                            int maj = readClassMajorFromBytes(entryBytes);
                            if (maj > 0) {
                                allClassMajors.put(clsName, new Integer(maj));
                            }
                        }
                    } else {
                        resourcesMap.put(name, entryBytes);
                    }
                }
                if (multiRelease && !versionedClasses.isEmpty()) {
                    for (Iterator it = versionedClasses.entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        String clsName = (String) e.getKey();
                        byte[] vBytes = (byte[]) e.getValue();
                        classesMap.put(clsName, vBytes);
                        resourcesMap.put(clsName.replace('.', '/') + ".class", vBytes);
                        int maj = readClassMajorFromBytes(vBytes);
                        if (maj > 0) {
                            allClassMajors.put(clsName, new Integer(maj));
                        }
                    }
                }
            } catch (Throwable t) {
                errors.add("failed to parse memory jar: " + formatThrowable(t));
            } finally {
                quietCloseStream(zis);
            }
        }

        Object[] rec = new Object[MEM_SIZE_FIELDS];
        rec[MEM_SHA] = sha;
        rec[MEM_LABEL] = effLabel;
        rec[MEM_SIZE] = new Long(rawBytes != null ? (long) rawBytes.length : 0L);
        rec[MEM_MANIFEST_VER] = manifestVer;
        rec[MEM_SERVICES] = services;
        rec[MEM_CLASS_MAJORS] = allClassMajors;
        rec[MEM_CLASSES] = classesMap;
        rec[MEM_RESOURCES] = resourcesMap;
        rec[MEM_ERRORS] = errors;

        if (sha.length() > 0 && errors.isEmpty() && !classesMap.isEmpty()) {
            synchronized (STATE_LOCK) {
                while (MEM_JAR_CACHE.size() >= MAX_LOADER_CACHE) {
                    Iterator it = MEM_JAR_CACHE.entrySet().iterator();
                    if (!it.hasNext()) {
                        break;
                    }
                    it.next();
                    it.remove();
                }
                MEM_JAR_CACHE.put(sha, rec);
            }
        }
        return rec;
    }

    private static Map inspectMemJarRecord(Object[] rec, List extraClasses, int jvmMajor, String labelOverride) {
        Map rep = new LinkedHashMap();
        String path = (labelOverride != null && labelOverride.length() > 0) ? labelOverride : String.valueOf(rec[MEM_LABEL]);
        rep.put("path", path);
        rep.put("size", rec[MEM_SIZE]);
        rep.put("manifest_version", rec[MEM_MANIFEST_VER]);
        List services = (List) rec[MEM_SERVICES];
        Map allMajors = (Map) rec[MEM_CLASS_MAJORS];
        List baseErrors = (List) rec[MEM_ERRORS];

        List errors = new ArrayList();
        if (baseErrors != null) {
            for (int i = 0; i < baseErrors.size(); i++) {
                errors.add(baseErrors.get(i));
            }
        }
        boolean compatible = errors.isEmpty();

        List toCheck = new ArrayList();
        if (services != null) {
            for (int i = 0; i < services.size(); i++) {
                addUnique(toCheck, (String) services.get(i));
            }
        }
        if (extraClasses != null) {
            for (int i = 0; i < extraClasses.size(); i++) {
                addUnique(toCheck, (String) extraClasses.get(i));
            }
        }

        Map classMajors = new LinkedHashMap();
        if (allMajors != null) {
            for (int i = 0; i < toCheck.size(); i++) {
                String clsName = (String) toCheck.get(i);
                Integer maj = (Integer) allMajors.get(clsName);
                if (maj != null) {
                    classMajors.put(clsName, maj);
                    if (maj.intValue() > jvmMajor) {
                        compatible = false;
                        errors.add(clsName + " bytecode major " + maj.intValue() + " > JVM " + jvmMajor);
                    }
                }
            }
            if (classMajors.isEmpty() && !allMajors.isEmpty()) {
                Iterator it = allMajors.entrySet().iterator();
                if (it.hasNext()) {
                    Map.Entry first = (Map.Entry) it.next();
                    Integer maj = (Integer) first.getValue();
                    classMajors.put(first.getKey(), maj);
                    if (maj != null && maj.intValue() > jvmMajor) {
                        compatible = false;
                        errors.add(first.getKey() + " bytecode major " + maj.intValue() + " > JVM " + jvmMajor);
                    }
                }
            }
        }

        rep.put("services", services != null ? new ArrayList(services) : new ArrayList());
        rep.put("class_majors", classMajors);
        rep.put("compatible", Boolean.valueOf(compatible));
        rep.put("errors", errors);
        return rep;
    }

    private static int readClassMajorFromBytes(byte[] b) {
        if (b == null || b.length < 8) {
            return -1;
        }
        if ((b[0] & 0xFF) != 0xCA || (b[1] & 0xFF) != 0xFE
            || (b[2] & 0xFF) != 0xBA || (b[3] & 0xFF) != 0xBE) {
            return -1;
        }
        return ((b[6] & 0xFF) << 8) | (b[7] & 0xFF);
    }

    private static String sha256HexBytes(byte[] raw) {
        if (raw == null) {
            return "";
        }
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            byte[] digest = md.digest(raw);
            StringBuilder sb = new StringBuilder(digest.length * 2);
            for (int i = 0; i < digest.length; i++) {
                int v = digest[i] & 0xFF;
                sb.append(hexDigit((v >> 4) & 0xF));
                sb.append(hexDigit(v & 0xF));
            }
            return sb.toString();
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static boolean isLoaderReferencedByActiveSessionLocked(ClassLoader loader) {
        if (loader == null) {
            return false;
        }
        for (Iterator it = SESSIONS.values().iterator(); it.hasNext();) {
            Object[] s = (Object[]) it.next();
            if (s != null && s[SESS_LOADER] == loader) {
                return true;
            }
        }
        return false;
    }

    private static void deregisterOwnedDrivers(ClassLoader loader) {
        if (loader == null) {
            return;
        }
        try {
            List toDereg = new ArrayList();
            Enumeration en = DriverManager.getDrivers();
            while (en != null && en.hasMoreElements()) {
                Object d = en.nextElement();
                if (d instanceof Driver && d.getClass().getClassLoader() == loader) {
                    toDereg.add(d);
                }
            }
            for (int i = 0; i < toDereg.size(); i++) {
                try {
                    DriverManager.deregisterDriver((Driver) toDereg.get(i));
                } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}
    }

    private static Map inspectJar(File jarFile, List extraClasses, int jvmMajor) {
        Map rep = new LinkedHashMap();
        rep.put("path", canonicalPath(jarFile));
        rep.put("size", new Long(jarFile.length()));
        String manifestVer = "";
        List services = new ArrayList();
        Map classMajors = new LinkedHashMap();
        List errors = new ArrayList();
        boolean compatible = true;

        ZipFile zf = null;
        try {
            zf = new ZipFile(jarFile);
            ZipEntry mfEntry = zf.getEntry("META-INF/MANIFEST.MF");
            if (mfEntry != null) {
                InputStream mfIn = null;
                try {
                    mfIn = zf.getInputStream(mfEntry);
                    Manifest mf = new Manifest(mfIn);
                    Attributes attr = mf.getMainAttributes();
                    if (attr != null) {
                        manifestVer = firstNonEmpty(
                            attr.getValue("Implementation-Version"),
                            attr.getValue("Bundle-Version"),
                            attr.getValue("Specification-Version"));
                    }
                } catch (Throwable ignored) {
                } finally {
                    quietCloseStream(mfIn);
                }
            }

            ZipEntry svcEntry = zf.getEntry("META-INF/services/java.sql.Driver");
            if (svcEntry != null) {
                BufferedReader br = null;
                try {
                    br = new BufferedReader(new InputStreamReader(zf.getInputStream(svcEntry), "UTF-8"));
                    String line;
                    while ((line = br.readLine()) != null) {
                        int hash = line.indexOf('#');
                        if (hash >= 0) {
                            line = line.substring(0, hash);
                        }
                        line = line.trim();
                        if (line.length() > 0) {
                            addUnique(services, line);
                        }
                    }
                } catch (Throwable t) {
                    errors.add("failed to read driver service file: " + formatThrowable(t));
                } finally {
                    quietCloseReader(br);
                }
            }

            List toCheck = new ArrayList();
            for (int i = 0; i < services.size(); i++) {
                addUnique(toCheck, (String) services.get(i));
            }
            if (extraClasses != null) {
                for (int i = 0; i < extraClasses.size(); i++) {
                    addUnique(toCheck, (String) extraClasses.get(i));
                }
            }

            for (int i = 0; i < toCheck.size(); i++) {
                String clsName = (String) toCheck.get(i);
                String entryName = clsName.replace('.', '/') + ".class";
                if (entryName.startsWith("META-INF/versions/")) {
                    continue;
                }
                ZipEntry ce = zf.getEntry(entryName);
                if (ce != null && !ce.isDirectory()) {
                    int maj = readClassMajorFromZip(zf, ce);
                    if (maj > 0) {
                        classMajors.put(clsName, new Integer(maj));
                        if (maj > jvmMajor) {
                            compatible = false;
                            errors.add(clsName + " bytecode major " + maj + " > JVM " + jvmMajor);
                        }
                    }
                }
            }

            if (classMajors.isEmpty()) {
                Enumeration en = zf.entries();
                while (en.hasMoreElements()) {
                    ZipEntry ze = (ZipEntry) en.nextElement();
                    String zn = ze.getName();
                    if (ze.isDirectory() || !zn.endsWith(".class") || zn.startsWith("META-INF/versions/")
                        || zn.endsWith("module-info.class") || zn.endsWith("package-info.class")) {
                        continue;
                    }
                    int maj = readClassMajorFromZip(zf, ze);
                    if (maj > 0) {
                        String cname = zn.substring(0, zn.length() - 6).replace('/', '.');
                        classMajors.put(cname, new Integer(maj));
                        if (maj > jvmMajor) {
                            compatible = false;
                            errors.add(cname + " bytecode major " + maj + " > JVM " + jvmMajor);
                        }
                        break;
                    }
                }
            }
        } catch (Throwable t) {
            compatible = false;
            errors.add("failed to open jar: " + formatThrowable(t));
        } finally {
            if (zf != null) {
                try { zf.close(); } catch (Throwable ignored) {}
            }
        }

        rep.put("manifest_version", manifestVer);
        rep.put("services", services);
        rep.put("class_majors", classMajors);
        rep.put("compatible", Boolean.valueOf(compatible));
        rep.put("errors", errors);
        return rep;
    }

    private static int readClassMajorFromZip(ZipFile zf, ZipEntry ce) {
        InputStream in = null;
        try {
            in = zf.getInputStream(ce);
            byte[] hdr = new byte[8];
            int off = 0;
            while (off < 8) {
                int n = in.read(hdr, off, 8 - off);
                if (n <= 0) {
                    return -1;
                }
                off += n;
            }
            if ((hdr[0] & 0xFF) != 0xCA || (hdr[1] & 0xFF) != 0xFE
                || (hdr[2] & 0xFF) != 0xBA || (hdr[3] & 0xFF) != 0xBE) {
                return -1;
            }
            return ((hdr[6] & 0xFF) << 8) | (hdr[7] & 0xFF);
        } catch (Throwable ignored) {
            return -1;
        } finally {
            quietCloseStream(in);
        }
    }

    private static int findDriverMajorInReports(List jarReports, String driverClass) {
        for (int i = 0; i < jarReports.size(); i++) {
            Map rep = (Map) jarReports.get(i);
            Map cm = (Map) rep.get("class_majors");
            if (cm != null && cm.containsKey(driverClass)) {
                return ((Integer) cm.get(driverClass)).intValue();
            }
        }
        return -1;
    }

    private static boolean canLoadClass(String name, ClassLoader cl) {
        if (cl == null) {
            return false;
        }
        try {
            Class.forName(name, false, cl);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String[] engineDriverCandidates(String engine) {
        if ("mysql".equals(engine) || "gaussdb_mysql".equals(engine)) {
            return new String[]{"com.mysql.cj.jdbc.Driver", "com.mysql.jdbc.Driver"};
        }
        if ("mariadb".equals(engine)) {
            return new String[]{"org.mariadb.jdbc.Driver", "com.mysql.cj.jdbc.Driver", "com.mysql.jdbc.Driver"};
        }
        if ("postgresql".equals(engine)) {
            return new String[]{"org.postgresql.Driver"};
        }
        if ("oracle".equals(engine)) {
            return new String[]{"oracle.jdbc.OracleDriver", "oracle.jdbc.driver.OracleDriver"};
        }
        if ("dm".equals(engine)) {
            return new String[]{"dm.jdbc.driver.DmDriver"};
        }
        if ("opengauss".equals(engine)) {
            return new String[]{"org.opengauss.Driver", "org.postgresql.Driver"};
        }
        if ("gaussdb".equals(engine)) {
            return new String[]{"com.huawei.gaussdb.jdbc.Driver", "com.huawei.gauss200.jdbc.Driver", "org.opengauss.Driver", "org.postgresql.Driver"};
        }
        if ("sqlite".equals(engine)) {
            return new String[]{"org.sqlite.JDBC"};
        }
        if ("kingbase".equals(engine)) {
            return new String[]{"com.kingbase8.Driver", "com.kingbase.Driver"};
        }
        if ("sqlserver".equals(engine)) {
            return new String[]{"com.microsoft.sqlserver.jdbc.SQLServerDriver"};
        }
        if ("generic".equals(engine)) {
            return allKnownDrivers();
        }
        return new String[0];
    }

    private static String[] allKnownDrivers() {
        return new String[]{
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
    }

    private static void configureStatement(Statement stmt, int timeoutMs, int maxRows, boolean statefulCursor) {
        if (timeoutMs > 0) {
            int sec = (timeoutMs + 999) / 1000;
            try { stmt.setQueryTimeout(sec); } catch (Throwable ignored) {}
        }
        if (statefulCursor) {
            try { stmt.setFetchSize(256); } catch (Throwable ignored) {}
        } else if (maxRows > 0 && maxRows < MAX_MAX_ROWS) {
            try { stmt.setMaxRows(maxRows + 1); } catch (Throwable ignored) {}
        }
    }

    private static void bindParams(PreparedStatement ps, List params) throws Exception {
        for (int i = 0; i < params.size(); i++) {
            int idx = i + 1;
            Object raw = params.get(i);
            if (!(raw instanceof Map)) {
                if (raw == null) {
                    setNullSafe(ps, idx);
                } else {
                    ps.setString(idx, valToStr(raw));
                }
                continue;
            }
            Map pm = (Map) raw;
            String kind = argStr(pm, "k", "text").trim().toLowerCase(Locale.ENGLISH);
            Object val = pm.get("v");
            if ("null".equals(kind) || val == null) {
                setNullSafe(ps, idx);
            } else if ("int".equals(kind)) {
                String s = valToStr(val).trim();
                try {
                    ps.setLong(idx, Long.parseLong(s));
                } catch (NumberFormatException nfe) {
                    ps.setBigDecimal(idx, new BigDecimal(s));
                }
            } else if ("float".equals(kind)) {
                ps.setDouble(idx, Double.parseDouble(valToStr(val).trim()));
            } else if ("decimal".equals(kind)) {
                ps.setBigDecimal(idx, new BigDecimal(valToStr(val).trim()));
            } else if ("bool".equals(kind)) {
                ps.setBoolean(idx, toBool(val, false));
            } else if ("binary".equals(kind)) {
                byte[] bytes;
                if (val instanceof byte[]) {
                    bytes = (byte[]) val;
                } else if (val instanceof Map) {
                    bytes = base64Decode(argStr((Map) val, "$bin", ""));
                } else {
                    bytes = base64Decode(valToStr(val));
                }
                ps.setBytes(idx, bytes);
            } else if ("date".equals(kind)) {
                String s = valToStr(val).trim();
                try {
                    ps.setDate(idx, Date.valueOf(s));
                } catch (Throwable ignored) {
                    ps.setString(idx, s);
                }
            } else if ("time".equals(kind)) {
                String s = valToStr(val).trim();
                try {
                    ps.setTime(idx, Time.valueOf(s));
                } catch (Throwable ignored) {
                    ps.setString(idx, s);
                }
            } else if ("timestamp".equals(kind)) {
                String s = valToStr(val).trim();
                try {
                    Timestamp ts = parseIsoTimestamp(s);
                    ps.setTimestamp(idx, ts);
                } catch (Throwable ignored) {
                    ps.setString(idx, s);
                }
            } else {
                ps.setString(idx, valToStr(val));
            }
        }
    }

    private static void setNullSafe(PreparedStatement ps, int idx) throws SQLException {
        try {
            ps.setNull(idx, Types.NULL);
        } catch (Throwable ignored) {
            try {
                ps.setObject(idx, null);
            } catch (Throwable ignored2) {
                ps.setNull(idx, Types.VARCHAR);
            }
        }
    }

    private static Timestamp parseIsoTimestamp(String raw) {
        String s = raw.trim();
        int tzIdx = -1;
        if (s.endsWith("Z") || s.endsWith("z")) {
            tzIdx = s.length() - 1;
        } else if (s.length() > 10) {
            int plus = s.indexOf('+', 10);
            int minus = s.lastIndexOf('-');
            if (plus > 10) {
                tzIdx = plus;
            } else if (minus > 10) {
                tzIdx = minus;
            }
        }
        if (tzIdx < 0) {
            return Timestamp.valueOf(s.replace('T', ' ').trim());
        }
        String tzPart = s.substring(tzIdx).trim();
        String dtPart = s.substring(0, tzIdx).replace('T', ' ').trim();
        int tzOffsetMillis = 0;
        if (!"Z".equalsIgnoreCase(tzPart)) {
            int sign = tzPart.charAt(0) == '-' ? -1 : 1;
            String rest = tzPart.substring(1);
            int tzH = 0;
            int tzM = 0;
            int colon = rest.indexOf(':');
            if (colon >= 0) {
                tzH = Integer.parseInt(rest.substring(0, colon));
                tzM = Integer.parseInt(rest.substring(colon + 1));
            } else if (rest.length() >= 4) {
                tzH = Integer.parseInt(rest.substring(0, 2));
                tzM = Integer.parseInt(rest.substring(2, 4));
            } else {
                tzH = Integer.parseInt(rest);
            }
            tzOffsetMillis = sign * (tzH * 3600 + tzM * 60) * 1000;
        }
        int sp = dtPart.indexOf(' ');
        if (sp <= 0) {
            return Timestamp.valueOf(dtPart);
        }
        String datePart = dtPart.substring(0, sp).trim();
        String timePart = dtPart.substring(sp + 1).trim();
        int d1 = datePart.indexOf('-');
        int d2 = datePart.indexOf('-', d1 + 1);
        int year = Integer.parseInt(datePart.substring(0, d1));
        int month = Integer.parseInt(datePart.substring(d1 + 1, d2));
        int day = Integer.parseInt(datePart.substring(d2 + 1));
        int nanos = 0;
        int dot = timePart.indexOf('.');
        String hms = dot >= 0 ? timePart.substring(0, dot) : timePart;
        if (dot >= 0) {
            String frac = timePart.substring(dot + 1);
            if (frac.length() > 9) {
                frac = frac.substring(0, 9);
            }
            while (frac.length() < 9) {
                frac = frac + "0";
            }
            nanos = Integer.parseInt(frac);
        }
        int c1 = hms.indexOf(':');
        int c2 = hms.indexOf(':', c1 + 1);
        int hour = Integer.parseInt(hms.substring(0, c1));
        int minute = Integer.parseInt(hms.substring(c1 + 1, c2 >= 0 ? c2 : hms.length()));
        int second = c2 >= 0 ? Integer.parseInt(hms.substring(c2 + 1)) : 0;

        Calendar cal = Calendar.getInstance(TimeZone.getTimeZone("UTC"));
        cal.clear();
        cal.set(year, month - 1, day, hour, minute, second);
        long utcMillis = cal.getTimeInMillis() - (long) tzOffsetMillis;
        Timestamp ts = new Timestamp(utcMillis);
        ts.setNanos(nanos);
        return ts;
    }

    private static List readColumnMeta(ResultSetMetaData md) throws SQLException {
        int count = md.getColumnCount();
        List cols = new ArrayList(count);
        for (int i = 1; i <= count; i++) {
            Object[] col = new Object[COL_SIZE];
            String name = "";
            String label = "";
            String nativeType = "";
            int jdbcType = Types.OTHER;
            int prec = 0;
            int scale = 0;
            boolean nullable = true;
            String schema = "";
            String table = "";
            try { name = safeMetaStr(md.getColumnName(i)); } catch (Throwable ignored) {}
            try { label = safeMetaStr(md.getColumnLabel(i)); } catch (Throwable ignored) {}
            if (label.length() == 0) {
                label = name;
            }
            if (name.length() == 0) {
                name = label;
            }
            try { jdbcType = md.getColumnType(i); } catch (Throwable ignored) {}
            try { nativeType = safeMetaStr(md.getColumnTypeName(i)); } catch (Throwable ignored) {}
            try { prec = md.getPrecision(i); } catch (Throwable ignored) {}
            try { scale = md.getScale(i); } catch (Throwable ignored) {}
            try { nullable = md.isNullable(i) != ResultSetMetaData.columnNoNulls; } catch (Throwable ignored) {}
            try { schema = safeMetaStr(md.getSchemaName(i)); } catch (Throwable ignored) {}
            try { table = safeMetaStr(md.getTableName(i)); } catch (Throwable ignored) {}

            col[COL_NAME] = name;
            col[COL_LABEL] = label;
            col[COL_KIND] = mapColumnKind(jdbcType, nativeType);
            col[COL_NATIVE] = nativeType;
            col[COL_JDBC_TYPE] = new Integer(jdbcType);
            col[COL_PRECISION] = new Integer(prec);
            col[COL_SCALE] = new Integer(scale);
            col[COL_NULLABLE] = Boolean.valueOf(nullable);
            col[COL_SCHEMA] = schema;
            col[COL_TABLE] = table;
            cols.add(col);
        }
        return cols;
    }

    private static String mapColumnKind(int jdbcType, String nativeType) {
        String nt = nativeType != null ? nativeType.toLowerCase(Locale.ENGLISH) : "";
        if (nt.indexOf("json") >= 0) {
            return "json";
        }
        if (nt.indexOf("uuid") >= 0 || nt.indexOf("uniqueidentifier") >= 0) {
            return "uuid";
        }
        if (nt.indexOf("geom") >= 0 || nt.indexOf("point") >= 0 || nt.indexOf("polygon") >= 0 || nt.indexOf("linestring") >= 0) {
            return "geometry";
        }
        switch (jdbcType) {
            case Types.TINYINT:
            case Types.SMALLINT:
            case Types.INTEGER:
            case Types.BIGINT:
                return "int";
            case Types.FLOAT:
            case Types.REAL:
            case Types.DOUBLE:
                return "float";
            case Types.NUMERIC:
            case Types.DECIMAL:
                return "decimal";
            case Types.BOOLEAN:
            case Types.BIT:
                return "bool";
            case Types.DATE:
                return "date";
            case Types.TIME:
            case JDBC_TYPE_TIME_TZ:
                return "time";
            case Types.TIMESTAMP:
                if (nt.indexOf("with time zone") >= 0 || nt.indexOf("timestamptz") >= 0) {
                    return "timestamp_tz";
                }
                return "timestamp";
            case JDBC_TYPE_TIMESTAMP_TZ:
                return "timestamp_tz";
            case Types.BINARY:
            case Types.VARBINARY:
            case Types.LONGVARBINARY:
            case Types.BLOB:
                return "binary";
            case Types.ARRAY:
                return "array";
            case Types.CHAR:
            case Types.VARCHAR:
            case Types.LONGVARCHAR:
            case Types.CLOB:
            case JDBC_TYPE_NCHAR:
            case JDBC_TYPE_NVARCHAR:
            case JDBC_TYPE_LONGNVARCHAR:
            case JDBC_TYPE_NCLOB:
            case JDBC_TYPE_SQLXML:
            case JDBC_TYPE_ROWID:
                return "text";
            default:
                if (nt.indexOf("int") >= 0) return "int";
                if (nt.indexOf("bool") >= 0) return "bool";
                if (nt.indexOf("blob") >= 0 || nt.indexOf("bytea") >= 0 || nt.indexOf("binary") >= 0 || nt.indexOf("raw") >= 0) return "binary";
                if (nt.indexOf("char") >= 0 || nt.indexOf("text") >= 0 || nt.indexOf("clob") >= 0) return "text";
                return "unknown";
        }
    }

    private static Object[] readResultSetPage(
        ResultSet rs, List cols, Object[] initialLookahead, boolean initialEof,
        int maxRows, int byteBudget, int previewBytes
    ) throws SQLException {
        List rows = new ArrayList();
        Object[] lookahead = initialLookahead;
        boolean eof = initialEof;
        boolean truncated = false;
        boolean budgetExhausted = false;

        if (maxRows <= 0) {
            return new Object[]{
                rows,
                null,
                Boolean.TRUE,
                Boolean.FALSE,
                Boolean.FALSE,
                Boolean.FALSE
            };
        }

        int effPreviewBytes = previewBytes;
        int maxCellForBudget = (byteBudget - TAIL_RESERVE_BYTES) / 2;
        if (maxCellForBudget < 64) {
            maxCellForBudget = 64;
        }
        if (effPreviewBytes > maxCellForBudget) {
            effPreviewBytes = maxCellForBudget;
        }

        StringBuilder colHeaderBuf = new StringBuilder(256);
        appendColumnsJson(colHeaderBuf, cols);
        int usedBytes = utf8ByteLength(colHeaderBuf.toString()) + 160;

        while (rows.size() < maxRows) {
            Object[] row;
            if (lookahead != null) {
                row = lookahead;
                lookahead = null;
            } else if (eof) {
                break;
            } else if (rs.next()) {
                row = readCurrentRow(rs, cols, effPreviewBytes);
            } else {
                eof = true;
                break;
            }

            if (rowHasTruncatedCell(row)) {
                truncated = true;
            }
            int rowBytes = measureRowJsonUtf8Bytes(row) + (rows.isEmpty() ? 0 : 1);
            if (usedBytes + rowBytes + TAIL_RESERVE_BYTES > byteBudget) {
                if (rows.isEmpty()) {
                    throw new SQLException("single row exceeds response byte budget (" + byteBudget + " bytes)", "NNRTL");
                }
                lookahead = row;
                truncated = true;
                budgetExhausted = true;
                break;
            }
            rows.add(row);
            usedBytes += rowBytes;
        }

        if (!eof && lookahead == null && !budgetExhausted) {
            if (rs.next()) {
                lookahead = readCurrentRow(rs, cols, effPreviewBytes);
            } else {
                eof = true;
            }
        }

        boolean hasMore = (lookahead != null) || !eof;
        return new Object[]{
            rows,
            lookahead,
            Boolean.valueOf(eof),
            Boolean.valueOf(hasMore),
            Boolean.valueOf(truncated),
            Boolean.valueOf(budgetExhausted)
        };
    }

    private static Object[] readCurrentRow(ResultSet rs, List cols, int previewBytes) throws SQLException {
        int colCount = cols.size();
        Object[] row = new Object[colCount];
        for (int i = 0; i < colCount; i++) {
            Object[] col = (Object[]) cols.get(i);
            int jdbcType = ((Integer) col[COL_JDBC_TYPE]).intValue();
            String kind = (String) col[COL_KIND];
            row[i] = readCellValue(rs, i + 1, jdbcType, kind, previewBytes);
        }
        return row;
    }

    private static Object readCellValue(ResultSet rs, int colIdx, int jdbcType, String kind, int previewBytes) throws SQLException {
        if ("binary".equals(kind) || jdbcType == Types.BLOB || jdbcType == Types.BINARY
            || jdbcType == Types.VARBINARY || jdbcType == Types.LONGVARBINARY) {
            return readBinaryCell(rs, colIdx, jdbcType, previewBytes);
        }
        if (jdbcType == Types.CLOB || jdbcType == JDBC_TYPE_NCLOB
            || jdbcType == Types.LONGVARCHAR || jdbcType == JDBC_TYPE_LONGNVARCHAR) {
            return readClobCell(rs, colIdx, previewBytes);
        }
        if (jdbcType == Types.NUMERIC || jdbcType == Types.DECIMAL) {
            try {
                BigDecimal bd = rs.getBigDecimal(colIdx);
                if (bd == null || rs.wasNull()) {
                    return null;
                }
                return bd.toPlainString();
            } catch (Throwable ignored) {
                return readFallbackTextCell(rs, colIdx, previewBytes);
            }
        }
        if (jdbcType == Types.BOOLEAN || jdbcType == Types.BIT) {
            Object raw = rs.getObject(colIdx);
            if (raw == null || rs.wasNull()) {
                return null;
            }
            if (raw instanceof Boolean) {
                return ((Boolean) raw).booleanValue() ? "true" : "false";
            }
            if (raw instanceof byte[]) {
                byte[] b = (byte[]) raw;
                if (b.length == 1) {
                    return b[0] != 0 ? "1" : "0";
                }
                return makeBinCell(b, b.length, false, previewBytes);
            }
            return String.valueOf(raw);
        }
        if (jdbcType == Types.ARRAY) {
            Array arr = null;
            try {
                arr = rs.getArray(colIdx);
                if (arr == null || rs.wasNull()) {
                    return null;
                }
                String s = String.valueOf(arr);
                return clipTextCell(s, previewBytes);
            } catch (Throwable ignored) {
                return readFallbackTextCell(rs, colIdx, previewBytes);
            } finally {
                quietFreeJdbcObject(arr);
            }
        }
        if (jdbcType == Types.TIMESTAMP || jdbcType == JDBC_TYPE_TIMESTAMP_TZ
            || jdbcType == Types.DATE || jdbcType == Types.TIME || jdbcType == JDBC_TYPE_TIME_TZ) {
            try {
                String s = rs.getString(colIdx);
                if (s == null || rs.wasNull()) {
                    return null;
                }
                return clipTextCell(s, previewBytes);
            } catch (Throwable ignored) {
                Object o = rs.getObject(colIdx);
                return (o == null || rs.wasNull()) ? null : clipTextCell(String.valueOf(o), previewBytes);
            }
        }
        return readFallbackTextCell(rs, colIdx, previewBytes);
    }

    private static Object readFallbackTextCell(ResultSet rs, int colIdx, int previewBytes) throws SQLException {
        Object o;
        try {
            o = rs.getObject(colIdx);
        } catch (Throwable ignored) {
            String s = rs.getString(colIdx);
            if (s == null || rs.wasNull()) {
                return null;
            }
            return clipTextCell(s, previewBytes);
        }
        if (o == null || rs.wasNull()) {
            return null;
        }
        if (o instanceof byte[]) {
            byte[] b = (byte[]) o;
            return makeBinCell(b, b.length, false, previewBytes);
        }
        if (o instanceof BigDecimal) {
            return ((BigDecimal) o).toPlainString();
        }
        if (o instanceof Blob) {
            return readBlobObject((Blob) o, previewBytes);
        }
        if (o instanceof Clob) {
            return readClobObject((Clob) o, previewBytes);
        }
        if (o instanceof Array) {
            try {
                return clipTextCell(String.valueOf(o), previewBytes);
            } finally {
                quietFreeJdbcObject(o);
            }
        }
        return clipTextCell(String.valueOf(o), previewBytes);
    }

    private static Object readBinaryCell(ResultSet rs, int colIdx, int jdbcType, int previewBytes) throws SQLException {
        if (jdbcType == Types.BLOB) {
            try {
                Blob blob = rs.getBlob(colIdx);
                if (blob == null || rs.wasNull()) {
                    return null;
                }
                return readBlobObject(blob, previewBytes);
            } catch (Throwable ignored) {
            }
        }
        InputStream in = null;
        try {
            in = rs.getBinaryStream(colIdx);
            if (in == null || rs.wasNull()) {
                return null;
            }
            return readBinaryStreamCapped(in, -1L, previewBytes);
        } catch (Throwable ignored) {
            byte[] raw = rs.getBytes(colIdx);
            if (raw == null || rs.wasNull()) {
                return null;
            }
            return makeBinCell(raw, raw.length, false, previewBytes);
        } finally {
            quietCloseStream(in);
        }
    }

    private static Object readBlobObject(Blob blob, int previewBytes) {
        long totalLen = -1L;
        InputStream in = null;
        try {
            try { totalLen = blob.length(); } catch (Throwable ignored) {}
            in = blob.getBinaryStream();
            if (in == null) {
                return makeBinCell(new byte[0], 0L, false, previewBytes);
            }
            return readBinaryStreamCapped(in, totalLen, previewBytes);
        } catch (Throwable ignored) {
            return makeBinCell(new byte[0], totalLen < 0L ? 0L : totalLen, totalLen > 0L, previewBytes);
        } finally {
            quietCloseStream(in);
            quietFreeJdbcObject(blob);
        }
    }

    private static Object readBinaryStreamCapped(InputStream in, long knownTotal, int previewBytes) throws IOException {
        ByteArrayOutputStream baos = new ByteArrayOutputStream(previewBytes < 4096 ? previewBytes : 4096);
        byte[] buf = new byte[4096];
        int totalRead = 0;
        boolean trunc = false;
        while (totalRead < previewBytes) {
            int want = previewBytes - totalRead;
            if (want > buf.length) {
                want = buf.length;
            }
            int n = in.read(buf, 0, want);
            if (n <= 0) {
                break;
            }
            baos.write(buf, 0, n);
            totalRead += n;
        }
        if (totalRead >= previewBytes) {
            int extra = in.read();
            if (extra >= 0) {
                trunc = true;
            }
        }
        long reportedSize = knownTotal >= 0L ? knownTotal : (long) totalRead;
        if (knownTotal > (long) totalRead) {
            trunc = true;
        }
        return new Object[]{"$bin", baos.toByteArray(), new Long(reportedSize), Boolean.valueOf(trunc)};
    }

    private static Object makeBinCell(byte[] raw, long totalSize, boolean alreadyTrunc, int previewBytes) {
        if (raw.length <= previewBytes) {
            return new Object[]{"$bin", raw, new Long(totalSize), Boolean.valueOf(alreadyTrunc)};
        }
        byte[] sliced = new byte[previewBytes];
        System.arraycopy(raw, 0, sliced, 0, previewBytes);
        return new Object[]{"$bin", sliced, new Long(totalSize), Boolean.TRUE};
    }

    private static Object readClobCell(ResultSet rs, int colIdx, int previewBytes) throws SQLException {
        Reader r = null;
        try {
            r = rs.getCharacterStream(colIdx);
            if (r == null || rs.wasNull()) {
                return null;
            }
            return readReaderCapped(r, previewBytes);
        } catch (Throwable ignored) {
            String s = rs.getString(colIdx);
            if (s == null || rs.wasNull()) {
                return null;
            }
            return clipTextCell(s, previewBytes);
        } finally {
            quietCloseReader(r);
        }
    }

    private static Object readClobObject(Clob clob, int previewBytes) {
        Reader r = null;
        try {
            r = clob.getCharacterStream();
            if (r == null) {
                return "";
            }
            return readReaderCapped(r, previewBytes);
        } catch (Throwable ignored) {
            return "";
        } finally {
            quietCloseReader(r);
            quietFreeJdbcObject(clob);
        }
    }

    private static void quietFreeJdbcObject(Object obj) {
        if (obj == null) {
            return;
        }
        try {
            Method m = obj.getClass().getMethod("free", new Class[0]);
            m.invoke(obj, new Object[0]);
        } catch (Throwable ignored) {
        }
    }

    private static Object readReaderCapped(Reader r, int previewBytes) throws IOException {
        StringBuilder sb = new StringBuilder(previewBytes < 4096 ? previewBytes : 4096);
        char[] buf = new char[2048];
        int totalChars = 0;
        boolean trunc = false;
        while (totalChars < previewBytes) {
            int want = previewBytes - totalChars;
            if (want > buf.length) {
                want = buf.length;
            }
            int n = r.read(buf, 0, want);
            if (n <= 0) {
                break;
            }
            sb.append(buf, 0, n);
            totalChars += n;
        }
        if (totalChars >= previewBytes) {
            if (r.read() >= 0) {
                trunc = true;
            }
        }
        String text = sb.toString();
        if (trunc) {
            return new Object[]{"$trunc_text", text};
        }
        return clipTextCell(text, previewBytes);
    }

    private static Object clipTextCell(String s, int previewBytes) {
        if (s == null) {
            return null;
        }
        if (utf8ByteLength(s) <= previewBytes) {
            return s;
        }
        StringBuilder sb = new StringBuilder(previewBytes);
        int bytes = 0;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            int cb = charUtf8Bytes(c);
            if (c >= 0xD800 && c <= 0xDBFF && i + 1 < s.length()) {
                char c2 = s.charAt(i + 1);
                if (c2 >= 0xDC00 && c2 <= 0xDFFF) {
                    if (bytes + 4 > previewBytes) {
                        break;
                    }
                    sb.append(c).append(c2);
                    bytes += 4;
                    i++;
                    continue;
                }
            }
            if (bytes + cb > previewBytes) {
                break;
            }
            sb.append(c);
            bytes += cb;
        }
        return new Object[]{"$trunc_text", sb.toString()};
    }

    private static boolean rowHasTruncatedCell(Object[] row) {
        for (int i = 0; i < row.length; i++) {
            Object cell = row[i];
            if (cell instanceof Object[]) {
                Object[] arr = (Object[]) cell;
                if ("$trunc_text".equals(arr[0])) {
                    return true;
                }
                if ("$bin".equals(arr[0]) && Boolean.TRUE.equals(arr[3])) {
                    return true;
                }
            }
        }
        return false;
    }

    private static int measureRowJsonUtf8Bytes(Object[] row) {
        StringBuilder sb = new StringBuilder(128);
        appendRowJson(sb, row);
        return utf8ByteLength(sb.toString());
    }

    private static String buildRowsJson(
        String kind, Map server, Object[] sess, Map caps, List cols, List rows,
        boolean hasMore, String cursorId, boolean truncated, boolean budgetExhausted,
        List warnings, long elapsedMs
    ) {
        StringBuilder sb = new StringBuilder(1024);
        sb.append("{\"kind\":");
        appendJsonStr(sb, kind);
        if (server != null) {
            sb.append(",\"server\":");
            appendStringMapJson(sb, server);
        }
        if (sess != null) {
            sb.append(",\"session\":");
            appendSessionJson(sb, sess);
        }
        sb.append(",\"columns\":");
        appendColumnsJson(sb, cols);
        sb.append(",\"rows\":");
        appendRowsArrayJson(sb, rows);
        sb.append(",\"row_count\":").append(rows.size());
        sb.append(",\"has_more\":").append(hasMore ? "true" : "false");
        if (cursorId != null && cursorId.length() > 0) {
            sb.append(",\"cursor_id\":");
            appendJsonStr(sb, cursorId);
        }
        sb.append(",\"truncated\":").append(truncated ? "true" : "false");
        sb.append(",\"budget_exhausted\":").append(budgetExhausted ? "true" : "false");
        if (warnings != null && !warnings.isEmpty()) {
            sb.append(",\"warnings\":");
            appendJsonStringList(sb, warnings);
        }
        if (caps != null) {
            sb.append(",\"capabilities\":");
            appendCapabilitiesJson(sb, caps);
        }
        sb.append(",\"elapsed_ms\":").append(elapsedMs).append('}');
        return sb.toString();
    }

    private static void appendColumnsJson(StringBuilder sb, List cols) {
        sb.append('[');
        for (int i = 0; i < cols.size(); i++) {
            if (i > 0) {
                sb.append(',');
            }
            Object[] col = (Object[]) cols.get(i);
            sb.append("{\"name\":");
            appendJsonStr(sb, (String) col[COL_NAME]);
            sb.append(",\"label\":");
            appendJsonStr(sb, (String) col[COL_LABEL]);
            sb.append(",\"kind\":");
            appendJsonStr(sb, (String) col[COL_KIND]);
            sb.append(",\"native_type\":");
            appendJsonStr(sb, (String) col[COL_NATIVE]);
            sb.append(",\"precision\":").append(col[COL_PRECISION]);
            sb.append(",\"scale\":").append(col[COL_SCALE]);
            sb.append(",\"nullable\":").append(Boolean.TRUE.equals(col[COL_NULLABLE]) ? "true" : "false");
            String schema = (String) col[COL_SCHEMA];
            if (schema != null && schema.length() > 0) {
                sb.append(",\"schema\":");
                appendJsonStr(sb, schema);
            }
            String table = (String) col[COL_TABLE];
            if (table != null && table.length() > 0) {
                sb.append(",\"table\":");
                appendJsonStr(sb, table);
            }
            sb.append('}');
        }
        sb.append(']');
    }

    private static void appendRowsArrayJson(StringBuilder sb, List rows) {
        sb.append('[');
        for (int i = 0; i < rows.size(); i++) {
            if (i > 0) {
                sb.append(',');
            }
            appendRowJson(sb, (Object[]) rows.get(i));
        }
        sb.append(']');
    }

    private static void appendRowJson(StringBuilder sb, Object[] row) {
        sb.append('[');
        for (int i = 0; i < row.length; i++) {
            if (i > 0) {
                sb.append(',');
            }
            Object cell = row[i];
            if (cell == null) {
                sb.append("null");
            } else if (cell instanceof String) {
                appendJsonStr(sb, (String) cell);
            } else if (cell instanceof Object[]) {
                Object[] arr = (Object[]) cell;
                if ("$bin".equals(arr[0])) {
                    byte[] raw = (byte[]) arr[1];
                    Long sz = (Long) arr[2];
                    Boolean tr = (Boolean) arr[3];
                    sb.append("{\"$bin\":");
                    appendJsonStr(sb, base64Encode(raw));
                    sb.append(",\"size\":").append(sz.longValue());
                    sb.append(",\"truncated\":").append(Boolean.TRUE.equals(tr) ? "true" : "false").append('}');
                } else if ("$trunc_text".equals(arr[0])) {
                    appendJsonStr(sb, (String) arr[1]);
                } else {
                    appendJsonStr(sb, String.valueOf(cell));
                }
            } else {
                appendJsonStr(sb, String.valueOf(cell));
            }
        }
        sb.append(']');
    }

    private static Object[] invokeGetSchemas(DatabaseMetaData md, String catalog, String schemaPattern) throws SQLException {
        if (catalog != null || schemaPattern != null) {
            try {
                Method m = DatabaseMetaData.class.getMethod("getSchemas", new Class[]{String.class, String.class});
                return new Object[]{(ResultSet) m.invoke(md, new Object[]{catalog, schemaPattern}), Boolean.FALSE};
            } catch (Throwable ignored) {
            }
        }
        return new Object[]{md.getSchemas(), Boolean.TRUE};
    }

    private static Object[] readFilteredSchemasPage(
        ResultSet rs, List cols, String catalogFilter, String schemaPattern,
        int maxRows, int byteBudget, int previewBytes
    ) throws SQLException {
        int schIdx = 0;
        int catIdx = -1;
        for (int i = 0; i < cols.size(); i++) {
            Object[] c = (Object[]) cols.get(i);
            String n = safeMetaStr((String) c[COL_NAME]).toUpperCase(Locale.ENGLISH);
            if ("TABLE_SCHEM".equals(n)) {
                schIdx = i;
            } else if ("TABLE_CATALOG".equals(n) || "TABLE_CAT".equals(n)) {
                catIdx = i;
            }
        }
        List rows = new ArrayList();
        boolean truncated = false;
        boolean budgetExhausted = false;
        boolean hasMore = false;
        StringBuilder colHeaderBuf = new StringBuilder(256);
        appendColumnsJson(colHeaderBuf, cols);
        int usedBytes = utf8ByteLength(colHeaderBuf.toString()) + 160;
        while (rs.next()) {
            Object[] row = readCurrentRow(rs, cols, previewBytes);
            String schVal = schIdx >= 0 && schIdx < row.length && row[schIdx] != null ? String.valueOf(row[schIdx]) : "";
            String catVal = catIdx >= 0 && catIdx < row.length && row[catIdx] != null ? String.valueOf(row[catIdx]) : "";
            if (schemaPattern != null && schemaPattern.length() > 0 && !matchesSqlLike(schVal, schemaPattern)) {
                continue;
            }
            if (catalogFilter != null && catalogFilter.length() > 0 && catIdx >= 0 && catVal.length() > 0
                && !catalogFilter.equalsIgnoreCase(catVal)) {
                continue;
            }
            if (rows.size() >= maxRows) {
                hasMore = true;
                break;
            }
            int rowBytes = measureRowJsonUtf8Bytes(row) + (rows.isEmpty() ? 0 : 1);
            if (usedBytes + rowBytes + TAIL_RESERVE_BYTES > byteBudget) {
                truncated = true;
                budgetExhausted = true;
                hasMore = true;
                break;
            }
            rows.add(row);
            usedBytes += rowBytes;
        }
        return new Object[]{rows, null, Boolean.valueOf(!hasMore), Boolean.valueOf(hasMore), Boolean.valueOf(truncated), Boolean.valueOf(budgetExhausted)};
    }

    private static boolean matchesSqlLike(String text, String pattern) {
        String s = text != null ? text.toLowerCase(Locale.ENGLISH) : "";
        String p = pattern != null ? pattern.toLowerCase(Locale.ENGLISH) : "";
        int si = 0;
        int pi = 0;
        int starPi = -1;
        int starSi = 0;
        while (si < s.length()) {
            if (pi < p.length() && (p.charAt(pi) == '_' || p.charAt(pi) == s.charAt(si))) {
                si++;
                pi++;
            } else if (pi < p.length() && p.charAt(pi) == '%') {
                starPi = pi++;
                starSi = si;
            } else if (starPi >= 0) {
                pi = starPi + 1;
                si = ++starSi;
            } else {
                return false;
            }
        }
        while (pi < p.length() && p.charAt(pi) == '%') {
            pi++;
        }
        return pi == p.length();
    }

    private static Object[] makeMetaColDef(String name, String kind) {
        Object[] col = new Object[COL_SIZE];
        col[COL_NAME] = name;
        col[COL_LABEL] = name;
        col[COL_KIND] = kind;
        col[COL_NATIVE] = "varchar";
        col[COL_JDBC_TYPE] = new Integer(Types.VARCHAR);
        col[COL_PRECISION] = new Integer(0);
        col[COL_SCALE] = new Integer(0);
        col[COL_NULLABLE] = Boolean.TRUE;
        col[COL_SCHEMA] = "";
        col[COL_TABLE] = "";
        return col;
    }

    private static Object[] buildRichMetaColumns(
        DatabaseMetaData md, String catalog, String schema, String table,
        int maxRows, int byteBudget
    ) throws SQLException {
        Map pkCols = new HashMap();
        if (table != null && table.length() > 0 && !"%".equals(table)) {
            ResultSet pkRs = null;
            try {
                pkRs = md.getPrimaryKeys(catalog, schema, table);
                while (pkRs != null && pkRs.next()) {
                    String cn = safeMetaStr(pkRs.getString("COLUMN_NAME"));
                    if (cn.length() > 0) {
                        pkCols.put(cn.toLowerCase(Locale.ENGLISH), Boolean.TRUE);
                    }
                }
            } catch (Throwable ignored) {
            } finally {
                quietCloseRs(pkRs);
            }
        }

        List cols = new ArrayList(12);
        cols.add(makeMetaColDef("name", "text"));
        cols.add(makeMetaColDef("native_type", "text"));
        cols.add(makeMetaColDef("nullable", "bool"));
        cols.add(makeMetaColDef("primary_key", "bool"));
        cols.add(makeMetaColDef("column_key", "text"));
        cols.add(makeMetaColDef("default_value", "text"));
        cols.add(makeMetaColDef("ordinal", "int"));
        cols.add(makeMetaColDef("kind", "text"));
        cols.add(makeMetaColDef("precision", "int"));
        cols.add(makeMetaColDef("scale", "int"));
        cols.add(makeMetaColDef("comment", "text"));
        cols.add(makeMetaColDef("is_autoincrement", "text"));

        List rows = new ArrayList();
        boolean hasMore = false;
        boolean truncated = false;
        boolean budgetExhausted = false;
        StringBuilder colHeaderBuf = new StringBuilder(256);
        appendColumnsJson(colHeaderBuf, cols);
        int usedBytes = utf8ByteLength(colHeaderBuf.toString()) + 160;

        ResultSet rs = null;
        try {
            rs = md.getColumns(catalog, schema, table != null ? table : "%", "%");
            int seq = 0;
            while (rs != null && rs.next()) {
                seq++;
                String colName = safeMetaStr(rs.getString("COLUMN_NAME"));
                int jdbcType = Types.OTHER;
                try { jdbcType = rs.getInt("DATA_TYPE"); } catch (Throwable ignored) {}
                String typeName = "";
                try { typeName = safeMetaStr(rs.getString("TYPE_NAME")).trim(); } catch (Throwable ignored) {}
                if (typeName.length() == 0 || isAllDigits(typeName)) {
                    typeName = jdbcTypeToName(jdbcType);
                }
                int colSize = 0;
                try { colSize = rs.getInt("COLUMN_SIZE"); } catch (Throwable ignored) {}
                int decDigits = 0;
                try { decDigits = rs.getInt("DECIMAL_DIGITS"); } catch (Throwable ignored) {}
                String nativeType = formatMetaNativeType(typeName, colSize, decDigits);

                boolean isPk = pkCols.containsKey(colName.toLowerCase(Locale.ENGLISH));
                int nullableInt = DatabaseMetaData.columnNullableUnknown;
                try { nullableInt = rs.getInt("NULLABLE"); } catch (Throwable ignored) {}
                boolean nullable = (nullableInt != DatabaseMetaData.columnNoNulls) && !isPk;

                String defVal = null;
                try { defVal = rs.getString("COLUMN_DEF"); } catch (Throwable ignored) {}
                int ordinal = seq;
                try {
                    int ord = rs.getInt("ORDINAL_POSITION");
                    if (ord > 0) ordinal = ord;
                } catch (Throwable ignored) {}
                String remarks = "";
                try { remarks = safeMetaStr(rs.getString("REMARKS")); } catch (Throwable ignored) {}
                String autoInc = "";
                try { autoInc = safeMetaStr(rs.getString("IS_AUTOINCREMENT")); } catch (Throwable ignored) {}
                String kind = mapColumnKind(jdbcType, nativeType);

                Object[] row = new Object[]{
                    colName,
                    nativeType,
                    nullable ? "true" : "false",
                    isPk ? "true" : "false",
                    isPk ? "PRI" : "",
                    defVal,
                    String.valueOf(ordinal),
                    kind,
                    String.valueOf(colSize > 0 ? colSize : 0),
                    String.valueOf(decDigits > 0 ? decDigits : 0),
                    remarks,
                    autoInc
                };
                if (rows.size() >= maxRows) {
                    hasMore = true;
                    break;
                }
                int rowBytes = measureRowJsonUtf8Bytes(row) + (rows.isEmpty() ? 0 : 1);
                if (usedBytes + rowBytes + TAIL_RESERVE_BYTES > byteBudget) {
                    truncated = true;
                    budgetExhausted = true;
                    hasMore = true;
                    break;
                }
                rows.add(row);
                usedBytes += rowBytes;
            }
        } finally {
            quietCloseRs(rs);
        }
        return new Object[]{cols, rows, Boolean.valueOf(hasMore), Boolean.valueOf(truncated), Boolean.valueOf(budgetExhausted)};
    }

    private static String formatMetaNativeType(String typeName, int colSize, int decDigits) {
        if (typeName == null) {
            return "";
        }
        String trimmed = typeName.trim();
        if (trimmed.indexOf('(') >= 0 || colSize <= 0 || colSize >= 100000) {
            return trimmed;
        }
        String up = trimmed.toUpperCase(Locale.ENGLISH);
        if ("VARCHAR".equals(up) || "NVARCHAR".equals(up) || "CHAR".equals(up) || "NCHAR".equals(up)
            || "CHARACTER VARYING".equals(up) || "CHARACTER".equals(up)
            || "VARBINARY".equals(up) || "BINARY".equals(up)
            || "VARCHAR2".equals(up) || "NVARCHAR2".equals(up)) {
            return trimmed + "(" + colSize + ")";
        }
        if ("DECIMAL".equals(up) || "NUMERIC".equals(up) || "NUMBER".equals(up)) {
            if (decDigits > 0) {
                return trimmed + "(" + colSize + "," + decDigits + ")";
            }
            return trimmed + "(" + colSize + ")";
        }
        return trimmed;
    }

    private static boolean isAllDigits(String s) {
        if (s == null || s.length() == 0) {
            return false;
        }
        int start = s.charAt(0) == '-' ? 1 : 0;
        if (start >= s.length()) {
            return false;
        }
        for (int i = start; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < '0' || c > '9') {
                return false;
            }
        }
        return true;
    }

    private static String jdbcTypeToName(int jdbcType) {
        switch (jdbcType) {
            case Types.BIT: return "BIT";
            case Types.TINYINT: return "TINYINT";
            case Types.SMALLINT: return "SMALLINT";
            case Types.INTEGER: return "INTEGER";
            case Types.BIGINT: return "BIGINT";
            case Types.FLOAT: return "FLOAT";
            case Types.REAL: return "REAL";
            case Types.DOUBLE: return "DOUBLE";
            case Types.NUMERIC: return "NUMERIC";
            case Types.DECIMAL: return "DECIMAL";
            case Types.CHAR: return "CHAR";
            case Types.VARCHAR: return "VARCHAR";
            case Types.LONGVARCHAR: return "TEXT";
            case Types.DATE: return "DATE";
            case Types.TIME: return "TIME";
            case Types.TIMESTAMP: return "TIMESTAMP";
            case Types.BINARY: return "BINARY";
            case Types.VARBINARY: return "VARBINARY";
            case Types.LONGVARBINARY: return "BLOB";
            case Types.BLOB: return "BLOB";
            case Types.CLOB: return "CLOB";
            case Types.BOOLEAN: return "BOOLEAN";
            case Types.ARRAY: return "ARRAY";
            case JDBC_TYPE_NCHAR: return "NCHAR";
            case JDBC_TYPE_NVARCHAR: return "NVARCHAR";
            case JDBC_TYPE_LONGNVARCHAR: return "TEXT";
            case JDBC_TYPE_NCLOB: return "NCLOB";
            case JDBC_TYPE_SQLXML: return "XML";
            case JDBC_TYPE_TIME_TZ: return "TIME WITH TIME ZONE";
            case JDBC_TYPE_TIMESTAMP_TZ: return "TIMESTAMP WITH TIME ZONE";
            default: return "OTHER";
        }
    }

    private static Object[] buildRichMetaConstraints(
        DatabaseMetaData md, String catalog, String schema, String table,
        int maxRows, int byteBudget
    ) throws SQLException {
        List cols = new ArrayList(8);
        cols.add(makeMetaColDef("name", "text"));
        cols.add(makeMetaColDef("type", "text"));
        cols.add(makeMetaColDef("columns", "text"));
        cols.add(makeMetaColDef("ref_schema", "text"));
        cols.add(makeMetaColDef("ref_table", "text"));
        cols.add(makeMetaColDef("ref_columns", "text"));
        cols.add(makeMetaColDef("on_update", "text"));
        cols.add(makeMetaColDef("on_delete", "text"));

        List allRows = new ArrayList();
        String pkName = "";
        String pkColSig = "";

        // 1. PRIMARY KEY ordered by KEY_SEQ
        ResultSet pkRs = null;
        try {
            pkRs = md.getPrimaryKeys(catalog, schema, table);
            List pkEntries = new ArrayList();
            while (pkRs != null && pkRs.next()) {
                String cn = safeMetaStr(pkRs.getString("COLUMN_NAME"));
                if (cn.length() == 0) continue;
                int seq = 0;
                try { seq = pkRs.getShort("KEY_SEQ"); } catch (Throwable ignored) {}
                String pn = "";
                try { pn = safeMetaStr(pkRs.getString("PK_NAME")); } catch (Throwable ignored) {}
                if (pkName.length() == 0 && pn.length() > 0) {
                    pkName = pn;
                }
                pkEntries.add(new Object[]{new Integer(seq), cn});
            }
            sortSeqPairs(pkEntries);
            if (!pkEntries.isEmpty()) {
                List pkColNames = new ArrayList(pkEntries.size());
                List pkColLowers = new ArrayList(pkEntries.size());
                for (int i = 0; i < pkEntries.size(); i++) {
                    String cn = (String) ((Object[]) pkEntries.get(i))[1];
                    pkColNames.add(cn);
                    pkColLowers.add(cn.toLowerCase(Locale.ENGLISH));
                }
                if (pkName.length() == 0) {
                    pkName = "PRIMARY";
                }
                pkColSig = joinCsv(pkColLowers);
                allRows.add(new Object[]{pkName, "PRIMARY KEY", joinCsv(pkColNames), "", "", "", "", ""});
            }
        } catch (Throwable ignored) {
        } finally {
            quietCloseRs(pkRs);
        }

        // 2. UNIQUE indexes grouped by INDEX_NAME (excluding PK index/columns)
        ResultSet idxRs = null;
        try {
            idxRs = md.getIndexInfo(catalog, schema, table, true, true);
            Map uniqueByName = new LinkedHashMap();
            while (idxRs != null && idxRs.next()) {
                short idxType = 0;
                try { idxType = idxRs.getShort("TYPE"); } catch (Throwable ignored) {}
                if (idxType == DatabaseMetaData.tableIndexStatistic) {
                    continue;
                }
                boolean nonUnique = false;
                try { nonUnique = idxRs.getBoolean("NON_UNIQUE"); } catch (Throwable ignored) {}
                if (nonUnique) {
                    continue;
                }
                String idxName = "";
                try { idxName = safeMetaStr(idxRs.getString("INDEX_NAME")); } catch (Throwable ignored) {}
                String colName = "";
                try { colName = safeMetaStr(idxRs.getString("COLUMN_NAME")); } catch (Throwable ignored) {}
                if (idxName.length() == 0 || colName.length() == 0) {
                    continue;
                }
                int ord = 0;
                try { ord = idxRs.getShort("ORDINAL_POSITION"); } catch (Throwable ignored) {}
                List entries = (List) uniqueByName.get(idxName);
                if (entries == null) {
                    entries = new ArrayList();
                    uniqueByName.put(idxName, entries);
                }
                entries.add(new Object[]{new Integer(ord), colName});
            }
            for (Iterator it = uniqueByName.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String idxName = (String) e.getKey();
                List entries = (List) e.getValue();
                sortSeqPairs(entries);
                List colNames = new ArrayList(entries.size());
                List colLowers = new ArrayList(entries.size());
                for (int i = 0; i < entries.size(); i++) {
                    String cn = (String) ((Object[]) entries.get(i))[1];
                    colNames.add(cn);
                    colLowers.add(cn.toLowerCase(Locale.ENGLISH));
                }
                String sig = joinCsv(colLowers);
                if (pkName.length() > 0 && idxName.equalsIgnoreCase(pkName)) {
                    continue;
                }
                String upName = idxName.toUpperCase(Locale.ENGLISH);
                if ("PRIMARY".equals(upName) || upName.startsWith("PRIMARY_KEY") || upName.startsWith("SYS_IDX_PK_")) {
                    continue;
                }
                if (pkColSig.length() > 0 && pkColSig.equals(sig)) {
                    continue;
                }
                allRows.add(new Object[]{idxName, "UNIQUE", joinCsv(colNames), "", "", "", "", ""});
            }
        } catch (Throwable ignored) {
        } finally {
            quietCloseRs(idxRs);
        }

        // 3. FOREIGN KEY from md.getImportedKeys
        ResultSet fkRs = null;
        try {
            fkRs = md.getImportedKeys(catalog, schema, table);
            Map fkByName = new LinkedHashMap();
            int fkAnonSeq = 0;
            while (fkRs != null && fkRs.next()) {
                String fkName = "";
                try { fkName = safeMetaStr(fkRs.getString("FK_NAME")); } catch (Throwable ignored) {}
                String pkSchema = "";
                try { pkSchema = safeMetaStr(fkRs.getString("PKTABLE_SCHEM")); } catch (Throwable ignored) {}
                String pkTable = "";
                try { pkTable = safeMetaStr(fkRs.getString("PKTABLE_NAME")); } catch (Throwable ignored) {}
                String fkCol = "";
                try { fkCol = safeMetaStr(fkRs.getString("FKCOLUMN_NAME")); } catch (Throwable ignored) {}
                String pkCol = "";
                try { pkCol = safeMetaStr(fkRs.getString("PKCOLUMN_NAME")); } catch (Throwable ignored) {}
                int keySeq = 0;
                try { keySeq = fkRs.getShort("KEY_SEQ"); } catch (Throwable ignored) {}
                short updRule = DatabaseMetaData.importedKeyNoAction;
                short delRule = DatabaseMetaData.importedKeyNoAction;
                try { updRule = fkRs.getShort("UPDATE_RULE"); } catch (Throwable ignored) {}
                try { delRule = fkRs.getShort("DELETE_RULE"); } catch (Throwable ignored) {}
                if (fkName.length() == 0) {
                    fkAnonSeq++;
                    fkName = "fk_" + pkTable + "_" + fkAnonSeq;
                }
                Object[] fkInfo = (Object[]) fkByName.get(fkName);
                if (fkInfo == null) {
                    fkInfo = new Object[]{
                        pkSchema, pkTable, fkRuleToString(updRule), fkRuleToString(delRule), new ArrayList()
                    };
                    fkByName.put(fkName, fkInfo);
                }
                List pairs = (List) fkInfo[4];
                pairs.add(new Object[]{new Integer(keySeq), fkCol, pkCol});
            }
            for (Iterator it = fkByName.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                String fkName = (String) e.getKey();
                Object[] fkInfo = (Object[]) e.getValue();
                List pairs = (List) fkInfo[4];
                sortSeqPairs(pairs);
                List fkCols = new ArrayList(pairs.size());
                List refCols = new ArrayList(pairs.size());
                for (int i = 0; i < pairs.size(); i++) {
                    Object[] p = (Object[]) pairs.get(i);
                    String fc = (String) p[1];
                    String rc = (String) p[2];
                    if (fc.length() > 0) fkCols.add(fc);
                    if (rc.length() > 0) refCols.add(rc);
                }
                allRows.add(new Object[]{
                    fkName, "FOREIGN KEY", joinCsv(fkCols),
                    (String) fkInfo[0], (String) fkInfo[1], joinCsv(refCols),
                    (String) fkInfo[2], (String) fkInfo[3]
                });
            }
        } catch (Throwable ignored) {
        } finally {
            quietCloseRs(fkRs);
        }

        List rows = new ArrayList();
        boolean hasMore = false;
        boolean truncated = false;
        boolean budgetExhausted = false;
        StringBuilder colHeaderBuf = new StringBuilder(256);
        appendColumnsJson(colHeaderBuf, cols);
        int usedBytes = utf8ByteLength(colHeaderBuf.toString()) + 160;
        for (int i = 0; i < allRows.size(); i++) {
            if (rows.size() >= maxRows) {
                hasMore = true;
                break;
            }
            Object[] row = (Object[]) allRows.get(i);
            int rowBytes = measureRowJsonUtf8Bytes(row) + (rows.isEmpty() ? 0 : 1);
            if (usedBytes + rowBytes + TAIL_RESERVE_BYTES > byteBudget) {
                truncated = true;
                budgetExhausted = true;
                hasMore = true;
                break;
            }
            rows.add(row);
            usedBytes += rowBytes;
        }
        return new Object[]{cols, rows, Boolean.valueOf(hasMore), Boolean.valueOf(truncated), Boolean.valueOf(budgetExhausted)};
    }

    private static void sortSeqPairs(List list) {
        for (int i = 1; i < list.size(); i++) {
            Object[] key = (Object[]) list.get(i);
            int keyVal = ((Integer) key[0]).intValue();
            int j = i - 1;
            while (j >= 0 && ((Integer) ((Object[]) list.get(j))[0]).intValue() > keyVal) {
                list.set(j + 1, list.get(j));
                j--;
            }
            list.set(j + 1, key);
        }
    }

    private static String joinCsv(List items) {
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(items.get(i));
        }
        return sb.toString();
    }

    private static String fkRuleToString(short rule) {
        switch (rule) {
            case DatabaseMetaData.importedKeyCascade: return "CASCADE";
            case DatabaseMetaData.importedKeySetNull: return "SET NULL";
            case DatabaseMetaData.importedKeySetDefault: return "SET DEFAULT";
            case DatabaseMetaData.importedKeyRestrict: return "RESTRICT";
            case DatabaseMetaData.importedKeyNoAction: return "NO ACTION";
            default: return "";
        }
    }

    private static void applyConnectTimeoutProperties(Properties props, String engine, String url, int connectTimeoutMs, int loginTimeoutSec) {
        String eng = engine != null ? engine.toLowerCase(Locale.ENGLISH) : "";
        String urlLow = url != null ? url.toLowerCase(Locale.ENGLISH) : "";
        String msStr = String.valueOf(connectTimeoutMs);
        String secStr = String.valueOf(loginTimeoutSec);
        if ("postgresql".equals(eng) || "opengauss".equals(eng) || "kingbase".equals(eng) || "gaussdb".equals(eng)
            || urlLow.startsWith("jdbc:postgresql:") || urlLow.startsWith("jdbc:opengauss:")
            || urlLow.startsWith("jdbc:kingbase") || urlLow.startsWith("jdbc:gaussdb:")) {
            if (!props.containsKey("connectTimeout")) {
                props.setProperty("connectTimeout", secStr);
            }
            if (!props.containsKey("loginTimeout")) {
                props.setProperty("loginTimeout", secStr);
            }
        } else if ("mysql".equals(eng) || "mariadb".equals(eng) || "gaussdb_mysql".equals(eng)
            || urlLow.startsWith("jdbc:mysql:") || urlLow.startsWith("jdbc:mariadb:")) {
            if (!props.containsKey("connectTimeout")) {
                props.setProperty("connectTimeout", msStr);
            }
        } else if ("sqlserver".equals(eng) || urlLow.startsWith("jdbc:sqlserver:")) {
            if (!props.containsKey("loginTimeout")) {
                props.setProperty("loginTimeout", secStr);
            }
        } else if ("oracle".equals(eng) || urlLow.startsWith("jdbc:oracle:")) {
            if (!props.containsKey("oracle.net.CONNECT_TIMEOUT")) {
                props.setProperty("oracle.net.CONNECT_TIMEOUT", msStr);
            }
        } else if ("dm".equals(eng) || urlLow.startsWith("jdbc:dm:")) {
            if (!props.containsKey("connectTimeout")) {
                props.setProperty("connectTimeout", msStr);
            }
        }
    }

    private static String normalizeMySQLJavaCharset(String raw) {
        if (raw == null) {
            return "";
        }
        String trimmed = raw.trim();
        if (trimmed.length() == 0) {
            return "";
        }
        String low = trimmed.toLowerCase(Locale.ENGLISH);
        if ("utf8mb4".equals(low) || "utf8mb3".equals(low) || "utf8".equals(low) || "utf-8".equals(low) || "utf_8".equals(low)) {
            return "UTF-8";
        }
        if ("utf16".equals(low) || "utf-16".equals(low) || "utf_16".equals(low)) {
            return "UTF-16";
        }
        if ("utf16le".equals(low) || "utf-16le".equals(low) || "utf_16le".equals(low)) {
            return "UTF-16LE";
        }
        if ("utf32".equals(low) || "utf-32".equals(low) || "utf_32".equals(low)) {
            return "UTF-32";
        }
        if ("latin1".equals(low)) {
            return "Cp1252";
        }
        if ("latin2".equals(low)) {
            return "ISO-8859-2";
        }
        if ("latin5".equals(low)) {
            return "ISO-8859-9";
        }
        if ("latin7".equals(low)) {
            return "ISO-8859-13";
        }
        if ("ascii".equals(low)) {
            return "US-ASCII";
        }
        if ("gbk".equals(low)) {
            return "GBK";
        }
        if ("gb2312".equals(low)) {
            return "GB2312";
        }
        if ("gb18030".equals(low)) {
            return "GB18030";
        }
        if ("big5".equals(low)) {
            return "Big5";
        }
        if ("sjis".equals(low)) {
            return "SJIS";
        }
        if ("cp932".equals(low)) {
            return "MS932";
        }
        if ("ujis".equals(low)) {
            return "EUC_JP";
        }
        if ("eucjpms".equals(low)) {
            return "EUC_JP_Solaris";
        }
        if ("euckr".equals(low)) {
            return "EUC_KR";
        }
        if ("koi8r".equals(low)) {
            return "KOI8_R";
        }
        if ("koi8u".equals(low)) {
            return "KOI8_U";
        }
        if ("tis620".equals(low)) {
            return "TIS620";
        }
        if ("greek".equals(low)) {
            return "ISO-8859-7";
        }
        if ("hebrew".equals(low)) {
            return "ISO-8859-8";
        }
        if ("macce".equals(low)) {
            return "MacCentralEurope";
        }
        if ("macroman".equals(low)) {
            return "MacRoman";
        }
        if ("cp850".equals(low)) {
            return "Cp850";
        }
        if ("cp852".equals(low)) {
            return "Cp852";
        }
        if ("cp866".equals(low)) {
            return "Cp866";
        }
        if ("cp1250".equals(low)) {
            return "Cp1250";
        }
        if ("cp1251".equals(low)) {
            return "Cp1251";
        }
        if ("cp1256".equals(low)) {
            return "Cp1256";
        }
        if ("cp1257".equals(low)) {
            return "Cp1257";
        }
        if ("binary".equals(low)) {
            return "ISO-8859-1";
        }
        return trimmed;
    }

    private static String normalizeMySQLCharsetConfig(Properties props, String engine, String url) {
        String eng = engine != null ? engine.toLowerCase(Locale.ENGLISH) : "";
        String urlLow = url != null ? url.toLowerCase(Locale.ENGLISH) : "";
        boolean isMysql = "mysql".equals(eng) || "mariadb".equals(eng) || "gaussdb_mysql".equals(eng)
            || urlLow.startsWith("jdbc:mysql:") || urlLow.startsWith("jdbc:mariadb:");
        if (!isMysql) {
            return url;
        }
        if (props != null) {
            String explicitVal = null;
            boolean hasCanonical = false;
            List removeKeys = new ArrayList();
            for (Enumeration en = props.propertyNames(); en.hasMoreElements();) {
                String k = String.valueOf(en.nextElement());
                if (!"characterencoding".equals(k.toLowerCase(Locale.ENGLISH))) {
                    continue;
                }
                String v = props.getProperty(k);
                String trimmed = v != null ? v.trim() : "";
                if ("characterEncoding".equals(k)) {
                    if (trimmed.length() > 0) {
                        explicitVal = trimmed;
                        hasCanonical = true;
                    }
                } else {
                    removeKeys.add(k);
                    if (!hasCanonical && trimmed.length() > 0) {
                        explicitVal = trimmed;
                    }
                }
            }
            for (int i = 0; i < removeKeys.size(); i++) {
                props.remove(removeKeys.get(i));
            }
            if (explicitVal != null && explicitVal.length() > 0) {
                props.setProperty("characterEncoding", normalizeMySQLJavaCharset(explicitVal));
            }
        }
        if (url == null || !(urlLow.startsWith("jdbc:mysql:") || urlLow.startsWith("jdbc:mariadb:"))) {
            return url;
        }
        int qIdx = url.indexOf('?');
        if (qIdx < 0) {
            return url;
        }
        String prefix = url.substring(0, qIdx + 1);
        String rest = url.substring(qIdx + 1);
        String fragment = "";
        int fIdx = rest.indexOf('#');
        if (fIdx >= 0) {
            fragment = rest.substring(fIdx);
            rest = rest.substring(0, fIdx);
        }
        if (rest.length() == 0) {
            return url;
        }
        String[] parts = rest.split("&", -1);
        boolean changed = false;
        for (int i = 0; i < parts.length; i++) {
            String part = parts[i];
            int eq = part.indexOf('=');
            if (eq <= 0) {
                continue;
            }
            String k = part.substring(0, eq);
            String v = part.substring(eq + 1);
            String kDec = urlDecodeSafe(k);
            if (!"characterencoding".equals(kDec.trim().toLowerCase(Locale.ENGLISH))) {
                continue;
            }
            String vDec = urlDecodeSafe(v);
            String norm = normalizeMySQLJavaCharset(vDec);
            if (norm.length() > 0 && !norm.equals(vDec)) {
                parts[i] = k + "=" + norm;
                changed = true;
            }
        }
        if (!changed) {
            return url;
        }
        StringBuffer sb = new StringBuffer(prefix);
        for (int i = 0; i < parts.length; i++) {
            if (i > 0) {
                sb.append('&');
            }
            sb.append(parts[i]);
        }
        sb.append(fragment);
        return sb.toString();
    }

    private static boolean isIgnoredDriverClass(String cls) {
        return "com.mysql.fabric.jdbc.FabricMySQLDriver".equals(cls);
    }

    private static String canonicalDriverAlias(String cls) {
        if ("org.hsqldb.jdbcDriver".equals(cls)) {
            return "org.hsqldb.jdbc.JDBCDriver";
        }
        if ("oracle.jdbc.driver.OracleDriver".equals(cls)) {
            return "oracle.jdbc.OracleDriver";
        }
        if ("org.apache.derby.jdbc.AutoloadedDriver".equals(cls)) {
            return "org.apache.derby.jdbc.EmbeddedDriver";
        }
        return null;
    }

    private static void markTxFailedIfAborted(Object[] sess, Throwable t, boolean savepointRecovered) {
        if (sess == null || savepointRecovered) {
            return;
        }
        if (!Boolean.TRUE.equals(sess[SESS_IN_TX])) {
            return;
        }
        String ss = extractSqlState(t);
        boolean abortState = "25P02".equals(ss) || "40001".equals(ss) || "40P01".equals(ss);
        if (!abortState) {
            String eng = sess[SESS_ENGINE] != null ? String.valueOf(sess[SESS_ENGINE]).toLowerCase(Locale.ENGLISH) : "";
            String drv = sess[SESS_DRIVER] != null ? String.valueOf(sess[SESS_DRIVER]).toLowerCase(Locale.ENGLISH) : "";
            Map server = (Map) sess[SESS_SERVER];
            String prod = server != null && server.get("product") != null
                ? String.valueOf(server.get("product")).toLowerCase(Locale.ENGLISH) : "";
            if ("postgresql".equals(eng) || "opengauss".equals(eng) || "gaussdb".equals(eng) || "kingbase".equals(eng)
                || drv.indexOf("postgresql") >= 0 || drv.indexOf("opengauss") >= 0 || drv.indexOf("kingbase") >= 0
                || (drv.indexOf("gaussdb") >= 0 && drv.indexOf("mysql") < 0)
                || prod.indexOf("postgresql") >= 0 || prod.indexOf("opengauss") >= 0 || prod.indexOf("kingbase") >= 0
                || (prod.indexOf("gaussdb") >= 0 && prod.indexOf("mysql") < 0)) {
                abortState = true;
            }
        }
        if (abortState) {
            synchronized (sess[SESS_LOCK]) {
                sess[SESS_TX_FAILED] = Boolean.TRUE;
            }
        }
    }

    private static boolean checkConnectionAlive(Connection conn, int timeoutSec) {
        try {
            if (conn.isClosed()) {
                return false;
            }
        } catch (Throwable ignored) {
            return false;
        }
        try {
            Method m = Connection.class.getMethod("isValid", new Class[]{Integer.TYPE});
            Object res = m.invoke(conn, new Object[]{new Integer(timeoutSec)});
            if (res instanceof Boolean) {
                return ((Boolean) res).booleanValue();
            }
        } catch (Throwable ignored) {
        }
        Statement st = null;
        ResultSet rs = null;
        try {
            st = conn.createStatement();
            try { st.setQueryTimeout(timeoutSec); } catch (Throwable ignored) {}
            rs = st.executeQuery("SELECT 1");
            return true;
        } catch (Throwable ignored) {
            try {
                conn.getMetaData().getDatabaseProductVersion();
                return true;
            } catch (Throwable ignored2) {
                return false;
            }
        } finally {
            quietCloseRs(rs);
            quietCloseStmt(st);
        }
    }

    private static boolean rollbackGuard(Connection conn, Object[] sess, String sid, boolean startedTempTx, Savepoint sp) {
        if (sp != null) {
            try {
                conn.rollback(sp);
                try { conn.releaseSavepoint(sp); } catch (Throwable ignored) {}
                return true;
            } catch (Throwable ignored) {
                poisonAndCloseConnection(conn, sess, sid);
                return false;
            }
        } else if (startedTempTx) {
            try {
                conn.rollback();
            } catch (Throwable ignored) {
                poisonAndCloseConnection(conn, sess, sid);
                return false;
            }
            try {
                conn.setAutoCommit(true);
            } catch (Throwable ignored) {
                poisonAndCloseConnection(conn, sess, sid);
                return false;
            }
            return true;
        }
        return true;
    }

    private static void poisonAndCloseConnection(Connection conn, Object[] sess, String sid) {
        if (sess != null) {
            sess[SESS_IN_TX] = Boolean.FALSE;
            sess[SESS_TX_FAILED] = Boolean.FALSE;
        }
        if (sid != null && sid.length() > 0) {
            removeAndCloseSession(sid);
        } else {
            quietCloseConn(conn);
        }
    }

    private static void commitGuard(Connection conn, boolean startedTempTx, Savepoint sp) throws SQLException {
        if (sp != null) {
            try { conn.releaseSavepoint(sp); } catch (Throwable ignored) {}
        } else if (startedTempTx) {
            conn.commit();
            try { conn.setAutoCommit(true); } catch (Throwable ignored) {}
        }
    }

    private static List collectWarnings(Statement stmt) {
        List out = new ArrayList();
        try {
            SQLWarning w = stmt.getWarnings();
            int count = 0;
            while (w != null && count < 8) {
                String msg = w.getMessage();
                if (msg != null && msg.length() > 0) {
                    out.add(msg);
                }
                w = w.getNextWarning();
                count++;
            }
        } catch (Throwable ignored) {
        }
        return out;
    }

    private static Object[] lookupSession(String sid) {
        if (sid == null || sid.length() == 0) {
            return null;
        }
        List expiredList;
        Object[] expired = null;
        Object[] found = null;
        synchronized (STATE_LOCK) {
            expiredList = collectExpiredIdleSessionsLocked();
            Object[] s = (Object[]) SESSIONS.get(sid);
            if (s != null) {
                long last = ((Long) s[SESS_LAST_USED]).longValue();
                long idleLimit = (s.length > SESS_IDLE_MS && s[SESS_IDLE_MS] instanceof Long)
                    ? ((Long) s[SESS_IDLE_MS]).longValue()
                    : (Boolean.TRUE.equals(s[SESS_BORROWED]) ? BORROW_SESSION_IDLE_MS : SESSION_IDLE_MS);
                boolean allowExpire = !Boolean.TRUE.equals(s[SESS_BUSY]) && !Boolean.TRUE.equals(s[SESS_CLOSING])
                    && (Boolean.TRUE.equals(s[SESS_BORROWED]) || !Boolean.TRUE.equals(s[SESS_IN_TX]));
                if (allowExpire && System.currentTimeMillis() - last > idleLimit) {
                    SESSIONS.remove(sid);
                    expired = s;
                } else {
                    found = s;
                }
            }
        }
        closeSessionList(expiredList);
        if (expired != null) {
            closeSessionResources(expired);
        }
        return found;
    }

    private static void touchSession(Object[] sess) {
        synchronized (STATE_LOCK) {
            sess[SESS_LAST_USED] = new Long(System.currentTimeMillis());
        }
    }

    private static boolean acquireSessionBusy(Object[] sess) {
        synchronized (sess[SESS_LOCK]) {
            if (Boolean.TRUE.equals(sess[SESS_BUSY]) || Boolean.TRUE.equals(sess[SESS_CLOSING])) {
                return false;
            }
            sess[SESS_BUSY] = Boolean.TRUE;
            sess[SESS_CANCELLED] = Boolean.FALSE;
            sess[SESS_ACTIVE_STMT] = null;
            return true;
        }
    }

    private static void setSessionActiveStmt(Object[] sess, Statement stmt) {
        synchronized (sess[SESS_LOCK]) {
            sess[SESS_ACTIVE_STMT] = stmt;
        }
    }

    private static void clearSessionActiveStmt(Object[] sess) {
        synchronized (sess[SESS_LOCK]) {
            sess[SESS_ACTIVE_STMT] = null;
        }
    }

    private static boolean isSessionCancelled(Object[] sess) {
        synchronized (sess[SESS_LOCK]) {
            return Boolean.TRUE.equals(sess[SESS_CANCELLED]);
        }
    }

    private static void releaseSessionBusy(Object[] sess) {
        boolean shouldClose = false;
        synchronized (sess[SESS_LOCK]) {
            sess[SESS_ACTIVE_STMT] = null;
            sess[SESS_BUSY] = Boolean.FALSE;
            sess[SESS_CANCELLED] = Boolean.FALSE;
            if (Boolean.TRUE.equals(sess[SESS_CLOSING])) {
                shouldClose = true;
            }
        }
        if (shouldClose) {
            closeSessionResources(sess);
        }
    }

    private static String registerCursor(Object[] sess, Statement stmt, ResultSet rs, List cols, Object[] lookahead, boolean eof) {
        Object[] evicted = null;
        String qid;
        synchronized (sess[SESS_LOCK]) {
            Map cursors = (Map) sess[SESS_CURSORS];
            evictIdleCursorsLocked(cursors);
            if (cursors.size() >= MAX_CURSORS_PER_SESSION) {
                Iterator it = cursors.entrySet().iterator();
                if (it.hasNext()) {
                    Map.Entry oldest = (Map.Entry) it.next();
                    evicted = (Object[]) oldest.getValue();
                    it.remove();
                }
            }
            synchronized (STATE_LOCK) {
                cursorSeq++;
                qid = "c" + cursorSeq;
            }
            Object[] cur = new Object[CUR_SIZE];
            cur[CUR_ID] = qid;
            cur[CUR_STMT] = stmt;
            cur[CUR_RS] = rs;
            cur[CUR_COLS] = cols;
            cur[CUR_LOOKAHEAD] = lookahead;
            cur[CUR_EOF] = Boolean.valueOf(eof);
            cur[CUR_LAST_USED] = new Long(System.currentTimeMillis());
            cursors.put(qid, cur);
        }
        if (evicted != null) {
            closeCursorResources(evicted);
        }
        return qid;
    }

    private static void evictIdleCursorsLocked(Map cursors) {
        long now = System.currentTimeMillis();
        List toClose = new ArrayList();
        for (Iterator it = cursors.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            Object[] cur = (Object[]) e.getValue();
            if (now - ((Long) cur[CUR_LAST_USED]).longValue() > CURSOR_IDLE_MS) {
                toClose.add(cur);
                it.remove();
            }
        }
        for (int i = 0; i < toClose.size(); i++) {
            closeCursorResources((Object[]) toClose.get(i));
        }
    }

    private static void removeAndCloseCursor(Object[] sess, String qid) {
        Object[] cur;
        synchronized (sess[SESS_LOCK]) {
            Map cursors = (Map) sess[SESS_CURSORS];
            cur = (Object[]) cursors.remove(qid);
        }
        if (cur != null) {
            closeCursorResources(cur);
        }
    }

    private static void closeAllSessionCursors(Object[] sess) {
        List toClose = new ArrayList();
        synchronized (sess[SESS_LOCK]) {
            Map cursors = (Map) sess[SESS_CURSORS];
            for (Iterator it = cursors.values().iterator(); it.hasNext();) {
                toClose.add(it.next());
            }
            cursors.clear();
        }
        for (int i = 0; i < toClose.size(); i++) {
            closeCursorResources((Object[]) toClose.get(i));
        }
    }

    private static void closeCursorResources(Object[] cur) {
        if (cur == null) {
            return;
        }
        quietCloseRs((ResultSet) cur[CUR_RS]);
        quietCloseStmt((Statement) cur[CUR_STMT]);
    }

    private static void removeAndCloseSession(String sid) {
        Object[] sess;
        synchronized (STATE_LOCK) {
            sess = (Object[]) SESSIONS.remove(sid);
            STATE_LOCK.notifyAll();
        }
        if (sess == null) {
            return;
        }
        boolean deferClose = false;
        Statement active = null;
        synchronized (sess[SESS_LOCK]) {
            sess[SESS_CLOSING] = Boolean.TRUE;
            if (Boolean.TRUE.equals(sess[SESS_BUSY])) {
                sess[SESS_CANCELLED] = Boolean.TRUE;
                active = (Statement) sess[SESS_ACTIVE_STMT];
                deferClose = true;
            }
        }
        if (deferClose) {
            if (active != null) {
                try { active.cancel(); } catch (Throwable ignored) {}
            }
            return;
        }
        closeSessionResources(sess);
    }

    private static void ensureBorrowReaperLocked() {
        borrowReaperStopping = false;
        if (borrowReaperThread != null) {
            STATE_LOCK.notifyAll();
            return;
        }
        Thread t = new Thread(new DbManagerPlugin(), "db-borrow-reaper");
        t.setDaemon(true);
        borrowReaperThread = t;
        t.start();
    }

    private static long computeNextBorrowReaperSleepLocked() {
        long now = System.currentTimeMillis();
        long minPeriod = 2000L;
        long minRemaining = Long.MAX_VALUE;
        boolean hasBorrowed = false;
        for (Iterator it = SESSIONS.values().iterator(); it.hasNext();) {
            Object[] s = (Object[]) it.next();
            if (s == null || Boolean.TRUE.equals(s[SESS_CLOSING])) continue;
            if (s.length <= SESS_BORROWED || !Boolean.TRUE.equals(s[SESS_BORROWED])) continue;
            hasBorrowed = true;
            long idleLimit = (s.length > SESS_IDLE_MS && s[SESS_IDLE_MS] instanceof Long)
                ? ((Long) s[SESS_IDLE_MS]).longValue()
                : BORROW_SESSION_IDLE_MS;
            long period = idleLimit / 2L;
            if (period < 20L) period = 20L;
            if (period > 2000L) period = 2000L;
            if (period < minPeriod) minPeriod = period;
            long last = ((Long) s[SESS_LAST_USED]).longValue();
            long rem = idleLimit - (now - last);
            if (rem < 10L) rem = 10L;
            if (rem < minRemaining) minRemaining = rem;
        }
        if (!hasBorrowed) {
            return -1L;
        }
        return minRemaining < minPeriod ? minRemaining : minPeriod;
    }

    public void run() {
        try {
            while (true) {
                long sleepMs;
                List expired;
                synchronized (STATE_LOCK) {
                    if (borrowReaperStopping) {
                        return;
                    }
                    expired = collectExpiredIdleSessionsLocked();
                    sleepMs = computeNextBorrowReaperSleepLocked();
                }
                closeSessionList(expired);
                if (sleepMs < 0L) {
                    return;
                }
                synchronized (STATE_LOCK) {
                    if (borrowReaperStopping) {
                        return;
                    }
                    try {
                        STATE_LOCK.wait(sleepMs);
                    } catch (InterruptedException ie) {
                        Thread.currentThread().interrupt();
                        return;
                    } catch (Throwable ignored) {}
                }
            }
        } finally {
            synchronized (STATE_LOCK) {
                if (borrowReaperThread == Thread.currentThread()) {
                    borrowReaperThread = null;
                }
            }
        }
    }

    private static List collectExpiredIdleSessionsLocked() {
        long now = System.currentTimeMillis();
        List expired = null;
        for (Iterator it = SESSIONS.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            Object[] s = (Object[]) e.getValue();
            long idleLimit = (s.length > SESS_IDLE_MS && s[SESS_IDLE_MS] instanceof Long)
                ? ((Long) s[SESS_IDLE_MS]).longValue()
                : (Boolean.TRUE.equals(s[SESS_BORROWED]) ? BORROW_SESSION_IDLE_MS : SESSION_IDLE_MS);
            boolean allowExpire = !Boolean.TRUE.equals(s[SESS_BUSY]) && !Boolean.TRUE.equals(s[SESS_CLOSING])
                && (Boolean.TRUE.equals(s[SESS_BORROWED]) || !Boolean.TRUE.equals(s[SESS_IN_TX]));
            if (allowExpire && now - ((Long) s[SESS_LAST_USED]).longValue() > idleLimit) {
                if (expired == null) {
                    expired = new ArrayList();
                }
                expired.add(s);
                it.remove();
            }
        }
        return expired;
    }

    private static void closeSessionList(List sessions) {
        if (sessions == null) {
            return;
        }
        for (int i = 0; i < sessions.size(); i++) {
            closeSessionResources((Object[]) sessions.get(i));
        }
    }

    private static Object[] evictOneSessionLocked() {
        Object[] oldestNonTx = null;
        String oldestNonTxKey = null;
        long oldestTime = Long.MAX_VALUE;
        for (Iterator it = SESSIONS.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            Object[] s = (Object[]) e.getValue();
            if (Boolean.TRUE.equals(s[SESS_BUSY]) || Boolean.TRUE.equals(s[SESS_IN_TX]) || Boolean.TRUE.equals(s[SESS_CLOSING])) {
                continue;
            }
            long lu = ((Long) s[SESS_LAST_USED]).longValue();
            if (lu < oldestTime) {
                oldestTime = lu;
                oldestNonTx = s;
                oldestNonTxKey = (String) e.getKey();
            }
        }
        if (oldestNonTxKey != null) {
            SESSIONS.remove(oldestNonTxKey);
            return oldestNonTx;
        }
        return null;
    }

    private static void closeSessionResources(Object[] sess) {
        if (sess == null) {
            return;
        }
        closeAllSessionCursors(sess);
        Statement active;
        Connection conn;
        boolean wasInTx;
        boolean borrowed;
        Boolean origAc;
        Boolean origRo;
        Integer origIso;
        synchronized (sess[SESS_LOCK]) {
            sess[SESS_CLOSING] = Boolean.TRUE;
            active = (Statement) sess[SESS_ACTIVE_STMT];
            sess[SESS_ACTIVE_STMT] = null;
            conn = (Connection) sess[SESS_CONN];
            sess[SESS_CONN] = null;
            wasInTx = Boolean.TRUE.equals(sess[SESS_IN_TX]);
            sess[SESS_IN_TX] = Boolean.FALSE;
            sess[SESS_TX_FAILED] = Boolean.FALSE;
            borrowed = sess.length > SESS_BORROWED && Boolean.TRUE.equals(sess[SESS_BORROWED]);
            origAc = sess.length > SESS_ORIG_AC ? (Boolean) sess[SESS_ORIG_AC] : null;
            origRo = sess.length > SESS_ORIG_RO ? (Boolean) sess[SESS_ORIG_RO] : null;
            origIso = sess.length > SESS_ORIG_ISO ? (Integer) sess[SESS_ORIG_ISO] : null;
        }
        if (active != null) {
            try { active.cancel(); } catch (Throwable ignored) {}
            quietCloseStmt(active);
        }
        if (conn != null) {
            returnConnectionSafe(conn, borrowed, wasInTx, origAc, origRo, origIso);
        }
    }

    private static void closeAllResources() {
        List sessionsToClose = new ArrayList();
        List loadersToClose = new ArrayList();
        synchronized (STATE_LOCK) {
            borrowReaperStopping = true;
            for (Iterator it = SESSIONS.values().iterator(); it.hasNext();) {
                sessionsToClose.add(it.next());
            }
            SESSIONS.clear();
            STATE_LOCK.notifyAll();
            for (Iterator it = LOADER_CACHE.values().iterator(); it.hasNext();) {
                Object[] entry = (Object[]) it.next();
                if (entry != null && entry[0] instanceof ClassLoader) {
                    loadersToClose.add(entry[0]);
                }
            }
            LOADER_CACHE.clear();
            MEM_JAR_CACHE.clear();
            DRIVER_CACHE.clear();
        }
        for (int i = 0; i < sessionsToClose.size(); i++) {
            closeSessionResources((Object[]) sessionsToClose.get(i));
        }
        for (int i = 0; i < loadersToClose.size(); i++) {
            closeEvictedClassLoader((ClassLoader) loadersToClose.get(i));
        }
    }

    private static void shutdownOwnedDriverThreads(ClassLoader pluginLoader) {
        String[] cleanupClasses = new String[]{
            "com.mysql.cj.jdbc.AbandonedConnectionCleanupThread",
            "com.mysql.jdbc.AbandonedConnectionCleanupThread"
        };
        for (int i = 0; i < cleanupClasses.length; i++) {
            try {
                Class cls = Class.forName(cleanupClasses[i], false, pluginLoader);
                if (cls.getClassLoader() != pluginLoader) {
                    continue;
                }
                if (tryInvokeStaticNoArg(cls, "checkedShutdown")) {
                    continue;
                }
                if (tryInvokeStaticNoArg(cls, "uncheckedShutdown")) {
                    continue;
                }
                tryInvokeStaticNoArg(cls, "shutdown");
            } catch (Throwable ignored) {
            }
        }
    }

    private static boolean tryInvokeStaticNoArg(Class cls, String methodName) {
        try {
            Method m = cls.getMethod(methodName, new Class[0]);
            m.invoke(null, new Object[0]);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static Map defaultCapabilities(boolean supportsTx) {
        Map caps = new LinkedHashMap();
        caps.put("transactions_interactive", Boolean.valueOf(supportsTx));
        caps.put("transactions_batch", Boolean.valueOf(supportsTx));
        caps.put("cursors", Boolean.TRUE);
        caps.put("cancel", Boolean.TRUE);
        caps.put("ddl_extract", Boolean.TRUE);
        caps.put("binary_cells", Boolean.TRUE);
        caps.put("read_only_session", Boolean.TRUE);
        caps.put("structured_mutate", Boolean.TRUE);
        caps.put("meta_fallback", Boolean.TRUE);
        return caps;
    }

    private static void appendRuntimeJson(StringBuilder sb) {
        sb.append("{\"language\":\"java\",\"version\":");
        appendJsonStr(sb, System.getProperty("java.version", "1.5"));
        sb.append(",\"class_major\":").append(getJvmClassMajor()).append('}');
    }

    private static void appendSessionJson(StringBuilder sb, Object[] sess) {
        boolean inTx = Boolean.TRUE.equals(sess[SESS_IN_TX]);
        boolean txFailed = Boolean.TRUE.equals(sess[SESS_TX_FAILED]);
        boolean ro = Boolean.TRUE.equals(sess[SESS_RO]);
        boolean borrowed = sess.length > SESS_BORROWED && Boolean.TRUE.equals(sess[SESS_BORROWED]);
        String txState = txFailed ? "failed" : (inTx ? "active" : "none");
        sb.append("{\"mode\":\"stateful\",\"transaction\":\"")
            .append(txState)
            .append("\",\"read_only\":").append(ro ? "true" : "false");
        if (borrowed) {
            sb.append(",\"borrowed_from_pool\":true");
        }
        sb.append('}');
    }

    private static void appendCapabilitiesJson(StringBuilder sb, Map caps) {
        sb.append('{');
        int idx = 0;
        for (Iterator it = caps.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            if (idx++ > 0) {
                sb.append(',');
            }
            appendJsonStr(sb, String.valueOf(e.getKey()));
            sb.append(':').append(Boolean.TRUE.equals(e.getValue()) ? "true" : "false");
        }
        sb.append('}');
    }

    private static void appendStringMapJson(StringBuilder sb, Map map) {
        sb.append('{');
        int idx = 0;
        for (Iterator it = map.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            if (idx++ > 0) {
                sb.append(',');
            }
            appendJsonStr(sb, String.valueOf(e.getKey()));
            sb.append(':');
            appendJsonStr(sb, e.getValue() != null ? String.valueOf(e.getValue()) : "");
        }
        sb.append('}');
    }

    private static void appendJsonStringList(StringBuilder sb, List list) {
        sb.append('[');
        if (list != null) {
            for (int i = 0; i < list.size(); i++) {
                if (i > 0) {
                    sb.append(',');
                }
                appendJsonStr(sb, String.valueOf(list.get(i)));
            }
        }
        sb.append(']');
    }

    private static void appendJsonStr(StringBuilder sb, String s) {
        sb.append('"');
        if (s != null) {
            for (int i = 0; i < s.length(); i++) {
                char c = s.charAt(i);
                if (c == '"') {
                    sb.append("\\\"");
                } else if (c == '\\') {
                    sb.append("\\\\");
                } else if (c == '\b') {
                    sb.append("\\b");
                } else if (c == '\f') {
                    sb.append("\\f");
                } else if (c == '\n') {
                    sb.append("\\n");
                } else if (c == '\r') {
                    sb.append("\\r");
                } else if (c == '\t') {
                    sb.append("\\t");
                } else if (c < 0x20) {
                    sb.append("\\u00");
                    sb.append(hexDigit((c >> 4) & 0xF));
                    sb.append(hexDigit(c & 0xF));
                } else {
                    sb.append(c);
                }
            }
        }
        sb.append('"');
    }

    private static char hexDigit(int v) {
        return (char) (v < 10 ? ('0' + v) : ('a' + v - 10));
    }

    private static int getJvmClassMajor() {
        String prop = System.getProperty("java.class.version", "49.0");
        try {
            return (int) Double.parseDouble(prop);
        } catch (Throwable ignored) {
            return 49;
        }
    }

    private static String majorToJdk(int major) {
        if (major <= 49) return "5";
        if (major == 50) return "6";
        if (major == 51) return "7";
        if (major == 52) return "8";
        return String.valueOf(major - 44);
    }

    private static boolean isJvmIncompatibleError(Throwable t) {
        for (Throwable cur = t; cur != null; cur = cur.getCause()) {
            if (cur instanceof UnsupportedClassVersionError) {
                return true;
            }
            String msg = cur.getMessage();
            if (msg != null) {
                String low = msg.toLowerCase(Locale.ENGLISH);
                if (low.indexOf("not sequoia compliant") >= 0
                    || low.indexOf("unsupported major.minor version") >= 0
                    || low.indexOf("compiled by a more recent version of the java runtime") >= 0) {
                    return true;
                }
            }
        }
        return false;
    }

    private static boolean isNativeLinkError(Throwable t) {
        for (Throwable cur = t; cur != null; cur = cur.getCause()) {
            if (cur instanceof UnsatisfiedLinkError) {
                return true;
            }
        }
        return false;
    }

    private static String mapNativeLinkCode(Throwable t) {
        for (Throwable cur = t; cur != null; cur = cur.getCause()) {
            String msg = cur.getMessage();
            if (msg != null && msg.toLowerCase(Locale.ENGLISH).indexOf("already loaded in another classloader") >= 0) {
                return "driver_native_already_loaded";
            }
        }
        return "driver_native_load_failed";
    }

    private static String mapThrowableCode(Throwable t, boolean connecting) {
        if (isJvmIncompatibleError(t)) {
            return "driver_jvm_incompatible";
        }
        if (isNativeLinkError(t)) {
            return mapNativeLinkCode(t);
        }
        for (Throwable cur = t; cur != null; cur = cur.getCause()) {
            String cname = cur.getClass().getName();
            if (cname.indexOf("ClassNotFound") >= 0 || cname.indexOf("NoClassDefFound") >= 0 || cname.indexOf("LinkageError") >= 0) {
                return "driver_load_failed";
            }
            if (cname.indexOf("Timeout") >= 0) {
                return "timeout";
            }
            if (cname.indexOf("SSL") >= 0 || cname.indexOf("Cert") >= 0 || cname.indexOf("PKIX") >= 0) {
                return "tls_failed";
            }
        }
        for (Throwable cur = t; cur != null; cur = cur.getCause()) {
            if (cur instanceof SQLException && "NNRTL".equals(((SQLException) cur).getSQLState())) {
                return "result_too_large";
            }
        }
        String ss = extractSqlState(t);
        String vc = extractVendorCode(t);
        String msg = formatThrowable(t).toLowerCase(Locale.ENGLISH);
        if ("25P02".equals(ss)) {
            return "transaction_state_error";
        }
        if ("25006".equals(ss)) {
            return "read_only_violation";
        }
        if ("HYT00".equals(ss) || "HYT01".equals(ss)) {
            return "timeout";
        }
        if ("26".equals(vc) || msg.indexOf("sqlite_notadb") >= 0 || msg.indexOf("file is not a database") >= 0) {
            return "connect_failed";
        }
        if ("57014".equals(ss) || "1013".equals(vc) || "1317".equals(vc) || msg.indexOf("cancel") >= 0 && msg.indexOf("query") >= 0) {
            return "cancelled";
        }
        if (ss != null && ss.startsWith("28") || "1045".equals(vc) || "1017".equals(vc)
            || msg.indexOf("access denied") >= 0 || msg.indexOf("authentication failed") >= 0 || msg.indexOf("invalid username/password") >= 0) {
            return "auth_failed";
        }
        if (msg.indexOf("ssl") >= 0 || msg.indexOf("tls") >= 0 || msg.indexOf("certificate") >= 0 || msg.indexOf("pkix") >= 0) {
            return "tls_failed";
        }
        if (ss != null && ss.startsWith("08")) {
            return connecting ? "connect_failed" : "connection_lost";
        }
        if (ss != null && ss.startsWith("23") || msg.indexOf("constraint failed") >= 0 || msg.indexOf("duplicate entry") >= 0) {
            return "constraint_violation";
        }
        if (ss != null && ss.startsWith("40") || "55P03".equals(ss) || "1213".equals(vc) || msg.indexOf("deadlock") >= 0) {
            return "transaction_conflict";
        }
        if ("42501".equals(ss) || msg.indexOf("permission denied") >= 0 || msg.indexOf("insufficient privileges") >= 0) {
            return "permission_denied";
        }
        if ("42P01".equals(ss) || "42S02".equals(ss) || "1146".equals(vc) || "942".equals(vc)
            || msg.indexOf("no such table") >= 0 || msg.indexOf("doesn't exist") >= 0) {
            return "object_not_found";
        }
        if ("42804".equals(ss) || "42883".equals(ss) || "42846".equals(ss)
            || (ss != null && ss.startsWith("22"))
            || "1366".equals(vc) || msg.indexOf("incorrect integer value") >= 0) {
            return "invalid_argument";
        }
        if ("42601".equals(ss) || "42X01".equals(ss) || "42581".equals(ss) || "42000".equals(ss)
            || "90022".equals(ss) || "90022".equals(vc)
            || ("S0001".equals(ss) && "102".equals(vc))
            || ("102".equals(vc) && msg.indexOf("syntax") >= 0)
            || "1064".equals(vc)
            || (ss != null && ss.startsWith("42"))
            || msg.indexOf("syntax error") >= 0 || msg.indexOf("incorrect syntax") >= 0
            || hasSyntaxExceptionClass(t)) {
            return "sql_syntax_error";
        }
        if (msg.indexOf("timed out") >= 0 || msg.indexOf("timeout") >= 0) {
            return "timeout";
        }
        return connecting ? "connect_failed" : "exec_failed";
    }

    private static boolean hasSyntaxExceptionClass(Throwable t) {
        for (Throwable cur = t; cur != null; cur = cur.getCause()) {
            String cname = cur.getClass().getName();
            if (cname.indexOf("SQLSyntaxErrorException") >= 0 || cname.indexOf("JdbcSQLSyntaxErrorException") >= 0) {
                return true;
            }
        }
        return false;
    }

    private static String extractSqlState(Throwable t) {
        for (Throwable cur = t; cur != null; cur = cur.getCause()) {
            if (cur instanceof SQLException) {
                String ss = ((SQLException) cur).getSQLState();
                if (ss != null && ss.length() > 0 && !"NNRTL".equals(ss)) {
                    return ss;
                }
            }
        }
        return null;
    }

    private static String extractVendorCode(Throwable t) {
        for (Throwable cur = t; cur != null; cur = cur.getCause()) {
            if (cur instanceof SQLException) {
                int code = ((SQLException) cur).getErrorCode();
                if (code != 0) {
                    return String.valueOf(code);
                }
            }
        }
        return null;
    }

    private static String formatThrowable(Throwable t) {
        if (t == null) {
            return "unknown error";
        }
        String msg = t.getMessage();
        if (msg != null && msg.length() > 0) {
            return t.getClass().getSimpleName() + ": " + msg;
        }
        return t.getClass().getName();
    }

    private static void emitSuccess(Map out, boolean nativeTypes, String sid, String json) {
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
        putStr(out, nativeTypes, "ok", "1");
        putStr(out, nativeTypes, "mode", "stateful");
        putStr(out, nativeTypes, "sid", sid != null ? sid : "");
        out.put("rj", wire);
        if (z.length() > 0) {
            putStr(out, nativeTypes, "z", z);
        }
        putStr(out, nativeTypes, "sz", String.valueOf(origSize));
    }

    private static void emitError(Map out, boolean nativeTypes, String code, String message, String sqlState, String vendorCode) {
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "mode", "stateful");
        putStr(out, nativeTypes, "error_code", code != null && code.length() > 0 ? code : "exec_failed");
        putStr(out, nativeTypes, "error_message", message != null && message.length() > 0 ? message : code);
        if (sqlState != null && sqlState.length() > 0) {
            putStr(out, nativeTypes, "sql_state", sqlState);
        }
        if (vendorCode != null && vendorCode.length() > 0) {
            putStr(out, nativeTypes, "vendor_code", vendorCode);
        }
    }

    private static void emitErrorWithIndex(Map out, boolean nativeTypes, String code, String message, String sqlState, String vendorCode, int failedIndex) {
        emitError(out, nativeTypes, code, message, sqlState, vendorCode);
        if (failedIndex >= 0) {
            putStr(out, nativeTypes, "failed_index", String.valueOf(failedIndex));
        }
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

    private static String base64Encode(byte[] data) {
        if (data == null || data.length == 0) {
            return "";
        }
        StringBuilder sb = new StringBuilder(((data.length + 2) / 3) * 4);
        int i = 0;
        while (i < data.length) {
            int b0 = data[i++] & 0xFF;
            int has1 = i < data.length ? 1 : 0;
            int b1 = has1 == 1 ? (data[i++] & 0xFF) : 0;
            int has2 = i < data.length ? 1 : 0;
            int b2 = has2 == 1 ? (data[i++] & 0xFF) : 0;
            int triple = (b0 << 16) | (b1 << 8) | b2;
            sb.append(B64_CHARS[(triple >> 18) & 0x3F]);
            sb.append(B64_CHARS[(triple >> 12) & 0x3F]);
            sb.append(has1 == 1 ? B64_CHARS[(triple >> 6) & 0x3F] : '=');
            sb.append(has2 == 1 ? B64_CHARS[triple & 0x3F] : '=');
        }
        return sb.toString();
    }

    private static byte[] base64Decode(String s) {
        if (s == null || s.length() == 0) {
            return new byte[0];
        }
        ByteArrayOutputStream out = new ByteArrayOutputStream((s.length() * 3) / 4);
        int buf = 0;
        int bits = 0;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '=') {
                break;
            }
            if (c >= 128) {
                continue;
            }
            int v = B64_DEC[c];
            if (v < 0) {
                continue;
            }
            buf = (buf << 6) | v;
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out.write((buf >> bits) & 0xFF);
            }
        }
        return out.toByteArray();
    }

    private static int utf8ByteLength(String s) {
        int len = 0;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c <= 0x7F) {
                len += 1;
            } else if (c <= 0x7FF) {
                len += 2;
            } else if (c >= 0xD800 && c <= 0xDBFF && i + 1 < s.length()) {
                char c2 = s.charAt(i + 1);
                if (c2 >= 0xDC00 && c2 <= 0xDFFF) {
                    len += 4;
                    i++;
                } else {
                    len += 3;
                }
            } else {
                len += 3;
            }
        }
        return len;
    }

    private static int charUtf8Bytes(char c) {
        if (c <= 0x7F) return 1;
        if (c <= 0x7FF) return 2;
        return 3;
    }

    private static void addUnique(List list, String item) {
        if (item != null && item.length() > 0 && !list.contains(item)) {
            list.add(item);
        }
    }

    private static String firstNonEmpty(String a, String b, String c) {
        if (a != null && a.trim().length() > 0) return a.trim();
        if (b != null && b.trim().length() > 0) return b.trim();
        if (c != null && c.trim().length() > 0) return c.trim();
        return "";
    }

    private static String safeMetaStr(String s) {
        return s != null ? s : "";
    }

    private static int clamp(int v, int lo, int hi) {
        return v < lo ? lo : (v > hi ? hi : v);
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
        if (v == null) {
            return "";
        }
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            try {
                return new String(b, "UTF-8");
            } catch (Throwable ignored) {
                return new String(b);
            }
        }
        return String.valueOf(v);
    }

    private static String argStr(Map args, String key, String def) {
        if (args == null) {
            return def;
        }
        Object v = args.get(key);
        if (v == null) {
            return def;
        }
        String s = valToStr(v);
        return s.length() > 0 ? s : def;
    }

    private static String nullableArgStr(Map args, String key) {
        if (args == null) {
            return null;
        }
        Object v = args.get(key);
        if (v == null) {
            return null;
        }
        String s = valToStr(v);
        return s.length() > 0 ? s : null;
    }

    private static int argInt(Map args, String key, int def) {
        if (args == null) {
            return def;
        }
        Object v = args.get(key);
        if (v instanceof Number) {
            return ((Number) v).intValue();
        }
        String s = argStr(args, key, "").trim();
        if (s.length() == 0) {
            return def;
        }
        try {
            return Integer.parseInt(s);
        } catch (Throwable ignored) {
            return def;
        }
    }

    private static long argLong(Map args, String key, long def) {
        if (args == null) {
            return def;
        }
        Object v = args.get(key);
        if (v instanceof Number) {
            return ((Number) v).longValue();
        }
        String s = argStr(args, key, "").trim();
        if (s.length() == 0) {
            return def;
        }
        try {
            return Long.parseLong(s);
        } catch (Throwable ignored) {
            return def;
        }
    }

    private static boolean argBool(Map args, String key, boolean def) {
        if (args == null) {
            return def;
        }
        return toBool(args.get(key), def);
    }

    private static boolean toBool(Object v, boolean def) {
        if (v == null) {
            return def;
        }
        if (v instanceof Boolean) {
            return ((Boolean) v).booleanValue();
        }
        if (v instanceof Number) {
            return ((Number) v).intValue() != 0;
        }
        String s = valToStr(v).trim().toLowerCase(Locale.ENGLISH);
        if ("1".equals(s) || "true".equals(s) || "yes".equals(s)) {
            return true;
        }
        if ("0".equals(s) || "false".equals(s) || "no".equals(s)) {
            return false;
        }
        return def;
    }

    private static Map argMap(Map args, String key) {
        if (args == null) {
            return null;
        }
        Object v = args.get(key);
        return (v instanceof Map) ? (Map) v : null;
    }

    private static List argList(Map args, String key) {
        if (args == null) {
            return null;
        }
        Object v = args.get(key);
        return (v instanceof List) ? (List) v : null;
    }

    private static List argStringList(Map args, String key) {
        List out = new ArrayList();
        if (args == null) {
            return out;
        }
        Object v = args.get(key);
        if (v instanceof List) {
            List raw = (List) v;
            for (int i = 0; i < raw.size(); i++) {
                String s = valToStr(raw.get(i));
                if (s.length() > 0) {
                    out.add(s);
                }
            }
        } else if (v instanceof String || v instanceof byte[]) {
            String s = valToStr(v).trim();
            if (s.length() > 0) {
                out.add(s);
            }
        }
        return out;
    }

    private static void quietCloseRs(ResultSet rs) {
        if (rs != null) {
            try { rs.close(); } catch (Throwable ignored) {}
        }
    }

    private static void quietCloseStmt(Statement st) {
        if (st != null) {
            try { st.close(); } catch (Throwable ignored) {}
        }
    }

    private static void quietCloseConn(Connection c) {
        if (c != null) {
            try { c.close(); } catch (Throwable ignored) {}
        }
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
