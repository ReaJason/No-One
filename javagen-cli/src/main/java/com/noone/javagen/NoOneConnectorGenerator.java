package com.noone.javagen;

import com.noone.javagen.adapter.NoOneAdapterBase;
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

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.Base64;
import java.util.Collections;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.zip.GZIPOutputStream;

public class NoOneConnectorGenerator extends ByteBuddyShellGenerator<NoOneConnectorToolConfig> {

    private static final String BASE_INTERNAL = NoOneAdapterBase.class.getName().replace('.', '/');
    static final int MAX_CHUNK_CHARS = 16384;

    public NoOneConnectorGenerator(ShellConfig config, NoOneConnectorToolConfig toolConfig) {
        super(config, toolConfig);
    }

    @Override
    protected DynamicType.Builder<?> getBuilder() {
        String pskHex = shellToolConfig.getPskHex();
        String mode = shellToolConfig.getTrafficMode() == null ? "header" : shellToolConfig.getTrafficMode();
        String name = shellToolConfig.getTrafficName() == null ? "" : shellToolConfig.getTrafficName();
        String value = shellToolConfig.getTrafficValue() == null ? "" : shellToolConfig.getTrafficValue();
        String connectorClassName = shellToolConfig.getConnectorClassName();
        String resolvedConnectorClassName = (connectorClassName == null || connectorClassName.trim().isEmpty())
                ? "NoOneConnector"
                : connectorClassName.trim();
        String[] chunks = encodeConnectorChunks(shellToolConfig.getConnectorBase64(), connectorClassName);
        String[] reqMatchRules = shellToolConfig.getReqMatchRules() == null ? new String[0] : shellToolConfig.getReqMatchRules();
        String[] reqHeaders = shellToolConfig.getReqHeaders() == null ? new String[0] : shellToolConfig.getReqHeaders();
        String[] reqQueryParams = shellToolConfig.getReqQueryParams() == null ? new String[0] : shellToolConfig.getReqQueryParams();
        String[] reqCookies = shellToolConfig.getReqCookies() == null ? new String[0] : shellToolConfig.getReqCookies();
        String[] reqExtraFields = shellToolConfig.getReqExtraFields() == null ? new String[0] : shellToolConfig.getReqExtraFields();
        String[] respHeaders = shellToolConfig.getRespHeaders() == null ? new String[0] : shellToolConfig.getRespHeaders();
        String[] respExtraFields = shellToolConfig.getRespExtraFields() == null ? new String[0] : shellToolConfig.getRespExtraFields();
        int maxEncodedBody = shellToolConfig.getMaxEncodedBodyBytes() <= 0
                ? (5 * 1024 * 1024)
                : shellToolConfig.getMaxEncodedBodyBytes();
        int respStatus = shellToolConfig.getRespStatus() <= 0 ? 200 : shellToolConfig.getRespStatus();
        int fbStatus = shellToolConfig.getFallbackStatus() <= 0 ? 200 : shellToolConfig.getFallbackStatus();

        return redefineFlattenedTemplate()
                .method(ElementMatchers.named("cfgPskHex")).intercept(FixedValue.value(pskHex))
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
                        shellToolConfig.getFallbackBody() == null ? "{\"status\":\"ok\"}" : shellToolConfig.getFallbackBody()))
                .method(ElementMatchers.named("cfgConnectorClassName")).intercept(FixedValue.value(resolvedConnectorClassName))
                .method(ElementMatchers.named("cfgConnectorChunks")).intercept(new StringArrayImplementation(chunks));
    }

    private DynamicType.Builder<?> redefineFlattenedTemplate() {
        String templateClassName = shellToolConfig.getShellTemplateClassName();
        if (templateClassName == null || templateClassName.trim().isEmpty()) {
            throw new IllegalStateException("shellTemplateClassName is required");
        }
        ClassLoader cl = NoOneConnectorGenerator.class.getClassLoader();
        byte[] flattenedBytes = flattenAdapterTemplate(templateClassName, cl, shellToolConfig);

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
        String childInternal = templateClassName.replace('.', '/');
        byte[] childRaw = readClassBytes(cl, childInternal);
        ClassNode childNode = new ClassNode();
        new ClassReader(childRaw).accept(childNode, 0);

        if (!BASE_INTERNAL.equals(childNode.superName)) {
            return childRaw;
        }

        byte[] baseRaw = readClassBytes(cl, BASE_INTERNAL);
        ClassNode baseNode = new ClassNode();
        new ClassReader(baseRaw).accept(baseNode, 0);

        // Flatten superclass directly to java/lang/ClassLoader so the output class is 100% self-contained.
        // The signature attribute still names the template superclass; remapping would make it self-referential.
        childNode.signature = null;
        childNode.superName = baseNode.superName;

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
        for (MethodNode m : baseNode.methods) {
            if ("<init>".equals(m.name) || "<clinit>".equals(m.name)) {
                continue;
            }
            if (existingMethods.add(m.name + m.desc)) {
                childNode.methods.add(m);
            }
        }

        specializeAdapterMethods(childNode, baseNode, templateClassName, config);
        pruneUnreachableMethods(childNode, childMethods);

        // Rewrite super() call in concrete adapter constructor:
        //   INVOKESPECIAL NoOneAdapterBase.<init>()V
        // ->
        //   INVOKESTATIC <child>.resolveParentLoader()Ljava/lang/ClassLoader;
        //   INVOKESPECIAL java/lang/ClassLoader.<init>(Ljava/lang/ClassLoader;)V
        for (MethodNode m : childNode.methods) {
            if (!"<init>".equals(m.name)) {
                continue;
            }
            InsnList insns = m.instructions;
            for (AbstractInsnNode insn = insns.getFirst(); insn != null; insn = insn.getNext()) {
                if (insn.getOpcode() == Opcodes.INVOKESPECIAL && insn instanceof MethodInsnNode) {
                    MethodInsnNode call = (MethodInsnNode) insn;
                    if (BASE_INTERNAL.equals(call.owner) && "<init>".equals(call.name) && "()V".equals(call.desc)) {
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
                        break;
                    }
                }
            }
        }

        ClassWriter cw = new ClassWriter(ClassWriter.COMPUTE_MAXS);
        ClassRemapper remapper = new ClassRemapper(
                cw,
                new SimpleRemapper(Opcodes.ASM9, Collections.singletonMap(BASE_INTERNAL, childInternal))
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
            NoOneConnectorToolConfig config
    ) {
        boolean webFlux = templateClassName.endsWith("NoOneSpringWebFluxWebFilterAdapter")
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
                replaceMethod(childNode, baseNode, "matchesNettyRequestShape", "matchesNettyRequestShape" + requestShape.substring("matchesRequestShape".length()));
                replaceMethod(childNode, baseNode, "matchesNettyRequest", matchMethod);
                if ("matchesNettyRequestRules".equals(matchMethod)) {
                    specializeNettyMatchRules(childNode, config.getReqMatchRules());
                }
                replaceMethod(childNode, baseNode, "decodeNettyBody", "decodeNettyBody" + carrierMethodSuffix(carrier));
                replaceMethod(childNode, baseNode, "encodeNettyResponse", "encodeNettyResponse" + responseCarrierMethodSuffix(responseCarrier));
                replaceMethod(childNode, baseNode, "writeNettyResponse", "writeNettyResponse" + responseCarrierMethodSuffix(responseCarrier));
            } else {
                replaceMethod(childNode, baseNode, "matchesRequestShapeWebFlux", "matchesRequestShapeWebFlux" + requestShape.substring("matchesRequestShape".length()));
                replaceMethod(childNode, baseNode, "matchesTrafficWebFlux", matchMethod);
                if ("matchesTrafficWebFluxRules".equals(matchMethod)) {
                    specializeWebFluxMatchRules(childNode, config.getReqMatchRules());
                }
                replaceMethod(childNode, baseNode, "readBodyWebFlux", "readBodyWebFlux" + carrierMethodSuffix(carrier));
                replaceMethod(childNode, baseNode, "buildWebFluxEntity", "buildWebFluxEntity" + responseCarrierMethodSuffix(responseCarrier));
                replaceMethod(childNode, baseNode, "writeWebFluxConfigured", "writeWebFluxConfigured" + responseCarrierMethodSuffix(responseCarrier));
            }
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

        boolean standalone = templateClassName.endsWith("NoOneServletAdapter")
                || templateClassName.endsWith("NoOneSpringControllerAdapter");
        String handleMethod = standalone ? "handleNnepStandalone" : "handleNnepPipeline";

        replaceMethod(childNode, baseNode, "matchesRequestShape", requestShapeMethod(requestMethod, requestContentType));
        replaceMethod(childNode, baseNode, "matchesTraffic", matchMethod);
        if ("matchesTrafficRules".equals(matchMethod)) {
            specializeMatchRules(childNode, config.getReqMatchRules());
        }
        replaceMethod(childNode, baseNode, "readBody", readMethod);
        replaceMethod(childNode, baseNode, "decodeConfiguredPayload", decodeMethod);
        replaceMethod(childNode, baseNode, "encodeConfiguredPayload", encodeMethod);
        replaceMethod(childNode, baseNode, "writeConfiguredResponse", responseMethod);
        replaceMethod(childNode, baseNode, "handleNnep", handleMethod);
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

    private static void specializeMatchRules(ClassNode node, String[] rules) {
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
        instructions.add(new MethodInsnNode(
                Opcodes.INVOKESTATIC, BASE_INTERNAL, "matchesRequestShape",
                "(Ljavax/servlet/http/HttpServletRequest;)Z", false));
        instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        for (int i = 0; i + 3 < rules.length; i += 4) {
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
            instructions.add(new LdcInsnNode(rules[i] == null ? "" : rules[i].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 1] == null ? "" : rules[i + 1]));
            instructions.add(new LdcInsnNode(rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 3] == null ? "" : rules[i + 3]));
            instructions.add(new MethodInsnNode(
                    Opcodes.INVOKESTATIC, BASE_INTERNAL, "matchRule",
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

    private static void specializeWebFluxMatchRules(ClassNode node, String[] rules) {
        MethodNode method = findMethodByNameAndDesc(node, "matchesTrafficWebFlux",
                "(Lorg/springframework/web/server/ServerWebExchange;)Z");
        if (method == null) throw new IllegalStateException("Missing generated WebFlux traffic matcher");
        InsnList instructions = new InsnList();
        LabelNode reject = new LabelNode();
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
        instructions.add(new MethodInsnNode(
                Opcodes.INVOKESTATIC, BASE_INTERNAL, "matchesRequestShapeWebFlux",
                "(Lorg/springframework/web/server/ServerWebExchange;)Z", false));
        instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        for (int i = 0; i + 3 < rules.length; i += 4) {
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
            instructions.add(new LdcInsnNode(rules[i] == null ? "" : rules[i].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 1] == null ? "" : rules[i + 1]));
            instructions.add(new LdcInsnNode(rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 3] == null ? "" : rules[i + 3]));
            instructions.add(new MethodInsnNode(
                    Opcodes.INVOKESTATIC, BASE_INTERNAL, "matchRuleWebFlux",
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

    private static void specializeNettyMatchRules(ClassNode node, String[] rules) {
        MethodNode method = findMethodByNameAndDesc(node, "matchesNettyRequest",
                "(Lio/netty/handler/codec/http/HttpRequest;)Z");
        if (method == null) throw new IllegalStateException("Missing generated Netty traffic matcher");
        InsnList instructions = new InsnList();
        LabelNode reject = new LabelNode();
        instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
        instructions.add(new MethodInsnNode(
                Opcodes.INVOKEVIRTUAL, BASE_INTERNAL, "matchesNettyRequestShape",
                "(Lio/netty/handler/codec/http/HttpRequest;)Z", false));
        instructions.add(new JumpInsnNode(Opcodes.IFEQ, reject));
        for (int i = 0; i + 3 < rules.length; i += 4) {
            instructions.add(new VarInsnNode(Opcodes.ALOAD, 0));
            instructions.add(new LdcInsnNode(rules[i] == null ? "" : rules[i].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 1] == null ? "" : rules[i + 1]));
            instructions.add(new LdcInsnNode(rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase()));
            instructions.add(new LdcInsnNode(rules[i + 3] == null ? "" : rules[i + 3]));
            instructions.add(new MethodInsnNode(
                    Opcodes.INVOKESTATIC, BASE_INTERNAL, "matchNettyRule",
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

    private static MethodNode copyMethod(MethodNode source, String name) {
        MethodNode copy = new MethodNode(source.access, name, source.desc, source.signature,
                source.exceptions == null ? null : source.exceptions.toArray(new String[0]));
        source.accept(copy);
        return copy;
    }

    private static void pruneUnreachableMethods(ClassNode node, Set<String> childMethods) {
        Set<String> available = new HashSet<String>();
        for (MethodNode method : node.methods) available.add(method.name + method.desc);
        Set<String> reachable = new HashSet<String>();
        ArrayDeque<String> pending = new ArrayDeque<String>();
        for (MethodNode method : node.methods) {
            String key = method.name + method.desc;
            if (childMethods.contains(key) || "resolveParentLoader".equals(method.name)) pending.add(key);
        }
        while (!pending.isEmpty()) {
            String key = pending.removeFirst();
            if (!reachable.add(key)) continue;
            MethodNode method = findMethod(node, key);
            if (method == null || method.instructions == null) continue;
            for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; insn = insn.getNext()) {
                String called = null;
                if (insn instanceof MethodInsnNode) {
                    MethodInsnNode call = (MethodInsnNode) insn;
                    called = call.name + call.desc;
                } else if (insn instanceof InvokeDynamicInsnNode) {
                    InvokeDynamicInsnNode dynamic = (InvokeDynamicInsnNode) insn;
                    for (Object argument : dynamic.bsmArgs) {
                        if (argument instanceof Handle) {
                            Handle handle = (Handle) argument;
                            String candidate = handle.getName() + handle.getDesc();
                            if (available.contains(candidate) && !reachable.contains(candidate)) pending.add(candidate);
                        }
                    }
                }
                if (called != null && available.contains(called) && !reachable.contains(called)) pending.add(called);
            }
        }
        List<MethodNode> kept = new ArrayList<MethodNode>();
        for (MethodNode method : node.methods) {
            String key = method.name + method.desc;
            if ("<init>".equals(method.name) || "<clinit>".equals(method.name) || reachable.contains(key)) {
                kept.add(method);
            }
        }
        node.methods = kept;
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

    static String[] encodeConnectorChunks(String rawBase64) {
        return encodeConnectorChunks(rawBase64, null);
    }

    static String[] encodeConnectorChunks(String rawBase64, String targetConnectorClassName) {
        byte[] raw = Base64.getDecoder().decode(rawBase64);
        if (targetConnectorClassName != null && !targetConnectorClassName.trim().isEmpty()) {
            raw = ClassNameRandomizer.renameClass(raw, targetConnectorClassName.trim());
        }
        byte[] gzipped = gzip(raw);
        String encoded = Base64.getEncoder().encodeToString(gzipped);
        int len = encoded.length();
        int count = (len + MAX_CHUNK_CHARS - 1) / MAX_CHUNK_CHARS;
        if (count == 0) {
            return new String[]{""};
        }
        String[] chunks = new String[count];
        for (int i = 0; i < count; i++) {
            int start = i * MAX_CHUNK_CHARS;
            int end = Math.min(len, start + MAX_CHUNK_CHARS);
            chunks[i] = encoded.substring(start, end);
        }
        return chunks;
    }

    private static byte[] gzip(byte[] raw) {
        ByteArrayOutputStream bos = new ByteArrayOutputStream(raw.length / 2);
        try {
            GZIPOutputStream gos = new GZIPOutputStream(bos);
            try {
                gos.write(raw);
            } finally {
                gos.close();
            }
            return bos.toByteArray();
        } catch (IOException e) {
            throw new IllegalStateException("Failed to gzip connector bytecode", e);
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
