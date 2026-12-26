package com.noone.javagen.snippet;

import com.google.gson.annotations.SerializedName;
import org.objectweb.asm.AnnotationVisitor;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.FieldVisitor;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.Type;
import org.objectweb.asm.signature.SignatureReader;
import org.objectweb.asm.signature.SignatureVisitor;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

public final class DynamicStubGenerator {

    private static final int CLASS_ACCESS_MASK =
            Opcodes.ACC_PUBLIC
                    | Opcodes.ACC_FINAL
                    | Opcodes.ACC_SUPER
                    | Opcodes.ACC_INTERFACE
                    | Opcodes.ACC_ABSTRACT
                    | Opcodes.ACC_ANNOTATION
                    | Opcodes.ACC_ENUM;

    private static final int INNER_ACCESS_MASK =
            Opcodes.ACC_PUBLIC
                    | Opcodes.ACC_PRIVATE
                    | Opcodes.ACC_PROTECTED
                    | Opcodes.ACC_STATIC
                    | Opcodes.ACC_FINAL
                    | Opcodes.ACC_INTERFACE
                    | Opcodes.ACC_ABSTRACT
                    | Opcodes.ACC_ANNOTATION
                    | Opcodes.ACC_ENUM;

    private static final int FIELD_ACCESS_MASK =
            Opcodes.ACC_PUBLIC
                    | Opcodes.ACC_PRIVATE
                    | Opcodes.ACC_PROTECTED
                    | Opcodes.ACC_STATIC
                    | Opcodes.ACC_FINAL
                    | Opcodes.ACC_VOLATILE
                    | Opcodes.ACC_TRANSIENT
                    | Opcodes.ACC_ENUM;

    private static final int METHOD_ACCESS_MASK =
            Opcodes.ACC_PUBLIC
                    | Opcodes.ACC_PRIVATE
                    | Opcodes.ACC_PROTECTED
                    | Opcodes.ACC_STATIC
                    | Opcodes.ACC_FINAL
                    | Opcodes.ACC_VARARGS
                    | Opcodes.ACC_ABSTRACT;

    private DynamicStubGenerator() {
    }

    public static GeneratedStubJar generateJar(List<StubClassSpec> specs) throws IOException {
        return generateJar(specs, 8);
    }

    public static GeneratedStubJar generateJar(List<StubClassSpec> specs, int targetRelease) throws IOException {
        if (specs == null || specs.isEmpty()) {
            return new GeneratedStubJar(new byte[0], Collections.<String>emptyList());
        }

        Map<String, StubClassSpec> byInternalName = new LinkedHashMap<>();
        for (StubClassSpec spec : specs) {
            if (spec == null) {
                continue;
            }
            String internal = resolveInternalName(spec);
            if (internal.isEmpty()) {
                continue;
            }
            byInternalName.put(internal, spec);
        }
        if (byInternalName.isEmpty()) {
            return new GeneratedStubJar(new byte[0], Collections.<String>emptyList());
        }

        List<String> sortedNames = new ArrayList<>(byInternalName.keySet());
        Collections.sort(sortedNames);

        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        List<String> generatedClasses = new ArrayList<>(sortedNames.size());
        try (ZipOutputStream zos = new ZipOutputStream(bos)) {
            ZipEntry mf = new ZipEntry("META-INF/MANIFEST.MF");
            mf.setTime(0L);
            zos.putNextEntry(mf);
            zos.write("Manifest-Version: 1.0\r\nCreated-By: NoOne DynamicStubGenerator\r\n".getBytes(StandardCharsets.UTF_8));
            zos.closeEntry();

            for (String internalName : sortedNames) {
                StubClassSpec spec = byInternalName.get(internalName);
                byte[] classBytes = generateClassBytes(spec, internalName, byInternalName, targetRelease);
                ZipEntry entry = new ZipEntry(internalName + ".class");
                entry.setTime(0L);
                zos.putNextEntry(entry);
                zos.write(classBytes);
                zos.closeEntry();
                generatedClasses.add(internalName.replace('/', '.'));
            }
        }
        return new GeneratedStubJar(bos.toByteArray(), generatedClasses);
    }

