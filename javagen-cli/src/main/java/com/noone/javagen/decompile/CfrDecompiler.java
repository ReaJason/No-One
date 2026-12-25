package com.noone.javagen.decompile;

import com.google.gson.annotations.SerializedName;
import org.benf.cfr.reader.api.CfrDriver;
import org.benf.cfr.reader.api.ClassFileSource;
import org.benf.cfr.reader.api.OutputSinkFactory;
import org.benf.cfr.reader.api.SinkReturns;
import org.benf.cfr.reader.bytecode.analysis.parse.utils.Pair;
import org.objectweb.asm.ClassReader;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.Base64;
import java.util.Collection;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

public final class CfrDecompiler {

    public static final String SCHEMA_VERSION = "noone.decompile.v1";
    public static final String DECOMPILER_NAME = "cfr-0.152";
    public static final int MAX_CLASSES = 64;
    public static final int MAX_TOTAL_BYTES = 8 * 1024 * 1024;

    private CfrDecompiler() {
    }

    public static DecompileResponse decompile(DecompileRequest req) {
        long started = System.nanoTime();
        if (req == null) {
            return DecompileResponse.error("invalid_input", "", "decompile request is required", started);
        }
        String primaryName = normalizeClassName(req.primaryClassName);
        if (primaryName.isEmpty()) {
            return DecompileResponse.error("invalid_input", "", "primary_class_name is required", started);
        }
        if (req.classes == null || req.classes.isEmpty()) {
            return DecompileResponse.error("invalid_input", primaryName, "classes must not be empty", started);
        }
        if (req.classes.size() > MAX_CLASSES) {
            return DecompileResponse.error(
                    "invalid_input",
                    primaryName,
                    "classes count " + req.classes.size() + " exceeds limit of " + MAX_CLASSES,
                    started);
        }

        Map<String, byte[]> classMap = new LinkedHashMap<>();
        int totalBytes = 0;
        for (int i = 0; i < req.classes.size(); i++) {
            ClassInput item = req.classes.get(i);
            if (item == null) {
                return DecompileResponse.error("invalid_input", primaryName, "classes[" + i + "] must not be null", started);
            }
            String clsName = normalizeClassName(item.className);
            if (clsName.isEmpty()) {
                return DecompileResponse.error("invalid_input", primaryName, "classes[" + i + "].class_name is required", started);
            }
            String rawB64 = item.classBytesB64 == null ? "" : item.classBytesB64.replaceAll("\\s+", "");
            if (rawB64.isEmpty()) {
                return DecompileResponse.error("invalid_input", primaryName, "classes[" + i + "].class_bytes_b64 is required", started);
            }
            byte[] decoded;
            try {
                decoded = Base64.getDecoder().decode(rawB64);
            } catch (IllegalArgumentException e) {
                return DecompileResponse.error("invalid_input", primaryName, "invalid base64 for " + clsName + ": " + e.getMessage(), started);
            }
            if (!hasClassfileMagic(decoded)) {
                return DecompileResponse.error("invalid_bytecode", primaryName, "invalid classfile header for " + clsName, started);
            }
            totalBytes += decoded.length;
            if (totalBytes > MAX_TOTAL_BYTES) {
                return DecompileResponse.error(
                        "payload_too_large",
                        primaryName,
                        "total bytecode size exceeds limit of " + MAX_TOTAL_BYTES + " bytes",
                        started);
            }
            String reqPath = toClassPath(clsName);
            classMap.put(reqPath, decoded);
            try {
                String internalName = new ClassReader(decoded).getClassName();
                if (internalName != null && !internalName.isEmpty()) {
                    classMap.put(internalName + ".class", decoded);
                }
            } catch (Throwable ignored) {
            }
        }

        String primaryPath = toClassPath(primaryName);
        if (!classMap.containsKey(primaryPath)) {
            return DecompileResponse.error(
                    "invalid_input",
                    primaryName,
                    "primary class " + primaryName + " not found in classes payload",
                    started);
        }

        final List<String> warnings = new ArrayList<>();
        final List<String> javaOutputs = new ArrayList<>();
        final String[] primaryOutput = new String[1];

        ClassFileSource source = new InMemoryClassFileSource(classMap);
        OutputSinkFactory sinkFactory = new OutputSinkFactory() {
            @Override
            public List<SinkClass> getSupportedSinks(SinkType sinkType, Collection<SinkClass> available) {
                if (sinkType == SinkType.JAVA) {
                    if (available.contains(SinkClass.DECOMPILED)) {
                        return Collections.singletonList(SinkClass.DECOMPILED);
                    }
                    return Collections.singletonList(SinkClass.STRING);
                }
                if (sinkType == SinkType.EXCEPTION) {
                    if (available.contains(SinkClass.EXCEPTION_MESSAGE)) {
                        return Collections.singletonList(SinkClass.EXCEPTION_MESSAGE);
                    }
                    return Collections.singletonList(SinkClass.STRING);
                }
                return Collections.singletonList(SinkClass.STRING);
            }

            @Override
            @SuppressWarnings("unchecked")
            public <T> Sink<T> getSink(SinkType sinkType, SinkClass sinkClass) {
                if (sinkType == SinkType.JAVA) {
                    if (sinkClass == SinkClass.DECOMPILED) {
                        return new Sink<T>() {
                            @Override
                            public void write(T sinkable) {
                                SinkReturns.Decompiled dec = (SinkReturns.Decompiled) sinkable;
                                if (dec == null || dec.getJava() == null) {
                                    return;
                                }
                                String java = dec.getJava();
                                javaOutputs.add(java);
                                String pkg = dec.getPackageName() == null ? "" : dec.getPackageName().trim();
                                String cls = dec.getClassName() == null ? "" : dec.getClassName().trim();
                                String fqcn = pkg.isEmpty() ? cls : pkg + "." + cls;
                                if (primaryName.equals(fqcn) || primaryOutput[0] == null) {
                                    primaryOutput[0] = java;
                                }
                            }
                        };
                    }
                    return new Sink<T>() {
                        @Override
                        public void write(T sinkable) {
                            if (sinkable != null) {
                                String text = String.valueOf(sinkable);
                                javaOutputs.add(text);
                                if (primaryOutput[0] == null) {
                                    primaryOutput[0] = text;
                                }
                            }
                        }
                    };
                }
                if (sinkType == SinkType.EXCEPTION) {
                    if (sinkClass == SinkClass.EXCEPTION_MESSAGE) {
                        return new Sink<T>() {
                            @Override
                            public void write(T sinkable) {
                                SinkReturns.ExceptionMessage msg = (SinkReturns.ExceptionMessage) sinkable;
                                if (msg != null) {
                                    String line = formatExceptionWarning(msg);
                                    if (!line.isEmpty() && !warnings.contains(line)) {
                                        warnings.add(line);
                                    }
                                }
                            }
                        };
                    }
                    return new Sink<T>() {
                        @Override
                        public void write(T sinkable) {
                            if (sinkable != null) {
                                String line = String.valueOf(sinkable).trim();
                                if (!line.isEmpty() && !warnings.contains(line)) {
                                    warnings.add(line);
                                }
                            }
                        }
                    };
                }
                return new Sink<T>() {
                    @Override
                    public void write(T sinkable) {
                    }
                };
            }
        };

        Map<String, String> options = new LinkedHashMap<>();
        options.put("silent", "true");
        options.put("hideutf", "false");
        options.put("innerclasses", "true");
        options.put("decodelambdas", "true");
        options.put("showversion", "false");
        options.put("comments", "true");

        try {
            CfrDriver driver = new CfrDriver.Builder()
                    .withClassFileSource(source)
                    .withOutputSink(sinkFactory)
                    .withOptions(options)
                    .build();
            driver.analyse(Collections.singletonList(primaryPath));
        } catch (Throwable t) {
            String msg = t.getMessage() != null ? t.getMessage() : t.getClass().getSimpleName();
            DecompileResponse errResp = DecompileResponse.error("decompile_failed", primaryName, msg, started);
            errResp.warnings.addAll(warnings);
            return errResp;
        }

        String sourceCode = primaryOutput[0];
        if ((sourceCode == null || sourceCode.trim().isEmpty()) && !javaOutputs.isEmpty()) {
            sourceCode = javaOutputs.get(0);
        }
        if (sourceCode == null || sourceCode.trim().isEmpty()) {
            String msg = warnings.isEmpty() ? "CFR produced empty output" : warnings.get(0);
            DecompileResponse errResp = DecompileResponse.error("decompile_failed", primaryName, msg, started);
            errResp.warnings.addAll(warnings);
            return errResp;
        }

        DecompileResponse resp = new DecompileResponse();
        resp.ok = true;
        resp.className = primaryName;
        resp.decompiler = DECOMPILER_NAME;
        resp.sourceCode = sourceCode;
        resp.warnings = warnings;
        resp.durationMs = elapsedMillis(started);
        return resp;
    }

