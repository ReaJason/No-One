package com.noone.javagen;

import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;
import org.junit.jupiter.api.Test;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.Opcodes;

import java.util.ArrayList;
import java.util.Base64;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.concurrent.atomic.AtomicBoolean;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class C1AndC2GeneratorIntegrationTest {

    private static final String PSK = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

    private static CliRequest request(String container, String component, int targetJdk) {
        CliRequest req = new CliRequest();
        req.schemaVersion = "noone.javagen.v1";
        req.container = container;
        req.component = component;
        req.targetJdk = targetJdk;
        req.packer = "DefaultBase64";
        req.pskHex = PSK;
        req.siteBaseIdHex = "00112233445566778899aabb";
        req.trafficMatch = new CliRequest.TrafficMatch();
        req.trafficMatch.mode = "header";
        req.trafficMatch.name = "X-NoOne";
        req.trafficMatch.value = "c1c2";
        return req;
    }

    private static MemShellResult generateRaw(String server, String shellType, int targetJdk, String urlPattern) throws Exception {
        ShellConfig.ShellConfigBuilder sb = ShellConfig.builder()
                .server(server)
                .shellTool("NoOne")
                .shellType(shellType)
                .targetJreVersion(44 + targetJdk)
                .shrink(true);
        if ("Jetty".equals(server) && (ShellType.HANDLER.equals(shellType) || ShellType.JAKARTA_HANDLER.equals(shellType))) {
            sb.serverVersion("7+");
        }
        InjectorConfig inj = InjectorConfig.builder().urlPattern(urlPattern).build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setPskHex(PSK);
        tool.setSiteBaseIdHex("00112233445566778899aabb");
        tool.setTrafficMode("header");
        tool.setTrafficName("X-NoOne");
        tool.setTrafficValue("c1c2");
        return Main.generateConnector(sb.build(), inj, tool);
    }

    @Test
    void serverCatalogIncludesAllC1AndC2Types() {
        Main.ServerCatalogResponse catalog = Main.serverCatalog();
        Main.ServerCatalogEntry tomcat = findServer(catalog, "Tomcat");
        assertTrue(tomcat.shellTypes.contains(ShellType.WEBSOCKET));
        assertTrue(tomcat.shellTypes.contains(ShellType.JAKARTA_WEBSOCKET));
        assertTrue(tomcat.shellTypes.contains(ShellType.UPGRADE));
        assertTrue(tomcat.shellTypes.contains(ShellType.PROXY_VALVE));
        assertTrue(tomcat.shellTypes.contains(ShellType.JAKARTA_PROXY_VALVE));

        Main.ServerCatalogEntry jetty = findServer(catalog, "Jetty");
        assertTrue(jetty.shellTypes.contains(ShellType.HANDLER));
        assertTrue(jetty.shellTypes.contains(ShellType.JAKARTA_HANDLER));
        assertTrue(jetty.shellTypes.contains(ShellType.WEBSOCKET));

        Main.ServerCatalogEntry weblogic = findServer(catalog, "WebLogic");
        assertTrue(weblogic.shellTypes.contains(ShellType.WEBLOGIC_AGENT_SERVLET_CONTEXT));
        assertTrue(weblogic.shellTypes.contains(ShellType.WEBSOCKET));

        Main.ServerCatalogEntry websphere = findServer(catalog, "WebSphere");
        assertTrue(websphere.shellTypes.contains(ShellType.WAS_AGENT_FILTER_MANAGER));
        assertTrue(websphere.shellTypes.contains(ShellType.WEBSOCKET));

        Main.ServerCatalogEntry webflux = findServer(catalog, "SpringWebFlux");
        assertTrue(webflux.shellTypes.contains("ScgGlobalFilter"));

        Main.ServerCatalogEntry scg = findServer(catalog, "SpringCloudGateway");
        assertTrue(scg.shellTypes.contains("ScgGlobalFilter"));

        Main.ServerCatalogEntry dubbo = findServer(catalog, "Dubbo");
        assertTrue(dubbo.shellTypes.contains("DubboFilter"));
        assertTrue(dubbo.shellTypes.contains("DubboExporter"));
        assertTrue(dubbo.shellTypes.contains("DubboService"));
        assertTrue(dubbo.shellTypes.contains("TripleService"));

        Main.ServerCatalogEntry grpc = findServer(catalog, "Grpc");
        assertTrue(grpc.shellTypes.contains("GrpcInterceptor"));
        assertTrue(grpc.shellTypes.contains("GrpcService"));

        Main.ServerCatalogEntry xxl = findServer(catalog, "XXLJOB");
        assertTrue(xxl.shellTypes.contains("NettyHandler"));
        assertTrue(xxl.shellTypes.contains("XxlJobHandler"));

        Main.ServerCatalogEntry quartz = findServer(catalog, "Quartz");
        assertTrue(quartz.shellTypes.contains("QuartzJob"));
    }

    @Test
    void dubboDeployGuidesDescribeAttachmentTrafficGate() throws Exception {
        String[] components = {"dubbo_filter", "dubbo_exporter", "dubbo_service"};
        for (String component : components) {
            CliResponse response = Main.generate(request("dubbo", component, 8));
            assertTrue(response.deployGuide.contains("Dubbo Attachment"),
                    component + " deploy guide:\n" + response.deployGuide);
            assertFalse(response.deployGuide.contains("HTTP Header"),
                    component + " deploy guide:\n" + response.deployGuide);
        }
    }

    @Test
    void c1ComponentsGenerateCleanArtifactsAndJettyHandlerDefaultsVersion() throws Exception {
        String[][] cases = {
                {"tomcat", "websocket", "Tomcat", ShellType.WEBSOCKET, "8"},
                {"tomcat", "jakarta_websocket", "Tomcat", ShellType.JAKARTA_WEBSOCKET, "17"},
                {"tomcat", "upgrade", "Tomcat", ShellType.UPGRADE, "8"},
                {"tomcat", "proxy_valve", "Tomcat", ShellType.PROXY_VALVE, "8"},
                {"tomcat", "jakarta_proxy_valve", "Tomcat", ShellType.JAKARTA_PROXY_VALVE, "17"},
                {"jetty", "handler", "Jetty", ShellType.HANDLER, "8"},
                {"jetty", "jakarta_handler", "Jetty", ShellType.JAKARTA_HANDLER, "17"},
                {"weblogic", "weblogic_agent_servlet_context", "WebLogic", ShellType.WEBLOGIC_AGENT_SERVLET_CONTEXT, "8"},
                {"websphere", "was_agent_filter_manager", "WebSphere", ShellType.WAS_AGENT_FILTER_MANAGER, "8"},
        };
        for (String[] c : cases) {
            int jdk = Integer.parseInt(c[4]);
            CliRequest req = request(c[0], c[1], jdk);
            if (c[1].contains("websocket")) {
                req.urlPattern = "/ws";
            }
            CliResponse resp = Main.generate(req);
            assertEquals(1, resp.artifacts.size(), c[0] + "/" + c[1]);
            assertNotNull(resp.artifacts.get(0).content, c[0] + "/" + c[1]);

            MemShellResult raw = generateRaw(c[2], c[3], jdk, c[1].contains("websocket") ? "/ws" : "/*");
            byte[] shellBytes = raw.getShellBytes();
            assertTrue(shellBytes.length > 0, c[0] + "/" + c[1]);

            if ("jakarta_websocket".equals(c[1])) {
                ClassReader cr = new ClassReader(shellBytes);
                assertEquals("jakarta/websocket/Endpoint", cr.getSuperName());
            } else if ("websocket".equals(c[1])) {
                ClassReader cr = new ClassReader(shellBytes);
                assertEquals("javax/websocket/Endpoint", cr.getSuperName());
            } else if ("jetty".equals(c[0]) && c[1].endsWith("handler")) {
                ClassReader cr = new ClassReader(shellBytes);
                assertTrue(cr.getSuperName().contains("AbstractHandler"), cr.getSuperName());
            }
        }
    }

    @Test
    void c2ComponentsGenerateZeroDependencyBytecodeAcrossJdk8Through25() throws Exception {
        String[][] cases = {
                {"dubbo", "dubbo_filter", "Dubbo", "DubboFilter"},
                {"dubbo", "dubbo_exporter", "Dubbo", "DubboExporter"},
                {"dubbo", "dubbo_service", "Dubbo", "DubboService"},
                {"dubbo", "triple_service", "Dubbo", "TripleService"},
                {"grpc", "grpc_interceptor", "Grpc", "GrpcInterceptor"},
                {"grpc", "grpc_service", "Grpc", "GrpcService"},
                {"spring_cloud_gateway", "scg_global_filter", "SpringCloudGateway", "ScgGlobalFilter"},
                {"spring_webflux", "scg_global_filter", "SpringWebFlux", "ScgGlobalFilter"},
                {"xxljob", "xxljob_job_handler", "XXLJOB", "XxlJobHandler"},
                {"quartz", "quartz_job", "Quartz", "QuartzJob"},
        };
        int[] jdks = {8, 17, 25};
        for (int jdk : jdks) {
            for (String[] c : cases) {
                CliRequest req = request(c[0], c[1], jdk);
                req.packer = "class";
                CliResponse resp = Main.generate(req);
                assertEquals(1, resp.artifacts.size(), c[0] + "/" + c[1] + "@" + jdk);
                CliResponse.Artifact art = resp.artifacts.get(0);
                byte[] cliInjectorBytes = Base64.getDecoder().decode(art.content);
                assertEquals(44 + jdk, readMajorVersion(cliInjectorBytes), c[0] + "/" + c[1] + " cli injector major");

                MemShellResult raw = generateRaw(c[2], c[3], jdk, "/nooneTest");
                byte[] injectorBytes = raw.getInjectorBytes();
                byte[] shellBytes = raw.getShellBytes();
                assertEquals(44 + jdk, readMajorVersion(injectorBytes), c[0] + "/" + c[1] + " injector major");
                assertEquals(44 + jdk, readMajorVersion(shellBytes), c[0] + "/" + c[1] + " shell major");

                Set<String> injRefs = collectReferencedInternalTypes(new ClassReader(injectorBytes));
                for (String ref : injRefs) {
                    assertFalse(ref.startsWith("org/apache/dubbo/"), "Forbidden direct Dubbo ref in injector: " + ref);
                    assertFalse(ref.startsWith("com/alibaba/dubbo/"), "Forbidden direct Dubbo ref in injector: " + ref);
                    assertFalse(ref.startsWith("io/grpc/"), "Forbidden direct gRPC ref in injector: " + ref);
                    assertFalse(ref.startsWith("org/quartz/"), "Forbidden direct Quartz ref in injector: " + ref);
                    assertFalse(ref.startsWith("com/xxl/job/"), "Forbidden direct XXL-JOB ref in injector: " + ref);
                    assertFalse(ref.startsWith("org/springframework/cloud/gateway/"), "Forbidden direct SCG ref in injector: " + ref);
                }

                if ("quartz_job".equals(c[1])) {
                    ClassReader shCr = new ClassReader(shellBytes);
                    boolean implementsQuartzJob = false;
                    for (String iface : shCr.getInterfaces()) {
                        if ("org/quartz/Job".equals(iface)) {
                            implementsQuartzJob = true;
                        }
                    }
                    assertTrue(implementsQuartzJob, "Quartz shell must implement org.quartz.Job");
                    List<String> methodDescs = new ArrayList<>();
                    shCr.accept(new ClassVisitor(Opcodes.ASM9) {
                        @Override
                        public org.objectweb.asm.MethodVisitor visitMethod(int access, String name, String desc, String sig, String[] ex) {
                            methodDescs.add(name + desc);
                            return null;
                        }
                    }, 0);
                    assertTrue(methodDescs.contains("execute(Lorg/quartz/JobExecutionContext;)V"));
                }
            }
        }
    }

    @Test
    void extendedServersRejectJdk6AndTreatZeroAsDefault() throws Exception {
        String[][] cases = {
                {"dubbo", "dubbo_filter"},
                {"dubbo", "dubbo_exporter"},
                {"dubbo", "dubbo_service"},
                {"dubbo", "triple_service"},
                {"grpc", "grpc_interceptor"},
                {"grpc", "grpc_service"},
                {"spring_cloud_gateway", "scg_global_filter"},
                {"spring_webflux", "scg_global_filter"},
                {"xxljob", "xxljob_job_handler"},
                {"xxljob", "xxljob_netty_handler"},
                {"quartz", "quartz_job"},
        };
        for (String[] c : cases) {
            CliRequest rejected = request(c[0], c[1], 6);
            IllegalArgumentException error = org.junit.jupiter.api.Assertions.assertThrows(
                    IllegalArgumentException.class, () -> Main.generate(rejected),
                    c[0] + "/" + c[1] + " must reject target_jdk=6");
            assertTrue(error.getMessage().contains("target_jdk=6"), error.getMessage());

            CliRequest defaulted = request(c[0], c[1], 0);
            assertTrue(Main.generate(defaulted).artifacts.size() == 1, c[0] + "/" + c[1] + " target_jdk=0");
        }
    }

    @Test
    void shrinkStripsInjectorSignaturesAndKeepsDefaultBase64BelowJvmConstantLimit() throws Exception {
        CliRequest compressed = request("dubbo", "dubbo_service", 8);
        compressed.packer = "DefaultBase64";
        compressed.shrink = true;
        CliResponse compressedResponse = Main.generate(compressed);
        String compressedPayload = compressedResponse.artifacts.get(0).content;
        byte[] strippedInjector = Base64.getDecoder().decode(compressedPayload);

        assertTrue(compressedPayload.length() < 65535, "Default Base64 length: " + compressedPayload.length());
        assertFalse(hasSignatureAttribute(strippedInjector));

        CliRequest expanded = request("dubbo", "dubbo_service", 8);
        expanded.packer = "class";
        expanded.shrink = false;
        CliResponse expandedResponse = Main.generate(expanded);
        byte[] expandedInjector = Base64.getDecoder().decode(expandedResponse.artifacts.get(0).content);
        assertTrue(hasSignatureAttribute(expandedInjector));
    }

    @Test
    void trafficProfileReqMatchRulesAreEnforcedWhenTrafficModeIsNoneAcrossNewAdapters() throws Exception {
        byte[] psk = new byte[32];
        for (int i = 0; i < psk.length; i++) psk[i] = (byte) i;
        String pskHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f";
        byte[] site = Nnep2TestVectors.defaultSiteBaseId(psk);
        String siteHex = Nnep2TestVectors.hex(site);
        int ts = (int) (System.currentTimeMillis() / 1000L);
        byte[] hs = Nnep2TestVectors.handshakeRequest(psk, site, ts);

        // 1. DubboFilter with TrafficProfile (trafficMode=none, reqMatchRules requires X-Profile-Gate=allow)
        Object dubboShell = instantiateShell("Dubbo", "DubboFilter", pskHex, siteHex,
                new String[]{"header", "X-Profile-Gate", "exact", "allow"});
        org.apache.dubbo.rpc.RpcInvocation missDubbo = new org.apache.dubbo.rpc.RpcInvocation(
                "echo", "svc", "", new Class[0], new Object[0]);
        missDubbo.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
        assertFalse(dubboShell.equals(new Object[]{"dubbo", new Object(), missDubbo, new Object[1]}),
                "DubboFilter must reject traffic when reqMatchRules do not match even if trafficMode=none");
        missDubbo.setAttachment("X-Profile-Gate", "allow");
        Object[] dubboOut = new Object[1];
        assertTrue(dubboShell.equals(new Object[]{"dubbo", new Object(), missDubbo, dubboOut}));
        assertNotNull(dubboOut[0]);

        // 2. DubboTriple with TrafficProfile
        Object tripleShell = instantiateShell("Dubbo", "TripleService", pskHex, siteHex,
                new String[]{"header", "X-Profile-Gate", "exact", "allow"});
        assertFalse(tripleShell.equals(new Object[]{"triple", java.util.Collections.emptyMap(), hs, new Object[1]}));
        Object[] triOut = new Object[1];
        assertTrue(tripleShell.equals(new Object[]{"triple",
                java.util.Collections.singletonMap("X-Profile-Gate", "allow"), hs, triOut}));
        assertNotNull(triOut[0]);

        // 3. Grpc with TrafficProfile
        Object grpcShell = instantiateShell("Grpc", "GrpcInterceptor", pskHex, siteHex,
                new String[]{"header", "X-Profile-Gate", "exact", "allow"});
        assertFalse(grpcShell.equals(new Object[]{"grpc_match", java.util.Collections.emptyMap(), null, null}));
        assertFalse(grpcShell.equals(new Object[]{"grpc_call", java.util.Collections.emptyMap(), hs, new Object[1]}));
        assertTrue(grpcShell.equals(new Object[]{"grpc_match",
                java.util.Collections.singletonMap("X-Profile-Gate", "allow"), null, null}));
        Object[] grpcOut = new Object[1];
        assertTrue(grpcShell.equals(new Object[]{"grpc_call",
                java.util.Collections.singletonMap("X-Profile-Gate", "allow"), hs, grpcOut}));
        assertNotNull(grpcOut[0]);

        // 4. XXL-JOB with TrafficProfile
        Object xxlShell = instantiateShell("XXLJOB", "XxlJobHandler", pskHex, siteHex,
                new String[]{"header", "X-Profile-Gate", "exact", "allow"});
        assertFalse(xxlShell.equals(new Object[]{"xxljob_exec",
                Base64.getEncoder().encodeToString(hs), new Object[1]}));
        Object[] xxlOut = new Object[1];
        assertTrue(xxlShell.equals(new Object[]{"xxljob_exec",
                "X-Profile-Gate=allow|" + Base64.getEncoder().encodeToString(hs), xxlOut}));
        assertNotNull(xxlOut[0]);

        // 5. Quartz with TrafficProfile
        Object quartzShell = instantiateShell("Quartz", "QuartzJob", pskHex, siteHex,
                new String[]{"header", "X-Profile-Gate", "exact", "allow"});
        org.quartz.JobDataMap missMap = new org.quartz.JobDataMap();
        missMap.put("payload", Base64.getEncoder().encodeToString(hs));
        org.quartz.JobDetail detail = org.quartz.JobBuilder.newJob(org.quartz.Job.class).withIdentity("q", "g").build();
        org.quartz.impl.triggers.SimpleTriggerImpl trig = new org.quartz.impl.triggers.SimpleTriggerImpl();
        trig.setName("t");
        trig.setJobDataMap(missMap);
        org.quartz.spi.TriggerFiredBundle bundle = new org.quartz.spi.TriggerFiredBundle(
                detail, trig, null, false, new java.util.Date(), new java.util.Date(), null, null);
        org.quartz.JobExecutionContext ctxMiss = new org.quartz.impl.JobExecutionContextImpl(null, bundle, (org.quartz.Job) quartzShell);
        quartzShell.equals(new Object[]{"quartz", ctxMiss});
        assertNull(ctxMiss.getResult(), "QuartzJob must reject unmatched JobDataMap under TrafficProfile");

        missMap.put("X-Profile-Gate", "allow");
        org.quartz.JobExecutionContext ctxHit = new org.quartz.impl.JobExecutionContextImpl(null, bundle, (org.quartz.Job) quartzShell);
        quartzShell.equals(new Object[]{"quartz", ctxHit});
        assertNotNull(ctxHit.getResult());

        // 6. Tomcat Upgrade with TrafficProfile
        org.apache.coyote.UpgradeProtocol upgradeShell = (org.apache.coyote.UpgradeProtocol)
                instantiateShell("Tomcat", ShellType.UPGRADE, pskHex, siteHex,
                        new String[]{"header", "X-Profile-Gate", "exact", "allow"});
        org.apache.coyote.Request coyoteMiss = new org.apache.coyote.Request();
        assertFalse(upgradeShell.accept(coyoteMiss));
        coyoteMiss.getMimeHeaders().addValue("X-Profile-Gate").setString("allow");
        assertTrue(upgradeShell.accept(coyoteMiss));

        // 7. Tomcat WebSocket with TrafficProfile (query rule)
        javax.websocket.Endpoint wsShell = (javax.websocket.Endpoint)
                instantiateShell("Tomcat", ShellType.WEBSOCKET, pskHex, siteHex,
                        new String[]{"query", "gate", "exact", "allow"});
        javax.websocket.Session missSession = newSessionProxy(java.util.Collections.emptyMap());
        java.lang.reflect.Method matchWs = wsShell.getClass().getDeclaredMethod("matchesWsQuery", javax.websocket.Session.class);
        matchWs.setAccessible(true);
        assertFalse((Boolean) matchWs.invoke(wsShell, missSession));
        javax.websocket.Session hitSession = newSessionProxy(
                java.util.Collections.singletonMap("gate", java.util.Collections.singletonList("allow")));
        assertTrue((Boolean) matchWs.invoke(wsShell, hitSession));
    }

    @Test
    void dubboShellsEnforceTrafficProfileRules() throws Exception {
        byte[] psk = new byte[32];
        for (int i = 0; i < psk.length; i++) psk[i] = (byte) i;
        String pskHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f";
        byte[] site = Nnep2TestVectors.defaultSiteBaseId(psk);
        String siteHex = Nnep2TestVectors.hex(site);
        int ts = (int) (System.currentTimeMillis() / 1000L);
        byte[] hs = Nnep2TestVectors.handshakeRequest(psk, site, ts);

        Object exporterShell = instantiateShell("Dubbo", "DubboExporter", pskHex, siteHex,
                new String[]{"header", "X-Profile-Gate", "exact", "allow"});
        org.apache.dubbo.rpc.RpcInvocation exporterMiss = new org.apache.dubbo.rpc.RpcInvocation(
                "echo", "svc", "", new Class[0], new Object[0]);
        exporterMiss.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
        assertFalse(exporterShell.equals(new Object[]{"dubbo", new Object(), exporterMiss, new Object[1]}));
        exporterMiss.setAttachment("X-Profile-Gate", "allow");
        Object[] exporterOut = new Object[1];
        assertTrue(exporterShell.equals(new Object[]{"dubbo", new Object(), exporterMiss, exporterOut}));
        assertNotNull(exporterOut[0]);

        Object serviceShell = instantiateShell("Dubbo", "DubboService", pskHex, siteHex,
                new String[]{"header", "X-Profile-Gate", "exact", "allow"});
        org.apache.dubbo.rpc.RpcInvocation serviceMiss = new org.apache.dubbo.rpc.RpcInvocation(
                "echo", "svc", "", new Class[]{String.class}, new Object[]{"hello"});
        serviceMiss.setAttachment("payload", Base64.getEncoder().encodeToString(hs));
        assertFalse(serviceShell.equals(new Object[]{"dubbo_service", serviceMiss, String.class, new Object[1]}));
        serviceMiss.setAttachment("X-Profile-Gate", "allow");
        Object[] serviceOut = new Object[1];
        assertTrue(serviceShell.equals(new Object[]{"dubbo_service", serviceMiss, String.class, serviceOut}));
        assertNotNull(serviceOut[0]);
    }

    private static Object instantiateShell(String server, String shellType, String pskHex,
                                           String siteHex, String[] rules) throws Exception {
        ShellConfig.ShellConfigBuilder sb = ShellConfig.builder()
                .server(server)
                .shellTool("NoOne")
                .shellType(shellType)
                .targetJreVersion(52)
                .shrink(true);
        InjectorConfig inj = InjectorConfig.builder()
                .urlPattern(ShellType.WEBSOCKET.equals(shellType) ? "/ws-rule" : "/*")
                .build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setPskHex(pskHex);
        tool.setSiteBaseIdHex(siteHex);
        tool.setTrafficMode("none");
        tool.setReqMatchRules(rules);
        MemShellResult res = Main.generateConnector(sb.build(), inj, tool);
        ClassLoader cl = new ClassLoader(C1AndC2GeneratorIntegrationTest.class.getClassLoader()) {
            Class<?> define() {
                return defineClass(res.getShellClassName(), res.getShellBytes(), 0, res.getShellBytes().length);
            }
        };
        Class<?> cls = (Class<?>) cl.getClass().getDeclaredMethod("define").invoke(cl);
        return cls.getConstructor().newInstance();
    }

    private static javax.websocket.Session newSessionProxy(java.util.Map<String, java.util.List<String>> params) {
        return (javax.websocket.Session) java.lang.reflect.Proxy.newProxyInstance(
                C1AndC2GeneratorIntegrationTest.class.getClassLoader(),
                new Class[]{javax.websocket.Session.class},
                (proxy, method, args) -> {
                    if ("getRequestParameterMap".equals(method.getName())) return params;
                    if ("getUserProperties".equals(method.getName())) return java.util.Collections.emptyMap();
                    if ("getRequestURI".equals(method.getName())) return java.net.URI.create("/ws-rule");
                    return null;
                });
    }

    private static Main.ServerCatalogEntry findServer(Main.ServerCatalogResponse catalog, String name) {
        return catalog.servers.stream()
                .filter(s -> name.equals(s.name))
                .findFirst()
                .orElseThrow(() -> new AssertionError("Missing server in catalog: " + name));
    }

    private static int readMajorVersion(byte[] classBytes) {
        return ((classBytes[6] & 0xFF) << 8) | (classBytes[7] & 0xFF);
    }

    private static Set<String> collectReferencedInternalTypes(ClassReader cr) {
        Set<String> refs = new LinkedHashSet<>();
        cr.accept(new ClassVisitor(Opcodes.ASM9) {
            @Override
            public void visit(int version, int access, String name, String signature, String superName, String[] interfaces) {
                if (superName != null) refs.add(superName);
                if (interfaces != null) {
                    for (String i : interfaces) refs.add(i);
                }
            }

            @Override
            public org.objectweb.asm.MethodVisitor visitMethod(int access, String name, String desc, String sig, String[] ex) {
                return new org.objectweb.asm.MethodVisitor(Opcodes.ASM9) {
                    @Override
                    public void visitMethodInsn(int opcode, String owner, String mName, String mDesc, boolean isInterface) {
                        refs.add(owner);
                    }

                    @Override
                    public void visitFieldInsn(int opcode, String owner, String fName, String fDesc) {
                        refs.add(owner);
                    }

                    @Override
                    public void visitTypeInsn(int opcode, String type) {
                        refs.add(type);
                    }
                };
            }
        }, 0);
        return refs;
    }

    private static boolean hasSignatureAttribute(byte[] classBytes) {
        AtomicBoolean found = new AtomicBoolean();
        new ClassReader(classBytes).accept(new ClassVisitor(Opcodes.ASM9) {
            @Override
            public void visit(
                    int version,
                    int access,
                    String name,
                    String signature,
                    String superName,
                    String[] interfaces
            ) {
                if (signature != null) {
                    found.set(true);
                }
            }

            @Override
            public org.objectweb.asm.FieldVisitor visitField(
                    int access,
                    String name,
                    String descriptor,
                    String signature,
                    Object value
            ) {
                if (signature != null) {
                    found.set(true);
                }
                return null;
            }

            @Override
            public org.objectweb.asm.MethodVisitor visitMethod(
                    int access,
                    String name,
                    String descriptor,
                    String signature,
                    String[] exceptions
            ) {
                if (signature != null) {
                    found.set(true);
                }
                return new org.objectweb.asm.MethodVisitor(Opcodes.ASM9) {
                    @Override
                    public void visitLocalVariable(
                            String localName,
                            String localDescriptor,
                            String localSignature,
                            org.objectweb.asm.Label start,
                            org.objectweb.asm.Label end,
                            int index
                    ) {
                        if (localSignature != null) {
                            found.set(true);
                        }
                    }
                };
            }
        }, 0);
        return found.get();
    }
}
