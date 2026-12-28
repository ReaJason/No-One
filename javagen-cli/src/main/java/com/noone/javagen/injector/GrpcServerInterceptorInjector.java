package com.noone.javagen.injector;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.lang.reflect.Proxy;
import java.lang.invoke.MethodHandles;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Base64;
import java.util.Collection;
import java.util.Collections;
import java.util.HashMap;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.zip.GZIPInputStream;

public class GrpcServerInterceptorInjector implements InvocationHandler {

    private static String msg = "";
    private static boolean ok = false;

    private Object shell;
    private Object delegateHandler;
    private Object delegateListener;
    private Class<?> listenerBridgeClass;
    private Method closeMethod;
    private Method sendHeadersMethod;
    private Method sendMessageMethod;
    private Method requestMethod;
    private Object statusOk;
    private Class<?> metadataClass;
    private Method metadataKeysMethod;
    private Method metadataGetMethod;
    private Class<?> asciiKeyClass;
    private Method asciiKeyOfMethod;
    private Object responseMarshaller;
    private Method responseParseMethod;

    public String getClassName() {
        return "{{className}}";
    }

    public String getBase64String() throws IOException {
        return "{{base64Str}}";
    }

    public String getUrlPattern() {
        return "{{urlPattern}}";
    }

    public GrpcServerInterceptorInjector() {
        if (ok) {
            return;
        }
        try {
            msg = inject() ? "[*] grpc server interceptor ready" : "[-] no active grpc ServerImpl found";
        } catch (Throwable t) {
            msg = "[-] grpc inject failed: " + t.getClass().getName() + ": " + t.getMessage();
        }
        ok = true;
    }

    private GrpcServerInterceptorInjector(Object shell, Object delegateHandler, Class<?> listenerBridgeClass,
                                          ClassLoader cl, Object responseMarshaller, Method responseParseMethod) {
        this.shell = shell;
        this.delegateHandler = delegateHandler;
        this.listenerBridgeClass = listenerBridgeClass;
        this.responseMarshaller = responseMarshaller;
        this.responseParseMethod = responseParseMethod;
        initGrpcReflection(cl);
    }

    private GrpcServerInterceptorInjector(Object delegateListener) {
        this.delegateListener = delegateListener;
    }

    private void initGrpcReflection(ClassLoader cl) {
        try {
            Class<?> callCls = Class.forName("io.grpc.ServerCall", false, cl);
            metadataClass = Class.forName("io.grpc.Metadata", false, cl);
            Class<?> statusCls = Class.forName("io.grpc.Status", false, cl);
            statusOk = statusCls.getField("OK").get(null);
            closeMethod = callCls.getMethod("close", new Class[]{statusCls, metadataClass});
            sendHeadersMethod = callCls.getMethod("sendHeaders", new Class[]{metadataClass});
            sendMessageMethod = callCls.getMethod("sendMessage", new Class[]{Object.class});
            requestMethod = callCls.getMethod("request", new Class[]{Integer.TYPE});
            metadataKeysMethod = metadataClass.getMethod("keys", new Class[0]);
            Class<?> keyCls = Class.forName("io.grpc.Metadata$Key", false, cl);
            metadataGetMethod = metadataClass.getMethod("get", new Class[]{keyCls});
            asciiKeyClass = keyCls;
            asciiKeyOfMethod = keyCls.getMethod("of", new Class[]{String.class,
                    Class.forName("io.grpc.Metadata$AsciiMarshaller", false, cl)});
        } catch (Throwable ignored) {
        }
    }

    private Object activeCall;
    private Map<String, String> activeHeaders;
    private List<byte[]> pendingRaws;
    private List<Boolean> pendingStreamMessages;
    private boolean headersSent;
    private boolean closed;
    private boolean cancelled;

    public String toString() {
        return msg;
    }

