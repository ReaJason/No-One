package com.noone.javagen;

import com.noone.javagen.adapter.NoOneAdapterBase;
import com.noone.javagen.adapter.NoOneWebFluxAdapterBase;
import com.noone.javagen.adapter.NoOneNettyAdapterBase;
import com.reajason.javaweb.memshell.config.ShellConfig;
import com.reajason.javaweb.memshell.generator.ByteBuddyShellGenerator;
import net.bytebuddy.ByteBuddy;
import net.bytebuddy.description.method.MethodDescription;
import net.bytebuddy.description.type.TypeDescription;
import net.bytebuddy.dynamic.ClassFileLocator;
import net.bytebuddy.dynamic.DynamicType;
import net.bytebuddy.dynamic.scaffold.InstrumentedType;
import net.bytebuddy.implementation.FixedValue;
import net.bytebuddy.implementation.Implementation;
import net.bytebuddy.implementation.bytecode.ByteCodeAppender;
import net.bytebuddy.matcher.ElementMatchers;
import net.bytebuddy.pool.TypePool;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.commons.ClassRemapper;
import org.objectweb.asm.commons.SimpleRemapper;
import org.objectweb.asm.tree.AbstractInsnNode;
import org.objectweb.asm.tree.ClassNode;
import org.objectweb.asm.tree.FieldNode;
import org.objectweb.asm.tree.FieldInsnNode;
import org.objectweb.asm.tree.JumpInsnNode;
import org.objectweb.asm.tree.InsnList;
import org.objectweb.asm.tree.InsnNode;
import org.objectweb.asm.tree.LabelNode;
import org.objectweb.asm.tree.LdcInsnNode;
import org.objectweb.asm.tree.MethodInsnNode;
import org.objectweb.asm.tree.MethodNode;
import org.objectweb.asm.tree.InvokeDynamicInsnNode;
import org.objectweb.asm.Handle;
import org.objectweb.asm.tree.VarInsnNode;
import org.objectweb.asm.tree.TypeInsnNode;
import org.objectweb.asm.tree.TryCatchBlockNode;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.Collections;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.HashMap;
import java.util.Map;
import java.util.List;
import java.util.Set;

public class NoOneConnectorGenerator extends ByteBuddyShellGenerator<NoOneConnectorToolConfig> {

    private static final String BASE_INTERNAL = NoOneAdapterBase.class.getName().replace('.', '/');
    private static final String WEBFLUX_INTERNAL = NoOneWebFluxAdapterBase.class.getName().replace('.', '/');
    private static final String NETTY_INTERNAL = NoOneNettyAdapterBase.class.getName().replace('.', '/');

    public NoOneConnectorGenerator(ShellConfig config, NoOneConnectorToolConfig toolConfig) {
        super(config, toolConfig);
    }

    @Override
    protected DynamicType.Builder<?> getBuilder() {
        String pskHex = shellToolConfig.getPskHex();
        String mode = shellToolConfig.getTrafficMode() == null ? "header" : shellToolConfig.getTrafficMode();
        String name = shellToolConfig.getTrafficName() == null ? "" : shellToolConfig.getTrafficName();
        String value = shellToolConfig.getTrafficValue() == null ? "" : shellToolConfig.getTrafficValue();
        String[] reqMatchRules = shellToolConfig.getReqMatchRules() == null ? new String[0] : shellToolConfig.getReqMatchRules();
        String[] reqHeaders = shellToolConfig.getReqHeaders() == null ? new String[0] : shellToolConfig.getReqHeaders();
        String[] reqQueryParams = shellToolConfig.getReqQueryParams() == null ? new String[0] : shellToolConfig.getReqQueryParams();
        String[] reqCookies = shellToolConfig.getReqCookies() == null ? new String[0] : shellToolConfig.getReqCookies();
        String[] reqExtraFields = shellToolConfig.getReqExtraFields() == null ? new String[0] : shellToolConfig.getReqExtraFields();
        String[] respHeaders = shellToolConfig.getRespHeaders() == null ? new String[0] : shellToolConfig.getRespHeaders();
        String[] respExtraFields = shellToolConfig.getRespExtraFields() == null ? new String[0] : shellToolConfig.getRespExtraFields();
        int maxEncodedBody = shellToolConfig.getMaxEncodedBodyBytes() <= 0
                ? 1048652
                : shellToolConfig.getMaxEncodedBodyBytes();
        int respStatus = shellToolConfig.getRespStatus() <= 0 ? 200 : shellToolConfig.getRespStatus();
        int fbStatus = shellToolConfig.getFallbackStatus() <= 0 ? 200 : shellToolConfig.getFallbackStatus();

        return redefineFlattenedTemplate()
                .method(ElementMatchers.named("cfgPskHex")).intercept(FixedValue.value(pskHex))
                .method(ElementMatchers.named("cfgSiteBaseIdHex")).intercept(FixedValue.value(shellToolConfig.getSiteBaseIdHex() == null ? "" : shellToolConfig.getSiteBaseIdHex()))
                .method(ElementMatchers.named("cfgRuntimeFlags")).intercept(FixedValue.value(runtimeFlags(shellToolConfig.getShellTemplateClassName())))
                .method(ElementMatchers.named("cfgTrafficMode")).intercept(FixedValue.value(mode))
                .method(ElementMatchers.named("cfgTrafficName")).intercept(FixedValue.value(name))
                .method(ElementMatchers.named("cfgTrafficValue")).intercept(FixedValue.value(value))
                .method(ElementMatchers.named("cfgRequestMethod")).intercept(FixedValue.value(
                        shellToolConfig.getRequestMethod() == null ? "POST" : shellToolConfig.getRequestMethod()))
                .method(ElementMatchers.named("cfgRequestContentType")).intercept(FixedValue.value(
                        shellToolConfig.getRequestContentType() == null ? "" : shellToolConfig.getRequestContentType()))
                .method(ElementMatchers.named("cfgReqMatchRules")).intercept(new StringArrayImplementation(reqMatchRules))
                .method(ElementMatchers.named("cfgRequestCarrierType")).intercept(FixedValue.value(
                        shellToolConfig.getRequestCarrierType() == null ? "raw_body" : shellToolConfig.getRequestCarrierType()))
                .method(ElementMatchers.named("cfgRequestFieldName")).intercept(FixedValue.value(
                        shellToolConfig.getRequestFieldName() == null ? "payload" : shellToolConfig.getRequestFieldName()))
                .method(ElementMatchers.named("cfgReqLeftAnchor")).intercept(FixedValue.value(
                        shellToolConfig.getRequestLeftAnchor() == null ? "" : shellToolConfig.getRequestLeftAnchor()))
                .method(ElementMatchers.named("cfgReqRightAnchor")).intercept(FixedValue.value(
                        shellToolConfig.getRequestRightAnchor() == null ? "" : shellToolConfig.getRequestRightAnchor()))
                .method(ElementMatchers.named("cfgReqHeaders")).intercept(new StringArrayImplementation(reqHeaders))
                .method(ElementMatchers.named("cfgReqQueryParams")).intercept(new StringArrayImplementation(reqQueryParams))
                .method(ElementMatchers.named("cfgReqCookies")).intercept(new StringArrayImplementation(reqCookies))
                .method(ElementMatchers.named("cfgReqExtraFields")).intercept(new StringArrayImplementation(reqExtraFields))
                .method(ElementMatchers.named("cfgReqFileName")).intercept(FixedValue.value(
                        shellToolConfig.getReqFileName() == null ? "" : shellToolConfig.getReqFileName()))
                .method(ElementMatchers.named("cfgReqPartContentType")).intercept(FixedValue.value(
                        shellToolConfig.getReqPartContentType() == null ? "" : shellToolConfig.getReqPartContentType()))
                .method(ElementMatchers.named("cfgRequestEncoding")).intercept(FixedValue.value(
                        shellToolConfig.getRequestEncoding() == null ? "raw" : shellToolConfig.getRequestEncoding()))
                .method(ElementMatchers.named("cfgMaxEncodedBodyBytes")).intercept(FixedValue.value(maxEncodedBody))
                .method(ElementMatchers.named("cfgRespStatus")).intercept(FixedValue.value(respStatus))
                .method(ElementMatchers.named("cfgRespContentType")).intercept(FixedValue.value(
                        shellToolConfig.getRespContentType() == null ? "application/octet-stream" : shellToolConfig.getRespContentType()))
                .method(ElementMatchers.named("cfgRespHeaders")).intercept(new StringArrayImplementation(respHeaders))
                .method(ElementMatchers.named("cfgRespHasCacheControl")).intercept(FixedValue.value(shellToolConfig.isRespHasCacheControl()))
                .method(ElementMatchers.named("cfgRespCarrierType")).intercept(FixedValue.value(
                        shellToolConfig.getRespCarrierType() == null ? "raw_body" : shellToolConfig.getRespCarrierType()))
                .method(ElementMatchers.named("cfgRespCarrierField")).intercept(FixedValue.value(
                        shellToolConfig.getRespCarrierField() == null ? "" : shellToolConfig.getRespCarrierField()))
                .method(ElementMatchers.named("cfgRespTemplatePrefix")).intercept(FixedValue.value(
                        shellToolConfig.getRespTemplatePrefix() == null ? "" : shellToolConfig.getRespTemplatePrefix()))
                .method(ElementMatchers.named("cfgRespTemplateSuffix")).intercept(FixedValue.value(
                        shellToolConfig.getRespTemplateSuffix() == null ? "" : shellToolConfig.getRespTemplateSuffix()))
                .method(ElementMatchers.named("cfgRespTemplate")).intercept(FixedValue.value(
                        shellToolConfig.getRespTemplate() == null ? "" : shellToolConfig.getRespTemplate()))
                .method(ElementMatchers.named("cfgRespLeftAnchor")).intercept(FixedValue.value(
                        shellToolConfig.getRespLeftAnchor() == null ? "" : shellToolConfig.getRespLeftAnchor()))
                .method(ElementMatchers.named("cfgRespRightAnchor")).intercept(FixedValue.value(
                        shellToolConfig.getRespRightAnchor() == null ? "" : shellToolConfig.getRespRightAnchor()))
                .method(ElementMatchers.named("cfgRespFileName")).intercept(FixedValue.value(
                        shellToolConfig.getRespFileName() == null ? "" : shellToolConfig.getRespFileName()))
                .method(ElementMatchers.named("cfgRespPartContentType")).intercept(FixedValue.value(
                        shellToolConfig.getRespPartContentType() == null ? "" : shellToolConfig.getRespPartContentType()))
                .method(ElementMatchers.named("cfgRespExtraFields")).intercept(new StringArrayImplementation(respExtraFields))
                .method(ElementMatchers.named("cfgRespEncoding")).intercept(FixedValue.value(
                        shellToolConfig.getRespEncoding() == null ? "raw" : shellToolConfig.getRespEncoding()))
                .method(ElementMatchers.named("cfgFallbackStatus")).intercept(FixedValue.value(fbStatus))
                .method(ElementMatchers.named("cfgFallbackContentType")).intercept(FixedValue.value(
                        shellToolConfig.getFallbackContentType() == null ? "application/json" : shellToolConfig.getFallbackContentType()))
                .method(ElementMatchers.named("cfgFallbackBody")).intercept(FixedValue.value(
                        shellToolConfig.getFallbackBody() == null ? "{\"status\":\"ok\"}" : shellToolConfig.getFallbackBody()));
    }

