package com.noone.javagen;

import org.junit.jupiter.api.Test;

import java.nio.charset.StandardCharsets;
import java.util.Base64;

import static org.junit.jupiter.api.Assertions.*;

class CliGeneratorTest {

    private static final String TEST_PSK = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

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

    private static boolean isJakartaComponent(String component) {
        return component != null && component.toLowerCase().contains("jakarta");
    }

    @Test
    void tomcatFilterJspIsDeterministic() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("tomcat", "filter", "jsp");
        CliResponse r1 = Main.generate(req);
        CliResponse r2 = Main.generate(req);

        assertEquals("noone.javagen.v1", r1.schemaVersion);
        assertEquals("noone-nnep-1", r1.protocol);
        assertNotNull(r1.connectorSha256);
        assertEquals(64, r1.connectorSha256.length());
        assertEquals(1, r1.artifacts.size());
        assertEquals("utf8", r1.artifacts.get(0).encoding);
        assertTrue(r1.artifacts.get(0).filename.endsWith(".jsp"));
        assertTrue(r1.artifacts.get(0).content.contains("<%"));
        assertEquals(r1.artifacts.get(0).sha256, r2.artifacts.get(0).sha256);
        assertEquals(r1.artifacts.get(0).content, r2.artifacts.get(0).content);
        assertTrue(r1.deployGuide.contains("Connector Class: com.noone.gen.NoOneTomcatFilterConnector"));
        assertFalse(r1.deployGuide.toLowerCase().contains("shell"));
        assertFalse(r1.rollbackGuide.toLowerCase().contains("shell"));
    }

    @Test
    void tomcatJakartaFilterRecognizedByUpstream() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest snakeReq = baseRequest("tomcat", "jakarta_filter", "jsp");
        CliRequest upstreamReq = baseRequest("tomcat", "JakartaFilter", "jsp");
        CliResponse r1 = Main.generate(snakeReq);
        CliResponse r2 = Main.generate(upstreamReq);

        assertEquals(r1.artifacts.get(0).sha256, r2.artifacts.get(0).sha256);
        assertTrue(r1.deployGuide.contains("Target: tomcat / JakartaFilter (JDK 17)"));
        assertTrue(r1.deployGuide.contains("Connector Class: com.noone.gen.NoOneTomcatJakartaFilterConnector"));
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
                {"tomcat", "upgrade", "class", "/*"},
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
                {"struts2", "struts2_action", "class", "/noone"},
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
        assertTrue(catalog.servers.stream().anyMatch(server -> "Struts2".equals(server.name)));
        Main.ServerCatalogEntry tomcat = catalog.servers.stream()
                .filter(server -> "Tomcat".equals(server.name))
                .findFirst()
                .orElseThrow();
        assertTrue(tomcat.minimumTargetJreVersion > 0);
        assertTrue(tomcat.shellTypes.contains("Filter"));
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
        assertEquals(explicitResp.artifacts.get(0).sha256, defaultResp.artifacts.get(0).sha256);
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