    @Override
    public Object invoke(Object proxy, Method method, Object[] args) throws Throwable {
        if (method == null && args != null && args.length >= 1 && args[0] instanceof String) {
            return handleListenerEvent((String) args[0], args.length >= 2 ? args[1] : null);
        }
        if (method != null) {
            String name = method.getName();
            if ("equals".equals(name) && args != null && args.length == 1) {
                return Boolean.valueOf(proxy == args[0]);
            }
            if ("hashCode".equals(name) && (args == null || args.length == 0)) {
                return Integer.valueOf(System.identityHashCode(proxy));
            }
            if ("toString".equals(name) && (args == null || args.length == 0)) {
                return "GrpcServerInterceptor[" + getClassName() + "]";
            }
            if ("startCall".equals(name) && args != null && args.length == 2) {
                Object call = args[0];
                Object metadata = args[1];
                Map<String, String> headersMap = extractMetadata(metadata);
                boolean matched = shell != null && shell.equals(new Object[]{"grpc_match", headersMap, null, null});
                if (!matched) {
                    if (delegateHandler == null) {
                        return null;
                    }
                    Object delegateResult = forwardInvoke(method, delegateHandler, args);
                    return wrapListener(delegateResult, call.getClass().getClassLoader());
                }
                GrpcServerInterceptorInjector dispatcher = new GrpcServerInterceptorInjector(
                        shell, null, listenerBridgeClass, call.getClass().getClassLoader(),
                        responseMarshaller, responseParseMethod);
                dispatcher.activeCall = call;
                dispatcher.activeHeaders = headersMap;
                dispatcher.requestMore();
                return dispatcher.newListenerBridge();
            }
        }
        if (delegateHandler != null && method != null) {
            return forwardInvoke(method, delegateHandler, args);
        }
        return null;
    }

    private Object handleListenerEvent(String event, Object payload) throws Throwable {
        if (delegateListener != null) {
            return forwardListenerEvent(event, payload);
        }
        if ("onMessage".equals(event)) {
            if (!cancelled && !closed) {
                if (pendingRaws == null) {
                    pendingRaws = new ArrayList<byte[]>();
                    pendingStreamMessages = new ArrayList<Boolean>();
                }
                pendingRaws.add(extractRawBytes(payload));
                pendingStreamMessages.add(Boolean.valueOf(payload instanceof InputStream));
                if (isBidiStream()) {
                    processPendingMessages();
                } else {
                    requestMore();
                }
            }
        } else if ("onHalfClose".equals(event)) {
            if (!cancelled && !closed) {
                processPendingMessages();
                closeOk();
            }
        } else if ("onCancel".equals(event)) {
            cancelled = true;
            closed = true;
            pendingRaws = null;
            pendingStreamMessages = null;
        } else if ("onComplete".equals(event)) {
            closed = true;
            pendingRaws = null;
            pendingStreamMessages = null;
        } else if ("onReady".equals(event)) {
            if (!cancelled && !closed && !isBidiStream()) {
                requestMore();
            }
        }
        return Boolean.TRUE;
    }

    private Object newListenerBridge() throws Exception {
        Object listener = listenerBridgeClass.newInstance();
        listenerBridgeClass.getField("handler").set(listener, this);
        return listener;
    }

    private Object wrapListener(Object delegate, ClassLoader cl) throws Exception {
        if (delegate == null || listenerBridgeClass == null) {
            return delegate;
        }
        Object listener = listenerBridgeClass.newInstance();
        listenerBridgeClass.getField("handler").set(listener, new GrpcServerInterceptorInjector(delegate));
        return listener;
    }

    private Object forwardListenerEvent(String event, Object payload) throws Throwable {
        Method[] methods = delegateListener.getClass().getMethods();
        Method matched = null;
        for (int i = 0; i < methods.length; i++) {
            Method candidate = methods[i];
            if (!event.equals(candidate.getName())) {
                continue;
            }
            Class<?>[] params = candidate.getParameterTypes();
            if (params.length == 0) {
                if (payload == null) {
                    matched = candidate;
                    break;
                }
            } else if (params.length == 1 && payload != null
                    && params[0].isAssignableFrom(payload.getClass())) {
                matched = candidate;
                if (params[0].equals(payload.getClass())) {
                    break;
                }
            }
        }
        if (matched == null) {
            return null;
        }
        try {
            matched.setAccessible(true);
        } catch (Throwable ignored) {
        }
        if (matched.getParameterTypes().length == 0) {
            return forwardInvoke(matched, delegateListener, new Object[0]);
        }
        return forwardInvoke(matched, delegateListener, new Object[]{payload});
    }

    private boolean isBidiStream() {
        if (activeCall == null) {
            return false;
        }
        try {
            Object descriptor = activeCall.getClass().getMethod("getMethodDescriptor", new Class[0])
                    .invoke(activeCall, new Object[0]);
            Object type = descriptor.getClass().getMethod("getType", new Class[0])
                    .invoke(descriptor, new Object[0]);
            return "BIDI_STREAMING".equals(String.valueOf(type));
        } catch (Throwable ignored) {
            return false;
        }
    }

    private void requestMore() {
        if (requestMethod == null || activeCall == null || cancelled || closed) {
            return;
        }
        try {
            requestMethod.invoke(activeCall, new Object[]{Integer.valueOf(1)});
        } catch (Throwable ignored) {
        }
    }

