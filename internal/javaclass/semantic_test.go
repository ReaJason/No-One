package javaclass

import (
	"bytes"
	"encoding/binary"
	"testing"
)

type testClassSpec struct {
	minorVersion uint16
	majorVersion uint16
	accessFlags  uint16
	thisClass    string
	superClass   string
	interfaces   []string
	fields       []testFieldSpec
	methods      []testMethodSpec
	classAttrs   []testAttrSpec
	extraCP      []string
	reversePool  bool
	useWideLdc   bool
	reverseBSM   bool
}

type testFieldSpec struct {
	accessFlags uint16
	name        string
	descriptor  string
	constString string
	constInt    *int32
	extraAttrs  []testAttrSpec
}

type testMethodSpec struct {
	accessFlags uint16
	name        string
	descriptor  string
	returnStr   string
	returnInt   *int32
	extraOpcode []byte
	withCatch   string
	withIndy    bool
	extraAttrs  []testAttrSpec
}

type testAttrSpec struct {
	name string
	data []byte
}

func buildTestClassBytes(t *testing.T, spec testClassSpec) []byte {
	t.Helper()
	pool := []cpEntry{{}} // 1-indexed
	utf8Idx := map[string]uint16{}
	classIdx := map[string]uint16{}

	addUtf8 := func(s string) uint16 {
		if idx, ok := utf8Idx[s]; ok {
			return idx
		}
		idx := uint16(len(pool))
		pool = append(pool, cpEntry{tag: cpTagUtf8, utf8: s})
		utf8Idx[s] = idx
		return idx
	}
	addClass := func(internal string) uint16 {
		if idx, ok := classIdx[internal]; ok {
			return idx
		}
		ni := addUtf8(internal)
		idx := uint16(len(pool))
		pool = append(pool, cpEntry{tag: cpTagClass, u1: ni})
		classIdx[internal] = idx
		return idx
	}
	addString := func(s string) uint16 {
		ui := addUtf8(s)
		idx := uint16(len(pool))
		pool = append(pool, cpEntry{tag: cpTagString, u1: ui})
		return idx
	}
	addInt := func(v int32) uint16 {
		raw := make([]byte, 4)
		binary.BigEndian.PutUint32(raw, uint32(v))
		idx := uint16(len(pool))
		pool = append(pool, cpEntry{tag: cpTagInteger, raw: raw})
		return idx
	}
	addNameAndType := func(name, desc string) uint16 {
		ni := addUtf8(name)
		di := addUtf8(desc)
		idx := uint16(len(pool))
		pool = append(pool, cpEntry{tag: cpTagNameAndType, u1: ni, u2: di})
		return idx
	}
	addMethodref := func(cls, name, desc string) uint16 {
		ci := addClass(cls)
		nti := addNameAndType(name, desc)
		idx := uint16(len(pool))
		pool = append(pool, cpEntry{tag: cpTagMethodref, u1: ci, u2: nti})
		return idx
	}
	addMethodHandle := func(kind byte, refIdx uint16) uint16 {
		raw := make([]byte, 3)
		raw[0] = kind
		binary.BigEndian.PutUint16(raw[1:3], refIdx)
		idx := uint16(len(pool))
		pool = append(pool, cpEntry{tag: cpTagMethodHandle, raw: raw})
		return idx
	}
	addInvokeDynamic := func(bsmIdx uint16, name, desc string) uint16 {
		nti := addNameAndType(name, desc)
		idx := uint16(len(pool))
		pool = append(pool, cpEntry{tag: cpTagInvokeDynamic, u1: bsmIdx, u2: nti})
		return idx
	}

	if spec.reversePool {
		// Seed extra unused constants first to shift every constant pool index.
		for _, s := range spec.extraCP {
			addUtf8(s)
		}
		if len(spec.extraCP) == 0 {
			for i := range 5 {
				addUtf8("unused_padding_" + string(rune('a'+i)))
			}
		}
	}

	thisIdx := addClass(spec.thisClass)
	superIdx := uint16(0)
	if spec.superClass != "" {
		superIdx = addClass(spec.superClass)
	}
	ifaces := make([]uint16, 0, len(spec.interfaces))
	for _, iface := range spec.interfaces {
		ifaces = append(ifaces, addClass(iface))
	}

	var bsmEntries []bootstrapMethodEntry
	var fields []classFieldOrMethod
	for _, f := range spec.fields {
		var attrs []classAttribute
		for _, ea := range f.extraAttrs {
			attrs = append(attrs, classAttribute{nameIndex: addUtf8(ea.name), info: ea.data})
		}
		if f.constString != "" {
			valIdx := addString(f.constString)
			var b [2]byte
			binary.BigEndian.PutUint16(b[:], valIdx)
			attrs = append(attrs, classAttribute{nameIndex: addUtf8("ConstantValue"), info: b[:]})
		} else if f.constInt != nil {
			valIdx := addInt(*f.constInt)
			var b [2]byte
			binary.BigEndian.PutUint16(b[:], valIdx)
			attrs = append(attrs, classAttribute{nameIndex: addUtf8("ConstantValue"), info: b[:]})
		}
		fields = append(fields, classFieldOrMethod{
			accessFlags:     f.accessFlags,
			nameIndex:       addUtf8(f.name),
			descriptorIndex: addUtf8(f.descriptor),
			attributes:      attrs,
		})
	}

	var methods []classFieldOrMethod
	for _, m := range spec.methods {
		var attrs []classAttribute
		for _, ea := range m.extraAttrs {
			attrs = append(attrs, classAttribute{nameIndex: addUtf8(ea.name), info: ea.data})
		}
		var codeBuf bytes.Buffer
		var excBuf bytes.Buffer
		excCount := uint16(0)

		switch {
		case m.withIndy:
			mh1 := addMethodHandle(6, addMethodref("java/lang/invoke/StringConcatFactory", "makeConcatWithConstants", "(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;Ljava/lang/String;[Ljava/lang/Object;)Ljava/lang/invoke/CallSite;"))
			arg1 := addString("prefix:\x01")
			mh2 := addMethodHandle(6, addMethodref("java/lang/invoke/LambdaMetafactory", "metafactory", "(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;Ljava/lang/invoke/MethodType;Ljava/lang/invoke/MethodHandle;Ljava/lang/invoke/MethodType;)Ljava/lang/invoke/CallSite;"))
			var targetBSM uint16
			if spec.reverseBSM {
				bsmEntries = append(bsmEntries,
					bootstrapMethodEntry{methodRef: mh2},
					bootstrapMethodEntry{methodRef: mh1, args: []uint16{arg1}},
				)
				targetBSM = uint16(len(bsmEntries) - 1)
			} else {
				bsmEntries = append(bsmEntries,
					bootstrapMethodEntry{methodRef: mh1, args: []uint16{arg1}},
					bootstrapMethodEntry{methodRef: mh2},
				)
				targetBSM = uint16(len(bsmEntries) - 2)
			}
			indyIdx := addInvokeDynamic(targetBSM, "makeConcatWithConstants", "(Ljava/lang/String;)Ljava/lang/String;")
			codeBuf.WriteByte(0x2a) // aload_0
			codeBuf.WriteByte(0xba) // invokedynamic
			var tmp [2]byte
			binary.BigEndian.PutUint16(tmp[:], indyIdx)
			codeBuf.Write(tmp[:])
			codeBuf.Write([]byte{0, 0})
			codeBuf.WriteByte(0xb0) // areturn
		case m.returnStr != "":
			strIdx := addString(m.returnStr)
			if spec.useWideLdc || strIdx > 255 {
				codeBuf.WriteByte(0x13) // ldc_w
				var tmp [2]byte
				binary.BigEndian.PutUint16(tmp[:], strIdx)
				codeBuf.Write(tmp[:])
			} else {
				codeBuf.WriteByte(0x12) // ldc
				codeBuf.WriteByte(byte(strIdx))
			}
			codeBuf.Write(m.extraOpcode)
			if m.withCatch != "" {
				handlerPC := uint16(codeBuf.Len() + 1)
				codeBuf.WriteByte(0xb0) // areturn
				codeBuf.WriteByte(0x57) // pop
				codeBuf.WriteByte(0x01) // aconst_null
				codeBuf.WriteByte(0xb0) // areturn
				catchIdx := addClass(m.withCatch)
				excCount = 1
				var entry [8]byte
				binary.BigEndian.PutUint16(entry[0:2], 0)
				binary.BigEndian.PutUint16(entry[2:4], handlerPC-1)
				binary.BigEndian.PutUint16(entry[4:6], handlerPC)
				binary.BigEndian.PutUint16(entry[6:8], catchIdx)
				excBuf.Write(entry[:])
			} else {
				codeBuf.WriteByte(0xb0) // areturn
			}
		case m.returnInt != nil:
			intIdx := addInt(*m.returnInt)
			if spec.useWideLdc || intIdx > 255 {
				codeBuf.WriteByte(0x13)
				var tmp [2]byte
				binary.BigEndian.PutUint16(tmp[:], intIdx)
				codeBuf.Write(tmp[:])
			} else {
				codeBuf.WriteByte(0x12)
				codeBuf.WriteByte(byte(intIdx))
			}
			codeBuf.WriteByte(0xac) // ireturn
		default:
			codeBuf.WriteByte(0xb1) // return
		}

		var codeAttr bytes.Buffer
		var tmp2 [2]byte
		var tmp4 [4]byte
		binary.BigEndian.PutUint16(tmp2[:], 4) // max_stack
		codeAttr.Write(tmp2[:])
		binary.BigEndian.PutUint16(tmp2[:], 4) // max_locals
		codeAttr.Write(tmp2[:])
		binary.BigEndian.PutUint32(tmp4[:], uint32(codeBuf.Len()))
		codeAttr.Write(tmp4[:])
		codeAttr.Write(codeBuf.Bytes())
		binary.BigEndian.PutUint16(tmp2[:], excCount)
		codeAttr.Write(tmp2[:])
		codeAttr.Write(excBuf.Bytes())
		binary.BigEndian.PutUint16(tmp2[:], 0) // sub-attributes
		codeAttr.Write(tmp2[:])

		attrs = append(attrs, classAttribute{nameIndex: addUtf8("Code"), info: codeAttr.Bytes()})
		methods = append(methods, classFieldOrMethod{
			accessFlags:     m.accessFlags,
			nameIndex:       addUtf8(m.name),
			descriptorIndex: addUtf8(m.descriptor),
			attributes:      attrs,
		})
	}

	var classAttrs []classAttribute
	for _, ca := range spec.classAttrs {
		classAttrs = append(classAttrs, classAttribute{nameIndex: addUtf8(ca.name), info: ca.data})
	}
	if len(bsmEntries) > 0 {
		var bsmBuf bytes.Buffer
		var tmp2 [2]byte
		binary.BigEndian.PutUint16(tmp2[:], uint16(len(bsmEntries)))
		bsmBuf.Write(tmp2[:])
		for _, e := range bsmEntries {
			binary.BigEndian.PutUint16(tmp2[:], e.methodRef)
			bsmBuf.Write(tmp2[:])
			binary.BigEndian.PutUint16(tmp2[:], uint16(len(e.args)))
			bsmBuf.Write(tmp2[:])
			for _, a := range e.args {
				binary.BigEndian.PutUint16(tmp2[:], a)
				bsmBuf.Write(tmp2[:])
			}
		}
		classAttrs = append(classAttrs, classAttribute{nameIndex: addUtf8("BootstrapMethods"), info: bsmBuf.Bytes()})
	}

	cf := &parsedClass{
		minorVersion: spec.minorVersion,
		majorVersion: spec.majorVersion,
		pool:         pool,
		accessFlags:  spec.accessFlags,
		thisClass:    thisIdx,
		superClass:   superIdx,
		interfaces:   ifaces,
		fields:       fields,
		methods:      methods,
		attributes:   classAttrs,
	}
	encoded, err := cf.encode()
	if err != nil {
		t.Fatalf("encode test class: %v", err)
	}
	return encoded
}

