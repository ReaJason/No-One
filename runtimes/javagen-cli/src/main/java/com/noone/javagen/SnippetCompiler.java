package com.noone.javagen;

import com.google.gson.annotations.SerializedName;
import com.noone.javagen.snippet.CompileApiStubs;
import com.noone.javagen.snippet.DynamicStubGenerator;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.tree.AbstractInsnNode;
import org.objectweb.asm.tree.ClassNode;
import org.objectweb.asm.tree.InvokeDynamicInsnNode;
import org.objectweb.asm.tree.MethodNode;

import javax.tools.Diagnostic;
import javax.tools.DiagnosticCollector;
import javax.tools.FileObject;
import javax.tools.ForwardingJavaFileManager;
import javax.tools.JavaCompiler;
import javax.tools.JavaFileObject;
import javax.tools.SimpleJavaFileObject;
import javax.tools.StandardJavaFileManager;
import javax.tools.StandardLocation;
import javax.tools.ToolProvider;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.io.StringWriter;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.ServiceLoader;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

public final class SnippetCompiler {

    public static final String SCHEMA_VERSION = "noone.snippet.compile.v1";
    public static final int MAX_SOURCE_BYTES = 64 * 1024;
    public static final int MAX_CLASSES = 16;
    public static final int MAX_CLASSPATH_JARS = 8;
    public static final int MAX_STUB_CLASSES = 128;
    public static final int MAX_ARTIFACT_BYTES = 256 * 1024;
    private static final String ECJ_COMPILER_CLASS = "org.eclipse.jdt.internal.compiler.tool.EclipseCompiler";
    private static final List<Integer> SUPPORTED_RELEASES = Arrays.asList(5, 6, 7, 8, 11, 17, 21, 25);
    private static final Pattern ECJ_IMPORT_UNRESOLVED = Pattern.compile("The import ([A-Za-z0-9_$.*]+) cannot be resolved");
    private static final Pattern ECJ_PKG_IMPORT_UNRESOLVED = Pattern.compile("Only a type can be imported\\. ([A-Za-z0-9_$.]+) resolves to a package");
    private static final Pattern ECJ_TYPE_UNRESOLVED = Pattern.compile("([A-Za-z0-9_$.]+) cannot be resolved to a type");
    private static final Pattern ECJ_INDIRECT_UNRESOLVED = Pattern.compile("The type ([A-Za-z0-9_$.]+) cannot be resolved\\. It is indirectly referenced");
    private static final Pattern JAVAC_ACCESS_UNRESOLVED = Pattern.compile("cannot access ([A-Za-z0-9_$.]+)");
    private static final Pattern JAVAC_CLASSFILE_UNRESOLVED = Pattern.compile("class file for ([A-Za-z0-9_$.]+) not found");
    private static final Pattern JAVAC_SYMBOL_CLASS = Pattern.compile("symbol:\\s*class\\s+([A-Za-z0-9_$.]+)");
    private static final Pattern JAVAC_PKG_MISSING = Pattern.compile("package ([A-Za-z0-9_$.]+) does not exist");

    private SnippetCompiler() {
    }

    public static CompilerInfoResponse compilerInfo() {
        CompilerInfoResponse resp = new CompilerInfoResponse();
        JavaCompiler compiler = resolveCompiler();
        if (compiler != null) {
            resp.available = true;
            resp.compilerClass = compiler.getClass().getName();
            resp.engine = resp.compilerClass.equals(ECJ_COMPILER_CLASS) ? "ecj" : "jdk";
        } else {
            resp.available = false;
            resp.engine = "none";
        }
        resp.supportedReleases = new ArrayList<>(SUPPORTED_RELEASES);
        resp.maxSourceBytes = MAX_SOURCE_BYTES;
        resp.maxClasses = MAX_CLASSES;
        resp.maxArtifactBytes = MAX_ARTIFACT_BYTES;
        return resp;
    }

