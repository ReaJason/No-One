package com.noone.javagen;

import org.junit.jupiter.api.Test;

import java.io.InputStream;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

import static org.junit.jupiter.api.Assertions.*;

class CliGeneratorTest {

    private static final String TEST_PSK = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
    private static final String FIXTURE_PSK = "404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f";
    private static final int FIXTURE_TIMESTAMP = 1796800000;
    private static final Pattern CONNECTOR_CLASS_LINE = Pattern.compile("(?m)^Connector Class: (\\S+)$");
    private static final Pattern INJECTOR_CLASS_LINE = Pattern.compile("(?m)^Injector Class: (\\S+)$");

    private static String extractGuideClass(String guide, Pattern pattern) {
        Matcher m = pattern.matcher(guide);
        assertTrue(m.find(), "missing expected class line in deployGuide:\n" + guide);
        return m.group(1);
    }

    private static CliRequest baseRequest(String container, String component, String packer) {
        CliRequest req = new CliRequest();
        req.schemaVersion = "noone.javagen.v1";
        req.container = container;
        req.component = component;
        req.targetJdk = isJakartaComponent(component) ? 17 : 8;
        req.packer = packer;
        req.urlPattern = "/*";
        req.pskHex = TEST_PSK;
        req.trafficMatch = new CliRequest.TrafficMatch();
        req.trafficMatch.mode = "header";
        req.trafficMatch.name = "X-NoOne-Gate";
        req.trafficMatch.value = "test-gate-token";
        return req;
    }

    private static byte[] decodeHex(String value) {
        byte[] bytes = new byte[value.length() / 2];
        for (int i = 0; i < bytes.length; i++) {
            bytes[i] = (byte) Integer.parseInt(value.substring(i * 2, i * 2 + 2), 16);
        }
        return bytes;
    }

    private static String hex(byte[] bytes) {
        StringBuilder out = new StringBuilder(bytes.length * 2);
        for (byte value : bytes) {
            out.append(Character.forDigit((value >>> 4) & 0xf, 16));
            out.append(Character.forDigit(value & 0xf, 16));
        }
        return out.toString();
    }

    private static Method findMethod(Class<?> type, String name) throws NoSuchMethodException {
        StringBuilder methods = new StringBuilder();
        for (Class<?> current = type; current != null; current = current.getSuperclass()) {
            for (Method method : current.getDeclaredMethods()) {
                if (name.equals(method.getName())) return method;
                methods.append(method.getName()).append(method.getReturnType()).append(';');
            }
        }
        throw new NoSuchMethodException(type.getName() + "." + name + "; methods=" + methods);
    }

    private static boolean isJakartaComponent(String component) {
        return component != null && component.toLowerCase().contains("jakarta");
    }

    @Test
    void tomcatFilterJspUsesUpstreamRandomClassNames() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("tomcat", "filter", "jsp");
        CliResponse r1 = Main.generate(req);
        CliResponse r2 = Main.generate(req);

        assertEquals("noone.javagen.v1", r1.schemaVersion);
        assertEquals("noone-nnep-2", r1.protocol);
        assertNotNull(r1.connectorSha256);
        assertEquals(64, r1.connectorSha256.length());
        assertEquals(1, r1.artifacts.size());
        assertEquals("utf8", r1.artifacts.get(0).encoding);
        assertTrue(r1.artifacts.get(0).filename.endsWith(".jsp"));
        assertTrue(r1.artifacts.get(0).content.contains("<%"));

        String adapter1 = extractGuideClass(r1.deployGuide, CONNECTOR_CLASS_LINE);
        String adapter2 = extractGuideClass(r2.deployGuide, CONNECTOR_CLASS_LINE);
        String injector1 = extractGuideClass(r1.deployGuide, INJECTOR_CLASS_LINE);
        String injector2 = extractGuideClass(r2.deployGuide, INJECTOR_CLASS_LINE);

