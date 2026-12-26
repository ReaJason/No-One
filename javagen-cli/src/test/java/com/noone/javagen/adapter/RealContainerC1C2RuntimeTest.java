package com.noone.javagen.adapter;

import com.noone.javagen.Main;
import com.noone.javagen.Nnep2TestVectors;
import com.noone.javagen.NoOneConnectorToolConfig;
import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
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
import org.apache.dubbo.rpc.Exporter;
import org.apache.dubbo.rpc.Invoker;
import org.apache.dubbo.rpc.Result;
import org.apache.dubbo.rpc.RpcInvocation;
import org.apache.dubbo.rpc.model.ApplicationModel;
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
import java.lang.reflect.Method;
import java.net.URI;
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
import java.util.Collections;
import java.util.Date;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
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
        ShellConfig.ShellConfigBuilder sb = ShellConfig.builder()
                .server(server)
                .shellTool("NoOne")
                .shellType(shellType)
                .targetJreVersion(52)
                .shrink(true);
        if ("Jetty".equals(server) && ShellType.HANDLER.equals(shellType)) {
            sb.serverVersion("7+");
        }
        InjectorConfig inj = InjectorConfig.builder().urlPattern(urlPattern).build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setPskHex(PSK_HEX);
        tool.setSiteBaseIdHex(SITE_HEX);
        tool.setTrafficMode(mode);
        tool.setTrafficName("X-NoOne");
        tool.setTrafficValue("c1c2");
        return Main.generateConnector(sb.build(), inj, tool);
    }

    private static Class<?> define(ClassLoader cl, String name, byte[] bytes) throws Exception {
        Method m = ClassLoader.class.getDeclaredMethod("defineClass", String.class, byte[].class, int.class, int.class);
        m.setAccessible(true);
        return (Class<?>) m.invoke(cl, name, bytes, 0, bytes.length);
    }

    private static String execContainerPlugin(String pluginName, Map<String, Object> args) throws Exception {
        return execContainerPlugin(pluginName, args, true);
    }

    private static String execContainerPlugin(String pluginName, Map<String, Object> args, boolean expectOk) throws Exception {
        Path pluginFile = Paths.get("..", "plugins", "java_container", "java", pluginName + ".java").normalize();
        if (!Files.exists(pluginFile)) {
            pluginFile = Paths.get("plugins", "java_container", "java", pluginName + ".java").normalize();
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

    private static void assertChallengeBytes(byte[] responseWire) throws Exception {
        assertNotNull(responseWire);
        byte[] plain = NoOneBootstrapFixture.decryptResponse(responseWire, PSK, SITE_BASE_ID);
        assertEquals(24, plain.length);
        assertEquals('N', plain[0]);
        assertEquals('N', plain[1]);
        assertEquals('B', plain[2]);
        assertEquals('S', plain[3]);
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