    public static CompileResponse compile(CompileRequest req) {
        long started = System.nanoTime();
        if (req == null) {
            return CompileResponse.error("invalid_input", "compile request is required");
        }
        String source = req.source == null ? "" : req.source;
        boolean jakartaMode = resolveJakartaMode(req);
        byte[] sourceBytes = source.getBytes(StandardCharsets.UTF_8);
        if (sourceBytes.length == 0 || source.trim().isEmpty()) {
            return CompileResponse.error("invalid_source", "Java source code is required");
        }
        if (sourceBytes.length > MAX_SOURCE_BYTES) {
            return CompileResponse.error(
                    "source_too_large",
                    "source size " + sourceBytes.length + " bytes exceeds limit of " + MAX_SOURCE_BYTES + " bytes");
        }

        int release = req.targetRelease <= 0 ? 8 : req.targetRelease;
        String levelFlag = mapTargetReleaseFlag(release);
        if (levelFlag == null) {
            return CompileResponse.error(
                    "unsupported_target_release",
                    "unsupported target_release " + release + " (supported: 5, 6, 7, 8, 11, 17, 21, 25)");
        }

        String fileBase = sanitizeSourceFileBase(req.sourceName, req.className);
        if (fileBase == null) {
            return CompileResponse.error("invalid_source_name", "invalid source file or class name");
        }

        JavaCompiler compiler = resolveCompiler();
        if (compiler == null) {
            return CompileResponse.error("compiler_unavailable", "no javax.tools.JavaCompiler implementation found (expected ECJ)");
        }

        DiagnosticCollector<JavaFileObject> diagnostics = new DiagnosticCollector<>();
        InMemoryFileManager fileManager = null;
        Path tempDir = null;
        Path tempSource = null;
        List<Path> tempClasspathJars = new ArrayList<>();
        boolean compiledOk = false;
        CompileResponse resp = new CompileResponse();
        resp.schemaVersion = SCHEMA_VERSION;
        resp.compilerEngine = compiler.getClass().getName().equals(ECJ_COMPILER_CLASS) ? "ecj" : "jdk";
        resp.targetRelease = release;

        try {
            tempDir = Files.createTempDirectory("noone-snippet-src-");
            tempSource = tempDir.resolve(fileBase + ".java");
            Files.write(tempSource, sourceBytes);

            List<String> cpEntries = new ArrayList<>();
            if (req.classpathJarsB64 != null && !req.classpathJarsB64.isEmpty()) {
                if (req.classpathJarsB64.size() > MAX_CLASSPATH_JARS) {
                    return CompileResponse.error("invalid_input",
                            "maximum " + MAX_CLASSPATH_JARS + " classpath JARs allowed");
                }
                int totalCpBytes = 0;
                for (int i = 0; i < req.classpathJarsB64.size(); i++) {
                    String rawB64 = req.classpathJarsB64.get(i);
                    if (rawB64 == null || rawB64.trim().isEmpty()) {
                        continue;
                    }
                    byte[] jarBytes = Base64.getDecoder().decode(rawB64.replaceAll("\\s+", ""));
                    totalCpBytes += jarBytes.length;
                    if (totalCpBytes > 16 * 1024 * 1024) {
                        return CompileResponse.error("payload_too_large", "classpath JARs exceed 16 MiB total limit");
                    }
                    Path cpFile = tempDir.resolve("cp-" + i + ".jar");
                    Files.write(cpFile, jarBytes);
                    tempClasspathJars.add(cpFile);
                    cpEntries.add(cpFile.toAbsolutePath().toString());
                }
            }

            if (req.stubClasses != null && !req.stubClasses.isEmpty()) {
                if (req.stubClasses.size() > MAX_STUB_CLASSES) {
                    return CompileResponse.error("invalid_input",
                            "maximum " + MAX_STUB_CLASSES + " dynamic stub classes allowed");
                }
                DynamicStubGenerator.GeneratedStubJar stubJar = DynamicStubGenerator.generateJar(req.stubClasses, release);
                if (stubJar.jarBytes.length > 0) {
                    Path stubFile = tempDir.resolve("dynamic-stubs.jar");
                    Files.write(stubFile, stubJar.jarBytes);
                    tempClasspathJars.add(stubFile);
                    cpEntries.add(stubFile.toAbsolutePath().toString());
                    resp.generatedStubClasses.addAll(stubJar.generatedClasses);
                }
            }

            StandardJavaFileManager stdManager = compiler.getStandardFileManager(diagnostics, Locale.ENGLISH, StandardCharsets.UTF_8);
            List<java.io.File> cpFiles = new ArrayList<>(tempClasspathJars.size());
            for (Path cpFile : tempClasspathJars) {
                cpFiles.add(cpFile.toFile());
            }
            stdManager.setLocation(StandardLocation.CLASS_PATH, cpFiles);
            fileManager = new InMemoryFileManager(stdManager, jakartaMode);
            Iterable<? extends JavaFileObject> units = stdManager.getJavaFileObjectsFromFiles(Arrays.asList(tempSource.toFile()));
            List<String> options = new ArrayList<>();
            boolean hasCtSym = new java.io.File(System.getProperty("java.home", ""), "lib/ct.sym").isFile();
            int hostFeature = detectHostFeatureVersion();
            if (hasCtSym && release >= 8 && release <= hostFeature) {
                options.add("--release");
                options.add(String.valueOf(release));
            } else {
                String effectiveFlag = release < 8 ? "1.8" : levelFlag;
                options.add("-source");
                options.add(effectiveFlag);
                options.add("-target");
                options.add(effectiveFlag);
            }
            options.add("-proc:none");
            options.add("-encoding");
            options.add("UTF-8");
            options.add("-g:lines,source");
            options.add("-nowarn");

            JavaCompiler.CompilationTask task = compiler.getTask(
                    new StringWriter(),
                    fileManager,
                    diagnostics,
                    options,
                    null,
                    units);
            compiledOk = Boolean.TRUE.equals(task.call());
        } catch (Throwable t) {
            resp.ok = false;
            resp.errorCode = "compile_failed";
            resp.errorMessage = t.getMessage() != null ? t.getMessage() : t.getClass().getSimpleName();
            resp.durationMs = elapsedMillis(started);
            return resp;
        } finally {
            if (fileManager != null) {
                try {
                    fileManager.close();
                } catch (IOException ignored) {
                }
            }
            for (Path cpFile : tempClasspathJars) {
                try {
                    Files.deleteIfExists(cpFile);
                } catch (IOException ignored) {
                }
            }
            if (tempSource != null) {
                try {
                    Files.deleteIfExists(tempSource);
                } catch (IOException ignored) {
                }
            }
            if (tempDir != null) {
                try {
                    Files.deleteIfExists(tempDir);
                } catch (IOException ignored) {
                }
            }
        }

        for (Diagnostic<? extends JavaFileObject> d : diagnostics.getDiagnostics()) {
            DiagnosticEntry entry = new DiagnosticEntry();
            entry.kind = d.getKind() == null ? "OTHER" : d.getKind().name();
            entry.line = d.getLineNumber() >= 0 ? d.getLineNumber() : 0;
            entry.column = d.getColumnNumber() >= 0 ? d.getColumnNumber() : 0;
            entry.code = d.getCode() == null ? "" : d.getCode();
            entry.message = d.getMessage(Locale.ENGLISH);
            resp.diagnostics.add(entry);
        }

        if (!compiledOk) {
            resp.ok = false;
            resp.errorCode = "compile_error";
            resp.errorMessage = firstErrorMessage(resp.diagnostics, "compilation failed");
            resp.unresolvedTypes = extractUnresolvedTypes(resp.diagnostics, source);
            resp.durationMs = elapsedMillis(started);
            return resp;
        }

        Map<String, byte[]> outputs = fileManager.getCompiledClasses();
        if (outputs.isEmpty()) {
            resp.ok = false;
            resp.errorCode = "no_classes_emitted";
            resp.errorMessage = "compiler succeeded without emitting any .class files";
            resp.durationMs = elapsedMillis(started);
            return resp;
        }
        if (outputs.size() > MAX_CLASSES) {
            resp.ok = false;
            resp.errorCode = "too_many_classes";
            resp.errorMessage = "compiled output produced " + outputs.size() + " classes (max " + MAX_CLASSES + ")";
            resp.durationMs = elapsedMillis(started);
            return resp;
        }

        int totalBytes = 0;
        for (Map.Entry<String, byte[]> entry : outputs.entrySet()) {
            byte[] bytes = entry.getValue();
            if (release < 8) {
                String compatErr = checkPreJava8Compatibility(bytes, release);
                if (compatErr != null) {
                    resp.ok = false;
                    resp.errorCode = "compile_error";
                    resp.errorMessage = compatErr;
                    resp.classes.clear();
                    resp.durationMs = elapsedMillis(started);
                    return resp;
                }
                bytes = retargetClassVersion(bytes, 44 + release, release == 5);
            }
            totalBytes += bytes.length;
            if (totalBytes > MAX_ARTIFACT_BYTES) {
                resp.ok = false;
                resp.errorCode = "artifact_too_large";
                resp.errorMessage = "compiled classes total size exceeds limit of " + MAX_ARTIFACT_BYTES + " bytes";
                resp.classes.clear();
                resp.durationMs = elapsedMillis(started);
                return resp;
            }
            resp.classes.add(inspectClass(entry.getKey(), bytes));
        }

        resp.ok = true;
        resp.totalBytes = totalBytes;
        resp.classCount = resp.classes.size();
        resp.durationMs = elapsedMillis(started);
        return resp;
    }