    public static byte[] generateClassBytes(
            StubClassSpec spec,
            String internalName,
            Map<String, StubClassSpec> knownSpecs,
            int targetRelease) {
        boolean isInterface = spec.isInterface || (spec.modifiers & Opcodes.ACC_INTERFACE) != 0;
        boolean isAnnotation = spec.isAnnotation || (spec.modifiers & Opcodes.ACC_ANNOTATION) != 0;
        boolean isEnum = spec.isEnum || (spec.modifiers & Opcodes.ACC_ENUM) != 0;
        if (isAnnotation) {
            isInterface = true;
        }

        boolean needsJava8 = targetRelease >= 8 || isInterfaceWithConcreteMethods(spec, isInterface);
        int classVersion = needsJava8 ? Opcodes.V1_8 : Opcodes.V1_5;

        int access = spec.modifiers & CLASS_ACCESS_MASK;
        if ((spec.modifiers & Opcodes.ACC_PROTECTED) != 0) {
            access |= Opcodes.ACC_PUBLIC;
        }
        if (isInterface) {
            access |= Opcodes.ACC_INTERFACE | Opcodes.ACC_ABSTRACT;
            access &= ~Opcodes.ACC_SUPER;
        } else {
            access |= Opcodes.ACC_SUPER;
        }
        if (isAnnotation) {
            access |= Opcodes.ACC_ANNOTATION | Opcodes.ACC_INTERFACE | Opcodes.ACC_ABSTRACT;
        }
        if (isEnum) {
            access |= Opcodes.ACC_ENUM;
            access &= ~Opcodes.ACC_FINAL;
        }

        String superName = normalizeInternalName(spec.superName);
        if (isInterface) {
            superName = "java/lang/Object";
        } else if (isEnum && superName.isEmpty()) {
            superName = "java/lang/Enum";
        } else if (superName.isEmpty() && !"java/lang/Object".equals(internalName)) {
            superName = "java/lang/Object";
        }

        List<String> ifaceList = new ArrayList<>();
        if (spec.interfaces != null) {
            for (String iface : spec.interfaces) {
                String norm = normalizeInternalName(iface);
                if (!norm.isEmpty() && !ifaceList.contains(norm)) {
                    ifaceList.add(norm);
                }
            }
        }
        if (isAnnotation && !ifaceList.contains("java/lang/annotation/Annotation")) {
            ifaceList.add("java/lang/annotation/Annotation");
        }
        String[] interfaces = ifaceList.isEmpty() ? null : ifaceList.toArray(new String[0]);

        String safeClassSig = sanitizeClassOrMethodSignature(spec.signature);
        ClassWriter cw = new ClassWriter(ClassWriter.COMPUTE_MAXS);
        cw.visit(classVersion, access, internalName, safeClassSig, superName, interfaces);

        emitInnerClasses(cw, spec, internalName);

        Set<String> emittedFields = new HashSet<>();
        if (spec.fields != null) {
            for (StubFieldSpec f : spec.fields) {
                if (f == null || f.name == null || f.name.isEmpty() || f.descriptor == null || f.descriptor.isEmpty()) {
                    continue;
                }
                if (!emittedFields.add(f.name)) {
                    continue;
                }
                int fAccess = f.modifiers & FIELD_ACCESS_MASK;
                if (isInterface) {
                    fAccess |= Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC | Opcodes.ACC_FINAL;
                }
                String fSig = sanitizeFieldSignature(f.signature);
                Object constVal = decodeFieldConstant(f);
                FieldVisitor fv = cw.visitField(fAccess, f.name, f.descriptor, fSig, constVal);
                if (fv != null) {
                    fv.visitEnd();
                }
            }
        }
        if (isEnum && spec.enumConstants != null) {
            String enumDesc = "L" + internalName + ";";
            int ecAccess = Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC | Opcodes.ACC_FINAL | Opcodes.ACC_ENUM;
            for (String ecName : spec.enumConstants) {
                if (ecName == null || ecName.isEmpty() || !emittedFields.add(ecName)) {
                    continue;
                }
                FieldVisitor fv = cw.visitField(ecAccess, ecName, enumDesc, null, null);
                if (fv != null) {
                    fv.visitEnd();
                }
            }
        }

        if (!isInterface) {
            emitConstructors(cw, spec, superName, knownSpecs);
        }

        Set<String> emittedMethods = new HashSet<>();
        if (spec.methods != null) {
            for (StubMethodSpec m : spec.methods) {
                if (m == null || m.name == null || m.name.isEmpty() || m.descriptor == null || m.descriptor.isEmpty()) {
                    continue;
                }
                String mKey = m.name + m.descriptor;
                if (!emittedMethods.add(mKey)) {
                    continue;
                }
                emitMethod(cw, m, isInterface, isAnnotation);
            }
        }
        if (isEnum) {
            emitMissingEnumMethods(cw, internalName, emittedMethods);
        }

        cw.visitEnd();
        return cw.toByteArray();
    }