        assertFalse(adapter1.startsWith("com.noone.gen."), adapter1);
        assertFalse(adapter1.contains("NoOne"), adapter1);
        assertFalse(injector1.startsWith("com.noone.gen."), injector1);
        assertFalse(injector1.contains("NoOne"), injector1);
        assertTrue(adapter1.endsWith("Filter"), adapter1);
        assertTrue(injector1.endsWith("Utils"), injector1);
        assertNotEquals(adapter1, adapter2);
        assertNotEquals(injector1, injector2);
        assertNotEquals(r1.artifacts.get(0).sha256, r2.artifacts.get(0).sha256);
        assertFalse(r1.deployGuide.toLowerCase().contains("shell"));
        assertFalse(r1.rollbackGuide.toLowerCase().contains("shell"));
    }

    @Test
    void explicitClassNameOverridesAdapterWithoutAppendingSuffix() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("tomcat", "filter", "jsp");
        req.className = "com.example.custom.AuditGateFilter";
        CliResponse resp = Main.generate(req);

        String adapter = extractGuideClass(resp.deployGuide, CONNECTOR_CLASS_LINE);
        String injector = extractGuideClass(resp.deployGuide, INJECTOR_CLASS_LINE);
        assertEquals("com.example.custom.AuditGateFilter", adapter);
        assertEquals("AuditGateFilter.jsp", resp.artifacts.get(0).filename);
        assertFalse(injector.startsWith("com.example.custom."), injector);
        assertFalse(injector.contains("NoOne"), injector);
    }

    @Test
    void stagedCoreConnectorUsesRandomNameSamplerClassName() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        com.reajason.javaweb.memshell.config.ShellConfig shellConfig = com.reajason.javaweb.memshell.config.ShellConfig.builder()
                .server("Tomcat")
                .shellTool("NoOne")
                .shellType("Filter")
                .targetJreVersion(52)
                .build();
        com.reajason.javaweb.memshell.config.InjectorConfig injectorConfig = com.reajason.javaweb.memshell.config.InjectorConfig.builder()
                .urlPattern("/*")
                .build();
        NoOneConnectorToolConfig toolConfig = new NoOneConnectorToolConfig();
        toolConfig.setPskHex(FIXTURE_PSK);
        toolConfig.setTrafficMode("header");
        toolConfig.setTrafficName("X-NoOne-Gate");
        toolConfig.setTrafficValue("test-gate-token");
        String sampled1 = ClassNameRandomizer.sampleConnectorClassName();
        String sampled2 = ClassNameRandomizer.sampleConnectorClassName();
        assertTrue(sampled1.endsWith("Connector"), sampled1);
        assertFalse(sampled1.contains("NoOne"), sampled1);
        assertTrue(sampled1.contains("."), sampled1);
        assertNotEquals(sampled1, sampled2);

        byte[] rawConnector = com.noone.javagen.adapter.NoOneConnectorSourceFixture.compileCurrentConnector();
        toolConfig.setSiteBaseIdHex(hex(Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK))));

        com.reajason.javaweb.memshell.MemShellResult result = Main.generateConnector(shellConfig, injectorConfig, toolConfig);
        assertFalse(result.getShellClassName().contains("NoOne"), result.getShellClassName());
        assertFalse(result.getInjectorClassName().contains("NoOne"), result.getInjectorClassName());

        ClassLoader loader = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] b) {
                return defineClass(null, b, 0, b.length);
            }
        };
        Method define = loader.getClass().getDeclaredMethod("define", byte[].class);
        define.setAccessible(true);
        Class<?> adapterCls = (Class<?>) define.invoke(loader, (Object) result.getShellBytes());
        Object adapter = adapterCls.getConstructor().newInstance();

        Object connector = com.noone.javagen.adapter.NoOneBootstrapFixture.stage(adapter, decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)), rawConnector, sampled1);
        assertEquals(49, ((rawConnector[6] & 0xFF) << 8) | (rawConnector[7] & 0xFF));

        byte[] pingWire = Nnep2TestVectors.pingRequest(decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)), FIXTURE_TIMESTAMP);
        byte[][] outHolder = new byte[1][];
        assertTrue(connector.equals(new Object[]{"frame", pingWire, outHolder, Integer.valueOf(FIXTURE_TIMESTAMP)}),
                "connector class=" + connector.getClass().getName() + ", requestLength=" + pingWire.length);
        assertNotNull(outHolder[0]);
        assertEquals("1", String.valueOf(Nnep2TestVectors.unpackResponse(outHolder[0], decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK))).get("pong")));
    }

    @Test
    void obfuscatedAdapterLoadsRenamedCoreConnector() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        java.util.Map<String, Object> obfuscationOptions = new java.util.LinkedHashMap<>();
        obfuscationOptions.put("methodBlackList", java.util.Arrays.asList(
                "getConnector", "handleBootstrapFrame", "defineBootstrapClass",
                "cfgPskHex", "cfgSiteBaseIdHex", "cfgRuntimeFlags"));
        com.reajason.javaweb.memshell.config.ShellConfig shellConfig = com.reajason.javaweb.memshell.config.ShellConfig.builder()
                .server("Tomcat")
                .shellTool("NoOne")
                .shellType("Filter")
                .targetJreVersion(52)
                .obfuscation(com.reajason.javaweb.memshell.config.ObfuscationConfig.enabled(obfuscationOptions))
                .obfuscationScope(com.reajason.javaweb.memshell.config.ObfuscationScope.ALL)
                .build();
        com.reajason.javaweb.memshell.config.InjectorConfig injectorConfig = com.reajason.javaweb.memshell.config.InjectorConfig.builder()
                .urlPattern("/*")
                .build();
        NoOneConnectorToolConfig toolConfig = new NoOneConnectorToolConfig();
        toolConfig.setPskHex(FIXTURE_PSK);
        toolConfig.setTrafficMode("header");
        toolConfig.setTrafficName("X-NoOne-Gate");
        toolConfig.setTrafficValue("test-gate-token");
        String sampled = ClassNameRandomizer.sampleConnectorClassName();
        byte[] rawConnector = com.noone.javagen.adapter.NoOneConnectorSourceFixture.compileCurrentConnector();
        toolConfig.setSiteBaseIdHex(hex(Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK))));

        com.reajason.javaweb.memshell.MemShellResult result = Main.generateConnector(shellConfig, injectorConfig, toolConfig);
        assertTrue(result.getShellBytes().length > 0);

        ClassLoader loader = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] b) {
                return defineClass(null, b, 0, b.length);
            }
        };
        Method define = loader.getClass().getDeclaredMethod("define", byte[].class);
        define.setAccessible(true);
        Class<?> adapterCls = (Class<?>) define.invoke(loader, (Object) result.getShellBytes());
        Object adapter = adapterCls.getConstructor().newInstance();

        Method getConnector = findMethod(adapterCls, "getConnector");
        getConnector.setAccessible(true);
        Object loadedConnector = com.noone.javagen.adapter.NoOneBootstrapFixture.stage(adapter,
                decodeHex(FIXTURE_PSK), Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)),
                rawConnector, sampled);
        assertNotNull(loadedConnector);
        assertEquals(sampled, loadedConnector.getClass().getName());
        byte[] pingWire = Nnep2TestVectors.pingRequest(decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)), FIXTURE_TIMESTAMP);
        byte[][] outHolder = new byte[1][];
        assertTrue(loadedConnector.equals(new Object[]{"frame", pingWire, outHolder, Integer.valueOf(FIXTURE_TIMESTAMP)}));
        assertNotNull(outHolder[0]);
        assertEquals("1", String.valueOf(Nnep2TestVectors.unpackResponse(outHolder[0], decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK))).get("pong")));

        byte[] httpPingWire = Nnep2TestVectors.pingRequest(decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)),
                (int) (System.currentTimeMillis() / 1000L));
        javax.servlet.http.HttpServletRequest req = (javax.servlet.http.HttpServletRequest) java.lang.reflect.Proxy.newProxyInstance(
                CliGeneratorTest.class.getClassLoader(),
                new Class<?>[]{javax.servlet.http.HttpServletRequest.class},
                (proxy, method, args) -> {
                    switch (method.getName()) {
                        case "getMethod": return "POST";
                        case "getContentLength": return httpPingWire.length;
                        case "getContentLengthLong": return (long) httpPingWire.length;
                        case "getHeader": return "X-NoOne-Gate".equalsIgnoreCase(String.valueOf(args[0])) ? "test-gate-token" : null;
                        case "getHeaders":
                            return "X-NoOne-Gate".equalsIgnoreCase(String.valueOf(args[0]))
                                    ? java.util.Collections.enumeration(java.util.Collections.singletonList("test-gate-token"))
                                    : java.util.Collections.emptyEnumeration();
                        case "getInputStream":
                            java.io.ByteArrayInputStream bis = new java.io.ByteArrayInputStream(httpPingWire);
                            return new javax.servlet.ServletInputStream() {
                                @Override public boolean isFinished() { return bis.available() == 0; }
                                @Override public boolean isReady() { return true; }
                                @Override public void setReadListener(javax.servlet.ReadListener l) {}
                                @Override public int read() { return bis.read(); }
                            };
                        default:
                            Class<?> rt = method.getReturnType();
                            if (rt == boolean.class) return false;
                            if (rt == int.class) return 0;
                            if (rt == long.class) return 0L;
                            return null;
                    }
                }
        );
        java.io.ByteArrayOutputStream responseBody = new java.io.ByteArrayOutputStream();
        java.util.List<String> status = new java.util.ArrayList<>();
        javax.servlet.http.HttpServletResponse resp = (javax.servlet.http.HttpServletResponse) java.lang.reflect.Proxy.newProxyInstance(
                CliGeneratorTest.class.getClassLoader(),
                new Class<?>[]{javax.servlet.http.HttpServletResponse.class},
                (proxy, method, args) -> {
                    if ("setStatus".equals(method.getName())) status.add(String.valueOf(args[0]));
                    if ("getOutputStream".equals(method.getName())) {
                        return new javax.servlet.ServletOutputStream() {
                            @Override public boolean isReady() { return true; }
                            @Override public void setWriteListener(javax.servlet.WriteListener l) {}
                            @Override public void write(int b) { responseBody.write(b); }
                        };
                    }
                    Class<?> rt = method.getReturnType();
                    if (rt == boolean.class) return false;
                    if (rt == int.class) return 0;
                    if (rt == long.class) return 0L;
                    return null;
                }
        );
        ((javax.servlet.Filter) adapter).doFilter(req, resp, (r, s) -> {});
        assertEquals(java.util.Collections.singletonList("200"), status);

        String pluginName = ClassNameRandomizer.samplePluginClassName();
        assertTrue(pluginName.endsWith("Plugin"), pluginName);
        assertTrue(pluginName.contains("."), pluginName);
    }

    @Test
    void tomcatJakartaFilterRecognizedByUpstream() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest snakeReq = baseRequest("tomcat", "jakarta_filter", "jsp");
        CliRequest upstreamReq = baseRequest("tomcat", "JakartaFilter", "jsp");
        CliResponse r1 = Main.generate(snakeReq);
        CliResponse r2 = Main.generate(upstreamReq);

        assertTrue(r1.deployGuide.contains("Target: tomcat / JakartaFilter (JDK 17)"));
        assertTrue(r2.deployGuide.contains("Target: tomcat / JakartaFilter (JDK 17)"));
        String adapter1 = extractGuideClass(r1.deployGuide, CONNECTOR_CLASS_LINE);
        String adapter2 = extractGuideClass(r2.deployGuide, CONNECTOR_CLASS_LINE);
        assertTrue(adapter1.endsWith("Filter"), adapter1);
        assertTrue(adapter2.endsWith("Filter"), adapter2);
        assertFalse(adapter1.contains("NoOne"), adapter1);
        assertFalse(adapter2.contains("NoOne"), adapter2);
    }

    @Test
    void tomcatJakartaValveClassPacker() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("tomcat", "jakarta_valve", "class");
        CliResponse resp = Main.generate(req);

        assertEquals(1, resp.artifacts.size());
        CliResponse.Artifact art = resp.artifacts.get(0);
        assertEquals("base64", art.encoding);
        assertTrue(art.filename.endsWith(".class"));
        byte[] decoded = Base64.getDecoder().decode(art.content);
        assertTrue(decoded.length > 100);
        // CAFEBABE magic
        assertEquals((byte) 0xCA, decoded[0]);
        assertEquals((byte) 0xFE, decoded[1]);
        assertEquals((byte) 0xBA, decoded[2]);
        assertEquals((byte) 0xBE, decoded[3]);
    }

    @Test
    void springMvcInterceptorAndControllerJakartaAndJavax() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliResponse r1 = Main.generate(baseRequest("spring_mvc", "spring_jakarta_interceptor", "base64"));
        assertEquals("utf8", r1.artifacts.get(0).encoding);
        assertTrue(r1.artifacts.get(0).content.length() > 100);
        assertTrue(r1.deployGuide.contains("JakartaInterceptor"));

        CliRequest ctrlReq = baseRequest("spring_mvc", "spring_controller", "jsp");
        ctrlReq.urlPattern = "/api/noone";
        ctrlReq.trafficMatch.mode = "none";
        CliResponse r2 = Main.generate(ctrlReq);
        assertEquals(1, r2.artifacts.size());
        assertTrue(r2.deployGuide.contains("/api/noone"));

        CliRequest jakartaCtrlReq = baseRequest("spring_mvc", "JakartaControllerHandler", "jsp");
        jakartaCtrlReq.urlPattern = "/api/noone-jakarta";
        jakartaCtrlReq.trafficMatch.mode = "none";
        CliResponse r3 = Main.generate(jakartaCtrlReq);
        assertEquals(1, r3.artifacts.size());
        assertTrue(r3.deployGuide.contains("JakartaControllerHandler"));
        assertTrue(r3.deployGuide.contains("/api/noone-jakarta"));
    }

    @Test
    void springWebFluxWebFilterAndNettyHandlerGeneratesArtifacts() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest filter = baseRequest("spring_webflux", "spring_webflux_filter", "class");
        CliResponse filterResponse = Main.generate(filter);
        assertEquals(1, filterResponse.artifacts.size());
        assertTrue(filterResponse.artifacts.get(0).filename.endsWith(".class"));
        CliRequest netty = baseRequest("spring_webflux", "spring_webflux_netty_handler", "class");
        CliResponse nettyResponse = Main.generate(netty);
        assertEquals(1, nettyResponse.artifacts.size());
        assertTrue(nettyResponse.artifacts.get(0).filename.endsWith(".class"));
    }

    @Test
    void jettyAndUndertowFilterReqParam() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest jReq = baseRequest("jetty", "jakarta_filter", "jsp");
        jReq.trafficMatch.mode = "req_param";
        jReq.trafficMatch.name = "nn_gate";
        jReq.trafficMatch.value = "1";
        CliResponse jResp = Main.generate(jReq);
        assertTrue(jResp.deployGuide.contains("?nn_gate=1"));
        assertTrue(jResp.deployGuide.contains("JakartaFilter"));

        CliRequest uReq = baseRequest("undertow", "listener", "base64");
        CliResponse uResp = Main.generate(uReq);
        assertEquals(1, uResp.artifacts.size());
    }

    @Test
    void extendedComponentsGenerateThroughCli() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        String[][] specs = {
                {"tomcat", "agent_filter_chain", "base64", "/*"},
                {"tomcat", "catalina_agent_context_valve", "jsp", "/*"},
                {"tomcat", "raw_websocket", "class", "/ws"},
                {"tomcat", "jakarta_raw_websocket", "class", "/ws"},
                {"jetty", "customizer", "class", "/*"},
                {"jetty", "jetty_agent_handler", "base64", "/*"},
                {"jetty", "jakarta_raw_websocket", "class", "/ws"},
                {"undertow", "undertow_agent_servlet_handler", "base64", "/*"},
                {"undertow", "raw_websocket", "class", "/ws"},
                {"undertow", "jakarta_raw_websocket", "class", "/ws"},
                {"spring_mvc", "spring_agent_framework_servlet", "class", "/*"},
                {"spring_webflux", "spring_webflux_handler_method", "class", "/*"},
                {"spring_webflux", "spring_webflux_handler_function", "class", "/noone"},
        };
        for (String[] spec : specs) {
            CliRequest req = baseRequest(spec[0], spec[1], spec[2]);
            req.urlPattern = spec[3];
            CliResponse response = Main.generate(req);
            assertEquals(1, response.artifacts.size(), spec[1]);
            assertTrue(response.deployGuide.length() > 0, spec[1]);
        }
    }

    @Test
    void packerCatalogExposesGroupedVariants() {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        Main.PackerCatalogResponse catalog = Main.packerCatalog();

        assertEquals("noone.javagen.v1", catalog.schemaVersion);
        assertTrue(catalog.packers.size() >= 30);
        assertTrue(catalog.packers.stream().anyMatch(category ->
                category.name.equals("JSP") && category.children.contains("ClassLoaderJSP")));
        assertTrue(catalog.packers.stream().anyMatch(category ->
                category.name.equals("Jar") && category.children.isEmpty()));
        assertTrue(catalog.packers.stream().anyMatch(category ->
                category.name.equals("AgentJar") && category.children.isEmpty()));
    }

    @Test
    void serverCatalogExposesSdkServersAndNoOneShellTypes() {
        Main.ServerCatalogResponse catalog = Main.serverCatalog();

        assertTrue(catalog.servers.stream().anyMatch(server -> "Tomcat".equals(server.name)));
        assertTrue(catalog.servers.stream().anyMatch(server -> "SpringWebFlux".equals(server.name)));
        assertFalse(catalog.servers.stream().anyMatch(server -> "Struts2".equals(server.name)));
        Main.ServerCatalogEntry tomcat = catalog.servers.stream()
                .filter(server -> "Tomcat".equals(server.name))
                .findFirst()
                .orElseThrow();
        assertTrue(tomcat.minimumTargetJreVersion > 0);
        assertTrue(tomcat.shellTypes.contains("Filter"));
        assertFalse(tomcat.shellTypes.contains("Upgrade"));
    }

    @Test
    void representativeRegistryPackersProduceClassifiedArtifacts() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        String[][] specs = {
                {"ClassLoaderJSP", "jakarta_filter", "utf8", ".jsp"},
                {"JSPX", "jakarta_filter", "utf8", ".jspx"},
                {"DefaultBase64", "jakarta_filter", "utf8", ".b64.txt"},
                {"GzipBase64", "jakarta_filter", "utf8", ".b64.txt"},
                {"SpELSpringGzip", "jakarta_filter", "utf8", ".txt"},
                {"JavaCommonsBeanutils19", "jakarta_filter", "base64", ".serialized.bin"},
                {"Jar", "jakarta_filter", "base64", "Payload.jar"},
                {"AgentJar", "agent_filter_chain", "base64", "Agent.jar"},
        };
        for (String[] spec : specs) {
            CliResponse response = Main.generate(
                    baseRequest("tomcat", spec[1], spec[0]));
            assertEquals(1, response.artifacts.size(), spec[0]);
            CliResponse.Artifact artifact = response.artifacts.get(0);
            assertEquals(spec[2], artifact.encoding, spec[0]);
            assertTrue(artifact.filename.endsWith(spec[3]), spec[0] + ": " + artifact.filename);
        }
    }

    @Test
    void emptyPackerDefaultsToDefaultBase64() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliResponse defaultResp = Main.generate(baseRequest("tomcat", "jakarta_filter", ""));
        CliResponse explicitResp = Main.generate(baseRequest("tomcat", "jakarta_filter", "DefaultBase64"));

        assertEquals(1, defaultResp.artifacts.size());
        assertTrue(defaultResp.artifacts.get(0).filename.endsWith(".b64.txt"));
        assertEquals("utf8", defaultResp.artifacts.get(0).encoding);
        assertTrue(defaultResp.deployGuide.contains("Packer: DefaultBase64"));
        assertTrue(explicitResp.deployGuide.contains("Packer: DefaultBase64"));
        byte[] decodedDefault = Base64.getDecoder().decode(defaultResp.artifacts.get(0).content.trim());
        byte[] decodedExplicit = Base64.getDecoder().decode(explicitResp.artifacts.get(0).content.trim());
        assertEquals((byte) 0xCA, decodedDefault[0]);
        assertEquals((byte) 0xFE, decodedDefault[1]);
        assertEquals((byte) 0xCA, decodedExplicit[0]);
        assertEquals((byte) 0xFE, decodedExplicit[1]);
    }

    @Test
    void rejectsInvalidCombinations() {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest badPsk = baseRequest("tomcat", "filter", "jsp");
        badPsk.pskHex = "not-hex";
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badPsk));

        CliRequest badValve = baseRequest("jetty", "valve", "jsp");
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badValve));

        CliRequest badJakartaValve = baseRequest("jetty", "jakarta_valve", "jsp");
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badJakartaValve));

        CliRequest badNoneGate = baseRequest("tomcat", "filter", "jsp");
        badNoneGate.trafficMatch.mode = "none";
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badNoneGate));

        CliRequest badJakartaNoneGate = baseRequest("tomcat", "jakarta_filter", "jsp");
        badJakartaNoneGate.trafficMatch.mode = "none";
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badJakartaNoneGate));

        CliRequest.TrafficProfile emptyMatchProfile = new CliRequest.TrafficProfile();
        emptyMatchProfile.id = "nnep-http-raw-v1";
        emptyMatchProfile.hash = TEST_PSK;
        emptyMatchProfile.request = new CliRequest.RequestSpec();
        emptyMatchProfile.request.method = "POST";
        emptyMatchProfile.request.encoding = "raw";
        emptyMatchProfile.request.match = new CliRequest.TrafficRule[0];
        emptyMatchProfile.request.carrier = new CliRequest.Carrier();
        emptyMatchProfile.request.carrier.type = "raw_body";
        emptyMatchProfile.response = new CliRequest.ResponseSpec();
        emptyMatchProfile.response.statusCode = 200;
        emptyMatchProfile.response.encoding = "raw";
        emptyMatchProfile.response.carrier = new CliRequest.Carrier();
        emptyMatchProfile.response.carrier.type = "raw_body";

        CliRequest ungatedProfileFilter = baseRequest("tomcat", "jakarta_filter", "jsp");
        ungatedProfileFilter.trafficMatch = null;
        ungatedProfileFilter.trafficProfile = emptyMatchProfile;
        IllegalArgumentException ungatedEx = assertThrows(IllegalArgumentException.class, () -> Main.generate(ungatedProfileFilter));
        assertTrue(ungatedEx.getMessage().contains("traffic_match is required"), ungatedEx.getMessage());

        CliRequest gatedProfileFilter = baseRequest("tomcat", "jakarta_filter", "jsp");
        gatedProfileFilter.trafficMatch = null;
        gatedProfileFilter.trafficProfile = new CliRequest.TrafficProfile();
        gatedProfileFilter.trafficProfile.id = "nnep-gated-v1";
        gatedProfileFilter.trafficProfile.hash = TEST_PSK;
        gatedProfileFilter.trafficProfile.request = new CliRequest.RequestSpec();
        gatedProfileFilter.trafficProfile.request.method = "POST";
        gatedProfileFilter.trafficProfile.request.encoding = "raw";
        gatedProfileFilter.trafficProfile.request.carrier = new CliRequest.Carrier();
        gatedProfileFilter.trafficProfile.request.carrier.type = "raw_body";
        CliRequest.TrafficRule rule = new CliRequest.TrafficRule();
        rule.location = "header";
        rule.name = "X-Api-Channel";
        rule.op = "exact";
        rule.value = "sync";
        gatedProfileFilter.trafficProfile.request.match = new CliRequest.TrafficRule[]{rule};
        gatedProfileFilter.trafficProfile.response = emptyMatchProfile.response;
        assertDoesNotThrow(() -> Main.generate(gatedProfileFilter));

        CliRequest ungatedStandalone = baseRequest("tomcat", "jakarta_servlet", "jsp");
        ungatedStandalone.urlPattern = "/noone";
        ungatedStandalone.trafficMatch = null;
        ungatedStandalone.trafficProfile = emptyMatchProfile;
        assertDoesNotThrow(() -> Main.generate(ungatedStandalone));
    }

    @Test
    void redactSecretsScrubsPskFromErrorMessages() {
        String rawInput = "{\"psk_hex\":\"" + TEST_PSK + "\",\"bad\":}";
        String errWithField = "Expected value at line 1 near \"psk_hex\":\"" + TEST_PSK + "\"";
        String redactedField = Main.redactSecrets(errWithField, null, rawInput);
        assertFalse(redactedField.contains(TEST_PSK));
        assertTrue(redactedField.contains("[REDACTED]"));

        String errWithUpper = "Failure involving " + TEST_PSK.toUpperCase();
        String redactedUpper = Main.redactSecrets(errWithUpper, TEST_PSK, null);
        assertFalse(redactedUpper.toLowerCase().contains(TEST_PSK));
        assertTrue(redactedUpper.contains("[REDACTED]"));

        String errWithCorruptedJson = "Unexpected token " + TEST_PSK;
        String redactedRawHex = Main.redactSecrets(errWithCorruptedJson, null, "{bad_key:" + TEST_PSK + "}");
        assertFalse(redactedRawHex.contains(TEST_PSK));
        assertTrue(redactedRawHex.contains("[REDACTED]"));

        String unrelated = "unsupported container: unknown";
        assertEquals(unrelated, Main.redactSecrets(unrelated, TEST_PSK, rawInput));
    }
}