    private static String checkPreJava8Compatibility(byte[] bytes, int release) {
        ClassNode node = new ClassNode(Opcodes.ASM9);
        new ClassReader(bytes).accept(node, ClassReader.SKIP_DEBUG | ClassReader.SKIP_FRAMES);
        if (node.methods != null) {
            for (MethodNode method : node.methods) {
                if (method.instructions == null) {
                    continue;
                }
                for (AbstractInsnNode insn = method.instructions.getFirst(); insn != null; insn = insn.getNext()) {
                    if (insn instanceof InvokeDynamicInsnNode) {
                        return "invokedynamic/lambda expressions are not supported for target_release " + release;
                    }
                }
            }
        }
        return null;
    }

    private static byte[] retargetClassVersion(byte[] bytes, int targetMajor, boolean stripFrames) {
        ClassNode node = new ClassNode(Opcodes.ASM9);
        new ClassReader(bytes).accept(node, stripFrames ? ClassReader.SKIP_FRAMES : 0);
        node.version = targetMajor;
        ClassWriter writer = new ClassWriter(0);
        node.accept(writer);
        return writer.toByteArray();
    }

    private static JavaCompiler resolveCompiler() {
        JavaCompiler serviceFallback = null;
        try {
            ServiceLoader<JavaCompiler> loader = ServiceLoader.load(JavaCompiler.class, SnippetCompiler.class.getClassLoader());
            for (JavaCompiler candidate : loader) {
                if (ECJ_COMPILER_CLASS.equals(candidate.getClass().getName())) {
                    return candidate;
                }
                if (serviceFallback == null) {
                    serviceFallback = candidate;
                }
            }
        } catch (Throwable ignored) {
        }
        try {
            Class<?> ecj = Class.forName(ECJ_COMPILER_CLASS, true, SnippetCompiler.class.getClassLoader());
            return (JavaCompiler) ecj.getDeclaredConstructor().newInstance();
        } catch (Throwable ignored) {
        }
        if (serviceFallback != null) {
            return serviceFallback;
        }
        return ToolProvider.getSystemJavaCompiler();
    }

