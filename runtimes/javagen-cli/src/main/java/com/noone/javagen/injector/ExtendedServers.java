package com.noone.javagen.injector;

import com.reajason.javaweb.memshell.MemShellRegistry;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;
import com.reajason.javaweb.memshell.config.ShellToolConfig;
import com.reajason.javaweb.memshell.obfuscation.MethodContracts;
import com.reajason.javaweb.memshell.obfuscation.MethodSignature;
import com.reajason.javaweb.memshell.server.AbstractServer;
import com.reajason.javaweb.memshell.server.InjectorMapping;
import com.reajason.javaweb.memshell.server.ToolMapping;
import com.reajason.javaweb.memshell.spi.ShellToolProvider;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;

import java.lang.reflect.Field;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.Map;
import java.util.Set;
import java.util.function.Supplier;

public final class ExtendedServers {

    public static final String SHELL_DUBBO_FILTER = "DubboFilter";
    public static final String SHELL_TRIPLE_SERVICE = "TripleService";
    public static final String SHELL_DUBBO_EXPORTER = "DubboExporter";
    public static final String SHELL_DUBBO_SERVICE = "DubboService";
    public static final String SHELL_GRPC_INTERCEPTOR = "GrpcInterceptor";
    public static final String SHELL_GRPC_SERVICE = "GrpcService";
    public static final String SHELL_SCG_GLOBAL_FILTER = "ScgGlobalFilter";
    public static final String SHELL_XXLJOB_HANDLER = "XxlJobHandler";
    public static final String SHELL_NETTY_HANDLER = "NettyHandler";
    public static final String SHELL_QUARTZ_JOB = "QuartzJob";

    public static final String SERVER_DUBBO = "Dubbo";
    public static final String SERVER_GRPC = "Grpc";
    public static final String SERVER_SCG = "SpringCloudGateway";
    public static final String SERVER_QUARTZ = "Quartz";

    private static volatile boolean registered = false;

    private ExtendedServers() {
    }

    public static synchronized void ensureRegistered() {
        MemShellRegistry registry = MemShellRegistry.getInstance();
        registry.init();
        if (registered) {
            return;
        }
        registered = true;

        registerIfAbsent(registry, SERVER_DUBBO, DubboServer::new);
        registerIfAbsent(registry, SERVER_GRPC, GrpcServer::new);
        registerIfAbsent(registry, SERVER_SCG, SpringCloudGatewayServer::new);
        registerIfAbsent(registry, SERVER_QUARTZ, QuartzServer::new);

        augmentServer(registry, "XXLJOB", SHELL_XXLJOB_HANDLER, XxlJobHandlerInjector.class.getName(),
                SHELL_NETTY_HANDLER, XxlJobNettyHandlerInjector.class.getName());
        augmentServer(registry, "SpringWebFlux", SHELL_SCG_GLOBAL_FILTER, ScgGlobalFilterInjector.class.getName(),
                null, null);
    }

    private static void registerIfAbsent(MemShellRegistry registry, String name, Supplier<AbstractServer> supplier) {
        if (registry.getServer(name) == null) {
            registry.registerServer(name, supplier);
        }
    }