    private static void emitInnerClasses(ClassWriter cw, StubClassSpec spec, String internalName) {
        Set<String> seen = new HashSet<>();
        if (spec.innerClasses != null) {
            for (StubInnerClassSpec ic : spec.innerClasses) {
                if (ic == null) {
                    continue;
                }
                String inner = normalizeInternalName(ic.name);
                if (inner.isEmpty() || !seen.add(inner)) {
                    continue;
                }
                String outer = normalizeInternalName(ic.outerName);
                String simple = ic.innerName;
                if (outer.isEmpty()) {
                    outer = null;
                }
                if (simple == null || simple.isEmpty()) {
                    simple = deriveInnerSimpleName(inner);
                }
                cw.visitInnerClass(inner, outer, simple, ic.modifiers & INNER_ACCESS_MASK);
            }
        }
        String declaring = normalizeInternalName(spec.declaringClass);
        if (!declaring.isEmpty() && seen.add(internalName)) {
            String simple = spec.simpleName;
            if (simple == null || simple.isEmpty()) {
                simple = deriveInnerSimpleName(internalName);
            }
            cw.visitInnerClass(internalName, declaring, simple, spec.modifiers & INNER_ACCESS_MASK);
        }
    }

    private static void emitConstructors(
            ClassWriter cw,
            StubClassSpec spec,
            String superName,
            Map<String, StubClassSpec> knownSpecs) {
        List<StubCtorSpec> ctors = spec.constructors;
        if (ctors == null || ctors.isEmpty()) {
            if (spec.isEnum) {
                return;
            }
            StubCtorSpec syntheticDefault = new StubCtorSpec();
            syntheticDefault.descriptor = "()V";
            syntheticDefault.modifiers = Opcodes.ACC_PUBLIC;
            ctors = Collections.singletonList(syntheticDefault);
        }

        String superCtorDesc = resolveSuperConstructorDesc(superName, knownSpecs);
        for (StubCtorSpec c : ctors) {
            if (c == null || c.descriptor == null || !c.descriptor.endsWith(")V")) {
                continue;
            }
            int cAccess = c.modifiers & METHOD_ACCESS_MASK & ~Opcodes.ACC_ABSTRACT & ~Opcodes.ACC_STATIC;
            String cSig = sanitizeClassOrMethodSignature(c.signature);
            String[] exceptions = normalizeInternalArray(c.exceptions);
            MethodVisitor mv = cw.visitMethod(cAccess, "<init>", c.descriptor, cSig, exceptions);
            if (mv == null) {
                continue;
            }
            mv.visitCode();
            if (superCtorDesc != null) {
                mv.visitVarInsn(Opcodes.ALOAD, 0);
                Type[] argTypes = Type.getArgumentTypes(superCtorDesc);
                for (Type argType : argTypes) {
                    pushDefaultValue(mv, argType);
                }
                mv.visitMethodInsn(Opcodes.INVOKESPECIAL, superName, "<init>", superCtorDesc, false);
                mv.visitInsn(Opcodes.RETURN);
            } else {
                emitThrowStub(mv);
            }
            mv.visitMaxs(0, 0);
            mv.visitEnd();
        }
    }