    private static int detectHostFeatureVersion() {
        String spec = System.getProperty("java.specification.version", "").trim();
        if (spec.startsWith("1.")) {
            spec = spec.substring(2);
        }
        int end = 0;
        while (end < spec.length() && Character.isDigit(spec.charAt(end))) {
            end++;
        }
        if (end > 0) {
            try {
                return Integer.parseInt(spec.substring(0, end));
            } catch (NumberFormatException ignored) {
            }
        }
        return 8;
    }

    private static String mapTargetReleaseFlag(int release) {
        switch (release) {
            case 5:
                return "1.5";
            case 6:
                return "1.6";
            case 7:
                return "1.7";
            case 8:
                return "1.8";
            case 11:
                return "11";
            case 17:
                return "17";
            case 21:
                return "21";
            case 25:
                return "25";
            default:
                return null;
        }
    }

    private static boolean resolveJakartaMode(CompileRequest req) {
        String source = req == null || req.source == null ? "" : req.source;
        boolean jakarta = source.contains("jakarta.servlet.");
        boolean javax = source.contains("javax.servlet.");
        if (jakarta && !javax) {
            return true;
        }
        if (javax && !jakarta) {
            return false;
        }
        return Boolean.TRUE.equals(req == null ? null : req.jakarta);
    }

