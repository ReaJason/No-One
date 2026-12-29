import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.Collection;
import java.util.Collections;
import java.util.Map;

public final class DubboFixture {
    public interface EchoDubboService {
        String echo(String value);
    }

    public static final class EchoDubboServiceImpl implements EchoDubboService {
        @Override
        public String echo(String value) {
            return "pong:" + value;
        }
    }

    private static final String GATE_HEADER = "X-NoOne-Gate";
    private static final String ROUTE_HEADER = "X-Matrix-Route";
    private static String packagePrefix;
    private static Object protocol;
    private static Class<?> rpcInvocationType;

    public static void main(String[] args) throws Exception {
        packagePrefix = loadDubbo();
        exportEchoService();
        protocol = findDubboProtocol();
        rpcInvocationType = Class.forName(packagePrefix + ".rpc.RpcInvocation");
        MatrixHttp.start(new MatrixHttp.Handler() {
            @Override
            public byte[] handle(String path, Map<String, String> headers, byte[] body) throws Exception {
                if ("/business".equals(path)) {
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/verify".equals(path)) {
                    System.getProperties().store(new java.io.ByteArrayOutputStream(), null);
                    Object response = invokeEcho("verify", null, null);
                    if (!"pong:verify".equals(String.valueOf(response))) {
                        throw new IllegalStateException("Dubbo business call failed: " + response);
                    }
                    return "{\"business_ok\":true}".getBytes(StandardCharsets.UTF_8);
                }
                if ("/wire".equals(path)) {
                    String route = header(headers, ROUTE_HEADER);
                    Object response = route.length() > 0
                            ? invokeTriple(route, headers, body)
                            : invokeEcho(invocationValue(body), headers, body);
                    return responseBytes(response);
                }
                return null;
            }
        });
    }

    private static String loadDubbo() {
        try {
            Class.forName("org.apache.dubbo.rpc.Invoker");
            return "org.apache.dubbo";
        } catch (Throwable ignored) {
            return "com.alibaba.dubbo";
        }
    }

    private static void exportEchoService() throws Exception {
        System.setProperty("dubbo.registry.address", "N/A");
        System.setProperty("dubbo.protocol.host", "0.0.0.0");
        System.setProperty("dubbo.protocol.port", "20880");
        System.setProperty("dubbo.application.qos.enable", "false");
        Class<?> applicationType = Class.forName(packagePrefix + ".config.ApplicationConfig");
        Object application = applicationType.getConstructor(String.class).newInstance("noone-matrix");
        invokeOptional(application, "setQosEnable", new Object[]{Boolean.FALSE});
        Class<?> protocolType = Class.forName(packagePrefix + ".config.ProtocolConfig");
        Object protocolConfig = protocolType.getConstructor(String.class).newInstance("dubbo");
        invokeOptional(protocolConfig, "setHost", new Object[]{"0.0.0.0"});
        invokeOptional(protocolConfig, "setPort", new Object[]{Integer.valueOf(20880)});
        Class<?> registryType = Class.forName(packagePrefix + ".config.RegistryConfig");
        Object registry = registryType.getConstructor(String.class).newInstance("N/A");
        Class<?> serviceType = Class.forName(packagePrefix + ".config.ServiceConfig");
        Object service = serviceType.getDeclaredConstructor().newInstance();
        serviceType.getMethod("setApplication", applicationType).invoke(service, application);
        serviceType.getMethod("setProtocol", protocolType).invoke(service, protocolConfig);
        invokeOptional(service, "setRegistry", new Object[]{registry});
        invokeOptional(service, "setRegistries",
                new Object[]{Collections.singletonList(registry)});
        serviceType.getMethod("setInterface", Class.class).invoke(service, EchoDubboService.class);
        serviceType.getMethod("setRef", Object.class).invoke(service, new EchoDubboServiceImpl());
        serviceType.getMethod("export").invoke(service);
    }