    private static String resolveSuperConstructorDesc(String superName, Map<String, StubClassSpec> knownSpecs) {
        if (superName == null || superName.isEmpty()) {
            return null;
        }
        if ("java/lang/Object".equals(superName)
                || "java/lang/Throwable".equals(superName)
                || "java/lang/Exception".equals(superName)
                || "java/lang/RuntimeException".equals(superName)
                || "java/lang/Error".equals(superName)) {
            return "()V";
        }
        if ("java/lang/Enum".equals(superName)) {
            return "(Ljava/lang/String;I)V";
        }
        if (knownSpecs != null) {
            StubClassSpec superSpec = knownSpecs.get(superName);
            if (superSpec != null) {
                if (superSpec.constructors == null || superSpec.constructors.isEmpty()) {
                    return "()V";
                }
                String best = null;
                int bestArgs = Integer.MAX_VALUE;
                for (StubCtorSpec c : superSpec.constructors) {
                    if (c == null || c.descriptor == null || !c.descriptor.endsWith(")V")) {
                        continue;
                    }
                    if ("()V".equals(c.descriptor)) {
                        return "()V";
                    }
                    int count = Type.getArgumentTypes(c.descriptor).length;
                    if (count < bestArgs) {
                        bestArgs = count;
                        best = c.descriptor;
                    }
                }
                return best;
            }
        }
        return null;
    }

    private static void emitMethod(ClassWriter cw, StubMethodSpec m, boolean ownerIsInterface, boolean ownerIsAnnotation) {
        int mAccess = m.modifiers & METHOD_ACCESS_MASK;
        if (ownerIsAnnotation) {
            mAccess = Opcodes.ACC_PUBLIC | Opcodes.ACC_ABSTRACT;
        } else if (ownerIsInterface) {
            boolean concrete = m.isDefault || (mAccess & Opcodes.ACC_STATIC) != 0 || (mAccess & Opcodes.ACC_PRIVATE) != 0;
            if (concrete) {
                mAccess &= ~Opcodes.ACC_ABSTRACT;
            } else {
                mAccess |= Opcodes.ACC_ABSTRACT;
            }
        }
        String mSig = sanitizeClassOrMethodSignature(m.signature);
        String[] exceptions = normalizeInternalArray(m.exceptions);
        MethodVisitor mv = cw.visitMethod(mAccess, m.name, m.descriptor, mSig, exceptions);
        if (mv == null) {
            return;
        }
        if (ownerIsAnnotation && m.defaultKind != null && !m.defaultKind.isEmpty()) {
            emitAnnotationDefault(mv, m);
        }
        if ((mAccess & Opcodes.ACC_ABSTRACT) == 0) {
            mv.visitCode();
            emitThrowStub(mv);
            mv.visitMaxs(0, 0);
        }
        mv.visitEnd();
    }