    private void processPendingMessages() throws Throwable {
        if (pendingRaws == null || pendingRaws.isEmpty() || shell == null || activeCall == null) {
            return;
        }
        List<byte[]> raws = pendingRaws;
        List<Boolean> streams = pendingStreamMessages;
        pendingRaws = null;
        pendingStreamMessages = null;
        for (int i = 0; i < raws.size(); i++) {
            byte[] raw = raws.get(i);
            if (raw == null || cancelled || closed) {
                continue;
            }
            Object[] out = new Object[1];
            if (!shell.equals(new Object[]{"grpc_call", activeHeaders, raw, out})
                    || !(out[0] instanceof byte[])) {
                continue;
            }
            byte[] responseBytes = (byte[]) out[0];
            Object response = toResponseMessage(responseBytes,
                    streams != null && i < streams.size() && streams.get(i).booleanValue());
            ensureHeadersSent();
            sendMessageMethod.invoke(activeCall, new Object[]{response});
        }
    }

    private Object toResponseMessage(byte[] responseBytes, boolean streamRequest) {
        if (responseMarshaller != null && responseParseMethod != null) {
            try {
                Object parsed = responseParseMethod.invoke(responseMarshaller,
                        new Object[]{new ByteArrayInputStream(responseBytes)});
                if (parsed != null) {
                    return parsed;
                }
            } catch (Throwable ignored) {
            }
        }
        return streamRequest ? (Object) new ByteArrayInputStream(responseBytes) : responseBytes;
    }

    private void ensureHeadersSent() throws Exception {
        if (headersSent || cancelled || closed || metadataClass == null || sendHeadersMethod == null) {
            return;
        }
        sendHeadersMethod.invoke(activeCall, new Object[]{metadataClass.newInstance()});
        headersSent = true;
    }

    private void closeOk() throws Exception {
        if (closed || cancelled || metadataClass == null || closeMethod == null) {
            return;
        }
        ensureHeadersSent();
        closeMethod.invoke(activeCall, new Object[]{statusOk, metadataClass.newInstance()});
        closed = true;
    }

    private static byte[] extractRawBytes(Object msgObj) {
        if (msgObj instanceof byte[]) {
            return (byte[]) msgObj;
        }
        if (msgObj instanceof ByteArrayInputStream) {
            ByteArrayInputStream in = (ByteArrayInputStream) msgObj;
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[1024];
            int n;
            while ((n = in.read(buf, 0, buf.length)) >= 0) {
                out.write(buf, 0, n);
            }
            return out.toByteArray();
        }
        if (msgObj != null) {
            try {
                Method toByteArray = msgObj.getClass().getMethod("toByteArray", new Class[0]);
                Object res = toByteArray.invoke(msgObj, new Object[0]);
                if (res instanceof byte[]) return (byte[]) res;
            } catch (Throwable ignored) {
            }
        }
        return null;
    }

    public boolean inject() throws Exception {
        ClassLoader cl = findGrpcClassLoader();
        if (cl == null) {
            return false;
        }
        Object shellInstance = loadShell(cl);
        Class<?> listenerBridge = ensureListenerBridgeClass(cl);
        boolean injected = false;

        List<Object> servers = collectGrpcServers(cl);
        for (int i = 0; i < servers.size(); i++) {
            Object server = servers.get(i);
            if (wrapServerRegistry(server, cl, shellInstance, listenerBridge)) {
                injected = true;
            }
        }
        return injected;
    }