func TestSemanticallyEquivalentIdenticalAndReconstituted(t *testing.T) {
	baseSpec := testClassSpec{
		majorVersion: 52,
		accessFlags:  0x0021, // ACC_PUBLIC | ACC_SUPER
		thisClass:    "com/example/Demo",
		superClass:   "java/lang/Object",
		interfaces:   []string{"java/io/Serializable", "java/lang/Cloneable"},
		fields: []testFieldSpec{
			{accessFlags: 0x0019, name: "VERSION", descriptor: "Ljava/lang/String;", constString: "1.0.0"},
		},
		methods: []testMethodSpec{
			{accessFlags: 0x0001, name: "greet", descriptor: "()Ljava/lang/String;", returnStr: "hello-v1", withCatch: "java/lang/RuntimeException"},
			{accessFlags: 0x0801, name: "format", descriptor: "(Ljava/lang/String;)Ljava/lang/String;", withIndy: true}, // includes ACC_STRICT
		},
		classAttrs: []testAttrSpec{
			{name: "SourceDebugExtension", data: []byte("debug-info")},
		},
	}
	diskBytes := buildTestClassBytes(t, baseSpec)

	// 1. Identical class bytes are semantically equivalent.
	equiv, err := SemanticallyEquivalent(diskBytes, diskBytes)
	if err != nil || !equiv {
		t.Fatalf("identical class SemanticallyEquivalent = (%t, %v), want (true, nil)", equiv, err)
	}

	// 2. Simulated HotSpot JvmtiClassFileReconstituter output:
	//    - shifted/reordered constant pool
	//    - ldc promoted to ldc_w (shifting PCs for exception table!)
	//    - ACC_SUPER stripped on class, ACC_STRICT stripped on method
	//    - interfaces and methods reordered
	//    - BootstrapMethods reordered
	//    - debug attribute omitted
	reconstitutedSpec := testClassSpec{
		majorVersion: 52,
		accessFlags:  0x0001, // ACC_SUPER dropped
		thisClass:    "com/example/Demo",
		superClass:   "java/lang/Object",
		interfaces:   []string{"java/lang/Cloneable", "java/io/Serializable"},
		fields: []testFieldSpec{
			{accessFlags: 0x0019, name: "VERSION", descriptor: "Ljava/lang/String;", constString: "1.0.0"},
		},
		methods: []testMethodSpec{
			{accessFlags: 0x0001, name: "format", descriptor: "(Ljava/lang/String;)Ljava/lang/String;", withIndy: true},
			{accessFlags: 0x0001, name: "greet", descriptor: "()Ljava/lang/String;", returnStr: "hello-v1", withCatch: "java/lang/RuntimeException"},
		},
		reversePool: true,
		useWideLdc:  true,
		reverseBSM:  true,
	}
	memBytes := buildTestClassBytes(t, reconstitutedSpec)
	if bytes.Equal(diskBytes, memBytes) {
		t.Fatal("expected reconstituted bytes to differ raw-byte-wise from disk bytes")
	}
	equiv, err = SemanticallyEquivalent(memBytes, diskBytes)
	if err != nil || !equiv {
		t.Fatalf("reconstituted class SemanticallyEquivalent = (%t, %v), want (true, nil)", equiv, err)
	}
}

