package com.noone.javagen;

import com.reajason.javaweb.ClassBytesShrink;
import com.reajason.javaweb.buddy.TargetJreVersionVisitorWrapper;
import com.reajason.javaweb.memshell.config.ShellConfig;
import net.bytebuddy.ByteBuddy;
import net.bytebuddy.dynamic.DynamicType;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.commons.ClassRemapper;
import org.objectweb.asm.commons.Remapper;

import java.util.HashMap;
import java.util.Map;

final class LibertyRawWsHelperGenerator {
    private LibertyRawWsHelperGenerator() {
    }

    static byte[] getBytes(String helperClassName, ShellConfig shellConfig) throws Exception {
        return getBytes(LibertyRawWsHelper.class, helperClassName, shellConfig);
    }

    static byte[] getBytes(Class<?> helperTemplateClass, String helperClassName, ShellConfig shellConfig) throws Exception {
        byte[] template;
        try (DynamicType.Unloaded<?> unloaded = new ByteBuddy()
                .redefine(helperTemplateClass)
                .name(helperClassName)
                .visit(new TargetJreVersionVisitorWrapper(shellConfig.getTargetJreVersion()))
                .make()) {
            template = unloaded.getBytes();
        }
        Map<String, String> strings = new HashMap<>();
        String sourceName = helperTemplateClass.getName();
        strings.put(sourceName, helperClassName);
        strings.put(sourceName.replace('.', '/'), helperClassName.replace('.', '/'));
        ClassReader reader = new ClassReader(template);
        ClassWriter writer = new ClassWriter(reader, 0);
        Remapper remapper = new Remapper() {
            @Override
            public String map(String internalName) {
                return strings.getOrDefault(internalName, internalName);
            }

            @Override
            public Object mapValue(Object value) {
                if (value instanceof String) {
                    return strings.getOrDefault(value, (String) value);
                }
                return super.mapValue(value);
            }
        };
        reader.accept(new ClassRemapper(writer, remapper), 0);
        return ClassBytesShrink.shrink(writer.toByteArray(), shellConfig.isShrink());
    }
}