    private static Object findDubboProtocol() throws Exception {
        Class<?> protocolType = Class.forName(packagePrefix + ".rpc.protocol.dubbo.DubboProtocol");
        for (Method method : protocolType.getMethods()) {
            if (!"getDubboProtocol".equals(method.getName()) || !Modifier.isStatic(method.getModifiers())) {
                continue;
            }
            if (method.getParameterTypes().length == 0) {
                return method.invoke(null);
            }
            if (method.getParameterTypes().length == 1) {
                Class<?> modelType = Class.forName(packagePrefix + ".rpc.model.ApplicationModel");
                Object model = modelType.getMethod("defaultModel").invoke(null);
                return method.invoke(null, model);
            }
        }
        Class<?> extensionLoader = Class.forName(packagePrefix + ".common.extension.ExtensionLoader");
        Object loader = extensionLoader.getMethod("getExtensionLoader", Class.class).invoke(null, protocolType);
        return loader.getClass().getMethod("getExtension", String.class).invoke(loader, "dubbo");
    }

    private static Object invokeEcho(String value, Map<String, String> headers, byte[] body) throws Exception {
        Object invoker = firstInvoker();
        Object invocation = newInvocation("echo", EchoDubboService.class.getName(),
                new Class<?>[]{String.class}, new Object[]{value});
        applyHeaders(invocation, headers, body);
        Class<?> invokerInterface = Class.forName(packagePrefix + ".rpc.Invoker");
        Object result = invokerInterface.getMethod("invoke", invocationType()).invoke(invoker, invocation);
        return resultValue(result);
    }

    private static Object invokeTriple(String route, Map<String, String> headers, byte[] body) throws Exception {
        Object resolver = pathResolver();
        Object invoker = resolveTripleInvoker(resolver, route);
        if (invoker == null) {
            throw new IllegalStateException("No Dubbo triple path resolver entry for " + route);
        }
        Object invocation = newInvocation("call", "noone.TripleService", "",
                new Class<?>[]{byte[].class}, new Object[]{body});
        applyHeaders(invocation, headers, null);
        Class<?> invokerInterface = Class.forName(packagePrefix + ".rpc.Invoker");
        Object result = invokerInterface.getMethod("invoke", invocationType()).invoke(invoker, invocation);
        return resultValue(result);
    }

    private static Object resolveTripleInvoker(Object resolver, String route) throws Exception {
        for (Method method : resolver.getClass().getMethods()) {
            if (!"resolve".equals(method.getName())) {
                continue;
            }
            if (method.getParameterTypes().length == 3) {
                return method.invoke(resolver, route, "", "");
            }
            if (method.getParameterTypes().length == 1) {
                return method.invoke(resolver, route);
            }
        }
        throw new NoSuchMethodException("No compatible PathResolver.resolve method");
    }

    private static Object pathResolver() throws Exception {
        Class<?> resolverType = Class.forName(packagePrefix + ".rpc.PathResolver");
        try {
            Class<?> modelType = Class.forName(packagePrefix + ".rpc.model.ApplicationModel");
            Object model = modelType.getMethod("defaultModel").invoke(null);
            Object framework = model.getClass().getMethod("getFrameworkModel").invoke(model);
            Object loader = framework.getClass().getMethod("getExtensionLoader", Class.class)
                    .invoke(framework, resolverType);
            return loader.getClass().getMethod("getDefaultExtension").invoke(loader);
        } catch (Throwable ignored) {
            Class<?> loaderType = Class.forName(packagePrefix + ".common.extension.ExtensionLoader");
            Object loader = loaderType.getMethod("getExtensionLoader", Class.class).invoke(null, resolverType);
            return loader.getClass().getMethod("getDefaultExtension").invoke(loader);
        }
    }

    private static Object firstInvoker() throws Exception {
        try {
            Object exporters = protocol.getClass().getMethod("getExporters").invoke(protocol);
            if (exporters instanceof Collection) {
                for (Object exporter : (Collection<?>) exporters) {
                    Object invoker = exporter.getClass().getMethod("getInvoker").invoke(exporter);
                    if (!isBridgeInvoker(invoker) && isEchoInvoker(invoker)) {
                        return invoker;
                    }
                }
            }
        } catch (NoSuchMethodException ignored) {
        }
        Object exporterMap = fieldValue(protocol, "exporterMap");
        if (exporterMap instanceof Map && !((Map<?, ?>) exporterMap).isEmpty()) {
            for (Object exporter : ((Map<?, ?>) exporterMap).values()) {
                Object invoker = fieldValue(exporter, "invoker");
                if (invoker == null) {
                    try {
                        invoker = exporter.getClass().getMethod("getInvoker").invoke(exporter);
                    } catch (Throwable ignored) {
                    }
                }
                if (invoker != null && !isBridgeInvoker(invoker) && isEchoInvoker(invoker)) {
                    return invoker;
                }
            }
        }
        throw new IllegalStateException("Dubbo exporter not found");
    }

