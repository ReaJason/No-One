package com.noone.javagen.adapter;

import com.noone.javagen.Main;
import com.noone.javagen.Nnep2TestVectors;
import com.noone.javagen.NoOneConnectorToolConfig;
import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ObfuscationConfig;
import com.reajason.javaweb.memshell.config.ObfuscationScope;
import com.reajason.javaweb.memshell.config.ShellConfig;
import com.xxl.job.core.executor.XxlJobExecutor;
import com.xxl.job.core.handler.IJobHandler;
import io.grpc.CallOptions;
import io.grpc.Channel;
import io.grpc.ClientCall;
import io.grpc.ManagedChannel;
import io.grpc.Metadata;
import io.grpc.MethodDescriptor;
import io.grpc.Server;
import io.grpc.ServerCall;
import io.grpc.ServerCallHandler;
import io.grpc.ServerServiceDefinition;
import io.grpc.Status;
import io.grpc.inprocess.InProcessChannelBuilder;
import io.grpc.inprocess.InProcessServerBuilder;
import org.apache.catalina.Context;
import org.apache.catalina.startup.Tomcat;
import org.apache.coyote.UpgradeProtocol;
import org.apache.coyote.http11.AbstractHttp11Protocol;
import org.apache.dubbo.config.ApplicationConfig;
import org.apache.dubbo.config.ProtocolConfig;
import org.apache.dubbo.config.ServiceConfig;
import org.apache.dubbo.common.URL;
import org.apache.dubbo.rpc.Exporter;
import org.apache.dubbo.rpc.Invoker;
import org.apache.dubbo.rpc.Result;
import org.apache.dubbo.rpc.RpcInvocation;
import org.apache.dubbo.rpc.model.ApplicationModel;
import org.apache.dubbo.rpc.model.FrameworkModel;
import org.apache.dubbo.rpc.model.ProviderModel;
import org.apache.dubbo.rpc.protocol.dubbo.DubboProtocol;
import org.apache.dubbo.rpc.protocol.injvm.InjvmProtocol;
import org.apache.tomcat.websocket.server.WsSci;
import org.eclipse.jetty.server.Request;
import org.eclipse.jetty.server.handler.AbstractHandler;
import org.junit.jupiter.api.Test;
import org.quartz.JobDataMap;
import org.quartz.JobExecutionContext;
import org.quartz.JobKey;
import org.quartz.Scheduler;
import org.quartz.impl.StdSchedulerFactory;
import org.quartz.impl.triggers.SimpleTriggerImpl;
import org.quartz.spi.TriggerFiredBundle;
import org.springframework.boot.web.embedded.netty.NettyReactiveWebServerFactory;
import org.springframework.boot.web.server.WebServer;
import org.springframework.cloud.gateway.handler.FilteringWebHandler;
import org.springframework.http.server.reactive.HttpHandler;
import org.springframework.web.server.adapter.WebHttpHandlerBuilder;

import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import javax.tools.JavaCompiler;
import javax.tools.ToolProvider;
import javax.websocket.ClientEndpointConfig;
import javax.websocket.ContainerProvider;
import javax.websocket.Endpoint;
import javax.websocket.EndpointConfig;
import javax.websocket.MessageHandler;
import javax.websocket.Session;
import javax.websocket.server.ServerContainer;
import javax.websocket.server.ServerEndpointConfig;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.net.URI;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.URLClassLoader;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.Base64;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Collections;
import java.util.Date;
import java.util.IdentityHashMap;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Iterator;
import java.util.List;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertNotSame;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertTrue;

class RealContainerC1C2RuntimeTest {

    private static final byte[] PSK = new byte[]{
            0x01, 0x23, 0x45, 0x67, (byte) 0x89, (byte) 0xab, (byte) 0xcd, (byte) 0xef,
            0x01, 0x23, 0x45, 0x67, (byte) 0x89, (byte) 0xab, (byte) 0xcd, (byte) 0xef,
            0x01, 0x23, 0x45, 0x67, (byte) 0x89, (byte) 0xab, (byte) 0xcd, (byte) 0xef,
            0x01, 0x23, 0x45, 0x67, (byte) 0x89, (byte) 0xab, (byte) 0xcd, (byte) 0xef
    };
    private static final String PSK_HEX = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
    private static final byte[] SITE_BASE_ID = new byte[]{
            0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, (byte) 0x88, (byte) 0x99, (byte) 0xaa, (byte) 0xbb
    };
    private static final String SITE_HEX = "00112233445566778899aabb";

    private static MemShellResult generate(String server, String shellType, String urlPattern, String mode) throws Exception {
        return generate(server, shellType, urlPattern, mode, "X-NoOne", "c1c2");
    }

    private static MemShellResult generate(String server, String shellType, String urlPattern,
                                           String mode, String trafficName, String trafficValue) throws Exception {
        return generate(server, shellType, urlPattern, mode, trafficName, trafficValue, null);
    }

    private static MemShellResult generate(String server, String shellType, String urlPattern,
                                           String mode, String trafficName, String trafficValue,
                                           String className) throws Exception {
        ShellConfig.ShellConfigBuilder sb = ShellConfig.builder()
                .server(server)
                .shellTool("NoOne")
                .shellType(shellType)
                .targetJreVersion(52)
                .shrink(true);
        if ("Jetty".equals(server) && ShellType.HANDLER.equals(shellType)) {
            sb.serverVersion("7+");
        }
        InjectorConfig.InjectorConfigBuilder injectorBuilder = InjectorConfig.builder()
                .urlPattern(urlPattern);
        if (className != null && className.length() > 0) {
            injectorBuilder.shellClassName(className)
                    .injectorClassName(className + "Injector");
        }
        InjectorConfig inj = injectorBuilder.build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setPskHex(PSK_HEX);
        tool.setSiteBaseIdHex(SITE_HEX);
        tool.setTrafficMode(mode);
        tool.setTrafficName(trafficName);
        tool.setTrafficValue(trafficValue);
        if (className != null && className.length() > 0) {
            tool.setShellClassName(className);
        }
        return Main.generateConnector(sb.build(), inj, tool);
    }

    private static MemShellResult generateObfuscated(String server, String shellType, String urlPattern,
                                                     String mode, String trafficName, String trafficValue,
                                                     String className) throws Exception {
        ShellConfig.ShellConfigBuilder sb = ShellConfig.builder()
                .server(server)
                .shellTool("NoOne")
                .shellType(shellType)
                .targetJreVersion(52)
                .shrink(true);
        Map<String, Object> options = new LinkedHashMap<>();
        options.put("methodBlackList", java.util.Arrays.asList(
                "getConnector", "handleBootstrapFrame", "defineBootstrapClass",
                "cfgPskHex", "cfgSiteBaseIdHex", "cfgBridgeGroupHex", "cfgRuntimeFlags",
                "getComponentType", "getComponentName", "getShellComponent",
                "getDelegateInvoker", "replaceDelegateInvoker",
                "getOriginalService", "replaceOriginalService",
                "restoreComponent", "deactivateComponent",
                "bridgeInvoke", "getBridgeRecord", "onChildRestored"));
        options.put("enableFieldName", Boolean.FALSE);
        options.put("enableControlFlow", Boolean.FALSE);
        options.put("enableTrim", Boolean.TRUE);
        options.put("enableDeleteCompileInfo", Boolean.TRUE);
        sb.obfuscation(ObfuscationConfig.enabled(options))
                .obfuscationScope(ObfuscationScope.ALL);
        InjectorConfig inj = InjectorConfig.builder()
                .urlPattern(urlPattern)
                .shellClassName(className)
                .injectorClassName(className + "Injector")
                .build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setPskHex(PSK_HEX);
        tool.setSiteBaseIdHex(SITE_HEX);
        tool.setTrafficMode(mode);
        tool.setTrafficName(trafficName);
        tool.setTrafficValue(trafficValue);
        tool.setShellClassName(className);
        return Main.generateConnector(sb.build(), inj, tool);
    }

    private static Class<?> define(ClassLoader cl, String name, byte[] bytes) throws Exception {
        Method m = ClassLoader.class.getDeclaredMethod("defineClass", String.class, byte[].class, int.class, int.class);
        m.setAccessible(true);
        return (Class<?>) m.invoke(cl, name, bytes, 0, bytes.length);
    }

    private static Field findField(Class<?> type, String name) {
        for (Class<?> current = type; current != null && current != Object.class; current = current.getSuperclass()) {
            try {
                return current.getDeclaredField(name);
            } catch (NoSuchFieldException ignored) {
            }
        }
        return null;
    }

    private static Object readField(Object target, String name) throws Exception {
        Field field = findField(target.getClass(), name);
        assertNotNull(field, "Missing field " + name + " on " + target.getClass().getName());
        field.setAccessible(true);
        return field.get(target);
    }

    private static Object dubboDownstream(Object invoker) throws Exception {
        String className = invoker.getClass().getName();
        String[] names;
        if (className.endsWith("FilterChainBuilder$CallbackRegistrationInvoker")) {
            names = new String[]{"filterInvoker"};
        } else if (className.endsWith(".FilterChainNode")
                || className.endsWith("FilterChainBuilder$FilterChainNode")
                || className.endsWith("FilterChainBuilder$CopyOfFilterChainNode")
                || className.endsWith("FilterChainBuilder$ClusterFilterChainNode")
                || className.endsWith("FilterChainBuilder$CopyOfClusterFilterChainNode")) {
            names = new String[]{"nextNode"};
        } else if (className.endsWith("ProtocolFilterWrapper$1")) {
            names = new String[]{"val$next"};
        } else if (className.endsWith(".FilterNode")) {
            names = new String[]{"next"};
        } else if (className.endsWith(".DelegateProviderMetaDataInvoker")) {
            names = new String[]{"invoker"};
        } else if (className.endsWith(".DiagnosticInvoker") || className.endsWith(".InvokerWrapper")) {
            names = new String[]{"invoker", "delegate"};
        } else {
            names = new String[]{"nextNode", "val$next", "next", "invoker", "delegateInvoker"};
        }
        for (String name : names) {
            Field field = findField(invoker.getClass(), name);
            if (field != null) {
                field.setAccessible(true);
                return field.get(invoker);
            }
        }
        return null;
    }

    private static Object findAbstractProxyInvoker(Object invoker) throws Exception {
        Object current = invoker;
        for (int depth = 0; current != null && depth < 64; depth++) {
            for (Class<?> type = current.getClass(); type != null; type = type.getSuperclass()) {
                if (type.getName().endsWith(".rpc.proxy.AbstractProxyInvoker")) {
                    return current;
                }
            }
            if (Proxy.isProxyClass(current.getClass())) {
                InvocationHandler handler = Proxy.getInvocationHandler(current);
                Method getter = null;
                try {
                    getter = handler.getClass().getMethod("getDelegateInvoker");
                } catch (NoSuchMethodException ignored) {
                }
                current = getter == null ? readField(handler, "delegateInvoker") : getter.invoke(handler);
                continue;
            }
            current = dubboDownstream(current);
        }
        return null;
    }

    private static ProviderModel providerModelFor(ApplicationModel applicationModel, Class<?> serviceInterface) {
        for (Object value : applicationModel.getApplicationServiceRepository().allProviderModels()) {
            ProviderModel provider = (ProviderModel) value;
            if (provider.getServiceInterfaceClass() == serviceInterface) {
                return provider;
            }
        }
        throw new AssertionError("ProviderModel not found for " + serviceInterface.getName());
    }

    private static byte[] responseWire(Object value) {
        if (value instanceof byte[]) {
            return (byte[]) value;
        }
        return Base64.getDecoder().decode(String.valueOf(value));
    }