    private static String formatExceptionWarning(SinkReturns.ExceptionMessage msg) {
        StringBuilder sb = new StringBuilder();
        if (msg.getPath() != null && !msg.getPath().trim().isEmpty()) {
            sb.append(msg.getPath().trim()).append(": ");
        }
        if (msg.getMessage() != null && !msg.getMessage().trim().isEmpty()) {
            sb.append(msg.getMessage().trim());
        } else if (msg.getThrownException() != null) {
            sb.append(msg.getThrownException().getClass().getSimpleName());
            if (msg.getThrownException().getMessage() != null) {
                sb.append(": ").append(msg.getThrownException().getMessage());
            }
        }
        return sb.toString().trim();
    }

    private static boolean hasClassfileMagic(byte[] bytes) {
        return bytes != null
                && bytes.length >= 8
                && (bytes[0] & 0xFF) == 0xCA
                && (bytes[1] & 0xFF) == 0xFE
                && (bytes[2] & 0xFF) == 0xBA
                && (bytes[3] & 0xFF) == 0xBE;
    }

    private static String normalizeClassName(String raw) {
        if (raw == null) {
            return "";
        }
        String trimmed = raw.trim();
        if (trimmed.endsWith(".class")) {
            trimmed = trimmed.substring(0, trimmed.length() - 6);
        }
        return trimmed.replace('/', '.');
    }