    private static String sanitizeSourceFileBase(String sourceName, String className) {
        String candidate = "";
        if (sourceName != null && !sourceName.trim().isEmpty()) {
            candidate = sourceName.trim();
            if (candidate.endsWith(".java")) {
                candidate = candidate.substring(0, candidate.length() - 5);
            }
        } else if (className != null && !className.trim().isEmpty()) {
            candidate = className.trim();
        } else {
            return "Snippet";
        }
        int lastDot = candidate.lastIndexOf('.');
        if (lastDot >= 0) {
            candidate = candidate.substring(lastDot + 1);
        }
        int lastSlash = Math.max(candidate.lastIndexOf('/'), candidate.lastIndexOf('\\'));
        if (lastSlash >= 0) {
            candidate = candidate.substring(lastSlash + 1);
        }
        if (candidate.isEmpty() || !candidate.matches("^[A-Za-z_$][A-Za-z0-9_$]*$")) {
            return null;
        }
        return candidate;
    }

    private static CompiledClassEntry inspectClass(String fqcn, byte[] bytes) {
        CompiledClassEntry entry = new CompiledClassEntry();
        entry.className = fqcn;
        int dot = fqcn.lastIndexOf('.');
        entry.simpleName = dot >= 0 ? fqcn.substring(dot + 1) : fqcn;
        entry.sizeBytes = bytes.length;
        entry.classBytesB64 = Base64.getEncoder().encodeToString(bytes);
        entry.sha256 = sha256Hex(bytes);

        ClassReader reader = new ClassReader(bytes);
        if (bytes.length >= 8) {
            entry.majorVersion = ((bytes[6] & 0xFF) << 8) | (bytes[7] & 0xFF);
        }
        final boolean[] flags = new boolean[4]; // [isPublic, isInterfaceOrAbstract, hasNoArgCtor, overridesToString]
        reader.accept(new ClassVisitor(Opcodes.ASM9) {
            @Override
            public void visit(int version, int access, String name, String signature, String superName, String[] interfaces) {
                flags[0] = (access & Opcodes.ACC_PUBLIC) != 0;
                flags[1] = (access & (Opcodes.ACC_INTERFACE | Opcodes.ACC_ABSTRACT)) != 0;
            }

            @Override
            public MethodVisitor visitMethod(int access, String name, String descriptor, String signature, String[] exceptions) {
                if ("<init>".equals(name) && "()V".equals(descriptor)) {
                    flags[2] = true;
                }
                if ("toString".equals(name) && "()Ljava/lang/String;".equals(descriptor)
                        && (access & Opcodes.ACC_STATIC) == 0 && (access & Opcodes.ACC_ABSTRACT) == 0) {
                    flags[3] = true;
                }
                return null;
            }
        }, ClassReader.SKIP_CODE | ClassReader.SKIP_DEBUG | ClassReader.SKIP_FRAMES);

        entry.isPublic = flags[0];
        entry.isInterfaceOrAbstract = flags[1];
        entry.hasNoArgConstructor = flags[2];
        entry.overridesToString = flags[3];
        return entry;
    }

