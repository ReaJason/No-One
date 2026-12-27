import java.io.ByteArrayOutputStream;
import java.io.File;
import java.lang.management.ManagementFactory;
import java.lang.reflect.Array;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * JDK 22+ Foreign Function & Memory (FFM) zero-drop native adapter
 * (java.code_exec.ffm.adapter v1.0.0).
 *
 * Single top-level class, Java 1.5 compatible (major 49.0), zero inner/anonymous classes,
 * zero static references to java.lang.invoke.* or java.lang.foreign.* types.
 */
public final class JavaCodeExecFfmAdapterPlugin {

    private static final long MAX_SINGLE_ALLOC_BYTES = 16L * 1024L * 1024L;
    private static final long MAX_TOTAL_ALLOC_BYTES = 64L * 1024L * 1024L;
    private static final int MAX_MEMORY_READ_BYTES = 128 * 1024;
    private static final String HEX = "0123456789abcdef";

    private static final Method NIO_FILE_TO_PATH;
    private static final Method NIO_PATH_TO_REAL;
    private static final Method NIO_FILES_IS_SYMLINK;
    private static final Object NIO_EMPTY_LINK_OPTS;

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

    private static volatile long upcallLastCount = 0L;
    private static volatile long upcallLastArg0 = 0L;
    private static volatile long upcallLastArg1 = 0L;
    private static volatile long upcallLastArg2 = 0L;

    private volatile Object hostRef;
    private volatile boolean registeredTool;
    private final Map libs;
    private final Map mems;
    private final Map upcalls;
    private long totalAllocated;
    private long handleSeq;

    public JavaCodeExecFfmAdapterPlugin() {
        this.libs = new LinkedHashMap();
        this.mems = new LinkedHashMap();
        this.upcalls = new LinkedHashMap();
        this.totalAllocated = 0L;
        this.handleSeq = 0L;
    }

    public static void onUpcallVoid0() {
        upcallLastCount++;
    }

    public static void onUpcallVoid1(long a0) {
        upcallLastCount++;
        upcallLastArg0 = a0;
    }

    public static void onUpcallVoid2(long a0, long a1) {
        upcallLastCount++;
        upcallLastArg0 = a0;
        upcallLastArg1 = a1;
    }

    public static void onUpcallVoid3(long a0, long a1, long a2) {
        upcallLastCount++;
        upcallLastArg0 = a0;
        upcallLastArg1 = a1;
        upcallLastArg2 = a2;
    }

    public static long onUpcallI64_0() {
        upcallLastCount++;
        return upcallLastCount;
    }

    public static long onUpcallI64_1(long a0) {
        upcallLastCount++;
        upcallLastArg0 = a0;
        return a0;
    }

    public static long onUpcallI64_2(long a0, long a1) {
        upcallLastCount++;
        upcallLastArg0 = a0;
        upcallLastArg1 = a1;
        return a0 + a1;
    }

    public static long onUpcallI64_3(long a0, long a1, long a2) {
        upcallLastCount++;
        upcallLastArg0 = a0;
        upcallLastArg1 = a1;
        upcallLastArg2 = a2;
        return a0 + a1 + a2;
    }