    private static void emitMissingEnumMethods(ClassWriter cw, String internalName, Set<String> emittedMethods) {
        String arrDesc = "()[L" + internalName + ";";
        if (emittedMethods.add("values" + arrDesc)) {
            MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC, "values", arrDesc, null, null);
            if (mv != null) {
                mv.visitCode();
                emitThrowStub(mv);
                mv.visitMaxs(0, 0);
                mv.visitEnd();
            }
        }
        String valueOfDesc = "(Ljava/lang/String;)L" + internalName + ";";
        if (emittedMethods.add("valueOf" + valueOfDesc)) {
            MethodVisitor mv = cw.visitMethod(Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC, "valueOf", valueOfDesc, null, null);
            if (mv != null) {
                mv.visitCode();
                emitThrowStub(mv);
                mv.visitMaxs(0, 0);
                mv.visitEnd();
            }
        }
    }

    private static void emitAnnotationDefault(MethodVisitor mv, StubMethodSpec m) {
        try {
            String kind = m.defaultKind;
            Object val = m.defaultValue;
            if (val == null) {
                return;
            }
            AnnotationVisitor av = mv.visitAnnotationDefault();
            if (av == null) {
                return;
            }
            if ("string".equals(kind)) {
                av.visit(null, String.valueOf(val));
            } else if ("boolean".equals(kind)) {
                boolean b = val instanceof Boolean ? (Boolean) val : Boolean.parseBoolean(String.valueOf(val));
                av.visit(null, b);
            } else if ("char".equals(kind) && val instanceof Number) {
                av.visit(null, (char) ((Number) val).intValue());
            } else if ("number".equals(kind) && val instanceof Number) {
                Number num = (Number) val;
                Type retType = Type.getReturnType(m.descriptor);
                switch (retType.getSort()) {
                    case Type.BYTE:
                        av.visit(null, num.byteValue());
                        break;
                    case Type.SHORT:
                        av.visit(null, num.shortValue());
                        break;
                    case Type.INT:
                        av.visit(null, num.intValue());
                        break;
                    case Type.LONG:
                        av.visit(null, num.longValue());
                        break;
                    case Type.FLOAT:
                        av.visit(null, num.floatValue());
                        break;
                    case Type.DOUBLE:
                        av.visit(null, num.doubleValue());
                        break;
                    default:
                        break;
                }
            } else if ("class".equals(kind)) {
                av.visit(null, Type.getType(String.valueOf(val)));
            } else if ("enum".equals(kind) && m.defaultEnumDesc != null && !m.defaultEnumDesc.isEmpty()) {
                av.visitEnum(null, m.defaultEnumDesc, String.valueOf(val));
            }
            av.visitEnd();
        } catch (Throwable ignored) {
        }
    }

    private static void emitThrowStub(MethodVisitor mv) {
        mv.visitTypeInsn(Opcodes.NEW, "java/lang/UnsupportedOperationException");
        mv.visitInsn(Opcodes.DUP);
        mv.visitLdcInsn("stub");
        mv.visitMethodInsn(
                Opcodes.INVOKESPECIAL,
                "java/lang/UnsupportedOperationException",
                "<init>",
                "(Ljava/lang/String;)V",
                false);
        mv.visitInsn(Opcodes.ATHROW);
    }

    private static void pushDefaultValue(MethodVisitor mv, Type t) {
        switch (t.getSort()) {
            case Type.BOOLEAN:
            case Type.BYTE:
            case Type.CHAR:
            case Type.SHORT:
            case Type.INT:
                mv.visitInsn(Opcodes.ICONST_0);
                break;
            case Type.LONG:
                mv.visitInsn(Opcodes.LCONST_0);
                break;
            case Type.FLOAT:
                mv.visitInsn(Opcodes.FCONST_0);
                break;
            case Type.DOUBLE:
                mv.visitInsn(Opcodes.DCONST_0);
                break;
            default:
                mv.visitInsn(Opcodes.ACONST_NULL);
                break;
        }
    }

    private static Object decodeFieldConstant(StubFieldSpec f) {
        if (f.constantValue == null || (f.modifiers & Opcodes.ACC_STATIC) == 0 || (f.modifiers & Opcodes.ACC_FINAL) == 0) {
            return null;
        }
        String desc = f.descriptor;
        if ("Ljava/lang/String;".equals(desc)) {
            return String.valueOf(f.constantValue);
        }
        if (!(f.constantValue instanceof Number)) {
            return null;
        }
        Number num = (Number) f.constantValue;
        if ("I".equals(desc) || "Z".equals(desc) || "B".equals(desc) || "S".equals(desc) || "C".equals(desc)) {
            return Integer.valueOf(num.intValue());
        }
        if ("J".equals(desc)) {
            return Long.valueOf(num.longValue());
        }
        if ("F".equals(desc)) {
            float fv = num.floatValue();
            if (Float.isNaN(fv) || Float.isInfinite(fv)) {
                return null;
            }
            return Float.valueOf(fv);
        }
        if ("D".equals(desc)) {
            double dv = num.doubleValue();
            if (Double.isNaN(dv) || Double.isInfinite(dv)) {
                return null;
            }
            return Double.valueOf(dv);
        }
        return null;
    }

    private static boolean isInterfaceWithConcreteMethods(StubClassSpec spec, boolean isInterface) {
        if (!isInterface || spec.methods == null) {
            return false;
        }
        for (StubMethodSpec m : spec.methods) {
            if (m == null) {
                continue;
            }
            if (m.isDefault || (m.modifiers & Opcodes.ACC_STATIC) != 0 || (m.modifiers & Opcodes.ACC_ABSTRACT) == 0) {
                return true;
            }
        }
        return false;
    }

    private static String sanitizeClassOrMethodSignature(String sig) {
        if (sig == null || sig.trim().isEmpty()) {
            return null;
        }
        try {
            new SignatureReader(sig).accept(new SignatureVisitor(Opcodes.ASM9) {
            });
            return sig;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String sanitizeFieldSignature(String sig) {
        if (sig == null || sig.trim().isEmpty()) {
            return null;
        }
        try {
            new SignatureReader(sig).acceptType(new SignatureVisitor(Opcodes.ASM9) {
            });
            return sig;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String resolveInternalName(StubClassSpec spec) {
        String internal = normalizeInternalName(spec.internalName);
        if (!internal.isEmpty()) {
            return internal;
        }
        return normalizeInternalName(spec.className);
    }

    private static String normalizeInternalName(String raw) {
        if (raw == null) {
            return "";
        }
        String s = raw.trim();
        if (s.endsWith(".class")) {
            s = s.substring(0, s.length() - 6);
        }
        return s.replace('.', '/');
    }

    private static String[] normalizeInternalArray(List<String> items) {
        if (items == null || items.isEmpty()) {
            return null;
        }
        List<String> out = new ArrayList<>(items.size());
        for (String item : items) {
            String norm = normalizeInternalName(item);
            if (!norm.isEmpty()) {
                out.add(norm);
            }
        }
        return out.isEmpty() ? null : out.toArray(new String[0]);
    }

    private static String deriveInnerSimpleName(String internalName) {
        int dollar = internalName.lastIndexOf('$');
        if (dollar >= 0 && dollar + 1 < internalName.length()) {
            return internalName.substring(dollar + 1);
        }
        int slash = internalName.lastIndexOf('/');
        if (slash >= 0 && slash + 1 < internalName.length()) {
            return internalName.substring(slash + 1);
        }
        return internalName;
    }

    public static final class GeneratedStubJar {
        public final byte[] jarBytes;
        public final List<String> generatedClasses;

        public GeneratedStubJar(byte[] jarBytes, List<String> generatedClasses) {
            this.jarBytes = jarBytes == null ? new byte[0] : jarBytes;
            this.generatedClasses = generatedClasses == null
                    ? Collections.<String>emptyList()
                    : Collections.unmodifiableList(generatedClasses);
        }
    }

    public static final class StubClassSpec {
        @SerializedName("class_name")
        public String className;

        @SerializedName("internal_name")
        public String internalName;

        @SerializedName("simple_name")
        public String simpleName;

        @SerializedName("declaring_class")
        public String declaringClass;

        @SerializedName("enclosing_class")
        public String enclosingClass;

        public int modifiers;

        @SerializedName("is_interface")
        public boolean isInterface;

        @SerializedName("is_enum")
        public boolean isEnum;

        @SerializedName("is_annotation")
        public boolean isAnnotation;

        @SerializedName("super_name")
        public String superName;

        public List<String> interfaces;

        public String signature;

        @SerializedName("inner_classes")
        public List<StubInnerClassSpec> innerClasses;

        @SerializedName("enum_constants")
        public List<String> enumConstants;

        public List<StubFieldSpec> fields;

        public List<StubCtorSpec> constructors;

        public List<StubMethodSpec> methods;
    }

    public static final class StubInnerClassSpec {
        public String name;

        @SerializedName("outer_name")
        public String outerName;

        @SerializedName("inner_name")
        public String innerName;

        public int modifiers;
    }

    public static final class StubFieldSpec {
        public String name;
        public String descriptor;
        public String signature;
        public int modifiers;

        @SerializedName("is_enum_constant")
        public boolean isEnumConstant;

        @SerializedName("constant_type")
        public String constantType;

        @SerializedName("constant_value")
        public Object constantValue;
    }

    public static final class StubCtorSpec {
        public String descriptor;
        public String signature;
        public int modifiers;
        public List<String> exceptions;
    }

    public static final class StubMethodSpec {
        public String name;
        public String descriptor;
        public String signature;
        public int modifiers;

        @SerializedName("is_default")
        public boolean isDefault;

        public List<String> exceptions;

        @SerializedName("default_kind")
        public String defaultKind;

        @SerializedName("default_enum_desc")
        public String defaultEnumDesc;

        @SerializedName("default_value")
        public Object defaultValue;
    }
}