    private static final int RUNTIME_FLAG_REACTIVE = 1;
    private static final int RUNTIME_FLAG_SERVLET = 2;
    private static final int RUNTIME_FLAG_JAKARTA_SERVLET = 4;
    private static final int RUNTIME_FLAG_WEBFLUX = 8;
    private static final int RUNTIME_FLAG_NETTY = 16;
    private static final int RUNTIME_FLAG_RAW_WS = 32;
    private static final int RUNTIME_FLAG_JDK8_PLUS = 0x0100;
    private static final int RUNTIME_FLAG_JDK11_PLUS = 0x0200;

    private int runtimeFlags(String templateClassName) {
        if (templateClassName == null) throw new IllegalArgumentException("shellTemplateClassName is required");
        int flags;
        if (templateClassName.endsWith("NoOneRawWebSocketAdapter")
                || templateClassName.endsWith("NoOneWebSocketAdapter")
                || templateClassName.endsWith("NoOneUpgradeAdapter")) {
            flags = RUNTIME_FLAG_RAW_WS;
        } else if (templateClassName.endsWith("NoOneSpringWebFluxNettyHandlerAdapter")) {
            flags = RUNTIME_FLAG_REACTIVE | RUNTIME_FLAG_NETTY;
        } else if (templateClassName.endsWith("NoOneSpringWebFluxWebFilterAdapter")
                || templateClassName.endsWith("NoOneSpringWebFluxHandlerMethodAdapter")
                || templateClassName.endsWith("NoOneSpringWebFluxHandlerFunctionAdapter")
                || templateClassName.endsWith("NoOneScgFilterAdapter")) {
            flags = RUNTIME_FLAG_REACTIVE | RUNTIME_FLAG_WEBFLUX;
        } else if (templateClassName.endsWith("NoOneDubboFilterAdapter")
                || templateClassName.endsWith("NoOneDubboTripleAdapter")
                || templateClassName.endsWith("NoOneDubboServiceAdapter")
                || templateClassName.endsWith("NoOneGrpcAdapter")
                || templateClassName.endsWith("NoOneXxlJobHandlerAdapter")
                || templateClassName.endsWith("NoOneQuartzJobAdapter")) {
            flags = 0;
        } else {
            boolean jakarta = shellConfig.isJakarta()
                    || (shellConfig.getShellType() != null && shellConfig.getShellType().toLowerCase().contains("jakarta"));
            flags = jakarta ? RUNTIME_FLAG_JAKARTA_SERVLET : RUNTIME_FLAG_SERVLET;
        }
        if (shellConfig != null) {
            int jre = shellConfig.getTargetJreVersion();
            if (jre >= Opcodes.V1_8) {
                flags |= RUNTIME_FLAG_JDK8_PLUS;
            }
            if (jre >= Opcodes.V11) {
                flags |= RUNTIME_FLAG_JDK11_PLUS;
            }
        }
        return flags;
    }

    private DynamicType.Builder<?> redefineFlattenedTemplate() {
        String templateClassName = shellToolConfig.getShellTemplateClassName();
        if (templateClassName == null || templateClassName.trim().isEmpty()) {
            throw new IllegalStateException("shellTemplateClassName is required");
        }
        ClassLoader cl = NoOneConnectorGenerator.class.getClassLoader();
        byte[] flattenedBytes = flattenAdapterTemplate(templateClassName, cl, shellToolConfig, false);

        ClassFileLocator locator = new ClassFileLocator.Compound(
                ClassFileLocator.Simple.of(templateClassName, flattenedBytes),
                ClassFileLocator.ForClassLoader.of(cl)
        );
        TypeDescription typeDescription = TypePool.Default.of(locator)
                .describe(templateClassName)
                .resolve();
        shellToolConfig.setShellTypeDescription(typeDescription);
        return new ByteBuddy().redefine(typeDescription, locator);
    }

    static byte[] flattenAdapterTemplate(String templateClassName, ClassLoader cl, NoOneConnectorToolConfig config) {
        return flattenAdapterTemplate(templateClassName, cl, config, false);
    }