    public static int onUpcallObj2(Object a0, Object a1) {
        upcallLastCount++;
        return 0;
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String cmd = (String) ctx[0];
        if ("host_bind".equals(cmd)) {
            if (ctx.length >= 2) this.hostRef = ctx[1];
            maybeRegisterTool();
            return true;
        }
        if ("close".equals(cmd) || "tool_close".equals(cmd)) {
            closeAll();
            return true;
        }
        if ("tool_describe".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof Map) {
            Map out = (Map) ctx[1];
            out.put("ok", "1");
            out.put("tool_id", "ffm");
            out.put("version", "1.0.0");
            out.put("supported", isFfmSupported() ? "1" : "0");
            out.put("native_access_permitted", isNativeAccessPermitted() ? "1" : "0");
            out.put("actions", "probe,call,dlopen_memfd,create_memfd,close_fd,alloc,read_memory,write_memory,free,load_library,release_library,list_handles,upcall_test");
            return true;
        }
        if ("tool_init".equals(cmd) && ctx.length >= 4 && ctx[3] instanceof Map) {
            Map out = (Map) ctx[3];
            if (!isFfmSupported()) {
                setErr(out, "ffm_unsupported", "JDK 22+ is required for java.lang.foreign FFM");
                return false;
            }
            if (!isNativeAccessPermitted()) {
                setErr(out, "ffm_native_access_denied", "FFM native access restricted; start JVM with --enable-native-access=ALL-UNNAMED");
                return false;
            }
            out.put("ok", "1");
            return true;
        }
        if ("tool_call".equals(cmd) && ctx.length >= 6 && ctx[4] instanceof Map && ctx[5] instanceof Map) {
            Map callArgs = new LinkedHashMap((Map) ctx[4]);
            callArgs.put("action", stringVal(ctx[3]));
            runExec(callArgs, (Map) ctx[5]);
            return true;
        }
        if ("tool_release_lease".equals(cmd) && ctx.length >= 3 && ctx[2] instanceof List) {
            releaseOwnedHandles((List) ctx[2]);
            return true;
        }
        if ("exec".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private void maybeRegisterTool() {
        Object host = hostRef;
        if (host == null || registeredTool) return;
        if (!isFfmSupported()) return;
        Map meta = new LinkedHashMap();
        meta.put("status", isNativeAccessPermitted() ? "available" : "restricted");
        meta.put("java_major", String.valueOf(parseJavaSpecMajor()));
        meta.put("native_access_permitted", isNativeAccessPermitted() ? "1" : "0");
        try {
            if (host.equals(new Object[]{"tool_register", "ffm", this, meta})) {
                registeredTool = true;
            }
        } catch (Throwable ignored) {}
    }

    private synchronized void closeAll() {
        for (Iterator it = mems.values().iterator(); it.hasNext();) {
            Object[] rec = (Object[]) it.next();
            closeArenaQuietly(rec[0]);
        }
        mems.clear();
        totalAllocated = 0L;
        for (Iterator it = upcalls.values().iterator(); it.hasNext();) {
            Object[] rec = (Object[]) it.next();
            closeArenaQuietly(rec[0]);
        }
        upcalls.clear();
        for (Iterator it = libs.values().iterator(); it.hasNext();) {
            Object[] rec = (Object[]) it.next();
            closeArenaQuietly(rec[0]);
        }
        libs.clear();
        registeredTool = false;
    }

    private synchronized void releaseOwnedHandles(List owned) {
        if (owned == null) return;
        for (int i = 0; i < owned.size(); i++) {
            String hid = String.valueOf(owned.get(i));
            if (hid.startsWith("mem_")) {
                Object[] rec = (Object[]) mems.remove(hid);
                if (rec != null) {
                    totalAllocated -= ((Long) rec[2]).longValue();
                    if (totalAllocated < 0L) totalAllocated = 0L;
                    closeArenaQuietly(rec[0]);
                }
            } else if (hid.startsWith("lib_")) {
                Object[] rec = (Object[]) libs.remove(hid);
                if (rec != null) closeArenaQuietly(rec[0]);
            } else if (hid.startsWith("upcall_")) {
                Object[] rec = (Object[]) upcalls.remove(hid);
                if (rec != null) closeArenaQuietly(rec[0]);
            }
        }
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        maybeRegisterTool();
        try {
            String action = argString(args, "action", "probe").trim().toLowerCase(Locale.ENGLISH);
            if ("probe".equals(action)) {
                handleProbe(out);
                return;
            }
            if (!isFfmSupported()) {
                setErr(out, "ffm_unsupported", "JDK 22+ is required for java.lang.foreign FFM (detected Java " + parseJavaSpecMajor() + ")");
                return;
            }
            if ("call".equals(action) || "invoke".equals(action)) {
                handleCall(args, out);
                return;
            }
            if ("dlopen_memfd".equals(action)) {
                handleDlopenMemfd(args, out);
                return;
            }
            if ("create_memfd".equals(action)) {
                handleCreateMemfd(args, out);
                return;
            }
            if ("close_fd".equals(action)) {
                handleCloseFd(args, out);
                return;
            }
            if ("load_library".equals(action)) {
                handleLoadLibrary(args, out);
                return;
            }
            if ("release_library".equals(action)) {
                handleReleaseLibrary(args, out);
                return;
            }
            if ("alloc".equals(action)) {
                handleAlloc(args, out);
                return;
            }
            if ("free".equals(action)) {
                handleFree(args, out);
                return;
            }
            if ("read_memory".equals(action)) {
                handleReadMemory(args, out);
                return;
            }
            if ("write_memory".equals(action)) {
                handleWriteMemory(args, out);
                return;
            }
            if ("list_handles".equals(action)) {
                handleListHandles(out);
                return;
            }
            if ("upcall_test".equals(action)) {
                handleUpcallTest(args, out);
                return;
            }
            setErr(out, "invalid_action", "unsupported ffm adapter action: " + action);
        } catch (InvocationTargetException ite) {
            Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
            if (isNativeAccessException(cause)) {
                setErr(out, "ffm_native_access_denied", "FFM native access restricted; start JVM with --enable-native-access=ALL-UNNAMED (" + cause.getMessage() + ")");
                out.put("hint", "--enable-native-access=ALL-UNNAMED");
                out.put("native_access_permitted", "0");
            } else {
                setErr(out, "ffm_error", cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
            }
        } catch (Throwable t) {
            if (isNativeAccessException(t)) {
                setErr(out, "ffm_native_access_denied", "FFM native access restricted; start JVM with --enable-native-access=ALL-UNNAMED (" + t.getMessage() + ")");
                out.put("hint", "--enable-native-access=ALL-UNNAMED");
                out.put("native_access_permitted", "0");
            } else {
                setErr(out, "ffm_error", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
            }
        } finally {
            if (!out.containsKey("duration_ms")) {
                out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            }
        }
    }

    private void handleProbe(Map out) {
        int javaMajor = parseJavaSpecMajor();
        boolean supported = isFfmSupported();
        boolean permitted = supported && isNativeAccessPermitted();
        String normOs = normalizeOs(System.getProperty("os.name", ""));
        String normArch = normalizeArch(System.getProperty("os.arch", ""));
        boolean memfdAvail = supported && permitted && "linux".equals(normOs) && probeMemfdAvailable();

        out.put("ok", "1");
        out.put("supported", supported ? "1" : "0");
        out.put("java_major", String.valueOf(javaMajor));
        out.put("native_access_permitted", permitted ? "1" : "0");
        out.put("os", normOs);
        out.put("arch", normArch);
        out.put("memfd_available", memfdAvail ? "1" : "0");
        if (supported && !permitted) {
            out.put("hint", "--enable-native-access=ALL-UNNAMED");
        }
    }

    private void handleCall(Map args, Map out) throws Exception {
        String symbol = argString(args, "symbol", "").trim();
        if (symbol.length() == 0) {
            setErr(out, "invalid_argument", "symbol is required");
            return;
        }
        String library = argString(args, "library", "").trim();
        String libId = argString(args, "lib_id", "").trim();
        String retType = normalizeTypeName(argString(args, "ret_type", argString(args, "return_type", "void")));
        String argTypesCsv = argString(args, "arg_types_csv", "").trim();
        String argsJson = argString(args, "args_json", "").trim();
        boolean captureErrno = isTrue(argString(args, "capture_errno", argString(args, "capture_last_error", "0")));

        List parsedTypes = parseArgTypesCsv(argTypesCsv);
        List parsedArgs = null;
        if (argsJson.length() > 0) {
            Object decoded = parseJsonValue(argsJson, new int[]{0});
            if (!(decoded instanceof List)) {
                setErr(out, "invalid_argument", "args_json must be a JSON array");
                return;
            }
            parsedArgs = (List) decoded;
        } else if (args.get("native_args") instanceof List) {
            List raw = (List) args.get("native_args");
            parsedArgs = new ArrayList();
            if (parsedTypes.isEmpty()) {
                for (int i = 0; i < raw.size(); i++) {
                    Object item = raw.get(i);
                    if (item instanceof Map) {
                        Map m = (Map) item;
                        parsedTypes.add(normalizeTypeName(argString(m, "type", "i64")));
                        parsedArgs.add(m.get("value"));
                    } else {
                        parsedTypes.add("i64");
                        parsedArgs.add(item);
                    }
                }
            } else {
                parsedArgs.addAll(raw);
            }
        } else {
            parsedArgs = new ArrayList();
        }

        if (parsedTypes.isEmpty() && !parsedArgs.isEmpty()) {
            for (int i = 0; i < parsedArgs.size(); i++) {
                Object v = parsedArgs.get(i);
                if (v instanceof String) parsedTypes.add("cstr");
                else if (v instanceof Number) parsedTypes.add("i64");
                else if (v instanceof Map && ((Map) v).containsKey("out_buf")) parsedTypes.add("out_buf:" + ((Map) v).get("out_buf"));
                else if (v instanceof Map && (((Map) v).containsKey("b64") || ((Map) v).containsKey("hex"))) parsedTypes.add("bytes");
                else parsedTypes.add("ptr");
            }
        }
        if (parsedTypes.size() != parsedArgs.size()) {
            setErr(out, "invalid_argument", "arg_types_csv count (" + parsedTypes.size() + ") != args count (" + parsedArgs.size() + ")");
            return;
        }

        Object arena = newConfinedArena();
        try {
            Object symSeg = resolveSymbol(libId, library, symbol, arena, args, out);
            if (symSeg == null) return;

            Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
            Class mlCls = Class.forName("java.lang.foreign.MemoryLayout");
            Class fdCls = Class.forName("java.lang.foreign.FunctionDescriptor");
            Class msCls = Class.forName("java.lang.foreign.MemorySegment");
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            Class optCls = Class.forName("java.lang.foreign.Linker$Option");

            Object[] argLayouts = (Object[]) Array.newInstance(mlCls, parsedTypes.size());
            Object[] invokeVals = new Object[parsedTypes.size() + (captureErrno ? 1 : 0)];
            List outBufSpecs = new ArrayList();

            int valOff = captureErrno ? 1 : 0;
            for (int i = 0; i < parsedTypes.size(); i++) {
                String t = (String) parsedTypes.get(i);
                Object v = parsedArgs.get(i);
                if (t.startsWith("out_buf")) {
                    int bufLen = 256;
                    int colon = t.indexOf(':');
                    if (colon > 0) {
                        bufLen = parseInt(t.substring(colon + 1), 256);
                    } else if (v instanceof Map && ((Map) v).get("out_buf") instanceof Number) {
                        bufLen = ((Number) ((Map) v).get("out_buf")).intValue();
                    } else if (v instanceof Number) {
                        bufLen = ((Number) v).intValue();
                    }
                    if (bufLen <= 0 || bufLen > MAX_MEMORY_READ_BYTES) {
                        setErr(out, "invalid_argument", "out_buf size out of range (1.." + MAX_MEMORY_READ_BYTES + "): " + bufLen);
                        return;
                    }
                    Object seg = arenaAllocate(arena, (long) bufLen, 8L);
                    argLayouts[i] = layoutForType("ptr", vlCls);
                    invokeVals[valOff + i] = seg;
                    outBufSpecs.add(new Object[]{new Integer(i), seg, new Integer(bufLen)});
                } else {
                    argLayouts[i] = layoutForType(t, vlCls);
                    if (argLayouts[i] == null) {
                        setErr(out, "invalid_argument", "unsupported arg type: " + t);
                        return;
                    }
                    invokeVals[valOff + i] = marshalArg(t, v, arena, msCls, out);
                    if ("0".equals(argString(out, "ok", "1"))) return;
                }
            }

            Object funcDesc;
            if ("void".equals(retType)) {
                funcDesc = fdCls.getMethod("ofVoid", new Class[]{argLayouts.getClass()}).invoke(null, new Object[]{argLayouts});
            } else {
                Object retLayout = layoutForType(retType, vlCls);
                if (retLayout == null) {
                    setErr(out, "invalid_argument", "unsupported ret_type: " + retType);
                    return;
                }
                funcDesc = fdCls.getMethod("of", new Class[]{mlCls, argLayouts.getClass()}).invoke(null, new Object[]{retLayout, argLayouts});
            }

            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            Object optionsArr = Array.newInstance(optCls, captureErrno ? 1 : 0);
            Object capturedStateSeg = null;
            Object capturedLayout = null;
            if (captureErrno) {
                Method ccs = optCls.getMethod("captureCallState", new Class[]{String[].class});
                Object opt = ccs.invoke(null, new Object[]{new String[]{"errno"}});
                Array.set(optionsArr, 0, opt);
                capturedLayout = optCls.getMethod("captureStateLayout", new Class[0]).invoke(null, new Object[0]);
                capturedStateSeg = Class.forName("java.lang.foreign.SegmentAllocator")
                        .getMethod("allocate", new Class[]{mlCls}).invoke(arena, new Object[]{capturedLayout});
                invokeVals[0] = capturedStateSeg;
            }

            Method downcallM = linkerCls.getMethod("downcallHandle", new Class[]{msCls, fdCls, optionsArr.getClass()});
            Object mh = downcallM.invoke(linker, new Object[]{symSeg, funcDesc, optionsArr});
            Class mhCls = Class.forName("java.lang.invoke.MethodHandle");
            Method invM = mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class});
            Object rawRet = invM.invoke(mh, new Object[]{invokeVals});

            String retStr = "void";
            String retHex = "";
            if ("void".equals(retType)) {
                retStr = "void";
            } else if ("i8".equals(retType) || "u8".equals(retType)) {
                int iv = ((Number) rawRet).byteValue();
                if ("u8".equals(retType)) iv &= 0xFF;
                retStr = String.valueOf(iv);
                retHex = "0x" + Integer.toHexString(iv & 0xFF);
            } else if ("i16".equals(retType) || "u16".equals(retType)) {
                int iv = ((Number) rawRet).shortValue();
                if ("u16".equals(retType)) iv &= 0xFFFF;
                retStr = String.valueOf(iv);
                retHex = "0x" + Integer.toHexString(iv & 0xFFFF);
            } else if ("i32".equals(retType) || "bool".equals(retType)) {
                int iv = ((Number) rawRet).intValue();
                retStr = "bool".equals(retType) ? (iv != 0 ? "true" : "false") : String.valueOf(iv);
                retHex = "0x" + Integer.toHexString(iv);
            } else if ("u32".equals(retType)) {
                long lv = ((Number) rawRet).intValue() & 0xFFFFFFFFL;
                retStr = String.valueOf(lv);
                retHex = "0x" + Long.toHexString(lv);
            } else if ("i64".equals(retType)) {
                long lv = ((Number) rawRet).longValue();
                retStr = String.valueOf(lv);
                retHex = "0x" + Long.toHexString(lv);
            } else if ("u64".equals(retType)) {
                long lv = ((Number) rawRet).longValue();
                retStr = toUnsignedLongString(lv);
                retHex = "0x" + Long.toHexString(lv);
            } else if ("f32".equals(retType)) {
                retStr = String.valueOf(rawRet);
            } else if ("f64".equals(retType)) {
                retStr = String.valueOf(rawRet);
            } else if ("ptr".equals(retType)) {
                long addr = rawRet == null ? 0L : segmentAddress(rawRet);
                retStr = "0x" + Long.toHexString(addr);
                retHex = retStr;
            } else if ("cstr".equals(retType)) {
                long addr = rawRet == null ? 0L : segmentAddress(rawRet);
                if (addr == 0L) {
                    retStr = "null";
                } else {
                    Object reinterp = msCls.getMethod("reinterpret", new Class[]{Long.TYPE}).invoke(rawRet, new Object[]{new Long(4096L)});
                    retStr = (String) msCls.getMethod("getString", new Class[]{Long.TYPE}).invoke(reinterp, new Object[]{new Long(0L)});
                    retHex = "0x" + Long.toHexString(addr);
                }
            }

            out.put("ok", "1");
            out.put("symbol", symbol);
            out.put("ret_type", retType);
            out.put("ret", retStr);
            out.put("result", retStr);
            if (retHex.length() > 0) out.put("ret_hex", retHex);

            if (captureErrno && capturedStateSeg != null && capturedLayout != null) {
                int errVal = readErrnoFromCapturedState(capturedStateSeg, capturedLayout, vlCls);
                out.put("errno", String.valueOf(errVal));
            }

            if (!outBufSpecs.isEmpty()) {
                out.put("out_buffers_json", encodeOutBuffersJson(outBufSpecs, vlCls));
            }
        } finally {
            closeArenaQuietly(arena);
        }
    }

    private void handleDlopenMemfd(Map args, Map out) throws Exception {
        String normOs = normalizeOs(System.getProperty("os.name", ""));
        if (!"linux".equals(normOs)) {
            setErr(out, "unsupported_platform", "memfd_create is only supported on Linux (detected: " + normOs + ")");
            return;
        }
        byte[] soBytes = resolveBytesArg(args, new String[]{"so_bytes", "payload", "so_b64", "payload_b64"});
        if (soBytes == null || soBytes.length == 0) {
            setErr(out, "invalid_argument", "so_bytes or so_b64 is required");
            return;
        }
        String name = argString(args, "name", "memlib.so").trim();
        if (name.length() == 0) name = "memlib.so";

        int fd = createAndWriteMemfd(name, soBytes, true);
        if (fd < 0) {
            setErr(out, "memfd_create_failed", "memfd_create/write failed on Linux");
            return;
        }
        Object sharedArena = newSharedArena();
        try {
            Class pathCls = Class.forName("java.nio.file.Path");
            Class pathsCls = Class.forName("java.nio.file.Paths");
            Object pathObj = pathsCls.getMethod("get", new Class[]{String.class, String[].class})
                    .invoke(null, new Object[]{"/proc/self/fd/" + fd, new String[0]});
            Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
            Class arenaCls = Class.forName("java.lang.foreign.Arena");
            Object lookup = slCls.getMethod("libraryLookup", new Class[]{pathCls, arenaCls})
                    .invoke(null, new Object[]{pathObj, sharedArena});

            String libId = nextHandleId("lib_");
            synchronized (this) {
                libs.put(libId, new Object[]{sharedArena, lookup, "/proc/self/fd/" + fd + " (memfd:" + name + ")"});
            }
            sharedArena = null; // owned by libs now

            out.put("ok", "1");
            out.put("lib_id", libId);
            out.put("load_method", "memfd");
            out.put("memfd_fd", String.valueOf(fd));
            out.put("noexec_bypassed", "1");

            String checkSym = argString(args, "symbol", "").trim();
            if (checkSym.length() > 0) {
                Object symOpt = Class.forName("java.lang.foreign.SymbolLookup")
                        .getMethod("find", new Class[]{String.class}).invoke(lookup, new Object[]{checkSym});
                Class optCls = Class.forName("java.util.Optional");
                boolean found = Boolean.TRUE.equals(optCls.getMethod("isPresent", new Class[0]).invoke(symOpt, new Object[0]));
                out.put("symbol", checkSym);
                out.put("symbol_found", found ? "1" : "0");
                if (found) {
                    Object seg = optCls.getMethod("get", new Class[0]).invoke(symOpt, new Object[0]);
                    out.put("symbol_address", "0x" + Long.toHexString(segmentAddress(seg)));
                }
            }
        } finally {
            closeNativeFd(fd);
            if (sharedArena != null) closeArenaQuietly(sharedArena);
        }
    }

    private void handleCreateMemfd(Map args, Map out) throws Exception {
        String normOs = normalizeOs(System.getProperty("os.name", ""));
        if (!"linux".equals(normOs)) {
            setErr(out, "unsupported_platform", "memfd_create is only supported on Linux");
            return;
        }
        byte[] data = resolveBytesArg(args, new String[]{"bytes", "payload", "data", "bytes_b64", "payload_b64"});
        if (data == null || data.length == 0) {
            setErr(out, "invalid_argument", "bytes payload is required");
            return;
        }
        String name = argString(args, "name", "membin").trim();
        if (name.length() == 0) name = "membin";
        boolean cloexec = isTrue(argString(args, "cloexec", "0"));
        int fd = createAndWriteMemfd(name, data, cloexec);
        if (fd < 0) {
            setErr(out, "memfd_create_failed", "memfd_create failed");
            return;
        }
        String pid = detectPid();
        out.put("ok", "1");
        out.put("fd", String.valueOf(fd));
        out.put("memfd_fd", String.valueOf(fd));
        out.put("proc_self_path", "/proc/self/fd/" + fd);
        out.put("proc_pid_path", pid.length() > 0 ? ("/proc/" + pid + "/fd/" + fd) : ("/proc/self/fd/" + fd));
    }

    private void handleCloseFd(Map args, Map out) throws Exception {
        int fd = parseInt(argString(args, "fd", "-1"), -1);
        if (fd < 0) {
            setErr(out, "invalid_argument", "valid fd is required");
            return;
        }
        int rc = closeNativeFd(fd);
        out.put("ok", rc == 0 ? "1" : "0");
        out.put("rc", String.valueOf(rc));
    }

    private void handleLoadLibrary(Map args, Map out) throws Exception {
        String libSpec = argString(args, "library", argString(args, "name", "")).trim();
        if (libSpec.length() == 0 || libSpec.indexOf('\0') >= 0) {
            setErr(out, "invalid_argument", "library name or path is required");
            return;
        }
        String effectiveSpec = resolveAllowedLibraryPath(libSpec, args, out);
        if (effectiveSpec == null) {
            return;
        }
        Object sharedArena = newSharedArena();
        try {
            Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
            Class arenaCls = Class.forName("java.lang.foreign.Arena");
            Object lookup;
            if ("process".equalsIgnoreCase(effectiveSpec) || "__process__".equalsIgnoreCase(effectiveSpec)) {
                Class linkerCls = Class.forName("java.lang.foreign.Linker");
                Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
                lookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
            } else {
                lookup = slCls.getMethod("libraryLookup", new Class[]{String.class, arenaCls})
                        .invoke(null, new Object[]{effectiveSpec, sharedArena});
            }
            String libId = nextHandleId("lib_");
            synchronized (this) {
                libs.put(libId, new Object[]{sharedArena, lookup, effectiveSpec});
            }
            sharedArena = null;
            out.put("ok", "1");
            out.put("lib_id", libId);
            out.put("library", libSpec);
            out.put("resolved_path", effectiveSpec);
        } finally {
            if (sharedArena != null) closeArenaQuietly(sharedArena);
        }
    }

    private void handleReleaseLibrary(Map args, Map out) {
        String libId = argString(args, "lib_id", "").trim();
        Object[] rec;
        synchronized (this) {
            rec = (Object[]) libs.remove(libId);
        }
        if (rec == null) {
            setErr(out, "handle_not_found", "library handle not found: " + libId);
            return;
        }
        closeArenaQuietly(rec[0]);
        out.put("ok", "1");
        out.put("released", libId);
    }

    private void handleAlloc(Map args, Map out) throws Exception {
        long size = parseLong(argString(args, "size", "0"), 0L);
        byte[] initData = resolveBytesArg(args, new String[]{"data", "bytes", "data_b64"});
        String strVal = argString(args, "value", "");
        if (size <= 0L && initData != null) size = initData.length;
        if (size <= 0L && strVal.length() > 0) size = utf8Bytes(strVal).length + 1L;
        if (size <= 0L || size > MAX_SINGLE_ALLOC_BYTES) {
            setErr(out, "invalid_argument", "alloc size out of bounds (1.." + MAX_SINGLE_ALLOC_BYTES + ")");
            return;
        }
        synchronized (this) {
            if (size > MAX_TOTAL_ALLOC_BYTES - totalAllocated) {
                setErr(out, "allocation_limit_exceeded", "total FFM allocations exceed 64 MiB limit");
                return;
            }
            totalAllocated += size;
        }
        Object sharedArena = newSharedArena();
        boolean committed = false;
        try {
            Object seg = arenaAllocate(sharedArena, size, 8L);
            if (initData != null && initData.length > 0) {
                copyBytesToSegment(initData, seg, 0L);
            } else if (strVal.length() > 0) {
                byte[] utf8 = utf8Bytes(strVal);
                copyBytesToSegment(utf8, seg, 0L);
            }
            String memId = nextHandleId("mem_");
            synchronized (this) {
                mems.put(memId, new Object[]{sharedArena, seg, new Long(size)});
                committed = true;
            }
            out.put("ok", "1");
            out.put("mem_id", memId);
            out.put("handle_id", memId);
            out.put("size", String.valueOf(size));
            out.put("address", "0x" + Long.toHexString(segmentAddress(seg)));
        } finally {
            if (!committed) {
                synchronized (this) {
                    totalAllocated -= size;
                    if (totalAllocated < 0L) totalAllocated = 0L;
                }
                closeArenaQuietly(sharedArena);
            }
        }
    }

    private void handleFree(Map args, Map out) {
        String id = argString(args, "mem_id", argString(args, "handle_id", "")).trim();
        Object[] rec;
        synchronized (this) {
            rec = (Object[]) mems.remove(id);
            if (rec != null) {
                totalAllocated -= ((Long) rec[2]).longValue();
                if (totalAllocated < 0L) totalAllocated = 0L;
            }
        }
        if (rec == null) {
            setErr(out, "handle_not_found", "memory handle not found: " + id);
            return;
        }
        closeArenaQuietly(rec[0]);
        out.put("ok", "1");
        out.put("freed", id);
    }

    private void handleReadMemory(Map args, Map out) throws Exception {
        String id = argString(args, "mem_id", argString(args, "handle_id", "")).trim();
        Object[] rec;
        synchronized (this) { rec = (Object[]) mems.get(id); }
        if (rec == null) {
            setErr(out, "handle_not_found", "memory handle not found: " + id);
            return;
        }
        long cap = ((Long) rec[2]).longValue();
        long offset = parseLong(argString(args, "offset", "0"), 0L);
        long len = parseLong(argString(args, "length", String.valueOf(Math.min(cap, 256L))), 256L);
        if (offset < 0L || len < 0L || offset > cap || len > cap - offset) {
            setErr(out, "invalid_argument", "read_memory out of bounds");
            return;
        }
        int rlen = (int) Math.min(len, (long) MAX_MEMORY_READ_BYTES);
        byte[] data = readSegmentBytes(rec[1], offset, rlen);
        out.put("ok", "1");
        out.put("length", String.valueOf(data.length));
        out.put("hex", hexEncode(data));
        out.put("data", data);
    }

    private void handleWriteMemory(Map args, Map out) throws Exception {
        String id = argString(args, "mem_id", argString(args, "handle_id", "")).trim();
        Object[] rec;
        synchronized (this) { rec = (Object[]) mems.get(id); }
        if (rec == null) {
            setErr(out, "handle_not_found", "memory handle not found: " + id);
            return;
        }
        byte[] data = resolveBytesArg(args, new String[]{"data", "bytes", "data_b64"});
        if (data == null || data.length == 0) {
            setErr(out, "invalid_argument", "non-empty data payload required");
            return;
        }
        long cap = ((Long) rec[2]).longValue();
        long offset = parseLong(argString(args, "offset", "0"), 0L);
        if (offset < 0L || offset > cap || (long) data.length > cap - offset) {
            setErr(out, "invalid_argument", "write_memory out of bounds");
            return;
        }
        copyBytesToSegment(data, rec[1], offset);
        out.put("ok", "1");
        out.put("written", String.valueOf(data.length));
    }

    private void handleListHandles(Map out) {
        List libList = new ArrayList();
        List memList = new ArrayList();
        List upcallList = new ArrayList();
        synchronized (this) {
            for (Iterator it = libs.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] r = (Object[]) e.getValue();
                Map item = new LinkedHashMap();
                item.put("lib_id", String.valueOf(e.getKey()));
                item.put("path", String.valueOf(r[2]));
                libList.add(item);
            }
            for (Iterator it = mems.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] r = (Object[]) e.getValue();
                Map item = new LinkedHashMap();
                item.put("mem_id", String.valueOf(e.getKey()));
                item.put("size", String.valueOf(r[2]));
                try { item.put("address", "0x" + Long.toHexString(segmentAddress(r[1]))); } catch (Throwable ignored) {}
                memList.add(item);
            }
            for (Iterator it = upcalls.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] r = (Object[]) e.getValue();
                Map item = new LinkedHashMap();
                item.put("upcall_id", String.valueOf(e.getKey()));
                item.put("trampoline", String.valueOf(r[2]));
                try { item.put("address", "0x" + Long.toHexString(segmentAddress(r[1]))); } catch (Throwable ignored) {}
                upcallList.add(item);
            }
        }
        out.put("ok", "1");
        out.put("libraries", libList);
        out.put("memory", memList);
        out.put("upcalls", upcallList);
        out.put("total_allocated_bytes", String.valueOf(totalAllocated));
    }

    private void handleUpcallTest(Map args, Map out) throws Exception {
        long before = upcallLastCount;
        long a0 = parseLong(argString(args, "a0", "17"), 17L);
        long a1 = parseLong(argString(args, "a1", "25"), 25L);
        Object sharedArena = newSharedArena();
        try {
            Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
            Class mlCls = Class.forName("java.lang.foreign.MemoryLayout");
            Class fdCls = Class.forName("java.lang.foreign.FunctionDescriptor");
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            Class arenaCls = Class.forName("java.lang.foreign.Arena");
            Class optCls = Class.forName("java.lang.foreign.Linker$Option");
            Class msCls = Class.forName("java.lang.foreign.MemorySegment");

            Object i64Layout = vlCls.getField("JAVA_LONG").get(null);
            Object[] argLayouts = (Object[]) Array.newInstance(mlCls, 2);
            argLayouts[0] = i64Layout;
            argLayouts[1] = i64Layout;
            Object desc = fdCls.getMethod("of", new Class[]{mlCls, argLayouts.getClass()})
                    .invoke(null, new Object[]{i64Layout, argLayouts});

            Class mhsCls = Class.forName("java.lang.invoke.MethodHandles");
            Class lookupCls = Class.forName("java.lang.invoke.MethodHandles$Lookup");
            Class mtCls = Class.forName("java.lang.invoke.MethodType");
            Class mhCls = Class.forName("java.lang.invoke.MethodHandle");
            Object lookup = mhsCls.getMethod("lookup", new Class[0]).invoke(null, new Object[0]);
            Object mt = mtCls.getMethod("methodType", new Class[]{Class.class, Class[].class})
                    .invoke(null, new Object[]{Long.TYPE, new Class[]{Long.TYPE, Long.TYPE}});
            Object targetMh = lookupCls.getMethod("findStatic", new Class[]{Class.class, String.class, mtCls})
                    .invoke(lookup, new Object[]{JavaCodeExecFfmAdapterPlugin.class, "onUpcallI64_2", mt});

            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            Object emptyOpts = Array.newInstance(optCls, 0);
            Object stubSeg = linkerCls.getMethod("upcallStub", new Class[]{mhCls, fdCls, arenaCls, emptyOpts.getClass()})
                    .invoke(linker, new Object[]{targetMh, desc, sharedArena, emptyOpts});

            long stubAddr = segmentAddress(stubSeg);
            // Round-trip invoke the generated upcall stub via a native downcallHandle!
            Object downMh = linkerCls.getMethod("downcallHandle", new Class[]{msCls, fdCls, emptyOpts.getClass()})
                    .invoke(linker, new Object[]{stubSeg, desc, emptyOpts});
            Object res = mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class})
                    .invoke(downMh, new Object[]{new Object[]{new Long(a0), new Long(a1)}});

            String upcallId = nextHandleId("upcall_");
            synchronized (this) {
                upcalls.put(upcallId, new Object[]{sharedArena, stubSeg, "onUpcallI64_2"});
            }
            sharedArena = null;

            out.put("ok", "1");
            out.put("upcall_id", upcallId);
            out.put("stub_address", "0x" + Long.toHexString(stubAddr));
            out.put("result", String.valueOf(res));
            out.put("invocations", String.valueOf(upcallLastCount - before));
            out.put("trampoline", "onUpcallI64_2");
        } finally {
            if (sharedArena != null) closeArenaQuietly(sharedArena);
        }
    }

    // ==================== Reflective FFM Helpers ====================

    private Object resolveSymbol(String libId, String library, String symbol, Object arena, Map args, Map out) throws Exception {
        Class linkerCls = Class.forName("java.lang.foreign.Linker");
        Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
        Class arenaCls = Class.forName("java.lang.foreign.Arena");
        Class optCls = Class.forName("java.util.Optional");
        Method isPresentM = optCls.getMethod("isPresent", new Class[0]);
        Method getM = optCls.getMethod("get", new Class[0]);

        Object lookup = null;
        if (libId.length() > 0) {
            Object[] rec;
            synchronized (this) { rec = (Object[]) libs.get(libId); }
            if (rec == null) {
                setErr(out, "handle_not_found", "library handle not found: " + libId);
                return null;
            }
            lookup = rec[1];
        } else if (library.length() == 0 || "process".equalsIgnoreCase(library) || "__process__".equalsIgnoreCase(library) || "default".equalsIgnoreCase(library)) {
            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            lookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
        } else {
            if (library.indexOf('\0') >= 0) {
                setErr(out, "invalid_argument", "NUL byte in library path");
                return null;
            }
            String effectiveLib = resolveAllowedLibraryPath(library, args, out);
            if (effectiveLib == null) {
                return null;
            }
            try {
                lookup = slCls.getMethod("libraryLookup", new Class[]{String.class, arenaCls})
                        .invoke(null, new Object[]{effectiveLib, arena});
            } catch (InvocationTargetException ite) {
                if ("c".equalsIgnoreCase(effectiveLib) || "libc".equalsIgnoreCase(effectiveLib)) {
                    Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
                    lookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
                } else {
                    throw ite;
                }
            }
        }

        Method findM = slCls.getMethod("find", new Class[]{String.class});
        Object optSeg = findM.invoke(lookup, new Object[]{symbol});
        if (!Boolean.TRUE.equals(isPresentM.invoke(optSeg, new Object[0])) && library.length() == 0 && libId.length() == 0) {
            Object loaderLkp = slCls.getMethod("loaderLookup", new Class[0]).invoke(null, new Object[0]);
            optSeg = findM.invoke(loaderLkp, new Object[]{symbol});
        }
        if (!Boolean.TRUE.equals(isPresentM.invoke(optSeg, new Object[0]))) {
            setErr(out, "symbol_not_found", "symbol not found: " + symbol);
            return null;
        }
        return getM.invoke(optSeg, new Object[0]);
    }

    private static Object layoutForType(String t, Class vlCls) throws Exception {
        if ("i8".equals(t) || "u8".equals(t)) return vlCls.getField("JAVA_BYTE").get(null);
        if ("i16".equals(t) || "u16".equals(t)) return vlCls.getField("JAVA_SHORT").get(null);
        if ("i32".equals(t) || "u32".equals(t) || "bool".equals(t)) return vlCls.getField("JAVA_INT").get(null);
        if ("i64".equals(t) || "u64".equals(t)) return vlCls.getField("JAVA_LONG").get(null);
        if ("f32".equals(t)) return vlCls.getField("JAVA_FLOAT").get(null);
        if ("f64".equals(t)) return vlCls.getField("JAVA_DOUBLE").get(null);
        if ("ptr".equals(t) || "cstr".equals(t) || "bytes".equals(t)) return vlCls.getField("ADDRESS").get(null);
        return null;
    }

    private Object marshalArg(String t, Object v, Object arena, Class msCls, Map out) throws Exception {
        if ("ptr".equals(t)) {
            if (v == null) return msCls.getField("NULL").get(null);
            if (v instanceof String) {
                String s = ((String) v).trim();
                if (s.length() == 0 || "null".equalsIgnoreCase(s) || "0".equals(s) || "0x0".equalsIgnoreCase(s)) {
                    return msCls.getField("NULL").get(null);
                }
                if (s.startsWith("mem_")) {
                    Object[] rec;
                    synchronized (this) { rec = (Object[]) mems.get(s); }
                    if (rec == null) {
                        setErr(out, "handle_not_found", "memory handle not found: " + s);
                        return null;
                    }
                    return rec[1];
                }
                long addr = parseUnsignedOrSignedLong(s);
                return msCls.getMethod("ofAddress", new Class[]{Long.TYPE}).invoke(null, new Object[]{new Long(addr)});
            }
            if (v instanceof Map) {
                Map mv = (Map) v;
                if (mv.containsKey("b64")) {
                    byte[] raw = decodeBase64Strict(String.valueOf(mv.get("b64")), out);
                    if (raw == null) return null;
                    return allocateBytesInArena(arena, raw);
                }
                if (mv.containsKey("hex")) {
                    byte[] raw = decodeHexStrict(String.valueOf(mv.get("hex")), out);
                    if (raw == null) return null;
                    return allocateBytesInArena(arena, raw);
                }
                if (mv.containsKey("utf8")) {
                    return allocateStringInArena(arena, String.valueOf(mv.get("utf8")));
                }
                if (mv.containsKey("ptr")) {
                    long addr = parseUnsignedOrSignedLong(String.valueOf(mv.get("ptr")));
                    return msCls.getMethod("ofAddress", new Class[]{Long.TYPE}).invoke(null, new Object[]{new Long(addr)});
                }
            }
            if (v instanceof Number) {
                return msCls.getMethod("ofAddress", new Class[]{Long.TYPE}).invoke(null, new Object[]{new Long(((Number) v).longValue())});
            }
            return msCls.getField("NULL").get(null);
        }
        if ("cstr".equals(t)) {
            if (v == null) return msCls.getField("NULL").get(null);
            return allocateStringInArena(arena, String.valueOf(v));
        }
        if ("bytes".equals(t)) {
            if (v == null) return msCls.getField("NULL").get(null);
            byte[] raw = null;
            if (v instanceof byte[]) raw = (byte[]) v;
            else if (v instanceof Map) {
                Map mv = (Map) v;
                if (mv.containsKey("b64")) raw = decodeBase64Strict(String.valueOf(mv.get("b64")), out);
                else if (mv.containsKey("hex")) raw = decodeHexStrict(String.valueOf(mv.get("hex")), out);
            } else {
                raw = decodeBase64Strict(String.valueOf(v), out);
            }
            if (raw == null) return null;
            return allocateBytesInArena(arena, raw);
        }
        if ("i8".equals(t) || "u8".equals(t)) return new Byte((byte) toLongVal(v));
        if ("i16".equals(t) || "u16".equals(t)) return new Short((short) toLongVal(v));
        if ("i32".equals(t) || "u32".equals(t)) return new Integer((int) toLongVal(v));
        if ("bool".equals(t)) {
            if (v instanceof Boolean) return new Integer(((Boolean) v).booleanValue() ? 1 : 0);
            String s = v == null ? "0" : String.valueOf(v).trim();
            return new Integer(("1".equals(s) || "true".equalsIgnoreCase(s)) ? 1 : 0);
        }
        if ("i64".equals(t) || "u64".equals(t)) return new Long(toLongVal(v));
        if ("f32".equals(t)) return Float.valueOf(v == null ? 0f : Float.parseFloat(String.valueOf(v)));
        if ("f64".equals(t)) return Double.valueOf(v == null ? 0d : Double.parseDouble(String.valueOf(v)));
        setErr(out, "invalid_argument", "unsupported arg type: " + t);
        return null;
    }

    private int createAndWriteMemfd(String name, byte[] bytes, boolean cloexec) throws Exception {
        Class linkerCls = Class.forName("java.lang.foreign.Linker");
        Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
        Class fdCls = Class.forName("java.lang.foreign.FunctionDescriptor");
        Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
        Class mlCls = Class.forName("java.lang.foreign.MemoryLayout");
        Class msCls = Class.forName("java.lang.foreign.MemorySegment");
        Class optCls = Class.forName("java.lang.foreign.Linker$Option");
        Class mhCls = Class.forName("java.lang.invoke.MethodHandle");
        Class optOptCls = Class.forName("java.util.Optional");

        Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
        Object defLookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
        Method findM = slCls.getMethod("find", new Class[]{String.class});
        Method isPresentM = optOptCls.getMethod("isPresent", new Class[0]);
        Method getM = optOptCls.getMethod("get", new Class[0]);
        Object emptyOpts = Array.newInstance(optCls, 0);
        Method downcallM = linkerCls.getMethod("downcallHandle", new Class[]{msCls, fdCls, emptyOpts.getClass()});
        Method invokeM = mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class});

        Object ptrLayout = vlCls.getField("ADDRESS").get(null);
        Object i32Layout = vlCls.getField("JAVA_INT").get(null);
        Object i64Layout = vlCls.getField("JAVA_LONG").get(null);

        Object arena = newConfinedArena();
        try {
            Object nameSeg = allocateStringInArena(arena, name);
            int flags = cloexec ? 1 : 0; // MFD_CLOEXEC = 1
            int fd = -1;

            Object memfdOpt = findM.invoke(defLookup, new Object[]{"memfd_create"});
            if (Boolean.TRUE.equals(isPresentM.invoke(memfdOpt, new Object[0]))) {
                Object[] argL = (Object[]) Array.newInstance(mlCls, 2);
                argL[0] = ptrLayout;
                argL[1] = i32Layout;
                Object desc = fdCls.getMethod("of", new Class[]{mlCls, argL.getClass()})
                        .invoke(null, new Object[]{i32Layout, argL});
                Object mh = downcallM.invoke(linker, new Object[]{getM.invoke(memfdOpt, new Object[0]), desc, emptyOpts});
                fd = ((Number) invokeM.invoke(mh, new Object[]{new Object[]{nameSeg, new Integer(flags)}})).intValue();
            } else {
                Object sysOpt = findM.invoke(defLookup, new Object[]{"syscall"});
                if (!Boolean.TRUE.equals(isPresentM.invoke(sysOpt, new Object[0]))) return -1;
                long sysNr = memfdSyscallNumber(normalizeArch(System.getProperty("os.arch", "")));
                if (sysNr < 0L) return -1;
                Object[] argL = (Object[]) Array.newInstance(mlCls, 3);
                argL[0] = i64Layout;
                argL[1] = ptrLayout;
                argL[2] = i32Layout;
                Object desc = fdCls.getMethod("of", new Class[]{mlCls, argL.getClass()})
                        .invoke(null, new Object[]{i32Layout, argL});
                Object mh = downcallM.invoke(linker, new Object[]{getM.invoke(sysOpt, new Object[0]), desc, emptyOpts});
                fd = ((Number) invokeM.invoke(mh, new Object[]{new Object[]{new Long(sysNr), nameSeg, new Integer(flags)}})).intValue();
            }
            if (fd < 0) return -1;

            Object writeOpt = findM.invoke(defLookup, new Object[]{"write"});
            if (!Boolean.TRUE.equals(isPresentM.invoke(writeOpt, new Object[0]))) {
                closeNativeFd(fd);
                return -1;
            }
            Object[] wArgL = (Object[]) Array.newInstance(mlCls, 3);
            wArgL[0] = i32Layout;
            wArgL[1] = ptrLayout;
            wArgL[2] = i64Layout;
            Object wDesc = fdCls.getMethod("of", new Class[]{mlCls, wArgL.getClass()})
                    .invoke(null, new Object[]{i64Layout, wArgL});
            Object wMh = downcallM.invoke(linker, new Object[]{getM.invoke(writeOpt, new Object[0]), wDesc, emptyOpts});

            Object bufSeg = allocateBytesInArena(arena, bytes);
            Method sliceM = msCls.getMethod("asSlice", new Class[]{Long.TYPE, Long.TYPE});
            int off = 0;
            while (off < bytes.length) {
                int rem = bytes.length - off;
                Object chunkSeg = off == 0 ? bufSeg : sliceM.invoke(bufSeg, new Object[]{new Long((long) off), new Long((long) rem)});
                long n = ((Number) invokeM.invoke(wMh, new Object[]{new Object[]{new Integer(fd), chunkSeg, new Long((long) rem)}})).longValue();
                if (n <= 0L) {
                    closeNativeFd(fd);
                    return -1;
                }
                off += (int) n;
            }
            return fd;
        } finally {
            closeArenaQuietly(arena);
        }
    }

    private int closeNativeFd(int fd) {
        if (fd < 0) return -1;
        try {
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
            Class fdCls = Class.forName("java.lang.foreign.FunctionDescriptor");
            Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
            Class mlCls = Class.forName("java.lang.foreign.MemoryLayout");
            Class msCls = Class.forName("java.lang.foreign.MemorySegment");
            Class optCls = Class.forName("java.lang.foreign.Linker$Option");
            Class mhCls = Class.forName("java.lang.invoke.MethodHandle");
            Class optOptCls = Class.forName("java.util.Optional");

            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            Object defLookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
            Object closeOpt = slCls.getMethod("find", new Class[]{String.class}).invoke(defLookup, new Object[]{"close"});
            if (!Boolean.TRUE.equals(optOptCls.getMethod("isPresent", new Class[0]).invoke(closeOpt, new Object[0]))) return -1;
            Object emptyOpts = Array.newInstance(optCls, 0);
            Object i32Layout = vlCls.getField("JAVA_INT").get(null);
            Object[] argL = (Object[]) Array.newInstance(mlCls, 1);
            argL[0] = i32Layout;
            Object desc = fdCls.getMethod("of", new Class[]{mlCls, argL.getClass()}).invoke(null, new Object[]{i32Layout, argL});
            Object mh = linkerCls.getMethod("downcallHandle", new Class[]{msCls, fdCls, emptyOpts.getClass()})
                    .invoke(linker, new Object[]{optOptCls.getMethod("get", new Class[0]).invoke(closeOpt, new Object[0]), desc, emptyOpts});
            return ((Number) mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class})
                    .invoke(mh, new Object[]{new Object[]{new Integer(fd)}})).intValue();
        } catch (Throwable ignored) {
            return -1;
        }
    }

    private boolean probeMemfdAvailable() {
        try {
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
            Class optCls = Class.forName("java.util.Optional");
            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            Object defLookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
            Method findM = slCls.getMethod("find", new Class[]{String.class});
            Method isPres = optCls.getMethod("isPresent", new Class[0]);
            Object opt = findM.invoke(defLookup, new Object[]{"memfd_create"});
            if (Boolean.TRUE.equals(isPres.invoke(opt, new Object[0]))) return true;
            Object sysOpt = findM.invoke(defLookup, new Object[]{"syscall"});
            return Boolean.TRUE.equals(isPres.invoke(sysOpt, new Object[0]))
                    && memfdSyscallNumber(normalizeArch(System.getProperty("os.arch", ""))) >= 0L;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static long memfdSyscallNumber(String normArch) {
        if ("x86_64".equals(normArch)) return 319L;
        if ("aarch64".equals(normArch)) return 279L;
        if ("x86".equals(normArch)) return 356L;
        return -1L;
    }

    private static int readErrnoFromCapturedState(Object seg, Object structLayout, Class vlCls) throws Exception {
        Class peCls = Class.forName("java.lang.foreign.MemoryLayout$PathElement");
        Class mlCls = Class.forName("java.lang.foreign.MemoryLayout");
        Object pe = peCls.getMethod("groupElement", new Class[]{String.class}).invoke(null, new Object[]{"errno"});
        Object peArr = Array.newInstance(peCls, 1);
        Array.set(peArr, 0, pe);
        long off = ((Long) mlCls.getMethod("byteOffset", new Class[]{peArr.getClass()}).invoke(structLayout, new Object[]{peArr})).longValue();
        Object i32Layout = vlCls.getField("JAVA_INT").get(null);
        Class i32Cls = Class.forName("java.lang.foreign.ValueLayout$OfInt");
        Class msCls = Class.forName("java.lang.foreign.MemorySegment");
        return ((Integer) msCls.getMethod("get", new Class[]{i32Cls, Long.TYPE})
                .invoke(seg, new Object[]{i32Layout, new Long(off)})).intValue();
    }

    private static String encodeOutBuffersJson(List outBufSpecs, Class vlCls) throws Exception {
        StringBuffer sb = new StringBuffer();
        sb.append('{');
        for (int i = 0; i < outBufSpecs.size(); i++) {
            Object[] rec = (Object[]) outBufSpecs.get(i);
            int idx = ((Integer) rec[0]).intValue();
            Object seg = rec[1];
            int len = ((Integer) rec[2]).intValue();
            byte[] raw = readSegmentBytes(seg, 0L, len);
            if (i > 0) sb.append(',');
            sb.append('"').append(idx).append("\":{\"b64\":\"");
            sb.append(encodeBase64(raw));
            sb.append("\",\"utf8\":");
            sb.append(jsonQuote(extractCString(raw)));
            sb.append('}');
        }
        sb.append('}');
        return sb.toString();
    }

    private static String extractCString(byte[] raw) {
        int end = raw.length;
        for (int i = 0; i < raw.length; i++) {
            if (raw[i] == 0) {
                end = i;
                break;
            }
        }
        try { return new String(raw, 0, end, "UTF-8"); } catch (Throwable t) { return new String(raw, 0, end); }
    }

    private static Object newConfinedArena() throws Exception {
        Class arenaCls = Class.forName("java.lang.foreign.Arena");
        return arenaCls.getMethod("ofConfined", new Class[0]).invoke(null, new Object[0]);
    }

    private static Object newSharedArena() throws Exception {
        Class arenaCls = Class.forName("java.lang.foreign.Arena");
        return arenaCls.getMethod("ofShared", new Class[0]).invoke(null, new Object[0]);
    }

    private static void closeArenaQuietly(Object arena) {
        if (arena == null) return;
        try {
            Class arenaCls = Class.forName("java.lang.foreign.Arena");
            arenaCls.getMethod("close", new Class[0]).invoke(arena, new Object[0]);
        } catch (Throwable ignored) {}
    }

    private static Object arenaAllocate(Object arena, long size, long align) throws Exception {
        Class arenaCls = Class.forName("java.lang.foreign.Arena");
        return arenaCls.getMethod("allocate", new Class[]{Long.TYPE, Long.TYPE})
                .invoke(arena, new Object[]{new Long(size), new Long(align)});
    }

    private static Object allocateStringInArena(Object arena, String value) throws Exception {
        Class allocCls = Class.forName("java.lang.foreign.SegmentAllocator");
        return allocCls.getMethod("allocateFrom", new Class[]{String.class})
                .invoke(arena, new Object[]{value});
    }

    private static Object allocateBytesInArena(Object arena, byte[] bytes) throws Exception {
        Class allocCls = Class.forName("java.lang.foreign.SegmentAllocator");
        Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
        Class ofByteCls = Class.forName("java.lang.foreign.ValueLayout$OfByte");
        Object byteLayout = vlCls.getField("JAVA_BYTE").get(null);
        return allocCls.getMethod("allocateFrom", new Class[]{ofByteCls, byte[].class})
                .invoke(arena, new Object[]{byteLayout, bytes});
    }

    private static void copyBytesToSegment(byte[] bytes, Object dstSeg, long offset) throws Exception {
        Class msCls = Class.forName("java.lang.foreign.MemorySegment");
        Object srcSeg = msCls.getMethod("ofArray", new Class[]{byte[].class}).invoke(null, new Object[]{bytes});
        msCls.getMethod("copy", new Class[]{msCls, Long.TYPE, msCls, Long.TYPE, Long.TYPE})
                .invoke(null, new Object[]{srcSeg, new Long(0L), dstSeg, new Long(offset), new Long((long) bytes.length)});
    }

    private static byte[] readSegmentBytes(Object seg, long offset, int len) throws Exception {
        if (len <= 0) return new byte[0];
        Class msCls = Class.forName("java.lang.foreign.MemorySegment");
        Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
        Class ofByteCls = Class.forName("java.lang.foreign.ValueLayout$OfByte");
        Object byteLayout = vlCls.getField("JAVA_BYTE").get(null);
        Object slice = msCls.getMethod("asSlice", new Class[]{Long.TYPE, Long.TYPE})
                .invoke(seg, new Object[]{new Long(offset), new Long((long) len)});
        return (byte[]) msCls.getMethod("toArray", new Class[]{ofByteCls}).invoke(slice, new Object[]{byteLayout});
    }

    private static long segmentAddress(Object seg) throws Exception {
        Class msCls = Class.forName("java.lang.foreign.MemorySegment");
        return ((Long) msCls.getMethod("address", new Class[0]).invoke(seg, new Object[0])).longValue();
    }

    private static boolean isFfmSupported() {
        if (parseJavaSpecMajor() < 22) return false;
        try {
            Class.forName("java.lang.foreign.Linker", false, null);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean isNativeAccessPermitted() {
        try {
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    private static boolean isNativeAccessException(Throwable t) {
        if (t == null) return false;
        String name = t.getClass().getName();
        if ("java.lang.IllegalCallerException".equals(name)) return true;
        String msg = t.getMessage();
        return msg != null && (msg.indexOf("enable-native-access") >= 0 || msg.indexOf("Illegal native access") >= 0);
    }

    private static int parseJavaSpecMajor() {
        String ver = System.getProperty("java.specification.version", "");
        if (ver.startsWith("1.")) ver = ver.substring(2);
        int dot = ver.indexOf('.');
        if (dot > 0) ver = ver.substring(0, dot);
        return parseInt(ver, 8);
    }

    private synchronized String nextHandleId(String prefix) {
        handleSeq++;
        return prefix + Long.toHexString(System.currentTimeMillis()) + "_" + handleSeq;
    }

    // ==================== Parsing & JSON Utilities ====================

    private static List parseArgTypesCsv(String csv) {
        List out = new ArrayList();
        if (csv == null || csv.length() == 0) return out;
        String[] parts = csv.split(",");
        for (int i = 0; i < parts.length; i++) {
            String p = parts[i].trim();
            if (p.length() > 0) out.add(normalizeTypeName(p));
        }
        return out;
    }

    private static String normalizeTypeName(String raw) {
        String s = raw == null ? "" : raw.trim().toLowerCase(Locale.ENGLISH);
        if ("int".equals(s) || "int32".equals(s)) return "i32";
        if ("uint32".equals(s)) return "u32";
        if ("long".equals(s) || "int64".equals(s)) return "i64";
        if ("uint64".equals(s)) return "u64";
        if ("short".equals(s) || "int16".equals(s)) return "i16";
        if ("uint16".equals(s)) return "u16";
        if ("byte".equals(s) || "int8".equals(s)) return "i8";
        if ("uint8".equals(s)) return "u8";
        if ("float".equals(s)) return "f32";
        if ("double".equals(s)) return "f64";
        if ("pointer".equals(s)) return "ptr";
        if ("string".equals(s)) return "cstr";
        if ("boolean".equals(s)) return "bool";
        return s;
    }

    private static Object parseJsonValue(String s, int[] pos) {
        skipWs(s, pos);
        if (pos[0] >= s.length()) return null;
        char c = s.charAt(pos[0]);
        if (c == '{') return parseJsonObject(s, pos);
        if (c == '[') return parseJsonArray(s, pos);
        if (c == '"') return parseJsonString(s, pos);
        if (c == 't' && s.startsWith("true", pos[0])) { pos[0] += 4; return Boolean.TRUE; }
        if (c == 'f' && s.startsWith("false", pos[0])) { pos[0] += 5; return Boolean.FALSE; }
        if (c == 'n' && s.startsWith("null", pos[0])) { pos[0] += 4; return null; }
        int start = pos[0];
        while (pos[0] < s.length()) {
            char ch = s.charAt(pos[0]);
            if ((ch >= '0' && ch <= '9') || ch == '-' || ch == '+' || ch == '.' || ch == 'e' || ch == 'E') {
                pos[0]++;
            } else {
                break;
            }
        }
        String numStr = s.substring(start, pos[0]);
        if (numStr.length() == 0) throw new IllegalArgumentException("unexpected JSON token at " + pos[0]);
        if (numStr.indexOf('.') >= 0 || numStr.indexOf('e') >= 0 || numStr.indexOf('E') >= 0) {
            return Double.valueOf(numStr);
        }
        try { return Long.valueOf(numStr); }
        catch (NumberFormatException nfe) { return numStr; }
    }

    private static List parseJsonArray(String s, int[] pos) {
        pos[0]++; // '['
        List list = new ArrayList();
        skipWs(s, pos);
        if (pos[0] < s.length() && s.charAt(pos[0]) == ']') { pos[0]++; return list; }
        while (pos[0] < s.length()) {
            list.add(parseJsonValue(s, pos));
            skipWs(s, pos);
            if (pos[0] >= s.length()) break;
            char c = s.charAt(pos[0]);
            if (c == ',') { pos[0]++; continue; }
            if (c == ']') { pos[0]++; return list; }
            throw new IllegalArgumentException("expected ',' or ']' at " + pos[0]);
        }
        throw new IllegalArgumentException("unterminated JSON array");
    }

    private static Map parseJsonObject(String s, int[] pos) {
        pos[0]++; // '{'
        Map map = new LinkedHashMap();
        skipWs(s, pos);
        if (pos[0] < s.length() && s.charAt(pos[0]) == '}') { pos[0]++; return map; }
        while (pos[0] < s.length()) {
            skipWs(s, pos);
            String k = parseJsonString(s, pos);
            skipWs(s, pos);
            if (pos[0] >= s.length() || s.charAt(pos[0]) != ':') {
                throw new IllegalArgumentException("expected ':' at " + pos[0]);
            }
            pos[0]++;
            Object v = parseJsonValue(s, pos);
            map.put(k, v);
            skipWs(s, pos);
            if (pos[0] >= s.length()) break;
            char c = s.charAt(pos[0]);
            if (c == ',') { pos[0]++; continue; }
            if (c == '}') { pos[0]++; return map; }
            throw new IllegalArgumentException("expected ',' or '}' at " + pos[0]);
        }
        throw new IllegalArgumentException("unterminated JSON object");
    }

    private static String parseJsonString(String s, int[] pos) {
        if (pos[0] >= s.length() || s.charAt(pos[0]) != '"') {
            throw new IllegalArgumentException("expected '\"' at " + pos[0]);
        }
        pos[0]++;
        StringBuffer sb = new StringBuffer();
        while (pos[0] < s.length()) {
            char c = s.charAt(pos[0]++);
            if (c == '"') return sb.toString();
            if (c == '\\' && pos[0] < s.length()) {
                char esc = s.charAt(pos[0]++);
                if (esc == '"' || esc == '\\' || esc == '/') sb.append(esc);
                else if (esc == 'b') sb.append('\b');
                else if (esc == 'f') sb.append('\f');
                else if (esc == 'n') sb.append('\n');
                else if (esc == 'r') sb.append('\r');
                else if (esc == 't') sb.append('\t');
                else if (esc == 'u' && pos[0] + 4 <= s.length()) {
                    sb.append((char) Integer.parseInt(s.substring(pos[0], pos[0] + 4), 16));
                    pos[0] += 4;
                }
            } else {
                sb.append(c);
            }
        }
        throw new IllegalArgumentException("unterminated JSON string");
    }

    private static void skipWs(String s, int[] pos) {
        while (pos[0] < s.length()) {
            char c = s.charAt(pos[0]);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') pos[0]++;
            else break;
        }
    }

    private static String jsonQuote(String s) {
        if (s == null) return "null";
        StringBuffer sb = new StringBuffer(s.length() + 4);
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

    private static byte[] resolveBytesArg(Map args, String[] keys) {
        for (int i = 0; i < keys.length; i++) {
            Object v = args.get(keys[i]);
            if (v == null) continue;
            if (v instanceof byte[]) return (byte[]) v;
            if (keys[i].endsWith("_b64")) {
                return decodeBase64Strict(String.valueOf(v), new LinkedHashMap());
            }
        }
        return null;
    }

    private static long toLongVal(Object v) {
        if (v == null) return 0L;
        if (v instanceof Number) return ((Number) v).longValue();
        if (v instanceof Boolean) return ((Boolean) v).booleanValue() ? 1L : 0L;
        return parseUnsignedOrSignedLong(String.valueOf(v));
    }

    private static long parseUnsignedOrSignedLong(String raw) {
        if (raw == null) return 0L;
        String s = raw.trim();
        if (s.length() == 0) return 0L;
        if (s.startsWith("0x") || s.startsWith("0X")) {
            return Long.parseLong(s.substring(2), 16);
        }
        return Long.parseLong(s);
    }

    private static String toUnsignedLongString(long v) {
        if (v >= 0L) return String.valueOf(v);
        long q = (v >>> 1) / 5L;
        long r = v - q * 10L;
        return String.valueOf(q) + String.valueOf(r);
    }

    private static int hexNibble(char c) {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    private static byte[] decodeHexStrict(String raw, Map out) {
        String s = raw == null ? "" : raw.trim();
        if (s.startsWith("0x") || s.startsWith("0X")) s = s.substring(2);
        StringBuffer compact = new StringBuffer(s.length());
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') continue;
            if (hexNibble(c) < 0) {
                setErr(out, "invalid_argument", "invalid hex character");
                return null;
            }
            compact.append(c);
        }
        if (compact.length() == 0 || (compact.length() & 1) != 0) {
            setErr(out, "invalid_argument", "hex payload must have even length");
            return null;
        }
        byte[] res = new byte[compact.length() / 2];
        for (int i = 0; i < res.length; i++) {
            res[i] = (byte) ((hexNibble(compact.charAt(i * 2)) << 4) | hexNibble(compact.charAt(i * 2 + 1)));
        }
        return res;
    }

    private static int base64Val(char c) {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62;
        if (c == '/') return 63;
        return -1;
    }

    private static byte[] decodeBase64Strict(String raw, Map out) {
        String text = raw == null ? "" : raw.trim();
        int n = text.length();
        int sig = 0, pad = 0;
        boolean padSeen = false;
        for (int i = 0; i < n; i++) {
            char c = text.charAt(i);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') continue;
            if (c == '=') {
                padSeen = true;
                pad++;
                if (pad > 2) { setErr(out, "invalid_argument", "invalid base64 padding"); return null; }
                continue;
            }
            if (padSeen || base64Val(c) < 0) { setErr(out, "invalid_argument", "invalid base64 char"); return null; }
            sig++;
        }
        if (sig == 0 || ((sig + pad) % 4) != 0 || (sig % 4) == 1) {
            setErr(out, "invalid_argument", "invalid base64 payload");
            return null;
        }
        int outLen = (sig / 4) * 3 + (sig % 4 == 2 ? 1 : (sig % 4 == 3 ? 2 : 0));
        byte[] decoded = new byte[outLen];
        int[] quad = new int[4];
        int q = 0, op = 0;
        for (int i = 0; i < n; i++) {
            char c = text.charAt(i);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') continue;
            if (c == '=') break;
            quad[q++] = base64Val(c);
            if (q == 4) {
                decoded[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
                decoded[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
                decoded[op++] = (byte) ((quad[2] << 6) | quad[3]);
                q = 0;
            }
        }
        if (q == 2) decoded[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
        else if (q == 3) {
            decoded[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
            decoded[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
        }
        return decoded;
    }

    private static String encodeBase64(byte[] data) {
        char[] alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
        StringBuffer sb = new StringBuffer(((data.length + 2) / 3) * 4);
        int i = 0;
        while (i < data.length) {
            int b0 = data[i++] & 0xFF;
            int b1 = i < data.length ? (data[i++] & 0xFF) : -1;
            int b2 = i < data.length ? (data[i++] & 0xFF) : -1;
            sb.append(alpha[b0 >>> 2]);
            sb.append(alpha[((b0 & 3) << 4) | (b1 >= 0 ? (b1 >>> 4) : 0)]);
            sb.append(b1 >= 0 ? alpha[((b1 & 15) << 2) | (b2 >= 0 ? (b2 >>> 6) : 0)] : '=');
            sb.append(b2 >= 0 ? alpha[b2 & 63] : '=');
        }
        return sb.toString();
    }

    private static String detectPid() {
        try {
            Class ph = Class.forName("java.lang.ProcessHandle");
            Object cur = ph.getMethod("current", new Class[0]).invoke(null, new Object[0]);
            Object pid = ph.getMethod("pid", new Class[0]).invoke(cur, new Object[0]);
            if (pid != null) return String.valueOf(pid);
        } catch (Throwable ignored) {}
        try {
            String name = ManagementFactory.getRuntimeMXBean().getName();
            int at = name != null ? name.indexOf('@') : -1;
            if (at > 0) return name.substring(0, at);
        } catch (Throwable ignored) {}
        return "";
    }

    private static String normalizeOs(String raw) {
        String s = raw == null ? "" : raw.trim().toLowerCase(Locale.ENGLISH);
        if (s.indexOf("mac") >= 0 || s.indexOf("darwin") >= 0 || s.indexOf("os x") >= 0) return "darwin";
        if (s.indexOf("win") >= 0) return "windows";
        if (s.indexOf("linux") >= 0) return "linux";
        return s;
    }

    private static String normalizeArch(String raw) {
        String s = raw == null ? "" : raw.trim().toLowerCase(Locale.ENGLISH);
        if ("amd64".equals(s) || "x86_64".equals(s) || "x64".equals(s)) return "x86_64";
        if ("aarch64".equals(s) || "arm64".equals(s)) return "aarch64";
        if ("x86".equals(s) || "i386".equals(s) || "i486".equals(s) || "i586".equals(s) || "i686".equals(s)) return "x86";
        return s;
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

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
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

    private static boolean isTrue(String s) {
        return "1".equals(s) || "true".equalsIgnoreCase(s);
    }

    private static int parseInt(String s, int def) {
        try { return Integer.parseInt(s.trim()); } catch (Throwable t) { return def; }
    }

    private static long parseLong(String s, long def) {
        try { return Long.parseLong(s.trim()); } catch (Throwable t) { return def; }
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }

    // ==================== Path & Allowed-Roots Guards ====================

    private static String resolveAllowedLibraryPath(String libSpec, Map args, Map out) {
        if ("process".equalsIgnoreCase(libSpec) || "__process__".equalsIgnoreCase(libSpec) || "default".equalsIgnoreCase(libSpec)) {
            return libSpec;
        }
        String allowedRootsRaw = extractAllowedRoots(args);
        boolean restricted = hasAllowedRoots(allowedRootsRaw);
        boolean hasPathChars = libSpec.indexOf('/') >= 0
                || libSpec.indexOf('\\') >= 0
                || libSpec.indexOf(':') >= 0
                || libSpec.indexOf("..") >= 0;
        String lowerLib = libSpec.toLowerCase(Locale.ENGLISH);
        boolean hasExplicitExt = lowerLib.endsWith(".dll")
                || lowerLib.endsWith(".so")
                || lowerLib.endsWith(".dylib")
                || lowerLib.indexOf(".so.") > 0;
        if (restricted && (hasPathChars || hasExplicitExt)) {
            String canonLib = canonicalizeWithinAllowedRoots(libSpec, allowedRootsRaw);
            if (canonLib == null) {
                setErr(out, "path_not_allowed", "library path outside allowed_roots: " + libSpec);
                return null;
            }
            return canonLib;
        }
        if (hasPathChars) {
            String canonLib = canonicalizePath(libSpec);
            if (canonLib != null) {
                return canonLib;
            }
        }
        return libSpec;
    }

    private static String extractAllowedRoots(Map args) {
        if (args == null) return "";
        Object v = args.get("allowed_roots");
        if (v == null) v = args.get("_allowed_roots");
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
}