    @SuppressWarnings({"unchecked", "rawtypes"})
    private static void augmentServer(MemShellRegistry registry, String serverName,
                                      String extraShellType, String extraInjectorClass,
                                      String overrideShellType, String overrideInjectorClass) {
        AbstractServer existing = registry.getServer(serverName);
        if (existing == null) {
            return;
        }
        InjectorMapping existingMapping = existing.getShellInjectorMapping();
        if (existingMapping.getInjector(extraShellType) != null
                && (overrideShellType == null
                || overrideInjectorClass.equals(existingMapping.getInjector(overrideShellType)))) {
            return;
        }
        AugmentedServer augmented = new AugmentedServer(existing, extraShellType, extraInjectorClass,
                overrideShellType, overrideInjectorClass);
        for (String tool : registry.getSupportedTools()) {
            ShellToolProvider provider = registry.getToolProvider(tool);
            if (provider != null && provider.getToolMapping() != null) {
                augmented.addToolMapping(tool, provider.getToolMapping());
            }
        }
        try {
            Field instancesField = MemShellRegistry.class.getDeclaredField("serverInstances");
            instancesField.setAccessible(true);
            Map instances = (Map) instancesField.get(registry);
            instances.put(serverName, augmented);

            Field suppliersField = MemShellRegistry.class.getDeclaredField("serverSuppliers");
            suppliersField.setAccessible(true);
            Map suppliers = (Map) suppliersField.get(registry);
            suppliers.put(serverName, (Supplier<AbstractServer>) () -> augmented);
        } catch (Throwable ignored) {
        }
    }

    public static final class DubboServer extends AbstractServer {
        private static final Set<String> SHELL_FIELD_CONTRACTS = Collections.unmodifiableSet(
                new LinkedHashSet<String>(Arrays.asList(
                        "COMPONENT_TYPE",
                        "shell",
                        "state",
                        "delegateInvoker",
                        "delegateService",
                        "dubboClassLoader",
                        "invocationCapture",
                        "proxy",
                        "message",
                        "invokerInterface",
                        "msg",
                        "bridgeRecord",
                        "bridgeShell",
                        "bridgeOwner",
                        "childHandlers"
                )));

        private static final InjectorMapping MAPPING = InjectorMapping.builder()
                .addInjector(SHELL_DUBBO_FILTER, DubboFilterInjector.class.getName())
                .addInjector(SHELL_TRIPLE_SERVICE, DubboTripleInjector.class.getName())
                .addInjector(SHELL_DUBBO_EXPORTER, DubboExporterInjector.class.getName())
                .addInjector(SHELL_DUBBO_SERVICE, DubboServiceInjector.class.getName())
                .build();

        private static final Set<MethodSignature> INJECTOR_METHOD_CONTRACTS = Collections.unmodifiableSet(
                new LinkedHashSet<MethodSignature>(Arrays.asList(
                        MethodSignature.of("getClassName", "()Ljava/lang/String;"),
                        MethodSignature.of("getBase64String", "()Ljava/lang/String;"),
                        MethodSignature.of("getUrlPattern", "()Ljava/lang/String;"),
                        MethodSignature.of("getComponentType", "()Ljava/lang/String;"),
                        MethodSignature.of("getShellComponent", "()Ljava/lang/Object;"),
                        MethodSignature.of("getDelegateInvoker", "()Ljava/lang/Object;"),
                        MethodSignature.of("replaceDelegateInvoker", "(Ljava/lang/Object;)Z"),
                        MethodSignature.of("getOriginalService", "()Ljava/lang/Object;"),
                        MethodSignature.of("replaceOriginalService", "(Ljava/lang/Object;)Z"),
                        MethodSignature.of("restoreComponent", "()Z"),
                        MethodSignature.of("onChildRestored", "(Ljava/lang/Object;)V"),
                        MethodSignature.of("bridgeInvoke", "(Ljava/lang/Object;)[B"),
                        MethodSignature.of("getBridgeRecord", "()Ljava/lang/Object;")
                )));

        @Override
        public int getMinimumTargetJreVersion() {
            return Opcodes.V1_8;
        }

        @Override
        public InjectorMapping getShellInjectorMapping() {
            return MAPPING;
        }

        @Override
        public String getShellPackageName(String serverName) {
            return "org.apache.dubbo.rpc.filter";
        }

        @Override
        public Set<String> getShellFieldContracts(String shellType) {
            return SHELL_FIELD_CONTRACTS;
        }

        @Override
        public Set<MethodSignature> getInjectorMethodContracts(String shellType) {
            return INJECTOR_METHOD_CONTRACTS;
        }
    }