    static byte[] flattenAdapterTemplate(String templateClassName, ClassLoader cl, NoOneConnectorToolConfig config, boolean preferJdkChacha) {
        String childInternal = templateClassName.replace('.', '/');
        byte[] childRaw = readClassBytes(cl, childInternal);
        ClassNode childNode = new ClassNode();
        new ClassReader(childRaw).accept(childNode, ClassReader.SKIP_DEBUG);
        childNode.sourceFile = null;
        childNode.sourceDebug = null;

        String baseInternal = childNode.superName;
        if (!BASE_INTERNAL.equals(baseInternal) && !WEBFLUX_INTERNAL.equals(baseInternal) && !NETTY_INTERNAL.equals(baseInternal)) {
            ClassWriter unchanged = new ClassWriter(0);
            childNode.accept(unchanged);
            return unchanged.toByteArray();
        }

        byte[] baseRaw = readClassBytes(cl, baseInternal);
        ClassNode baseNode = new ClassNode();
        new ClassReader(baseRaw).accept(baseNode, ClassReader.SKIP_DEBUG);
        baseNode.sourceFile = null;
        baseNode.sourceDebug = null;

        boolean webSocketEndpoint = templateClassName.endsWith("NoOneWebSocketAdapter");
        boolean jettyHandler = templateClassName.endsWith("NoOneJettyHandlerAdapter");
        String targetSuperName = webSocketEndpoint
                ? "javax/websocket/Endpoint"
                : (jettyHandler ? "java/lang/Object" : baseNode.superName);
        // Flatten superclass directly to java/lang/ClassLoader (or Endpoint/Object for specialized supertypes)
        // so the output class is 100% self-contained.
        childNode.signature = webSocketEndpoint
                ? "Ljavax/websocket/Endpoint;Ljavax/websocket/MessageHandler$Whole<[B>;"
                : null;
        childNode.superName = targetSuperName;
        for (String interfaceName : baseNode.interfaces) {
            if (!childNode.interfaces.contains(interfaceName)) childNode.interfaces.add(interfaceName);
        }

        Set<String> existingFields = new HashSet<String>();
        for (FieldNode f : childNode.fields) {
            existingFields.add(f.name);
        }
        for (FieldNode f : baseNode.fields) {
            if (existingFields.add(f.name)) {
                childNode.fields.add(f);
            }
        }

        Set<String> existingMethods = new HashSet<String>();
        Set<String> childMethods = new HashSet<String>();
        for (MethodNode m : childNode.methods) {
            existingMethods.add(m.name + m.desc);
            childMethods.add(m.name + m.desc);
        }
        if (templateClassName.endsWith("NoOneDubboFilterAdapter")
                || templateClassName.endsWith("NoOneDubboServiceAdapter")) {
            childMethods.add("cfgBridgeGroupHex()Ljava/lang/String;");
        }
        for (MethodNode m : baseNode.methods) {
            if ("<init>".equals(m.name)) continue;
            if ("<clinit>".equals(m.name)) {
                MethodNode initializer = findMethodByNameAndDesc(childNode, "<clinit>", "()V");
                if (initializer == null) {
                    initializer = new MethodNode(Opcodes.ACC_STATIC, "<clinit>", "()V", null, null);
                    childNode.methods.add(initializer);
                }
                initializer.instructions.add(m.instructions);
                initializer.instructions.add(new InsnNode(Opcodes.RETURN));
                continue;
            }
            if (existingMethods.add(m.name + m.desc)) {
                childNode.methods.add(m);
            }
        }
        specializeAdapterMethods(childNode, baseNode, templateClassName, config, baseInternal);
        if (templateClassName.endsWith("NoOneRawWebSocketAdapter")) {
            specializeRawWebSocketCommands(childNode);
        }
        if (preferJdkChacha) {
            useJdkChacha(childNode, baseInternal);
        }
        if (WEBFLUX_INTERNAL.equals(baseInternal) || NETTY_INTERNAL.equals(baseInternal)) {
            inlineWebFluxConfigMethods(childNode, config);
        }
        pruneUnreachableMethods(childNode, childMethods);
        if (!BASE_INTERNAL.equals(baseInternal)) compactPrivateMethodNames(childNode);
        if (BASE_INTERNAL.equals(baseInternal)) {
            inlineAdapterConfigFields(childNode, config, baseInternal);
        }
        pruneUnusedFields(childNode);

        // Rewrite super() call in concrete adapter constructor:
        //   INVOKESPECIAL NoOneAdapterBase.<init>()V
        // ->
        //   INVOKESTATIC <child>.resolveParentLoader()Ljava/lang/ClassLoader; (when extending ClassLoader)
        //   INVOKESPECIAL <targetSuperName>.<init>(...)V
        for (MethodNode m : childNode.methods) {
            if (!"<init>".equals(m.name)) {
                continue;
            }
            InsnList insns = m.instructions;
            for (AbstractInsnNode insn = insns.getFirst(); insn != null; insn = insn.getNext()) {
                if (insn.getOpcode() == Opcodes.INVOKESPECIAL && insn instanceof MethodInsnNode) {
                    MethodInsnNode call = (MethodInsnNode) insn;
                    if (baseInternal.equals(call.owner) && "<init>".equals(call.name) && "()V".equals(call.desc)) {
                        if (webSocketEndpoint || jettyHandler) {
                            MethodInsnNode superInit = new MethodInsnNode(
                                    Opcodes.INVOKESPECIAL,
                                    targetSuperName,
                                    "<init>",
                                    "()V",
                                    false
                            );
                            insns.set(call, superInit);
                        } else {
                            MethodInsnNode loadParent = new MethodInsnNode(
                                    Opcodes.INVOKESTATIC,
                                    childInternal,
                                    "resolveParentLoader",
                                    "()Ljava/lang/ClassLoader;",
                                    false
                            );
                            MethodInsnNode superInit = new MethodInsnNode(
                                    Opcodes.INVOKESPECIAL,
                                    "java/lang/ClassLoader",
                                    "<init>",
                                    "(Ljava/lang/ClassLoader;)V",
                                    false
                            );
                            insns.insertBefore(call, loadParent);
                            insns.set(call, superInit);
                        }
                        break;
                    }
                }
            }
        }

        ClassWriter cw = new ClassWriter(ClassWriter.COMPUTE_FRAMES);
        ClassRemapper remapper = new ClassRemapper(
                cw,
                new SimpleRemapper(Opcodes.ASM9, Collections.singletonMap(baseInternal, childInternal))
        );
        childNode.accept(remapper);
        return cw.toByteArray();
    }

    static byte[] flattenAdapterTemplate(String templateClassName, ClassLoader cl) {
        return flattenAdapterTemplate(templateClassName, cl, new NoOneConnectorToolConfig());
    }

