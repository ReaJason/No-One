import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.PrintStream;
import java.io.PrintWriter;
import java.io.StringWriter;
import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.net.URL;
import java.net.URLStreamHandler;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Enumeration;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.locks.ReentrantLock;
import java.util.jar.Attributes;
import java.util.jar.Manifest;
import java.util.zip.CRC32;
import java.util.zip.DataFormatException;
import java.util.zip.Inflater;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;

/**
 * JAR host plugin (java.code_exec.jar.host v1.0.0) backing java.jar v1.0.0.
 *
 * Single top-level class, Java 1.5 compatible (major 49.0), zero inner/anonymous/synthetic classes.
 */
public final class JavaCodeExecJarHostPlugin extends ClassLoader implements Runnable {

    private static final long MAX_DISK_JAR_BYTES = 128L * 1024L * 1024L;
    private static final int MAX_MEM_JAR_BYTES = 16 * 1024 * 1024;
    private static final int MAX_ENTRIES = 65536;
    private static final long MAX_TOTAL_UNCOMPRESSED = 512L * 1024L * 1024L;
    private static final int MAX_SINGLE_ENTRY_UNCOMP_BYTES = 64 * 1024 * 1024;
    private static final long HIGH_VOLUME_THRESHOLD = 4L * 1024L * 1024L;
    private static final int MAX_RATIO = 100;
    private static final int MAX_PAGE_LIMIT = 500;
    private static final int MAX_RESULT_BYTES = 160 * 1024;
    private static final int MAX_STREAM_CAPTURE_BYTES = 256 * 1024;
    private static final int MAX_STACK_BYTES = 64 * 1024;
    private static final int DEFAULT_TIMEOUT_MS = 10000;
    private static final int MAX_TIMEOUT_MS = 60000;
    private static final int MAX_HUNG_THREADS = 8;
    private static final String HEX = "0123456789abcdef";

    private static final Method NIO_FILE_TO_PATH;
    private static final Method NIO_PATH_TO_REAL;
    private static final Method NIO_FILES_IS_SYMLINK;
    private static final Object NIO_EMPTY_LINK_OPTS;
    private static final ReentrantLock LOCAL_CAPTURE_LOCK = new ReentrantLock();

    static {
        Method f2p = null;
        Method p2r = null;
        Method isSym = null;
        Object emptyOpts = null;
        try {
            Class pathCls = Class.forName("java.nio.file.Path");
            Class filesCls = Class.forName("java.nio.file.Files");
            Class linkOptCls = Class.forName("java.nio.file.LinkOption");
            Object opts = Array.newInstance(linkOptCls, 0);
            f2p = File.class.getMethod("toPath", new Class[0]);
            p2r = pathCls.getMethod("toRealPath", new Class[]{opts.getClass()});
            isSym = filesCls.getMethod("isSymbolicLink", new Class[]{pathCls});
            emptyOpts = opts;
        } catch (Throwable ignored) {}
        NIO_FILE_TO_PATH = f2p;
        NIO_PATH_TO_REAL = p2r;
        NIO_FILES_IS_SYMLINK = isSym;
        NIO_EMPTY_LINK_OPTS = emptyOpts;
    }

    // Dispatcher role
    private volatile Object hostRef;
    private final Object hungLock;
    private int hungThreads;

    // JAR ClassLoader role
    private final String mode;
    private final String jarId;
    private final ZipFile diskZip;
    private byte[] memZipBytes;
    private final Map memEntries;
    private final Map logicalToPhysical;
    private final List classNames;
    private final List resourceNames;
    private final String mainClass;
    private final boolean multiRelease;
    private final int jvmFeature;
    private volatile boolean closed;
    private volatile URLStreamHandler memUrlHandler;
    private volatile boolean memUrlHandlerDenied;

    // Worker role
    private final JavaCodeExecJarHostPlugin rootOwner;
    private final JavaCodeExecJarHostPlugin workerLoader;
    private final String workerClass;
    private final String workerMethod;
    private final boolean workerIsMain;
    private List workerArgStrings;
    private Object captureHost;
    private Object captureSlot;
    private boolean workerFinished;
    private boolean countedAsHung;
    private volatile boolean workerDone;
    private volatile boolean workerOk;
    private volatile String workerErrCode;
    private volatile String workerErrMsg;
    private volatile String workerResult;
    private volatile String workerResultType;
    private volatile String workerExClass;
    private volatile String workerExMsg;
    private volatile String workerStack;
    private volatile String workerStackTrunc;

    public JavaCodeExecJarHostPlugin() {
        super();
        this.hungLock = new Object();
        this.hungThreads = 0;
        this.mode = null;
        this.jarId = null;
        this.diskZip = null;
        this.memZipBytes = null;
        this.memEntries = null;
        this.logicalToPhysical = null;
        this.classNames = null;
        this.resourceNames = null;
        this.mainClass = "";
        this.multiRelease = false;
        this.jvmFeature = 8;
        this.rootOwner = null;
        this.workerLoader = null;
        this.workerClass = null;
        this.workerMethod = null;
        this.workerIsMain = false;
        this.workerArgStrings = null;
    }

    JavaCodeExecJarHostPlugin(
            ClassLoader parent,
            String mode,
            String jarId,
            ZipFile diskZip,
            byte[] memZipBytes,
            Map memEntries,
            Map logicalToPhysical,
            List classNames,
            List resourceNames,
            String mainClass,
            boolean multiRelease,
            int jvmFeature) {
        super(parent);
        this.hungLock = null;
        this.mode = mode;
        this.jarId = jarId;
        this.diskZip = diskZip;
        this.memZipBytes = memZipBytes;
        this.memEntries = memEntries;
        this.logicalToPhysical = logicalToPhysical;
        this.classNames = classNames;
        this.resourceNames = resourceNames;
        this.mainClass = mainClass == null ? "" : mainClass;
        this.multiRelease = multiRelease;
        this.jvmFeature = jvmFeature;
        this.rootOwner = null;
        this.workerLoader = null;
        this.workerClass = null;
        this.workerMethod = null;
        this.workerIsMain = false;
        this.workerArgStrings = null;
    }

    JavaCodeExecJarHostPlugin(
            JavaCodeExecJarHostPlugin rootOwner,
            JavaCodeExecJarHostPlugin workerLoader,
            String workerClass,
            String workerMethod,
            boolean workerIsMain,
            List workerArgStrings) {
        super();
        this.hungLock = null;
        this.mode = null;
        this.jarId = null;
        this.diskZip = null;
        this.memZipBytes = null;
        this.memEntries = null;
        this.logicalToPhysical = null;
        this.classNames = null;
        this.resourceNames = null;
        this.mainClass = "";
        this.multiRelease = false;
        this.jvmFeature = 8;
        this.rootOwner = rootOwner;
        this.workerLoader = workerLoader;
        this.workerClass = workerClass;
        this.workerMethod = workerMethod;
        this.workerIsMain = workerIsMain;
        this.workerArgStrings = workerArgStrings;
    }

    private int currentHungThreads() {
        if (hungLock == null) return 0;
        synchronized (hungLock) {
            return hungThreads;
        }
    }