    private static String toClassPath(String className) {
        return className.replace('.', '/') + ".class";
    }

    private static long elapsedMillis(long startedNano) {
        return Math.max(0L, (System.nanoTime() - startedNano) / 1_000_000L);
    }

    private static final class InMemoryClassFileSource implements ClassFileSource {
        private final Map<String, byte[]> classes;

        InMemoryClassFileSource(Map<String, byte[]> classes) {
            this.classes = classes;
        }

        @Override
        public void informAnalysisRelativePathDetail(String usePath, String classFilePath) {
        }

        @Override
        public Collection<String> addJar(String jarPath) {
            return Collections.emptyList();
        }

        @Override
        public String getPossiblyRenamedPath(String path) {
            return path;
        }

        @Override
        public Pair<byte[], String> getClassFileContent(String path) throws IOException {
            String normalized = normalizePath(path);
            byte[] found = classes.get(normalized);
            if (found != null) {
                return Pair.make(found, normalized);
            }
            if (isJdkRuntimePath(normalized)) {
                byte[] jdkBytes = readBootstrapClass(normalized);
                if (jdkBytes != null) {
                    return Pair.make(jdkBytes, normalized);
                }
            }
            throw new IOException("Class not found: " + normalized);
        }

        private static String normalizePath(String path) {
            if (path == null) {
                return "";
            }
            String p = path.replace('\\', '/');
            while (p.startsWith("/")) {
                p = p.substring(1);
            }
            if (!p.endsWith(".class")) {
                p = p.replace('.', '/') + ".class";
            }
            return p;
        }

        private static boolean isJdkRuntimePath(String path) {
            return path.startsWith("java/")
                    || path.startsWith("javax/")
                    || path.startsWith("sun/")
                    || path.startsWith("jdk/")
                    || path.startsWith("org/w3c/")
                    || path.startsWith("org/xml/")
                    || path.startsWith("org/ietf/");
        }

        private static byte[] readBootstrapClass(String resourcePath) {
            try (InputStream is = Object.class.getResourceAsStream("/" + resourcePath)) {
                if (is == null) {
                    return null;
                }
                ByteArrayOutputStream out = new ByteArrayOutputStream();
                byte[] buf = new byte[4096];
                int n;
                while ((n = is.read(buf)) != -1) {
                    out.write(buf, 0, n);
                }
                return out.toByteArray();
            } catch (IOException ignored) {
                return null;
            }
        }
    }

    public static final class ClassInput {
        @SerializedName("class_name")
        public String className;

        @SerializedName("class_bytes_b64")
        public String classBytesB64;
    }

    public static final class DecompileRequest {
        @SerializedName("primary_class_name")
        public String primaryClassName;

        @SerializedName("classes")
        public List<ClassInput> classes;
    }

    public static final class DecompileResponse {
        @SerializedName("schema_version")
        public String schemaVersion = SCHEMA_VERSION;

        public boolean ok;

        @SerializedName("class_name")
        public String className;

        public String decompiler = DECOMPILER_NAME;

        @SerializedName("source_code")
        public String sourceCode;

        public List<String> warnings = new ArrayList<>();

        @SerializedName("duration_ms")
        public long durationMs;

        @SerializedName("error_code")
        public String errorCode;

        @SerializedName("error_message")
        public String errorMessage;

        public static DecompileResponse error(String code, String className, String message, long startedNano) {
            DecompileResponse r = new DecompileResponse();
            r.ok = false;
            r.className = className == null ? "" : className;
            r.errorCode = code;
            r.errorMessage = message;
            r.durationMs = elapsedMillis(startedNano);
            return r;
        }
    }
}