    private static void specializeAdapterMethods(
            ClassNode childNode,
            ClassNode baseNode,
            String templateClassName,
            NoOneConnectorToolConfig config,
            String baseInternal
    ) {
        boolean webFlux = WEBFLUX_INTERNAL.equals(baseInternal) || NETTY_INTERNAL.equals(baseInternal)
                || templateClassName.endsWith("NoOneSpringWebFluxNettyHandlerAdapter")
                || templateClassName.endsWith("NoOneSpringWebFluxHandlerMethodAdapter")
                || templateClassName.endsWith("NoOneSpringWebFluxHandlerFunctionAdapter");
        if (webFlux) {
            String requestEncoding = valueOrDefault(config.getRequestEncoding(), "raw").toLowerCase();
            String responseEncoding = valueOrDefault(config.getRespEncoding(), "raw").toLowerCase();
            replaceMethod(childNode, baseNode, "decodeConfiguredPayload", configuredMethod("decodeConfiguredPayload", requestEncoding));
            replaceMethod(childNode, baseNode, "encodeConfiguredPayload", configuredMethod("encodeConfiguredPayload", responseEncoding));
            boolean netty = templateClassName.endsWith("NoOneSpringWebFluxNettyHandlerAdapter");
            String carrier = valueOrDefault(config.getRequestCarrierType(), "raw_body").toLowerCase();
            String responseCarrier = valueOrDefault(config.getRespCarrierType(), "raw_body").toLowerCase();
            boolean nonBodyReq = "header".equals(carrier) || "cookie".equals(carrier) || "query".equals(carrier);
            boolean nonBodyResp = "header".equals(responseCarrier) || "cookie".equals(responseCarrier);
            String mode = valueOrDefault(config.getTrafficMode(), "header").toLowerCase();
            String requestShape = requestShapeMethod(config.getRequestMethod(), config.getRequestContentType());
            String matchMethod;
            if (config.getReqMatchRules() != null && config.getReqMatchRules().length > 0) {
                matchMethod = netty ? "matchesNettyRequestRules" : "matchesTrafficWebFluxRules";
            } else if ("req_param".equals(mode)) {
                matchMethod = netty ? "matchesNettyRequestQuery" : "matchesTrafficWebFluxQuery";
            } else if ("none".equals(mode) || mode.length() == 0) {
                matchMethod = netty ? "matchesNettyRequestNone" : "matchesTrafficWebFluxNone";
            } else {
                matchMethod = netty ? "matchesNettyRequestHeader" : "matchesTrafficWebFluxHeader";
            }
            if (netty) {
                if (nonBodyReq || nonBodyResp) {
                    replaceMethod(childNode, baseNode, "handleBootstrapFrame", "handleBootstrapFrameChunked");
                }
                replaceMethod(childNode, baseNode, "matchesNettyRequestShape", "matchesNettyRequestShape" + requestShape.substring("matchesRequestShape".length()));
                replaceMethod(childNode, baseNode, "matchesNettyRequest", matchMethod);
                if ("matchesNettyRequestRules".equals(matchMethod)) {
                    specializeNettyMatchRules(childNode, config.getReqMatchRules(), baseInternal);
                }
                replaceMethod(childNode, baseNode, "decodeNettyBody", "decodeNettyBody" + carrierMethodSuffix(carrier));
                replaceMethod(childNode, baseNode, "encodeNettyResponse", "encodeNettyResponse" + responseCarrierMethodSuffix(responseCarrier));
                replaceMethod(childNode, baseNode, "writeNettyResponse", "writeNettyResponse" + responseCarrierMethodSuffix(responseCarrier));
            } else {
                if (nonBodyReq || nonBodyResp) {
                    replaceMethod(childNode, baseNode, "handleBootstrapFrame", "handleBootstrapFrameChunked");
                }
                replaceMethod(childNode, baseNode, "matchesRequestShapeWebFlux", "matchesRequestShapeWebFlux" + requestShape.substring("matchesRequestShape".length()));
                replaceMethod(childNode, baseNode, "matchesTrafficWebFlux", matchMethod);
                if ("matchesTrafficWebFluxRules".equals(matchMethod)) {
                    specializeWebFluxMatchRules(childNode, config.getReqMatchRules(), baseInternal);
                }
                replaceMethod(childNode, baseNode, "readBodyWebFlux", "readBodyWebFlux" + carrierMethodSuffix(carrier));
                replaceMethod(childNode, baseNode, "buildWebFluxEntity", "buildWebFluxEntity" + responseCarrierMethodSuffix(responseCarrier));
                replaceMethod(childNode, baseNode, "writeWebFluxConfigured", "writeWebFluxConfigured" + responseCarrierMethodSuffix(responseCarrier));
            }
            specializeDuplexFormat(childNode, config);
            return;
        }
        String mode = valueOrDefault(config.getTrafficMode(), "header");
        String requestMethod = valueOrDefault(config.getRequestMethod(), "POST");
        String requestContentType = valueOrDefault(config.getRequestContentType(), "");
        String matchMethod;
        if (config.getReqMatchRules() != null && config.getReqMatchRules().length > 0) {
            matchMethod = "matchesTrafficRules";
        } else if ("header".equals(mode)) {
            matchMethod = "matchesTrafficHeader";
        } else if ("req_param".equals(mode)) {
            matchMethod = "matchesTrafficQuery";
        } else if ("none".equals(mode) || mode.length() == 0) {
            matchMethod = "matchesTrafficNone";
        } else {
            matchMethod = "matchesTrafficReject";
        }

        String carrier = valueOrDefault(config.getRequestCarrierType(), "raw_body").toLowerCase();
        String readMethod = "readBodyRaw";
        if ("template".equals(carrier)) readMethod = "readBodyTemplate";
        else if ("form_field".equals(carrier)) readMethod = "readBodyForm";
        else if ("multipart_field".equals(carrier)) readMethod = "readBodyMultipart";
        else if ("header".equals(carrier)) readMethod = "readBodyHeader";
        else if ("cookie".equals(carrier)) readMethod = "readBodyCookie";
        else if ("query".equals(carrier)) readMethod = "readBodyQuery";

        String encoding = valueOrDefault(config.getRequestEncoding(), "raw").toLowerCase();
        String decodeMethod = configuredMethod("decodeConfiguredPayload", encoding);
        String responseEncoding = valueOrDefault(config.getRespEncoding(), "raw").toLowerCase();
        String encodeMethod = configuredMethod("encodeConfiguredPayload", responseEncoding);
        String responseCarrier = valueOrDefault(config.getRespCarrierType(), "raw_body").toLowerCase();
        String responseMethod = "writeConfiguredResponseRawBody";
        if ("template".equals(responseCarrier)) responseMethod = "writeConfiguredResponseTemplate";
        else if ("header".equals(responseCarrier)) responseMethod = "writeConfiguredResponseHeader";
        else if ("cookie".equals(responseCarrier)) responseMethod = "writeConfiguredResponseCookie";

        boolean rawWebSocket = templateClassName.endsWith("NoOneRawWebSocketAdapter")
                || templateClassName.endsWith("NoOneWebSocketAdapter")
                || templateClassName.endsWith("NoOneUpgradeAdapter");
        if (rawWebSocket) {
            if ("matchesTrafficRules".equals(matchMethod)) {
                specializeMatchRules(childNode, config.getReqMatchRules(), baseInternal);
            } else {
                replaceMethod(childNode, baseNode, "matchesTraffic", "matchesTrafficNone".equals(matchMethod) ? "matchesTraffic" : matchMethod);
            }
            return;
        }
        boolean nonBodyReq = "header".equals(carrier) || "cookie".equals(carrier) || "query".equals(carrier);
        boolean nonBodyResp = "header".equals(responseCarrier) || "cookie".equals(responseCarrier);
        if (nonBodyReq || nonBodyResp) {
            replaceMethod(childNode, baseNode, "handleBootstrapFrame", "handleBootstrapFrameChunked");
        }
        boolean standalone = templateClassName.endsWith("NoOneServletAdapter")
                || templateClassName.endsWith("NoOneSpringControllerAdapter");
        if (standalone) {
            replaceMethod(childNode, baseNode, "handleNnepPipeline", "handleNnepStandalone");
        }
        String shapeMethod = requestShapeMethod(requestMethod, requestContentType);
        if (!"matchesRequestShapeAny".equals(shapeMethod)) {
            replaceMethod(childNode, baseNode, "matchesRequestShape", shapeMethod);
        }
        if ("matchesTrafficRules".equals(matchMethod)) {
            specializeMatchRules(childNode, config.getReqMatchRules(), baseInternal);
        } else if (!"matchesTrafficNone".equals(matchMethod)) {
            replaceMethod(childNode, baseNode, "matchesTraffic", matchMethod);
        }
        if ("readBodyRaw".equals(readMethod) && "raw".equals(encoding)) {
            replaceMethod(childNode, baseNode, "readBody", "readStreamBody");
        } else if (!"readBodyRaw".equals(readMethod)) {
            replaceMethod(childNode, baseNode, "readBody", readMethod);
        }
        if (!"decodeConfiguredPayloadRaw".equals(decodeMethod)) {
            replaceMethod(childNode, baseNode, "decodeConfiguredPayload", decodeMethod);
        } else {
            stripIdentityDecodeCalls(childNode);
        }
        if (!"encodeConfiguredPayloadRaw".equals(encodeMethod)) {
            replaceMethod(childNode, baseNode, "encodeConfiguredPayload", encodeMethod);
        } else {
            stripIdentityEncodeCalls(childNode);
        }
        if (!"writeConfiguredResponseRawBody".equals(responseMethod)) {
            replaceMethod(childNode, baseNode, "writeConfiguredResponse", responseMethod);
        }
        specializeDuplexFormat(childNode, config);
    }

    private static void specializeDuplexFormat(ClassNode node, NoOneConnectorToolConfig config) {
        MethodNode method = null;
        for (MethodNode candidate : node.methods) {
            if ("duplexFormat".equals(candidate.name) && "()[Ljava/lang/Object;".equals(candidate.desc)) {
                method = candidate;
                break;
            }
        }
        if (method == null) return;
        String respCarrier = valueOrDefault(config.getRespCarrierType(), "raw_body");
        String respEncoding = valueOrDefault(config.getRespEncoding(), "raw");
        String respPrefix = config.getRespTemplatePrefix() == null ? "" : config.getRespTemplatePrefix();
        String respSuffix = config.getRespTemplateSuffix() == null ? "" : config.getRespTemplateSuffix();
        String[] respHeaders = config.getRespHeaders() == null ? new String[0] : config.getRespHeaders();
        int respStatus = config.getRespStatus() <= 0 ? 200 : config.getRespStatus();

        InsnList insns = new InsnList();
        insns.add(new org.objectweb.asm.tree.IntInsnNode(Opcodes.BIPUSH, 6));
        insns.add(new TypeInsnNode(Opcodes.ANEWARRAY, "java/lang/Object"));

        String[] strings = new String[]{respCarrier, respEncoding, respPrefix, respSuffix};
        for (int i = 0; i < strings.length; i++) {
            insns.add(new InsnNode(Opcodes.DUP));
            insns.add(new InsnNode(Opcodes.ICONST_0 + i));
            insns.add(new LdcInsnNode(strings[i]));
            insns.add(new InsnNode(Opcodes.AASTORE));
        }

        insns.add(new InsnNode(Opcodes.DUP));
        insns.add(new InsnNode(Opcodes.ICONST_4));
        pushAsmInt(insns, respHeaders.length);
        insns.add(new TypeInsnNode(Opcodes.ANEWARRAY, "java/lang/String"));
        for (int i = 0; i < respHeaders.length; i++) {
            insns.add(new InsnNode(Opcodes.DUP));
            pushAsmInt(insns, i);
            insns.add(new LdcInsnNode(respHeaders[i]));
            insns.add(new InsnNode(Opcodes.AASTORE));
        }
        insns.add(new InsnNode(Opcodes.AASTORE));

        insns.add(new InsnNode(Opcodes.DUP));
        insns.add(new InsnNode(Opcodes.ICONST_5));
        pushAsmInt(insns, respStatus);
        insns.add(new MethodInsnNode(Opcodes.INVOKESTATIC, "java/lang/Integer", "valueOf", "(I)Ljava/lang/Integer;", false));
        insns.add(new InsnNode(Opcodes.AASTORE));

        insns.add(new InsnNode(Opcodes.ARETURN));
        method.instructions = insns;
        method.tryCatchBlocks = new ArrayList<>();
        method.localVariables = null;
        method.maxStack = 6;
        method.maxLocals = 0;
    }