    @SuppressWarnings({"unchecked", "rawtypes"})
    private boolean wrapServerRegistry(Object server, ClassLoader cl, Object shellInstance, Class<?> listenerBridge) {
        boolean wrapped = false;
        try {
            Class<?> handlerIface = Class.forName("io.grpc.ServerCallHandler", false, cl);
            Class<?> smdCls = Class.forName("io.grpc.ServerMethodDefinition", false, cl);
            Class<?> marshallerIface = Class.forName("io.grpc.MethodDescriptor$Marshaller", false, cl);
            Method parseMethod = marshallerIface.getMethod("parse", new Class[]{InputStream.class});
            Method withHandler = smdCls.getMethod("withServerCallHandler", new Class[]{handlerIface});
            Method getCallHandler = smdCls.getMethod("getServerCallHandler", new Class[0]);
            Method getMethodDescriptor = smdCls.getMethod("getMethodDescriptor", new Class[0]);

            for (String regFieldName : new String[]{"registry", "fallbackRegistry"}) {
                Object reg = getFieldValue(server, regFieldName);
                if (reg == null) continue;
                Field methodsField = findField(reg.getClass(), "methods");
                if (methodsField == null) continue;
                methodsField.setAccessible(true);
                Object methodsObj = methodsField.get(reg);
                if (!(methodsObj instanceof Map)) continue;
                Map<?, ?> oldMethods = (Map<?, ?>) methodsObj;
                Map newMethods = new HashMap();
                Iterator<? extends Map.Entry<?, ?>> it = oldMethods.entrySet().iterator();
                while (it.hasNext()) {
                    Map.Entry<?, ?> e = it.next();
                    Object smd = e.getValue();
                    Object origHandler = getCallHandler.invoke(smd, new Object[0]);
                    if (Proxy.isProxyClass(origHandler.getClass())
                            && Proxy.getInvocationHandler(origHandler) instanceof GrpcServerInterceptorInjector) {
                        newMethods.put(e.getKey(), smd);
                        wrapped = true;
                        continue;
                    }
                    Object responseMarshaller = null;
                    try {
                        Object descriptor = getMethodDescriptor.invoke(smd, new Object[0]);
                        responseMarshaller = descriptor.getClass().getMethod("getResponseMarshaller", new Class[0])
                                .invoke(descriptor, new Object[0]);
                    } catch (Throwable ignored) {
                    }
                    Object proxyHandler = Proxy.newProxyInstance(cl, new Class[]{handlerIface},
                            new GrpcServerInterceptorInjector(
                                    shellInstance, origHandler, listenerBridge, cl,
                                    responseMarshaller, parseMethod));
                    Object wrappedSmd = withHandler.invoke(smd, new Object[]{proxyHandler});
                    newMethods.put(e.getKey(), wrappedSmd);
                    wrapped = true;
                }
                try {
                    ((Map) methodsObj).putAll(newMethods);
                } catch (Throwable ignored) {
                    setFieldValue(reg, methodsField, newMethods);
                }
            }
        } catch (Throwable ignored) {
        }
        return wrapped;
    }

    private Map<String, String> extractMetadata(Object metadata) {
        Map<String, String> map = new LinkedHashMap<String, String>();
        if (metadata == null || metadataKeysMethod == null) return map;
        try {
            Object keysObj = metadataKeysMethod.invoke(metadata, new Object[0]);
            Object asciiMarshaller = metadataClass.getField("ASCII_STRING_MARSHALLER").get(null);
            if (keysObj instanceof Collection) {
                Iterator<?> it = ((Collection<?>) keysObj).iterator();
                while (it.hasNext()) {
                    String k = String.valueOf(it.next());
                    if (k.endsWith("-bin")) continue;
                    Object keyObj = asciiKeyOfMethod.invoke(null, new Object[]{k, asciiMarshaller});
                    Object val = metadataGetMethod.invoke(metadata, new Object[]{keyObj});
                    if (val != null) {
                        map.put(k, String.valueOf(val));
                    }
                }
            }
        } catch (Throwable ignored) {
        }
        return map;
    }

    private List<Object> collectGrpcServers(ClassLoader cl) {
        List<Object> servers = new ArrayList<Object>();
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        String[] channelzNames = new String[]{
                "io.grpc.InternalChannelz",
                "io.grpc.internal.Channelz"
        };
        for (int i = 0; i < channelzNames.length; i++) {
            try {
                Class<?> chzCls = Class.forName(channelzNames[i], false, cl);
                Object instance = chzCls.getMethod("instance", new Class[0]).invoke(null, new Object[0]);
                Object serversMap = getFieldValue(instance, "servers");
                if (serversMap instanceof Map) {
                    Iterator<?> it = ((Map<?, ?>) serversMap).values().iterator();
                    while (it.hasNext()) {
                        Object server = it.next();
                        if (server != null && seen.add(server)) {
                            servers.add(server);
                        }
                    }
                }
            } catch (Throwable ignored) {
            }
        }
        return servers;
    }

    private ClassLoader findGrpcClassLoader() {
        ClassLoader ctx = Thread.currentThread().getContextClassLoader();
        if (hasGrpcClasses(ctx)) return ctx;
        Set<Thread> threads = Thread.getAllStackTraces().keySet();
        for (Thread t : threads) {
            if (t == null) continue;
            if (hasGrpcClasses(t.getContextClassLoader())) return t.getContextClassLoader();
            if (hasGrpcClasses(t.getClass().getClassLoader())) return t.getClass().getClassLoader();
        }
        if (hasGrpcClasses(getClass().getClassLoader())) return getClass().getClassLoader();
        return null;
    }