    private static String firstErrorMessage(List<DiagnosticEntry> diagnostics, String fallback) {
        for (DiagnosticEntry d : diagnostics) {
            if ("ERROR".equals(d.kind)) {
                if (d.line > 0) {
                    return "line " + d.line + ":" + d.column + ": " + d.message;
                }
                return d.message;
            }
        }
        return fallback;
    }

    static List<String> extractUnresolvedTypes(List<DiagnosticEntry> diagnostics, String source) {
        Set<String> found = new LinkedHashSet<>();
        if (diagnostics == null) {
            return new ArrayList<>();
        }
        String[] sourceLines = source == null ? new String[0] : source.split("\\r?\\n", -1);
        for (DiagnosticEntry d : diagnostics) {
            if (d == null || !"ERROR".equals(d.kind) || d.message == null) {
                continue;
            }
            String msg = d.message;
            boolean importDiag = ECJ_IMPORT_UNRESOLVED.matcher(msg).find()
                    || ECJ_PKG_IMPORT_UNRESOLVED.matcher(msg).find()
                    || JAVAC_PKG_MISSING.matcher(msg).find();
            if (importDiag && d.line > 0 && d.line <= sourceLines.length) {
                String lineText = sourceLines[(int) d.line - 1].trim();
                String imported = extractImportSpecFromLine(lineText);
                if (imported != null && !imported.isEmpty()) {
                    found.add(imported);
                }
            }
            addRegexMatches(ECJ_IMPORT_UNRESOLVED, msg, found, false);
            addRegexMatches(ECJ_PKG_IMPORT_UNRESOLVED, msg, found, false);
            addRegexMatches(ECJ_INDIRECT_UNRESOLVED, msg, found, false);
            addRegexMatches(ECJ_TYPE_UNRESOLVED, msg, found, false);
            addRegexMatches(JAVAC_ACCESS_UNRESOLVED, msg, found, false);
            addRegexMatches(JAVAC_CLASSFILE_UNRESOLVED, msg, found, false);
            addRegexMatches(JAVAC_SYMBOL_CLASS, msg, found, false);
            addRegexMatches(JAVAC_PKG_MISSING, msg, found, false);
        }
        return new ArrayList<>(found);
    }

    private static String extractImportSpecFromLine(String lineText) {
        if (lineText == null || !lineText.startsWith("import")) {
            return null;
        }
        String rest = lineText.substring("import".length()).trim();
        if (rest.startsWith("static")) {
            String afterStatic = rest.substring("static".length()).trim();
            if (!afterStatic.isEmpty()) {
                rest = afterStatic;
            }
        }
        int semi = rest.indexOf(';');
        if (semi >= 0) {
            rest = rest.substring(0, semi).trim();
        }
        if (rest.matches("^[A-Za-z0-9_$.]+(\\.\\*)?$")) {
            return rest;
        }
        return null;
    }

    private static void addRegexMatches(Pattern pattern, String msg, Set<String> out, boolean stripWildcard) {
        Matcher m = pattern.matcher(msg);
        while (m.find()) {
            String candidate = m.group(1);
            if (candidate == null) {
                continue;
            }
            candidate = candidate.trim();
            if (stripWildcard && candidate.endsWith(".*")) {
                candidate = candidate.substring(0, candidate.length() - 2);
            }
            if (!candidate.isEmpty()) {
                out.add(candidate);
            }
        }
    }

    private static long elapsedMillis(long startedNano) {
        long ms = (System.nanoTime() - startedNano) / 1_000_000L;
        return Math.max(0L, ms);
    }