    private static void pushAsmInt(InsnList insns, int value) {
        if (value >= -1 && value <= 5) {
            insns.add(new InsnNode(Opcodes.ICONST_0 + value));
        } else if (value >= Byte.MIN_VALUE && value <= Byte.MAX_VALUE) {
            insns.add(new org.objectweb.asm.tree.IntInsnNode(Opcodes.BIPUSH, value));
        } else if (value >= Short.MIN_VALUE && value <= Short.MAX_VALUE) {
            insns.add(new org.objectweb.asm.tree.IntInsnNode(Opcodes.SIPUSH, value));
        } else {
            insns.add(new LdcInsnNode(Integer.valueOf(value)));
        }
    }

    private static String configuredMethod(String prefix, String encoding) {
        if ("base64".equals(encoding)) return prefix + "Base64";
        if ("base64url".equals(encoding)) return prefix + "Base64Url";
        if ("hex".equals(encoding)) return prefix + "Hex";
        return prefix + "Raw";
    }

    private static String carrierMethodSuffix(String carrier) {
        if ("template".equals(carrier)) return "Template";
        if ("form_field".equals(carrier)) return "FormField";
        if ("multipart_field".equals(carrier)) return "MultipartField";
        if ("header".equals(carrier)) return "Header";
        if ("cookie".equals(carrier)) return "Cookie";
        if ("query".equals(carrier)) return "Query";
        return "Raw";
    }

    private static String responseCarrierMethodSuffix(String carrier) {
        if ("template".equals(carrier)) return "Template";
        if ("header".equals(carrier)) return "Header";
        if ("cookie".equals(carrier)) return "Cookie";
        return "Raw";
    }

    private static String requestShapeMethod(String method, String contentType) {
        boolean hasMethod = method != null && method.length() > 0;
        boolean hasContentType = contentType != null && contentType.length() > 0;
        if (hasMethod && hasContentType) return "matchesRequestShapeMethodContent";
        if (hasMethod) return "matchesRequestShapeMethod";
        if (hasContentType) return "matchesRequestShapeContent";
        return "matchesRequestShapeAny";
    }