    public static final class GrpcServer extends AbstractServer {
        private static final InjectorMapping MAPPING = InjectorMapping.builder()
                .addInjector(SHELL_GRPC_INTERCEPTOR, GrpcServerInterceptorInjector.class.getName())
                .addInjector(SHELL_GRPC_SERVICE, GrpcServerInterceptorInjector.class.getName())
                .build();

        @Override
        public int getMinimumTargetJreVersion() {
            return Opcodes.V1_8;
        }

        @Override
        public InjectorMapping getShellInjectorMapping() {
            return MAPPING;
        }

        @Override
        public String getShellPackageName(String serverName) {
            return "io.grpc.internal.handlers";
        }
    }

    public static final class SpringCloudGatewayServer extends AbstractServer {
        private static final InjectorMapping MAPPING = InjectorMapping.builder()
                .addInjector(SHELL_SCG_GLOBAL_FILTER, ScgGlobalFilterInjector.class.getName())
                .build();

        @Override
        public int getMinimumTargetJreVersion() {
            return Opcodes.V1_8;
        }

        @Override
        public InjectorMapping getShellInjectorMapping() {
            return MAPPING;
        }

        @Override
        public String getShellPackageName(String serverName) {
            return "org.springframework.cloud.gateway.filter";
        }
    }

    public static final class QuartzServer extends AbstractServer {
        private static final InjectorMapping MAPPING = InjectorMapping.builder()
                .addInjector(SHELL_QUARTZ_JOB, QuartzJobInjector.class.getName())
                .build();

        private static final Set<MethodSignature> SHELL_CONTRACTS = Collections.unmodifiableSet(
                new LinkedHashSet<MethodSignature>(Arrays.asList(
                        MethodSignature.of("equals", "(Ljava/lang/Object;)Z"),
                        MethodSignature.of("execute", "(Ljava/lang/Object;)V"),
                        MethodSignature.of("execute", "(Lorg/quartz/JobExecutionContext;)V")
                )));

        @Override
        public int getMinimumTargetJreVersion() {
            return Opcodes.V1_8;
        }

        @Override
        public InjectorMapping getShellInjectorMapping() {
            return MAPPING;
        }

        @Override
        public String getShellPackageName(String serverName) {
            return "org.quartz.jobs.handlers";
        }

        @Override
        public Set<MethodSignature> getShellMethodContracts(String shellType) {
            return SHELL_CONTRACTS;
        }

        @Override
        public byte[] postProcessShellBytes(byte[] shellBytes, ShellConfig shellConfig,
                                            ShellToolConfig shellToolConfig, InjectorConfig injectorConfig) {
            ClassReader cr = new ClassReader(shellBytes);
            ClassWriter cw = new ClassWriter(cr, ClassWriter.COMPUTE_MAXS);
            cr.accept(new ClassVisitor(Opcodes.ASM9, cw) {
                private String internalName;

                @Override
                public void visit(int version, int access, String name, String signature,
                                  String superName, String[] interfaces) {
                    this.internalName = name;
                    Set<String> ifaces = new LinkedHashSet<String>();
                    if (interfaces != null) {
                        Collections.addAll(ifaces, interfaces);
                    }
                    ifaces.add("org/quartz/Job");
                    super.visit(version, access, name, signature, superName, ifaces.toArray(new String[0]));
                }

                @Override
                public void visitEnd() {
                    MethodVisitor mv = cv.visitMethod(
                            Opcodes.ACC_PUBLIC,
                            "execute",
                            "(Lorg/quartz/JobExecutionContext;)V",
                            null,
                            new String[]{"org/quartz/JobExecutionException"});
                    mv.visitCode();
                    mv.visitVarInsn(Opcodes.ALOAD, 0);
                    mv.visitVarInsn(Opcodes.ALOAD, 1);
                    mv.visitMethodInsn(Opcodes.INVOKEVIRTUAL, internalName, "execute", "(Ljava/lang/Object;)V", false);
                    mv.visitInsn(Opcodes.RETURN);
                    mv.visitMaxs(2, 2);
                    mv.visitEnd();
                    super.visitEnd();
                }
            }, 0);
            return cw.toByteArray();
        }
    }