    private static String sha256Hex(byte[] data) {
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            byte[] digest = md.digest(data);
            StringBuilder sb = new StringBuilder(digest.length * 2);
            for (byte b : digest) {
                sb.append(Character.forDigit((b >> 4) & 0xF, 16));
                sb.append(Character.forDigit(b & 0xF, 16));
            }
            return sb.toString();
        } catch (Exception e) {
            throw new IllegalStateException("SHA-256 unavailable", e);
        }
    }

    private static final class InMemoryClassFile extends SimpleJavaFileObject {
        private final ByteArrayOutputStream out = new ByteArrayOutputStream();

        InMemoryClassFile(String className) {
            super(URI.create("mem:///" + className.replace('.', '/') + Kind.CLASS.extension), Kind.CLASS);
        }

        @Override
        public OutputStream openOutputStream() {
            return out;
        }

        byte[] toByteArray() {
            return out.toByteArray();
        }
    }

    private static final class InMemoryStubClassFile extends SimpleJavaFileObject {
        private final String binaryName;
        private final byte[] bytes;

        InMemoryStubClassFile(String binaryName, byte[] bytes) {
            super(URI.create("stub:///" + binaryName.replace('.', '/') + Kind.CLASS.extension), Kind.CLASS);
            this.binaryName = binaryName;
            this.bytes = bytes;
        }

        String binaryName() {
            return binaryName;
        }

        @Override
        public InputStream openInputStream() {
            return new ByteArrayInputStream(bytes);
        }
    }

    private static final class InMemoryFileManager extends ForwardingJavaFileManager<StandardJavaFileManager> {
        private final Map<String, InMemoryClassFile> outputs = new LinkedHashMap<>();
        private final boolean jakarta;

        InMemoryFileManager(StandardJavaFileManager delegate, boolean jakarta) {
            super(delegate);
            this.jakarta = jakarta;
        }

        @Override
        public boolean hasLocation(Location location) {
            if (StandardLocation.CLASS_PATH.equals(location)) {
                return true;
            }
            return super.hasLocation(location);
        }

        @Override
        public JavaFileObject getJavaFileForInput(Location location, String className, JavaFileObject.Kind kind) throws IOException {
            JavaFileObject fromDelegate = null;
            try {
                fromDelegate = super.getJavaFileForInput(location, className, kind);
            } catch (IOException | IllegalArgumentException ignored) {
            }
            if (fromDelegate != null) {
                return fromDelegate;
            }
            if (StandardLocation.CLASS_PATH.equals(location) && kind == JavaFileObject.Kind.CLASS) {
                byte[] stub = CompileApiStubs.findStub(className, jakarta);
                if (stub != null) {
                    return new InMemoryStubClassFile(className.replace('/', '.'), stub);
                }
            }
            return null;
        }

        @Override
        public Iterable<JavaFileObject> list(Location location, String packageName, Set<JavaFileObject.Kind> kinds, boolean recurse) throws IOException {
            List<JavaFileObject> combined = new ArrayList<>();
            Set<String> seenBinaryNames = new HashSet<>();
            try {
                Iterable<JavaFileObject> delegateItems = super.list(location, packageName, kinds, recurse);
                if (delegateItems != null) {
                    for (JavaFileObject item : delegateItems) {
                        combined.add(item);
                        if (item.getKind() == JavaFileObject.Kind.CLASS) {
                            String binName = super.inferBinaryName(location, item);
                            if (binName != null) {
                                seenBinaryNames.add(binName);
                            }
                        }
                    }
                }
            } catch (IOException | IllegalArgumentException ignored) {
            }
            if (StandardLocation.CLASS_PATH.equals(location) && kinds != null && kinds.contains(JavaFileObject.Kind.CLASS)) {
                for (String stubName : CompileApiStubs.listStubNames(packageName, recurse, jakarta)) {
                    if (!seenBinaryNames.contains(stubName)) {
                        byte[] bytes = CompileApiStubs.findStub(stubName, jakarta);
                        if (bytes != null) {
                            combined.add(new InMemoryStubClassFile(stubName, bytes));
                        }
                    }
                }
            }
            return combined;
        }

        @Override
        public String inferBinaryName(Location location, JavaFileObject file) {
            if (file instanceof InMemoryStubClassFile) {
                return ((InMemoryStubClassFile) file).binaryName();
            }
            return super.inferBinaryName(location, file);
        }

        @Override
        public JavaFileObject getJavaFileForOutput(Location location, String className, JavaFileObject.Kind kind, FileObject sibling) {
            if (kind == JavaFileObject.Kind.CLASS) {
                String normalized = className.replace('/', '.');
                InMemoryClassFile file = new InMemoryClassFile(normalized);
                outputs.put(normalized, file);
                return file;
            }
            throw new UnsupportedOperationException("unsupported output kind: " + kind);
        }

        Map<String, byte[]> getCompiledClasses() {
            Map<String, byte[]> result = new LinkedHashMap<>();
            for (Map.Entry<String, InMemoryClassFile> entry : outputs.entrySet()) {
                result.put(entry.getKey(), entry.getValue().toByteArray());
            }
            return result;
        }
    }

    public static final class CompileRequest {
        @SerializedName("source")
        public String source;

        @SerializedName("source_name")
        public String sourceName;

        @SerializedName("class_name")
        public String className;

        @SerializedName("target_release")
        public int targetRelease;

        @SerializedName("classpath_jars_b64")
        public List<String> classpathJarsB64;

        @SerializedName("jakarta")
        public Boolean jakarta;

        @SerializedName("stub_classes")
        public List<DynamicStubGenerator.StubClassSpec> stubClasses;

        @SerializedName("auto_stub")
        public Boolean autoStub;
    }

    public static final class CompilerInfoResponse {
        @SerializedName("schema_version")
        public String schemaVersion = SCHEMA_VERSION;

        public boolean available;

        public String engine;

        @SerializedName("compiler_class")
        public String compilerClass;

        @SerializedName("supported_releases")
        public List<Integer> supportedReleases = new ArrayList<>();

        @SerializedName("max_source_bytes")
        public int maxSourceBytes;

        @SerializedName("max_classes")
        public int maxClasses;

        @SerializedName("max_artifact_bytes")
        public int maxArtifactBytes;
    }

    public static final class DiagnosticEntry {
        public String kind;
        public long line;
        public long column;
        public String code;
        public String message;
    }

    public static final class CompiledClassEntry {
        @SerializedName("class_name")
        public String className;

        @SerializedName("simple_name")
        public String simpleName;

        @SerializedName("major_version")
        public int majorVersion;

        @SerializedName("size_bytes")
        public int sizeBytes;

        public String sha256;

        @SerializedName("class_bytes_b64")
        public String classBytesB64;

        @SerializedName("is_public")
        public boolean isPublic;

        @SerializedName("is_interface_or_abstract")
        public boolean isInterfaceOrAbstract;

        @SerializedName("has_no_arg_constructor")
        public boolean hasNoArgConstructor;

        @SerializedName("overrides_to_string")
        public boolean overridesToString;
    }

    public static final class CompileResponse {
        @SerializedName("schema_version")
        public String schemaVersion = SCHEMA_VERSION;

        public boolean ok;

        @SerializedName("compiler_engine")
        public String compilerEngine;

        @SerializedName("target_release")
        public int targetRelease;

        @SerializedName("class_count")
        public int classCount;

        @SerializedName("total_bytes")
        public int totalBytes;

        @SerializedName("duration_ms")
        public long durationMs;

        @SerializedName("error_code")
        public String errorCode;

        @SerializedName("error_message")
        public String errorMessage;

        public List<DiagnosticEntry> diagnostics = new ArrayList<>();

        public List<CompiledClassEntry> classes = new ArrayList<>();

        @SerializedName("unresolved_types")
        public List<String> unresolvedTypes = new ArrayList<>();

        @SerializedName("generated_stub_classes")
        public List<String> generatedStubClasses = new ArrayList<>();

        static CompileResponse error(String code, String message) {
            CompileResponse r = new CompileResponse();
            r.ok = false;
            r.errorCode = code;
            r.errorMessage = message;
            return r;
        }
    }
}