    private static void specializeMatchRules(ClassNode node, String[] rules, String baseInternal) {
        MethodNode method = null;
        for (MethodNode candidate : node.methods) {
            if ("matchesTraffic".equals(candidate.name)
                    && "(Ljavax/servlet/http/HttpServletRequest;)Z".equals(candidate.desc)) {
                method = candidate;
                break;
            }
        }
        if (method == null) throw new IllegalStateException("Missing generated traffic matcher");
        InsnList instructions = new InsnList();
        LabelNode reject = new LabelNode();
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 1));
        instructions.add(new MethodInsnNode(
                Opcodes.INVOKEVIRTUAL, baseInternal, "matchesRequestShape",
                "(Ljavax/servlet/http/HttpServletRequest;)Z", false));
        instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        for (int i = 0; i + 3 < rules.length; i += 4) {
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 1));
            instructions.add(new LdcInsnNode(rules[i] == null ? "" : rules[i].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 1] == null ? "" : rules[i + 1]));
            instructions.add(new LdcInsnNode(rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 3] == null ? "" : rules[i + 3]));
            instructions.add(new MethodInsnNode(
                    Opcodes.INVOKEVIRTUAL, baseInternal, "matchRule",
                    "(Ljavax/servlet/http/HttpServletRequest;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;)Z",
                    false));
            instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        }
        instructions.add(new InsnNode(Opcodes.ICONST_1));
        instructions.add(new InsnNode(Opcodes.IRETURN));
        instructions.add(reject);
        instructions.add(new InsnNode(Opcodes.ICONST_0));
        instructions.add(new InsnNode(Opcodes.IRETURN));
        method.instructions = instructions;
        method.tryCatchBlocks.clear();
        method.localVariables = null;
    }

    private static void specializeWebFluxMatchRules(ClassNode node, String[] rules, String baseInternal) {
        MethodNode method = findMethodByNameAndDesc(node, "matchesTrafficWebFlux",
                "(Lorg/springframework/web/server/ServerWebExchange;)Z");
        if (method == null) throw new IllegalStateException("Missing generated WebFlux traffic matcher");
        InsnList instructions = new InsnList();
        LabelNode reject = new LabelNode();
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 1));
        instructions.add(new MethodInsnNode(
                Opcodes.INVOKEVIRTUAL, baseInternal, "matchesRequestShapeWebFlux",
                "(Lorg/springframework/web/server/ServerWebExchange;)Z", false));
        instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        for (int i = 0; i + 3 < rules.length; i += 4) {
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 1));
            instructions.add(new LdcInsnNode(rules[i] == null ? "" : rules[i].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 1] == null ? "" : rules[i + 1]));
            instructions.add(new LdcInsnNode(rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 3] == null ? "" : rules[i + 3]));
            instructions.add(new MethodInsnNode(
                    Opcodes.INVOKEVIRTUAL, baseInternal, "matchRuleWebFlux",
                    "(Lorg/springframework/web/server/ServerWebExchange;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;)Z",
                    false));
            instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        }
        instructions.add(new InsnNode(Opcodes.ICONST_1));
        instructions.add(new InsnNode(Opcodes.IRETURN));
        instructions.add(reject);
        instructions.add(new InsnNode(Opcodes.ICONST_0));
        instructions.add(new InsnNode(Opcodes.IRETURN));
        method.instructions = instructions;
        method.tryCatchBlocks.clear();
        method.localVariables = null;
    }

    private static void specializeNettyMatchRules(ClassNode node, String[] rules, String baseInternal) {
        MethodNode method = findMethodByNameAndDesc(node, "matchesNettyRequest",
                "(Lio/netty/handler/codec/http/HttpRequest;)Z");
        if (method == null) throw new IllegalStateException("Missing generated Netty traffic matcher");
        InsnList instructions = new InsnList();
        LabelNode reject = new LabelNode();
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 1));
        instructions.add(new MethodInsnNode(
                Opcodes.INVOKEVIRTUAL, baseInternal, "matchesNettyRequestShape",
                "(Lio/netty/handler/codec/http/HttpRequest;)Z", false));
        instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        for (int i = 0; i + 3 < rules.length; i += 4) {
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 1));
            instructions.add(new LdcInsnNode(rules[i] == null ? "" : rules[i].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 1] == null ? "" : rules[i + 1]));
            instructions.add(new LdcInsnNode(rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 3] == null ? "" : rules[i + 3]));
            instructions.add(new MethodInsnNode(
                    Opcodes.INVOKEVIRTUAL, baseInternal, "matchNettyRule",
                    "(Lio/netty/handler/codec/http/HttpRequest;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;)Z",
                    false));
            instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        }
        instructions.add(new InsnNode(Opcodes.ICONST_1));
        instructions.add(new InsnNode(Opcodes.IRETURN));
        instructions.add(reject);
        instructions.add(new InsnNode(Opcodes.ICONST_0));
        instructions.add(new InsnNode(Opcodes.IRETURN));
        method.instructions = instructions;
        method.tryCatchBlocks.clear();
        method.localVariables = null;
    }

    private static MethodNode findMethodByNameAndDesc(ClassNode node, String name, String desc) {
        for (MethodNode method : node.methods) {
            if (name.equals(method.name) && desc.equals(method.desc)) return method;
        }
        return null;
    }

    private static String valueOrDefault(String value, String fallback) {
        return value == null ? fallback : value;
    }

    private static void replaceMethod(ClassNode target, ClassNode source, String targetName, String sourceName) {
        MethodNode sourceMethod = null;
        for (MethodNode method : source.methods) {
            if (sourceName.equals(method.name)) {
                sourceMethod = method;
                break;
            }
        }
        if (sourceMethod == null) throw new IllegalStateException("Missing adapter specialization method: " + sourceName);
        for (int i = 0; i < target.methods.size(); i++) {
            MethodNode method = target.methods.get(i);
            if (targetName.equals(method.name) && sourceMethod.desc.equals(method.desc)) {
                target.methods.set(i, copyMethod(sourceMethod, targetName));
                return;
            }
        }
        throw new IllegalStateException("Missing adapter method to specialize: " + targetName);
    }

    private static void useJdkChacha(ClassNode node, String owner) {
        MethodNode method = findMethodByNameAndDesc(node, "chacha20Xor", "([BI[B[BII)[B");
        if (method == null) return;
        InsnList instructions = new InsnList();
        LabelNode start = new LabelNode();
        LabelNode failure = new LabelNode();
        method.tryCatchBlocks.clear();
        method.tryCatchBlocks.add(new TryCatchBlockNode(start, failure, failure, "java/lang/Exception"));
        instructions.add(start);
        instructions.add(new TypeInsnNode(Opcodes.NEW, "javax/crypto/spec/ChaCha20ParameterSpec"));
        instructions.add(new InsnNode(Opcodes.DUP));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 2));
        instructions.add(new VarInsnNode(Opcodes.ILOAD, 1));
        instructions.add(new MethodInsnNode(Opcodes.INVOKESPECIAL, "javax/crypto/spec/ChaCha20ParameterSpec", "<init>", "([BI)V", false));
        instructions.add(new VarInsnNode(Opcodes.ASTORE, 6));
        instructions.add(new TypeInsnNode(Opcodes.NEW, "javax/crypto/spec/SecretKeySpec"));
        instructions.add(new InsnNode(Opcodes.DUP));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
        instructions.add(new LdcInsnNode("ChaCha20"));
        instructions.add(new MethodInsnNode(Opcodes.INVOKESPECIAL, "javax/crypto/spec/SecretKeySpec", "<init>", "([BLjava/lang/String;)V", false));
        instructions.add(new VarInsnNode(Opcodes.ASTORE, 7));
        instructions.add(new LdcInsnNode("ChaCha20"));
        instructions.add(new MethodInsnNode(Opcodes.INVOKESTATIC, "javax/crypto/Cipher", "getInstance", "(Ljava/lang/String;)Ljavax/crypto/Cipher;", false));
        instructions.add(new VarInsnNode(Opcodes.ASTORE, 8));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 8));
        instructions.add(new InsnNode(Opcodes.ICONST_2));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 7));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 6));
        instructions.add(new MethodInsnNode(Opcodes.INVOKEVIRTUAL, "javax/crypto/Cipher", "init", "(ILjava/security/Key;Ljava/security/spec/AlgorithmParameterSpec;)V", false));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 8));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 3));
        instructions.add(new VarInsnNode(Opcodes.ILOAD, 4));
        instructions.add(new VarInsnNode(Opcodes.ILOAD, 5));
        instructions.add(new MethodInsnNode(Opcodes.INVOKEVIRTUAL, "javax/crypto/Cipher", "doFinal", "([BII)[B", false));
        instructions.add(new InsnNode(Opcodes.ARETURN));
        instructions.add(failure);
        instructions.add(new TypeInsnNode(Opcodes.NEW, "java/lang/IllegalStateException"));
        instructions.add(new InsnNode(Opcodes.DUP_X1));
        instructions.add(new InsnNode(Opcodes.SWAP));
        instructions.add(new MethodInsnNode(Opcodes.INVOKESPECIAL, "java/lang/IllegalStateException", "<init>", "(Ljava/lang/Throwable;)V", false));
        instructions.add(new InsnNode(Opcodes.ATHROW));
        method.instructions = instructions;
        method.localVariables = null;
    }

    private static MethodNode copyMethod(MethodNode source, String name) {
        MethodNode copy = new MethodNode(source.access, name, source.desc, source.signature,
                source.exceptions == null ? null : source.exceptions.toArray(new String[0]));
        source.accept(copy);
        return copy;
    }

    static byte[] pruneUnreachableMethods(byte[] bytes, Set<String> childMethods) {
        ClassNode node = new ClassNode();
        new ClassReader(bytes).accept(node, 0);
        pruneUnreachableMethods(node, childMethods);
        ClassWriter writer = new ClassWriter(ClassWriter.COMPUTE_FRAMES);
        node.accept(writer);
        return writer.toByteArray();
    }

    private static void specializeRawWebSocketCommands(ClassNode node) {
        MethodNode target = findMethodByNameAndDesc(node, "bridgeCommand", "(Ljava/lang/Object;)Z");
        if (target == null) return;
        InsnList instructions = new InsnList();
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 1));
        instructions.add(new MethodInsnNode(Opcodes.INVOKEVIRTUAL, node.name,
                "bootstrapConnectorCommand", "(Ljava/lang/Object;)Z", false));
        instructions.add(new InsnNode(Opcodes.IRETURN));
        target.instructions = instructions;
        target.tryCatchBlocks.clear();
        target.localVariables = null;
    }

    private static void pruneUnreachableMethods(ClassNode node, Set<String> childMethods) {
        Set<String> available = new HashSet<String>();
        for (MethodNode method : node.methods) available.add(method.name + method.desc);
        Set<String> reachable = new HashSet<String>();
        ArrayDeque<String> pending = new ArrayDeque<String>();
        for (MethodNode method : node.methods) {
            String key = method.name + method.desc;
            if (childMethods.contains(key) || "resolveParentLoader".equals(method.name)
                    || "equals".equals(method.name)) {
                pending.add(key);
            }
        }
        while (!pending.isEmpty()) {
            String key = pending.removeFirst();
            if (!reachable.add(key)) continue;
            MethodNode method = findMethod(node, key);
            if (method == null || method.instructions == null) continue;
            for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; insn = insn.getNext()) {
                if (insn instanceof MethodInsnNode) {
                    MethodInsnNode call = (MethodInsnNode) insn;
                    if (!isAdapterOwner(node, call.owner)) continue;
                    String called = call.name + call.desc;
                    if (available.contains(called) && !reachable.contains(called)) pending.add(called);
                } else if (insn instanceof InvokeDynamicInsnNode) {
                    InvokeDynamicInsnNode dynamic = (InvokeDynamicInsnNode) insn;
                    for (Object argument : dynamic.bsmArgs) {
                        if (!(argument instanceof Handle)) continue;
                        Handle handle = (Handle) argument;
                        if (!isAdapterOwner(node, handle.getOwner())) continue;
                        String candidate = handle.getName() + handle.getDesc();
                        if (available.contains(candidate) && !reachable.contains(candidate)) pending.add(candidate);
                    }
                }
            }
        }
        List<MethodNode> kept = new ArrayList<MethodNode>();
        for (MethodNode method : node.methods) {
            String key = method.name + method.desc;
            if ("<init>".equals(method.name) || "<clinit>".equals(method.name) || reachable.contains(key)) {
                if ((method.access & Opcodes.ACC_PRIVATE) != 0) method.signature = null;
                kept.add(method);
            }
        }
        node.methods = kept;
    }

    private static void compactPrivateMethodNames(ClassNode node) {
        Map<String, String> names = new HashMap<String, String>();
        Set<String> occupied = new HashSet<String>();
        for (MethodNode method : node.methods) {
            if ((method.access & Opcodes.ACC_PRIVATE) == 0) occupied.add(method.name + method.desc);
        }
        int index = 0;
        for (MethodNode method : node.methods) {
            if ((method.access & Opcodes.ACC_PRIVATE) == 0 || "<init>".equals(method.name)
                    || "<clinit>".equals(method.name)) continue;
            String name;
            do {
                name = compactMethodName(index++);
            } while (occupied.contains(name + method.desc));
            occupied.add(name + method.desc);
            names.put(method.name + method.desc, name);
        }
        for (MethodNode method : node.methods) {
            String replacement = names.get(method.name + method.desc);
            if (replacement != null) method.name = replacement;
            if (method.instructions == null) continue;
            for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; insn = insn.getNext()) {
                if (insn instanceof MethodInsnNode) {
                    MethodInsnNode call = (MethodInsnNode) insn;
                    if (!isAdapterOwner(node, call.owner)) continue;
                    String name = names.get(call.name + call.desc);
                    if (name != null) call.name = name;
                } else if (insn instanceof InvokeDynamicInsnNode) {
                    InvokeDynamicInsnNode dynamic = (InvokeDynamicInsnNode) insn;
                    for (int argumentIndex = 0; argumentIndex < dynamic.bsmArgs.length; argumentIndex++) {
                        Object argument = dynamic.bsmArgs[argumentIndex];
                        if (!(argument instanceof Handle)) continue;
                        Handle handle = (Handle) argument;
                        if (!isAdapterOwner(node, handle.getOwner())) continue;
                        String name = names.get(handle.getName() + handle.getDesc());
                        if (name == null) continue;
                        dynamic.bsmArgs[argumentIndex] = new Handle(handle.getTag(), handle.getOwner(), name,
                                handle.getDesc(), handle.isInterface());
                    }
                }
            }
        }
    }

    private static String compactMethodName(int value) {
        String name = "";
        do {
            name = (char) ('a' + value % 26) + name;
            value = value / 26 - 1;
        } while (value >= 0);
        return name;
    }

    private static void stripIdentityDecodeCalls(ClassNode node) {
        for (MethodNode method : node.methods) {
            if (method.instructions == null) continue;
            for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; ) {
                AbstractInsnNode next = insn.getNext();
                if (insn.getOpcode() == Opcodes.INVOKESTATIC && insn instanceof MethodInsnNode) {
                    MethodInsnNode call = (MethodInsnNode) insn;
                    if (isAdapterOwner(node, call.owner)
                            && "decodeConfiguredPayload".equals(call.name) && "([B)[B".equals(call.desc)) {
                        method.instructions.remove(call);
                    }
                }
                insn = next;
            }
        }
    }

    private static void stripIdentityEncodeCalls(ClassNode node) {
        for (MethodNode method : node.methods) {
            if (method.instructions == null) continue;
            for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; ) {
                AbstractInsnNode next = insn.getNext();
                if (insn.getOpcode() == Opcodes.INVOKESTATIC && insn instanceof MethodInsnNode) {
                    MethodInsnNode call = (MethodInsnNode) insn;
                    if (isAdapterOwner(node, call.owner)
                            && "encodeConfiguredPayload".equals(call.name)
                            && "([BLjava/lang/String;)[B".equals(call.desc)) {
                        AbstractInsnNode prev = call.getPrevious();
                        if (prev != null && prev.getOpcode() == Opcodes.ACONST_NULL) {
                            method.instructions.remove(prev);
                            method.instructions.remove(call);
                        }
                    }
                }
                insn = next;
            }
        }
    }

    private static void inlineAdapterConfigFields(ClassNode node, NoOneConnectorToolConfig config, String baseInternal) {
        Map<String, Object> scalars = new HashMap<String, Object>();
        scalars.put("cfgTrafficName", valueOrDefault(config.getTrafficName(), ""));
        scalars.put("cfgTrafficValue", valueOrDefault(config.getTrafficValue(), ""));
        scalars.put("cfgRequestMethod", valueOrDefault(config.getRequestMethod(), "POST"));
        scalars.put("cfgRequestContentType", valueOrDefault(config.getRequestContentType(), ""));
        scalars.put("cfgRequestFieldName", valueOrDefault(config.getRequestFieldName(), "payload"));
        scalars.put("cfgReqLeftAnchor", valueOrDefault(config.getRequestLeftAnchor(), ""));
        scalars.put("cfgReqRightAnchor", valueOrDefault(config.getRequestRightAnchor(), ""));
        scalars.put("cfgMaxEncodedBodyBytes", Integer.valueOf(config.getMaxEncodedBodyBytes() <= 0 ? 1048652 : config.getMaxEncodedBodyBytes()));
        scalars.put("cfgRespStatus", Integer.valueOf(config.getRespStatus() <= 0 ? 200 : config.getRespStatus()));
        scalars.put("cfgRespContentType", valueOrDefault(config.getRespContentType(), "application/octet-stream"));
        scalars.put("cfgRespHasCacheControl", Integer.valueOf(config.isRespHasCacheControl() ? 1 : 0));
        scalars.put("cfgRespCarrierField", valueOrDefault(config.getRespCarrierField(), ""));
        scalars.put("cfgRespTemplatePrefix", valueOrDefault(config.getRespTemplatePrefix(), ""));
        scalars.put("cfgRespTemplateSuffix", valueOrDefault(config.getRespTemplateSuffix(), ""));
        scalars.put("cfgFallbackStatus", Integer.valueOf(config.getFallbackStatus() <= 0 ? 200 : config.getFallbackStatus()));
        scalars.put("cfgFallbackContentType", valueOrDefault(config.getFallbackContentType(), "application/json"));
        scalars.put("cfgFallbackBody", valueOrDefault(config.getFallbackBody(), "{\"status\":\"ok\"}"));

        String[] respHeaders = config.getRespHeaders() == null ? new String[0] : config.getRespHeaders();
        boolean usesRespHeadersField = false;

        for (MethodNode method : node.methods) {
            if (method.instructions == null) continue;
            for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; ) {
                AbstractInsnNode next = insn.getNext();
                if (insn.getOpcode() == Opcodes.GETSTATIC && insn instanceof FieldInsnNode) {
                    FieldInsnNode field = (FieldInsnNode) insn;
                    if (isAdapterOwner(node, field.owner)) {
                        if (scalars.containsKey(field.name)) {
                            Object val = scalars.get(field.name);
                            if (val instanceof String) {
                                method.instructions.set(field, new LdcInsnNode(val));
                            } else {
                                InsnList replacement = new InsnList();
                                pushAsmInt(replacement, ((Integer) val).intValue());
                                method.instructions.insertBefore(field, replacement);
                                method.instructions.remove(field);
                            }
                        } else if ("cfgRespHeaders".equals(field.name)) {
                            if (respHeaders.length == 0) {
                                method.instructions.set(field, new InsnNode(Opcodes.ACONST_NULL));
                            } else {
                                usesRespHeadersField = true;
                            }
                        }
                    }
                }
                insn = next;
            }
        }

        if (usesRespHeadersField) {
            MethodNode initializer = findMethodByNameAndDesc(node, "<clinit>", "()V");
            if (initializer == null) {
                initializer = new MethodNode(Opcodes.ACC_STATIC, "<clinit>", "()V", null, null);
                initializer.instructions.add(new InsnNode(Opcodes.RETURN));
                node.methods.add(initializer);
            }
            InsnList init = new InsnList();
            pushAsmInt(init, respHeaders.length);
            init.add(new TypeInsnNode(Opcodes.ANEWARRAY, "java/lang/String"));
            for (int i = 0; i < respHeaders.length; i++) {
                init.add(new InsnNode(Opcodes.DUP));
                pushAsmInt(init, i);
                init.add(new LdcInsnNode(respHeaders[i]));
                init.add(new InsnNode(Opcodes.AASTORE));
            }
            init.add(new FieldInsnNode(Opcodes.PUTSTATIC, baseInternal, "cfgRespHeaders", "[Ljava/lang/String;"));
            initializer.instructions.insert(init);
        }
    }

    private static void inlineWebFluxConfigMethods(ClassNode node, NoOneConnectorToolConfig config) {
        Map<String, Object> scalars = new HashMap<String, Object>();
        scalars.put("cfgTrafficMode", valueOrDefault(config.getTrafficMode(), "header"));
        scalars.put("cfgTrafficName", valueOrDefault(config.getTrafficName(), ""));
        scalars.put("cfgTrafficValue", valueOrDefault(config.getTrafficValue(), ""));
        scalars.put("cfgRequestMethod", valueOrDefault(config.getRequestMethod(), "POST"));
        scalars.put("cfgRequestContentType", valueOrDefault(config.getRequestContentType(), ""));
        scalars.put("cfgRequestCarrierType", valueOrDefault(config.getRequestCarrierType(), "raw_body"));
        scalars.put("cfgRequestFieldName", valueOrDefault(config.getRequestFieldName(), "payload"));
        scalars.put("cfgRequestEncoding", valueOrDefault(config.getRequestEncoding(), "raw"));
        scalars.put("cfgReqLeftAnchor", valueOrDefault(config.getRequestLeftAnchor(), ""));
        scalars.put("cfgReqRightAnchor", valueOrDefault(config.getRequestRightAnchor(), ""));
        scalars.put("cfgReqFileName", valueOrDefault(config.getReqFileName(), ""));
        scalars.put("cfgReqPartContentType", valueOrDefault(config.getReqPartContentType(), ""));
        scalars.put("cfgMaxEncodedBodyBytes", Integer.valueOf(config.getMaxEncodedBodyBytes() <= 0 ? 1048652 : config.getMaxEncodedBodyBytes()));
        scalars.put("cfgRespStatus", Integer.valueOf(config.getRespStatus() <= 0 ? 200 : config.getRespStatus()));
        scalars.put("cfgRespContentType", valueOrDefault(config.getRespContentType(), "application/octet-stream"));
        scalars.put("cfgRespHasCacheControl", Integer.valueOf(config.isRespHasCacheControl() ? 1 : 0));
        scalars.put("cfgRespCarrierType", valueOrDefault(config.getRespCarrierType(), "raw_body"));
        scalars.put("cfgRespCarrierField", valueOrDefault(config.getRespCarrierField(), ""));
        scalars.put("cfgRespTemplatePrefix", valueOrDefault(config.getRespTemplatePrefix(), ""));
        scalars.put("cfgRespTemplateSuffix", valueOrDefault(config.getRespTemplateSuffix(), ""));
        scalars.put("cfgRespTemplate", valueOrDefault(config.getRespTemplate(), ""));
        scalars.put("cfgRespLeftAnchor", valueOrDefault(config.getRespLeftAnchor(), ""));
        scalars.put("cfgRespRightAnchor", valueOrDefault(config.getRespRightAnchor(), ""));
        scalars.put("cfgRespFileName", valueOrDefault(config.getRespFileName(), ""));
        scalars.put("cfgRespPartContentType", valueOrDefault(config.getRespPartContentType(), ""));
        scalars.put("cfgRespEncoding", valueOrDefault(config.getRespEncoding(), "raw"));
        scalars.put("cfgFallbackStatus", Integer.valueOf(config.getFallbackStatus() <= 0 ? 200 : config.getFallbackStatus()));
        scalars.put("cfgFallbackContentType", valueOrDefault(config.getFallbackContentType(), "application/json"));
        scalars.put("cfgFallbackBody", valueOrDefault(config.getFallbackBody(), "{\"status\":\"ok\"}"));

        Set<String> emptyArrays = new HashSet<String>();
        Map<String, String[]> arrayConfigs = new HashMap<String, String[]>();
        arrayConfigs.put("cfgReqMatchRules", config.getReqMatchRules());
        arrayConfigs.put("cfgReqHeaders", config.getReqHeaders());
        arrayConfigs.put("cfgReqQueryParams", config.getReqQueryParams());
        arrayConfigs.put("cfgReqCookies", config.getReqCookies());
        arrayConfigs.put("cfgReqExtraFields", config.getReqExtraFields());
        arrayConfigs.put("cfgRespHeaders", config.getRespHeaders());
        arrayConfigs.put("cfgRespExtraFields", config.getRespExtraFields());
        for (Map.Entry<String, String[]> arrayConfig : arrayConfigs.entrySet()) {
            String[] values = arrayConfig.getValue();
            if (values == null || values.length == 0) emptyArrays.add(arrayConfig.getKey());
        }

        for (MethodNode method : node.methods) {
            if (method.instructions == null) continue;
            for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; ) {
                AbstractInsnNode next = insn.getNext();
                if (insn.getOpcode() == Opcodes.INVOKESTATIC && insn instanceof MethodInsnNode) {
                    MethodInsnNode call = (MethodInsnNode) insn;
                    if (isAdapterOwner(node, call.owner)) {
                        if (scalars.containsKey(call.name) && call.desc.startsWith("()")) {
                            Object value = scalars.get(call.name);
                            if (value instanceof String) {
                                method.instructions.set(call, new LdcInsnNode(value));
                            } else {
                                InsnList replacement = new InsnList();
                                pushAsmInt(replacement, ((Integer) value).intValue());
                                method.instructions.insertBefore(call, replacement);
                                method.instructions.remove(call);
                            }
                        } else if (emptyArrays.contains(call.name) && "()[Ljava/lang/String;".equals(call.desc)) {
                            InsnList replacement = new InsnList();
                            replacement.add(new InsnNode(Opcodes.ICONST_0));
                            replacement.add(new TypeInsnNode(Opcodes.ANEWARRAY, "java/lang/String"));
                            method.instructions.insertBefore(call, replacement);
                            method.instructions.remove(call);
                        }
                    }
                }
                insn = next;
            }
        }
    }

    private static void pruneUnusedFields(ClassNode node) {
        Set<String> used = new HashSet<String>();
        used.add("connector");
        used.add("sharedConnector");
        for (MethodNode method : node.methods) {
            if (method.instructions == null) continue;
            for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; insn = insn.getNext()) {
                if (insn instanceof FieldInsnNode) {
                    FieldInsnNode field = (FieldInsnNode) insn;
                    if (isAdapterOwner(node, field.owner)) {
                        used.add(field.name);
                    }
                }
            }
        }
        List<FieldNode> kept = new ArrayList<FieldNode>();
        for (FieldNode field : node.fields) {
            if (used.contains(field.name)) {
                kept.add(field);
            }
        }
        node.fields = kept;
    }

    private static boolean isAdapterOwner(ClassNode node, String owner) {
        return node.name.equals(owner) || BASE_INTERNAL.equals(owner)
                || WEBFLUX_INTERNAL.equals(owner) || NETTY_INTERNAL.equals(owner);
    }

    private static MethodNode findMethod(ClassNode node, String key) {
        for (MethodNode method : node.methods) {
            if ((method.name + method.desc).equals(key)) return method;
        }
        return null;
    }

    private static byte[] readClassBytes(ClassLoader cl, String internalName) {
        String resource = internalName + ".class";
        InputStream in = cl.getResourceAsStream(resource);
        if (in == null) {
            throw new IllegalStateException("Missing adapter template resource: " + resource);
        }
        try {
            ByteArrayOutputStream out = new ByteArrayOutputStream(4096);
            byte[] buf = new byte[4096];
            int n;
            while ((n = in.read(buf)) != -1) {
                out.write(buf, 0, n);
            }
            return out.toByteArray();
        } catch (IOException e) {
            throw new IllegalStateException("Failed to read adapter template resource: " + resource, e);
        } finally {
            try {
                in.close();
            } catch (IOException ignored) {
                // ignore close error
            }
        }
    }

    private static final class StringArrayImplementation implements Implementation {
        private final String[] chunks;

        StringArrayImplementation(String[] chunks) {
            this.chunks = chunks;
        }

        @Override
        public InstrumentedType prepare(InstrumentedType instrumentedType) {
            return instrumentedType;
        }

        @Override
        public ByteCodeAppender appender(Target implementationTarget) {
            return new ByteCodeAppender() {
                @Override
                public Size apply(
                        net.bytebuddy.jar.asm.MethodVisitor mv,
                        Context implementationContext,
                        MethodDescription instrumentedMethod
                ) {
                    pushInt(mv, chunks.length);
                    mv.visitTypeInsn(net.bytebuddy.jar.asm.Opcodes.ANEWARRAY, "java/lang/String");
                    for (int i = 0; i < chunks.length; i++) {
                        mv.visitInsn(net.bytebuddy.jar.asm.Opcodes.DUP);
                        pushInt(mv, i);
                        mv.visitLdcInsn(chunks[i]);
                        mv.visitInsn(net.bytebuddy.jar.asm.Opcodes.AASTORE);
                    }
                    mv.visitInsn(net.bytebuddy.jar.asm.Opcodes.ARETURN);
                    return new Size(4, instrumentedMethod.getStackSize());
                }
            };
        }

        private static void pushInt(net.bytebuddy.jar.asm.MethodVisitor mv, int value) {
            if (value >= -1 && value <= 5) {
                mv.visitInsn(net.bytebuddy.jar.asm.Opcodes.ICONST_0 + value);
            } else if (value >= Byte.MIN_VALUE && value <= Byte.MAX_VALUE) {
                mv.visitIntInsn(net.bytebuddy.jar.asm.Opcodes.BIPUSH, value);
            } else if (value >= Short.MIN_VALUE && value <= Short.MAX_VALUE) {
                mv.visitIntInsn(net.bytebuddy.jar.asm.Opcodes.SIPUSH, value);
            } else {
                mv.visitLdcInsn(Integer.valueOf(value));
            }
        }
    }
}