    private static String describeDubboInvokerChain(Object invoker) throws Exception {
        StringBuilder result = new StringBuilder();
        Object current = invoker;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current)) {
            if (result.length() > 0) {
                result.append(" -> ");
            }
            result.append(current.getClass().getName());
            if (Proxy.isProxyClass(current.getClass())) {
                InvocationHandler handler = Proxy.getInvocationHandler(current);
                result.append("[handler=").append(handler.getClass().getName());
                result.append(", component=").append(handlerComponentTypeForTest(handler));
                result.append(", shell=").append(handlerShellForTest(handler));
                result.append("]");
                current = handlerDelegateForTest(handler);
                continue;
            }
            if (isAbstractProxyInvokerForTest(current)) {
                Field proxyField = findField(current.getClass(), "proxy");
                Object service = proxyField == null ? null : readField(current, proxyField);
                result.append("[service=").append(describeDubboServiceChain(service)).append("]");
                break;
            }
            current = dubboDownstream(current);
        }
        return result.toString();
    }

    private static String describeDubboServiceChain(Object service) throws Exception {
        StringBuilder result = new StringBuilder();
        Object current = service;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current)) {
            if (result.length() > 0) {
                result.append(" -> ");
            }
            result.append(current.getClass().getName());
            if (!Proxy.isProxyClass(current.getClass())) {
                break;
            }
            InvocationHandler handler = Proxy.getInvocationHandler(current);
            result.append("[component=").append(handlerComponentTypeForTest(handler));
            result.append(", shell=").append(handlerShellForTest(handler)).append("]");
            current = handlerDelegateForTest(handler);
        }
        return result.toString();
    }

    private static Object readField(Object target, Field field) throws Exception {
        field.setAccessible(true);
        return field.get(target);
    }

    private static Object injectConnector(MemShellResult result) throws Exception {
        Class<?> injectorClass = define(Thread.currentThread().getContextClassLoader(),
                result.getInjectorClassName(), result.getInjectorBytes());
        Object injector = injectorClass.getConstructor().newInstance();
        assertTrue(String.valueOf(injector).contains("ready"), String.valueOf(injector));
        return injector;
    }

    private static RpcInvocation dubboInvocation(Class<?> serviceInterface, String value,
                                                 String headerName, String headerValue,
                                                 byte[] payload) {
        RpcInvocation invocation = new RpcInvocation("echo", serviceInterface.getName(), "",
                new Class[]{String.class}, new Object[]{value});
        if (headerName != null && headerName.length() > 0) {
            invocation.setAttachment(headerName, headerValue);
        }
        if (payload != null) {
            invocation.setAttachment("payload", Base64.getEncoder().encodeToString(payload));
        }
        return invocation;
    }

    private static void assertDubboChallenge(Exporter<?> exporter, Class<?> serviceInterface,
                                             String headerName, String headerValue) throws Exception {
        RpcInvocation invocation = dubboInvocation(
                serviceInterface, "hit", headerName, headerValue, freshDubboHandshake());
        Object value = exporter.getInvoker().invoke(invocation).getValue();
        String detail = "value=" + value + ", invoker=" + describeDubboInvokerChain(exporter.getInvoker());
        if (value instanceof byte[] || value instanceof String) {
            byte[] wire = null;
            try {
                wire = responseWire(value);
            } catch (IllegalArgumentException ignored) {
            }
            assertNotNull(wire, detail);
            assertChallengeBytes(wire, detail);
        } else {
            throw new AssertionError(detail);
        }
    }

    private static void assertDubboPassThrough(Exporter<?> exporter, Class<?> serviceInterface,
                                               String value, String headerName, String headerValue,
                                               boolean probeConnector) throws Exception {
        byte[] payload = probeConnector ? freshDubboHandshake() : null;
        RpcInvocation invocation = dubboInvocation(
                serviceInterface, value, headerName, headerValue, payload);
        assertEquals("pong:" + value, exporter.getInvoker().invoke(invocation).getValue());
    }

    private static byte[] freshDubboHandshake() throws Exception {
        return Nnep2TestVectors.handshakeRequest(
                PSK, SITE_BASE_ID, (int) (System.currentTimeMillis() / 1000L));
    }

    private static String execContainerPlugin(String pluginName, Map<String, Object> args) throws Exception {
        return execContainerPlugin(pluginName, args, true);
    }

    private static String execContainerPlugin(String pluginName, Map<String, Object> args, boolean expectOk) throws Exception {
        Path pluginFile = Paths.get("..", "plugins", "java_container", "java", pluginName + ".java").normalize();
        if (!Files.exists(pluginFile)) {
            pluginFile = Paths.get("runtimes", "plugins", "java_container", "java", pluginName + ".java").normalize();
        }
        Path tmpDir = Files.createTempDirectory("plugin-test-");
        try {
            JavaCompiler compiler = ToolProvider.getSystemJavaCompiler();
            int rc = compiler.run(null, null, null, "--release", "8", "-d", tmpDir.toString(), pluginFile.toString());
            assertEquals(0, rc, "Failed compiling plugin " + pluginName);
            try (URLClassLoader loader = new URLClassLoader(new java.net.URL[]{tmpDir.toUri().toURL()},
                    Thread.currentThread().getContextClassLoader())) {
                Object plugin = loader.loadClass(pluginName).getConstructor().newInstance();
                Map<String, Object> out = new LinkedHashMap<>();
                assertTrue(plugin.equals(new Object[]{"exec", args, out}));
                if (expectOk) {
                    assertEquals("1", out.get("ok"), () -> "Plugin " + pluginName + " error: " + out);
                    return new String((byte[]) out.get("d"), StandardCharsets.UTF_8);
                }
                return String.valueOf(out);
            }
        } finally {
            Files.walk(tmpDir)
                    .sorted((a, b) -> b.compareTo(a))
                    .forEach(p -> {
                        try { Files.deleteIfExists(p); } catch (IOException ignored) {}
                    });
        }
    }

    private static int countOccurrences(String text, String needle) {
        int count = 0;
        int offset = 0;
        while (needle.length() > 0 && (offset = text.indexOf(needle, offset)) >= 0) {
            count++;
            offset += needle.length();
        }
        return count;
    }

    private static int countContainerComponentClass(String listJson, String className) {
        return countOccurrences(listJson, "\"class_name\":\"" + className + "\"");
    }

    private static Object invokeNoArgMethod(InvocationHandler handler, String name) throws Exception {
        Method method = handler.getClass().getMethod(name);
        method.setAccessible(true);
        try {
            return method.invoke(handler);
        } catch (java.lang.reflect.InvocationTargetException error) {
            Throwable cause = error.getTargetException();
            if (cause instanceof Exception) {
                throw (Exception) cause;
            }
            throw new RuntimeException(cause);
        }
    }

    private static boolean hasNoArgMethod(Class<?> type, String name) {
        try {
            type.getMethod(name);
            return true;
        } catch (NoSuchMethodException ignored) {
            return false;
        }
    }

    private static Object handlerShellForTest(InvocationHandler handler) throws Exception {
        if (hasNoArgMethod(handler.getClass(), "getShellComponent")) {
            return invokeNoArgMethod(handler, "getShellComponent");
        }
        Field field = findField(handler.getClass(), "shell");
        if (field == null) {
            return null;
        }
        field.setAccessible(true);
        return field.get(handler);
    }

    private static boolean handlerHasShellForTest(InvocationHandler handler) {
        return hasNoArgMethod(handler.getClass(), "getShellComponent")
                || findField(handler.getClass(), "shell") != null;
    }

    private static String handlerComponentTypeForTest(InvocationHandler handler) throws Exception {
        if (!hasNoArgMethod(handler.getClass(), "getComponentType")) {
            return "";
        }
        Object value = invokeNoArgMethod(handler, "getComponentType");
        return value == null ? "" : String.valueOf(value);
    }

    private static Object handlerDelegateForTest(InvocationHandler handler) throws Exception {
        if (hasNoArgMethod(handler.getClass(), "getDelegateInvoker")) {
            Object value = invokeNoArgMethod(handler, "getDelegateInvoker");
            if (value != null) {
                return value;
            }
        }
        if (hasNoArgMethod(handler.getClass(), "getOriginalService")) {
            Object value = invokeNoArgMethod(handler, "getOriginalService");
            if (value != null) {
                return value;
            }
        }
        String[] names = new String[]{"delegateInvoker", "delegateService"};
        for (String name : names) {
            Field field = findField(handler.getClass(), name);
            if (field == null) {
                continue;
            }
            field.setAccessible(true);
            Object value = field.get(handler);
            if (value != null) {
                return value;
            }
        }
        return null;
    }

    private static boolean isAbstractProxyInvokerForTest(Object value) {
        for (Class<?> type = value.getClass(); type != null && type != Object.class; type = type.getSuperclass()) {
            if (type.getName().endsWith(".rpc.proxy.AbstractProxyInvoker")) {
                return true;
            }
        }
        return false;
    }

    private static void assertNoInactiveServiceShells(Object service) throws Exception {
        Object current = service;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && Proxy.isProxyClass(current.getClass()) && seen.add(current)) {
            InvocationHandler handler = Proxy.getInvocationHandler(current);
            if (handlerHasShellForTest(handler)) {
                assertNotNull(handlerShellForTest(handler),
                        "Inactive service shell remains in visible proxy chain: "
                                + handler.getClass().getName());
            }
            current = handlerDelegateForTest(handler);
        }
    }

    private static void assertNoInactiveDubboShells(Object invoker) throws Exception {
        Object current = invoker;
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<Object, Boolean>());
        while (current != null && seen.add(current)) {
            if (Proxy.isProxyClass(current.getClass())) {
                InvocationHandler handler = Proxy.getInvocationHandler(current);
                if (handlerHasShellForTest(handler)) {
                    assertNotNull(handlerShellForTest(handler),
                            "Inactive RPC shell remains in visible invoker chain: "
                                    + handler.getClass().getName());
                }
                current = handlerDelegateForTest(handler);
                continue;
            }
            if (isAbstractProxyInvokerForTest(current)) {
                Field proxyField = findField(current.getClass(), "proxy");
                if (proxyField != null) {
                    proxyField.setAccessible(true);
                    assertNoInactiveServiceShells(proxyField.get(current));
                }
                return;
            }
            current = dubboDownstream(current);
        }
    }

    private static Exporter<?> dubboExporterFor(ApplicationModel applicationModel, Class<?> serviceInterface,
                                                String group) {
        InjvmProtocol injvm = InjvmProtocol.getInjvmProtocol(applicationModel);
        for (Exporter<?> exporter : injvm.getExporters()) {
            Invoker<?> invoker = exporter.getInvoker();
            if (invoker.getInterface() != serviceInterface) {
                continue;
            }
            String actualGroup = invoker.getUrl().getGroup();
            if (group == null ? actualGroup == null || actualGroup.length() == 0 : group.equals(actualGroup)) {
                return exporter;
            }
        }
        throw new AssertionError("Dubbo exporter not found for " + serviceInterface.getName()
                + " group=" + group);
    }

    private static List<ProviderModel> dubboProviderModelsFor(ApplicationModel applicationModel,
                                                              Class<?> serviceInterface) {
        List<ProviderModel> result = new ArrayList<ProviderModel>();
        for (Object value : applicationModel.getApplicationServiceRepository().allProviderModels()) {
            ProviderModel provider = (ProviderModel) value;
            if (provider.getServiceInterfaceClass() == serviceInterface) {
                result.add(provider);
            }
        }
        return result;
    }

    private static final class DubboRuntime implements AutoCloseable {
        private final FrameworkModel frameworkModel;
        private final ApplicationModel applicationModel;
        private final ApplicationConfig applicationConfig;
        private final ProtocolConfig protocolConfig;
        private final int port;
        private final List<ServiceConfig<?>> serviceConfigs = new ArrayList<ServiceConfig<?>>();

        DubboRuntime(String name) throws Exception {
            port = freeTcpPort();
            frameworkModel = new FrameworkModel();
            applicationModel = frameworkModel.newApplication();
            applicationConfig = new ApplicationConfig(applicationModel, name);
            applicationConfig.setQosEnable(false);
            protocolConfig = new ProtocolConfig(applicationModel, "dubbo");
            protocolConfig.setHost("127.0.0.1");
            protocolConfig.setPort(port);
            protocolConfig.setRegister(false);
        }

        <T> ServiceConfig<T> export(Class<T> serviceInterface, T service, String group) {
            ServiceConfig<T> config = new ServiceConfig<T>(applicationModel.getDefaultModule());
            config.setApplication(applicationConfig);
            config.setProtocol(protocolConfig);
            config.setInterface(serviceInterface);
            config.setRegister(false);
            if (group != null && group.length() > 0) {
                config.setGroup(group);
            }
            config.setRef(service);
            config.export();
            serviceConfigs.add(config);
            return config;
        }

        @SuppressWarnings("unchecked")
        <T> Invoker<T> refer(Class<T> serviceInterface, String group) {
            String methods = java.util.concurrent.Callable.class.equals(serviceInterface)
                    ? "call" : "echo";
            StringBuilder raw = new StringBuilder("dubbo://127.0.0.1:")
                    .append(port)
                    .append('/')
                    .append(serviceInterface.getName())
                    .append("?interface=")
                    .append(serviceInterface.getName())
                    .append("&methods=")
                    .append(methods)
                    .append("&side=consumer&scope=remote&register=false")
                    .append("&serialization=hessian2&timeout=5000&retries=0");
            if (group != null && group.length() > 0) {
                raw.append("&group=").append(group);
            }
            return (Invoker<T>) DubboProtocol.getDubboProtocol(applicationModel)
                    .refer(serviceInterface, URL.valueOf(raw.toString()));
        }

        @Override
        public void close() {
            for (int i = serviceConfigs.size() - 1; i >= 0; i--) {
                serviceConfigs.get(i).unexport();
            }
            frameworkModel.destroy();
        }

        private static int freeTcpPort() throws Exception {
            try (ServerSocket socket = new ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))) {
                return socket.getLocalPort();
            }
        }
    }

    private static final class GrpcRuntime implements AutoCloseable {
        private final Server server;
        private final ManagedChannel channel;
        private final MethodDescriptor<byte[], byte[]> method;

        GrpcRuntime(String name) throws IOException {
            method = MethodDescriptor.<byte[], byte[]>newBuilder()
                    .setType(MethodDescriptor.MethodType.UNARY)
                    .setFullMethodName("noone.Echo/Call")
                    .setRequestMarshaller(new BytesMarshaller())
                    .setResponseMarshaller(new BytesMarshaller())
                    .build();
            ServerCallHandler<byte[], byte[]> echoHandler = (call, headers) -> {
                call.request(2);
                return new ServerCall.Listener<>() {
                    private byte[] request;

                    @Override
                    public void onMessage(byte[] message) {
                        request = message;
                    }

                    @Override
                    public void onHalfClose() {
                        byte[] response = ("echo:" + new String(request, StandardCharsets.UTF_8))
                                .getBytes(StandardCharsets.UTF_8);
                        call.sendHeaders(new Metadata());
                        call.sendMessage(response);
                        call.close(Status.OK, new Metadata());
                    }
                };
            };
            ServerServiceDefinition definition = ServerServiceDefinition
                    .builder("noone.Echo")
                    .addMethod(method, echoHandler)
                    .build();
            server = InProcessServerBuilder.forName(name).addService(definition).build().start();
            channel = InProcessChannelBuilder.forName(name).directExecutor().build();
        }

        byte[] call(byte[] payload, String headerName, String headerValue) throws Exception {
            Metadata headers = new Metadata();
            if (headerName != null) {
                headers.put(Metadata.Key.of(headerName, Metadata.ASCII_STRING_MARSHALLER), headerValue);
            }
            return grpcBlockingUnary(channel, method, headers, payload);
        }

        String echo(String value) throws Exception {
            byte[] response = call(value.getBytes(StandardCharsets.UTF_8), null, null);
            return new String(response, StandardCharsets.UTF_8);
        }

        @Override
        public void close() {
            channel.shutdownNow();
            server.shutdownNow();
        }
    }

    private static void assertChallengeBytes(byte[] responseWire) throws Exception {
        assertChallengeBytes(responseWire, "");
    }

    private static void assertChallengeBytes(byte[] responseWire, String detail) throws Exception {
        assertNotNull(responseWire, detail);
        byte[] plain = NoOneBootstrapFixture.decryptResponse(responseWire, PSK, SITE_BASE_ID);
        assertEquals(24, plain.length, detail);
        assertEquals('N', plain[0], detail);
        assertEquals('N', plain[1], detail);
        assertEquals('B', plain[2], detail);
        assertEquals('S', plain[3], detail);
    }

    private static byte[] grpcBlockingUnary(Channel channel, MethodDescriptor<byte[], byte[]> method,
                                            Metadata headers, byte[] payload) throws Exception {
        CompletableFuture<byte[]> respFuture = new CompletableFuture<>();
        CompletableFuture<Status> statusFuture = new CompletableFuture<>();
        ClientCall<byte[], byte[]> call = channel.newCall(method, CallOptions.DEFAULT);
        call.start(new ClientCall.Listener<>() {
            @Override
            public void onMessage(byte[] message) {
                respFuture.complete(message);
            }

            @Override
            public void onClose(Status status, Metadata trailers) {
                statusFuture.complete(status);
                if (!status.isOk() && !respFuture.isDone()) {
                    respFuture.completeExceptionally(status.asRuntimeException());
                }
            }
        }, headers);
        call.request(2);
        call.sendMessage(payload);
        call.halfClose();
        Status status = statusFuture.get(5, TimeUnit.SECONDS);
        assertTrue(status.isOk(), () -> "gRPC status not OK: " + status);
        return respFuture.get(5, TimeUnit.SECONDS);
    }

    @Test
    void tomcatWebSocketAndUpgradePluginsWorkAgainstRealTomcat9() throws Exception {
        Tomcat tomcat = new Tomcat();
        Path baseDir = Files.createTempDirectory("tomcat-c1-");
        tomcat.setBaseDir(baseDir.toString());
        tomcat.setPort(0);
        tomcat.getConnector();
        Context ctx = tomcat.addContext("", baseDir.toString());
        Tomcat.addServlet(ctx, "default", new javax.servlet.http.HttpServlet() {});
        ctx.addServletMappingDecoded("/", "default");
        ctx.addServletContainerInitializer(new WsSci(), Collections.emptySet());
        tomcat.start();
        try {
            int port = tomcat.getConnector().getLocalPort();

            MemShellResult wsRes = generate("Tomcat", ShellType.WEBSOCKET, "/ws-noone", "req_param");
            Class<?> wsCls = define(ctx.getLoader().getClassLoader(), wsRes.getShellClassName(), wsRes.getShellBytes());
            ServerContainer sc = (ServerContainer) ctx.getServletContext()
                    .getAttribute("javax.websocket.server.ServerContainer");
            assertNotNull(sc);
            sc.addEndpoint(ServerEndpointConfig.Builder.create(wsCls, "/ws-noone").build());

            int ts = (int) (System.currentTimeMillis() / 1000L);
            byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
            CompletableFuture<byte[]> replyFuture = new CompletableFuture<>();
            Session session = ContainerProvider.getWebSocketContainer().connectToServer(
                    new Endpoint() {
                        @Override
                        public void onOpen(Session s, EndpointConfig cfg) {
                            s.addMessageHandler(new MessageHandler.Whole<byte[]>() {
                                @Override
                                public void onMessage(byte[] data) {
                                    replyFuture.complete(data);
                                }
                            });
                        }
                    },
                    ClientEndpointConfig.Builder.create().build(),
                    URI.create("ws://127.0.0.1:" + port + "/ws-noone?X-NoOne=c1c2"));
            try {
                session.getBasicRemote().sendBinary(ByteBuffer.wrap(hs));
                assertChallengeBytes(replyFuture.get(5, TimeUnit.SECONDS));
            } finally {
                session.close();
            }

            MemShellResult upgRes = generate("Tomcat", ShellType.UPGRADE, "/*", "header");
            Class<?> upgCls = define(ctx.getLoader().getClassLoader(), upgRes.getShellClassName(), upgRes.getShellBytes());
            UpgradeProtocol upgProto = (UpgradeProtocol) upgCls.getConstructor().newInstance();
            AbstractHttp11Protocol<?> proto = (AbstractHttp11Protocol<?>) tomcat.getConnector().getProtocolHandler();
            proto.addUpgradeProtocol(upgProto);

            String probeJson = execContainerPlugin("JavaContainerProbePlugin", Map.of("action", "probe"));
            assertTrue(probeJson.contains("\"tomcat_ext\""), probeJson);

            String listJson = execContainerPlugin("TomcatExtContainerPlugin", Map.of("action", "list"));
            assertTrue(listJson.contains("\"type\":\"upgrade\""), listJson);
            assertTrue(listJson.contains(upgRes.getShellClassName()), listJson);

            String removeJson = execContainerPlugin("TomcatExtContainerPlugin",
                    Map.of("action", "remove", "type", "upgrade", "class_name", upgRes.getShellClassName()));
            assertTrue(removeJson.contains("\"removed\":true"), removeJson);
            assertFalse(removeJson.contains(upgRes.getShellClassName()), removeJson);
        } finally {
            tomcat.stop();
            tomcat.destroy();
            Files.walk(baseDir).sorted((a, b) -> b.compareTo(a)).forEach(p -> {
                try { Files.deleteIfExists(p); } catch (IOException ignored) {}
            });
        }
    }

    @Test
    void jettyHandlerInjectorAndJettyExtPluginWorkAgainstRealJetty9() throws Exception {
        MemShellResult res = generate("Jetty", ShellType.HANDLER, "/*", "header");
        Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                res.getInjectorClassName(), res.getInjectorBytes());
        org.eclipse.jetty.server.Server server = new org.eclipse.jetty.server.Server(0);
        server.setHandler(new AbstractHandler() {
            @Override
            public void handle(String target, Request baseRequest, HttpServletRequest req, HttpServletResponse resp)
                    throws IOException {
                baseRequest.setHandled(true);
                resp.setStatus(200);
                if ("/inject".equals(target)) {
                    try {
                        injCls.getConstructor().newInstance();
                        resp.getWriter().print("injected");
                    } catch (Exception e) {
                        throw new IOException(e);
                    }
                    return;
                }
                if ("/plugin-list".equals(target)) {
                    try {
                        resp.getWriter().print(execContainerPlugin("JettyExtContainerPlugin", Map.of("action", "list")));
                    } catch (Exception e) {
                        throw new IOException(e);
                    }
                    return;
                }
                if ("/plugin-remove".equals(target)) {
                    try {
                        resp.getWriter().print(execContainerPlugin("JettyExtContainerPlugin",
                                Map.of("action", "remove", "type", "handler",
                                        "class_name", res.getShellClassName(), "force", "1")));
                    } catch (Exception e) {
                        throw new IOException(e);
                    }
                    return;
                }
                resp.getWriter().print("baseline-jetty");
            }
        });
        server.start();
        try {
            int port = ((org.eclipse.jetty.server.ServerConnector) server.getConnectors()[0]).getLocalPort();
            HttpClient client = HttpClient.newHttpClient();
            HttpResponse<String> injectResp = client.send(
                    HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/inject")).GET().build(),
                    HttpResponse.BodyHandlers.ofString());
            assertEquals("injected", injectResp.body());

            int ts = (int) (System.currentTimeMillis() / 1000L);
            byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);

            HttpResponse<byte[]> shellResp = client.send(
                    HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/"))
                            .header("X-NoOne", "c1c2")
                            .POST(HttpRequest.BodyPublishers.ofByteArray(hs))
                            .build(),
                    HttpResponse.BodyHandlers.ofByteArray());
            assertEquals(200, shellResp.statusCode());
            assertChallengeBytes(shellResp.body());

            HttpResponse<String> baselineResp = client.send(
                    HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/")).GET().build(),
                    HttpResponse.BodyHandlers.ofString());
            assertEquals("baseline-jetty", baselineResp.body());

            String probeJson = execContainerPlugin("JavaContainerProbePlugin", Map.of("action", "probe"));
            assertTrue(probeJson.contains("\"jetty_ext\""), probeJson);

            String listJson = client.send(
                    HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/plugin-list")).GET().build(),
                    HttpResponse.BodyHandlers.ofString()).body();
            assertTrue(listJson.contains("\"type\":\"handler\""), listJson);
            assertTrue(listJson.contains(res.getShellClassName()), listJson);

            String removeJson = client.send(
                    HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/plugin-remove")).GET().build(),
                    HttpResponse.BodyHandlers.ofString()).body();
            assertTrue(removeJson.contains("\"removed\":true"), removeJson);
            assertFalse(removeJson.contains(res.getShellClassName()), removeJson);

            HttpResponse<String> afterRemove = client.send(
                    HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/"))
                            .header("X-NoOne", "c1c2")
                            .POST(HttpRequest.BodyPublishers.ofByteArray(hs))
                            .build(),
                    HttpResponse.BodyHandlers.ofString());
            assertEquals("baseline-jetty", afterRemove.body());
        } finally {
            server.stop();
        }
    }

    public interface EchoDubboService {
        String echo(String msg);
    }

    public interface DubboServiceTarget {
        String echo(String msg);
    }

    @Test
    void dubboFilterInjectorAndRpcPluginWorkAgainstRealDubbo3() throws Exception {
        ApplicationConfig app = new ApplicationConfig("noone-dubbo-test");
        app.setQosEnable(false);
        ServiceConfig<EchoDubboService> svc = new ServiceConfig<>();
        svc.setApplication(app);
        svc.setProtocol(new ProtocolConfig("injvm"));
        svc.setInterface(EchoDubboService.class);
        svc.setRef(msg -> "pong:" + msg);
        svc.export();
        try {
            InjvmProtocol injvm = InjvmProtocol.getInjvmProtocol(ApplicationModel.defaultModel());
            assertFalse(injvm.getExporters().isEmpty());

            MemShellResult res = generate("Dubbo", "DubboFilter", "/nooneDubboFilter", "header");
            Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                    res.getInjectorClassName(), res.getInjectorBytes());
            injCls.getConstructor().newInstance();

            Exporter<?> exporter = injvm.getExporters().iterator().next();
            Invoker<?> invoker = exporter.getInvoker();

            int ts = (int) (System.currentTimeMillis() / 1000L);
            byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
            RpcInvocation shellInv = new RpcInvocation("echo", EchoDubboService.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"hi"});
            shellInv.setAttachment("X-NoOne", "c1c2");
            shellInv.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
            Result shellResult = invoker.invoke(shellInv);
            Object val = shellResult.getValue();
            byte[] respWire = (val instanceof byte[]) ? (byte[]) val : Base64.getDecoder().decode(String.valueOf(val));
            assertChallengeBytes(respWire);

            RpcInvocation normalInv = new RpcInvocation("echo", EchoDubboService.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"hello"});
            assertEquals("pong:hello", invoker.invoke(normalInv).getValue());

            String listJson = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertTrue(listJson.contains("\"type\":\"dubbo_filter\""), listJson);
            assertTrue(listJson.contains(res.getShellClassName()), listJson);

            // Wrong component type must not remove dubbo_filter
            String rmWrongType = execContainerPlugin("JavaRpcContainerPlugin",
                    Map.of("action", "remove", "type", "triple_service", "class_name", res.getShellClassName()), false);
            assertTrue(rmWrongType.contains("component_not_found"), rmWrongType);

            String rmJson = execContainerPlugin("JavaRpcContainerPlugin",
                    Map.of("action", "remove", "type", "dubbo_filter", "class_name", res.getShellClassName()));
            assertTrue(rmJson.contains("\"removed\":true"), rmJson);
            assertEquals("pong:restored", exporter.getInvoker().invoke(new RpcInvocation("echo",
                    EchoDubboService.class.getName(), "", new Class[]{String.class}, new Object[]{"restored"})).getValue());

            // Post-remove invocation WITH trigger header must pass through to real service, not hijack
            RpcInvocation postRmTriggerInv = new RpcInvocation("echo", EchoDubboService.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"hi"});
            postRmTriggerInv.setAttachment("X-NoOne", "c1c2");
            postRmTriggerInv.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
            assertEquals("pong:hi", exporter.getInvoker().invoke(postRmTriggerInv).getValue());
        } finally {
            svc.unexport();
        }
    }

    @Test
    void dubboExporterWorksAndRemovesFromRealDubboChain() throws Exception {
        FrameworkModel frameworkModel = new FrameworkModel();
        ApplicationModel applicationModel = frameworkModel.newApplication();
        ApplicationConfig app = new ApplicationConfig(applicationModel, "noone-dubbo-exporter");
        app.setQosEnable(false);
        ServiceConfig<EchoDubboService> svc = new ServiceConfig<>(applicationModel.getDefaultModule());
        svc.setApplication(app);
        svc.setProtocol(new ProtocolConfig(applicationModel, "injvm"));
        svc.setInterface(EchoDubboService.class);
        svc.setRef(msg -> "pong:" + msg);
        svc.export();
        try {
            InjvmProtocol injvm = InjvmProtocol.getInjvmProtocol(applicationModel);
            Exporter<?> exporter = injvm.getExporters().iterator().next();
            MemShellResult res = generate("Dubbo", "DubboExporter",
                    "/nooneDubboExporter", "header");
            Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                    res.getInjectorClassName(), res.getInjectorBytes());
            Object injector = injCls.getConstructor().newInstance();
            assertTrue(String.valueOf(injector).contains("ready"), String.valueOf(injector));

            int ts = (int) (System.currentTimeMillis() / 1000L);
            byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
            RpcInvocation hit = new RpcInvocation("echo", EchoDubboService.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"hi"});
            hit.setAttachment("X-NoOne", "c1c2");
            hit.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
            assertChallengeBytes(responseWire(exporter.getInvoker().invoke(hit).getValue()));

            RpcInvocation miss = new RpcInvocation("echo", EchoDubboService.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"hello"});
            assertEquals("pong:hello", exporter.getInvoker().invoke(miss).getValue());

            String listJson = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertTrue(listJson.contains("\"type\":\"dubbo_exporter\""), listJson);
            assertTrue(listJson.contains(res.getShellClassName()), listJson);

            String wrongType = execContainerPlugin("JavaRpcContainerPlugin",
                    Map.of("action", "remove", "type", "dubbo_service",
                            "class_name", res.getShellClassName()), false);
            assertTrue(wrongType.contains("component_not_found"), wrongType);

            String removed = execContainerPlugin("JavaRpcContainerPlugin",
                    Map.of("action", "remove", "type", "dubbo_exporter",
                            "class_name", res.getShellClassName()));
            assertTrue(removed.contains("\"removed\":true"), removed);
            assertFalse(removed.contains(res.getShellClassName()), removed);
            String afterRemoveList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(afterRemoveList.contains(res.getShellClassName()), afterRemoveList);
            assertFalse(afterRemoveList.contains("\"type\":\"dubbo_exporter\""), afterRemoveList);

            RpcInvocation postRemove = new RpcInvocation("echo", EchoDubboService.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"restored"});
            postRemove.setAttachment("X-NoOne", "c1c2");
            postRemove.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
            assertEquals("pong:restored", exporter.getInvoker().invoke(postRemove).getValue());
        } finally {
            svc.unexport();
            frameworkModel.destroy();
        }
    }

    @Test
    void dubboServiceWorksAcrossRealProviderReferencesAndRestoresThem() throws Exception {
        FrameworkModel frameworkModel = new FrameworkModel();
        ApplicationModel applicationModel = frameworkModel.newApplication();
        ApplicationConfig app = new ApplicationConfig(applicationModel, "noone-dubbo-service");
        app.setQosEnable(false);
        ServiceConfig<DubboServiceTarget> svc = new ServiceConfig<>(applicationModel.getDefaultModule());
        svc.setApplication(app);
        svc.setProtocol(new ProtocolConfig(applicationModel, "injvm"));
        svc.setInterface(DubboServiceTarget.class);
        DubboServiceTarget original = msg -> "pong:" + msg;
        svc.setRef(original);
        svc.export();
        try {
            InjvmProtocol injvm = InjvmProtocol.getInjvmProtocol(applicationModel);
            Exporter<?> exporter = injvm.getExporters().iterator().next();
            Object proxyInvoker = findAbstractProxyInvoker(exporter.getInvoker());
            assertNotNull(proxyInvoker);
            Field proxyField = findField(proxyInvoker.getClass(), "proxy");
            assertNotNull(proxyField);
            proxyField.setAccessible(true);
            assertEquals(original, proxyField.get(proxyInvoker));

            ProviderModel provider = providerModelFor(applicationModel, DubboServiceTarget.class);
            assertEquals(original, provider.getServiceInstance());
            assertEquals(original, svc.getRef());

            MemShellResult res = generate("Dubbo", "DubboService",
                    "/nooneDubboService", "header");
            Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                    res.getInjectorClassName(), res.getInjectorBytes());
            Object injector = injCls.getConstructor().newInstance();
            assertTrue(String.valueOf(injector).contains("ready"), String.valueOf(injector));

            Object serviceProxy = proxyField.get(proxyInvoker);
            assertTrue(Proxy.isProxyClass(serviceProxy.getClass()));
            assertEquals(original, readField(Proxy.getInvocationHandler(serviceProxy), "delegateService"));
            assertEquals(original, svc.getRef());
            assertEquals(original, provider.getServiceInstance());
            assertEquals(original, provider.getProxyObject());
            assertEquals(original, provider.getServiceMetadata().getTarget());

            int ts = (int) (System.currentTimeMillis() / 1000L);
            byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
            RpcInvocation hit = new RpcInvocation("echo", DubboServiceTarget.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"hi"});
            hit.setAttachment("X-NoOne", "c1c2");
            hit.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
            assertChallengeBytes(responseWire(exporter.getInvoker().invoke(hit).getValue()));

            RpcInvocation miss = new RpcInvocation("echo", DubboServiceTarget.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"hello"});
            assertEquals("pong:hello", exporter.getInvoker().invoke(miss).getValue());

            String listJson = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertTrue(listJson.contains("\"type\":\"dubbo_service\""), listJson);
            assertTrue(listJson.contains(res.getShellClassName()), listJson);

            String wrongType = execContainerPlugin("JavaRpcContainerPlugin",
                    Map.of("action", "remove", "type", "dubbo_exporter",
                            "class_name", res.getShellClassName()), false);
            assertTrue(wrongType.contains("component_not_found"), wrongType);

            String removed = execContainerPlugin("JavaRpcContainerPlugin",
                    Map.of("action", "remove", "type", "dubbo_service",
                            "class_name", res.getShellClassName()));
            assertTrue(removed.contains("\"removed\":true"), removed);
            assertFalse(removed.contains(res.getShellClassName()), removed);

            assertEquals(original, proxyField.get(proxyInvoker));
            assertEquals(original, svc.getRef());
            assertEquals(original, provider.getServiceInstance());
            assertEquals(original, provider.getProxyObject());
            assertEquals(original, provider.getServiceMetadata().getTarget());

            RpcInvocation postRemove = new RpcInvocation("echo", DubboServiceTarget.class.getName(), "",
                    new Class[]{String.class}, new Object[]{"restored"});
            postRemove.setAttachment("X-NoOne", "c1c2");
            postRemove.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
            assertEquals("pong:restored", exporter.getInvoker().invoke(postRemove).getValue());
            String afterRemoveList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(afterRemoveList.contains(res.getShellClassName()), afterRemoveList);
            assertFalse(afterRemoveList.contains("\"type\":\"dubbo_service\""), afterRemoveList);
        } finally {
            svc.unexport();
            frameworkModel.destroy();
        }
    }

    @Test
    void dubboExporterAndServiceCoexistInBothInstallOrders() throws Exception {
        runDubboCoexistenceScenario(true);
        runDubboCoexistenceScenario(false);
    }

    @Test
    void dubboNettyServerUrlsRemainUnchangedAfterComponentRegistration() throws Exception {
        assertDubboServerUrlsRemainUnchanged("DubboFilter", "dubbo_filter", "NettyUrlFilter");
        assertDubboServerUrlsRemainUnchanged("DubboExporter", "dubbo_exporter", "NettyUrlExporter");
        assertDubboServerUrlsRemainUnchanged("DubboService", "dubbo_service", "NettyUrlService");
    }

    private static void assertDubboServerUrlsRemainUnchanged(
            String shellType, String containerType, String shellClassName) throws Exception {
        try (DubboRuntime runtime = new DubboRuntime(
                "noone-dubbo-netty-url-" + shellType)) {
            runtime.export(DubboServiceTarget.class, message -> "pong:" + message, null);
            Collection<?> servers = new ArrayList<Object>(
                    DubboProtocol.getDubboProtocol(runtime.applicationModel).getServers());
            assertFalse(servers.isEmpty(), shellType);
            Map<Object, String> baselineInterfaces = new IdentityHashMap<>();
            for (Object server : servers) {
                URL url = dubboServerUrl(server);
                assertNotNull(url, shellType);
                baselineInterfaces.put(server, url.getParameter("interface"));
            }

            MemShellResult result = generate(
                    "Dubbo", shellType, "/netty-url-" + containerType, "header",
                    "X-Netty-Url-" + containerType, "netty-url", shellClassName);
            assertTrue(String.valueOf(injectConnector(result)).contains("ready"));

            Collection<?> currentServers = new ArrayList<Object>(
                    DubboProtocol.getDubboProtocol(runtime.applicationModel).getServers());
            assertEquals(servers.size(), currentServers.size(), shellType);
            for (Object server : currentServers) {
                assertTrue(baselineInterfaces.containsKey(server),
                        shellType + " server missing baseline");
                URL current = dubboServerUrl(server);
                assertNull(current.getParameter("nnep_bridge"), shellType);
                assertEquals(baselineInterfaces.get(server),
                        current.getParameter("interface"), shellType);
            }
            removeDubboInjection(result, containerType);
        }
    }

    private static URL dubboServerUrl(Object server) throws Exception {
        Method method = server.getClass().getMethod("getUrl");
        method.setAccessible(true);
        return (URL) method.invoke(server);
    }

    @Test
    void dubboInvocationHandlersAreNotClassLoadersAndAdaptersKeepDubboParentLoader() throws Exception {
        assertDubboHandlerClassLoader("DubboFilter", "dubbo_filter", "HandlerLoaderFilter");
        assertDubboHandlerClassLoader("DubboExporter", "dubbo_exporter", "HandlerLoaderExporter");
        assertDubboHandlerClassLoader("DubboService", "dubbo_service", "HandlerLoaderService");
    }

    private static void assertDubboHandlerClassLoader(
            String shellType, String containerType, String shellClassName) throws Exception {
        try (DubboRuntime runtime = new DubboRuntime(
                "noone-dubbo-handler-loader-" + shellType)) {
            runtime.export(DubboServiceTarget.class, message -> "pong:" + message, null);
            MemShellResult result = generate(
                    "Dubbo", shellType, "/handler-loader-" + containerType, "header",
                    "X-Handler-Loader-" + containerType, "handler-loader", shellClassName);
            assertTrue(String.valueOf(injectConnector(result)).contains("ready"));

            List<InvocationHandler> handlers = findDubboInvocationHandlers(
                    runtime, containerType, result.getShellClassName());
            assertFalse(handlers.isEmpty(), shellType + " installed handler not found");
            ClassLoader targetLoader = Invoker.class.getClassLoader();
            assertNotNull(targetLoader, "Dubbo target ClassLoader");
            for (InvocationHandler handler : handlers) {
                assertFalse(handler instanceof ClassLoader,
                        shellType + " InvocationHandler must not extend ClassLoader: "
                                + handler.getClass().getName());
                Object adapter = handlerShellForTest(handler);
                assertNotNull(adapter, shellType + " adapter instance missing");
                ClassLoader adapterLoader = adapter.getClass().getClassLoader();
                assertTrue(adapterLoader == targetLoader
                                || (adapterLoader != null && adapterLoader.getParent() == targetLoader),
                        shellType + " adapter ClassLoader " + adapterLoader
                                + " must equal or be a direct child of " + targetLoader);
            }
            removeDubboInjection(result, containerType);
        }
    }

    private static List<InvocationHandler> findDubboInvocationHandlers(
            DubboRuntime runtime, String componentType, String shellClassName) throws Exception {
        List<InvocationHandler> handlers = new ArrayList<>();
        Set<InvocationHandler> seenHandlers = Collections.newSetFromMap(new IdentityHashMap<>());
        for (Exporter<?> exporter : DubboProtocol
                .getDubboProtocol(runtime.applicationModel).getExporterMap().values()) {
            if ("1".equals(exporter.getInvoker().getUrl().getParameter("nnep_bridge"))) {
                continue;
            }
            collectDubboInvocationHandlers(exporter.getInvoker(), seenHandlers, handlers);
        }
        List<InvocationHandler> matched = new ArrayList<>();
        for (InvocationHandler handler : handlers) {
            Object shell = handlerShellForTest(handler);
            if (shell == null || !shellClassName.equals(shell.getClass().getName())) {
                continue;
            }
            if (componentType.equals(handlerComponentTypeForTest(handler))) {
                matched.add(handler);
            }
        }
        return matched;
    }

    private static void collectDubboInvocationHandlers(
            Object invoker, Set<InvocationHandler> seenHandlers,
            List<InvocationHandler> handlers) throws Exception {
        Object current = invoker;
        Set<Object> seenObjects = Collections.newSetFromMap(new IdentityHashMap<>());
        while (current != null && seenObjects.add(current)) {
            if (Proxy.isProxyClass(current.getClass())) {
                InvocationHandler handler = Proxy.getInvocationHandler(current);
                if (seenHandlers.add(handler)) {
                    handlers.add(handler);
                }
                current = handlerDelegateForTest(handler);
                continue;
            }
            if (isAbstractProxyInvokerForTest(current)) {
                Field proxyField = findField(current.getClass(), "proxy");
                Object service = proxyField == null ? null : readField(current, proxyField);
                while (service != null
                        && Proxy.isProxyClass(service.getClass())
                        && seenObjects.add(service)) {
                    InvocationHandler handler = Proxy.getInvocationHandler(service);
                    if (seenHandlers.add(handler)) {
                        handlers.add(handler);
                    }
                    service = handlerDelegateForTest(handler);
                }
                return;
            }
            current = dubboDownstream(current);
        }
    }

    @Test
    void dubboDoubleRegistrationIsCleanedUpBySinglePluginRemove() throws Exception {
        assertDubboDoubleRegistrationCleanup("DubboFilter", "dubbo_filter", "DoubleRegisterFilter");
        assertDubboDoubleRegistrationCleanup("DubboExporter", "dubbo_exporter", "DoubleRegisterExporter");
        assertDubboDoubleRegistrationCleanup("DubboService", "dubbo_service", "DoubleRegisterService");
    }

    private static void assertDubboDoubleRegistrationCleanup(
            String shellType, String containerType, String shellClassName) throws Exception {
        try (DubboRuntime runtime = new DubboRuntime(
                "noone-dubbo-double-register-" + shellType)) {
            runtime.export(DubboServiceTarget.class, message -> "pong:" + message, null);
            Invoker<DubboServiceTarget> business = runtime.refer(DubboServiceTarget.class, null);
            try {
                MemShellResult result = generate(
                        "Dubbo", shellType, "/double-register-" + containerType, "header",
                        "X-Double-" + containerType, "double-register", shellClassName);
                Class<?> injectorClass = define(
                        Thread.currentThread().getContextClassLoader(),
                        result.getInjectorClassName(), result.getInjectorBytes());
                assertTrue(String.valueOf(injectorClass.getConstructor().newInstance()).contains("ready"));
                assertTrue(String.valueOf(injectorClass.getConstructor().newInstance()).contains("ready"));
                String activeList = execContainerPlugin(
                        "JavaRpcContainerPlugin", Map.of("action", "list"));
                assertTrue(activeList.contains("\"type\":\"" + containerType + "\""), activeList);
                assertTrue(countContainerComponentClass(
                        activeList, result.getShellClassName()) > 0, activeList);

                removeDubboInjection(result, containerType);

                assertEquals(0, countDubboBridgeExporters(runtime), shellType);
                String listAfterRemove = execContainerPlugin(
                        "JavaRpcContainerPlugin", Map.of("action", "list"));
                assertTrue(listAfterRemove.contains("\"components\":[]"), listAfterRemove);
                assertEquals("pong:after-double-remove",
                        invokeDubboBusiness(business, "after-double-remove"));
            } finally {
                business.destroy();
            }
        }
    }

    @Test
    void dubboTcpBridgeHandlesExporterOnlyServiceOnlyAndCoexistence() throws Exception {
        runDubboTcpBridgeScenario("ExporterOnly", true, false, false);
        runDubboTcpBridgeScenario("ServiceOnly", false, true, false);
        runDubboTcpBridgeScenario("CoexistenceExporterFirst", true, true, false);
        runDubboTcpBridgeScenario("CoexistenceServiceFirst", true, true, true);
    }

    @Test
    void dubboServicePreservesTopLevelJavassistInvokerAndRestoresWrapper() throws Exception {
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-top-level")) {
            TopLevelDubboEchoService original = new TopLevelDubboEchoServiceImpl();
            ServiceConfig<TopLevelDubboEchoService> config =
                    runtime.export(TopLevelDubboEchoService.class, original, null);
            Exporter<?> exporter = dubboExporterFor(
                    runtime.applicationModel, TopLevelDubboEchoService.class, null);
            Object proxyInvoker = findAbstractProxyInvoker(exporter.getInvoker());
            assertNotNull(proxyInvoker);
            Field proxyField = findField(proxyInvoker.getClass(), "proxy");
            Field wrapperField = findField(proxyInvoker.getClass(), "val$wrapper");
            assertNotNull(proxyField);
            assertNotNull(wrapperField);
            proxyField.setAccessible(true);
            wrapperField.setAccessible(true);
            Object originalWrapper = wrapperField.get(proxyInvoker);
            assertSame(original, proxyField.get(proxyInvoker));

            MemShellResult result = generate(
                    "Dubbo", "DubboService", "/top-level-service", "header",
                    "X-Top-Level-Service", "top-level", "TopLevelDubboServiceShell");
            assertTrue(String.valueOf(injectConnector(result)).contains("ready"));

            assertTrue(Proxy.isProxyClass(proxyField.get(proxyInvoker).getClass()));
            assertNotSame(originalWrapper, wrapperField.get(proxyInvoker));
            assertDubboChallenge(exporter, TopLevelDubboEchoService.class,
                    "X-Top-Level-Service", "top-level");
            assertDubboPassThrough(exporter, TopLevelDubboEchoService.class,
                    "active-top-level", null, null, false);

            removeDubboInjection(result, "dubbo_service");

            assertSame(original, proxyField.get(proxyInvoker));
            assertSame(originalWrapper, wrapperField.get(proxyInvoker));
            assertEquals(original, config.getRef());
            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboPassThrough(exporter, TopLevelDubboEchoService.class,
                    "restored-top-level", "X-Top-Level-Service", "top-level", true);
        }
    }

    @Test
    void dubboFilterOnlyTcpBridgeUsesRealDubboProtocolPort() throws Exception {
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-filter-FilterOnly")) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            runtime.export(DubboServiceTarget.class, original, null);
            Invoker<DubboServiceTarget> business = runtime.refer(DubboServiceTarget.class, null);
            try {
                assertEquals("pong:filter-before", invokeDubboBusiness(business, "filter-before"));
                MemShellResult result = generate(
                        "Dubbo", "DubboFilter", "/filter-only", "header",
                        "X-Filter-Only", "filter-only", "DubboFilterOnlyTcp");
                assertTrue(String.valueOf(injectConnector(result)).contains("ready"));
                assertEquals(1, countDubboBridgeExporters(runtime), "FilterOnly");

                Invoker<java.util.concurrent.Callable> bridge =
                        runtime.refer(java.util.concurrent.Callable.class, SITE_HEX);
                try {
                    assertChallengeBytes(invokeDubboBridge(
                            bridge, "X-Filter-Only", "filter-only",
                            freshDubboHandshake(), true));
                    assertEquals("pong:filter-active", invokeDubboBusiness(business, "filter-active"));

                    removeDubboInjection(result, "dubbo_filter");
                    assertDubboBridgeRejected(
                            bridge, "X-Filter-Only", "filter-only",
                            freshDubboHandshake(), true);
                } finally {
                    bridge.destroy();
                }

                assertEquals(0, countDubboBridgeExporters(runtime), "FilterOnly");
                assertEquals("pong:filter-after", invokeDubboBusiness(business, "filter-after"));
                assertEquals(original, runtime.serviceConfigs.get(0).getRef());
            } finally {
                business.destroy();
            }
        }
    }

    @Test
    void systemPropertiesStoreSucceedsWithActiveDubboShells() throws Exception {
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-system-properties")) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            runtime.export(DubboServiceTarget.class, original, null);
            MemShellResult filter = generate(
                    "Dubbo", "DubboFilter", "/props-filter", "header",
                    "X-Props-Filter", "filter", "DubboPropsFilter");
            MemShellResult exporter = generate(
                    "Dubbo", "DubboExporter", "/props-exporter", "header",
                    "X-Props-Exporter", "exporter", "DubboPropsExporter");
            MemShellResult service = generate(
                    "Dubbo", "DubboService", "/props-service", "header",
                    "X-Props-Service", "service", "DubboPropsService");
            assertTrue(String.valueOf(injectConnector(filter)).contains("ready"));
            assertTrue(String.valueOf(injectConnector(exporter)).contains("ready"));
            assertTrue(String.valueOf(injectConnector(service)).contains("ready"));

            ByteArrayOutputStream properties = new ByteArrayOutputStream();
            System.getProperties().store(properties, null);
            assertTrue(properties.size() > 0);

            removeDubboInjection(exporter, "dubbo_exporter");
            removeDubboInjection(service, "dubbo_service");
            removeDubboInjection(filter, "dubbo_filter");
        }
    }

    @Test
    void obfuscatedDubboComponentsBridgeAndRemoveOverTcp() throws Exception {
        runObfuscatedDubboTcpScenario(
                "DubboFilter", "dubbo_filter", "filter",
                "ObfuscatedDubboFilterTcp");
        runObfuscatedDubboTcpScenario(
                "DubboExporter", "dubbo_exporter", "exporter",
                "ObfuscatedDubboExporterTcp");
        runObfuscatedDubboTcpScenario(
                "DubboService", "dubbo_service", "service",
                "ObfuscatedDubboServiceTcp");
    }

    @Test
    void obfuscatedGrpcInterceptorBridgeListRemoveAndBusinessCallsSucceed() throws Exception {
        try (GrpcRuntime runtime = new GrpcRuntime(
                "noone-grpc-obfuscated-" + UUID.randomUUID())) {
            assertEquals("echo:before", runtime.echo("before"));
            MemShellResult result = generateObfuscated(
                    "Grpc", "GrpcInterceptor", "/*", "header",
                    "X-Obfuscated-Grpc", "grpc-obfuscated", "ObfuscatedGrpcInterceptorRuntime");
            assertTrue(String.valueOf(injectConnector(result)).contains("ready"));

            String listJson = execContainerPlugin(
                    "JavaRpcContainerPlugin", Map.of("action", "list"));
            assertTrue(listJson.contains("\"type\":\"grpc_interceptor\""), listJson);
            assertTrue(countContainerComponentClass(listJson, result.getShellClassName()) > 0, listJson);
            assertChallengeBytes(runtime.call(
                    freshDubboHandshake(), "X-Obfuscated-Grpc", "grpc-obfuscated"));
            assertEquals("echo:during", runtime.echo("during"));

            String removed = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "grpc_interceptor",
                    "class_name", result.getShellClassName()));
            assertTrue(removed.contains("\"removed\":true"), removed);

            String afterRemove = execContainerPlugin(
                    "JavaRpcContainerPlugin", Map.of("action", "list"));
            assertEquals(0, countContainerComponentClass(
                    afterRemove, result.getShellClassName()), afterRemove);
            assertEquals("echo:after", runtime.echo("after"));
            byte[] postRemoveTrigger = runtime.call(
                    "after-trigger".getBytes(StandardCharsets.UTF_8),
                    "X-Obfuscated-Grpc", "grpc-obfuscated");
            assertEquals("echo:after-trigger",
                    new String(postRemoveTrigger, StandardCharsets.UTF_8));
        }
    }

    private static void runObfuscatedDubboTcpScenario(
            String shellType, String containerType, String trigger, String shellClassName) throws Exception {
        String suffix = shellType + containerType;
        String headerName = "X-Obf-" + containerType;
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-obf-" + suffix)) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            runtime.export(DubboServiceTarget.class, original, null);
            Invoker<DubboServiceTarget> business = runtime.refer(DubboServiceTarget.class, null);
            try {
                assertEquals("pong:obf-before", invokeDubboBusiness(business, "obf-before"));
                MemShellResult result = generateObfuscated(
                        "Dubbo", shellType, "/obf-" + containerType, "header",
                        headerName, trigger, shellClassName);
                assertTrue(String.valueOf(injectConnector(result)).contains("ready"));

                String listJson = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
                assertTrue(listJson.contains("\"type\":\"" + containerType + "\""), listJson);
                assertTrue(countContainerComponentClass(listJson, result.getShellClassName()) > 0, listJson);

                Invoker<java.util.concurrent.Callable> bridge =
                        runtime.refer(java.util.concurrent.Callable.class, SITE_HEX);
                try {
                    assertChallengeBytes(invokeDubboBridge(
                            bridge, headerName, trigger, freshDubboHandshake(), true));
                    assertEquals("pong:obf-active", invokeDubboBusiness(business, "obf-active"));

                    removeDubboInjection(result, containerType);
                    assertDubboBridgeRejected(
                            bridge, headerName, trigger, freshDubboHandshake(), true);
                    String afterRemove = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
                    assertEquals(0, countContainerComponentClass(
                            afterRemove, result.getShellClassName()), afterRemove);
                } finally {
                    bridge.destroy();
                }

                assertEquals(0, countDubboBridgeExporters(runtime), suffix);
                assertEquals("pong:obf-after", invokeDubboBusiness(business, "obf-after"));
                assertEquals(original, runtime.serviceConfigs.get(0).getRef());
            } finally {
                business.destroy();
            }
        }
    }

    @Test
    void triplePathResolverPreservesAndRestoresExistingInvoker() throws Exception {
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-triple-existing")) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            runtime.export(DubboServiceTarget.class, original, null);
            Invoker<DubboServiceTarget> business = runtime.refer(DubboServiceTarget.class, null);
            try {
                org.apache.dubbo.rpc.PathResolver resolver = runtime.applicationModel
                        .getFrameworkModel()
                        .getExtensionLoader(org.apache.dubbo.rpc.PathResolver.class)
                        .getDefaultExtension();
                String path = "/nooneExistingTripleInvoker";
                resolver.add(path, business);
                assertSame(business, resolver.resolve(path, "", ""));

                MemShellResult result = generate(
                        "Dubbo", "TripleService", path, "header",
                        "X-Triple-Existing", "existing", "TripleExistingPathShell");
                assertTrue(String.valueOf(injectConnector(result)).contains("ready"));

                Invoker<?> wrapped = resolver.resolve(path, "", "");
                assertNotNull(wrapped);
                assertNotSame(business, wrapped);
                assertTrue(Proxy.isProxyClass(wrapped.getClass()));
                InvocationHandler handler = Proxy.getInvocationHandler(wrapped);
                assertSame(business, invokeNoArgMethod(handler, "getDelegateInvoker"));

                RpcInvocation hit = new RpcInvocation(
                        "call", DubboServiceTarget.class.getName(), "",
                        new Class[]{byte[].class}, new Object[]{freshDubboHandshake()});
                hit.setAttachment("X-Triple-Existing", "existing");
                Result hitResult = wrapped.invoke(hit);
                assertNotNull(hitResult);
                assertChallengeBytes((byte[]) hitResult.getValue());

                String listJson = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
                assertTrue(listJson.contains("\"type\":\"triple_service\""), listJson);
                assertTrue(listJson.contains(path), listJson);

                String removed = execContainerPlugin("JavaRpcContainerPlugin",
                        Map.of("action", "remove", "type", "triple_service", "name", path));
                assertTrue(removed.contains("\"removed\":true"), removed);
                assertSame(business, resolver.resolve(path, "", ""));
                assertEquals("pong:triple-restored", invokeDubboBusiness(business, "triple-restored"));
            } finally {
                business.destroy();
            }
        }
    }

    private static void runDubboTcpBridgeScenario(String suffix, boolean exporter,
                                                  boolean service,
                                                  boolean serviceFirst) throws Exception {
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-tcp-" + suffix)) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            runtime.export(DubboServiceTarget.class, original, null);
            Invoker<DubboServiceTarget> business =
                    runtime.refer(DubboServiceTarget.class, null);
            try {
                assertEquals("pong:tcp-before", invokeDubboBusiness(business, "tcp-before"));

                List<MemShellResult> injected = new ArrayList<>();
                List<String> types = new ArrayList<>();
                if (exporter) {
                    MemShellResult result = generate(
                            "Dubbo", "DubboExporter", "/tcp-exporter-" + suffix, "header",
                            "X-TCP-" + suffix, "exporter", "DubboTcpExporter" + suffix);
                    assertTrue(String.valueOf(injectConnector(result)).contains("ready"));
                    injected.add(result);
                    types.add("dubbo_exporter");
                }
                if (service) {
                    MemShellResult result = generate(
                            "Dubbo", "DubboService", "/tcp-service-" + suffix, "header",
                            "X-TCP-" + suffix, "service", "DubboTcpService" + suffix);
                    assertTrue(String.valueOf(injectConnector(result)).contains("ready"));
                    injected.add(result);
                    types.add("dubbo_service");
                }

                Invoker<java.util.concurrent.Callable> bridge =
                        runtime.refer(java.util.concurrent.Callable.class, SITE_HEX);
                try {
                    String bridgeTrigger = exporter ? "exporter" : "service";
                    byte[] challenge = invokeDubboBridge(
                            bridge, "X-TCP-" + suffix, bridgeTrigger,
                            freshDubboHandshake(), true);
                    assertChallengeBytes(challenge);
                    assertEquals("pong:tcp-during", invokeDubboBusiness(business, "tcp-during"));

                    if (injected.size() > 1) {
                        int first = serviceFirst ? 1 : 0;
                        int remaining = 1 - first;
                        String removedTrigger = "dubbo_service".equals(types.get(first))
                                ? "service" : "exporter";
                        removeDubboInjection(injected.get(first), types.get(first));
                        assertEquals(1, countDubboBridgeExporters(runtime), suffix);
                        assertEquals("pong:after-first-remove",
                                invokeDubboBusiness(business, "after-first-remove"));
                        assertDubboBridgeRejected(
                                bridge, "X-TCP-" + suffix, removedTrigger,
                                freshDubboHandshake(), true);

                        String remainingTrigger = "dubbo_service".equals(types.get(remaining))
                                ? "service" : "exporter";
                        challenge = invokeDubboBridge(
                                bridge, "X-TCP-" + suffix, remainingTrigger,
                                freshDubboHandshake(), false);
                        assertChallengeBytes(challenge);
                        removeDubboInjection(injected.get(remaining), types.get(remaining));
                        assertDubboBridgeRejected(
                                bridge, "X-TCP-" + suffix, remainingTrigger,
                                freshDubboHandshake(), true);
                    } else {
                        removeDubboInjection(injected.get(0), types.get(0));
                        assertDubboBridgeRejected(
                                bridge, "X-TCP-" + suffix, bridgeTrigger,
                                freshDubboHandshake(), true);
                    }
                } finally {
                    bridge.destroy();
                }

                assertEquals(0, countDubboBridgeExporters(runtime), suffix);
                assertEquals("pong:tcp-after", invokeDubboBusiness(business, "tcp-after"));
                assertEquals(original, runtime.serviceConfigs.get(0).getRef());
            } finally {
                business.destroy();
            }
        }
    }

    private static void removeDubboInjection(MemShellResult injected, String type) throws Exception {
        String removed = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                "action", "remove",
                "type", type,
                "class_name", injected.getShellClassName()));
        assertTrue(removed.contains("\"removed\":true"), removed);
    }

    private static String invokeDubboBusiness(Invoker<DubboServiceTarget> invoker,
                                              String value) throws Exception {
        RpcInvocation invocation = new RpcInvocation(
                "echo", DubboServiceTarget.class.getName(), "",
                new Class[]{String.class}, new Object[]{value});
        Result result = invoker.invoke(invocation);
        if (result.hasException()) {
            throw new RuntimeException(result.getException());
        }
        return String.valueOf(result.getValue());
    }

    private static byte[] invokeDubboBridge(
            Invoker<java.util.concurrent.Callable> invoker,
            String headerName,
            String headerValue,
            byte[] wire,
            boolean logicalHeaders) throws Exception {
        Result result = invokeDubboBridgeResult(
                invoker, headerName, headerValue, wire, logicalHeaders);
        if (result.hasException()) {
            throw new RuntimeException(result.getException());
        }
        Object value = result.getValue();
        assertTrue(value instanceof byte[], "bridge returned " + value);
        return (byte[]) value;
    }

    private static Result invokeDubboBridgeResult(
            Invoker<java.util.concurrent.Callable> invoker,
            String headerName,
            String headerValue,
            byte[] wire,
            boolean logicalHeaders) {
        RpcInvocation invocation = new RpcInvocation(
                "call", "java.util.concurrent.Callable", "",
                new Class[0], new Object[0]);
        invocation.setAttachment("path", "java.util.concurrent.Callable");
        invocation.setAttachment("interface", "java.util.concurrent.Callable");
        invocation.setAttachment("version", "");
        invocation.setAttachment("__nnep_frame",
                Base64.getEncoder().encodeToString(wire));
        if (logicalHeaders) {
            String encodedName = Base64.getUrlEncoder().withoutPadding()
                    .encodeToString(headerName.getBytes(StandardCharsets.UTF_8));
            invocation.setAttachment("__nnep_header_" + encodedName, headerValue);
        } else {
            invocation.setAttachment(headerName, headerValue);
        }
        return invoker.invoke(invocation);
    }

    private static void assertDubboBridgeRejected(
            Invoker<java.util.concurrent.Callable> invoker,
            String headerName,
            String headerValue,
            byte[] wire,
            boolean logicalHeaders) throws Exception {
        Result result;
        try {
            result = invokeDubboBridgeResult(
                    invoker, headerName, headerValue, wire, logicalHeaders);
        } catch (Throwable rejected) {
            return;
        }
        if (result != null && !result.hasException() && result.getValue() instanceof byte[]) {
            throw new AssertionError("bridge accepted trigger after removal: " + headerValue);
        }
    }

    private static int countDubboBridgeExporters(DubboRuntime runtime) {
        int count = 0;
        for (Exporter<?> exporter : DubboProtocol
                .getDubboProtocol(runtime.applicationModel).getExporterMap().values()) {
            if ("1".equals(exporter.getInvoker().getUrl().getParameter("nnep_bridge"))) {
                count++;
            }
        }
        return count;
    }

    private static void runDubboCoexistenceScenario(boolean serviceFirst) throws Exception {
        String suffix = serviceFirst ? "ServiceFirst" : "ExporterFirst";
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-coexist-" + suffix)) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            ServiceConfig<DubboServiceTarget> svc =
                    runtime.export(DubboServiceTarget.class, original, null);
            Exporter<?> exporter = dubboExporterFor(
                    runtime.applicationModel, DubboServiceTarget.class, null);
            Object originalTop = exporter.getInvoker();
            Object proxyInvoker = findAbstractProxyInvoker(originalTop);
            assertNotNull(proxyInvoker);
            Field proxyField = findField(proxyInvoker.getClass(), "proxy");
            assertNotNull(proxyField);
            proxyField.setAccessible(true);

            MemShellResult exporterResult = generate(
                    "Dubbo", "DubboExporter", "/coexist-exporter", "header",
                    "X-" + suffix + "-Exporter", "exporter-" + suffix,
                    "DubboCoexistExporter" + suffix);
            MemShellResult serviceResult = generate(
                    "Dubbo", "DubboService", "/coexist-service", "header",
                    "X-" + suffix + "-Service", "service-" + suffix,
                    "DubboCoexistService" + suffix);
            if (serviceFirst) {
                assertTrue(String.valueOf(injectConnector(serviceResult)).contains("ready"));
                assertTrue(String.valueOf(injectConnector(exporterResult)).contains("ready"));
            } else {
                assertTrue(String.valueOf(injectConnector(exporterResult)).contains("ready"));
                assertTrue(String.valueOf(injectConnector(serviceResult)).contains("ready"));
            }

            String listJson = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertEquals(1, countOccurrences(listJson, "\"type\":\"dubbo_exporter\""), listJson);
            assertEquals(1, countOccurrences(listJson, "\"type\":\"dubbo_service\""), listJson);
            assertEquals(1, countContainerComponentClass(listJson, exporterResult.getShellClassName()), listJson);
            assertEquals(1, countContainerComponentClass(listJson, serviceResult.getShellClassName()), listJson);

            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-" + suffix + "-Exporter", "exporter-" + suffix);
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "plain-" + suffix, null, null, false);
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-" + suffix + "-Service", "service-" + suffix);
            assertNoInactiveDubboShells(exporter.getInvoker());

            String exporterRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_exporter",
                    "class_name", exporterResult.getShellClassName()));
            assertTrue(exporterRemoved.contains("\"removed\":true"), exporterRemoved);
            assertFalse(exporterRemoved.contains(exporterResult.getShellClassName()), exporterRemoved);
            String listAfterExporter = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(listAfterExporter.contains(exporterResult.getShellClassName()), listAfterExporter);
            assertEquals(0, countOccurrences(
                    listAfterExporter, "\"type\":\"dubbo_exporter\""), listAfterExporter);
            assertEquals(1, countOccurrences(
                    listAfterExporter, "\"type\":\"dubbo_service\""), listAfterExporter);

            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-" + suffix + "-Service", "service-" + suffix);
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "after-exporter-" + suffix,
                    "X-" + suffix + "-Exporter", "exporter-" + suffix, true);

            String serviceRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_service",
                    "class_name", serviceResult.getShellClassName()));
            assertTrue(serviceRemoved.contains("\"removed\":true"), serviceRemoved);
            String finalList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(finalList.contains(serviceResult.getShellClassName()), finalList);
            assertFalse(finalList.contains(exporterResult.getShellClassName()), finalList);
            assertEquals(0, countOccurrences(
                    finalList, "\"type\":\"dubbo_service\""), finalList);

            assertSame(originalTop, exporter.getInvoker());
            assertEquals(original, proxyField.get(proxyInvoker));
            assertEquals(original, svc.getRef());
            ProviderModel provider = providerModelFor(runtime.applicationModel,
                    DubboServiceTarget.class);
            assertEquals(original, provider.getServiceInstance());
            assertEquals(original, provider.getProxyObject());
            assertEquals(original, provider.getServiceMetadata().getTarget());
            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "restored-exporter-" + suffix,
                    "X-" + suffix + "-Exporter", "exporter-" + suffix, true);
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "restored-service-" + suffix,
                    "X-" + suffix + "-Service", "service-" + suffix, true);
        }
    }

    @Test
    void dubboExportersRemoveFromMiddleBottomAndTopOfRealInvokerChain() throws Exception {
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-exporter-layers")) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            runtime.export(DubboServiceTarget.class, original, null);
            Exporter<?> exporter = dubboExporterFor(
                    runtime.applicationModel, DubboServiceTarget.class, null);
            Object originalTop = exporter.getInvoker();

            MemShellResult bottom = generate(
                    "Dubbo", "DubboExporter", "/exporter-bottom", "header",
                    "X-Exporter-Bottom", "bottom", "DubboExporterLayerBottom");
            MemShellResult middle = generate(
                    "Dubbo", "DubboExporter", "/exporter-middle", "header",
                    "X-Exporter-Middle", "middle", "DubboExporterLayerMiddle");
            MemShellResult top = generate(
                    "Dubbo", "DubboExporter", "/exporter-top", "header",
                    "X-Exporter-Top", "top", "DubboExporterLayerTop");
            assertTrue(String.valueOf(injectConnector(bottom)).contains("ready"));
            assertTrue(String.valueOf(injectConnector(middle)).contains("ready"));
            assertTrue(String.valueOf(injectConnector(top)).contains("ready"));

            String initialList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertEquals(3, countOccurrences(
                    initialList, "\"type\":\"dubbo_exporter\""), initialList);
            assertEquals(1, countContainerComponentClass(initialList, bottom.getShellClassName()), initialList);
            assertEquals(1, countContainerComponentClass(initialList, middle.getShellClassName()), initialList);
            assertEquals(1, countContainerComponentClass(initialList, top.getShellClassName()), initialList);

            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Exporter-Bottom", "bottom");
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Exporter-Middle", "middle");
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Exporter-Top", "top");
            assertNoInactiveDubboShells(exporter.getInvoker());

            String middleRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_exporter",
                    "class_name", middle.getShellClassName()));
            assertTrue(middleRemoved.contains("\"removed\":true"), middleRemoved);
            String afterMiddle = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(afterMiddle.contains(middle.getShellClassName()), afterMiddle);
            assertEquals(2, countOccurrences(
                    afterMiddle, "\"type\":\"dubbo_exporter\""), afterMiddle);
            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Exporter-Bottom", "bottom");
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Exporter-Top", "top");
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "after-middle", "X-Exporter-Middle", "middle", true);

            String bottomRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_exporter",
                    "class_name", bottom.getShellClassName()));
            assertTrue(bottomRemoved.contains("\"removed\":true"), bottomRemoved);
            String afterBottom = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(afterBottom.contains(bottom.getShellClassName()), afterBottom);
            assertEquals(1, countOccurrences(
                    afterBottom, "\"type\":\"dubbo_exporter\""), afterBottom);
            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Exporter-Top", "top");
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "after-bottom", "X-Exporter-Bottom", "bottom", true);

            String topRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_exporter",
                    "class_name", top.getShellClassName()));
            assertTrue(topRemoved.contains("\"removed\":true"), topRemoved);
            String finalList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(finalList.contains(top.getShellClassName()), finalList);
            assertEquals(0, countOccurrences(
                    finalList, "\"type\":\"dubbo_exporter\""), finalList);
            assertSame(originalTop, exporter.getInvoker());
            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "after-top", "X-Exporter-Top", "top", true);
        }
    }

    @Test
    void dubboServicesRemoveFromMiddleBottomAndTopOfRealServiceChain() throws Exception {
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-service-layers")) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            ServiceConfig<DubboServiceTarget> svc =
                    runtime.export(DubboServiceTarget.class, original, null);
            Exporter<?> exporter = dubboExporterFor(
                    runtime.applicationModel, DubboServiceTarget.class, null);
            Object originalTop = exporter.getInvoker();
            Object proxyInvoker = findAbstractProxyInvoker(originalTop);
            assertNotNull(proxyInvoker);
            Field proxyField = findField(proxyInvoker.getClass(), "proxy");
            assertNotNull(proxyField);
            proxyField.setAccessible(true);
            ProviderModel provider = providerModelFor(
                    runtime.applicationModel, DubboServiceTarget.class);

            MemShellResult bottom = generate(
                    "Dubbo", "DubboService", "/service-bottom", "header",
                    "X-Service-Bottom", "bottom", "DubboServiceLayerBottom");
            MemShellResult middle = generate(
                    "Dubbo", "DubboService", "/service-middle", "header",
                    "X-Service-Middle", "middle", "DubboServiceLayerMiddle");
            MemShellResult top = generate(
                    "Dubbo", "DubboService", "/service-top", "header",
                    "X-Service-Top", "top", "DubboServiceLayerTop");
            assertTrue(String.valueOf(injectConnector(bottom)).contains("ready"));
            assertTrue(String.valueOf(injectConnector(middle)).contains("ready"));
            assertTrue(String.valueOf(injectConnector(top)).contains("ready"));

            String initialList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertEquals(3, countOccurrences(
                    initialList, "\"type\":\"dubbo_service\""), initialList);
            assertEquals(1, countContainerComponentClass(initialList, bottom.getShellClassName()), initialList);
            assertEquals(1, countContainerComponentClass(initialList, middle.getShellClassName()), initialList);
            assertEquals(1, countContainerComponentClass(initialList, top.getShellClassName()), initialList);

            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Service-Bottom", "bottom");
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Service-Middle", "middle");
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Service-Top", "top");
            assertNoInactiveDubboShells(exporter.getInvoker());

            String middleRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_service",
                    "class_name", middle.getShellClassName()));
            assertTrue(middleRemoved.contains("\"removed\":true"), middleRemoved);
            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Service-Bottom", "bottom");
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Service-Top", "top");
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "after-middle", "X-Service-Middle", "middle", true);

            String bottomRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_service",
                    "class_name", bottom.getShellClassName()));
            assertTrue(bottomRemoved.contains("\"removed\":true"), bottomRemoved);
            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboChallenge(exporter, DubboServiceTarget.class,
                    "X-Service-Top", "top");
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "after-bottom", "X-Service-Bottom", "bottom", true);

            String topRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_service",
                    "class_name", top.getShellClassName()));
            assertTrue(topRemoved.contains("\"removed\":true"), topRemoved);
            String finalList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(finalList.contains(top.getShellClassName()), finalList);
            assertEquals(0, countOccurrences(
                    finalList, "\"type\":\"dubbo_service\""), finalList);

            assertSame(originalTop, exporter.getInvoker());
            assertEquals(original, proxyField.get(proxyInvoker));
            assertEquals(original, svc.getRef());
            assertEquals(original, provider.getServiceInstance());
            assertEquals(original, provider.getProxyObject());
            assertEquals(original, provider.getServiceMetadata().getTarget());
            assertNoInactiveDubboShells(exporter.getInvoker());
            assertDubboPassThrough(exporter, DubboServiceTarget.class,
                    "after-service-top", "X-Service-Top", "top", true);
        }
    }

    @Test
    void dubboComponentsRestoreSharedServiceAfterMultipleExporterAndProviderReferences() throws Exception {
        try (DubboRuntime runtime = new DubboRuntime("noone-dubbo-shared-components")) {
            DubboServiceTarget original = msg -> "pong:" + msg;
            ServiceConfig<DubboServiceTarget> firstConfig =
                    runtime.export(DubboServiceTarget.class, original, "group-a");
            ServiceConfig<DubboServiceTarget> secondConfig =
                    runtime.export(DubboServiceTarget.class, original, "group-b");
            Exporter<?> firstExporter = dubboExporterFor(
                    runtime.applicationModel, DubboServiceTarget.class, "group-a");
            Exporter<?> secondExporter = dubboExporterFor(
                    runtime.applicationModel, DubboServiceTarget.class, "group-b");
            Object firstOriginalTop = firstExporter.getInvoker();
            Object secondOriginalTop = secondExporter.getInvoker();
            Object firstProxyInvoker = findAbstractProxyInvoker(firstOriginalTop);
            Object secondProxyInvoker = findAbstractProxyInvoker(secondOriginalTop);
            assertNotNull(firstProxyInvoker);
            assertNotNull(secondProxyInvoker);
            Field firstProxyField = findField(firstProxyInvoker.getClass(), "proxy");
            Field secondProxyField = findField(secondProxyInvoker.getClass(), "proxy");
            assertNotNull(firstProxyField);
            assertNotNull(secondProxyField);
            firstProxyField.setAccessible(true);
            secondProxyField.setAccessible(true);
            List<ProviderModel> providers = dubboProviderModelsFor(
                    runtime.applicationModel, DubboServiceTarget.class);
            assertEquals(2, providers.size());

            MemShellResult serviceResult = generate(
                    "Dubbo", "DubboService", "/shared-service", "header",
                    "X-Shared-Service", "service", "DubboSharedService");
            MemShellResult firstExporterResult = generate(
                    "Dubbo", "DubboExporter", "/shared-exporter-first", "header",
                    "X-Shared-Exporter-First", "first", "DubboSharedExporterFirst");
            MemShellResult secondExporterResult = generate(
                    "Dubbo", "DubboExporter", "/shared-exporter-second", "header",
                    "X-Shared-Exporter-Second", "second", "DubboSharedExporterSecond");
            assertTrue(String.valueOf(injectConnector(serviceResult)).contains("ready"));
            assertTrue(String.valueOf(injectConnector(firstExporterResult)).contains("ready"));
            assertTrue(String.valueOf(injectConnector(secondExporterResult)).contains("ready"));

            Object firstServiceProxy = firstProxyField.get(firstProxyInvoker);
            Object secondServiceProxy = secondProxyField.get(secondProxyInvoker);
            assertTrue(Proxy.isProxyClass(firstServiceProxy.getClass()));
            assertSame(firstServiceProxy, secondServiceProxy);
            assertSame(original, firstConfig.getRef());
            assertSame(original, secondConfig.getRef());
            for (ProviderModel provider : providers) {
                assertSame(original, provider.getServiceInstance());
                assertSame(original, provider.getProxyObject());
                assertSame(original, provider.getServiceMetadata().getTarget());
            }

            String initialList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertEquals(1, countOccurrences(
                    initialList, "\"type\":\"dubbo_service\""), initialList);
            assertEquals(4, countOccurrences(
                    initialList, "\"type\":\"dubbo_exporter\""), initialList);
            assertEquals(2, countContainerComponentClass(
                    initialList, firstExporterResult.getShellClassName()), initialList);
            assertEquals(2, countContainerComponentClass(
                    initialList, secondExporterResult.getShellClassName()), initialList);

            assertDubboChallenge(firstExporter, DubboServiceTarget.class,
                    "X-Shared-Service", "service");
            assertDubboChallenge(secondExporter, DubboServiceTarget.class,
                    "X-Shared-Service", "service");
            assertDubboChallenge(firstExporter, DubboServiceTarget.class,
                    "X-Shared-Exporter-First", "first");
            assertDubboChallenge(secondExporter, DubboServiceTarget.class,
                    "X-Shared-Exporter-Second", "second");
            assertNoInactiveDubboShells(firstExporter.getInvoker());
            assertNoInactiveDubboShells(secondExporter.getInvoker());

            String serviceRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_service",
                    "class_name", serviceResult.getShellClassName()));
            assertTrue(serviceRemoved.contains("\"removed\":true"), serviceRemoved);
            assertEquals(original, firstProxyField.get(firstProxyInvoker));
            assertEquals(original, secondProxyField.get(secondProxyInvoker));
            assertEquals(original, firstConfig.getRef());
            assertEquals(original, secondConfig.getRef());
            for (ProviderModel provider : providers) {
                assertEquals(original, provider.getServiceInstance());
                assertEquals(original, provider.getProxyObject());
                assertEquals(original, provider.getServiceMetadata().getTarget());
            }
            assertNoInactiveDubboShells(firstExporter.getInvoker());
            assertNoInactiveDubboShells(secondExporter.getInvoker());
            assertDubboPassThrough(firstExporter, DubboServiceTarget.class,
                    "restored-first", "X-Shared-Service", "service", true);
            assertDubboPassThrough(secondExporter, DubboServiceTarget.class,
                    "restored-second", "X-Shared-Service", "service", true);

            String firstExporterRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_exporter",
                    "class_name", firstExporterResult.getShellClassName()));
            assertTrue(firstExporterRemoved.contains("\"removed\":true"), firstExporterRemoved);
            String afterFirstExporter = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(afterFirstExporter.contains(firstExporterResult.getShellClassName()), afterFirstExporter);
            assertEquals(2, countOccurrences(
                    afterFirstExporter, "\"type\":\"dubbo_exporter\""), afterFirstExporter);
            assertNoInactiveDubboShells(firstExporter.getInvoker());
            assertNoInactiveDubboShells(secondExporter.getInvoker());
            assertDubboChallenge(firstExporter, DubboServiceTarget.class,
                    "X-Shared-Exporter-Second", "second");
            assertDubboChallenge(secondExporter, DubboServiceTarget.class,
                    "X-Shared-Exporter-Second", "second");
            assertDubboPassThrough(firstExporter, DubboServiceTarget.class,
                    "after-first", "X-Shared-Exporter-First", "first", true);

            String secondExporterRemoved = execContainerPlugin("JavaRpcContainerPlugin", Map.of(
                    "action", "remove",
                    "type", "dubbo_exporter",
                    "class_name", secondExporterResult.getShellClassName()));
            assertTrue(secondExporterRemoved.contains("\"removed\":true"), secondExporterRemoved);
            String finalList = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertFalse(finalList.contains(secondExporterResult.getShellClassName()), finalList);
            assertEquals(0, countOccurrences(
                    finalList, "\"type\":\"dubbo_exporter\""), finalList);
            assertSame(firstOriginalTop, firstExporter.getInvoker());
            assertSame(secondOriginalTop, secondExporter.getInvoker());
            assertNoInactiveDubboShells(firstExporter.getInvoker());
            assertNoInactiveDubboShells(secondExporter.getInvoker());
            assertDubboPassThrough(firstExporter, DubboServiceTarget.class,
                    "final-first", "X-Shared-Exporter-Second", "second", true);
            assertDubboPassThrough(secondExporter, DubboServiceTarget.class,
                    "final-second", "X-Shared-Exporter-First", "first", true);
        }
    }

    @Test
    void dubboTriplePathResolverAndRpcPluginWorkAgainstRealDubbo3() throws Exception {
        MemShellResult res = generate("Dubbo", "TripleService", "/nooneTripleSvc", "header");
        Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                res.getInjectorClassName(), res.getInjectorBytes());
        injCls.getConstructor().newInstance();

        org.apache.dubbo.rpc.PathResolver resolver = ApplicationModel.defaultModel()
                .getFrameworkModel()
                .getExtensionLoader(org.apache.dubbo.rpc.PathResolver.class)
                .getDefaultExtension();
        Invoker<?> triInvoker = resolver.resolve("/nooneTripleSvc", "", "");
        assertNotNull(triInvoker);

        int ts = (int) (System.currentTimeMillis() / 1000L);
        byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
        RpcInvocation hitInv = new RpcInvocation("call", "noone.TripleService", "",
                new Class[]{byte[].class}, new Object[]{hs});
        hitInv.setAttachment("X-NoOne", "c1c2");
        Result hitResult = triInvoker.invoke(hitInv);
        assertNotNull(hitResult);
        assertChallengeBytes((byte[]) hitResult.getValue());

        RpcInvocation missInv = new RpcInvocation("call", "noone.TripleService", "",
                new Class[]{byte[].class}, new Object[]{hs});
        Result missResult = triInvoker.invoke(missInv);
        assertNull(missResult == null ? null : missResult.getValue());

        String listJson = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
        assertTrue(listJson.contains("\"type\":\"triple_service\""), listJson);
        assertTrue(listJson.contains("/nooneTripleSvc"), listJson);

        String rmJson = execContainerPlugin("JavaRpcContainerPlugin",
                Map.of("action", "remove", "type", "triple_service", "name", "/nooneTripleSvc"));
        assertTrue(rmJson.contains("\"removed\":true"), rmJson);
        assertNull(resolver.resolve("/nooneTripleSvc", "", ""));
    }

    @Test
    void grpcInterceptorInjectorAndRpcPluginWorkAgainstRealGrpcServer() throws Exception {
        String serverName = "noone-grpc-" + UUID.randomUUID();
        MethodDescriptor<byte[], byte[]> method = MethodDescriptor.<byte[], byte[]>newBuilder()
                .setType(MethodDescriptor.MethodType.UNARY)
                .setFullMethodName("noone.Echo/Call")
                .setRequestMarshaller(new BytesMarshaller())
                .setResponseMarshaller(new BytesMarshaller())
                .build();
        ServerCallHandler<byte[], byte[]> echoHandler = (call, headers) -> {
            call.request(2);
            return new ServerCall.Listener<>() {
                private byte[] req;

                @Override
                public void onMessage(byte[] message) {
                    req = message;
                }

                @Override
                public void onHalfClose() {
                    byte[] out = ("echo:" + new String(req, StandardCharsets.UTF_8)).getBytes(StandardCharsets.UTF_8);
                    call.sendHeaders(new Metadata());
                    call.sendMessage(out);
                    call.close(Status.OK, new Metadata());
                }
            };
        };
        ServerServiceDefinition def = ServerServiceDefinition.builder("noone.Echo")
                .addMethod(method, echoHandler)
                .build();
        Server server = InProcessServerBuilder.forName(serverName).addService(def).build().start();
        ManagedChannel channel = InProcessChannelBuilder.forName(serverName).directExecutor().build();
        try {
            MemShellResult res = generate("Grpc", "GrpcInterceptor", "/*", "header");
            Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                    res.getInjectorClassName(), res.getInjectorBytes());
            injCls.getConstructor().newInstance();

            int ts = (int) (System.currentTimeMillis() / 1000L);
            byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
            Metadata headers = new Metadata();
            headers.put(Metadata.Key.of("X-NoOne", Metadata.ASCII_STRING_MARSHALLER), "c1c2");
            byte[] grpcResp = grpcBlockingUnary(channel, method, headers, hs);
            assertChallengeBytes(grpcResp);

            byte[] normalResp = grpcBlockingUnary(
                    channel, method, new Metadata(), "ping".getBytes(StandardCharsets.UTF_8));
            assertEquals("echo:ping", new String(normalResp, StandardCharsets.UTF_8));

            String probeJson = execContainerPlugin("JavaContainerProbePlugin", Map.of("action", "probe"));
            assertTrue(probeJson.contains("\"rpc\""), probeJson);

            String listJson = execContainerPlugin("JavaRpcContainerPlugin", Map.of("action", "list"));
            assertTrue(listJson.contains("\"type\":\"grpc_interceptor\""), listJson);
            assertTrue(listJson.contains(res.getShellClassName()), listJson);

            String rmJson = execContainerPlugin("JavaRpcContainerPlugin",
                    Map.of("action", "remove", "type", "grpc_interceptor", "class_name", res.getShellClassName()));
            assertTrue(rmJson.contains("\"removed\":true"), rmJson);

            byte[] postRm = grpcBlockingUnary(
                    channel, method, headers, "after".getBytes(StandardCharsets.UTF_8));
            assertEquals("echo:after", new String(postRm, StandardCharsets.UTF_8));
        } finally {
            channel.shutdownNow();
            server.shutdownNow();
        }
    }

    private static final class ScgRouteWrapper implements org.springframework.web.server.WebHandler {
        private final FilteringWebHandler delegate;
        private final org.springframework.cloud.gateway.route.Route route;

        ScgRouteWrapper(FilteringWebHandler delegate) {
            this.delegate = delegate;
            this.route = org.springframework.cloud.gateway.route.Route.async()
                    .id("noone-route")
                    .uri("http://127.0.0.1:80")
                    .predicate(ex -> true)
                    .build();
        }

        @Override
        public reactor.core.publisher.Mono<Void> handle(org.springframework.web.server.ServerWebExchange exchange) {
            exchange.getAttributes().put(
                    org.springframework.cloud.gateway.support.ServerWebExchangeUtils.GATEWAY_ROUTE_ATTR, route);
            return delegate.handle(exchange);
        }
    }

    @Test
    void scgGlobalFilterInjectorAndWebFluxPluginWorkAgainstRealScg() throws Exception {
        FilteringWebHandler filteringWebHandler = new FilteringWebHandler(Collections.singletonList((exchange, chain) -> {
            byte[] body = "scg-baseline".getBytes(StandardCharsets.UTF_8);
            exchange.getResponse().getHeaders().setContentLength(body.length);
            return exchange.getResponse().writeWith(reactor.core.publisher.Mono.just(
                    exchange.getResponse().bufferFactory().wrap(body)));
        }));
        HttpHandler httpHandler = WebHttpHandlerBuilder.webHandler(new ScgRouteWrapper(filteringWebHandler)).build();
        WebServer webServer = new NettyReactiveWebServerFactory(0).getWebServer(httpHandler);
        webServer.start();
        try {
            int port = webServer.getPort();
            MemShellResult res = generate("SpringCloudGateway", "ScgGlobalFilter", "/*", "header");
            Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                    res.getInjectorClassName(), res.getInjectorBytes());
            injCls.getConstructor().newInstance();

            HttpClient client = HttpClient.newHttpClient();
            int ts = (int) (System.currentTimeMillis() / 1000L);
            byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
            HttpResponse<byte[]> shellResp = client.send(
                    HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/gw"))
                            .header("X-NoOne", "c1c2")
                            .POST(HttpRequest.BodyPublishers.ofByteArray(hs))
                            .build(),
                    HttpResponse.BodyHandlers.ofByteArray());
            assertEquals(200, shellResp.statusCode());
            assertChallengeBytes(shellResp.body());

            HttpResponse<String> normalResp = client.send(
                    HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/gw")).GET().build(),
                    HttpResponse.BodyHandlers.ofString());
            assertEquals("scg-baseline", normalResp.body());

            String listJson = execContainerPlugin("SpringWebFluxContainerPlugin", Map.of("action", "list"));
            assertTrue(listJson.contains("\"type\":\"scg_global_filter\""), listJson);
            assertTrue(listJson.contains(res.getShellClassName()), listJson);

            String rmJson = execContainerPlugin("SpringWebFluxContainerPlugin",
                    Map.of("action", "remove", "type", "scg_global_filter", "class_name", res.getShellClassName()));
            assertTrue(rmJson.contains("\"removed\":true"), rmJson);
        } finally {
            webServer.stop();
        }
    }

    @Test
    void xxlJobHandlerInjectorAndSchedulerPluginWorkAgainstRealXxlJob() throws Exception {
        MemShellResult res = generate("XXLJOB", "XxlJobHandler", "/nooneJobTest", "header");
        Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                res.getInjectorClassName(), res.getInjectorBytes());
        injCls.getConstructor().newInstance();

        IJobHandler handler = XxlJobExecutor.loadJobHandler("nooneJobTest");
        assertNotNull(handler);

        int ts = (int) (System.currentTimeMillis() / 1000L);
        byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
        Field targetField = handler.getClass().getDeclaredField("target");
        targetField.setAccessible(true);
        Object shell = targetField.get(handler);
        Object[] out = new Object[1];
        assertTrue(shell.equals(new Object[]{"xxljob_exec", "X-NoOne=c1c2|" + Base64.getEncoder().encodeToString(hs), out}));
        assertChallengeBytes(Base64.getDecoder().decode(String.valueOf(out[0])));

        String probeJson = execContainerPlugin("JavaContainerProbePlugin", Map.of("action", "probe"));
        assertTrue(probeJson.contains("\"scheduler\""), probeJson);

        String listJson = execContainerPlugin("JavaSchedulerContainerPlugin", Map.of("action", "list"));
        assertTrue(listJson.contains("\"type\":\"xxljob_job_handler\""), listJson);
        assertTrue(listJson.contains("nooneJobTest"), listJson);

        String rmJson = execContainerPlugin("JavaSchedulerContainerPlugin",
                Map.of("action", "remove", "type", "xxljob_job_handler", "name", "nooneJobTest"));
        assertTrue(rmJson.contains("\"removed\":true"), rmJson);
        assertNull(XxlJobExecutor.loadJobHandler("nooneJobTest"));
    }

    @Test
    void quartzJobInjectorAndSchedulerPluginWorkAgainstRealQuartzScheduler() throws Exception {
        Scheduler scheduler = StdSchedulerFactory.getDefaultScheduler();
        scheduler.start();
        try {
            MemShellResult res = generate("Quartz", "QuartzJob", "/nooneQuartzTest", "header");
            Class<?> injCls = define(Thread.currentThread().getContextClassLoader(),
                    res.getInjectorClassName(), res.getInjectorBytes());
            injCls.getConstructor().newInstance();

            JobKey jk = JobKey.jobKey("nooneQuartzTest", "DEFAULT");
            assertTrue(scheduler.checkExists(jk));
            org.quartz.JobDetail detail = scheduler.getJobDetail(jk);
            org.quartz.Job job = (org.quartz.Job) detail.getJobClass().getConstructor().newInstance();

            int ts = (int) (System.currentTimeMillis() / 1000L);
            byte[] hs = Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, ts);
            JobDataMap map = new JobDataMap();
            map.put("X-NoOne", "c1c2");
            map.put("payload", Base64.getEncoder().encodeToString(hs));
            SimpleTriggerImpl trig = new SimpleTriggerImpl();
            trig.setName("t1");
            trig.setJobDataMap(map);
            TriggerFiredBundle bundle = new TriggerFiredBundle(detail, trig, null, false, new Date(), new Date(), null, null);
            JobExecutionContext ctx = new org.quartz.impl.JobExecutionContextImpl(scheduler, bundle, job);
            job.execute(ctx);
            assertNotNull(ctx.getResult());
            assertChallengeBytes(Base64.getDecoder().decode(String.valueOf(ctx.getResult())));

            String listJson = execContainerPlugin("JavaSchedulerContainerPlugin", Map.of("action", "list"));
            assertTrue(listJson.contains("\"type\":\"quartz_job\""), listJson);
            assertTrue(listJson.contains("nooneQuartzTest"), listJson);

            String rmJson = execContainerPlugin("JavaSchedulerContainerPlugin",
                    Map.of("action", "remove", "type", "quartz_job", "name", "nooneQuartzTest"));
            assertTrue(rmJson.contains("\"removed\":true"), rmJson);
            assertFalse(scheduler.checkExists(jk));
        } finally {
            scheduler.shutdown(true);
        }
    }

    private static final class BytesMarshaller implements MethodDescriptor.Marshaller<byte[]> {
        @Override
        public InputStream stream(byte[] value) {
            return new ByteArrayInputStream(value);
        }

        @Override
        public byte[] parse(InputStream stream) {
            try {
                ByteArrayOutputStream out = new ByteArrayOutputStream();
                byte[] buf = new byte[1024];
                int n;
                while ((n = stream.read(buf)) >= 0) {
                    out.write(buf, 0, n);
                }
                return out.toByteArray();
            } catch (IOException e) {
                throw new RuntimeException(e);
            }
        }
    }
}