    private static boolean isEchoInvoker(Object invoker) {
        try {
            Object url = invoker.getClass().getMethod("getUrl").invoke(invoker);
            Object service = url.getClass().getMethod("getParameter", String.class)
                    .invoke(url, "interface");
            return EchoDubboService.class.getName().equals(String.valueOf(service));
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean isBridgeInvoker(Object invoker) throws Exception {
        try {
            Object url = invoker.getClass().getMethod("getUrl").invoke(invoker);
            Object bridge = url.getClass().getMethod("getParameter", String.class)
                    .invoke(url, "nnep_bridge");
            return "1".equals(String.valueOf(bridge));
        } catch (NoSuchMethodException ignored) {
            return false;
        }
    }

    private static Class<?> invocationType() throws Exception {
        return Class.forName(packagePrefix + ".rpc.Invocation");
    }

    private static Object newInvocation(String method, String service, Class<?>[] types, Object[] args)
            throws Exception {
        return newInvocation(method, service, "", types, args);
    }

    private static Object newInvocation(String method, String service, String descriptor,
                                        Class<?>[] types, Object[] args) throws Exception {
        try {
            Constructor<?> constructor = rpcInvocationType.getConstructor(
                    String.class, String.class, String.class, Class[].class, Object[].class);
            return constructor.newInstance(method, service, descriptor, types, args);
        } catch (NoSuchMethodException ignored) {
        }
        Constructor<?> constructor = rpcInvocationType.getConstructor(
                String.class, Class[].class, Object[].class);
        return constructor.newInstance(method, types, args);
    }

    private static void applyHeaders(Object invocation, Map<String, String> headers, byte[] body)
            throws Exception {
        if (headers != null) {
            for (Map.Entry<String, String> entry : headers.entrySet()) {
                setAttachment(invocation, entry.getKey(), entry.getValue());
            }
        }
        if (body != null) {
            setAttachment(invocation, "payload", Base64.getEncoder().encodeToString(body));
        }
    }

    private static void setAttachment(Object invocation, String name, String value) throws Exception {
        try {
            invocation.getClass().getMethod("setAttachment", String.class, String.class)
                    .invoke(invocation, name, value);
        } catch (NoSuchMethodException missing) {
            invocation.getClass().getMethod("setObjectAttachment", String.class, Object.class)
                    .invoke(invocation, name, value);
        }
    }

    private static Object resultValue(Object result) throws Exception {
        if (result == null) {
            return null;
        }
        Method getValue = result.getClass().getMethod("getValue");
        return getValue.invoke(result);
    }

    private static byte[] responseBytes(Object response) {
        if (response instanceof byte[]) {
            return (byte[]) response;
        }
        if (response == null) {
            throw new IllegalStateException("Dubbo shell returned no matching response");
        }
        return Base64.getDecoder().decode(String.valueOf(response));
    }

    private static String invocationValue(byte[] body) {
        return "matrix";
    }

    private static Object fieldValue(Object target, String name) throws Exception {
        for (Class<?> type = target.getClass(); type != null; type = type.getSuperclass()) {
            try {
                Field field = type.getDeclaredField(name);
                field.setAccessible(true);
                return field.get(target);
            } catch (NoSuchFieldException ignored) {
            }
        }
        return null;
    }

    private static Object invokeOptional(Object target, String name, Object[] args) {
        for (Class<?> type = target.getClass(); type != null; type = type.getSuperclass()) {
            for (Method method : type.getDeclaredMethods()) {
                if (!name.equals(method.getName())
                        || method.getParameterTypes().length != args.length) {
                    continue;
                }
                try {
                    method.setAccessible(true);
                    return method.invoke(target, args);
                } catch (Throwable ignored) {
                }
            }
        }
        return null;
    }

    private static String header(Map<String, String> headers, String name) {
        for (Map.Entry<String, String> entry : headers.entrySet()) {
            if (name.equalsIgnoreCase(entry.getKey())) {
                return entry.getValue();
            }
        }
        return "";
    }
}
