import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.DataOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.lang.instrument.ClassDefinition;
import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.lang.management.ManagementFactory;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.security.CodeSource;
import java.security.MessageDigest;
import java.security.ProtectionDomain;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Enumeration;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.jar.Attributes;
import java.util.jar.Manifest;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

/**
 * JVM instrumentation, dual-channel bootstrap, JPMS module opening,
 * ClassFileTransformer auditing/removal, and live HotSwap layer
 * (java.code_exec.instrument v1.0.0) for Java 5+.
 *
 * Single top-level class, Java 1.5 compatible (major 49.0), zero inner/anonymous/synthetic classes.
 */
public final class JavaCodeExecInstrumentPlugin implements InvocationHandler {

    private static final String HEX = "0123456789abcdef";
    private static final int JVMTI_VERSION_1_2 = 0x30010200;
    private static final int JNI_VERSION_1_4 = 0x00010004;
    private static final int JVMTI_ENABLE = 1;
    private static final int JVMTI_DISABLE = 0;
    private static final int JVMTI_EVENT_CLASS_FILE_LOAD_HOOK = 54;
    private static final int MAX_CLASS_BYTES = 2 * 1024 * 1024;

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

    // Dispatcher state
    private volatile Object hostRef;
    private final Object jvmtiLock = new Object();
    private long cachedJavaVmPtr;
    private long cachedJvmtiEnvPtr;
    private int cachedPtrSize;
    private String cachedJnaLeaseId;
    private Object cachedJnaLoader;
    private Class clsFunction;
    private Class clsPointer;
    private Class clsMemory;
    private Class clsCallbackProxy;
    private Class clsCallbackReference;
    private Class clsNativeLibrary;
    private Class clsLibrary;

    // CallbackProxy InvocationHandler state
    private final boolean callbackMode;
    private final String captureTargetInternalName;
    private final byte[][] captureOutHolder;
    private final Class[] cbParamTypes;
    private final Class cbPtrClass;
    private final String[] cbDiagHolder;

    public JavaCodeExecInstrumentPlugin() {
        this.callbackMode = false;
        this.captureTargetInternalName = null;
        this.captureOutHolder = null;
        this.cbParamTypes = null;
        this.cbPtrClass = null;
        this.cbDiagHolder = null;
    }

    JavaCodeExecInstrumentPlugin(String targetInternalName, byte[][] outHolder, Class[] paramTypes, Class ptrClass, String[] diagHolder) {
        this.callbackMode = true;
        this.captureTargetInternalName = targetInternalName;
        this.captureOutHolder = outHolder;
        this.cbParamTypes = paramTypes;
        this.cbPtrClass = ptrClass;
        this.cbDiagHolder = diagHolder;
    }

    public Object invoke(Object proxy, Method method, Object[] args) throws Throwable {
        if (!callbackMode) return null;
        String mName = method.getName();
        if ("getParameterTypes".equals(mName)) {
            return cbParamTypes;
        }
        if ("getReturnType".equals(mName)) {
            return Void.TYPE;
        }
        if ("callback".equals(mName)) {
            if (args != null && args.length > 0 && args[0] instanceof Object[]) {
                Object[] cbArgs = (Object[]) args[0];
                handleClassFileLoadHook(cbArgs);
            } else if (cbDiagHolder != null) {
                cbDiagHolder[0] = "callback_bad_args:" + (args == null ? -1 : args.length);
            }
            return null;
        }
        if ("hashCode".equals(mName)) {
            return new Integer(System.identityHashCode(proxy));
        }
        if ("equals".equals(mName)) {
            return Boolean.valueOf(args != null && args.length > 0 && proxy == args[0]);
        }
        if ("toString".equals(mName)) {
            return "ClassFileLoadHookCallback";
        }
        return null;
    }