    private static boolean hasGrpcClasses(ClassLoader cl) {
        if (cl == null) return false;
        try {
            Class.forName("io.grpc.ServerCall$Listener", false, cl);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private Object loadShell(ClassLoader cl) throws Exception {
        Class<?> clazz;
        try {
            clazz = cl.loadClass(getClassName());
        } catch (Throwable ignored) {
            byte[] raw = gzipDecompress(Base64.getDecoder().decode(getBase64String()));
            clazz = defineInChildLoader(cl, getClassName(), raw);
        }
        return clazz.newInstance();
    }

    private static synchronized Class<?> ensureListenerBridgeClass(ClassLoader cl) throws Exception {
        String bridgeName = "com.noone.grpc.BridgeServerCallListener";
        try {
            return Class.forName(bridgeName, false, cl);
        } catch (ClassNotFoundException ignored) {
        }
        byte[] bytes = buildListenerBridgeBytecode(bridgeName.replace('.', '/'));
        return defineInChildLoader(cl, bridgeName, bytes);
    }

    private static int loaderSequence;

    private static synchronized Class<?> defineInChildLoader(ClassLoader target, String name, byte[] bytes) throws Exception {
        String ownerName = GrpcServerInterceptorInjector.class.getName();
        String helperName = ownerName + "$__Loader" + (++loaderSequence);
        byte[] helperBytes = buildDefineClassHelper(helperName.replace('.', '/'));
        Class<?> helperClass = defineHelperClass(helperName, helperBytes);
        Object loader = helperClass.getConstructor(new Class[]{ClassLoader.class}).newInstance(new Object[]{target});
        return (Class<?>) helperClass.getMethod("d", new Class[]{String.class, byte[].class})
                .invoke(loader, new Object[]{name, bytes});
    }

    private static Class<?> defineHelperClass(String name, byte[] bytes) throws Exception {
        ClassLoader ownerLoader = GrpcServerInterceptorInjector.class.getClassLoader();
        try {
            Class<?> lookupType = Class.forName("java.lang.invoke.MethodHandles$Lookup");
            Method define = lookupType.getMethod("defineClass", new Class[]{byte[].class});
            return (Class<?>) define.invoke(MethodHandles.lookup(), new Object[]{bytes});
        } catch (ClassNotFoundException ignored) {
            return defineOnJava8(ownerLoader, name, bytes);
        } catch (NoSuchMethodException ignored) {
            return defineOnJava8(ownerLoader, name, bytes);
        } catch (InvocationTargetException error) {
            Throwable cause = error.getTargetException();
            if (cause instanceof LinkageError) {
                return Class.forName(name, false, ownerLoader);
            }
            throw asException(cause);
        }
    }

    private static Class<?> defineOnJava8(ClassLoader ownerLoader, String name, byte[] bytes) throws Exception {
        String spec = System.getProperty("java.specification.version", "");
        if (!"1.8".equals(spec)) {
            throw new IllegalStateException("MethodHandles.Lookup#defineClass is unavailable on Java " + spec);
        }
        Method defineClass = ClassLoader.class.getDeclaredMethod(
                "defineClass", new Class[]{String.class, byte[].class, Integer.TYPE, Integer.TYPE});
        defineClass.setAccessible(true);
        return (Class<?>) defineClass.invoke(ownerLoader, new Object[]{name, bytes, Integer.valueOf(0), Integer.valueOf(bytes.length)});
    }

    private static Exception asException(Throwable error) {
        if (error instanceof Exception) {
            return (Exception) error;
        }
        return new RuntimeException(error);
    }

    private static byte[] buildDefineClassHelper(String internalName) throws IOException {
        ByteArrayOutputStream baos = new ByteArrayOutputStream();
        DataOutputStream dos = new DataOutputStream(baos);
        dos.writeInt(0xCAFEBABE);
        dos.writeShort(0);
        dos.writeShort(52);

        List<byte[]> cp = new ArrayList<byte[]>();
        cp.add(null);
        int cThis = addClass(cp, internalName);
        int cSuper = addClass(cp, "java/lang/ClassLoader");
        int uInit = addUtf8(cp, "<init>");
        int uInitDesc = addUtf8(cp, "(Ljava/lang/ClassLoader;)V");
        int nSuperInit = addNameAndType(cp, uInit, uInitDesc);
        int mSuperInit = addMethodref(cp, cSuper, nSuperInit);
        int uDefine = addUtf8(cp, "d");
        int uDefineDesc = addUtf8(cp, "(Ljava/lang/String;[B)Ljava/lang/Class;");
        int uParentDefine = addUtf8(cp, "defineClass");
        int uParentDefineDesc = addUtf8(cp, "(Ljava/lang/String;[BII)Ljava/lang/Class;");
        int nParentDefine = addNameAndType(cp, uParentDefine, uParentDefineDesc);
        int mParentDefine = addMethodref(cp, cSuper, nParentDefine);
        int uCode = addUtf8(cp, "Code");

        dos.writeShort(cp.size());
        for (int i = 1; i < cp.size(); i++) {
            dos.write(cp.get(i));
        }
        dos.writeShort(0x0021);
        dos.writeShort(cThis);
        dos.writeShort(cSuper);
        dos.writeShort(0);
        dos.writeShort(0);
        dos.writeShort(2);
        writeSimpleMethod(dos, uInit, uInitDesc, uCode, 2, 2, new byte[]{
                0x2a,
                0x2b,
                (byte) 0xb7, (byte) (mSuperInit >> 8), (byte) mSuperInit,
                (byte) 0xb1
        });
        writeSimpleMethod(dos, uDefine, uDefineDesc, uCode, 5, 3, new byte[]{
                0x2a,
                0x2b,
                0x2c,
                0x03,
                0x2c,
                (byte) 0xbe,
                (byte) 0xb7, (byte) (mParentDefine >> 8), (byte) mParentDefine,
                (byte) 0xb0
        });
        dos.writeShort(0);
        dos.flush();
        return baos.toByteArray();
    }

    private static byte[] buildListenerBridgeBytecode(String internalName) throws IOException {
        ByteArrayOutputStream baos = new ByteArrayOutputStream();
        DataOutputStream dos = new DataOutputStream(baos);
        // Minimal JDK 6 (major 50) classfile extending io/grpc/ServerCall$Listener
        dos.writeInt(0xCAFEBABE);
        dos.writeShort(0);
        dos.writeShort(50);

        List<byte[]> cp = new ArrayList<byte[]>();
        cp.add(null); // 1-indexed

        int cThis = addClass(cp, internalName);
        int cSuper = addClass(cp, "io/grpc/ServerCall$Listener");
        int cInvH = addClass(cp, "java/lang/reflect/InvocationHandler");
        int cObj = addClass(cp, "java/lang/Object");

        int uHandler = addUtf8(cp, "handler");
        int uHandlerDesc = addUtf8(cp, "Ljava/lang/reflect/InvocationHandler;");
        int uInit = addUtf8(cp, "<init>");
        int uVoidDesc = addUtf8(cp, "()V");
        int uOnMsg = addUtf8(cp, "onMessage");
        int uOnMsgDesc = addUtf8(cp, "(Ljava/lang/Object;)V");
        int uOnHalf = addUtf8(cp, "onHalfClose");
        int uOnCancel = addUtf8(cp, "onCancel");
        int uOnComplete = addUtf8(cp, "onComplete");
        int uOnReady = addUtf8(cp, "onReady");
        int uCode = addUtf8(cp, "Code");

        int nSuperInit = addNameAndType(cp, uInit, uVoidDesc);
        int mSuperInit = addMethodref(cp, cSuper, nSuperInit);
        int nHandler = addNameAndType(cp, uHandler, uHandlerDesc);
        int fHandler = addFieldref(cp, cThis, nHandler);
        int uInvoke = addUtf8(cp, "invoke");
        int uInvokeDesc = addUtf8(cp, "(Ljava/lang/Object;Ljava/lang/reflect/Method;[Ljava/lang/Object;)Ljava/lang/Object;");
        int nInvoke = addNameAndType(cp, uInvoke, uInvokeDesc);
        int mInvoke = addInterfaceMethodref(cp, cInvH, nInvoke);

        int sOnMsg = addString(cp, "onMessage");
        int sOnHalf = addString(cp, "onHalfClose");
        int sOnCancel = addString(cp, "onCancel");
        int sOnComplete = addString(cp, "onComplete");
        int sOnReady = addString(cp, "onReady");

        dos.writeShort(cp.size());
        for (int i = 1; i < cp.size(); i++) {
            dos.write(cp.get(i));
        }

        dos.writeShort(0x0021); // ACC_PUBLIC | ACC_SUPER
        dos.writeShort(cThis);
        dos.writeShort(cSuper);
        dos.writeShort(0); // interfaces

        // 1 field: public InvocationHandler handler;
        dos.writeShort(1);
        dos.writeShort(0x0001);
        dos.writeShort(uHandler);
        dos.writeShort(uHandlerDesc);
        dos.writeShort(0);

        // 6 methods: <init>, onMessage, onHalfClose, onCancel, onComplete, onReady
        dos.writeShort(6);

        // <init>()V
        writeSimpleMethod(dos, uInit, uVoidDesc, uCode, 1, 1, new byte[]{
                0x2a, // aload_0
                (byte) 0xb7, (byte) (mSuperInit >> 8), (byte) mSuperInit, // invokespecial super.<init>
                (byte) 0xb1 // return
        });

        // onMessage(Object): handler.invoke(this, null, new Object[]{"onMessage", arg1})
        writeSimpleMethod(dos, uOnMsg, uOnMsgDesc, uCode, 8, 2, new byte[]{
                0x2a, // aload_0
                (byte) 0xb4, (byte) (fHandler >> 8), (byte) fHandler, // getfield handler
                0x2a, // aload_0
                0x01, // aconst_null
                0x05, // iconst_2
                (byte) 0xbd, (byte) (cObj >> 8), (byte) cObj, // anewarray Object
                0x59, 0x03, 0x13, (byte) (sOnMsg >> 8), (byte) sOnMsg, 0x53, // dup, iconst_0, ldc_w "onMessage", aastore
                0x59, 0x04, 0x2b, 0x53, // dup, iconst_1, aload_1, aastore
                (byte) 0xb9, (byte) (mInvoke >> 8), (byte) mInvoke, 0x04, 0x00, // invokeinterface
                0x57, // pop
                (byte) 0xb1 // return
        });

        // onHalfClose()V
        writeSimpleMethod(dos, uOnHalf, uVoidDesc, uCode, 8, 1, new byte[]{
                0x2a,
                (byte) 0xb4, (byte) (fHandler >> 8), (byte) fHandler,
                0x2a,
                0x01,
                0x04,
                (byte) 0xbd, (byte) (cObj >> 8), (byte) cObj,
                0x59, 0x03, 0x13, (byte) (sOnHalf >> 8), (byte) sOnHalf, 0x53,
                (byte) 0xb9, (byte) (mInvoke >> 8), (byte) mInvoke, 0x04, 0x00,
                0x57,
                (byte) 0xb1
        });

        // onCancel()V
        writeSimpleMethod(dos, uOnCancel, uVoidDesc, uCode, 8, 1, new byte[]{
                0x2a,
                (byte) 0xb4, (byte) (fHandler >> 8), (byte) fHandler,
                0x2a,
                0x01,
                0x04, // iconst_1
                (byte) 0xbd, (byte) (cObj >> 8), (byte) cObj,
                0x59, 0x03, 0x13, (byte) (sOnCancel >> 8), (byte) sOnCancel, 0x53,
                (byte) 0xb9, (byte) (mInvoke >> 8), (byte) mInvoke, 0x04, 0x00,
                0x57,
                (byte) 0xb1
        });

        // onComplete()V
        writeSimpleMethod(dos, uOnComplete, uVoidDesc, uCode, 8, 1, new byte[]{
                0x2a,
                (byte) 0xb4, (byte) (fHandler >> 8), (byte) fHandler,
                0x2a,
                0x01,
                0x04,
                (byte) 0xbd, (byte) (cObj >> 8), (byte) cObj,
                0x59, 0x03, 0x13, (byte) (sOnComplete >> 8), (byte) sOnComplete, 0x53,
                (byte) 0xb9, (byte) (mInvoke >> 8), (byte) mInvoke, 0x04, 0x00,
                0x57,
                (byte) 0xb1
        });

        // onReady()V
        writeSimpleMethod(dos, uOnReady, uVoidDesc, uCode, 8, 1, new byte[]{
                0x2a,
                (byte) 0xb4, (byte) (fHandler >> 8), (byte) fHandler,
                0x2a,
                0x01,
                0x04,
                (byte) 0xbd, (byte) (cObj >> 8), (byte) cObj,
                0x59, 0x03, 0x13, (byte) (sOnReady >> 8), (byte) sOnReady, 0x53,
                (byte) 0xb9, (byte) (mInvoke >> 8), (byte) mInvoke, 0x04, 0x00,
                0x57,
                (byte) 0xb1
        });

        dos.writeShort(0); // class attributes
        dos.flush();
        return baos.toByteArray();
    }

    private static void writeSimpleMethod(DataOutputStream dos, int nameIdx, int descIdx, int codeIdx,
                                          int maxStack, int maxLocals, byte[] code) throws IOException {
        dos.writeShort(0x0001);
        dos.writeShort(nameIdx);
        dos.writeShort(descIdx);
        dos.writeShort(1); // 1 attr: Code
        dos.writeShort(codeIdx);
        dos.writeInt(12 + code.length);
        dos.writeShort(maxStack);
        dos.writeShort(maxLocals);
        dos.writeInt(code.length);
        dos.write(code);
        dos.writeShort(0); // exception table
        dos.writeShort(0); // code attributes
    }

    private static int addUtf8(List<byte[]> cp, String s) throws IOException {
        ByteArrayOutputStream b = new ByteArrayOutputStream();
        DataOutputStream d = new DataOutputStream(b);
        d.writeByte(1);
        byte[] utf = s.getBytes(StandardCharsets.UTF_8);
        d.writeShort(utf.length);
        d.write(utf);
        cp.add(b.toByteArray());
        return cp.size() - 1;
    }

    private static int addClass(List<byte[]> cp, String name) throws IOException {
        int u = addUtf8(cp, name);
        cp.add(new byte[]{7, (byte) (u >> 8), (byte) u});
        return cp.size() - 1;
    }

    private static int addString(List<byte[]> cp, String val) throws IOException {
        int u = addUtf8(cp, val);
        cp.add(new byte[]{8, (byte) (u >> 8), (byte) u});
        return cp.size() - 1;
    }

    private static int addNameAndType(List<byte[]> cp, int nameIdx, int descIdx) {
        cp.add(new byte[]{12, (byte) (nameIdx >> 8), (byte) nameIdx, (byte) (descIdx >> 8), (byte) descIdx});
        return cp.size() - 1;
    }

    private static int addFieldref(List<byte[]> cp, int clsIdx, int ntIdx) {
        cp.add(new byte[]{9, (byte) (clsIdx >> 8), (byte) clsIdx, (byte) (ntIdx >> 8), (byte) ntIdx});
        return cp.size() - 1;
    }

    private static int addMethodref(List<byte[]> cp, int clsIdx, int ntIdx) {
        cp.add(new byte[]{10, (byte) (clsIdx >> 8), (byte) clsIdx, (byte) (ntIdx >> 8), (byte) ntIdx});
        return cp.size() - 1;
    }

    private static int addInterfaceMethodref(List<byte[]> cp, int clsIdx, int ntIdx) {
        cp.add(new byte[]{11, (byte) (clsIdx >> 8), (byte) clsIdx, (byte) (ntIdx >> 8), (byte) ntIdx});
        return cp.size() - 1;
    }

    private static Object forwardInvoke(Method method, Object target, Object[] args) throws Throwable {
        try {
            return method.invoke(target, args);
        } catch (InvocationTargetException e) {
            throw e.getTargetException();
        }
    }

    private static Field findField(Class<?> cls, String name) {
        while (cls != null && cls != Object.class) {
            try {
                return cls.getDeclaredField(name);
            } catch (NoSuchFieldException ignored) {
                cls = cls.getSuperclass();
            }
        }
        return null;
    }

    private static Object getFieldValue(Object target, String name) {
        if (target == null) return null;
        Field f = findField(target.getClass(), name);
        if (f == null) return null;
        try {
            f.setAccessible(true);
            return f.get(target);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static void setFieldValue(Object target, Field f, Object val) throws Exception {
        try {
            f.setAccessible(true);
            f.set(target, val);
            return;
        } catch (Throwable ignored) {
        }
        Class<?> unsafeType = Class.forName("sun.misc.Unsafe");
        Field theUnsafe = unsafeType.getDeclaredField("theUnsafe");
        theUnsafe.setAccessible(true);
        Object unsafe = theUnsafe.get(null);
        Object base = target;
        long offset;
        if (Modifier.isStatic(f.getModifiers())) {
            base = unsafeType.getMethod("staticFieldBase", new Class[]{Field.class}).invoke(unsafe, new Object[]{f});
            offset = ((Long) unsafeType.getMethod("staticFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{f})).longValue();
        } else {
            offset = ((Long) unsafeType.getMethod("objectFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{f})).longValue();
        }
        unsafeType.getMethod("putObject", new Class[]{Object.class, Long.TYPE, Object.class})
                .invoke(unsafe, new Object[]{base, Long.valueOf(offset), val});
    }

    private static byte[] gzipDecompress(byte[] data) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        GZIPInputStream gzip = new GZIPInputStream(new ByteArrayInputStream(data));
        try {
            byte[] buf = new byte[4096];
            int n;
            while ((n = gzip.read(buf)) >= 0) {
                out.write(buf, 0, n);
            }
        } finally {
            gzip.close();
        }
        return out.toByteArray();
    }
}
