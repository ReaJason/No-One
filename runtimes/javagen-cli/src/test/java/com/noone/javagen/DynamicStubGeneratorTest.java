package com.noone.javagen;

import com.noone.javagen.snippet.DynamicStubGenerator;
import com.noone.javagen.snippet.DynamicStubGenerator.StubClassSpec;
import com.noone.javagen.snippet.DynamicStubGenerator.StubCtorSpec;
import com.noone.javagen.snippet.DynamicStubGenerator.StubFieldSpec;
import com.noone.javagen.snippet.DynamicStubGenerator.StubInnerClassSpec;
import com.noone.javagen.snippet.DynamicStubGenerator.StubMethodSpec;
import org.junit.jupiter.api.Test;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.Opcodes;

import java.io.ByteArrayOutputStream;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.Collections;
import java.util.List;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class DynamicStubGeneratorTest {

    @Test
    void generatesGenericInnerEnumAnnotationAndInterfaceDefaultMethodStubsForEcj() throws Exception {
        // 1. Generic class: acme.Repo<T extends java.lang.CharSequence>
        StubClassSpec repoSpec = new StubClassSpec();
        repoSpec.className = "acme.Repo";
        repoSpec.internalName = "acme/Repo";
        repoSpec.simpleName = "Repo";
        repoSpec.modifiers = Opcodes.ACC_PUBLIC;
        repoSpec.superName = "java/lang/Object";
        repoSpec.signature = "<T::Ljava/lang/CharSequence;>Ljava/lang/Object;";

        StubCtorSpec repoCtor = new StubCtorSpec();
        repoCtor.descriptor = "()V";
        repoCtor.modifiers = Opcodes.ACC_PUBLIC;
        repoSpec.constructors = Collections.singletonList(repoCtor);

        StubFieldSpec tagField = new StubFieldSpec();
        tagField.name = "KIND";
        tagField.descriptor = "Ljava/lang/String;";
        tagField.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC | Opcodes.ACC_FINAL;
        tagField.constantType = "string";
        tagField.constantValue = "repo";
        repoSpec.fields = Collections.singletonList(tagField);

        StubMethodSpec firstItem = new StubMethodSpec();
        firstItem.name = "first";
        firstItem.descriptor = "(Ljava/util/List;)Ljava/lang/CharSequence;";
        firstItem.signature = "(Ljava/util/List<TT;>;)TT;";
        firstItem.modifiers = Opcodes.ACC_PUBLIC;
        repoSpec.methods = Collections.singletonList(firstItem);

        // 2. Outer + Inner class with visitInnerClass metadata
        StubClassSpec outerSpec = new StubClassSpec();
        outerSpec.className = "acme.Outer";
        outerSpec.internalName = "acme/Outer";
        outerSpec.simpleName = "Outer";
        outerSpec.modifiers = Opcodes.ACC_PUBLIC;
        outerSpec.superName = "java/lang/Object";

        StubInnerClassSpec ic = new StubInnerClassSpec();
        ic.name = "acme/Outer$Inner";
        ic.outerName = "acme/Outer";
        ic.innerName = "Inner";
        ic.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC;
        outerSpec.innerClasses = Collections.singletonList(ic);

        StubClassSpec innerSpec = new StubClassSpec();
        innerSpec.className = "acme.Outer$Inner";
        innerSpec.internalName = "acme/Outer$Inner";
        innerSpec.simpleName = "Inner";
        innerSpec.declaringClass = "acme/Outer";
        innerSpec.enclosingClass = "acme/Outer";
        innerSpec.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC;
        innerSpec.superName = "java/lang/Object";
        innerSpec.innerClasses = Collections.singletonList(ic);
        StubMethodSpec innerGreet = new StubMethodSpec();
        innerGreet.name = "greet";
        innerGreet.descriptor = "()Ljava/lang/String;";
        innerGreet.modifiers = Opcodes.ACC_PUBLIC;
        innerSpec.methods = Collections.singletonList(innerGreet);

        // 3. Enum: acme.Mode { READ, WRITE }
        StubClassSpec enumSpec = new StubClassSpec();
        enumSpec.className = "acme.Mode";
        enumSpec.internalName = "acme/Mode";
        enumSpec.simpleName = "Mode";
        enumSpec.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_FINAL | Opcodes.ACC_ENUM;
        enumSpec.isEnum = true;
        enumSpec.superName = "java/lang/Enum";
        enumSpec.enumConstants = Arrays.asList("READ", "WRITE");

        // 4. Annotation: acme.Route
        StubClassSpec annSpec = new StubClassSpec();
        annSpec.className = "acme.Route";
        annSpec.internalName = "acme/Route";
        annSpec.simpleName = "Route";
        annSpec.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_INTERFACE | Opcodes.ACC_ABSTRACT | Opcodes.ACC_ANNOTATION;
        annSpec.isInterface = true;
        annSpec.isAnnotation = true;
        annSpec.superName = "java/lang/Object";
        StubMethodSpec annVal = new StubMethodSpec();
        annVal.name = "value";
        annVal.descriptor = "()Ljava/lang/String;";
        annVal.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_ABSTRACT;
        annVal.defaultKind = "string";
        annVal.defaultValue = "/";
        StubMethodSpec annOrder = new StubMethodSpec();
        annOrder.name = "order";
        annOrder.descriptor = "()I";
        annOrder.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_ABSTRACT;
        annOrder.defaultKind = "number";
        annOrder.defaultValue = 1;
        annSpec.methods = Arrays.asList(annVal, annOrder);

        // 5. Interface with abstract, default, and static methods
        StubClassSpec ifaceSpec = new StubClassSpec();
        ifaceSpec.className = "acme.Handler";
        ifaceSpec.internalName = "acme/Handler";
        ifaceSpec.simpleName = "Handler";
        ifaceSpec.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_INTERFACE | Opcodes.ACC_ABSTRACT;
        ifaceSpec.isInterface = true;
        ifaceSpec.superName = "java/lang/Object";
        StubMethodSpec mHandle = new StubMethodSpec();
        mHandle.name = "handle";
        mHandle.descriptor = "(Ljava/lang/String;)Ljava/lang/String;";
        mHandle.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_ABSTRACT;
        StubMethodSpec mDefault = new StubMethodSpec();
        mDefault.name = "ping";
        mDefault.descriptor = "()Ljava/lang/String;";
        mDefault.modifiers = Opcodes.ACC_PUBLIC;
        mDefault.isDefault = true;
        StubMethodSpec mStatic = new StubMethodSpec();
        mStatic.name = "apiVersion";
        mStatic.descriptor = "()I";
        mStatic.modifiers = Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC;
        ifaceSpec.methods = Arrays.asList(mHandle, mDefault, mStatic);

        // Verify ASM InnerClasses attribute and malformed signature fallback
        StubClassSpec badSig = new StubClassSpec();
        badSig.className = "acme.SafeFallback";
        badSig.internalName = "acme/SafeFallback";
        badSig.modifiers = Opcodes.ACC_PUBLIC;
        badSig.signature = "<<<broken-signature>>>";
        byte[] safeFallbackBytes = DynamicStubGenerator.generateClassBytes(
                badSig, "acme/SafeFallback", Collections.<String, StubClassSpec>emptyMap(), 8);
        final String[] capturedSig = new String[1];
        new ClassReader(safeFallbackBytes).accept(new ClassVisitor(Opcodes.ASM9) {
            @Override
            public void visit(int version, int access, String name, String signature, String superName, String[] interfaces) {
                capturedSig[0] = signature;
            }
        }, 0);
        assertEquals(null, capturedSig[0]);

        List<StubClassSpec> stubs = Arrays.asList(repoSpec, outerSpec, innerSpec, enumSpec, annSpec, ifaceSpec);
        SnippetCompiler.CompileRequest req = new SnippetCompiler.CompileRequest();
        req.source = "import acme.*;\n"
                + "import java.util.Collections;\n"
                + "@Route(\"/items\")\n"
                + "public class StubUser implements Handler {\n"
                + "  public String handle(String in) {\n"
                + "    Repo<String> r = new Repo<String>();\n"
                + "    String first = r.first(Collections.singletonList(in));\n"
                + "    Outer.Inner inner = new Outer.Inner();\n"
                + "    Mode m = Mode.READ;\n"
                + "    return first + \":\" + inner.greet() + \":\" + m.name() + \":\" + ping() + \":\" + Handler.apiVersion() + \":\" + Repo.KIND;\n"
                + "  }\n"
                + "}\n";
        req.sourceName = "StubUser.java";
        req.targetRelease = 8;
        req.stubClasses = stubs;

        SnippetCompiler.CompileResponse resp = SnippetCompiler.compile(req);
        assertTrue(resp.ok, "expected dynamic stub compilation success, got: " + resp.errorMessage + " " + resp.diagnostics);
        assertEquals(1, resp.classCount);
        assertTrue(resp.generatedStubClasses.contains("acme.Repo"));
        assertTrue(resp.generatedStubClasses.contains("acme.Outer$Inner"));
        assertTrue(resp.generatedStubClasses.contains("acme.Mode"));
        assertTrue(resp.generatedStubClasses.contains("acme.Route"));
        assertTrue(resp.generatedStubClasses.contains("acme.Handler"));
    }

    @Test
    void userClasspathJarTakesPrecedenceOverDynamicStubJar() throws Exception {
        SnippetCompiler.CompileRequest realReq = new SnippetCompiler.CompileRequest();
        realReq.source = "package acme;\npublic class Service {\n  public String realOnlyMethod() { return \"real\"; }\n}\n";
        realReq.sourceName = "Service.java";
        realReq.targetRelease = 8;
        SnippetCompiler.CompileResponse realResp = SnippetCompiler.compile(realReq);
        assertTrue(realResp.ok, realResp.errorMessage);
        byte[] realClass = Base64.getDecoder().decode(realResp.classes.get(0).classBytesB64);

        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        try (ZipOutputStream zos = new ZipOutputStream(bos)) {
            zos.putNextEntry(new ZipEntry("acme/Service.class"));
            zos.write(realClass);
            zos.closeEntry();
        }
        String userJarB64 = Base64.getEncoder().encodeToString(bos.toByteArray());

        // Dynamic stub lacks realOnlyMethod()
        StubClassSpec staleStub = new StubClassSpec();
        staleStub.className = "acme.Service";
        staleStub.internalName = "acme/Service";
        staleStub.modifiers = Opcodes.ACC_PUBLIC;
        staleStub.superName = "java/lang/Object";

        SnippetCompiler.CompileRequest useReq = new SnippetCompiler.CompileRequest();
        useReq.source = "import acme.Service;\npublic class PrecedenceCheck {\n  public String call(Service s) { return s.realOnlyMethod(); }\n}\n";
        useReq.sourceName = "PrecedenceCheck.java";
        useReq.targetRelease = 8;
        useReq.classpathJarsB64 = Collections.singletonList(userJarB64);
        useReq.stubClasses = Collections.singletonList(staleStub);

        SnippetCompiler.CompileResponse useResp = SnippetCompiler.compile(useReq);
        assertTrue(useResp.ok, "user classpath_jars_b64 must override dynamic stub JAR: " + useResp.errorMessage);
    }

    @Test
    void extractsStructuredUnresolvedTypesOnCompileFailure() {
        SnippetCompiler.CompileRequest req = new SnippetCompiler.CompileRequest();
        req.source = "import com.missing.DirectDep;\n"
                + "import com.wildcard.pkg.*;\n"
                + "public class MissingRefs {\n"
                + "  public DirectDep a;\n"
                + "  public WildcardTarget b;\n"
                + "}\n";
        req.sourceName = "MissingRefs.java";
        req.targetRelease = 8;

        SnippetCompiler.CompileResponse resp = SnippetCompiler.compile(req);
        assertFalse(resp.ok);
        assertEquals("compile_error", resp.errorCode);
        assertTrue(resp.unresolvedTypes.contains("com.missing.DirectDep"),
                "expected com.missing.DirectDep in unresolvedTypes, got " + resp.unresolvedTypes);
        assertTrue(resp.unresolvedTypes.contains("WildcardTarget") || resp.unresolvedTypes.contains("com.wildcard.pkg.*"),
                "expected WildcardTarget or com.wildcard.pkg.* in unresolvedTypes, got " + resp.unresolvedTypes);
    }
}