    private void handleClassFileLoadHook(Object[] cbArgs) {
        if (cbArgs == null || cbArgs.length < 8 || captureOutHolder == null) {
            if (cbDiagHolder != null) cbDiagHolder[0] = "cbArgs_short:" + (cbArgs == null ? -1 : cbArgs.length);
            return;
        }
        try {
            Object namePtr = cbArgs[4];
            String internalName = null;
            if (namePtr != null) {
                Method getStr = cbPtrClass.getMethod("getString", new Class[]{Long.TYPE});
                internalName = String.valueOf(getStr.invoke(namePtr, new Object[]{new Long(0L)}));
                if (captureTargetInternalName != null && !captureTargetInternalName.equals(internalName)) {
                    if (cbDiagHolder != null) cbDiagHolder[0] = "name_mismatch:" + internalName + "!=" + captureTargetInternalName;
                    return;
                }
            }
            int dataLen = cbArgs[6] instanceof Number ? ((Number) cbArgs[6]).intValue() : 0;
            Object dataPtr = cbArgs[7];
            if (dataLen <= 0 || dataLen > MAX_CLASS_BYTES || dataPtr == null) {
                if (cbDiagHolder != null) cbDiagHolder[0] = "bad_len_or_ptr:" + dataLen;
                return;
            }
            Method getBytes = cbPtrClass.getMethod("getByteArray", new Class[]{Long.TYPE, Integer.TYPE});
            byte[] bytes = (byte[]) getBytes.invoke(dataPtr, new Object[]{new Long(0L), new Integer(dataLen)});
            if (bytes != null && bytes.length > 0) {
                captureOutHolder[0] = bytes;
            } else if (cbDiagHolder != null) {
                cbDiagHolder[0] = "empty_bytes";
            }
        } catch (Throwable t) {
            if (cbDiagHolder != null) cbDiagHolder[0] = "cb_ex:" + t.toString();
        }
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
        if ("close".equals(cmd)) {
            cleanupJvmtiState();
            return true;
        }
        if ("capture_class_bytecode".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Class && ctx[2] instanceof Object[]) {
            return captureClassBytecodeViaJvmti((Class) ctx[1], (Object[]) ctx[2]);
        }
        if ("exec".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        Object host = this.hostRef;
        if (host == null) {
            setErr(out, "host_not_bound", "instrument layer requires java.code_exec.host binding");
            return;
        }
        try {
            String action = argString(args, "action", "status").trim().toLowerCase();
            if ("status".equals(action)) {
                handleStatus(host, out);
                return;
            }
            if ("bootstrap".equals(action)) {
                handleBootstrap(host, args, out);
                return;
            }
            if ("jpms_open".equals(action)) {
                handleJpmsOpen(host, args, out);
                return;
            }
            if ("transformers_list".equals(action)) {
                handleTransformersList(host, args, out);
                return;
            }
            if ("transformers_remove".equals(action)) {
                handleTransformersRemove(host, args, out);
                return;
            }
            if ("hotswap".equals(action) || "redefine".equals(action)) {
                handleHotSwap(host, args, out);
                return;
            }
            setErr(out, "invalid_action", "unsupported instrument action: " + action);
        } catch (InvocationTargetException ite) {
            Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
            setErr(out, "instrument_error", cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
        } catch (Throwable t) {
            setErr(out, "instrument_error", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
        } finally {
            if (!out.containsKey("duration_ms")) {
                out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            }
        }
    }

    // ==================== Runtime Control Discovery & Status ====================

    private Map getRuntimeControl(Object host) {
        Object[] holder = new Object[1];
        try {
            if (host.equals(new Object[]{"get_runtime_control", holder}) && holder[0] instanceof Map) {
                return (Map) holder[0];
            }
        } catch (Throwable ignored) {}
        return new LinkedHashMap();
    }

    private void setRuntimeControl(Object host, String kind, Object instObj, long jvmtiPtr, String channel, Map caps) {
        Map meta = new LinkedHashMap();
        meta.put("channel", channel != null ? channel : "");
        if (caps != null) {
            meta.put("capabilities", caps);
        }
        try {
            host.equals(new Object[]{"set_runtime_control", kind, instObj, new Long(jvmtiPtr), meta});
        } catch (Throwable ignored) {}
    }

    private Map syncExistingInstrumentation(Object host) {
        Map ctrl = getRuntimeControl(host);
        String kind = stringVal(ctrl.get("kind"));
        if ("instrumentation".equals(kind) && ctrl.get("instrumentation") instanceof Instrumentation) {
            return ctrl;
        }
        Instrumentation existing = findExistingInstrumentation();
        if (existing != null) {
            Map caps = buildInstrumentationCapabilities(existing);
            setRuntimeControl(host, "instrumentation", existing, 0L, "existing", caps);
            return getRuntimeControl(host);
        }
        return ctrl;
    }

    private static Instrumentation findExistingInstrumentation() {
        try {
            Class bb = Class.forName("net.bytebuddy.agent.Installer", false, ClassLoader.getSystemClassLoader());
            Object v = bb.getMethod("getInstrumentation", new Class[0]).invoke(null, new Object[0]);
            if (v instanceof Instrumentation) return (Instrumentation) v;
        } catch (Throwable ignored) {}
        try {
            List loaders = collectLoaders();
            for (int l = 0; l < loaders.size(); l++) {
                ClassLoader cl = (ClassLoader) loaders.get(l);
                Enumeration urls = null;
                try { urls = cl.getResources("META-INF/MANIFEST.MF"); } catch (Throwable ignored) {}
                while (urls != null && urls.hasMoreElements()) {
                    URL u = (URL) urls.nextElement();
                    InputStream in = null;
                    try {
                        in = u.openStream();
                        Manifest mf = new Manifest(in);
                        Attributes attrs = mf.getMainAttributes();
                        if (attrs == null) continue;
                        String entry = attrs.getValue("Agent-Class");
                        if (entry == null || entry.trim().length() == 0) entry = attrs.getValue("Premain-Class");
                        if (entry == null || entry.trim().length() == 0) continue;
                        Class cls = Class.forName(entry.trim(), false, cl);
                        Instrumentation inst = findStaticInstrumentationField(cls);
                        if (inst != null) return inst;
                    } catch (Throwable ignored) {
                    } finally {
                        if (in != null) { try { in.close(); } catch (Throwable ignored) {} }
                    }
                }
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static Instrumentation findStaticInstrumentationField(Class cls) {
        if (cls == null) return null;
        Field[] fs = cls.getDeclaredFields();
        for (int i = 0; i < fs.length; i++) {
            if ((fs[i].getModifiers() & 8) != 0 && Instrumentation.class.isAssignableFrom(fs[i].getType())) {
                try {
                    fs[i].setAccessible(true);
                    Object v = fs[i].get(null);
                    if (v instanceof Instrumentation) return (Instrumentation) v;
                } catch (Throwable ignored) {}
            }
        }
        return null;
    }

    private static Map buildInstrumentationCapabilities(Instrumentation inst) {
        Map caps = new LinkedHashMap();
        boolean canRetrans = false;
        boolean canRedef = false;
        boolean canRedefMod = false;
        try {
            canRetrans = Boolean.TRUE.equals(Instrumentation.class.getMethod("isRetransformClassesSupported", new Class[0]).invoke(inst, new Object[0]));
        } catch (Throwable ignored) {}
        try {
            canRedef = Boolean.TRUE.equals(Instrumentation.class.getMethod("isRedefineClassesSupported", new Class[0]).invoke(inst, new Object[0]));
        } catch (Throwable ignored) {}
        try {
            Class modCls = Class.forName("java.lang.Module", false, null);
            Instrumentation.class.getMethod("redefineModule", new Class[]{modCls, Set.class, Map.class, Map.class, Set.class, Map.class});
            canRedefMod = true;
        } catch (Throwable ignored) {}
        caps.put("can_retransform_classes", canRetrans ? "1" : "0");
        caps.put("can_redefine_classes", canRedef ? "1" : "0");
        caps.put("can_redefine_module", canRedefMod ? "1" : "0");
        caps.put("can_remove_transformer", "1");
        caps.put("can_capture_memory_bytecode", canRetrans ? "1" : "0");
        caps.put("can_hotswap", canRedef ? "1" : "0");
        return caps;
    }

    private void handleStatus(Object host, Map out) {
        Map ctrl = syncExistingInstrumentation(host);
        String kind = stringVal(ctrl.get("kind"));
        if (kind.length() == 0) kind = "none";
        String channel = stringVal(ctrl.get("channel"));
        Object instObj = ctrl.get("instrumentation");
        long jvmtiPtr = ctrl.get("jvmti_env_ptr") instanceof Number ? ((Number) ctrl.get("jvmti_env_ptr")).longValue() : 0L;
        Map caps = ctrl.get("capabilities") instanceof Map ? (Map) ctrl.get("capabilities") : new LinkedHashMap();

        String toolsJarPath = findToolsJarPath();
        boolean attachApiAvailable = isVirtualMachineLoadable() || toolsJarPath.length() > 0;
        boolean jnaAvailable = isJnaAvailable(host);
        int jvmFeat = detectJvmFeatureVersion();
        String osName = System.getProperty("os.name", "");
        String osArch = System.getProperty("os.arch", "");
        boolean jpmsActive = isJpmsActive();

        out.put("ok", "1");
        out.put("control_kind", kind);
        out.put("channel", channel);
        out.put("has_instrumentation", (instObj instanceof Instrumentation) ? "1" : "0");
        out.put("jvmti_env_ptr", jvmtiPtr != 0L ? ("0x" + Long.toHexString(jvmtiPtr)) : "0");
        out.put("pid", detectPid());
        out.put("os_name", osName);
        out.put("os_arch", osArch);
        out.put("bits", detectBits(osArch));
        out.put("jvm_feature_version", String.valueOf(jvmFeat));
        out.put("jpms_active", jpmsActive ? "1" : "0");
        out.put("attach_api_available", attachApiAvailable ? "1" : "0");
        out.put("tools_jar_path", toolsJarPath);
        out.put("jna_available", jnaAvailable ? "1" : "0");
        out.put("capabilities", caps);
        out.put("can_retransform_classes", stringValOr(caps.get("can_retransform_classes"), "0"));
        out.put("can_redefine_classes", stringValOr(caps.get("can_redefine_classes"), "0"));
        out.put("can_redefine_module", stringValOr(caps.get("can_redefine_module"), "0"));
        out.put("can_remove_transformer", stringValOr(caps.get("can_remove_transformer"), "0"));
        out.put("can_capture_memory_bytecode", stringValOr(caps.get("can_capture_memory_bytecode"), "0"));
        out.put("can_hotswap", stringValOr(caps.get("can_hotswap"), "0"));
    }

    // ==================== Dual-Channel Bootstrap ====================

    private void handleBootstrap(Object host, Map args, Map out) throws Exception {
        String channel = argString(args, "channel", "auto").trim().toLowerCase();
        if (channel.length() == 0) channel = "auto";
        if (!"auto".equals(channel) && !"attach".equals(channel) && !"jvmti_jna".equals(channel)) {
            setErr(out, "invalid_argument", "unsupported bootstrap channel: " + channel);
            return;
        }
        String allowedRootsRaw = extractAllowedRoots(args);
        String explicitStaging = argString(args, "staging_path", "").trim();
        if (explicitStaging.length() == 0) explicitStaging = argString(args, "staging_dir", "").trim();
        if (hasAllowedRoots(allowedRootsRaw) && explicitStaging.length() > 0) {
            if (canonicalizeWithinAllowedRoots(explicitStaging, allowedRootsRaw) == null) {
                setErr(out, "path_not_allowed", "staging_path outside allowed_roots: " + explicitStaging);
                return;
            }
        }

        Map ctrl = syncExistingInstrumentation(host);
        if ("instrumentation".equals(ctrl.get("kind")) && ctrl.get("instrumentation") instanceof Instrumentation) {
            handleStatus(host, out);
            out.put("already_bootstrapped", "1");
            out.put("requested_channel", channel);
            if (!"auto".equals(channel) && !channel.equals(String.valueOf(out.get("channel")))) {
                out.put("reuse_reason", "existing_instrumentation_active");
            }
            return;
        }
        if ("jvmti_jna".equals(channel) && "jvmti_jna".equals(ctrl.get("kind"))
                && ctrl.get("jvmti_env_ptr") instanceof Number && ((Number) ctrl.get("jvmti_env_ptr")).longValue() != 0L) {
            handleStatus(host, out);
            out.put("already_bootstrapped", "1");
            out.put("requested_channel", channel);
            if (!channel.equals(String.valueOf(out.get("channel")))) {
                out.put("reuse_reason", "existing_jvmti_active");
            }
            return;
        }
        if ("auto".equals(channel) && "jvmti_jna".equals(ctrl.get("kind"))
                && ctrl.get("jvmti_env_ptr") instanceof Number && ((Number) ctrl.get("jvmti_env_ptr")).longValue() != 0L) {
            handleStatus(host, out);
            out.put("already_bootstrapped", "1");
            out.put("requested_channel", channel);
            out.put("reuse_reason", "existing_jvmti_active");
            return;
        }

        String attachErrorCode = "";
        String attachErrorMsg = "";
        if ("attach".equals(channel) || "auto".equals(channel)) {
            File stagingDir = resolveBootstrapStagingDir(explicitStaging, allowedRootsRaw);
            if (stagingDir == null) {
                attachErrorCode = hasAllowedRoots(allowedRootsRaw) ? "path_not_allowed" : "staging_not_writable";
                attachErrorMsg = hasAllowedRoots(allowedRootsRaw)
                        ? "no writable staging directory within allowed_roots"
                        : "no writable staging directory for agent JAR";
                if ("attach".equals(channel)) {
                    setErr(out, attachErrorCode, attachErrorMsg);
                    out.put("requested_channel", channel);
                    return;
                }
            } else {
                Map attachOut = new LinkedHashMap();
                Instrumentation inst = tryAttachSelf(host, stagingDir, attachOut);
                if (inst != null) {
                    Map caps = buildInstrumentationCapabilities(inst);
                    String usedChan = stringValOr(attachOut.get("attach_channel"), "attach_self");
                    setRuntimeControl(host, "instrumentation", inst, 0L, usedChan, caps);
                    handleStatus(host, out);
                    out.put("already_bootstrapped", "0");
                    out.put("requested_channel", channel);
                    return;
                }
                attachErrorCode = stringValOr(attachOut.get("error_code"), "attach_failed");
                attachErrorMsg = stringValOr(attachOut.get("error_message"), "self-attach failed");
                if ("attach".equals(channel)) {
                    setErr(out, attachErrorCode, attachErrorMsg);
                    out.put("requested_channel", channel);
                    return;
                }
            }
        }

        // Channel 2: Native JVMTI / JNA
        Map jvmtiOut = new LinkedHashMap();
        long envPtr = ensureJvmtiEnv(host, jvmtiOut);
        if (envPtr == 0L) {
            String errCode = stringValOr(jvmtiOut.get("error_code"), "jvmti_bootstrap_failed");
            String errMsg = stringValOr(jvmtiOut.get("error_message"), "JVMTI/JNA bootstrap failed");
            if (attachErrorMsg.length() > 0 && !"jna_not_installed".equals(errCode)) {
                errMsg = errMsg + " (attach fallback reason: " + attachErrorMsg + ")";
            }
            setErr(out, errCode, errMsg);
            out.put("requested_channel", channel);
            return;
        }
        Map caps = readJvmtiCapabilitiesMap(envPtr);
        setRuntimeControl(host, "jvmti_jna", null, envPtr, "jvmti_jna", caps);
        handleStatus(host, out);
        out.put("already_bootstrapped", "0");
        out.put("requested_channel", channel);
        if (attachErrorMsg.length() > 0) {
            out.put("attach_fallback_reason", attachErrorMsg);
        }
    }

    private Instrumentation tryAttachSelf(Object host, File stagingDir, Map errOut) {
        String pid = detectPid();
        if (pid.length() == 0) {
            errOut.put("error_code", "pid_unavailable");
            errOut.put("error_message", "cannot determine current JVM process ID");
            return null;
        }
        String shimFqcn = "rt.agent.Shim" + randomHex(6);
        File jarFile = null;
        try {
            byte[] shimBytes = buildAgentShimClassBytes(shimFqcn.replace('.', '/'));
            byte[] jarBytes = buildAgentJarBytes(shimFqcn, shimBytes);
            jarFile = new File(stagingDir, "rt-agent-" + randomHex(4) + ".jar");
            FileOutputStream fos = new FileOutputStream(jarFile);
            try {
                fos.write(jarBytes);
            } finally {
                fos.close();
            }
            try { jarFile.deleteOnExit(); } catch (Throwable ignored) {}

            String usedMethod = "";
            String vmErr = tryVirtualMachineAttach(pid, jarFile.getAbsolutePath());
            if (vmErr == null) {
                usedMethod = "attach_self";
            } else {
                String osLower = System.getProperty("os.name", "").toLowerCase(Locale.ENGLISH);
                if (osLower.indexOf("linux") >= 0 || osLower.indexOf("mac") >= 0 || osLower.indexOf("darwin") >= 0) {
                    String dynErr = tryUnixDynamicAttach(host, pid, jarFile.getAbsolutePath(), osLower);
                    if (dynErr == null) {
                        usedMethod = "attach_dynamic";
                    } else {
                        errOut.put("error_code", "attach_failed");
                        errOut.put("error_message", vmErr + "; dynamic attach: " + dynErr);
                        return null;
                    }
                } else {
                    errOut.put("error_code", "attach_failed");
                    errOut.put("error_message", vmErr);
                    return null;
                }
            }

            Class shimCls = Class.forName(shimFqcn, false, ClassLoader.getSystemClassLoader());
            Field instField = shimCls.getField("inst");
            Object instObj = instField.get(null);
            instField.set(null, null);
            if (instObj instanceof Instrumentation) {
                errOut.put("attach_channel", usedMethod);
                return (Instrumentation) instObj;
            }
            errOut.put("error_code", "attach_failed");
            errOut.put("error_message", "agentmain executed but Instrumentation handle was null");
            return null;
        } catch (Throwable t) {
            Throwable c = t instanceof InvocationTargetException && ((InvocationTargetException) t).getCause() != null
                    ? ((InvocationTargetException) t).getCause() : t;
            errOut.put("error_code", "attach_failed");
            errOut.put("error_message", c.getClass().getName() + ": " + String.valueOf(c.getMessage()));
            return null;
        } finally {
            if (jarFile != null) {
                try { jarFile.delete(); } catch (Throwable ignored) {}
            }
        }
    }

    private static String tryVirtualMachineAttach(String pid, String jarPath) {
        URLClassLoader tempLoader = null;
        try {
            Class vmCls = null;
            try {
                vmCls = Class.forName("com.sun.tools.attach.VirtualMachine", false, ClassLoader.getSystemClassLoader());
            } catch (Throwable ignored) {}
            if (vmCls == null) {
                String toolsJar = findToolsJarPath();
                if (toolsJar.length() == 0) {
                    return "com.sun.tools.attach.VirtualMachine not available";
                }
                tempLoader = new URLClassLoader(new URL[]{new File(toolsJar).toURI().toURL()}, ClassLoader.getSystemClassLoader());
                vmCls = Class.forName("com.sun.tools.attach.VirtualMachine", false, tempLoader);
            }
            Method attachM = vmCls.getMethod("attach", new Class[]{String.class});
            Object vm = attachM.invoke(null, new Object[]{pid});
            try {
                Method loadAgentM = vmCls.getMethod("loadAgent", new Class[]{String.class, String.class});
                loadAgentM.invoke(vm, new Object[]{jarPath, ""});
            } finally {
                try { vmCls.getMethod("detach", new Class[0]).invoke(vm, new Object[0]); } catch (Throwable ignored) {}
            }
            return null;
        } catch (InvocationTargetException ite) {
            Throwable c = ite.getCause() != null ? ite.getCause() : ite;
            return c.getClass().getName() + ": " + String.valueOf(c.getMessage());
        } catch (Throwable t) {
            return t.getClass().getName() + ": " + String.valueOf(t.getMessage());
        } finally {
            if (tempLoader != null) {
                try { URLClassLoader.class.getMethod("close", new Class[0]).invoke(tempLoader, new Object[0]); } catch (Throwable ignored) {}
            }
        }
    }

    private String tryUnixDynamicAttach(Object host, String pid, String agentJarPath, String osLower) {
        List createdFiles = new ArrayList();
        try {
            File sockFile = findUnixAttachSocket(pid);
            if (sockFile == null) {
                boolean isLinux = osLower.indexOf("linux") >= 0;
                List triggerCandidates = new ArrayList();
                if (isLinux) {
                    triggerCandidates.add(new File("/proc/" + pid + "/cwd/.attach_pid" + pid));
                }
                triggerCandidates.add(new File(".attach_pid" + pid));
                triggerCandidates.add(new File("/tmp/.attach_pid" + pid));
                String tmpProp = System.getProperty("java.io.tmpdir", "");
                if (tmpProp.length() > 0) {
                    triggerCandidates.add(new File(tmpProp, ".attach_pid" + pid));
                }
                boolean anyCreated = false;
                for (int i = 0; i < triggerCandidates.size(); i++) {
                    File tf = (File) triggerCandidates.get(i);
                    try {
                        if (tf.exists() || tf.createNewFile()) {
                            createdFiles.add(tf);
                            anyCreated = true;
                        }
                    } catch (Throwable ignored) {}
                }
                if (!anyCreated) {
                    return "cannot create .attach_pid" + pid + " trigger file";
                }
                String killErr = sendSigQuit(host, Integer.parseInt(pid));
                if (killErr != null) {
                    return killErr;
                }
                long deadline = System.currentTimeMillis() + 2000L;
                while (System.currentTimeMillis() < deadline) {
                    sockFile = findUnixAttachSocket(pid);
                    if (sockFile != null) break;
                    try { Thread.sleep(25L); } catch (InterruptedException ignored) { break; }
                }
            }
            if (sockFile == null) {
                return ".java_pid" + pid + " attach socket did not appear";
            }
            byte[] payload = buildAttachLoadPayload(agentJarPath);
            String resp = sendUnixAttachFrameViaJdk16(sockFile, payload);
            if ("__UNSUPPORTED__".equals(resp)) {
                resp = sendUnixAttachFrameViaJna(host, sockFile, payload, osLower);
            }
            if (resp == null) {
                return "failed to communicate with attach socket";
            }
            if (resp.startsWith("0\n") || "0".equals(resp.trim())) {
                return null;
            }
            return "attach response: " + resp.trim();
        } catch (Throwable t) {
            return t.getClass().getName() + ": " + String.valueOf(t.getMessage());
        } finally {
            for (int i = 0; i < createdFiles.size(); i++) {
                try { ((File) createdFiles.get(i)).delete(); } catch (Throwable ignored) {}
            }
        }
    }

    private static File findUnixAttachSocket(String pid) {
        String name = ".java_pid" + pid;
        File[] candidates = new File[]{
            new File("/proc/" + pid + "/root/tmp/" + name),
            new File(System.getProperty("java.io.tmpdir", "/tmp"), name),
            new File("/tmp/" + name)
        };
        for (int i = 0; i < candidates.length; i++) {
            if (candidates[i].exists()) return candidates[i];
        }
        return null;
    }

    private static byte[] buildAttachLoadPayload(String jarPath) throws Exception {
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        bos.write("1".getBytes("UTF-8")); bos.write(0);
        bos.write("load".getBytes("UTF-8")); bos.write(0);
        bos.write("instrument".getBytes("UTF-8")); bos.write(0);
        bos.write("true".getBytes("UTF-8")); bos.write(0);
        bos.write(jarPath.getBytes("UTF-8")); bos.write(0);
        return bos.toByteArray();
    }

    private static String sendUnixAttachFrameViaJdk16(File sockFile, byte[] payload) {
        try {
            Class unixAddrCls = Class.forName("java.net.UnixDomainSocketAddress");
            Class scCls = Class.forName("java.nio.channels.SocketChannel");
            Class protoFamCls = Class.forName("java.net.ProtocolFamily");
            Class stdProtoCls = Class.forName("java.net.StandardProtocolFamily");
            Class saCls = Class.forName("java.net.SocketAddress");
            Object unixFam = Enum.valueOf(stdProtoCls, "UNIX");
            Object addr = unixAddrCls.getMethod("of", new Class[]{String.class}).invoke(null, new Object[]{sockFile.getAbsolutePath()});
            Object ch = scCls.getMethod("open", new Class[]{protoFamCls}).invoke(null, new Object[]{unixFam});
            try {
                scCls.getMethod("connect", new Class[]{saCls}).invoke(ch, new Object[]{addr});
                ByteBuffer wb = ByteBuffer.wrap(payload);
                Method writeM = scCls.getMethod("write", new Class[]{ByteBuffer.class});
                while (wb.hasRemaining()) {
                    writeM.invoke(ch, new Object[]{wb});
                }
                ByteBuffer rb = ByteBuffer.allocate(512);
                Method readM = scCls.getMethod("read", new Class[]{ByteBuffer.class});
                ByteArrayOutputStream resp = new ByteArrayOutputStream();
                while (true) {
                    rb.clear();
                    int n = ((Integer) readM.invoke(ch, new Object[]{rb})).intValue();
                    if (n < 0) break;
                    if (n > 0) {
                        rb.flip();
                        byte[] chunk = new byte[n];
                        rb.get(chunk);
                        resp.write(chunk);
                        if (resp.size() >= 2 && chunk[n - 1] == '\n') break;
                    }
                }
                return new String(resp.toByteArray(), "UTF-8");
            } finally {
                try { scCls.getMethod("close", new Class[0]).invoke(ch, new Object[0]); } catch (Throwable ignored) {}
            }
        } catch (ClassNotFoundException cnfe) {
            return "__UNSUPPORTED__";
        } catch (Throwable t) {
            Throwable c = t.getCause() != null ? t.getCause() : t;
            return "ERR:" + c.getMessage();
        }
    }

    private String sendSigQuit(Object host, int pid) {
        if (!resolveJnaClasses(host)) {
            return "JNA not available for SIGQUIT";
        }
        try {
            Object libc = clsNativeLibrary.getMethod("getInstance", new Class[]{String.class}).invoke(null, new Object[]{"c"});
            Object killFn = clsNativeLibrary.getMethod("getFunction", new Class[]{String.class}).invoke(libc, new Object[]{"kill"});
            int rc = ((Integer) clsFunction.getMethod("invokeInt", new Class[]{Object[].class})
                    .invoke(killFn, new Object[]{new Object[]{new Integer(pid), new Integer(3)}})).intValue();
            if (rc != 0) {
                return "kill(SIGQUIT) returned " + rc;
            }
            return null;
        } catch (Throwable t) {
            Throwable c = t.getCause() != null ? t.getCause() : t;
            return "kill(SIGQUIT) failed: " + c.getMessage();
        }
    }

    private String sendUnixAttachFrameViaJna(Object host, File sockFile, byte[] payload, String osLower) {
        if (!resolveJnaClasses(host)) {
            return null;
        }
        int fd = -1;
        Object libc = null;
        try {
            libc = clsNativeLibrary.getMethod("getInstance", new Class[]{String.class}).invoke(null, new Object[]{"c"});
            Method getFn = clsNativeLibrary.getMethod("getFunction", new Class[]{String.class});
            Method invInt = clsFunction.getMethod("invokeInt", new Class[]{Object[].class});
            Object socketFn = getFn.invoke(libc, new Object[]{"socket"});
            Object connectFn = getFn.invoke(libc, new Object[]{"connect"});
            Object writeFn = getFn.invoke(libc, new Object[]{"write"});
            Object readFn = getFn.invoke(libc, new Object[]{"read"});
            Object closeFn = getFn.invoke(libc, new Object[]{"close"});

            fd = ((Integer) invInt.invoke(socketFn, new Object[]{new Object[]{new Integer(1), new Integer(1), new Integer(0)}})).intValue();
            if (fd < 0) return null;

            byte[] pathBytes = sockFile.getAbsolutePath().getBytes("UTF-8");
            boolean isMac = osLower.indexOf("mac") >= 0 || osLower.indexOf("darwin") >= 0;
            int addrLen = isMac ? 106 : 110;
            if (pathBytes.length >= addrLen - 2) return null;
            Object addrMem = clsMemory.getConstructor(new Class[]{Long.TYPE}).newInstance(new Object[]{new Long(addrLen)});
            clsMemory.getMethod("clear", new Class[0]).invoke(addrMem, new Object[0]);
            Method setByte = clsMemory.getMethod("setByte", new Class[]{Long.TYPE, Byte.TYPE});
            Method setShort = clsMemory.getMethod("setShort", new Class[]{Long.TYPE, Short.TYPE});
            Method writeMem = clsMemory.getMethod("write", new Class[]{Long.TYPE, byte[].class, Integer.TYPE, Integer.TYPE});
            if (isMac) {
                setByte.invoke(addrMem, new Object[]{new Long(0L), new Byte((byte) (2 + pathBytes.length + 1))});
                setByte.invoke(addrMem, new Object[]{new Long(1L), new Byte((byte) 1)});
            } else {
                setShort.invoke(addrMem, new Object[]{new Long(0L), new Short((short) 1)});
            }
            writeMem.invoke(addrMem, new Object[]{new Long(2L), pathBytes, new Integer(0), new Integer(pathBytes.length)});

            int crc = ((Integer) invInt.invoke(connectFn, new Object[]{new Object[]{new Integer(fd), addrMem, new Integer(2 + pathBytes.length + 1)}})).intValue();
            if (crc != 0) return null;

            Object payMem = clsMemory.getConstructor(new Class[]{Long.TYPE}).newInstance(new Object[]{new Long(payload.length)});
            writeMem.invoke(payMem, new Object[]{new Long(0L), payload, new Integer(0), new Integer(payload.length)});
            int wrc = ((Integer) invInt.invoke(writeFn, new Object[]{new Object[]{new Integer(fd), payMem, new Integer(payload.length)}})).intValue();
            if (wrc < 0) return null;

            Object rMem = clsMemory.getConstructor(new Class[]{Long.TYPE}).newInstance(new Object[]{new Long(512L)});
            Method getBytes = clsPointer.getMethod("getByteArray", new Class[]{Long.TYPE, Integer.TYPE});
            ByteArrayOutputStream resp = new ByteArrayOutputStream();
            while (true) {
                int n = ((Integer) invInt.invoke(readFn, new Object[]{new Object[]{new Integer(fd), rMem, new Integer(512)}})).intValue();
                if (n <= 0) break;
                byte[] chunk = (byte[]) getBytes.invoke(rMem, new Object[]{new Long(0L), new Integer(n)});
                resp.write(chunk);
                if (chunk[n - 1] == '\n') break;
            }
            return new String(resp.toByteArray(), "UTF-8");
        } catch (Throwable ignored) {
            return null;
        } finally {
            if (fd >= 0 && libc != null) {
                try {
                    Object closeFn = clsNativeLibrary.getMethod("getFunction", new Class[]{String.class}).invoke(libc, new Object[]{"close"});
                    clsFunction.getMethod("invokeInt", new Class[]{Object[].class}).invoke(closeFn, new Object[]{new Object[]{new Integer(fd)}});
                } catch (Throwable ignored) {}
            }
        }
    }

    // ==================== Channel 2: Native JVMTI / JNA ====================

    private boolean isJnaAvailable(Object host) {
        if (findExistingJnaLoader() != null) return true;
        Map hasArgs = new LinkedHashMap();
        hasArgs.put("tool_id", "jna");
        Map hasOut = new LinkedHashMap();
        try {
            if (host.equals(new Object[]{"tools", "has", hasArgs, hasOut})) {
                return "1".equals(stringVal(hasOut.get("available")));
            }
        } catch (Throwable ignored) {}
        return false;
    }

    private static ClassLoader findExistingJnaLoader() {
        ClassLoader[] cand = new ClassLoader[]{
            Thread.currentThread().getContextClassLoader(),
            ClassLoader.getSystemClassLoader(),
            JavaCodeExecInstrumentPlugin.class.getClassLoader()
        };
        for (int i = 0; i < cand.length; i++) {
            if (cand[i] == null) continue;
            try {
                Class.forName("com.sun.jna.Function", false, cand[i]);
                return cand[i];
            } catch (Throwable ignored) {}
        }
        return null;
    }

    private boolean resolveJnaClasses(Object host) {
        synchronized (jvmtiLock) {
            if (clsFunction != null && clsPointer != null && clsMemory != null
                    && clsCallbackProxy != null && clsCallbackReference != null && clsNativeLibrary != null) {
                return true;
            }
            ClassLoader jnaLoader = findExistingJnaLoader();
            if (jnaLoader == null && host != null) {
                Object[] provHolder = new Object[1];
                boolean hasProv = false;
                try {
                    hasProv = host.equals(new Object[]{"get_tool_provider", "jna", provHolder});
                } catch (Throwable ignored) {}
                if (hasProv && provHolder[0] != null) {
                    if (cachedJnaLeaseId == null || cachedJnaLeaseId.length() == 0) {
                        Map acqArgs = new LinkedHashMap();
                        acqArgs.put("tool_id", "jna");
                        acqArgs.put("consumer_id", "instrument");
                        Map acqOut = new LinkedHashMap();
                        try {
                            if (host.equals(new Object[]{"tools", "acquire", acqArgs, acqOut}) && "1".equals(stringVal(acqOut.get("ok")))) {
                                cachedJnaLeaseId = stringVal(acqOut.get("lease_id"));
                            }
                        } catch (Throwable ignored) {}
                    }
                    try {
                        Field f = provHolder[0].getClass().getDeclaredField("jnaLoader");
                        f.setAccessible(true);
                        Object loaderObj = f.get(provHolder[0]);
                        if (loaderObj instanceof ClassLoader) {
                            jnaLoader = (ClassLoader) loaderObj;
                        }
                    } catch (Throwable ignored) {}
                }
            }
            if (jnaLoader == null) return false;
            try {
                this.cachedJnaLoader = jnaLoader;
                this.clsFunction = Class.forName("com.sun.jna.Function", false, jnaLoader);
                this.clsPointer = Class.forName("com.sun.jna.Pointer", false, jnaLoader);
                this.clsMemory = Class.forName("com.sun.jna.Memory", false, jnaLoader);
                this.clsCallbackProxy = Class.forName("com.sun.jna.CallbackProxy", false, jnaLoader);
                this.clsCallbackReference = Class.forName("com.sun.jna.CallbackReference", false, jnaLoader);
                this.clsNativeLibrary = Class.forName("com.sun.jna.NativeLibrary", false, jnaLoader);
                this.clsLibrary = Class.forName("com.sun.jna.Library", false, jnaLoader);
                Class clsNative = Class.forName("com.sun.jna.Native", false, jnaLoader);
                this.cachedPtrSize = clsNative.getField("POINTER_SIZE").getInt(null);
                if (this.cachedPtrSize != 4 && this.cachedPtrSize != 8) this.cachedPtrSize = 8;
                return true;
            } catch (Throwable t) {
                this.clsFunction = null;
                return false;
            }
        }
    }

    private long ensureJvmtiEnv(Object host, Map errOut) {
        synchronized (jvmtiLock) {
            if (cachedJavaVmPtr != 0L && cachedJvmtiEnvPtr != 0L) {
                return cachedJvmtiEnvPtr;
            }
            if (!resolveJnaClasses(host)) {
                errOut.put("error_code", "jna_not_installed");
                errOut.put("error_message", "JNA runtime is not installed (required for JVMTI native channel)");
                return 0L;
            }
            try {
                Object getCreatedVMsFn = findJniGetCreatedJavaVMs();
                if (getCreatedVMsFn == null) {
                    errOut.put("error_code", "jvmti_symbol_not_found");
                    errOut.put("error_message", "cannot locate JNI_GetCreatedJavaVMs in libjvm");
                    return 0L;
                }
                int ptrSize = cachedPtrSize;
                Object vmBuf = newMemory(ptrSize);
                Object nVMsBuf = newMemory(4);
                int rc = invokeInt(getCreatedVMsFn, new Object[]{vmBuf, new Integer(1), nVMsBuf});
                int nVMs = ((Integer) clsMemory.getMethod("getInt", new Class[]{Long.TYPE}).invoke(nVMsBuf, new Object[]{new Long(0L)})).intValue();
                if (rc != 0 || nVMs < 1) {
                    errOut.put("error_code", "jvmti_vm_unavailable");
                    errOut.put("error_message", "JNI_GetCreatedJavaVMs failed (rc=" + rc + ", nVMs=" + nVMs + ")");
                    return 0L;
                }
                long vmPtr = readPtrAt(vmBuf, 0L);
                if (vmPtr == 0L) {
                    errOut.put("error_code", "jvmti_vm_unavailable");
                    errOut.put("error_message", "JNI_GetCreatedJavaVMs returned null JavaVM*");
                    return 0L;
                }
                long vmVtable = readPtrAt(vmPtr, 0L);
                long getEnvFnAddr = readPtrAt(vmVtable, 6L * ptrSize);
                Object getEnvFn = functionAt(getEnvFnAddr);

                Object jvmtiOutPtr = newMemory(ptrSize);
                int grc = invokeInt(getEnvFn, new Object[]{ptrConst(vmPtr), jvmtiOutPtr, new Integer(JVMTI_VERSION_1_2)});
                long jvmtiPtr = readPtrAt(jvmtiOutPtr, 0L);
                if (grc != 0 || jvmtiPtr == 0L) {
                    errOut.put("error_code", "jvmti_getenv_failed");
                    errOut.put("error_message", "JavaVM->GetEnv(JVMTI_VERSION_1_2) failed: " + grc);
                    return 0L;
                }

                Object jniOutPtr = newMemory(ptrSize);
                int jrc = invokeInt(getEnvFn, new Object[]{ptrConst(vmPtr), jniOutPtr, new Integer(JNI_VERSION_1_4)});
                long jniPtr = readPtrAt(jniOutPtr, 0L);
                if (jrc != 0 || jniPtr == 0L) {
                    errOut.put("error_code", "jni_getenv_failed");
                    errOut.put("error_message", "JavaVM->GetEnv(JNI_VERSION_1_4) failed: " + jrc);
                    return 0L;
                }

                // Verify JVMTI version via GetVersionNumber (slot 87)
                Object verBuf = newMemory(4);
                int vrc = invokeInt(jvmtiSlotFn(jvmtiPtr, 87), new Object[]{ptrConst(jvmtiPtr), verBuf});
                if (vrc != 0) {
                    errOut.put("error_code", "jvmti_version_failed");
                    errOut.put("error_message", "jvmti->GetVersionNumber failed: " + vrc);
                    return 0L;
                }

                // Request capabilities (AddCapabilities slot 141):
                // bit 3 = can_get_bytecodes, bit 9 = can_redefine_classes,
                // bit 35 = can_get_constant_pool, bit 37 = can_retransform_classes
                int[] desiredBits = new int[]{3, 9, 35, 37};
                Object capsAll = newMemory(16);
                for (int i = 0; i < desiredBits.length; i++) setCapBit(capsAll, desiredBits[i]);
                int arc = invokeInt(jvmtiSlotFn(jvmtiPtr, 141), new Object[]{ptrConst(jvmtiPtr), capsAll});
                if (arc != 0) {
                    for (int i = 0; i < desiredBits.length; i++) {
                        Object one = newMemory(16);
                        setCapBit(one, desiredBits[i]);
                        invokeInt(jvmtiSlotFn(jvmtiPtr, 141), new Object[]{ptrConst(jvmtiPtr), one});
                    }
                }

                this.cachedJavaVmPtr = vmPtr;
                this.cachedJvmtiEnvPtr = jvmtiPtr;
                return jvmtiPtr;
            } catch (Throwable t) {
                Throwable c = t instanceof InvocationTargetException && ((InvocationTargetException) t).getCause() != null
                        ? ((InvocationTargetException) t).getCause() : t;
                errOut.put("error_code", "jvmti_init_failed");
                errOut.put("error_message", c.getClass().getName() + ": " + String.valueOf(c.getMessage()));
                return 0L;
            }
        }
    }

    private Object findJniGetCreatedJavaVMs() {
        List candidates = new ArrayList();
        candidates.add("__PROCESS__");
        candidates.add("jvm");
        String javaHome = System.getProperty("java.home", "");
        String osLower = System.getProperty("os.name", "").toLowerCase(Locale.ENGLISH);
        String osArch = System.getProperty("os.arch", "").toLowerCase(Locale.ENGLISH);
        if (javaHome.length() > 0) {
            String libName = osLower.indexOf("win") >= 0 ? "jvm.dll"
                    : (osLower.indexOf("mac") >= 0 || osLower.indexOf("darwin") >= 0 ? "libjvm.dylib" : "libjvm.so");
            String[] subdirs = new String[]{
                "lib/server", "jre/lib/server", "bin/server", "jre/bin/server",
                "lib/client", "bin/client",
                "lib/" + osArch + "/server", "jre/lib/" + osArch + "/server",
                "lib/amd64/server", "jre/lib/amd64/server",
                "lib/aarch64/server", "jre/lib/aarch64/server"
            };
            for (int i = 0; i < subdirs.length; i++) {
                File f = new File(new File(javaHome, subdirs[i]), libName);
                if (f.isFile()) candidates.add(f.getAbsolutePath());
            }
        }
        for (int i = 0; i < candidates.size(); i++) {
            String lib = (String) candidates.get(i);
            try {
                Object nl = "__PROCESS__".equals(lib)
                        ? clsNativeLibrary.getMethod("getProcess", new Class[0]).invoke(null, new Object[0])
                        : clsNativeLibrary.getMethod("getInstance", new Class[]{String.class}).invoke(null, new Object[]{lib});
                Object fn = clsNativeLibrary.getMethod("getFunction", new Class[]{String.class}).invoke(nl, new Object[]{"JNI_GetCreatedJavaVMs"});
                if (fn != null) return fn;
            } catch (Throwable ignored) {}
        }
        return null;
    }

    private Map readJvmtiCapabilitiesMap(long jvmtiPtr) {
        Map caps = new LinkedHashMap();
        boolean canRetrans = false;
        boolean canRedef = false;
        boolean canBytecodes = false;
        try {
            Object capsMem = newMemory(16);
            int rc = invokeInt(jvmtiSlotFn(jvmtiPtr, 88), new Object[]{ptrConst(jvmtiPtr), capsMem});
            if (rc == 0) {
                canBytecodes = getCapBit(capsMem, 3);
                canRedef = getCapBit(capsMem, 9);
                canRetrans = getCapBit(capsMem, 37);
            }
        } catch (Throwable ignored) {}
        caps.put("can_get_bytecodes", canBytecodes ? "1" : "0");
        caps.put("can_retransform_classes", canRetrans ? "1" : "0");
        caps.put("can_redefine_classes", canRedef ? "1" : "0");
        caps.put("can_redefine_module", "0");
        caps.put("can_remove_transformer", "0");
        caps.put("can_capture_memory_bytecode", canRetrans ? "1" : "0");
        caps.put("can_hotswap", canRedef ? "1" : "0");
        return caps;
    }

    private boolean captureClassBytecodeViaJvmti(Class targetClass, Object[] outHolder) {
        if (targetClass == null || outHolder == null || outHolder.length < 1) return false;
        outHolder[0] = null;
        if (targetClass.isArray() || targetClass.isPrimitive()) {
            if (outHolder.length >= 2) outHolder[1] = "class_not_modifiable";
            return false;
        }
        synchronized (jvmtiLock) {
            Map errOut = new LinkedHashMap();
            long jvmtiPtr = ensureJvmtiEnv(this.hostRef, errOut);
            if (jvmtiPtr == 0L) {
                if (outHolder.length >= 2) outHolder[1] = stringValOr(errOut.get("error_message"), "jvmti_unavailable");
                return false;
            }
            long globalRef = 0L;
            try {
                byte[][] captured = new byte[1][];
                String[] cbDiag = new String[1];
                Class[] paramTypes = new Class[]{
                    clsPointer, clsPointer, clsPointer, clsPointer, clsPointer,
                    clsPointer, Integer.TYPE, clsPointer, clsPointer, clsPointer
                };
                String internalName = targetClass.getName().replace('.', '/');
                JavaCodeExecInstrumentPlugin cbHandler = new JavaCodeExecInstrumentPlugin(internalName, captured, paramTypes, clsPointer, cbDiag);
                Object proxy = Proxy.newProxyInstance((ClassLoader) cachedJnaLoader, new Class[]{clsCallbackProxy}, cbHandler);
                Object cbFuncPtr = clsCallbackReference.getMethod("getFunctionPointer", new Class[]{Class.forName("com.sun.jna.Callback", false, (ClassLoader) cachedJnaLoader)})
                        .invoke(null, new Object[]{proxy});

                int cbSize = 37 * cachedPtrSize;
                Object cbMem = newMemory(cbSize);
                clsMemory.getMethod("setPointer", new Class[]{Long.TYPE, clsPointer})
                        .invoke(cbMem, new Object[]{new Long(4L * cachedPtrSize), cbFuncPtr});
                Object emptyCbMem = newMemory(cbSize);

                globalRef = jniNewGlobalRef(targetClass);
                if (globalRef == 0L) {
                    if (outHolder.length >= 2) outHolder[1] = "jni_new_global_ref_failed";
                    return false;
                }
                Object jclassArr = newMemory(cachedPtrSize);
                clsMemory.getMethod("setPointer", new Class[]{Long.TYPE, clsPointer})
                        .invoke(jclassArr, new Object[]{new Long(0L), ptrConst(globalRef)});

                int cbrc = invokeInt(jvmtiSlotFn(jvmtiPtr, 121), new Object[]{ptrConst(jvmtiPtr), cbMem, new Integer(cbSize)});
                if (cbrc != 0) {
                    if (outHolder.length >= 2) outHolder[1] = "jvmti SetEventCallbacks failed: " + cbrc;
                    return false;
                }
                int enrc = invokeInt(jvmtiSlotFn(jvmtiPtr, 1), new Object[]{ptrConst(jvmtiPtr), new Integer(JVMTI_ENABLE), new Integer(JVMTI_EVENT_CLASS_FILE_LOAD_HOOK), null});
                if (enrc != 0) {
                    invokeInt(jvmtiSlotFn(jvmtiPtr, 121), new Object[]{ptrConst(jvmtiPtr), emptyCbMem, new Integer(cbSize)});
                    if (outHolder.length >= 2) outHolder[1] = "jvmti SetEventNotificationMode failed: " + enrc;
                    return false;
                }
                try {
                    int rtrc = invokeInt(jvmtiSlotFn(jvmtiPtr, 151), new Object[]{ptrConst(jvmtiPtr), new Integer(1), jclassArr});
                    if (rtrc != 0 && captured[0] == null) {
                        if (outHolder.length >= 2) outHolder[1] = "jvmti RetransformClasses failed: " + rtrc;
                        return false;
                    }
                } finally {
                    try { invokeInt(jvmtiSlotFn(jvmtiPtr, 1), new Object[]{ptrConst(jvmtiPtr), new Integer(JVMTI_DISABLE), new Integer(JVMTI_EVENT_CLASS_FILE_LOAD_HOOK), null}); } catch (Throwable ignored) {}
                    try { invokeInt(jvmtiSlotFn(jvmtiPtr, 121), new Object[]{ptrConst(jvmtiPtr), emptyCbMem, new Integer(cbSize)}); } catch (Throwable ignored) {}
                }
                // Keep strong reference to proxy across native calls
                if (proxy == null) return false;
                if (captured[0] != null && captured[0].length > 0) {
                    outHolder[0] = captured[0];
                    if (outHolder.length >= 2) outHolder[1] = "jvmti_jna";
                    return true;
                }
                if (outHolder.length >= 2) {
                    outHolder[1] = cbDiag[0] != null ? ("capture_empty:" + cbDiag[0]) : "capture_empty";
                }
                return false;
            } catch (Throwable t) {
                Throwable c = t instanceof InvocationTargetException && ((InvocationTargetException) t).getCause() != null
                        ? ((InvocationTargetException) t).getCause() : t;
                if (outHolder.length >= 2) outHolder[1] = c.getClass().getName() + ": " + String.valueOf(c.getMessage());
                return false;
            } finally {
                if (globalRef != 0L) {
                    jniDeleteGlobalRef(globalRef);
                }
            }
        }
    }

    private void redefineViaJvmti(Class targetClass, byte[] newBytes, Map out) {
        synchronized (jvmtiLock) {
            Map errOut = new LinkedHashMap();
            long jvmtiPtr = ensureJvmtiEnv(this.hostRef, errOut);
            if (jvmtiPtr == 0L) {
                setErr(out, stringValOr(errOut.get("error_code"), "jvmti_unavailable"),
                        stringValOr(errOut.get("error_message"), "JVMTI unavailable"));
                return;
            }
            long globalRef = 0L;
            try {
                globalRef = jniNewGlobalRef(targetClass);
                if (globalRef == 0L) {
                    setErr(out, "jni_error", "JNI NewGlobalRef returned null");
                    return;
                }
                Object bytesMem = newMemory(newBytes.length);
                clsMemory.getMethod("write", new Class[]{Long.TYPE, byte[].class, Integer.TYPE, Integer.TYPE})
                        .invoke(bytesMem, new Object[]{new Long(0L), newBytes, new Integer(0), new Integer(newBytes.length)});

                int defSize = cachedPtrSize == 8 ? 24 : 12;
                Object defMem = newMemory(defSize);
                Method setPtr = clsMemory.getMethod("setPointer", new Class[]{Long.TYPE, clsPointer});
                Method setInt = clsMemory.getMethod("setInt", new Class[]{Long.TYPE, Integer.TYPE});
                setPtr.invoke(defMem, new Object[]{new Long(0L), ptrConst(globalRef)});
                setInt.invoke(defMem, new Object[]{new Long((long) cachedPtrSize), new Integer(newBytes.length)});
                setPtr.invoke(defMem, new Object[]{new Long(cachedPtrSize == 8 ? 16L : 8L), bytesMem});

                int rc = invokeInt(jvmtiSlotFn(jvmtiPtr, 86), new Object[]{ptrConst(jvmtiPtr), new Integer(1), defMem});
                if (rc == 0) {
                    out.put("ok", "1");
                    out.put("channel", "jvmti_jna");
                    out.put("class_name", targetClass.getName());
                    out.put("loader_id", computeLoaderId(targetClass.getClassLoader()));
                    out.put("bytes_len", String.valueOf(newBytes.length));
                    out.put("sha256", sha256Hex(newBytes));
                    return;
                }
                mapJvmtiRedefineError(rc, out);
            } catch (Throwable t) {
                Throwable c = t instanceof InvocationTargetException && ((InvocationTargetException) t).getCause() != null
                        ? ((InvocationTargetException) t).getCause() : t;
                setErr(out, "hotswap_failed", c.getClass().getName() + ": " + String.valueOf(c.getMessage()));
            } finally {
                if (globalRef != 0L) {
                    jniDeleteGlobalRef(globalRef);
                }
            }
        }
    }

    private static void mapJvmtiRedefineError(int rc, Map out) {
        if (rc == 60 || rc == 61 || rc == 62 || rc == 68) {
            setErr(out, "class_verify_error", "JVMTI RedefineClasses rejected class bytecode (error " + rc + ")");
            return;
        }
        if (rc == 63 || rc == 64 || rc == 66 || rc == 67 || rc == 70 || rc == 71 || rc == 72) {
            setErr(out, "hotswap_unsupported_change", "JVMTI RedefineClasses unsupported structural change (error " + rc + ")");
            return;
        }
        if (rc == 79) {
            setErr(out, "class_not_modifiable", "JVMTI RedefineClasses target class is unmodifiable (error 79)");
            return;
        }
        if (rc == 99) {
            setErr(out, "capability_unavailable", "JVMTI environment lacks can_redefine_classes capability (error 99)");
            return;
        }
        setErr(out, "hotswap_failed", "JVMTI RedefineClasses failed with error " + rc);
    }

    private long resolveCurrentThreadJniEnv() throws Exception {
        long vmPtr = this.cachedJavaVmPtr;
        if (vmPtr == 0L) return 0L;
        int ptrSize = this.cachedPtrSize;
        long vmVtable = readPtrAt(vmPtr, 0L);
        long getEnvFnAddr = readPtrAt(vmVtable, 6L * ptrSize);
        Object getEnvFn = functionAt(getEnvFnAddr);
        Object jniOutPtr = newMemory(ptrSize);
        int jrc = invokeInt(getEnvFn, new Object[]{ptrConst(vmPtr), jniOutPtr, new Integer(JNI_VERSION_1_4)});
        if (jrc != 0) {
            return 0L;
        }
        return readPtrAt(jniOutPtr, 0L);
    }

    private long jniNewGlobalRef(Class targetClass) throws Exception {
        long jniEnvPtr = resolveCurrentThreadJniEnv();
        if (jniEnvPtr == 0L) return 0L;
        long jniVtable = readPtrAt(jniEnvPtr, 0L);
        long newGlobalRefAddr = readPtrAt(jniVtable, 21L * cachedPtrSize);
        Object fn = functionAt(newGlobalRefAddr);
        Map opts = new HashMap();
        opts.put("allow-objects", Boolean.TRUE);
        Method invPtr = clsFunction.getMethod("invoke", new Class[]{Class.class, Object[].class, Map.class});
        Object ptrObj = invPtr.invoke(fn, new Object[]{clsPointer, new Object[]{ptrConst(jniEnvPtr), targetClass}, opts});
        return pointerNativeValue(ptrObj);
    }

    private void jniDeleteGlobalRef(long globalRef) {
        if (globalRef == 0L) return;
        try {
            long jniEnvPtr = resolveCurrentThreadJniEnv();
            if (jniEnvPtr == 0L) return;
            long jniVtable = readPtrAt(jniEnvPtr, 0L);
            long delAddr = readPtrAt(jniVtable, 22L * cachedPtrSize);
            Object fn = functionAt(delAddr);
            clsFunction.getMethod("invokeVoid", new Class[]{Object[].class}).invoke(fn, new Object[]{new Object[]{ptrConst(jniEnvPtr), ptrConst(globalRef)}});
        } catch (Throwable ignored) {}
    }

    private Object newMemory(long size) throws Exception {
        Object m = clsMemory.getConstructor(new Class[]{Long.TYPE}).newInstance(new Object[]{new Long(size)});
        clsMemory.getMethod("clear", new Class[0]).invoke(m, new Object[0]);
        return m;
    }

    private Object ptrConst(long addr) throws Exception {
        if (addr == 0L) return null;
        return clsPointer.getConstructor(new Class[]{Long.TYPE}).newInstance(new Object[]{new Long(addr)});
    }

    private Object functionAt(long addr) throws Exception {
        return clsFunction.getMethod("getFunction", new Class[]{clsPointer}).invoke(null, new Object[]{ptrConst(addr)});
    }

    private Object jvmtiSlotFn(long jvmtiPtr, int slot) throws Exception {
        long vtable = readPtrAt(jvmtiPtr, 0L);
        long fnAddr = readPtrAt(vtable, (long) slot * cachedPtrSize);
        return functionAt(fnAddr);
    }

    private long readPtrAt(Object memOrPtr, long offset) throws Exception {
        Object ptrObj = clsPointer.getMethod("getPointer", new Class[]{Long.TYPE}).invoke(memOrPtr, new Object[]{new Long(offset)});
        return pointerNativeValue(ptrObj);
    }

    private long readPtrAt(long addr, long offset) throws Exception {
        Object p = ptrConst(addr);
        Object ptrObj = clsPointer.getMethod("getPointer", new Class[]{Long.TYPE}).invoke(p, new Object[]{new Long(offset)});
        return pointerNativeValue(ptrObj);
    }

    private long pointerNativeValue(Object ptrObj) throws Exception {
        if (ptrObj == null) return 0L;
        return ((Number) clsPointer.getMethod("nativeValue", new Class[]{clsPointer}).invoke(null, new Object[]{ptrObj})).longValue();
    }

    private int invokeInt(Object fn, Object[] args) throws Exception {
        return ((Integer) clsFunction.getMethod("invokeInt", new Class[]{Object[].class}).invoke(fn, new Object[]{args})).intValue();
    }

    private static void setCapBit(Object mem, int bitIdx) throws Exception {
        Method getInt = mem.getClass().getMethod("getInt", new Class[]{Long.TYPE});
        Method setInt = mem.getClass().getMethod("setInt", new Class[]{Long.TYPE, Integer.TYPE});
        long wordOff = (long) ((bitIdx / 32) * 4);
        int bitInWord = bitIdx % 32;
        int val = ((Integer) getInt.invoke(mem, new Object[]{new Long(wordOff)})).intValue();
        if (ByteOrder.nativeOrder().equals(ByteOrder.BIG_ENDIAN)) {
            val |= (1 << (31 - bitInWord));
        } else {
            val |= (1 << bitInWord);
        }
        setInt.invoke(mem, new Object[]{new Long(wordOff), new Integer(val)});
    }

    private static boolean getCapBit(Object mem, int bitIdx) throws Exception {
        Method getInt = mem.getClass().getMethod("getInt", new Class[]{Long.TYPE});
        long wordOff = (long) ((bitIdx / 32) * 4);
        int bitInWord = bitIdx % 32;
        int val = ((Integer) getInt.invoke(mem, new Object[]{new Long(wordOff)})).intValue();
        if (ByteOrder.nativeOrder().equals(ByteOrder.BIG_ENDIAN)) {
            return (val & (1 << (31 - bitInWord))) != 0;
        }
        return (val & (1 << bitInWord)) != 0;
    }

    private void cleanupJvmtiState() {
        synchronized (jvmtiLock) {
            if (cachedJnaLeaseId != null && cachedJnaLeaseId.length() > 0 && hostRef != null) {
                Map relArgs = new LinkedHashMap();
                relArgs.put("lease_id", cachedJnaLeaseId);
                try { hostRef.equals(new Object[]{"tools", "release", relArgs, new LinkedHashMap()}); } catch (Throwable ignored) {}
            }
            cachedJnaLeaseId = null;
            cachedJvmtiEnvPtr = 0L;
            cachedJavaVmPtr = 0L;
        }
    }

    // ==================== JPMS Module Opening ====================

    private void handleJpmsOpen(Object host, Map args, Map out) {
        String modSpec = argString(args, "module", "").trim();
        String targetClass = argString(args, "target_class", "").trim();
        Object target = modSpec.length() > 0 ? modSpec : (targetClass.length() > 0 ? targetClass : null);
        String pkgSpec = argString(args, "package", "").trim();
        if (pkgSpec.length() == 0) {
            Object pkgsRaw = args.get("packages");
            if (pkgsRaw instanceof List) {
                pkgSpec = joinCsv((List) pkgsRaw);
            } else if (pkgsRaw != null) {
                pkgSpec = stringVal(pkgsRaw);
            }
        }
        Map resOut = new LinkedHashMap();
        host.equals(new Object[]{"jpms_open", target, pkgSpec, JavaCodeExecInstrumentPlugin.class, resOut});
        out.putAll(resOut);
    }

    // ==================== RASP ClassFileTransformer Enumeration & Removal ====================

    private void handleTransformersList(Object host, Map args, Map out) {
        Map ctrl = syncExistingInstrumentation(host);
        Object instObj = ctrl.get("instrumentation");
        if (!(instObj instanceof Instrumentation)) {
            String kind = stringValOr(ctrl.get("kind"), "none");
            setErr(out, "instrumentation_required",
                    "ClassFileTransformer enumeration requires Instrumentation handle (current control_kind=" + kind + ")");
            return;
        }
        Instrumentation inst = (Instrumentation) instObj;
        ensureInstrumentModuleOpen(host, inst);
        List transformers = collectTransformers(inst);
        out.put("ok", "1");
        out.put("control_kind", "instrumentation");
        out.put("channel", stringVal(ctrl.get("channel")));
        out.put("count", String.valueOf(transformers.size()));
        out.put("transformers", transformers);
        if (isTrue(argString(args, "container_format", "0"))) {
            out.put("z", "0");
            out.put("d", utf8Bytes(buildContainerSnapshotJson(transformers, false, false)));
        }
    }

    private void handleTransformersRemove(Object host, Map args, Map out) {
        Map ctrl = syncExistingInstrumentation(host);
        Object instObj = ctrl.get("instrumentation");
        if (!(instObj instanceof Instrumentation)) {
            setErr(out, "instrumentation_required", "ClassFileTransformer removal requires Instrumentation handle");
            return;
        }
        Instrumentation inst = (Instrumentation) instObj;
        ensureInstrumentModuleOpen(host, inst);

        String reqClass = argString(args, "class_name", argString(args, "cls", "")).trim();
        String reqName = argString(args, "name", argString(args, "n", "")).trim();
        String reqHash = argString(args, "transformer_hash", argString(args, "hash", "")).trim();
        if (reqClass.length() == 0 && reqName.length() == 0 && reqHash.length() == 0) {
            setErr(out, "invalid_argument", "class_name, name, or transformer_hash is required");
            return;
        }

        List matches = findTransformerObjects(inst, reqClass, reqName, reqHash);
        if (matches.isEmpty()) {
            setErr(out, "component_not_found", "matching ClassFileTransformer not found");
            return;
        }
        int removedCount = 0;
        for (int i = 0; i < matches.size(); i++) {
            ClassFileTransformer t = (ClassFileTransformer) matches.get(i);
            if (inst.removeTransformer(t)) {
                removedCount++;
            }
        }

        List retransformed = new ArrayList();
        List retransformNames = extractStringListArg(args, "retransform_classes", "rc");
        if (!retransformNames.isEmpty()) {
            try {
                Method retM = Instrumentation.class.getMethod("retransformClasses", new Class[]{Class[].class});
                Method isModM = Instrumentation.class.getMethod("isModifiableClass", new Class[]{Class.class});
                Class[] loaded = inst.getAllLoadedClasses();
                Set wanted = new HashSet(retransformNames);
                for (int i = 0; i < loaded.length; i++) {
                    Class c = loaded[i];
                    if (c == null || !wanted.contains(c.getName())) continue;
                    try {
                        if (Boolean.TRUE.equals(isModM.invoke(inst, new Object[]{c}))) {
                            retM.invoke(inst, new Object[]{new Class[]{c}});
                            retransformed.add(c.getName());
                        }
                    } catch (Throwable ignored) {}
                }
            } catch (Throwable ignored) {}
        }

        List remaining = collectTransformers(inst);
        out.put("ok", "1");
        out.put("removed", removedCount > 0 ? "1" : "0");
        out.put("removed_count", String.valueOf(removedCount));
        out.put("retransformed_classes", retransformed);
        out.put("count", String.valueOf(remaining.size()));
        out.put("transformers", remaining);
        if (isTrue(argString(args, "container_format", "0"))) {
            out.put("z", "0");
            out.put("removed", removedCount > 0 ? "1" : "0");
            out.put("d", utf8Bytes(buildContainerSnapshotJson(remaining, true, removedCount > 0)));
        }
    }

    private void ensureInstrumentModuleOpen(Object host, Instrumentation inst) {
        if (!isJpmsActive() || inst == null) return;
        try {
            host.equals(new Object[]{"jpms_open", "java.instrument", "sun.instrument", JavaCodeExecInstrumentPlugin.class, new LinkedHashMap()});
        } catch (Throwable ignored) {}
    }

    private List collectTransformers(Instrumentation inst) {
        List out = new ArrayList();
        Set seen = new HashSet();
        collectManagerTransformers(readFieldUnsafe(inst, "mTransformerManager"), false, out, seen);
        Object retransformMgr = readFieldUnsafe(inst, "mRetransfomableTransformerManager");
        if (retransformMgr == null) retransformMgr = readFieldUnsafe(inst, "mRetransformableTransformerManager");
        collectManagerTransformers(retransformMgr, true, out, seen);
        return out;
    }

    private static void collectManagerTransformers(Object mgr, boolean retransformable, List out, Set seen) {
        if (mgr == null) return;
        Object listObj = readFieldUnsafe(mgr, "mTransformerList");
        if (listObj == null || !listObj.getClass().isArray()) return;
        int n = Array.getLength(listObj);
        for (int i = 0; i < n; i++) {
            Object info = Array.get(listObj, i);
            if (info == null) continue;
            Object t = readFieldUnsafe(info, "mTransformer");
            if (!(t instanceof ClassFileTransformer)) continue;
            Class tCls = t.getClass();
            String cn = tCls.getName();
            String hash = Integer.toHexString(System.identityHashCode(t));
            if (!seen.add(cn + "|" + hash)) continue;

            String[] origin = inspectOrigin(tCls);
            Map item = new LinkedHashMap();
            item.put("class_name", cn);
            item.put("name", simpleName(cn));
            item.put("classloader", origin[0]);
            item.put("code_source", origin[1]);
            item.put("class_on_disk", "1".equals(origin[2]) ? "1" : "0");
            item.put("class_sha256", origin[3]);
            item.put("class_size", origin[4]);
            item.put("class_major_version", origin[5]);
            item.put("retransformable", retransformable ? "1" : "0");
            item.put("transformer_hash", hash);
            item.put("can_remove", "1");
            Object prefix = readFieldUnsafe(info, "mPrefix");
            if (prefix != null && String.valueOf(prefix).length() > 0) {
                item.put("native_prefix", String.valueOf(prefix));
            }
            out.add(item);
        }
    }

    private static List findTransformerObjects(Instrumentation inst, String reqClass, String reqName, String reqHash) {
        List out = new ArrayList();
        Object retransformMgr = readFieldUnsafe(inst, "mRetransfomableTransformerManager");
        if (retransformMgr == null) retransformMgr = readFieldUnsafe(inst, "mRetransformableTransformerManager");
        Object[] mgrs = new Object[]{
            readFieldUnsafe(inst, "mTransformerManager"),
            retransformMgr
        };
        for (int m = 0; m < mgrs.length; m++) {
            Object mgr = mgrs[m];
            if (mgr == null) continue;
            Object listObj = readFieldUnsafe(mgr, "mTransformerList");
            if (listObj == null || !listObj.getClass().isArray()) continue;
            int n = Array.getLength(listObj);
            for (int i = 0; i < n; i++) {
                Object info = Array.get(listObj, i);
                if (info == null) continue;
                Object t = readFieldUnsafe(info, "mTransformer");
                if (!(t instanceof ClassFileTransformer)) continue;
                String cn = t.getClass().getName();
                String sn = simpleName(cn);
                String hash = Integer.toHexString(System.identityHashCode(t));
                if (reqHash.length() > 0 && !reqHash.equalsIgnoreCase(hash)) continue;
                if (reqClass.length() > 0 && !reqClass.equals(cn)) continue;
                if (reqName.length() > 0 && !reqName.equals(sn) && !reqName.equals(cn)) continue;
                out.add(t);
            }
        }
        return out;
    }

    private static String buildContainerSnapshotJson(List transformers, boolean includeRemoved, boolean removed) {
        StringBuilder comps = new StringBuilder(512);
        for (int i = 0; i < transformers.size(); i++) {
            if (i > 0) comps.append(',');
            Map item = (Map) transformers.get(i);
            String cn = stringVal(item.get("class_name"));
            String name = stringVal(item.get("name"));
            String cl = stringVal(item.get("classloader"));
            String cs = stringVal(item.get("code_source"));
            boolean onDisk = "1".equals(stringVal(item.get("class_on_disk")));
            String sha = stringVal(item.get("class_sha256"));
            String sz = stringValOr(item.get("class_size"), "0");
            String maj = stringValOr(item.get("class_major_version"), "0");
            boolean retransformable = "1".equals(stringVal(item.get("retransformable")));
            String hash = stringVal(item.get("transformer_hash"));

            comps.append("{\"type\":\"transformer\",\"context_path\":\"/\",\"scope\":\"jvm\"")
                    .append(",\"name\":").append(js(name))
                    .append(",\"class_name\":").append(js(cn))
                    .append(",\"instance_class\":").append(js(cn))
                    .append(",\"order\":").append(i)
                    .append(",\"init_params\":{\"retransformable\":").append(js(retransformable ? "true" : "false"))
                    .append(",\"transformer_hash\":").append(js(hash))
                    .append(",\"can_remove\":\"true\"}")
                    .append(",\"load_on_startup\":-1,\"async_supported\":false,\"declared\":false,\"is_basic\":false");
            if (cl.length() > 0) comps.append(",\"class_loader\":").append(js(cl));
            if (cs.length() > 0) comps.append(",\"code_source\":").append(js(cs));
            comps.append(",\"class_on_disk\":").append(onDisk).append(",\"active_endpoint\":false");
            if (sha.length() > 0) comps.append(",\"class_sha256\":").append(js(sha));
            if (!"0".equals(sz)) comps.append(",\"class_size\":").append(sz);
            if (!"0".equals(maj)) comps.append(",\"class_major_version\":").append(maj);
            comps.append('}');
        }
        String jvmVer = System.getProperty("java.vm.name", "JVM") + " " + System.getProperty("java.version", "");
        StringBuilder sb = new StringBuilder(comps.length() + 256);
        sb.append("{\"container_type\":\"agent\",\"server_info\":").append(js(jvmVer.trim()));
        if (includeRemoved) sb.append(",\"removed\":").append(removed);
        sb.append(",\"contexts\":[");
        if (!transformers.isEmpty()) {
            sb.append("{\"path\":\"/\",\"doc_base\":\"\",\"state\":\"ACTIVE\",\"display_name\":\"JVM Instrumentation\"}");
        }
        sb.append("],\"components\":[").append(comps).append("]}");
        return sb.toString();
    }

    // ==================== Live HotSwap (redefineClasses / JVMTI RedefineClasses) ====================

    private void handleHotSwap(Object host, Map args, Map out) {
        String className = argString(args, "class_name", "").trim();
        String loaderId = argString(args, "loader_id", "").trim();
        if (className.length() == 0) {
            setErr(out, "invalid_argument", "class_name is required for hotswap");
            return;
        }
        byte[] newBytes = null;
        String uploadId = argString(args, "upload_id", "").trim();
        if (uploadId.length() > 0) {
            Object[] holder = new Object[1];
            host.equals(new Object[]{"take_upload", uploadId, holder});
            if (holder[0] instanceof byte[]) newBytes = (byte[]) holder[0];
            if (newBytes == null || newBytes.length == 0) {
                setErr(out, "handle_not_found", "upload session not found or expired: " + uploadId);
                return;
            }
        } else if (args.get("class_bytes") instanceof byte[]) {
            newBytes = (byte[]) args.get("class_bytes");
        } else {
            String b64 = argString(args, "class_bytes_b64", "").trim();
            if (b64.length() > 0) newBytes = decodeBase64(b64);
        }
        if (newBytes == null || newBytes.length < 8
                || newBytes[0] != (byte) 0xCA || newBytes[1] != (byte) 0xFE
                || newBytes[2] != (byte) 0xBA || newBytes[3] != (byte) 0xBE) {
            setErr(out, "invalid_class_bytes", "valid JVM .class bytes (0xCAFEBABE) are required");
            return;
        }

        Map ctrl = syncExistingInstrumentation(host);
        Object instObj = ctrl.get("instrumentation");
        long jvmtiPtr = ctrl.get("jvmti_env_ptr") instanceof Number ? ((Number) ctrl.get("jvmti_env_ptr")).longValue() : 0L;
        if (!(instObj instanceof Instrumentation) && jvmtiPtr == 0L) {
            setErr(out, "capability_unavailable", "runtime control is not initialized; run bootstrap first");
            return;
        }

        Class targetCls = resolveLoadedTargetClass(host, instObj instanceof Instrumentation ? (Instrumentation) instObj : null, className, loaderId);
        if (targetCls == null) {
            setErr(out, "class_not_found", "loaded target class not found: " + className);
            return;
        }

        if (instObj instanceof Instrumentation) {
            Instrumentation inst = (Instrumentation) instObj;
            try {
                if (!inst.isRedefineClassesSupported()) {
                    setErr(out, "capability_unavailable", "Instrumentation.isRedefineClassesSupported() is false");
                    return;
                }
                Method isMod = Instrumentation.class.getMethod("isModifiableClass", new Class[]{Class.class});
                if (!Boolean.TRUE.equals(isMod.invoke(inst, new Object[]{targetCls}))) {
                    setErr(out, "class_not_modifiable", "target class is not modifiable: " + className);
                    return;
                }
                ClassDefinition def = new ClassDefinition(targetCls, newBytes);
                inst.redefineClasses(new ClassDefinition[]{def});
                out.put("ok", "1");
                out.put("channel", "instrumentation");
                out.put("class_name", targetCls.getName());
                out.put("loader_id", computeLoaderId(targetCls.getClassLoader()));
                out.put("bytes_len", String.valueOf(newBytes.length));
                out.put("sha256", sha256Hex(newBytes));
                return;
            } catch (Throwable t) {
                Throwable cause = unwrap(t);
                if (cause instanceof UnsupportedOperationException) {
                    setErr(out, "hotswap_unsupported_change",
                            "redefineClasses rejected structural change: " + String.valueOf(cause.getMessage()));
                    return;
                }
                if (cause instanceof VerifyError || cause instanceof ClassFormatError || cause instanceof LinkageError) {
                    setErr(out, "class_verify_error",
                            cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
                    return;
                }
                setErr(out, "hotswap_failed", cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
                return;
            }
        }

        redefineViaJvmti(targetCls, newBytes, out);
    }

    private static Class resolveLoadedTargetClass(Object host, Instrumentation inst, String className, String wantLoaderId) {
        if (inst != null) {
            Class[] loaded = inst.getAllLoadedClasses();
            Class fallback = null;
            for (int i = 0; i < loaded.length; i++) {
                Class c = loaded[i];
                if (c == null || !className.equals(c.getName())) continue;
                if (wantLoaderId.length() == 0) return c;
                if (wantLoaderId.equals(computeLoaderId(c.getClassLoader()))) return c;
                if (fallback == null) fallback = c;
            }
            if (wantLoaderId.length() == 0 && fallback != null) return fallback;
        }
        List loaders = collectLoaders();
        if (host != null) {
            List jarLoaders = new ArrayList();
            try {
                if (host.equals(new Object[]{"list_jar_loaders", jarLoaders})) {
                    for (int i = 0; i < jarLoaders.size(); i++) {
                        Object[] row = (Object[]) jarLoaders.get(i);
                        if (row != null && row.length >= 5 && row[4] instanceof ClassLoader && !loaders.contains(row[4])) {
                            loaders.add(row[4]);
                        }
                    }
                }
            } catch (Throwable ignored) {}
        }
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader cl = (ClassLoader) loaders.get(i);
            if (wantLoaderId.length() > 0 && !wantLoaderId.equals(computeLoaderId(cl))) continue;
            Class c = findLoadedClass(cl, className);
            if (c != null) return c;
        }
        if (wantLoaderId.length() == 0 || "bootstrap@0:0".equals(wantLoaderId)) {
            try { return Class.forName(className, false, null); } catch (Throwable ignored) {}
        }
        return null;
    }

    private static Class findLoadedClass(ClassLoader cl, String name) {
        if (cl == null) return null;
        try {
            Method m = ClassLoader.class.getDeclaredMethod("findLoadedClass", new Class[]{String.class});
            try {
                m.setAccessible(true);
                Object res = m.invoke(cl, new Object[]{name});
                if (res instanceof Class) return (Class) res;
            } catch (Throwable jpmsBlocked) {
                try {
                    Class uCls = Class.forName("sun.misc.Unsafe", false, null);
                    Field uf = uCls.getDeclaredField("theUnsafe");
                    uf.setAccessible(true);
                    Object u = uf.get(null);
                    Method baseM = uCls.getMethod("staticFieldBase", new Class[]{Field.class});
                    Method offM = uCls.getMethod("staticFieldOffset", new Class[]{Field.class});
                    Method getObjM = uCls.getMethod("getObject", new Class[]{Object.class, Long.TYPE});
                    Class lookupCls = Class.forName("java.lang.invoke.MethodHandles$Lookup", false, null);
                    Field implF = lookupCls.getDeclaredField("IMPL_LOOKUP");
                    Object lookup = getObjM.invoke(u, new Object[]{baseM.invoke(u, new Object[]{implF}), offM.invoke(u, new Object[]{implF})});
                    Class mtCls = Class.forName("java.lang.invoke.MethodType", false, null);
                    Object mt = mtCls.getMethod("methodType", new Class[]{Class.class, Class[].class})
                            .invoke(null, new Object[]{Class.class, new Class[]{String.class}});
                    Object mh = lookupCls.getMethod("findVirtual", new Class[]{Class.class, String.class, mtCls})
                            .invoke(lookup, new Object[]{ClassLoader.class, "findLoadedClass", mt});
                    Object res = Class.forName("java.lang.invoke.MethodHandle", false, null)
                            .getMethod("invokeWithArguments", new Class[]{Object[].class})
                            .invoke(mh, new Object[]{new Object[]{cl, name}});
                    if (res instanceof Class) return (Class) res;
                } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}
        return null;
    }

    // ==================== Minimal Self-Injecting Agent JAR Generator ====================

    private static byte[] buildAgentJarBytes(String shimFqcn, byte[] shimClassBytes) throws IOException {
        ByteArrayOutputStream bos = new ByteArrayOutputStream(2048);
        ZipOutputStream zos = new ZipOutputStream(bos);
        String manifest = "Manifest-Version: 1.0\r\n"
                + "Agent-Class: " + shimFqcn + "\r\n"
                + "Premain-Class: " + shimFqcn + "\r\n"
                + "Can-Redefine-Classes: true\r\n"
                + "Can-Retransform-Classes: true\r\n"
                + "Can-Set-Native-Method-Prefix: true\r\n\r\n";
        zos.putNextEntry(new ZipEntry("META-INF/MANIFEST.MF"));
        zos.write(manifest.getBytes("UTF-8"));
        zos.closeEntry();

        zos.putNextEntry(new ZipEntry(shimFqcn.replace('.', '/') + ".class"));
        zos.write(shimClassBytes);
        zos.closeEntry();
        zos.close();
        return bos.toByteArray();
    }

    private static byte[] buildAgentShimClassBytes(String internalName) throws IOException {
        ByteArrayOutputStream cpBuf = new ByteArrayOutputStream();
        DataOutputStream cp = new DataOutputStream(cpBuf);
        int next = 1;
        int uClass = next++; cpUtf8(cp, internalName);
        int cClass = next++; cpClass(cp, uClass);
        int uSuper = next++; cpUtf8(cp, "java/lang/Object");
        int cSuper = next++; cpClass(cp, uSuper);
        int uInit = next++; cpUtf8(cp, "<init>");
        int uVoidDesc = next++; cpUtf8(cp, "()V");
        int ntSuperInit = next++; cpNameAndType(cp, uInit, uVoidDesc);
        int mrSuperInit = next++; cpMethodref(cp, cSuper, ntSuperInit);
        int uCode = next++; cpUtf8(cp, "Code");
        int uInst = next++; cpUtf8(cp, "inst");
        int uObjDesc = next++; cpUtf8(cp, "Ljava/lang/Object;");
        int ntInst = next++; cpNameAndType(cp, uInst, uObjDesc);
        int frInst = next++; cpFieldref(cp, cClass, ntInst);
        int uAgentMain = next++; cpUtf8(cp, "agentmain");
        int uPremain = next++; cpUtf8(cp, "premain");
        int uAgentDesc = next++; cpUtf8(cp, "(Ljava/lang/String;Ljava/lang/instrument/Instrumentation;)V");

        byte[] ctorCode = new byte[]{(byte) 0x2a, (byte) 0xb7, (byte) (mrSuperInit >>> 8), (byte) mrSuperInit, (byte) 0xb1};
        byte[] hookCode = new byte[]{(byte) 0x2b, (byte) 0xb3, (byte) (frInst >>> 8), (byte) frInst, (byte) 0xb1};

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
        out.writeShort(1); // fields: public static volatile Object inst;
        out.writeShort(0x0049); // ACC_PUBLIC | ACC_STATIC | ACC_VOLATILE
        out.writeShort(uInst);
        out.writeShort(uObjDesc);
        out.writeShort(0);
        out.writeShort(3); // methods: <init>, agentmain, premain
        out.writeShort(0x0001); out.writeShort(uInit); out.writeShort(uVoidDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 1, 1, ctorCode);
        out.writeShort(0x0009); out.writeShort(uAgentMain); out.writeShort(uAgentDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 1, 2, hookCode);
        out.writeShort(0x0009); out.writeShort(uPremain); out.writeShort(uAgentDesc); out.writeShort(1);
        writeCodeAttr(out, uCode, 1, 2, hookCode);
        out.writeShort(0);
        out.flush();
        return outBuf.toByteArray();
    }

    private static void writeCodeAttr(DataOutputStream out, int codeIdx, int maxStack, int maxLocals, byte[] code) throws IOException {
        out.writeShort(codeIdx);
        out.writeInt(12 + code.length);
        out.writeShort(maxStack);
        out.writeShort(maxLocals);
        out.writeInt(code.length);
        out.write(code);
        out.writeShort(0);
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

    // ==================== General Helpers ====================

    private static Object readFieldUnsafe(Object target, String name) {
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
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String[] inspectOrigin(Class cls) {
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
        }
        String sha = "";
        int sz = 0;
        int maj = 0;
        if (resUrl != null) {
            InputStream in = null;
            try {
                in = resUrl.openStream();
                MessageDigest md = MessageDigest.getInstance("SHA-256");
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
                sha = hexEncode(md.digest());
            } catch (Throwable ignored) {
            } finally {
                if (in != null) { try { in.close(); } catch (Throwable ignored) {} }
            }
        }
        return new String[]{loader, csStr, resUrl != null ? "1" : "0", sha, Integer.toString(sz), Integer.toString(maj)};
    }

    private static List collectLoaders() {
        List out = new ArrayList();
        addLoader(ClassLoader.getSystemClassLoader(), out);
        addLoader(Thread.currentThread().getContextClassLoader(), out);
        addLoader(JavaCodeExecInstrumentPlugin.class.getClassLoader(), out);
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
            ClassLoader p = safeParent(cl);
            if (p != null && !out.contains(p)) out.add(p);
            ClassLoader d = cl.getClass().getClassLoader();
            if (d != null && !out.contains(d)) out.add(d);
        }
    }

    private static ClassLoader safeParent(ClassLoader cl) {
        if (cl == null) return null;
        try { return cl.getParent(); } catch (Throwable ignored) { return null; }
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

    private static String computeLoaderId(ClassLoader cl) {
        if (cl == null) return "bootstrap@0:0";
        int hash = System.identityHashCode(cl);
        ClassLoader p = safeParent(cl);
        int pHash = p != null ? System.identityHashCode(p) : 0;
        return cl.getClass().getName() + "@" + Integer.toHexString(hash) + ":" + Integer.toHexString(pHash);
    }

    private static boolean isVirtualMachineLoadable() {
        try {
            Class.forName("com.sun.tools.attach.VirtualMachine", false, ClassLoader.getSystemClassLoader());
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String findToolsJarPath() {
        String javaHome = System.getProperty("java.home", "");
        if (javaHome.length() == 0) return "";
        File[] candidates = new File[]{
            new File(javaHome, "../lib/tools.jar"),
            new File(javaHome, "lib/tools.jar")
        };
        for (int i = 0; i < candidates.length; i++) {
            try {
                if (candidates[i].isFile()) return candidates[i].getCanonicalPath();
            } catch (Throwable ignored) {}
        }
        return "";
    }

    private static boolean isJpmsActive() {
        try {
            Class.class.getMethod("getModule", new Class[0]);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static int detectJvmFeatureVersion() {
        String v = System.getProperty("java.version", "1.8");
        if (v.startsWith("1.")) {
            int dot = v.indexOf('.', 2);
            String minor = dot > 0 ? v.substring(2, dot) : v.substring(2);
            try { return Integer.parseInt(minor.trim()); } catch (Throwable ignored) { return 8; }
        }
        int end = 0;
        while (end < v.length() && Character.isDigit(v.charAt(end))) end++;
        if (end > 0) {
            try { return Integer.parseInt(v.substring(0, end)); } catch (Throwable ignored) {}
        }
        return 8;
    }

    private static String detectPid() {
        try {
            Class ph = Class.forName("java.lang.ProcessHandle");
            Object handle = ph.getMethod("current", new Class[0]).invoke(null, new Object[0]);
            Object v = ph.getMethod("pid", new Class[0]).invoke(handle, new Object[0]);
            if (v != null) return String.valueOf(v);
        } catch (Throwable ignored) {}
        try {
            String name = ManagementFactory.getRuntimeMXBean().getName();
            if (name != null) {
                int at = name.indexOf('@');
                if (at > 0) return name.substring(0, at);
                return name;
            }
        } catch (Throwable ignored) {}
        return "";
    }

    private static String detectBits(String osArch) {
        String prop = System.getProperty("sun.arch.data.model", "").trim();
        if ("32".equals(prop) || "64".equals(prop)) return prop;
        String lower = osArch == null ? "" : osArch.toLowerCase();
        return lower.indexOf("64") >= 0 ? "64" : "32";
    }

    private static File resolveBootstrapStagingDir(String explicitPath, String allowedRootsRaw) {
        boolean restricted = hasAllowedRoots(allowedRootsRaw);
        List candidates = new ArrayList();
        if (explicitPath != null && explicitPath.length() > 0) {
            String canon = restricted ? canonicalizeWithinAllowedRoots(explicitPath, allowedRootsRaw) : canonicalizePath(explicitPath);
            if (restricted && canon == null) return null;
            candidates.add(new File(canon != null ? canon : explicitPath));
        }
        if (restricted) {
            String[] lines = allowedRootsRaw.split("\\r?\\n");
            for (int i = 0; i < lines.length; i++) {
                String line = lines[i].trim();
                if (line.length() == 0) continue;
                String canonRoot = canonicalizePath(line);
                if (canonRoot != null) candidates.add(new File(canonRoot));
            }
        } else {
            String tmp = System.getProperty("java.io.tmpdir", "");
            if (tmp.trim().length() > 0) candidates.add(new File(tmp.trim()));
            String wd = System.getProperty("user.dir", "");
            if (wd.trim().length() > 0) candidates.add(new File(wd.trim()));
        }
        for (int i = 0; i < candidates.size(); i++) {
            File f = (File) candidates.get(i);
            if (f.isDirectory() && f.canWrite()) return f;
        }
        return null;
    }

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
                && (s.charAt(2) == '\\' || s.charAt(2) == '/')) return true;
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
        try { return f.getCanonicalPath(); } catch (Throwable ignored) { return null; }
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
                try { return trimTrailingPathSep(f.getCanonicalPath()); } catch (Throwable t) { return null; }
            }
            if (name != null && name.length() > 0) tail.add(0, name);
            cur = parent;
            String ancReal = tryRealOrCanonicalExisting(cur);
            if (ancReal != null) {
                File reb = new File(ancReal);
                for (int i = 0; i < tail.size(); i++) reb = new File(reb, (String) tail.get(i));
                try { return trimTrailingPathSep(reb.getCanonicalPath()); } catch (Throwable t) { return null; }
            }
            if (nioIsSymbolicLink(cur)) return null;
        }
    }

    private static String trimTrailingPathSep(String p) {
        if (p == null || p.length() == 0) return p;
        while (p.length() > 1 && (p.endsWith("/") || p.endsWith("\\"))) {
            if (p.length() == 3 && Character.isLetter(p.charAt(0)) && p.charAt(1) == ':') break;
            if (p.length() == 2 && p.charAt(0) == '\\' && p.charAt(1) == '\\') break;
            p = p.substring(0, p.length() - 1);
        }
        return p;
    }

    private static boolean pathWithinRoot(String canonTarget, String canonRoot) {
        if (canonTarget == null || canonRoot == null || canonTarget.length() == 0 || canonRoot.length() == 0) return false;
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
        if (hasAllowedRoots(allowedRootsRaw) && !isExplicitAbsolutePath(rawPath)) return null;
        String canonTarget = canonicalizePath(rawPath);
        if (canonTarget == null) return null;
        if (!hasAllowedRoots(allowedRootsRaw)) return canonTarget;
        String[] lines = allowedRootsRaw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i].trim();
            if (line.length() == 0) continue;
            String canonRoot = canonicalizePath(line);
            if (canonRoot == null) continue;
            if (pathWithinRoot(canonTarget, canonRoot)) return canonTarget;
        }
        return null;
    }

    private static List extractStringListArg(Map args, String key1, String key2) {
        List out = new ArrayList();
        Object raw = args.get(key1);
        if (raw == null && key2 != null) raw = args.get(key2);
        if (raw == null) return out;
        if (raw instanceof List) {
            List l = (List) raw;
            for (int i = 0; i < l.size(); i++) {
                String s = stringVal(l.get(i)).trim();
                if (s.length() > 0 && !out.contains(s)) out.add(s);
            }
            return out;
        }
        String csv = stringVal(raw);
        if (csv.length() > 0) {
            String[] parts = csv.split("[,\\r\\n]+");
            for (int i = 0; i < parts.length; i++) {
                String s = parts[i].trim();
                if (s.length() > 0 && !out.contains(s)) out.add(s);
            }
        }
        return out;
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

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }

    private static String simpleName(String s) { int d = s.lastIndexOf('.'); return d >= 0 ? s.substring(d + 1) : s; }
    private static String joinCsv(List list) {
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(stringVal(list.get(i)));
        }
        return sb.toString();
    }
    private static Throwable unwrap(Throwable t) {
        Throwable cur = t;
        while (cur.getCause() != null && cur.getCause() != cur) cur = cur.getCause();
        return cur;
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
    private static boolean isTrue(String s) { return "1".equals(s) || "true".equalsIgnoreCase(s); }
    private static String stringVal(Object v) {
        if (v == null) return "";
        if (v instanceof byte[]) {
            try { return new String((byte[]) v, "UTF-8"); } catch (Throwable t) { return new String((byte[]) v); }
        }
        return String.valueOf(v);
    }
    private static String stringValOr(Object v, String def) {
        String s = stringVal(v);
        return s.length() > 0 ? s : def;
    }
    private static String argString(Map args, String key, String def) {
        if (args == null) return def;
        Object v = args.get(key);
        return v == null ? def : stringVal(v);
    }
    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }
}