    private static final class AugmentedServer extends AbstractServer {
        private final AbstractServer delegate;
        private final InjectorMapping mapping;
        private final String extraShellType;

        private static final Set<MethodSignature> XXL_CONTRACTS = Collections.unmodifiableSet(
                new LinkedHashSet<MethodSignature>(Arrays.asList(
                        MethodSignature.of("equals", "(Ljava/lang/Object;)Z"),
                        MethodSignature.of("execute", "()V"),
                        MethodSignature.of("execute", "(Ljava/lang/String;)Ljava/lang/Object;")
                )));

        private AugmentedServer(AbstractServer delegate, String extraShellType, String extraInjectorClass,
                                String overrideShellType, String overrideInjectorClass) {
            this.delegate = delegate;
            this.extraShellType = extraShellType;
            InjectorMapping.InjectorMappingBuilder b = InjectorMapping.builder();
            InjectorMapping orig = delegate.getShellInjectorMapping();
            for (String t : orig.getSupportedShellTypes()) {
                if (overrideShellType != null && overrideShellType.equals(t)) {
                    b.addInjector(t, overrideInjectorClass);
                } else {
                    b.addInjector(t, orig.getInjector(t));
                }
            }
            b.addInjector(extraShellType, extraInjectorClass);
            this.mapping = b.build();
        }

        @Override
        public InjectorMapping getShellInjectorMapping() {
            return mapping;
        }

        @Override
        public Class<?> getListenerInterceptor() {
            return delegate.getListenerInterceptor();
        }

        @Override
        public ClassLoader getInjectorTemplateClassLoader() {
            return ExtendedServers.class.getClassLoader();
        }

        @Override
        public int getMinimumTargetJreVersion() {
            return delegate.getMinimumTargetJreVersion();
        }

        @Override
        public Set<MethodSignature> getShellMethodContracts(String shellType) {
            if (SHELL_XXLJOB_HANDLER.equals(shellType)) {
                return XXL_CONTRACTS;
            }
            return delegate.getShellMethodContracts(shellType);
        }

        @Override
        public Set<String> getShellFieldContracts(String shellType) {
            return delegate.getShellFieldContracts(shellType);
        }

        @Override
        public Set<MethodSignature> getInjectorMethodContracts(String shellType) {
            return delegate.getInjectorMethodContracts(shellType);
        }

        @Override
        public Map<String, Object> getShellObfuscationOptionOverrides(String shellType) {
            return delegate.getShellObfuscationOptionOverrides(shellType);
        }

        @Override
        public byte[] postProcessShellBytes(byte[] shellBytes, ShellConfig shellConfig,
                                            ShellToolConfig shellToolConfig, InjectorConfig injectorConfig) {
            if (extraShellType.equals(shellConfig.getShellType())) {
                return shellBytes;
            }
            return delegate.postProcessShellBytes(shellBytes, shellConfig, shellToolConfig, injectorConfig);
        }

        @Override
        public byte[] postProcessInjectorBytes(byte[] injectorBytes, ShellConfig shellConfig,
                                               ShellToolConfig shellToolConfig, InjectorConfig injectorConfig) {
            if (extraShellType.equals(shellConfig.getShellType())) {
                return injectorBytes;
            }
            return delegate.postProcessInjectorBytes(injectorBytes, shellConfig, shellToolConfig, injectorConfig);
        }

        @Override
        public Map<String, ToolMapping> getToolMappingOverrides() {
            return delegate.getToolMappingOverrides();
        }

        @Override
        public String getShellClassName(String serverName, String shellType) {
            return delegate.getShellClassName(serverName, shellType);
        }

        @Override
        public String getShellPackageName(String serverName) {
            return delegate.getShellPackageName(serverName);
        }
    }
}