    private synchronized void clearWorkerInputs() {
        this.workerArgStrings = null;
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String cmd = (String) ctx[0];
        if ("host_bind".equals(cmd)) {
            if (ctx.length >= 2) this.hostRef = ctx[1];
            return true;
        }
        if ("hung_threads".equals(cmd)) {
            if (ctx.length >= 2 && ctx[1] instanceof Object[]) {
                ((Object[]) ctx[1])[0] = Integer.valueOf(currentHungThreads());
            }
            return true;
        }
        if ("jar_close".equals(cmd)) {
            closeJar();
            return true;
        }
        if ("close".equals(cmd)) {
            if (jarId != null) closeJar();
            return true;
        }
        if ("exec".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        if ("memjar_stream".equals(cmd) && ctx.length >= 3) {
            if (closed) return false;
            Object h = this.hostRef;
            if (h != null && jarId != null) {
                try {
                    if (!h.equals(new Object[]{"get_jar", jarId, new Object[1]})) {
                        return false;
                    }
                } catch (Throwable ignored) {
                    return false;
                }
            }
            String reqPath = stringVal(ctx[1]);
            String clean = reqPath;
            while (clean.startsWith("/")) clean = clean.substring(1);
            if (jarId != null && clean.startsWith(jarId + "/")) {
                clean = clean.substring(jarId.length() + 1);
            }
            try {
                byte[] data = readLogicalEntryChecked(clean);
                if (data != null) {
                    if (ctx[2] instanceof Object[]) {
                        Object[] arr = (Object[]) ctx[2];
                        if (arr.length > 0) arr[0] = data;
                    } else {
                        ctx[2] = data;
                    }
                    return true;
                }
            } catch (Throwable ignored) {}
            return false;
        }
        return false;
    }

    private synchronized void closeJar() {
        closed = true;
        this.hostRef = null;
        this.memZipBytes = null;
        if (diskZip != null) {
            try { diskZip.close(); } catch (IOException ignored) {}
        }
        if (memEntries != null) {
            memEntries.clear();
        }
        if (logicalToPhysical != null) {
            logicalToPhysical.clear();
        }
        if (classNames != null) {
            classNames.clear();
        }
        if (resourceNames != null) {
            resourceNames.clear();
        }
    }

    protected Class findClass(String name) throws ClassNotFoundException {
        if (closed || logicalToPhysical == null) throw new ClassNotFoundException(name);
        String entryName = name.replace('.', '/') + ".class";
        byte[] data;
        try {
            data = readLogicalEntryChecked(entryName);
        } catch (IOException ioe) {
            String msg = ioe.getMessage() != null ? ioe.getMessage() : "";
            if (msg.startsWith("ZIP_BOMB:")) {
                throw new SecurityException(msg);
            }
            throw new ClassNotFoundException(name, ioe);
        }
        if (data == null) throw new ClassNotFoundException(name);
        return defineClass(name, data, 0, data.length);
    }

    public InputStream getResourceAsStream(String name) {
        if (name == null || closed || logicalToPhysical == null) return super.getResourceAsStream(name);
        String clean = name;
        while (clean.startsWith("/")) clean = clean.substring(1);
        try {
            byte[] data = readLogicalEntryChecked(clean);
            if (data != null) return new ByteArrayInputStream(data);
        } catch (Throwable ignored) {}
        return super.getResourceAsStream(name);
    }

    protected URL findResource(String name) {
        if (name == null || closed || logicalToPhysical == null) return null;
        String clean = name;
        while (clean.startsWith("/")) clean = clean.substring(1);
        if (clean.length() == 0) return null;
        String physical = resolvePhysicalEntry(clean);
        if (physical == null) return null;
        try {
            boolean hasEntry = false;
            synchronized (this) {
                if (!closed) {
                    if (diskZip != null) {
                        hasEntry = diskZip.getEntry(physical) != null;
                    } else if (memZipBytes != null && memEntries != null) {
                        hasEntry = memEntries.get(physical) != null;
                    }
                }
            }
            if (!hasEntry) return null;
            if (memUrlHandlerDenied) return null;
            URLStreamHandler handler = getOrCreateMemUrlHandler();
            if (handler == null) return null;
            try {
                return new URL("memjar", "", -1, "/" + jarId + "/" + clean, handler);
            } catch (SecurityException se) {
                this.memUrlHandlerDenied = true;
                return null;
            }
        } catch (Throwable ignored) {}
        return null;
    }

    protected Enumeration findResources(String name) throws IOException {
        List urls = new ArrayList();
        URL u = findResource(name);
        if (u != null) {
            urls.add(u);
        }
        return Collections.enumeration(urls);
    }

    private synchronized URLStreamHandler getOrCreateMemUrlHandler() {
        if (memUrlHandler != null) return memUrlHandler;
        if (memUrlHandlerDenied) return null;
        try {
            String base = getClass().getName().replace('.', '/');
            String connInternal = base + "UrlConn";
            String handlerInternal = base + "UrlHandler";
            byte[] connBytes = buildMemJarConnClassBytes(connInternal);
            byte[] handlerBytes = buildMemJarHandlerClassBytes(handlerInternal, connInternal);
            defineClass(null, connBytes, 0, connBytes.length);
            Class handlerCls = defineClass(null, handlerBytes, 0, handlerBytes.length);
            Object handlerObj = handlerCls.newInstance();
            Field hostField = handlerCls.getField("host");
            hostField.set(handlerObj, this);
            memUrlHandler = (URLStreamHandler) handlerObj;
            return memUrlHandler;
        } catch (SecurityException se) {
            memUrlHandlerDenied = true;
            return null;
        } catch (Throwable t) {
            return null;
        }
    }

    private static byte[] buildMemJarConnClassBytes(String connInternal) throws IOException {
        ByteArrayOutputStream cpBuf = new ByteArrayOutputStream();
        DataOutputStream cp = new DataOutputStream(cpBuf);
        int next = 1;
        int uClass = next++; cpUtf8(cp, connInternal);
        int cClass = next++; cpClass(cp, uClass);
        int uSuper = next++; cpUtf8(cp, "java/net/URLConnection");
        int cSuper = next++; cpClass(cp, uSuper);
        int uInit = next++; cpUtf8(cp, "<init>");
        int uUrlCtorDesc = next++; cpUtf8(cp, "(Ljava/net/URL;)V");
        int ntSuperInit = next++; cpNameAndType(cp, uInit, uUrlCtorDesc);
        int mrSuperInit = next++; cpMethodref(cp, cSuper, ntSuperInit);
        int uCode = next++; cpUtf8(cp, "Code");
        int uHost = next++; cpUtf8(cp, "host");
        int uObjDesc = next++; cpUtf8(cp, "Ljava/lang/Object;");
        int ntHost = next++; cpNameAndType(cp, uHost, uObjDesc);
        int frHost = next++; cpFieldref(cp, cClass, ntHost);
        int uData = next++; cpUtf8(cp, "data");
        int uBytesDesc = next++; cpUtf8(cp, "[B");
        int ntData = next++; cpNameAndType(cp, uData, uBytesDesc);
        int frData = next++; cpFieldref(cp, cClass, ntData);
        int uConnected = next++; cpUtf8(cp, "connected");
        int uBoolDesc = next++; cpUtf8(cp, "Z");
        int ntConnected = next++; cpNameAndType(cp, uConnected, uBoolDesc);
        int frConnected = next++; cpFieldref(cp, cSuper, ntConnected);
        int uConnect = next++; cpUtf8(cp, "connect");
        int uVoidDesc = next++; cpUtf8(cp, "()V");
        int ntOwnConnect = next++; cpNameAndType(cp, uConnect, uVoidDesc);
        int mrOwnConnect = next++; cpMethodref(cp, cClass, ntOwnConnect);
        int uGetIs = next++; cpUtf8(cp, "getInputStream");
        int uGetIsDesc = next++; cpUtf8(cp, "()Ljava/io/InputStream;");
        int uGetLen = next++; cpUtf8(cp, "getContentLength");
        int uGetLenDesc = next++; cpUtf8(cp, "()I");
        int uGetURL = next++; cpUtf8(cp, "getURL");
        int uGetURLDesc = next++; cpUtf8(cp, "()Ljava/net/URL;");
        int ntGetURL = next++; cpNameAndType(cp, uGetURL, uGetURLDesc);
        int mrGetURL = next++; cpMethodref(cp, cSuper, ntGetURL);
        int uURL = next++; cpUtf8(cp, "java/net/URL");
        int cURL = next++; cpClass(cp, uURL);
        int uGetPath = next++; cpUtf8(cp, "getPath");
        int uStrDesc = next++; cpUtf8(cp, "()Ljava/lang/String;");
        int ntGetPath = next++; cpNameAndType(cp, uGetPath, uStrDesc);
        int mrGetPath = next++; cpMethodref(cp, cURL, ntGetPath);
        int uObj = next++; cpUtf8(cp, "java/lang/Object");
        int cObj = next++; cpClass(cp, uObj);
        int uEquals = next++; cpUtf8(cp, "equals");
        int uEqualsDesc = next++; cpUtf8(cp, "(Ljava/lang/Object;)Z");
        int ntEquals = next++; cpNameAndType(cp, uEquals, uEqualsDesc);
        int mrObjEquals = next++; cpMethodref(cp, cObj, ntEquals);
        int cBytesArr = next++; cpClass(cp, uBytesDesc);
        int uIOE = next++; cpUtf8(cp, "java/io/IOException");
        int cIOE = next++; cpClass(cp, uIOE);
        int uStrInitDesc = next++; cpUtf8(cp, "(Ljava/lang/String;)V");
        int ntIOEInit = next++; cpNameAndType(cp, uInit, uStrInitDesc);
        int mrIOEInit = next++; cpMethodref(cp, cIOE, ntIOEInit);
        int uBAIS = next++; cpUtf8(cp, "java/io/ByteArrayInputStream");
        int cBAIS = next++; cpClass(cp, uBAIS);
        int uBAISInitDesc = next++; cpUtf8(cp, "([B)V");
        int ntBAISInit = next++; cpNameAndType(cp, uInit, uBAISInitDesc);
        int mrBAISInit = next++; cpMethodref(cp, cBAIS, ntBAISInit);
        int uTag = next++; cpUtf8(cp, "memjar_stream");
        int sTag = next++; cpString(cp, uTag);
        int uErrHost = next++; cpUtf8(cp, "memory jar host unavailable");
        int sErrHost = next++; cpString(cp, uErrHost);
        int uErrEntry = next++; cpUtf8(cp, "memory jar entry not found");
        int sErrEntry = next++; cpString(cp, uErrEntry);

        // <init>(URL)
        ByteArrayOutputStream ctorBuf = new ByteArrayOutputStream();
        DataOutputStream ctor = new DataOutputStream(ctorBuf);
        ctor.writeByte(0x2a); // aload_0
        ctor.writeByte(0x2b); // aload_1
        ctor.writeByte(0xb7); ctor.writeShort(mrSuperInit);
        ctor.writeByte(0xb1); // return
        byte[] ctorCode = ctorBuf.toByteArray();

        // connect()
        ByteArrayOutputStream cnBuf = new ByteArrayOutputStream();
        DataOutputStream cn = new DataOutputStream(cnBuf);
        cn.writeByte(0x2a); // aload_0
        cn.writeByte(0xb4); cn.writeShort(frData);
        int cnIfDataNull = cnBuf.size();
        cn.writeByte(0xc6); cn.writeShort(0); // ifnull
        cn.writeByte(0xb1); // return
        int cnCheckHost = cnBuf.size();
        cn.writeByte(0x2a); // aload_0
        cn.writeByte(0xb4); cn.writeShort(frHost);
        int cnIfHostNonNull = cnBuf.size();
        cn.writeByte(0xc7); cn.writeShort(0); // ifnonnull
        cn.writeByte(0xbb); cn.writeShort(cIOE);
        cn.writeByte(0x59); // dup
        cn.writeByte(0x13); cn.writeShort(sErrHost);
        cn.writeByte(0xb7); cn.writeShort(mrIOEInit);
        cn.writeByte(0xbf); // athrow
        int cnBuildReq = cnBuf.size();
        cn.writeByte(0x06); // iconst_3
        cn.writeByte(0xbd); cn.writeShort(cObj); // anewarray Object
        cn.writeByte(0x59); // dup
        cn.writeByte(0x03); // iconst_0
        cn.writeByte(0x13); cn.writeShort(sTag); // ldc_w "memjar_stream"
        cn.writeByte(0x53); // aastore
        cn.writeByte(0x59); // dup
        cn.writeByte(0x04); // iconst_1
        cn.writeByte(0x2a); // aload_0
        cn.writeByte(0xb6); cn.writeShort(mrGetURL);
        cn.writeByte(0xb6); cn.writeShort(mrGetPath);
        cn.writeByte(0x53); // aastore
        cn.writeByte(0x4c); // astore_1
        cn.writeByte(0x2a); // aload_0
        cn.writeByte(0xb4); cn.writeShort(frHost);
        cn.writeByte(0x2b); // aload_1
        cn.writeByte(0xb6); cn.writeShort(mrObjEquals);
        int cnIfEqFail = cnBuf.size();
        cn.writeByte(0x99); cn.writeShort(0); // ifeq fail
        cn.writeByte(0x2b); // aload_1
        cn.writeByte(0x05); // iconst_2
        cn.writeByte(0x32); // aaload
        cn.writeByte(0xc1); cn.writeShort(cBytesArr); // instanceof [B
        int cnIfNotBytes = cnBuf.size();
        cn.writeByte(0x99); cn.writeShort(0); // ifeq fail
        cn.writeByte(0x2a); // aload_0
        cn.writeByte(0x2b); // aload_1
        cn.writeByte(0x05); // iconst_2
        cn.writeByte(0x32); // aaload
        cn.writeByte(0xc0); cn.writeShort(cBytesArr); // checkcast [B
        cn.writeByte(0xb5); cn.writeShort(frData);
        cn.writeByte(0x2a); // aload_0
        cn.writeByte(0x04); // iconst_1
        cn.writeByte(0xb5); cn.writeShort(frConnected);
        cn.writeByte(0xb1); // return
        int cnFail = cnBuf.size();
        cn.writeByte(0xbb); cn.writeShort(cIOE);
        cn.writeByte(0x59); // dup
        cn.writeByte(0x13); cn.writeShort(sErrEntry);
        cn.writeByte(0xb7); cn.writeShort(mrIOEInit);
        cn.writeByte(0xbf); // athrow
        byte[] cnCode = cnBuf.toByteArray();
        patchBranchOffset(cnCode, cnIfDataNull, cnCheckHost);
        patchBranchOffset(cnCode, cnIfHostNonNull, cnBuildReq);
        patchBranchOffset(cnCode, cnIfEqFail, cnFail);
        patchBranchOffset(cnCode, cnIfNotBytes, cnFail);

        // getInputStream()
        ByteArrayOutputStream gisBuf = new ByteArrayOutputStream();
        DataOutputStream gis = new DataOutputStream(gisBuf);
        gis.writeByte(0x2a); // aload_0
        gis.writeByte(0xb6); gis.writeShort(mrOwnConnect);
        gis.writeByte(0xbb); gis.writeShort(cBAIS);
        gis.writeByte(0x59); // dup
        gis.writeByte(0x2a); // aload_0
        gis.writeByte(0xb4); gis.writeShort(frData);
        gis.writeByte(0xb7); gis.writeShort(mrBAISInit);
        gis.writeByte(0xb0); // areturn
        byte[] gisCode = gisBuf.toByteArray();

        // getContentLength()
        ByteArrayOutputStream gclBuf = new ByteArrayOutputStream();
        DataOutputStream gcl = new DataOutputStream(gclBuf);
        gcl.writeByte(0x2a); // aload_0
        gcl.writeByte(0xb4); gcl.writeShort(frData);
        int gclIfNonNull = gclBuf.size();
        gcl.writeByte(0xc7); gcl.writeShort(0); // ifnonnull hasData
        gcl.writeByte(0x2a); // aload_0
        gcl.writeByte(0xb6); gcl.writeShort(mrOwnConnect);
        int gclHasData = gclBuf.size();
        gcl.writeByte(0x2a); // aload_0
        gcl.writeByte(0xb4); gcl.writeShort(frData);
        int gclIfNull = gclBuf.size();
        gcl.writeByte(0xc6); gcl.writeShort(0); // ifnull retNeg
        gcl.writeByte(0x2a); // aload_0
        gcl.writeByte(0xb4); gcl.writeShort(frData);
        gcl.writeByte(0xbe); // arraylength
        gcl.writeByte(0xac); // ireturn
        int gclEndTry = gclBuf.size();
        int gclCatch = gclBuf.size();
        gcl.writeByte(0x4c); // astore_1
        int gclRetNeg = gclBuf.size();
        gcl.writeByte(0x02); // iconst_m1
        gcl.writeByte(0xac); // ireturn
        byte[] gclCode = gclBuf.toByteArray();
        patchBranchOffset(gclCode, gclIfNonNull, gclHasData);
        patchBranchOffset(gclCode, gclIfNull, gclRetNeg);

        ByteArrayOutputStream outBuf = new ByteArrayOutputStream();
        DataOutputStream out = new DataOutputStream(outBuf);
        out.writeInt(0xCAFEBABE);
        out.writeShort(0);
        out.writeShort(49);
        out.writeShort(next);
        out.write(cpBuf.toByteArray());
        out.writeShort(0x0021); // ACC_PUBLIC | ACC_SUPER
        out.writeShort(cClass);
        out.writeShort(cSuper);
        out.writeShort(0); // interfaces
        out.writeShort(2); // fields
        out.writeShort(0x0001); out.writeShort(uHost); out.writeShort(uObjDesc); out.writeShort(0);
        out.writeShort(0x0002); out.writeShort(uData); out.writeShort(uBytesDesc); out.writeShort(0);
        out.writeShort(4); // methods
        out.writeShort(0x0001); out.writeShort(uInit); out.writeShort(uUrlCtorDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 2, 2, ctorCode, null);
        out.writeShort(0x0001); out.writeShort(uConnect); out.writeShort(uVoidDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 4, 2, cnCode, null);
        out.writeShort(0x0001); out.writeShort(uGetIs); out.writeShort(uGetIsDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 3, 1, gisCode, null);
        out.writeShort(0x0001); out.writeShort(uGetLen); out.writeShort(uGetLenDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 2, 2, gclCode, new int[]{0, gclEndTry, gclCatch, cIOE});
        out.writeShort(0); // class attrs
        out.flush();
        return outBuf.toByteArray();
    }

    private static byte[] buildMemJarHandlerClassBytes(String handlerInternal, String connInternal) throws IOException {
        ByteArrayOutputStream cpBuf = new ByteArrayOutputStream();
        DataOutputStream cp = new DataOutputStream(cpBuf);
        int next = 1;
        int uClass = next++; cpUtf8(cp, handlerInternal);
        int cClass = next++; cpClass(cp, uClass);
        int uSuper = next++; cpUtf8(cp, "java/net/URLStreamHandler");
        int cSuper = next++; cpClass(cp, uSuper);
        int uConn = next++; cpUtf8(cp, connInternal);
        int cConn = next++; cpClass(cp, uConn);
        int uInit = next++; cpUtf8(cp, "<init>");
        int uVoidDesc = next++; cpUtf8(cp, "()V");
        int ntSuperInit = next++; cpNameAndType(cp, uInit, uVoidDesc);
        int mrSuperInit = next++; cpMethodref(cp, cSuper, ntSuperInit);
        int uUrlCtorDesc = next++; cpUtf8(cp, "(Ljava/net/URL;)V");
        int ntConnInit = next++; cpNameAndType(cp, uInit, uUrlCtorDesc);
        int mrConnInit = next++; cpMethodref(cp, cConn, ntConnInit);
        int uCode = next++; cpUtf8(cp, "Code");
        int uHost = next++; cpUtf8(cp, "host");
        int uObjDesc = next++; cpUtf8(cp, "Ljava/lang/Object;");
        int ntHandlerHost = next++; cpNameAndType(cp, uHost, uObjDesc);
        int frHandlerHost = next++; cpFieldref(cp, cClass, ntHandlerHost);
        int frConnHost = next++; cpFieldref(cp, cConn, ntHandlerHost);
        int uOpenConn = next++; cpUtf8(cp, "openConnection");
        int uOpenConnDesc = next++; cpUtf8(cp, "(Ljava/net/URL;)Ljava/net/URLConnection;");

        ByteArrayOutputStream ctorBuf = new ByteArrayOutputStream();
        DataOutputStream ctor = new DataOutputStream(ctorBuf);
        ctor.writeByte(0x2a); // aload_0
        ctor.writeByte(0xb7); ctor.writeShort(mrSuperInit);
        ctor.writeByte(0xb1); // return
        byte[] ctorCode = ctorBuf.toByteArray();

        ByteArrayOutputStream ocBuf = new ByteArrayOutputStream();
        DataOutputStream oc = new DataOutputStream(ocBuf);
        oc.writeByte(0xbb); oc.writeShort(cConn);
        oc.writeByte(0x59); // dup
        oc.writeByte(0x2b); // aload_1
        oc.writeByte(0xb7); oc.writeShort(mrConnInit);
        oc.writeByte(0x59); // dup
        oc.writeByte(0x2a); // aload_0
        oc.writeByte(0xb4); oc.writeShort(frHandlerHost);
        oc.writeByte(0xb5); oc.writeShort(frConnHost);
        oc.writeByte(0xb0); // areturn
        byte[] ocCode = ocBuf.toByteArray();

        ByteArrayOutputStream outBuf = new ByteArrayOutputStream();
        DataOutputStream out = new DataOutputStream(outBuf);
        out.writeInt(0xCAFEBABE);
        out.writeShort(0);
        out.writeShort(49);
        out.writeShort(next);
        out.write(cpBuf.toByteArray());
        out.writeShort(0x0021);
        out.writeShort(cClass);
        out.writeShort(cSuper);
        out.writeShort(0);
        out.writeShort(1); // fields
        out.writeShort(0x0001); out.writeShort(uHost); out.writeShort(uObjDesc); out.writeShort(0);
        out.writeShort(2); // methods
        out.writeShort(0x0001); out.writeShort(uInit); out.writeShort(uVoidDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 1, 1, ctorCode, null);
        out.writeShort(0x0004); out.writeShort(uOpenConn); out.writeShort(uOpenConnDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 3, 2, ocCode, null);
        out.writeShort(0);
        out.flush();
        return outBuf.toByteArray();
    }

    private static void patchBranchOffset(byte[] code, int opcodePos, int targetPos) {
        int offset = targetPos - opcodePos;
        code[opcodePos + 1] = (byte) ((offset >>> 8) & 0xff);
        code[opcodePos + 2] = (byte) (offset & 0xff);
    }

    private static void writeCodeAttr(DataOutputStream out, int codeIdx, int maxStack, int maxLocals,
            byte[] code, int[] exEntry) throws IOException {
        int exLen = exEntry != null ? 8 : 0;
        out.writeShort(codeIdx);
        out.writeInt(12 + code.length + exLen);
        out.writeShort(maxStack);
        out.writeShort(maxLocals);
        out.writeInt(code.length);
        out.write(code);
        if (exEntry != null) {
            out.writeShort(1);
            out.writeShort(exEntry[0]);
            out.writeShort(exEntry[1]);
            out.writeShort(exEntry[2]);
            out.writeShort(exEntry[3]);
        } else {
            out.writeShort(0);
        }
        out.writeShort(0);
    }

    private static void cpUtf8(DataOutputStream out, String value) throws IOException {
        out.writeByte(1);
        out.writeUTF(value);
    }

    private static void cpClass(DataOutputStream out, int nameIdx) throws IOException {
        out.writeByte(7);
        out.writeShort(nameIdx);
    }

    private static void cpString(DataOutputStream out, int utf8Idx) throws IOException {
        out.writeByte(8);
        out.writeShort(utf8Idx);
    }

    private static void cpMethodref(DataOutputStream out, int classIdx, int natIdx) throws IOException {
        out.writeByte(10);
        out.writeShort(classIdx);
        out.writeShort(natIdx);
    }

    private static void cpFieldref(DataOutputStream out, int classIdx, int natIdx) throws IOException {
        out.writeByte(9);
        out.writeShort(classIdx);
        out.writeShort(natIdx);
    }

    private static void cpNameAndType(DataOutputStream out, int nameIdx, int descIdx) throws IOException {
        out.writeByte(12);
        out.writeShort(nameIdx);
        out.writeShort(descIdx);
    }

    private synchronized String resolvePhysicalEntry(String logicalName) {
        if (closed || logicalToPhysical == null || logicalName == null) return null;
        return (String) logicalToPhysical.get(logicalName);
    }

    private synchronized byte[] readLogicalEntryChecked(String logicalName) throws IOException {
        if (closed || logicalToPhysical == null || logicalName == null) return null;
        String physical = (String) logicalToPhysical.get(logicalName);
        if (physical == null) return null;
        if (diskZip != null) {
            ZipEntry ze = diskZip.getEntry(physical);
            if (ze == null) return null;
            return readZipEntryBounded(diskZip, ze);
        }
        byte[] snapBytes = this.memZipBytes;
        if (memEntries != null && snapBytes != null) {
            long[] rec = (long[]) memEntries.get(physical);
            if (rec == null) return null;
            try {
                return inflateMemEntry(snapBytes, rec);
            } catch (DataFormatException dfe) {
                throw new IOException("corrupt deflate stream: " + dfe.getMessage());
            }
        }
        return null;
    }

    private static byte[] readZipEntryBounded(ZipFile zf, ZipEntry ze) throws IOException {
        long declSize = ze.getSize();
        long compSize = ze.getCompressedSize();
        if (declSize > (long) MAX_SINGLE_ENTRY_UNCOMP_BYTES) {
            throw new IOException("ZIP_BOMB:entry uncompressed size " + declSize + " exceeds 64 MiB limit");
        }
        if (declSize > HIGH_VOLUME_THRESHOLD && compSize > 0L && (declSize / compSize) > (long) MAX_RATIO) {
            throw new IOException("ZIP_BOMB:suspicious compression ratio on entry " + ze.getName());
        }
        int maxBytes = declSize >= 0L ? (int) declSize : MAX_SINGLE_ENTRY_UNCOMP_BYTES;
        int hint = declSize >= 0L ? (int) Math.min(declSize, 65536L) : 4096;
        InputStream is = zf.getInputStream(ze);
        byte[] data;
        try {
            data = readStreamAll(is, hint, maxBytes);
        } finally {
            is.close();
        }
        if ((long) data.length > HIGH_VOLUME_THRESHOLD && compSize > 0L && ((long) data.length / compSize) > (long) MAX_RATIO) {
            throw new IOException("ZIP_BOMB:suspicious inflated compression ratio on entry " + ze.getName());
        }
        return data;
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        Object host = this.hostRef;
        if (host == null) {
            setErr(out, "host_not_bound", "JAR host requires java.code_exec.host binding");
            return;
        }
        try {
            String action = argString(args, "action", "").trim().toLowerCase();
            if ("load_disk".equals(action)) {
                handleLoadDisk(host, args, out);
                return;
            }
            if ("load_memory".equals(action)) {
                handleLoadMemory(host, args, out);
                return;
            }
            if ("list_jars".equals(action)) {
                List list = new ArrayList();
                host.equals(new Object[]{"list_jars", list});
                out.put("ok", "1");
                out.put("jars", list);
                out.put("count", String.valueOf(list.size()));
                return;
            }
            if ("list_classes".equals(action)) {
                handleListClasses(host, args, out);
                return;
            }
            if ("describe".equals(action)) {
                handleDescribe(host, args, out);
                return;
            }
            if ("invoke".equals(action)) {
                handleInvoke(host, args, out, false);
                return;
            }
            if ("run_main".equals(action)) {
                handleInvoke(host, args, out, true);
                return;
            }
            if ("unload".equals(action)) {
                String targetJarId = argString(args, "jar_id", "").trim();
                boolean force = isTrue(argString(args, "force", "0"));
                host.equals(new Object[]{"remove_jar", targetJarId, Boolean.valueOf(force), out});
                return;
            }
            if ("export_classpath_jar".equals(action)) {
                handleExportClasspathJar(host, args, out);
                return;
            }
            setErr(out, "invalid_action", "unsupported jar action: " + action);
        } catch (Throwable t) {
            String bombMsg = findZipBombMessage(t);
            if (bombMsg != null) {
                setErr(out, "zip_bomb_detected", bombMsg);
                return;
            }
            putException(out, t);
            setErr(out, "jar_error", t.getMessage() != null ? t.getMessage() : t.getClass().getName());
        } finally {
            if (!out.containsKey("duration_ms")) {
                out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            }
        }
    }

    private void handleLoadDisk(Object host, Map args, Map out) throws Exception {
        String path = argString(args, "path", "").trim();
        if (path.length() == 0 || path.indexOf('\0') >= 0) {
            setErr(out, "invalid_argument", "valid JAR file path is required");
            return;
        }
        String allowedRootsRaw = extractAllowedRoots(args);
        String canonPath;
        if (hasAllowedRoots(allowedRootsRaw)) {
            canonPath = canonicalizeWithinAllowedRoots(path, allowedRootsRaw);
            if (canonPath == null) {
                setErr(out, "path_not_allowed", "JAR path outside allowed_roots: " + path);
                return;
            }
        } else {
            String resolved = canonicalizePath(path);
            canonPath = resolved != null ? resolved : new File(path).getAbsolutePath();
        }

        File file = new File(canonPath);
        if (!file.isFile()) {
            setErr(out, "not_found", "JAR file not found: " + canonPath);
            return;
        }
        long size = file.length();
        if (size <= 0L || size > MAX_DISK_JAR_BYTES) {
            setErr(out, "payload_too_large", "disk JAR size " + size + " exceeds limit " + MAX_DISK_JAR_BYTES);
            return;
        }
        String parentKind = argString(args, "parent_kind", "jdk_only").trim().toLowerCase();
        if (parentKind.length() == 0) parentKind = "jdk_only";
        String parentJarId = extractParentJarIdsCsv(args);
        String parentLoaderId = argString(args, "parent_loader_id", "").trim();
        String parentRef = "loader".equals(parentKind) ? parentLoaderId : parentJarId;
        ClassLoader parent = resolveParent(host, parentKind, parentRef, allowedRootsRaw, out);
        if (parent == null) return;

        int jvmFeat = detectJvmFeatureVersion();
        ZipFile zf = new ZipFile(file);
        boolean okCommit = false;
        try {
            Enumeration en = zf.entries();
            int count = 0;
            long totalUncomp = 0L;
            List rawNames = new ArrayList();
            while (en.hasMoreElements()) {
                ZipEntry ze = (ZipEntry) en.nextElement();
                count++;
                if (count > MAX_ENTRIES) {
                    setErr(out, "zip_bomb_detected", "JAR exceeds max entry count " + MAX_ENTRIES);
                    return;
                }
                String name = ze.getName();
                if (!isSafeZipEntryName(name)) {
                    setErr(out, "zip_slip_detected", "unsafe JAR entry path: " + name);
                    return;
                }
                if (ze.isDirectory()) continue;
                long cSize = ze.getCompressedSize();
                long uSize = ze.getSize();
                if (uSize > (long) MAX_SINGLE_ENTRY_UNCOMP_BYTES) {
                    setErr(out, "zip_bomb_detected", "entry uncompressed size exceeds 64 MiB limit: " + name);
                    return;
                }
                if (uSize > 0L) {
                    totalUncomp += uSize;
                    if (totalUncomp > MAX_TOTAL_UNCOMPRESSED) {
                        setErr(out, "zip_bomb_detected", "JAR uncompressed size exceeds limit " + MAX_TOTAL_UNCOMPRESSED);
                        return;
                    }
                    if (uSize > HIGH_VOLUME_THRESHOLD && cSize > 0L && (uSize / cSize) > (long) MAX_RATIO) {
                        setErr(out, "zip_bomb_detected", "suspicious compression ratio on entry: " + name);
                        return;
                    }
                }
                rawNames.add(name);
            }

            String manifestMain = "";
            boolean isMultiRelease = false;
            ZipEntry mfEntry = zf.getEntry("META-INF/MANIFEST.MF");
            if (mfEntry != null) {
                byte[] mfBytes;
                try {
                    mfBytes = readZipEntryBounded(zf, mfEntry);
                } catch (IOException ioe) {
                    String bmsg = findZipBombMessage(ioe);
                    if (bmsg != null) {
                        setErr(out, "zip_bomb_detected", bmsg);
                        return;
                    }
                    throw ioe;
                }
                Manifest mf = new Manifest(new ByteArrayInputStream(mfBytes));
                Attributes attrs = mf.getMainAttributes();
                String mc = attrs.getValue("Main-Class");
                if (mc != null) manifestMain = mc.trim();
                String mr = attrs.getValue("Multi-Release");
                isMultiRelease = "true".equalsIgnoreCase(mr != null ? mr.trim() : "");
            }

            Map logicalMap = new LinkedHashMap();
            List classes = new ArrayList();
            List resources = new ArrayList();
            buildLogicalIndex(rawNames, isMultiRelease, jvmFeat, logicalMap, classes, resources);

            long curMtime = file.lastModified();
            String sha = fileSha256Hex(file);
            String newJarId = "jar_" + randomHex(8);
            String label = argString(args, "label", "").trim();
            if (label.length() == 0) label = file.getName();

            JavaCodeExecJarHostPlugin jarLoader = new JavaCodeExecJarHostPlugin(
                    parent, "disk", newJarId, zf, null, null, logicalMap, classes, resources, manifestMain, isMultiRelease, jvmFeat);
            jarLoader.hostRef = host;
            long loadedAt = System.currentTimeMillis();
            Object[] meta = new Object[]{
                jarLoader, "disk", label, canonPath, sha, String.valueOf(size),
                String.valueOf(classes.size()), String.valueOf(resources.size()),
                manifestMain, isMultiRelease ? "1" : "0", parentKind, parentJarId, String.valueOf(loadedAt),
                new Long(size), new Long(curMtime)
            };
            host.equals(new Object[]{"register_jar", newJarId, meta});
            okCommit = true;

            putLoadResponse(out, newJarId, "disk", label, canonPath, sha, size, classes.size(), resources.size(), manifestMain, isMultiRelease, parentKind, parentJarId, parentLoaderId, jvmFeat);
        } finally {
            if (!okCommit) {
                try { zf.close(); } catch (IOException ignored) {}
            }
        }
    }

    private void handleLoadMemory(Object host, Map args, Map out) throws Exception {
        byte[] jarBytes = null;
        String uploadId = argString(args, "upload_id", "").trim();
        String allowedRootsRaw = extractAllowedRoots(args);
        if (uploadId.length() > 0) {
            Object[] holder = new Object[1];
            host.equals(new Object[]{"take_upload", uploadId, holder});
            if (holder[0] instanceof byte[]) jarBytes = (byte[]) holder[0];
            if (jarBytes == null || jarBytes.length == 0) {
                setErr(out, "handle_not_found", "upload session not found, incomplete, or sha256 mismatch: " + uploadId);
                return;
            }
        } else if (args.get("jar_bytes") instanceof byte[]) {
            jarBytes = (byte[]) args.get("jar_bytes");
        } else {
            String b64 = argString(args, "jar_bytes_b64", "").trim();
            if (b64.length() > 0) jarBytes = decodeBase64(b64);
        }
        if (jarBytes == null || jarBytes.length == 0) {
            setErr(out, "invalid_argument", "jar_bytes, jar_bytes_b64, or upload_id is required");
            return;
        }
        if (jarBytes.length > MAX_MEM_JAR_BYTES) {
            setErr(out, "payload_too_large", "memory JAR exceeds limit of " + MAX_MEM_JAR_BYTES + " bytes");
            return;
        }
        String parentKind = argString(args, "parent_kind", "jdk_only").trim().toLowerCase();
        if (parentKind.length() == 0) parentKind = "jdk_only";
        String parentJarId = extractParentJarIdsCsv(args);
        String parentLoaderId = argString(args, "parent_loader_id", "").trim();
        String parentRef = "loader".equals(parentKind) ? parentLoaderId : parentJarId;
        ClassLoader parent = resolveParent(host, parentKind, parentRef, allowedRootsRaw, out);
        if (parent == null) return;

        Map parsedEntries = parseZipCentralDirectory(jarBytes, out);
        if (parsedEntries == null) return;

        int jvmFeat = detectJvmFeatureVersion();
        List rawNames = new ArrayList(parsedEntries.keySet());
        String manifestMain = "";
        boolean isMultiRelease = false;
        long[] mfRec = (long[]) parsedEntries.get("META-INF/MANIFEST.MF");
        if (mfRec != null) {
            byte[] mfBytes;
            try {
                mfBytes = inflateMemEntry(jarBytes, mfRec);
            } catch (Exception ex) {
                String bmsg = findZipBombMessage(ex);
                if (bmsg != null) {
                    setErr(out, "zip_bomb_detected", bmsg);
                    return;
                }
                throw ex;
            }
            if (mfBytes != null) {
                Manifest mf = new Manifest(new ByteArrayInputStream(mfBytes));
                Attributes attrs = mf.getMainAttributes();
                String mc = attrs.getValue("Main-Class");
                if (mc != null) manifestMain = mc.trim();
                String mr = attrs.getValue("Multi-Release");
                isMultiRelease = "true".equalsIgnoreCase(mr != null ? mr.trim() : "");
            }
        }

        Map logicalMap = new LinkedHashMap();
        List classes = new ArrayList();
        List resources = new ArrayList();
        buildLogicalIndex(rawNames, isMultiRelease, jvmFeat, logicalMap, classes, resources);

        String sha = sha256Hex(jarBytes);
        String newJarId = "jar_" + randomHex(8);
        String label = argString(args, "label", "").trim();
        if (label.length() == 0) label = "memory.jar";

        JavaCodeExecJarHostPlugin jarLoader = new JavaCodeExecJarHostPlugin(
                parent, "memory", newJarId, null, jarBytes, parsedEntries, logicalMap, classes, resources, manifestMain, isMultiRelease, jvmFeat);
        jarLoader.hostRef = host;
        long loadedAt = System.currentTimeMillis();
        Object[] meta = new Object[]{
            jarLoader, "memory", label, "", sha, String.valueOf(jarBytes.length),
            String.valueOf(classes.size()), String.valueOf(resources.size()),
            manifestMain, isMultiRelease ? "1" : "0", parentKind, parentJarId, String.valueOf(loadedAt)
        };
        host.equals(new Object[]{"register_jar", newJarId, meta});

        putLoadResponse(out, newJarId, "memory", label, "", sha, jarBytes.length, classes.size(), resources.size(), manifestMain, isMultiRelease, parentKind, parentJarId, parentLoaderId, jvmFeat);
    }

    private void putLoadResponse(Map out, String newJarId, String mode, String label, String path, String sha,
            long size, int clsCount, int resCount, String mainClass, boolean mr, String parentKind, String parentJarId, String parentLoaderId, int jvmFeat) {
        out.put("ok", "1");
        out.put("jar_id", newJarId);
        out.put("mode", mode);
        out.put("label", label);
        out.put("path", path);
        out.put("sha256", sha);
        out.put("size_bytes", String.valueOf(size));
        out.put("class_count", String.valueOf(clsCount));
        out.put("resource_count", String.valueOf(resCount));
        out.put("main_class", mainClass);
        out.put("multi_release", mr ? "1" : "0");
        out.put("jvm_feature_version", String.valueOf(jvmFeat));
        out.put("parent_kind", parentKind);
        out.put("parent_jar_id", parentJarId);
        if (parentLoaderId != null && parentLoaderId.length() > 0) {
            out.put("parent_loader_id", parentLoaderId);
        }
    }

    private void handleListClasses(Object host, Map args, Map out) {
        String targetJarId = argString(args, "jar_id", "").trim();
        JavaCodeExecJarHostPlugin jar = getJarLoader(host, targetJarId, extractAllowedRoots(args), out);
        if (jar == null) return;
        int offset = Math.max(0, parseInt(argString(args, "offset", "0"), 0));
        int limit = parseInt(argString(args, "limit", "100"), 100);
        if (limit <= 0) limit = 100;
        if (limit > MAX_PAGE_LIMIT) limit = MAX_PAGE_LIMIT;
        String query = argString(args, "query", "").trim().toLowerCase();
        boolean includeResources = isTrue(argString(args, "include_resources", "0"));

        List classSnap;
        List resSnap;
        synchronized (jar) {
            classSnap = jar.classNames != null ? new ArrayList(jar.classNames) : new ArrayList();
            resSnap = jar.resourceNames != null ? new ArrayList(jar.resourceNames) : new ArrayList();
        }

        List filtered = new ArrayList();
        for (int i = 0; i < classSnap.size(); i++) {
            String cn = (String) classSnap.get(i);
            if (query.length() == 0 || cn.toLowerCase().indexOf(query) >= 0) {
                filtered.add(cn);
            }
        }
        int totalClasses = filtered.size();
        int end = Math.min(totalClasses, offset + limit);
        List page = new ArrayList();
        for (int i = offset; i < end; i++) page.add(filtered.get(i));

        out.put("ok", "1");
        out.put("jar_id", targetJarId);
        out.put("offset", String.valueOf(offset));
        out.put("limit", String.valueOf(limit));
        out.put("total_classes", String.valueOf(totalClasses));
        out.put("classes", page);
        out.put("main_class", jar.mainClass);
        out.put("multi_release", jar.multiRelease ? "1" : "0");
        boolean hasMore = end < totalClasses;
        if (includeResources) {
            List filteredRes = new ArrayList();
            for (int i = 0; i < resSnap.size(); i++) {
                String rn = (String) resSnap.get(i);
                if (query.length() == 0 || rn.toLowerCase().indexOf(query) >= 0) {
                    filteredRes.add(rn);
                }
            }
            int totalRes = filteredRes.size();
            int resEnd = Math.min(totalRes, offset + limit);
            List resPage = new ArrayList();
            for (int i = offset; i < resEnd; i++) {
                resPage.add(filteredRes.get(i));
            }
            if (resEnd < totalRes) hasMore = true;
            out.put("resources", resPage);
            out.put("total_resources", String.valueOf(totalRes));
        }
        out.put("has_more", hasMore ? "1" : "0");
    }

    private void handleExportClasspathJar(Object host, Map args, Map out) throws Exception {
        String targetJarId = argString(args, "jar_id", "").trim();
        if (targetJarId.length() == 0) {
            setErr(out, "invalid_argument", "jar_id is required");
            return;
        }
        Object[] holder = new Object[1];
        boolean ok = host.equals(new Object[]{"get_jar", targetJarId, holder});
        if (!ok || !(holder[0] instanceof Object[])) {
            Object[] hid = new Object[1];
            try { host.equals(new Object[]{"host_id", hid}); } catch (Throwable ignored) {}
            if (hid[0] != null) out.put("host_id", String.valueOf(hid[0]));
            setErr(out, "handle_not_found", "JAR handle not found on host " + String.valueOf(hid[0]) + ": " + targetJarId);
            return;
        }
        Object[] meta = (Object[]) holder[0];
        String jarMode = meta.length > 1 ? String.valueOf(meta[1]) : "";
        String jarPath = meta.length > 3 ? String.valueOf(meta[3]) : "";
        String loadedSha = meta.length > 4 && meta[4] != null ? String.valueOf(meta[4]).trim().toLowerCase() : "";
        String allowedRootsRaw = extractAllowedRoots(args);
        if (hasAllowedRoots(allowedRootsRaw)) {
            ClassLoader targetLoader = meta[0] instanceof ClassLoader ? (ClassLoader) meta[0] : null;
            if (!checkJarAllowedRoots(host, targetJarId, targetLoader, allowedRootsRaw, out)) return;
        }
        int offset = Math.max(0, parseInt(argString(args, "offset", "0"), 0));
        int maxBytes = parseInt(argString(args, "max_bytes", "262144"), 262144);
        if (maxBytes <= 0) maxBytes = 262144;
        if (maxBytes > 262144) maxBytes = 262144;

        if ("memory".equals(jarMode)) {
            if (!(meta[0] instanceof JavaCodeExecJarHostPlugin)) {
                setErr(out, "handle_not_found", "JAR loader unavailable: " + targetJarId);
                return;
            }
            JavaCodeExecJarHostPlugin jarLoader = (JavaCodeExecJarHostPlugin) meta[0];
            byte[] memSnap;
            synchronized (jarLoader) {
                memSnap = jarLoader.memZipBytes;
            }
            if (memSnap == null) {
                setErr(out, "not_found", "memory JAR bytes unavailable for " + targetJarId);
                return;
            }
            int total = memSnap.length;
            if (offset > total) offset = total;
            int count = Math.min(total - offset, maxBytes);
            byte[] chunk = new byte[count];
            if (count > 0) System.arraycopy(memSnap, offset, chunk, 0, count);
            out.put("ok", "1");
            out.put("jar_id", targetJarId);
            out.put("total_bytes", String.valueOf(total));
            out.put("offset", String.valueOf(offset));
            out.put("chunk", chunk);
            out.put("sha256", loadedSha);
            out.put("eof", (offset + count >= total) ? "1" : "0");
            return;
        }
        if ("disk".equals(jarMode)) {
            if (hasAllowedRoots(allowedRootsRaw)) {
                String canonDisk = canonicalizeWithinAllowedRoots(jarPath, allowedRootsRaw);
                if (canonDisk == null) {
                    setErr(out, "path_not_allowed", "JAR handle path outside allowed_roots: " + targetJarId);
                    return;
                }
                jarPath = canonDisk;
            }
            File f = new File(jarPath);
            if (!f.isFile()) {
                setErr(out, "jar_digest_mismatch", "disk JAR file missing since load: " + jarPath);
                return;
            }
            long len = f.length();
            long expectedLen = meta.length > 5 ? parseLongSafe(String.valueOf(meta[5]), -1L) : -1L;
            if (expectedLen >= 0L && len != expectedLen) {
                setErr(out, "jar_digest_mismatch", "disk JAR size changed since load (expected " + expectedLen + ", got " + len + ")");
                return;
            }
            if (len <= 0L || len > (long) MAX_MEM_JAR_BYTES) {
                setErr(out, "payload_too_large", "disk JAR exceeds 16 MiB local ECJ classpath export limit");
                return;
            }
            long curMtime = f.lastModified();
            String effectiveSha = loadedSha;
            synchronized (meta) {
                long verifiedLen = (meta.length > 13 && meta[13] instanceof Long) ? ((Long) meta[13]).longValue() : -1L;
                long verifiedMtime = (meta.length > 14 && meta[14] instanceof Long) ? ((Long) meta[14]).longValue() : -1L;
                if (offset == 0 || len != verifiedLen || curMtime != verifiedMtime || curMtime <= 0L) {
                    String liveSha = fileSha256Hex(f).toLowerCase();
                    if (loadedSha.length() > 0 && !loadedSha.equals(liveSha)) {
                        setErr(out, "jar_digest_mismatch", "disk JAR changed since load (expected " + loadedSha + ", got " + liveSha + ")");
                        return;
                    }
                    effectiveSha = liveSha;
                    if (meta.length > 14) {
                        meta[13] = new Long(len);
                        meta[14] = new Long(curMtime);
                    }
                }
            }
            int total = (int) len;
            if (offset > total) offset = total;
            int toRead = Math.min(total - offset, maxBytes);
            byte[] chunk = new byte[toRead];
            FileInputStream fis = new FileInputStream(f);
            try {
                long skipped = 0L;
                while (skipped < (long) offset) {
                    long s = fis.skip((long) offset - skipped);
                    if (s <= 0L) {
                        if (fis.read() < 0) break;
                        skipped += 1L;
                    } else {
                        skipped += s;
                    }
                }
                int got = 0;
                while (got < toRead) {
                    int n = fis.read(chunk, got, toRead - got);
                    if (n < 0) break;
                    got += n;
                }
                if (got < toRead) {
                    byte[] exact = new byte[got];
                    System.arraycopy(chunk, 0, exact, 0, got);
                    chunk = exact;
                }
            } finally {
                fis.close();
            }
            out.put("ok", "1");
            out.put("jar_id", targetJarId);
            out.put("total_bytes", String.valueOf(total));
            out.put("offset", String.valueOf(offset));
            out.put("chunk", chunk);
            out.put("sha256", effectiveSha);
            out.put("eof", (offset + chunk.length >= total) ? "1" : "0");
            return;
        }
        setErr(out, "invalid_argument", "unsupported JAR mode: " + jarMode);
    }

    private void handleDescribe(Object host, Map args, Map out) throws IOException {
        String targetJarId = argString(args, "jar_id", "").trim();
        JavaCodeExecJarHostPlugin jar = getJarLoader(host, targetJarId, extractAllowedRoots(args), out);
        if (jar == null) return;
        String className = argString(args, "class_name", "").trim();
        String resourceName = argString(args, "resource_name", "").trim();
        if (resourceName.length() > 0 && className.length() == 0) {
            String clean = resourceName;
            while (clean.startsWith("/")) clean = clean.substring(1);
            String physical = jar.resolvePhysicalEntry(clean);
            byte[] data;
            try {
                data = jar.readLogicalEntryChecked(clean);
            } catch (IOException ioe) {
                String bmsg = findZipBombMessage(ioe);
                if (bmsg != null) {
                    setErr(out, "zip_bomb_detected", bmsg);
                    return;
                }
                throw ioe;
            }
            if (data == null) {
                setErr(out, "not_found", "resource not found in JAR: " + resourceName);
                return;
            }
            out.put("ok", "1");
            out.put("jar_id", targetJarId);
            out.put("kind", "resource");
            out.put("resource_name", clean);
            out.put("physical_entry", physical != null ? physical : clean);
            out.put("size_bytes", String.valueOf(data.length));
            out.put("sha256", sha256Hex(data));
            return;
        }
        if (className.length() == 0) {
            setErr(out, "invalid_argument", "class_name or resource_name is required");
            return;
        }
        String entryPath = className.replace('.', '/') + ".class";
        String physical = jar.resolvePhysicalEntry(entryPath);
        byte[] raw;
        try {
            raw = jar.readLogicalEntryChecked(entryPath);
        } catch (IOException ioe) {
            String bmsg = findZipBombMessage(ioe);
            if (bmsg != null) {
                setErr(out, "zip_bomb_detected", bmsg);
                return;
            }
            throw ioe;
        }
        if (raw == null || raw.length < 8) {
            setErr(out, "class_not_found", "class not found in JAR: " + className);
            return;
        }
        int major = ((raw[6] & 0xFF) << 8) | (raw[7] & 0xFF);
        int minor = ((raw[4] & 0xFF) << 8) | (raw[5] & 0xFF);
        out.put("ok", "1");
        out.put("jar_id", targetJarId);
        out.put("kind", "class");
        out.put("class_name", className);
        out.put("physical_entry", physical != null ? physical : entryPath);
        out.put("size_bytes", String.valueOf(raw.length));
        out.put("class_major", String.valueOf(major));
        out.put("class_minor", String.valueOf(minor));
        out.put("sha256", sha256Hex(raw));

        try {
            Class cls = Class.forName(className, false, jar);
            out.put("modifiers", Modifier.toString(cls.getModifiers()));
            if (cls.getSuperclass() != null) out.put("superclass", cls.getSuperclass().getName());
            List ctors = new ArrayList();
            Constructor[] cs = cls.getDeclaredConstructors();
            for (int i = 0; i < cs.length && ctors.size() < 100; i++) ctors.add(cs[i].toGenericString());
            List methods = new ArrayList();
            Method[] ms = cls.getDeclaredMethods();
            for (int i = 0; i < ms.length && methods.size() < 200; i++) methods.add(ms[i].toGenericString());
            List fields = new ArrayList();
            Field[] fs = cls.getDeclaredFields();
            for (int i = 0; i < fs.length && fields.size() < 100; i++) fields.add(fs[i].toGenericString());
            out.put("constructors", ctors);
            out.put("methods", methods);
            out.put("fields", fields);
        } catch (Throwable t) {
            out.put("reflect_warning", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
        }
    }

    private void handleInvoke(Object host, Map args, Map out, boolean isMain) {
        long started = System.currentTimeMillis();
        String targetJarId = argString(args, "jar_id", "").trim();
        JavaCodeExecJarHostPlugin jar = getJarLoader(host, targetJarId, extractAllowedRoots(args), out);
        if (jar == null) return;
        String className = argString(args, "class_name", "").trim();
        if (isMain && className.length() == 0) {
            className = jar.mainClass;
        }
        if (className.length() == 0) {
            setErr(out, "invalid_argument", isMain ? "class_name is required (manifest has no Main-Class)" : "class_name is required");
            return;
        }
        synchronized (hungLock) {
            if (hungThreads >= MAX_HUNG_THREADS) {
                setErr(out, "too_many_active_executions",
                        "maximum hung JAR execution threads reached (" + hungThreads + "/" + MAX_HUNG_THREADS + ")");
                return;
            }
        }
        String methodName = isMain ? "main" : argString(args, "method", "run").trim();
        if (methodName.length() == 0) methodName = "run";
        List argList = extractArgList(args);
        int timeoutMs = parseTimeoutMs(argString(args, "timeout_ms", ""));

        JavaCodeExecJarHostPlugin worker = new JavaCodeExecJarHostPlugin(this, jar, className, methodName, isMain, argList);
        Thread t = null;
        Object[] captureSnap = null;
        boolean hostCapture = false;
        Object hostCaptureSlot = null;
        boolean localCapture = false;
        PrintStream localOrigOut = null;
        PrintStream localOrigErr = null;
        PrintStream localCapOut = null;
        PrintStream localCapErr = null;
        ByteArrayOutputStream localOutBuf = null;
        ByteArrayOutputStream localErrBuf = null;
        boolean interrupted = false;
        boolean timedOut = false;

        try {
            if (host != null) {
                Object[] slotHolder = new Object[1];
                try {
                    if (host.equals(new Object[]{"stream_capture_create", slotHolder})
                            && slotHolder[0] instanceof Object[]) {
                        hostCaptureSlot = slotHolder[0];
                        hostCapture = true;
                    }
                } catch (Throwable ignored) {}
            }
            if (!hostCapture) {
                LOCAL_CAPTURE_LOCK.lock();
                localCapture = true;
                localOrigOut = System.out;
                localOrigErr = System.err;
                localOutBuf = new ByteArrayOutputStream();
                localErrBuf = new ByteArrayOutputStream();
                try {
                    localCapOut = new PrintStream(localOutBuf, true, "UTF-8");
                    localCapErr = new PrintStream(localErrBuf, true, "UTF-8");
                } catch (Throwable ignored) {
                    localCapOut = new PrintStream(localOutBuf, true);
                    localCapErr = new PrintStream(localErrBuf, true);
                }
                System.setOut(localCapOut);
                System.setErr(localCapErr);
            }

            worker.captureHost = hostCapture ? host : null;
            worker.captureSlot = hostCapture ? hostCaptureSlot : null;

            t = new Thread(worker, isMain ? "app-jar-main" : "app-jar-invoke");
            t.setDaemon(true);
            t.start();
            try {
                t.join((long) timeoutMs);
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
                interrupted = true;
                try { t.interrupt(); } catch (Throwable ignored) {}
            }
            if (!interrupted) {
                synchronized (hungLock) {
                    if (!worker.workerFinished && !worker.workerDone) {
                        timedOut = true;
                        worker.countedAsHung = true;
                        hungThreads++;
                    }
                }
            }
        } finally {
            try {
                if (hostCapture) {
                    captureSnap = finishHostStreamCapture(host, hostCaptureSlot);
                } else if (localCapture) {
                    try { if (localCapOut != null) localCapOut.flush(); } catch (Throwable ignored) {}
                    try { if (localCapErr != null) localCapErr.flush(); } catch (Throwable ignored) {}
                    int outTotal = 0;
                    int errTotal = 0;
                    byte[] ob = new byte[0];
                    byte[] eb = new byte[0];
                    if (localOutBuf != null) {
                        synchronized (localOutBuf) {
                            outTotal = localOutBuf.size();
                            ob = snapshotCapped(localOutBuf, MAX_STREAM_CAPTURE_BYTES);
                        }
                    }
                    if (localErrBuf != null) {
                        synchronized (localErrBuf) {
                            errTotal = localErrBuf.size();
                            eb = snapshotCapped(localErrBuf, MAX_STREAM_CAPTURE_BYTES);
                        }
                    }
                    captureSnap = new Object[]{ob, eb, Integer.valueOf(outTotal), Integer.valueOf(errTotal)};
                }
            } finally {
                if (localCapture) {
                    try { System.setOut(localOrigOut); } catch (Throwable ignored) {}
                    try { System.setErr(localOrigErr); } catch (Throwable ignored) {}
                    try { LOCAL_CAPTURE_LOCK.unlock(); } catch (Throwable ignored) {}
                }
                localOutBuf = null;
                localErrBuf = null;
            }
        }

        out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
        out.put("jar_id", targetJarId);
        out.put("class_name", className);
        out.put("method", methodName);
        if (interrupted) {
            worker.clearWorkerInputs();
            String interruptedTrunc = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", interruptedTrunc);
            setErr(out, "execution_interrupted", "interrupted waiting for JAR invocation");
            return;
        }
        if (timedOut) {
            if (t != null) {
                try { t.interrupt(); } catch (Throwable ignored) {}
            }
            worker.clearWorkerInputs();
            String timeoutTrunc = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", timeoutTrunc);
            out.put("timed_out", "1");
            setErr(out, "execution_timeout", "JAR execution timed out after " + timeoutMs + " ms (daemon thread interrupted)");
            return;
        }
        worker.clearWorkerInputs();
        if (!worker.workerOk) {
            String errTrunc = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", errTrunc);
            if (worker.workerExClass != null) out.put("exception_class", worker.workerExClass);
            if (worker.workerExMsg != null) out.put("exception_message", worker.workerExMsg);
            if (worker.workerStack != null) out.put("stack_trace", worker.workerStack);
            if (worker.workerStackTrunc != null) out.put("stack_truncated", worker.workerStackTrunc);
            setErr(out, worker.workerErrCode != null ? worker.workerErrCode : "invocation_failed",
                    worker.workerErrMsg != null ? worker.workerErrMsg : "JAR invocation failed");
            return;
        }
        String res = worker.workerResult == null ? "null" : worker.workerResult;
        String truncated = "0";
        byte[] rb = utf8Bytes(res);
        if (rb.length > MAX_RESULT_BYTES) {
            out.put("result_total_bytes", String.valueOf(rb.length));
            res = truncateUtf8(res, MAX_RESULT_BYTES);
            truncated = "1";
        }
        truncated = emitCapturedStreams(out, captureSnap, truncated);
        out.put("ok", "1");
        out.put("result", res);
        out.put("result_type", worker.workerResultType != null ? worker.workerResultType : "void");
        out.put("truncated", truncated);
    }

    private static Object[] finishHostStreamCapture(Object host, Object slot) {
        if (host == null || slot == null) return null;
        Object[] snap = new Object[4];
        try {
            if (host.equals(new Object[]{"stream_capture_finish", slot, snap})) {
                return snap;
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static byte[] captureSnapshotBytes(Object[] snap, int index) {
        if (snap == null || snap.length <= index || !(snap[index] instanceof byte[])) {
            return new byte[0];
        }
        return (byte[]) snap[index];
    }

    private static byte[] snapshotCapped(ByteArrayOutputStream buf, int cap) {
        if (buf == null) return new byte[0];
        synchronized (buf) {
            int total = buf.size();
            if (total <= cap) return buf.toByteArray();
            byte[] raw = buf.toByteArray();
            byte[] cut = new byte[cap];
            System.arraycopy(raw, 0, cut, 0, cap);
            return cut;
        }
    }

    private static int captureSnapshotTotal(Object[] snap, int index, int fallback) {
        if (snap != null && snap.length > index && snap[index] instanceof Number) {
            return ((Number) snap[index]).intValue();
        }
        return fallback;
    }

    private static String decodeUtf8Capped(byte[] data) {
        if (data == null || data.length == 0) return "";
        int end = data.length;
        int i = end - 1;
        int cont = 0;
        while (i >= 0 && cont < 3 && (data[i] & 0xC0) == 0x80) {
            i--;
            cont++;
        }
        if (i >= 0) {
            int lead = data[i] & 0xFF;
            int expected = 0;
            if (lead >= 0xC2 && lead <= 0xDF) expected = 2;
            else if (lead >= 0xE0 && lead <= 0xEF) expected = 3;
            else if (lead >= 0xF0 && lead <= 0xF4) expected = 4;
            else if (lead < 0x80) expected = 1;
            if (expected > 0 && (end - i) < expected) {
                end = i;
            }
        }
        try {
            return new String(data, 0, end, "UTF-8");
        } catch (Throwable ignored) {
            return new String(data, 0, end);
        }
    }

    private static String emitCapturedStreams(Map out, Object[] snap, String truncated) {
        String trunc = truncated == null ? "0" : truncated;
        byte[] outBytes = captureSnapshotBytes(snap, 0);
        byte[] errBytes = captureSnapshotBytes(snap, 1);
        int outTotal = captureSnapshotTotal(snap, 2, outBytes.length);
        int errTotal = captureSnapshotTotal(snap, 3, errBytes.length);
        if (outTotal < outBytes.length) outTotal = outBytes.length;
        if (errTotal < errBytes.length) errTotal = errBytes.length;

        boolean outTruncated = outBytes.length > MAX_STREAM_CAPTURE_BYTES || outTotal > MAX_STREAM_CAPTURE_BYTES;
        if (outBytes.length > MAX_STREAM_CAPTURE_BYTES) {
            byte[] cut = new byte[MAX_STREAM_CAPTURE_BYTES];
            System.arraycopy(outBytes, 0, cut, 0, MAX_STREAM_CAPTURE_BYTES);
            outBytes = cut;
        }
        out.put("stdout", decodeUtf8Capped(outBytes));
        out.put("stdout_total_bytes", String.valueOf(outTotal));
        out.put("stdout_truncated", outTruncated ? "1" : "0");
        if (outTruncated) trunc = "1";

        boolean errTruncated = errBytes.length > MAX_STREAM_CAPTURE_BYTES || errTotal > MAX_STREAM_CAPTURE_BYTES;
        if (errBytes.length > MAX_STREAM_CAPTURE_BYTES) {
            byte[] cut = new byte[MAX_STREAM_CAPTURE_BYTES];
            System.arraycopy(errBytes, 0, cut, 0, MAX_STREAM_CAPTURE_BYTES);
            errBytes = cut;
        }
        out.put("stderr", decodeUtf8Capped(errBytes));
        out.put("stderr_total_bytes", String.valueOf(errTotal));
        out.put("stderr_truncated", errTruncated ? "1" : "0");
        if (errTruncated) trunc = "1";

        return trunc;
    }

    public void run() {
        Object capHost = this.captureHost;
        Object capSlot = this.captureSlot;
        if (capHost != null && capSlot != null) {
            try { capHost.equals(new Object[]{"stream_capture_bind", capSlot}); } catch (Throwable ignored) {}
        }
        ClassLoader prevTccl = Thread.currentThread().getContextClassLoader();
        try {
            List localArgs;
            synchronized (this) {
                localArgs = this.workerArgStrings;
                this.workerArgStrings = null;
            }
            if (localArgs == null) localArgs = new ArrayList();

            if (workerIsMain) {
                Thread.currentThread().setContextClassLoader(workerLoader);
            }
            Class cls = Class.forName(workerClass, true, workerLoader);
            if (workerIsMain) {
                Method main = cls.getMethod("main", new Class[]{String[].class});
                String[] arr = new String[localArgs.size()];
                for (int i = 0; i < arr.length; i++) arr[i] = stringVal(localArgs.get(i));
                localArgs = null;
                main.invoke(null, new Object[]{arr});
                workerResult = "ok";
                workerResultType = "void";
                workerOk = true;
                return;
            }
            Method chosen = null;
            Object[] converted = null;
            Method[] methods = cls.getMethods();
            for (int i = 0; i < methods.length; i++) {
                Method m = methods[i];
                if (!m.getName().equals(workerMethod)) continue;
                Class[] pts = m.getParameterTypes();
                if (pts.length != localArgs.size()) continue;
                Object[] c = tryConvertArgs(localArgs, pts);
                if (c != null) { chosen = m; converted = c; break; }
            }
            if (chosen == null) {
                Method[] dec = cls.getDeclaredMethods();
                for (int i = 0; i < dec.length; i++) {
                    Method m = dec[i];
                    if (!m.getName().equals(workerMethod)) continue;
                    Class[] pts = m.getParameterTypes();
                    if (pts.length != localArgs.size()) continue;
                    Object[] c = tryConvertArgs(localArgs, pts);
                    if (c != null) { m.setAccessible(true); chosen = m; converted = c; break; }
                }
            }
            int argCount = localArgs.size();
            localArgs = null;
            if (chosen == null) {
                workerErrCode = "method_not_found";
                workerErrMsg = "no compatible method " + workerMethod + " with " + argCount + " arg(s) on " + workerClass;
                workerOk = false;
                return;
            }
            Object target = null;
            if (!Modifier.isStatic(chosen.getModifiers())) {
                Constructor ctor = cls.getDeclaredConstructor(new Class[0]);
                ctor.setAccessible(true);
                target = ctor.newInstance(new Object[0]);
            }
            Object ret = chosen.invoke(target, converted);
            if (chosen.getReturnType() == Void.TYPE) {
                workerResult = "void";
                workerResultType = "void";
            } else if (ret == null) {
                workerResult = "null";
                workerResultType = "null";
            } else {
                workerResult = stringVal(ret);
                workerResultType = ret.getClass().getName();
            }
            workerOk = true;
        } catch (InvocationTargetException ite) {
            Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
            String bmsg = findZipBombMessage(cause);
            if (bmsg != null) {
                workerErrCode = "zip_bomb_detected";
                workerErrMsg = bmsg;
            } else {
                captureWorkerEx(cause);
                workerErrCode = "invocation_failed";
                workerErrMsg = cause.getClass().getName() + ": " + String.valueOf(cause.getMessage());
            }
            workerOk = false;
        } catch (Throwable t) {
            String bmsg = findZipBombMessage(t);
            if (bmsg != null) {
                workerErrCode = "zip_bomb_detected";
                workerErrMsg = bmsg;
            } else {
                captureWorkerEx(t);
                workerErrCode = (t instanceof ClassNotFoundException) ? "class_not_found" : "invocation_failed";
                workerErrMsg = t.getClass().getName() + ": " + String.valueOf(t.getMessage());
            }
            workerOk = false;
        } finally {
            if (workerIsMain) {
                try { Thread.currentThread().setContextClassLoader(prevTccl); } catch (Throwable ignored) {}
            }
            clearWorkerInputs();
            if (rootOwner != null && rootOwner.hungLock != null) {
                synchronized (rootOwner.hungLock) {
                    this.workerFinished = true;
                    if (this.countedAsHung && rootOwner.hungThreads > 0) {
                        rootOwner.hungThreads--;
                        this.countedAsHung = false;
                    }
                }
            }
            if (capHost != null && capSlot != null) {
                try { capHost.equals(new Object[]{"stream_capture_unbind", capSlot}); } catch (Throwable ignored) {}
            }
            workerDone = true;
        }
    }

    private void captureWorkerEx(Throwable t) {
        workerExClass = t.getClass().getName();
        workerExMsg = t.getMessage() != null ? t.getMessage() : "";
        StringWriter sw = new StringWriter();
        t.printStackTrace(new PrintWriter(sw));
        String full = sw.toString();
        byte[] b = utf8Bytes(full);
        if (b.length > MAX_STACK_BYTES) {
            workerStack = truncateUtf8(full, MAX_STACK_BYTES);
            workerStackTrunc = "1";
        } else {
            workerStack = full;
            workerStackTrunc = "0";
        }
    }

    // ==================== Canonical Path & Allowed Roots Helpers ====================

    private static String extractAllowedRoots(Map args) {
        if (args == null) return "";
        Object v = args.get("allowed_roots");
        if (v == null) return "";
        if (v instanceof List) {
            List l = (List) v;
            StringBuffer sb = new StringBuffer();
            for (int i = 0; i < l.size(); i++) {
                Object item = l.get(i);
                if (item == null) continue;
                if (sb.length() > 0) sb.append('\n');
                sb.append(stringVal(item));
            }
            return sb.toString();
        }
        return stringVal(v);
    }

    private static String extractParentJarIdsCsv(Map args) {
        if (args == null) return "";
        String ids = normalizeParentJarIdsValue(args.get("parent_jar_id"));
        if (ids.length() == 0) {
            ids = normalizeParentJarIdsValue(args.get("parent_jar_ids"));
        }
        return ids;
    }

    private static String normalizeParentJarIdsValue(Object value) {
        if (value == null) return "";
        List ids = new ArrayList();
        if (value instanceof List) {
            List items = (List) value;
            for (int i = 0; i < items.size(); i++) {
                addSplitParentJarIds(ids, stringVal(items.get(i)));
            }
        } else if (value instanceof Object[]) {
            Object[] items = (Object[]) value;
            for (int i = 0; i < items.length; i++) {
                addSplitParentJarIds(ids, stringVal(items[i]));
            }
        } else {
            addSplitParentJarIds(ids, stringVal(value));
        }
        StringBuffer out = new StringBuffer();
        for (int i = 0; i < ids.size(); i++) {
            if (i > 0) out.append(',');
            out.append(String.valueOf(ids.get(i)));
        }
        return out.toString();
    }

    private static void addSplitParentJarIds(List ids, String raw) {
        if (raw == null) return;
        String[] parts = raw.split("[,\\r\\n]+");
        for (int i = 0; i < parts.length; i++) {
            String item = parts[i].trim();
            if (item.length() > 0 && !ids.contains(item)) ids.add(item);
        }
    }

    private static boolean hasAllowedRoots(String allowedRootsRaw) {
        if (allowedRootsRaw == null) return false;
        String[] lines = allowedRootsRaw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            if (lines[i].trim().length() > 0) return true;
        }
        return false;
    }

    private static boolean isExplicitAbsolutePath(String p) {
        if (p == null) return false;
        String s = p.trim();
        if (s.length() == 0) return false;
        if (s.startsWith("/") || s.startsWith("\\\\")) return true;
        if (s.length() >= 3 && Character.isLetter(s.charAt(0)) && s.charAt(1) == ':'
                && (s.charAt(2) == '\\' || s.charAt(2) == '/')) {
            return true;
        }
        return new File(s).isAbsolute();
    }

    private static boolean nioIsSymbolicLink(File f) {
        if (NIO_FILE_TO_PATH != null && NIO_FILES_IS_SYMLINK != null && f != null) {
            try {
                Object p = NIO_FILE_TO_PATH.invoke(f, new Object[0]);
                return Boolean.TRUE.equals(NIO_FILES_IS_SYMLINK.invoke(null, new Object[]{p}));
            } catch (Throwable ignored) {}
        }
        return false;
    }

    private static String tryRealOrCanonicalExisting(File f) {
        if (f == null) return null;
        if (NIO_FILE_TO_PATH != null && NIO_PATH_TO_REAL != null) {
            try {
                Object p = NIO_FILE_TO_PATH.invoke(f, new Object[0]);
                Object real = NIO_PATH_TO_REAL.invoke(p, new Object[]{NIO_EMPTY_LINK_OPTS});
                if (real != null) return real.toString();
            } catch (Throwable ignored) {
                return null;
            }
        }
        if (!f.exists()) return null;
        try {
            return f.getCanonicalPath();
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String joinAndCanonicalizeTail(String baseReal, List tail) {
        File reb = new File(baseReal);
        for (int i = 0; i < tail.size(); i++) {
            reb = new File(reb, (String) tail.get(i));
        }
        try {
            return reb.getCanonicalPath();
        } catch (Throwable t) {
            return null;
        }
    }

    private static String canonicalizePath(String rawPath) {
        if (rawPath == null) return null;
        String trimmed = rawPath.trim();
        if (trimmed.length() == 0 || trimmed.indexOf('\0') >= 0) return null;
        File f = new File(trimmed).getAbsoluteFile();
        String direct = tryRealOrCanonicalExisting(f);
        if (direct != null) return trimTrailingPathSep(direct);
        if (nioIsSymbolicLink(f)) return null;
        List tail = new ArrayList();
        File cur = f;
        while (true) {
            String name = cur.getName();
            File parent = cur.getParentFile();
            if (parent == null) {
                try {
                    return trimTrailingPathSep(f.getCanonicalPath());
                } catch (Throwable t) {
                    return null;
                }
            }
            if (name != null && name.length() > 0) {
                tail.add(0, name);
            }
            cur = parent;
            String ancReal = tryRealOrCanonicalExisting(cur);
            if (ancReal != null) {
                String joined = joinAndCanonicalizeTail(ancReal, tail);
                return joined != null ? trimTrailingPathSep(joined) : null;
            }
            if (nioIsSymbolicLink(cur)) {
                return null;
            }
        }
    }

    private static String trimTrailingPathSep(String p) {
        if (p == null || p.length() == 0) return p;
        while (p.length() > 1 && (p.endsWith("/") || p.endsWith("\\"))) {
            if (p.length() == 3 && Character.isLetter(p.charAt(0)) && p.charAt(1) == ':') {
                break;
            }
            if (p.length() == 2 && p.charAt(0) == '\\' && p.charAt(1) == '\\') {
                break;
            }
            p = p.substring(0, p.length() - 1);
        }
        return p;
    }

    private static boolean pathWithinRoot(String canonTarget, String canonRoot) {
        if (canonTarget == null || canonRoot == null || canonTarget.length() == 0 || canonRoot.length() == 0) {
            return false;
        }
        String t = trimTrailingPathSep(canonTarget);
        String r = trimTrailingPathSep(canonRoot);
        boolean isWin = (File.separatorChar == '\\');
        String cmpT = isWin ? t.toLowerCase(Locale.ENGLISH) : t;
        String cmpR = isWin ? r.toLowerCase(Locale.ENGLISH) : r;
        if (cmpT.equals(cmpR)) return true;
        String prefix = (cmpR.endsWith("/") || cmpR.endsWith("\\")) ? cmpR : (cmpR + File.separator);
        return cmpT.startsWith(prefix);
    }

    private static String canonicalizeWithinAllowedRoots(String rawPath, String allowedRootsRaw) {
        if (rawPath == null) return null;
        if (hasAllowedRoots(allowedRootsRaw) && !isExplicitAbsolutePath(rawPath)) {
            return null;
        }
        String canonTarget = canonicalizePath(rawPath);
        if (canonTarget == null) return null;
        if (!hasAllowedRoots(allowedRootsRaw)) return canonTarget;
        String[] lines = allowedRootsRaw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i].trim();
            if (line.length() == 0) continue;
            String canonRoot = canonicalizePath(line);
            if (canonRoot == null) continue;
            if (pathWithinRoot(canonTarget, canonRoot)) {
                return canonTarget;
            }
        }
        return null;
    }

    // ==================== Helpers ====================

    private static String findZipBombMessage(Throwable t) {
        Throwable cur = t;
        int depth = 0;
        while (cur != null && depth < 12) {
            String m = cur.getMessage();
            if (m != null && m.startsWith("ZIP_BOMB:")) {
                return m.substring(9);
            }
            Throwable next = cur.getCause();
            if (next == cur) break;
            cur = next;
            depth++;
        }
        return null;
    }

    private static ClassLoader resolveParent(Object host, String kind, String parentRef, String allowedRootsRaw, Map out) {
        boolean jarParent = "jar".equalsIgnoreCase(kind) || "jars".equalsIgnoreCase(kind);
        boolean rootsRestricted = hasAllowedRoots(allowedRootsRaw);
        boolean hostChecked = false;
        if (host == null) {
            setErr(out, rootsRestricted && jarParent ? "path_not_allowed" : "host_not_bound",
                    "JAR host is not bound for parent resolution");
            return null;
        }
        if (jarParent && rootsRestricted && parentRef != null && parentRef.trim().length() > 0) {
            Object[] checkErr = new Object[1];
            boolean checked = false;
            try {
                checked = host.equals(new Object[]{"check_jar_allowed_roots", parentRef, allowedRootsRaw, checkErr});
            } catch (Throwable ignored) {}
            if (checked) {
                hostChecked = true;
            } else if (checkErr[0] != null) {
                setErrFromRaw(out, stringVal(checkErr[0]), "path_not_allowed");
                return null;
            }
        }
        Object[] holder = new Object[1];
        Object[] errHolder = new Object[1];
        boolean ok;
        if (rootsRestricted) {
            ok = host.equals(new Object[]{"resolve_parent_loader", kind, parentRef, allowedRootsRaw, holder, errHolder});
            if (!ok && errHolder[0] == null && holder[0] == null && !jarParent && !"loader".equals(kind)) {
                ok = host.equals(new Object[]{"resolve_parent_loader", kind, parentRef, holder, errHolder});
            }
        } else {
            ok = host.equals(new Object[]{"resolve_parent_loader", kind, parentRef, holder, errHolder});
        }
        if (!ok || !(holder[0] instanceof ClassLoader)) {
            String rawErr = errHolder[0] != null
                    ? String.valueOf(errHolder[0])
                    : (rootsRestricted
                            ? "path_not_allowed:failed to verify parent loader against allowed_roots"
                            : "handle_not_found:failed to resolve parent loader");
            int colon = rawErr.indexOf(':');
            setErr(out, colon > 0 ? rawErr.substring(0, colon) : "invalid_argument", colon > 0 ? rawErr.substring(colon + 1) : rawErr);
            return null;
        }
        ClassLoader resolved = (ClassLoader) holder[0];
        if (rootsRestricted && (jarParent || "loader".equals(kind))) {
            if (jarParent && !hostChecked && !checkHostJarChainAllowedRoots(host, parentRef, allowedRootsRaw, out)) {
                return null;
            }
            Object[] localErr = new Object[1];
            if (!checkLocalAncestorAllowedRoots(resolved, allowedRootsRaw, localErr)) {
                setErrFromRaw(out, stringVal(localErr[0]), "path_not_allowed");
                return null;
            }
        }
        return resolved;
    }

    private static JavaCodeExecJarHostPlugin getJarLoader(Object host, String jarId, String allowedRootsRaw, Map out) {
        if (jarId == null || jarId.length() == 0) {
            setErr(out, "invalid_argument", "jar_id is required");
            return null;
        }
        Object[] holder = new Object[1];
        boolean ok = host.equals(new Object[]{"get_jar", jarId, holder});
        if (!ok || !(holder[0] instanceof Object[])) {
            Object[] hid = new Object[1];
            try { host.equals(new Object[]{"host_id", hid}); } catch (Throwable ignored) {}
            if (hid[0] != null) out.put("host_id", String.valueOf(hid[0]));
            setErr(out, "handle_not_found", "JAR handle not found on host " + String.valueOf(hid[0]) + ": " + jarId);
            return null;
        }
        Object[] meta = (Object[]) holder[0];
        Object loader = meta[0];
        if (!(loader instanceof JavaCodeExecJarHostPlugin)) {
            setErr(out, "handle_not_found", "JAR loader unavailable: " + jarId);
            return null;
        }
        if (hasAllowedRoots(allowedRootsRaw)
                && !checkJarAllowedRoots(host, jarId, (ClassLoader) loader, allowedRootsRaw, out)) {
            return null;
        }
        return (JavaCodeExecJarHostPlugin) loader;
    }

    private static boolean checkJarAllowedRoots(Object host, String jarId, ClassLoader loader,
            String allowedRootsRaw, Map out) {
        if (!hasAllowedRoots(allowedRootsRaw)) return true;
        boolean hostVerified = false;
        if (host != null && jarId != null && jarId.length() > 0) {
            Object[] hostErr = new Object[1];
            boolean ok = false;
            try {
                ok = host.equals(new Object[]{"check_jar_allowed_roots", jarId, allowedRootsRaw, hostErr});
            } catch (Throwable ignored) {}
            if (ok) {
                hostVerified = true;
            } else if (hostErr[0] != null) {
                setErrFromRaw(out, stringVal(hostErr[0]), "path_not_allowed");
                return false;
            } else if (!checkHostJarChainAllowedRoots(host, jarId, allowedRootsRaw, out)) {
                return false;
            }
        }
        if (loader != null) {
            Object[] localErr = new Object[1];
            if (checkLocalAncestorAllowedRoots(loader, allowedRootsRaw, localErr)) {
                return true;
            }
            if (localErr[0] != null) {
                setErrFromRaw(out, stringVal(localErr[0]), "path_not_allowed");
            } else {
                setErr(out, "path_not_allowed", "unable to verify JAR ancestor allowed_roots: " + String.valueOf(jarId));
            }
            return false;
        }
        if (hostVerified) return true;
        setErr(out, "path_not_allowed", "unable to verify JAR ancestor allowed_roots: " + String.valueOf(jarId));
        return false;
    }

    private static boolean checkHostJarChainAllowedRoots(Object host, String jarIdCsv, String allowedRootsRaw, Map out) {
        if (host == null) return true;
        List ids = new ArrayList();
        if (jarIdCsv != null) {
            String[] parts = jarIdCsv.split("[,\\r\\n]+");
            for (int i = 0; i < parts.length; i++) {
                String item = parts[i].trim();
                if (item.length() > 0 && !ids.contains(item)) ids.add(item);
            }
        }
        List visited = new ArrayList();
        for (int i = 0; i < ids.size(); i++) {
            if (!checkHostJarChainNode(host, (String) ids.get(i), allowedRootsRaw, out, visited, 0)) {
                return false;
            }
        }
        return true;
    }

    private static boolean checkHostJarChainNode(Object host, String singleId, String allowedRootsRaw,
            Map out, List visited, int depth) {
        if (singleId == null || singleId.length() == 0 || visited.contains(singleId)) return true;
        if (depth > 16) {
            setErr(out, "path_not_allowed", "JAR parent chain exceeds depth limit: " + singleId);
            return false;
        }
        visited.add(singleId);
        Object[] holder = new Object[1];
        boolean found = false;
        try { found = host.equals(new Object[]{"get_jar", singleId, holder}); } catch (Throwable ignored) {}
        if (!found || !(holder[0] instanceof Object[])) return true;
        Object[] meta = (Object[]) holder[0];
        if (meta.length > 3 && "disk".equals(String.valueOf(meta[1]))) {
            String diskPath = String.valueOf(meta[3]);
            if (canonicalizeWithinAllowedRoots(diskPath, allowedRootsRaw) == null) {
                setErr(out, "path_not_allowed", "disk JAR path outside allowed_roots: " + singleId);
                return false;
            }
        }
        if (meta.length > 11 && meta[11] != null) {
            String[] parents = String.valueOf(meta[11]).split("[,\\r\\n]+");
            for (int i = 0; i < parents.length; i++) {
                String parentId = parents[i].trim();
                if (parentId.length() == 0) continue;
                if (!checkHostJarChainNode(host, parentId, allowedRootsRaw, out, visited, depth + 1)) {
                    return false;
                }
            }
        }
        return true;
    }

    private static boolean checkLocalAncestorAllowedRoots(ClassLoader loader, String allowedRootsRaw, Object[] errHolder) {
        ArrayList visited = new ArrayList();
        return checkLocalAncestorAllowedRootsNode(loader, allowedRootsRaw, errHolder, visited, 0);
    }

    private static boolean checkLocalAncestorAllowedRootsNode(ClassLoader loader, String allowedRootsRaw,
            Object[] errHolder, ArrayList visited, int depth) {
        if (loader == null) return true;
        if (visited.contains(loader)) return true;
        if (depth >= 16) {
            if (errHolder != null && errHolder.length > 0) {
                errHolder[0] = "path_not_allowed:JAR parent chain exceeds depth limit";
            }
            return false;
        }
        visited.add(loader);
        if (loader instanceof JavaCodeExecJarHostPlugin) {
            JavaCodeExecJarHostPlugin jar = (JavaCodeExecJarHostPlugin) loader;
            if ("disk".equals(jar.mode)) {
                String diskPath = "";
                try {
                    if (jar.diskZip != null) diskPath = jar.diskZip.getName();
                } catch (Throwable ignored) {}
                if (canonicalizeWithinAllowedRoots(diskPath, allowedRootsRaw) == null) {
                    if (errHolder != null && errHolder.length > 0) {
                        errHolder[0] = "path_not_allowed:disk JAR path outside allowed_roots: " + String.valueOf(jar.jarId);
                    }
                    return false;
                }
            }
        }
        ClassLoader parent = null;
        try {
            parent = loader.getParent();
        } catch (Throwable ignored) {
            parent = null;
        }
        if (!checkLocalAncestorAllowedRootsNode(parent, allowedRootsRaw, errHolder, visited, depth + 1)) {
            return false;
        }
        Object[] delegates = compositeDelegatesOf(loader);
        for (int i = 0; delegates != null && i < delegates.length; i++) {
            if (delegates[i] instanceof ClassLoader
                    && !checkLocalAncestorAllowedRootsNode((ClassLoader) delegates[i], allowedRootsRaw,
                            errHolder, visited, depth + 1)) {
                return false;
            }
        }
        return true;
    }

    private static Object[] compositeDelegatesOf(ClassLoader loader) {
        Class cur = loader.getClass();
        while (cur != null && cur != Object.class) {
            try {
                Field f = cur.getDeclaredField("compositeDelegates");
                f.setAccessible(true);
                Object v = f.get(loader);
                if (v instanceof ClassLoader[]) return (ClassLoader[]) v;
                if (v instanceof Object[]) return (Object[]) v;
                return null;
            } catch (NoSuchFieldException ignored) {
                cur = cur.getSuperclass();
            } catch (Throwable ignored) {
                return null;
            }
        }
        return null;
    }

    private static void setErrFromRaw(Map out, String rawErr, String fallbackCode) {
        String raw = rawErr == null ? "" : rawErr;
        int colon = raw.indexOf(':');
        if (colon > 0) {
            String code = raw.substring(0, colon);
            String msg = raw.substring(colon + 1);
            setErr(out, code.length() > 0 ? code : fallbackCode, msg.length() > 0 ? msg : raw);
        } else {
            setErr(out, fallbackCode, raw.length() > 0 ? raw : fallbackCode);
        }
    }

    private static void buildLogicalIndex(List rawNames, boolean multiRelease, int jvmFeat, Map logicalMap, List classes, List resources) {
        Map versionedBest = new LinkedHashMap();
        for (int i = 0; i < rawNames.size(); i++) {
            String entry = (String) rawNames.get(i);
            if ("module-info.class".equals(entry)) {
                continue;
            }
            if (entry.startsWith("META-INF/versions/")) {
                String rest = entry.substring("META-INF/versions/".length());
                int slash = rest.indexOf('/');
                if (slash > 0 && slash + 1 < rest.length()) {
                    String logical = rest.substring(slash + 1);
                    if ("module-info.class".equals(logical) || logical.startsWith("META-INF/")) {
                        continue;
                    }
                    if (multiRelease && jvmFeat >= 9) {
                        int ver = parseInt(rest.substring(0, slash), -1);
                        if (ver >= 9 && ver <= jvmFeat) {
                            Integer prev = (Integer) versionedBest.get(logical);
                            if (prev == null || ver > prev.intValue()) {
                                versionedBest.put(logical, new Integer(ver));
                                logicalMap.put(logical, entry);
                            }
                        }
                        continue;
                    }
                }
            }
            if (!logicalMap.containsKey(entry)) {
                logicalMap.put(entry, entry);
            }
        }
        for (Iterator it = logicalMap.keySet().iterator(); it.hasNext();) {
            String logical = (String) it.next();
            if ("module-info.class".equals(logical)) {
                continue;
            }
            if (logical.endsWith(".class") && !logical.startsWith("META-INF/")) {
                classes.add(logical.substring(0, logical.length() - 6).replace('/', '.'));
            } else {
                resources.add(logical);
            }
        }
        Collections.sort(classes);
        Collections.sort(resources);
    }

    private static Map parseZipCentralDirectory(byte[] zip, Map out) {
        int eocdOff = -1;
        int minOff = Math.max(0, zip.length - 65557);
        for (int i = zip.length - 22; i >= minOff; i--) {
            if (readLE32(zip, i) == 0x06054b50L) {
                eocdOff = i;
                break;
            }
        }
        if (eocdOff < 0) {
            setErr(out, "invalid_jar", "ZIP End-of-Central-Directory signature not found");
            return null;
        }
        int totalEntries = readLE16(zip, eocdOff + 10);
        long cdSize = readLE32(zip, eocdOff + 12);
        long cdOff = readLE32(zip, eocdOff + 16);
        if (totalEntries > MAX_ENTRIES) {
            setErr(out, "zip_bomb_detected", "JAR exceeds max entry count " + MAX_ENTRIES);
            return null;
        }
        if (cdOff < 0L || cdSize < 0L || cdOff + cdSize > (long) zip.length) {
            setErr(out, "invalid_jar", "ZIP Central Directory bounds invalid");
            return null;
        }
        Map entries = new LinkedHashMap();
        long off = cdOff;
        long totalUncomp = 0L;
        for (int i = 0; i < totalEntries && off + 46L <= (long) zip.length; i++) {
            int p = (int) off;
            if (readLE32(zip, p) != 0x02014b50L) {
                setErr(out, "invalid_jar", "corrupt Central Directory header at offset " + p);
                return null;
            }
            int method = readLE16(zip, p + 10);
            long crc = readLE32(zip, p + 16);
            long compSize = readLE32(zip, p + 20);
            long uncompSize = readLE32(zip, p + 24);
            int nameLen = readLE16(zip, p + 28);
            int extraLen = readLE16(zip, p + 30);
            int commentLen = readLE16(zip, p + 32);
            long localOff = readLE32(zip, p + 42);
            if ((long) p + 46L + (long) nameLen + (long) extraLen + (long) commentLen > (long) zip.length) {
                setErr(out, "invalid_jar", "truncated Central Directory entry");
                return null;
            }
            String name;
            try {
                name = new String(zip, p + 46, nameLen, "UTF-8");
            } catch (Exception e) {
                name = new String(zip, p + 46, nameLen);
            }
            if (!isSafeZipEntryName(name)) {
                setErr(out, "zip_slip_detected", "unsafe JAR entry path: " + name);
                return null;
            }
            if (uncompSize > (long) MAX_SINGLE_ENTRY_UNCOMP_BYTES) {
                setErr(out, "zip_bomb_detected", "entry uncompressed size exceeds 64 MiB limit: " + name);
                return null;
            }
            if (uncompSize > 0L) {
                totalUncomp += uncompSize;
                if (totalUncomp > MAX_TOTAL_UNCOMPRESSED) {
                    setErr(out, "zip_bomb_detected", "memory JAR uncompressed size exceeds limit " + MAX_TOTAL_UNCOMPRESSED);
                    return null;
                }
                if (uncompSize > HIGH_VOLUME_THRESHOLD && compSize > 0L && (uncompSize / compSize) > (long) MAX_RATIO) {
                    setErr(out, "zip_bomb_detected", "suspicious compression ratio on entry: " + name);
                    return null;
                }
            }
            if (!name.endsWith("/")) {
                entries.put(name, new long[]{method, compSize, uncompSize, crc, localOff});
            }
            off += 46L + (long) nameLen + (long) extraLen + (long) commentLen;
        }
        return entries;
    }

    private static byte[] inflateMemEntry(byte[] zip, long[] rec) throws IOException, DataFormatException {
        int method = (int) rec[0];
        long compSizeLong = rec[1];
        long uncompSizeLong = rec[2];
        long expectedCrc = rec[3];
        long localOffLong = rec[4];
        if (uncompSizeLong < 0L || uncompSizeLong > (long) MAX_SINGLE_ENTRY_UNCOMP_BYTES) {
            throw new IOException("ZIP_BOMB:entry uncompressed size exceeds 64 MiB safety cap");
        }
        if (compSizeLong < 0L || compSizeLong > (long) zip.length || localOffLong < 0L || localOffLong + 30L > (long) zip.length) {
            throw new IOException("invalid local file header bounds");
        }
        int compSize = (int) compSizeLong;
        int uncompSize = (int) uncompSizeLong;
        int localOff = (int) localOffLong;
        if (readLE32(zip, localOff) != 0x04034b50L) {
            throw new IOException("invalid local file header");
        }
        int nameLen = readLE16(zip, localOff + 26);
        int extraLen = readLE16(zip, localOff + 28);
        long dataOffLong = (long) localOff + 30L + (long) nameLen + (long) extraLen;
        if (dataOffLong < 0L || dataOffLong + (long) compSize > (long) zip.length) {
            throw new IOException("entry data out of bounds");
        }
        int dataOff = (int) dataOffLong;
        byte[] result;
        if (method == 0) {
            if (compSize != uncompSize) {
                throw new IOException("ZIP_BOMB:stored entry size mismatch (comp=" + compSize + ", declared=" + uncompSize + ")");
            }
            result = new byte[compSize];
            System.arraycopy(zip, dataOff, result, 0, compSize);
        } else if (method == 8) {
            Inflater inf = new Inflater(true);
            try {
                inf.setInput(zip, dataOff, compSize);
                ByteArrayOutputStream out = new ByteArrayOutputStream(Math.min(Math.max(uncompSize, 64), 65536));
                byte[] buf = new byte[4096];
                while (!inf.finished()) {
                    int n = inf.inflate(buf);
                    if (n == 0) {
                        if (inf.needsInput() || inf.needsDictionary()) break;
                    } else {
                        if (n > uncompSize - out.size() || n > MAX_SINGLE_ENTRY_UNCOMP_BYTES - out.size()) {
                            throw new IOException("ZIP_BOMB:inflated entry exceeds declared uncompressed size (" + uncompSize + " bytes)");
                        }
                        out.write(buf, 0, n);
                    }
                }
                result = out.toByteArray();
            } finally {
                inf.end();
            }
        } else {
            throw new IOException("unsupported ZIP compression method: " + method);
        }
        if (result.length != uncompSize) {
            throw new IOException("ZIP_BOMB:uncompressed size mismatch (expected " + uncompSize + ", got " + result.length + ")");
        }
        CRC32 crc32 = new CRC32();
        crc32.update(result);
        if ((crc32.getValue() & 0xFFFFFFFFL) != (expectedCrc & 0xFFFFFFFFL)) {
            throw new IOException("CRC32 mismatch");
        }
        return result;
    }

    private static boolean isSafeZipEntryName(String name) {
        if (name == null || name.length() == 0) return false;
        if (name.indexOf('\0') >= 0) return false;
        if (name.startsWith("/") || name.startsWith("\\")) return false;
        if (name.length() >= 2 && name.charAt(1) == ':') return false;
        String norm = name.replace('\\', '/');
        String[] parts = norm.split("/");
        for (int i = 0; i < parts.length; i++) {
            if ("..".equals(parts[i])) return false;
        }
        return true;
    }

    private static int detectJvmFeatureVersion() {
        String v = System.getProperty("java.version", "1.8");
        if (v.startsWith("1.")) {
            int dot = v.indexOf('.', 2);
            String minor = dot > 0 ? v.substring(2, dot) : v.substring(2);
            return parseInt(minor, 8);
        }
        int end = 0;
        while (end < v.length() && Character.isDigit(v.charAt(end))) end++;
        return end > 0 ? parseInt(v.substring(0, end), 8) : 8;
    }

    private static Object[] tryConvertArgs(List argStrings, Class[] pts) {
        Object[] out = new Object[pts.length];
        for (int i = 0; i < pts.length; i++) {
            String s = stringVal(argStrings.get(i));
            Class t = pts[i];
            try {
                if (t == String.class || t == Object.class) out[i] = s;
                else if (t == Integer.TYPE || t == Integer.class) out[i] = Integer.valueOf(s.trim());
                else if (t == Long.TYPE || t == Long.class) out[i] = Long.valueOf(s.trim());
                else if (t == Boolean.TYPE || t == Boolean.class) out[i] = Boolean.valueOf("true".equalsIgnoreCase(s.trim()) || "1".equals(s.trim()));
                else if (t == Double.TYPE || t == Double.class) out[i] = Double.valueOf(s.trim());
                else if (t == Float.TYPE || t == Float.class) out[i] = Float.valueOf(s.trim());
                else if (t == Short.TYPE || t == Short.class) out[i] = Short.valueOf(s.trim());
                else if (t == Byte.TYPE || t == Byte.class) out[i] = Byte.valueOf(s.trim());
                else if (t == String[].class) out[i] = s.length() == 0 ? new String[0] : s.split(",");
                else return null;
            } catch (Throwable ex) {
                return null;
            }
        }
        return out;
    }

    private static List extractArgList(Map args) {
        Object rawList = args.get("invoke_args");
        if (rawList instanceof List) {
            List src = (List) rawList;
            List out = new ArrayList(src.size());
            for (int i = 0; i < src.size(); i++) out.add(stringVal(src.get(i)));
            return out;
        }
        if (rawList instanceof Object[]) {
            Object[] src = (Object[]) rawList;
            List out = new ArrayList(src.length);
            for (int i = 0; i < src.length; i++) out.add(stringVal(src[i]));
            return out;
        }
        String rawStr = argString(args, "args", "");
        if (rawStr.length() == 0) return new ArrayList();
        String[] lines = rawStr.split("\\r?\\n");
        List out = new ArrayList();
        for (int i = 0; i < lines.length; i++) out.add(lines[i]);
        return out;
    }

    private static int readLE16(byte[] b, int off) {
        return (b[off] & 0xFF) | ((b[off + 1] & 0xFF) << 8);
    }

    private static long readLE32(byte[] b, int off) {
        return ((long) (b[off] & 0xFF))
                | ((long) (b[off + 1] & 0xFF) << 8)
                | ((long) (b[off + 2] & 0xFF) << 16)
                | ((long) (b[off + 3] & 0xFF) << 24);
    }

    private static byte[] readStreamAll(InputStream is, int hint, int maxBytes) throws IOException {
        int cap = maxBytes;
        if (cap < 0 || cap > MAX_SINGLE_ENTRY_UNCOMP_BYTES) {
            cap = MAX_SINGLE_ENTRY_UNCOMP_BYTES;
        }
        int init = hint > 0 ? Math.min(hint, Math.min(cap, 65536)) : 64;
        ByteArrayOutputStream out = new ByteArrayOutputStream(Math.max(init, 64));
        byte[] buf = new byte[4096];
        int n;
        while ((n = is.read(buf)) >= 0) {
            if (n == 0) continue;
            if (n > cap - out.size()) {
                throw new IOException("ZIP_BOMB:inflated entry exceeds allowed size (" + cap + " bytes)");
            }
            out.write(buf, 0, n);
        }
        return out.toByteArray();
    }

    private static String fileSha256Hex(File f) throws Exception {
        MessageDigest md = MessageDigest.getInstance("SHA-256");
        FileInputStream fis = new FileInputStream(f);
        try {
            byte[] buf = new byte[8192];
            int n;
            while ((n = fis.read(buf)) >= 0) md.update(buf, 0, n);
        } finally {
            fis.close();
        }
        return hexEncode(md.digest());
    }

    private static String sha256Hex(byte[] data) {
        try { return hexEncode(MessageDigest.getInstance("SHA-256").digest(data)); }
        catch (Exception e) { throw new RuntimeException(e); }
    }

    private static String randomHex(int n) {
        byte[] b = new byte[n];
        new SecureRandom().nextBytes(b);
        return hexEncode(b);
    }

    private static String hexEncode(byte[] b) {
        StringBuffer sb = new StringBuffer(b.length * 2);
        for (int i = 0; i < b.length; i++) {
            int v = b[i] & 0xff;
            sb.append(HEX.charAt(v >>> 4));
            sb.append(HEX.charAt(v & 0x0f));
        }
        return sb.toString();
    }

    private static byte[] decodeBase64(String s) {
        String alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
        ByteArrayOutputStream out = new ByteArrayOutputStream((s.length() * 3) / 4);
        int buf = 0, bits = 0;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '=') break;
            int idx = alpha.indexOf(c);
            if (idx < 0) continue;
            buf = (buf << 6) | idx;
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out.write((buf >>> bits) & 0xff);
            }
        }
        return out.toByteArray();
    }

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }

    private static String truncateUtf8(String s, int maxBytes) {
        if (s == null) return "";
        byte[] b = utf8Bytes(s);
        if (b.length <= maxBytes) return s;
        int end = maxBytes;
        while (end > 0 && (b[end] & 0xC0) == 0x80) end--;
        try { return new String(b, 0, end, "UTF-8"); } catch (Throwable t) { return new String(b, 0, end); }
    }

    private static void putException(Map out, Throwable t) {
        out.put("exception_class", t.getClass().getName());
        out.put("exception_message", t.getMessage() != null ? t.getMessage() : "");
        StringWriter sw = new StringWriter();
        t.printStackTrace(new PrintWriter(sw));
        String s = sw.toString();
        byte[] b = utf8Bytes(s);
        if (b.length > MAX_STACK_BYTES) {
            out.put("stack_trace", truncateUtf8(s, MAX_STACK_BYTES));
            out.put("stack_truncated", "1");
        } else {
            out.put("stack_trace", s);
            out.put("stack_truncated", "0");
        }
    }

    private static int parseTimeoutMs(String raw) {
        int v = parseInt(raw, DEFAULT_TIMEOUT_MS);
        if (v < 100) v = DEFAULT_TIMEOUT_MS;
        if (v > MAX_TIMEOUT_MS) v = MAX_TIMEOUT_MS;
        return v;
    }

    private static boolean isTrue(String s) {
        return "1".equals(s) || "true".equalsIgnoreCase(s);
    }

    private static int parseInt(String s, int def) {
        try { return Integer.parseInt(s.trim()); } catch (Throwable t) { return def; }
    }

    private static long parseLongSafe(String s, long def) {
        try { return Long.parseLong(s.trim()); } catch (Throwable t) { return def; }
    }

    private static String stringVal(Object v) {
        if (v == null) return "";
        if (v instanceof byte[]) {
            try { return new String((byte[]) v, "UTF-8"); } catch (Throwable t) { return new String((byte[]) v); }
        }
        return String.valueOf(v);
    }

    private static String argString(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        return stringVal(v);
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }
}