func TestSemanticallyEquivalentDetectsTampering(t *testing.T) {
	baseSpec := testClassSpec{
		majorVersion: 52,
		accessFlags:  0x0021,
		thisClass:    "com/example/Target",
		superClass:   "java/lang/Object",
		fields: []testFieldSpec{
			{accessFlags: 0x0019, name: "TAG", descriptor: "Ljava/lang/String;", constString: "clean"},
		},
		methods: []testMethodSpec{
			{accessFlags: 0x0001, name: "getValue", descriptor: "()Ljava/lang/String;", returnStr: "disk-v1", withCatch: "java/lang/Exception"},
		},
	}
	baseBytes := buildTestClassBytes(t, baseSpec)

	// 1. Modified method return string constant.
	tamperedStr := baseSpec
	tamperedStr.methods = []testMethodSpec{
		{accessFlags: 0x0001, name: "getValue", descriptor: "()Ljava/lang/String;", returnStr: "tampered-v2", withCatch: "java/lang/Exception"},
	}
	if equiv, err := SemanticallyEquivalent(baseBytes, buildTestClassBytes(t, tamperedStr)); err != nil || equiv {
		t.Fatalf("modified constant string: SemanticallyEquivalent = (%t, %v), want (false, nil)", equiv, err)
	}

	// 2. Modified bytecode instruction (extra nop inserted).
	tamperedOp := baseSpec
	tamperedOp.methods = []testMethodSpec{
		{accessFlags: 0x0001, name: "getValue", descriptor: "()Ljava/lang/String;", returnStr: "disk-v1", extraOpcode: []byte{0x00}, withCatch: "java/lang/Exception"},
	}
	if equiv, err := SemanticallyEquivalent(baseBytes, buildTestClassBytes(t, tamperedOp)); err != nil || equiv {
		t.Fatalf("modified bytecode instruction: SemanticallyEquivalent = (%t, %v), want (false, nil)", equiv, err)
	}

	// 3. Added method.
	addedMethod := baseSpec
	addedMethod.methods = append([]testMethodSpec(nil), baseSpec.methods...)
	addedMethod.methods = append(addedMethod.methods, testMethodSpec{
		accessFlags: 0x0001, name: "injected", descriptor: "()V",
	})
	if equiv, err := SemanticallyEquivalent(baseBytes, buildTestClassBytes(t, addedMethod)); err != nil || equiv {
		t.Fatalf("added method: SemanticallyEquivalent = (%t, %v), want (false, nil)", equiv, err)
	}

	// 4. Added field.
	addedField := baseSpec
	addedField.fields = append([]testFieldSpec(nil), baseSpec.fields...)
	addedField.fields = append(addedField.fields, testFieldSpec{
		accessFlags: 0x0002, name: "extra", descriptor: "I",
	})
	if equiv, err := SemanticallyEquivalent(baseBytes, buildTestClassBytes(t, addedField)); err != nil || equiv {
		t.Fatalf("added field: SemanticallyEquivalent = (%t, %v), want (false, nil)", equiv, err)
	}

	// 5. Modified field ConstantValue.
	modifiedConst := baseSpec
	modifiedConst.fields = []testFieldSpec{
		{accessFlags: 0x0019, name: "TAG", descriptor: "Ljava/lang/String;", constString: "dirty"},
	}
	if equiv, err := SemanticallyEquivalent(baseBytes, buildTestClassBytes(t, modifiedConst)); err != nil || equiv {
		t.Fatalf("modified ConstantValue: SemanticallyEquivalent = (%t, %v), want (false, nil)", equiv, err)
	}

	// 6. Modified exception catch type.
	modifiedCatch := baseSpec
	modifiedCatch.methods = []testMethodSpec{
		{accessFlags: 0x0001, name: "getValue", descriptor: "()Ljava/lang/String;", returnStr: "disk-v1", withCatch: "java/lang/Throwable"},
	}
	if equiv, err := SemanticallyEquivalent(baseBytes, buildTestClassBytes(t, modifiedCatch)); err != nil || equiv {
		t.Fatalf("modified catch type: SemanticallyEquivalent = (%t, %v), want (false, nil)", equiv, err)
	}
}
