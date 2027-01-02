package com.noone.javagen;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.FieldVisitor;
import org.objectweb.asm.Label;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.commons.ClassRemapper;
import org.objectweb.asm.commons.SimpleRemapper;

final class ClassSignatureStripper {

    private static final String FIRST_CHARS = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ";
    private static final String NEXT_CHARS = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789";

    private ClassSignatureStripper() {
    }

    static byte[] strip(byte[] bytes) {
        ClassReader reader = new ClassReader(bytes);
        String thisClass = reader.getClassName();
        Set<String> referencedFields = new HashSet<String>();
        Set<String> reservedMethodNames = new HashSet<String>();
        List<String[]> privateMethods = new ArrayList<String[]>();
        reader.accept(new ClassVisitor(Opcodes.ASM9) {
            @Override
            public MethodVisitor visitMethod(
                    int access,
                    String name,
                    String descriptor,
                    String signature,
                    String[] exceptions
            ) {
                if ((access & Opcodes.ACC_PRIVATE) != 0
                        && (access & Opcodes.ACC_SYNTHETIC) == 0
                        && (access & Opcodes.ACC_NATIVE) == 0
                        && !"<init>".equals(name)
                        && !"<clinit>".equals(name)) {
                    if (name.length() <= 2) {
                        reservedMethodNames.add(name);
                    } else {
                        privateMethods.add(new String[]{name, descriptor});
                    }
                } else {
                    reservedMethodNames.add(name);
                }
                return new MethodVisitor(Opcodes.ASM9) {
                    @Override
                    public void visitFieldInsn(int opcode, String owner, String fieldName, String descriptor) {
                        if ((opcode == Opcodes.GETSTATIC || opcode == Opcodes.PUTSTATIC)
                                && thisClass.equals(owner)) {
                            referencedFields.add(fieldName);
                        }
                    }
                };
            }
        }, ClassReader.SKIP_DEBUG);

        Map<String, String> methodMap = new HashMap<String, String>();
        int seq = 0;
        for (int i = 0; i < privateMethods.size(); i++) {
            String[] method = privateMethods.get(i);
            String candidate;
            do {
                candidate = shortId(seq++);
            } while (reservedMethodNames.contains(candidate));
            reservedMethodNames.add(candidate);
            methodMap.put(thisClass + '.' + method[0] + method[1], candidate);
        }

        ClassWriter writer = new ClassWriter(0);
        ClassVisitor visitor = new ClassVisitor(Opcodes.ASM9, writer) {
            @Override
            public void visit(
                    int version,
                    int access,
                    String name,
                    String signature,
                    String superName,
                    String[] interfaces
            ) {
                super.visit(version, access, name, null, superName, interfaces);
            }

            @Override
            public FieldVisitor visitField(
                    int access,
                    String name,
                    String descriptor,
                    String signature,
                    Object value
            ) {
                int privateStaticFinal = Opcodes.ACC_PRIVATE | Opcodes.ACC_STATIC | Opcodes.ACC_FINAL;
                if (value != null
                        && (access & privateStaticFinal) == privateStaticFinal
                        && !referencedFields.contains(name)
                        && !isContractField(name, access)) {
                    return null;
                }
                return super.visitField(access, name, descriptor, null, value);
            }

            @Override
            public MethodVisitor visitMethod(
                    int access,
                    String name,
                    String descriptor,
                    String signature,
                    String[] exceptions
            ) {
                String[] keptExceptions = (access & Opcodes.ACC_PRIVATE) != 0 ? null : exceptions;
                MethodVisitor delegate = super.visitMethod(access, name, descriptor, null, keptExceptions);
                return new MethodVisitor(Opcodes.ASM9, delegate) {
                    @Override
                    public void visitLocalVariable(
                            String localName,
                            String localDescriptor,
                            String localSignature,
                            Label start,
                            Label end,
                            int index
                    ) {
                        super.visitLocalVariable(localName, localDescriptor, null, start, end, index);
                    }
                };
            }
        };
        ClassVisitor entry = methodMap.isEmpty()
                ? visitor
                : new ClassRemapper(visitor, new SimpleRemapper(Opcodes.ASM9, methodMap));
        reader.accept(entry, ClassReader.SKIP_DEBUG);
        return writer.toByteArray();
    }

    private static String shortId(int index) {
        if (index < FIRST_CHARS.length()) {
            return String.valueOf(FIRST_CHARS.charAt(index));
        }
        int remaining = index - FIRST_CHARS.length();
        StringBuilder out = new StringBuilder();
        out.append(FIRST_CHARS.charAt(remaining % FIRST_CHARS.length()));
        remaining /= FIRST_CHARS.length();
        do {
            out.append(NEXT_CHARS.charAt(remaining % NEXT_CHARS.length()));
            remaining /= NEXT_CHARS.length();
        } while (remaining > 0);
        return out.toString();
    }

    private static boolean isContractField(String name, int access) {
        return (access & Opcodes.ACC_PRIVATE) == 0
                || "COMPONENT_TYPE".equals(name)
                || "COMPONENT_LABEL".equals(name)
                || "BASE_ID_HEX".equals(name);
    }
}
