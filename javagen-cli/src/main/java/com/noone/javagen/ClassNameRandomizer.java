package com.noone.javagen;

import com.reajason.javaweb.utils.NameSampler;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.commons.ClassRemapper;
import org.objectweb.asm.commons.SimpleRemapper;

import java.security.SecureRandom;
import java.util.Collections;

public final class ClassNameRandomizer {

    private static final SecureRandom RANDOM = new SecureRandom();
    private static final String[] PACKAGE_PREFIXES = {
            "org.springframework.foundation.support",
            "org.apache.platform.runtime",
            "org.apache.commons.foundation.internal",
            "com.fasterxml.jackson.runtime.support",
            "com.google.gson.platform.internal",
            "ch.qos.logback.foundation.runtime",
            "org.slf4j.utils"
    };

    private ClassNameRandomizer() {
    }

    public static String sampleClassName(String suffix) {
        NameSampler.SampledName sampled = NameSampler.sample(suffix);
        String prefix = PACKAGE_PREFIXES[RANDOM.nextInt(PACKAGE_PREFIXES.length)];
        return prefix + "." + sampled.getPackageSegment() + "." + sampled.getSimpleName();
    }

    public static String sampleConnectorClassName() {
        return sampleClassName("Connector");
    }

    public static String samplePluginClassName() {
        return sampleClassName("Plugin");
    }

    public static byte[] renameClass(byte[] originalBytes, String targetFqcn) {
        if (originalBytes == null || originalBytes.length < 8) {
            throw new IllegalArgumentException("invalid class bytecode");
        }
        if (targetFqcn == null || targetFqcn.trim().isEmpty()) {
            throw new IllegalArgumentException("targetFqcn is required");
        }
        ClassReader reader = new ClassReader(originalBytes);
        String oldInternal = reader.getClassName();
        String newInternal = targetFqcn.trim().replace('.', '/');
        if (oldInternal.equals(newInternal)) {
            return originalBytes;
        }
        // Preserve original bytecode version (49.0 / Java 1.5) and frames without recomputing stack maps.
        ClassWriter writer = new ClassWriter(reader, 0);
        ClassRemapper remapper = new ClassRemapper(
                writer,
                new SimpleRemapper(Opcodes.ASM9, Collections.singletonMap(oldInternal, newInternal))
        );
        reader.accept(remapper, 0);
        return writer.toByteArray();
    }
}
