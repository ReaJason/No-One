package javaclass

import (
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

const (
	// Mask out ACC_SUPER (0x0020) and non-JVMS bits that JVMTI reconstitution normalizes.
	classSemanticFlagMask uint16 = 0xF611
	fieldSemanticFlagMask uint16 = 0x50DF
	// Mask out ACC_STRICT (0x0800, obsolete since JDK 17) and non-JVMS bits.
	methodSemanticFlagMask uint16 = 0x15FF
)

type canonicalClass struct {
	minorVersion uint16
	majorVersion uint16
	accessFlags  uint16
	thisClass    string
	superClass   string
	interfaces   []string
	fields       []canonicalField
	methods      []canonicalMethod
}

type canonicalField struct {
	name          string
	descriptor    string
	accessFlags   uint16
	constantValue string
}

type canonicalExceptionHandler struct {
	startIdx   int
	endIdx     int
	handlerIdx int
	catchType  string
}

type canonicalMethod struct {
	name             string
	descriptor       string
	accessFlags      uint16
	hasCode          bool
	instructions     []string
	exceptionTable   []canonicalExceptionHandler
	thrownExceptions []string
}

type bootstrapMethodEntry struct {
	methodRef uint16
	args      []uint16
}

type rawInstruction struct {
	pc        int
	text      string
	branchPC  int
	hasBranch bool
	switchDef int
	switchKey []int32
	switchPCs []int
	isSwitch  bool
	isLookup  bool
	low       int32
	high      int32
}

// SemanticallyEquivalent parses two JVM .class payloads and compares their
// resolved symbolic class structure and method bytecode, ignoring constant-pool
// ordering, attribute ordering, debug metadata, and JVMTI-normalized flag bits.
func SemanticallyEquivalent(a, b []byte) (bool, error) {
	ca, err := canonicalizeClass(a)
	if err != nil {
		return false, err
	}
	cb, err := canonicalizeClass(b)
	if err != nil {
		return false, err
	}
	return equalCanonicalClass(ca, cb), nil
}

func canonicalizeClass(data []byte) (*canonicalClass, error) {
	cf, err := parseClassFile(data)
	if err != nil {
		return nil, err
	}
	bsms, err := cf.parseBootstrapMethods()
	if err != nil {
		return nil, err
	}
	thisName, err := cf.resolveClassInternalName(cf.thisClass)
	if err != nil {
		return nil, err
	}
	superName := ""
	if cf.superClass != 0 {
		superName, err = cf.resolveClassInternalName(cf.superClass)
		if err != nil {
			return nil, err
		}
	}
	ifaces := make([]string, 0, len(cf.interfaces))
	for _, idx := range cf.interfaces {
		name, err := cf.resolveClassInternalName(idx)
		if err != nil {
			return nil, err
		}
		ifaces = append(ifaces, name)
	}
	slices.Sort(ifaces)

	fields := make([]canonicalField, 0, len(cf.fields))
	for _, f := range cf.fields {
		name, err := cf.utf8At(f.nameIndex)
		if err != nil {
			return nil, err
		}
		desc, err := cf.utf8At(f.descriptorIndex)
		if err != nil {
			return nil, err
		}
		constVal := ""
		for _, attr := range f.attributes {
			attrName, err := cf.utf8At(attr.nameIndex)
			if err != nil {
				return nil, err
			}
			if attrName == "ConstantValue" && len(attr.info) == 2 {
				valIdx := binary.BigEndian.Uint16(attr.info)
				constVal, err = cf.resolveSymbolicCP(valIdx, bsms, 0)
				if err != nil {
					return nil, err
				}
			}
		}
		fields = append(fields, canonicalField{
			name:          name,
			descriptor:    desc,
			accessFlags:   f.accessFlags & fieldSemanticFlagMask,
			constantValue: constVal,
		})
	}
	slices.SortFunc(fields, func(x, y canonicalField) int {
		return cmp.Or(cmp.Compare(x.name, y.name), cmp.Compare(x.descriptor, y.descriptor))
	})

	methods := make([]canonicalMethod, 0, len(cf.methods))
	for _, m := range cf.methods {
		name, err := cf.utf8At(m.nameIndex)
		if err != nil {
			return nil, err
		}
		desc, err := cf.utf8At(m.descriptorIndex)
		if err != nil {
			return nil, err
		}
		cm := canonicalMethod{
			name:        name,
			descriptor:  desc,
			accessFlags: m.accessFlags & methodSemanticFlagMask,
		}
		for _, attr := range m.attributes {
			attrName, err := cf.utf8At(attr.nameIndex)
			if err != nil {
				return nil, err
			}
			switch attrName {
			case "Code":
				instrs, excTable, err := cf.canonicalizeCodeAttr(attr.info, bsms)
				if err != nil {
					return nil, err
				}
				cm.hasCode = true
				cm.instructions = instrs
				cm.exceptionTable = excTable
			case "Exceptions":
				excs, err := cf.parseExceptionsAttr(attr.info)
				if err != nil {
					return nil, err
				}
				cm.thrownExceptions = excs
			}
		}
		methods = append(methods, cm)
	}
	slices.SortFunc(methods, func(x, y canonicalMethod) int {
		return cmp.Or(cmp.Compare(x.name, y.name), cmp.Compare(x.descriptor, y.descriptor))
	})

	return &canonicalClass{
		minorVersion: cf.minorVersion,
		majorVersion: cf.majorVersion,
		accessFlags:  cf.accessFlags & classSemanticFlagMask,
		thisClass:    thisName,
		superClass:   superName,
		interfaces:   ifaces,
		fields:       fields,
		methods:      methods,
	}, nil
}

func (cf *parsedClass) parseBootstrapMethods() ([]bootstrapMethodEntry, error) {
	for _, attr := range cf.attributes {
		name, err := cf.utf8At(attr.nameIndex)
		if err != nil {
			return nil, err
		}
		if name != "BootstrapMethods" {
			continue
		}
		r := &classReader{data: attr.info}
		count, err := r.u2()
		if err != nil {
			return nil, err
		}
		out := make([]bootstrapMethodEntry, count)
		for i := range out {
			ref, err := r.u2()
			if err != nil {
				return nil, err
			}
			argCount, err := r.u2()
			if err != nil {
				return nil, err
			}
			args := make([]uint16, argCount)
			for j := range args {
				args[j], err = r.u2()
				if err != nil {
					return nil, err
				}
			}
			out[i] = bootstrapMethodEntry{methodRef: ref, args: args}
		}
		return out, nil
	}
	return nil, nil
}

func (cf *parsedClass) parseExceptionsAttr(info []byte) ([]string, error) {
	r := &classReader{data: info}
	count, err := r.u2()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, count)
	for range count {
		idx, err := r.u2()
		if err != nil {
			return nil, err
		}
		name, err := cf.resolveClassInternalName(idx)
		if err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out, nil
}

func (cf *parsedClass) resolveSymbolicCP(idx uint16, bsms []bootstrapMethodEntry, depth int) (string, error) {
	if depth > 16 {
		return "", fmt.Errorf("javaclass: constant pool resolution depth exceeded at index %d", idx)
	}
	if int(idx) <= 0 || int(idx) >= len(cf.pool) {
		return "", fmt.Errorf("javaclass: invalid constant pool index %d", idx)
	}
	e := cf.pool[idx]
	switch e.tag {
	case cpTagUtf8:
		return "Utf8:" + e.utf8, nil
	case cpTagInteger:
		return "Int:" + hex.EncodeToString(e.raw), nil
	case cpTagFloat:
		return "Float:" + hex.EncodeToString(e.raw), nil
	case cpTagLong:
		return "Long:" + hex.EncodeToString(e.raw), nil
	case cpTagDouble:
		return "Double:" + hex.EncodeToString(e.raw), nil
	case cpTagClass:
		name, err := cf.utf8At(e.u1)
		if err != nil {
			return "", err
		}
		return "Class:" + name, nil
	case cpTagString:
		val, err := cf.utf8At(e.u1)
		if err != nil {
			return "", err
		}
		return "String:" + val, nil
	case cpTagFieldref:
		cls, err := cf.resolveSymbolicCP(e.u1, bsms, depth+1)
		if err != nil {
			return "", err
		}
		nt, err := cf.resolveSymbolicCP(e.u2, bsms, depth+1)
		if err != nil {
			return "", err
		}
		return "Fieldref:" + cls + "." + nt, nil
	case cpTagMethodref:
		cls, err := cf.resolveSymbolicCP(e.u1, bsms, depth+1)
		if err != nil {
			return "", err
		}
		nt, err := cf.resolveSymbolicCP(e.u2, bsms, depth+1)
		if err != nil {
			return "", err
		}
		return "Methodref:" + cls + "." + nt, nil
	case cpTagInterfaceMethodref:
		cls, err := cf.resolveSymbolicCP(e.u1, bsms, depth+1)
		if err != nil {
			return "", err
		}
		nt, err := cf.resolveSymbolicCP(e.u2, bsms, depth+1)
		if err != nil {
			return "", err
		}
		return "InterfaceMethodref:" + cls + "." + nt, nil
	case cpTagNameAndType:
		name, err := cf.utf8At(e.u1)
		if err != nil {
			return "", err
		}
		desc, err := cf.utf8At(e.u2)
		if err != nil {
			return "", err
		}
		return "NameAndType:" + name + ":" + desc, nil
	case cpTagMethodHandle:
		if len(e.raw) != 3 {
			return "", fmt.Errorf("javaclass: malformed MethodHandle at index %d", idx)
		}
		refIdx := binary.BigEndian.Uint16(e.raw[1:3])
		ref, err := cf.resolveSymbolicCP(refIdx, bsms, depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("MethodHandle:%d:%s", e.raw[0], ref), nil
	case cpTagMethodType:
		desc, err := cf.utf8At(e.u1)
		if err != nil {
			return "", err
		}
		return "MethodType:" + desc, nil
	case cpTagDynamic, cpTagInvokeDynamic:
		prefix := "Dynamic"
		if e.tag == cpTagInvokeDynamic {
			prefix = "InvokeDynamic"
		}
		nt, err := cf.resolveSymbolicCP(e.u2, bsms, depth+1)
		if err != nil {
			return "", err
		}
		bsmDesc := fmt.Sprintf("bsm#%d", e.u1)
		if int(e.u1) < len(bsms) {
			b := bsms[e.u1]
			mh, err := cf.resolveSymbolicCP(b.methodRef, bsms, depth+1)
			if err != nil {
				return "", err
			}
			argStrs := make([]string, len(b.args))
			for i, a := range b.args {
				argStrs[i], err = cf.resolveSymbolicCP(a, bsms, depth+1)
				if err != nil {
					return "", err
				}
			}
			bsmDesc = mh + "(" + strings.Join(argStrs, ",") + ")"
		}
		return prefix + ":" + bsmDesc + ":" + nt, nil
	case cpTagModule:
		name, err := cf.utf8At(e.u1)
		if err != nil {
			return "", err
		}
		return "Module:" + name, nil
	case cpTagPackage:
		name, err := cf.utf8At(e.u1)
		if err != nil {
			return "", err
		}
		return "Package:" + name, nil
	default:
		return "", fmt.Errorf("javaclass: unsupported constant pool tag %d at index %d", e.tag, idx)
	}
}

func (cf *parsedClass) canonicalizeCodeAttr(info []byte, bsms []bootstrapMethodEntry) ([]string, []canonicalExceptionHandler, error) {
	r := &classReader{data: info}
	if _, err := r.u2(); err != nil { // max_stack
		return nil, nil, err
	}
	if _, err := r.u2(); err != nil { // max_locals
		return nil, nil, err
	}
	codeLen, err := r.u4()
	if err != nil {
		return nil, nil, err
	}
	code, err := r.slice(int(codeLen))
	if err != nil {
		return nil, nil, err
	}
	rawInstrs, pcToIdx, err := cf.disassembleBytecode(code, bsms)
	if err != nil {
		return nil, nil, err
	}

	resolvePC := func(pc int) int {
		if idx, ok := pcToIdx[pc]; ok {
			return idx
		}
		return -pc - 1
	}

	instrs := make([]string, len(rawInstrs))
	for i, ri := range rawInstrs {
		switch {
		case ri.hasBranch:
			instrs[i] = fmt.Sprintf("%s@%d", ri.text, resolvePC(ri.branchPC))
		case ri.isSwitch:
			var b strings.Builder
			if ri.isLookup {
				fmt.Fprintf(&b, "lookupswitch:def=%d", resolvePC(ri.switchDef))
				for j, k := range ri.switchKey {
					fmt.Fprintf(&b, ",%d->%d", k, resolvePC(ri.switchPCs[j]))
				}
			} else {
				fmt.Fprintf(&b, "tableswitch:def=%d,low=%d,high=%d", resolvePC(ri.switchDef), ri.low, ri.high)
				for _, target := range ri.switchPCs {
					fmt.Fprintf(&b, ",%d", resolvePC(target))
				}
			}
			instrs[i] = b.String()
		default:
			instrs[i] = ri.text
		}
	}

	excCount, err := r.u2()
	if err != nil {
		return nil, nil, err
	}
	excTable := make([]canonicalExceptionHandler, 0, excCount)
	for range excCount {
		startPC, err := r.u2()
		if err != nil {
			return nil, nil, err
		}
		endPC, err := r.u2()
		if err != nil {
			return nil, nil, err
		}
		handlerPC, err := r.u2()
		if err != nil {
			return nil, nil, err
		}
		catchIdx, err := r.u2()
		if err != nil {
			return nil, nil, err
		}
		catchType := "<any>"
		if catchIdx != 0 {
			catchType, err = cf.resolveClassInternalName(catchIdx)
			if err != nil {
				return nil, nil, err
			}
		}
		excTable = append(excTable, canonicalExceptionHandler{
			startIdx:   resolvePC(int(startPC)),
			endIdx:     resolvePC(int(endPC)),
			handlerIdx: resolvePC(int(handlerPC)),
			catchType:  catchType,
		})
	}
	return instrs, excTable, nil
}

func (cf *parsedClass) disassembleBytecode(code []byte, bsms []bootstrapMethodEntry) ([]rawInstruction, map[int]int, error) {
	pcToIdx := make(map[int]int, len(code)/2+1)
	instrs := make([]rawInstruction, 0, len(code)/2+1)
	pc := 0
	for pc < len(code) {
		pcToIdx[pc] = len(instrs)
		op := code[pc]
		startPC := pc
		pc++

		switch op {
		case 0x10: // bipush
			if pc+1 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated bipush at pc %d", startPC)
			}
			val := int8(code[pc])
			pc++
			instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("op10:%d", val)})

		case 0x11: // sipush
			if pc+2 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated sipush at pc %d", startPC)
			}
			val := int16(binary.BigEndian.Uint16(code[pc : pc+2]))
			pc += 2
			instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("op11:%d", val)})

		case 0x12: // ldc (normalized with ldc_w)
			if pc+1 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated ldc at pc %d", startPC)
			}
			cpIdx := uint16(code[pc])
			pc++
			sym, err := cf.resolveSymbolicCP(cpIdx, bsms, 0)
			if err != nil {
				return nil, nil, err
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: "ldc:" + sym})

		case 0x13: // ldc_w (normalized with ldc)
			if pc+2 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated ldc_w at pc %d", startPC)
			}
			cpIdx := binary.BigEndian.Uint16(code[pc : pc+2])
			pc += 2
			sym, err := cf.resolveSymbolicCP(cpIdx, bsms, 0)
			if err != nil {
				return nil, nil, err
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: "ldc:" + sym})

		case 0x14, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xbb, 0xbd, 0xc0, 0xc1:
			if pc+2 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated cp opcode 0x%02x at pc %d", op, startPC)
			}
			cpIdx := binary.BigEndian.Uint16(code[pc : pc+2])
			pc += 2
			sym, err := cf.resolveSymbolicCP(cpIdx, bsms, 0)
			if err != nil {
				return nil, nil, err
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("op%02x:%s", op, sym)})

		case 0x15, 0x16, 0x17, 0x18, 0x19, 0x36, 0x37, 0x38, 0x39, 0x3a, 0xa9, 0xbc:
			if pc+1 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated 1-byte opcode 0x%02x at pc %d", op, startPC)
			}
			operand := code[pc]
			pc++
			instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("op%02x:%d", op, operand)})

		case 0x84: // iinc
			if pc+2 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated iinc at pc %d", startPC)
			}
			idx := code[pc]
			delta := int8(code[pc+1])
			pc += 2
			instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("iinc:%d:%d", idx, delta)})

		case 0x99, 0x9a, 0x9b, 0x9c, 0x9d, 0x9e, 0x9f, 0xa0, 0xa1, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7, 0xa8, 0xc6, 0xc7:
			if pc+2 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated branch opcode 0x%02x at pc %d", op, startPC)
			}
			off := int(int16(binary.BigEndian.Uint16(code[pc : pc+2])))
			pc += 2
			label := fmt.Sprintf("op%02x", op)
			switch op {
			case 0xa7:
				label = "goto"
			case 0xa8:
				label = "jsr"
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: label, branchPC: startPC + off, hasBranch: true})

		case 0xc8, 0xc9: // goto_w, jsr_w
			if pc+4 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated wide branch opcode 0x%02x at pc %d", op, startPC)
			}
			off := int(int32(binary.BigEndian.Uint32(code[pc : pc+4])))
			pc += 4
			label := "goto"
			if op == 0xc9 {
				label = "jsr"
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: label, branchPC: startPC + off, hasBranch: true})

		case 0xaa: // tableswitch
			pad := (4 - (pc % 4)) % 4
			pc += pad
			if pc+12 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated tableswitch at pc %d", startPC)
			}
			defOff := int(int32(binary.BigEndian.Uint32(code[pc : pc+4])))
			low := int32(binary.BigEndian.Uint32(code[pc+4 : pc+8]))
			high := int32(binary.BigEndian.Uint32(code[pc+8 : pc+12]))
			pc += 12
			if high < low {
				return nil, nil, fmt.Errorf("javaclass: invalid tableswitch bounds %d..%d at pc %d", low, high, startPC)
			}
			count := int64(high) - int64(low) + 1
			if count > int64((len(code)-pc)/4) {
				return nil, nil, fmt.Errorf("javaclass: truncated tableswitch offsets at pc %d", startPC)
			}
			targets := make([]int, int(count))
			for i := range targets {
				off := int(int32(binary.BigEndian.Uint32(code[pc : pc+4])))
				pc += 4
				targets[i] = startPC + off
			}
			instrs = append(instrs, rawInstruction{
				pc:        startPC,
				isSwitch:  true,
				switchDef: startPC + defOff,
				low:       low,
				high:      high,
				switchPCs: targets,
			})

		case 0xab: // lookupswitch
			pad := (4 - (pc % 4)) % 4
			pc += pad
			if pc+8 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated lookupswitch at pc %d", startPC)
			}
			defOff := int(int32(binary.BigEndian.Uint32(code[pc : pc+4])))
			npairs := int32(binary.BigEndian.Uint32(code[pc+4 : pc+8]))
			pc += 8
			if npairs < 0 || int64(npairs) > int64((len(code)-pc)/8) {
				return nil, nil, fmt.Errorf("javaclass: invalid lookupswitch pairs %d at pc %d", npairs, startPC)
			}
			keys := make([]int32, int(npairs))
			targets := make([]int, int(npairs))
			for i := range int(npairs) {
				keys[i] = int32(binary.BigEndian.Uint32(code[pc : pc+4]))
				off := int(int32(binary.BigEndian.Uint32(code[pc+4 : pc+8])))
				pc += 8
				targets[i] = startPC + off
			}
			instrs = append(instrs, rawInstruction{
				pc:        startPC,
				isSwitch:  true,
				isLookup:  true,
				switchDef: startPC + defOff,
				switchKey: keys,
				switchPCs: targets,
			})

		case 0xb9: // invokeinterface
			if pc+4 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated invokeinterface at pc %d", startPC)
			}
			cpIdx := binary.BigEndian.Uint16(code[pc : pc+2])
			count := code[pc+2]
			pc += 4
			sym, err := cf.resolveSymbolicCP(cpIdx, bsms, 0)
			if err != nil {
				return nil, nil, err
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("opb9:%s:%d", sym, count)})

		case 0xba: // invokedynamic
			if pc+4 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated invokedynamic at pc %d", startPC)
			}
			cpIdx := binary.BigEndian.Uint16(code[pc : pc+2])
			pc += 4
			sym, err := cf.resolveSymbolicCP(cpIdx, bsms, 0)
			if err != nil {
				return nil, nil, err
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: "opba:" + sym})

		case 0xc4: // wide
			if pc+1 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated wide at pc %d", startPC)
			}
			sub := code[pc]
			pc++
			if sub == 0x84 {
				if pc+4 > len(code) {
					return nil, nil, fmt.Errorf("javaclass: truncated wide iinc at pc %d", startPC)
				}
				idx := binary.BigEndian.Uint16(code[pc : pc+2])
				delta := int16(binary.BigEndian.Uint16(code[pc+2 : pc+4]))
				pc += 4
				instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("iinc:%d:%d", idx, delta)})
			} else {
				if pc+2 > len(code) {
					return nil, nil, fmt.Errorf("javaclass: truncated wide op 0x%02x at pc %d", sub, startPC)
				}
				idx := binary.BigEndian.Uint16(code[pc : pc+2])
				pc += 2
				instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("op%02x:%d", sub, idx)})
			}

		case 0xc5: // multianewarray
			if pc+3 > len(code) {
				return nil, nil, fmt.Errorf("javaclass: truncated multianewarray at pc %d", startPC)
			}
			cpIdx := binary.BigEndian.Uint16(code[pc : pc+2])
			dims := code[pc+2]
			pc += 3
			sym, err := cf.resolveSymbolicCP(cpIdx, bsms, 0)
			if err != nil {
				return nil, nil, err
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("opc5:%s:%d", sym, dims)})

		default:
			if op > 0xc9 {
				return nil, nil, fmt.Errorf("javaclass: unsupported opcode 0x%02x at pc %d", op, startPC)
			}
			instrs = append(instrs, rawInstruction{pc: startPC, text: fmt.Sprintf("op%02x", op)})
		}
	}
	pcToIdx[len(code)] = len(instrs)
	return instrs, pcToIdx, nil
}

func equalCanonicalClass(a, b *canonicalClass) bool {
	if a.minorVersion != b.minorVersion ||
		a.majorVersion != b.majorVersion ||
		a.accessFlags != b.accessFlags ||
		a.thisClass != b.thisClass ||
		a.superClass != b.superClass ||
		!slices.Equal(a.interfaces, b.interfaces) ||
		!slices.Equal(a.fields, b.fields) ||
		len(a.methods) != len(b.methods) {
		return false
	}
	for i := range a.methods {
		ma, mb := a.methods[i], b.methods[i]
		if ma.name != mb.name ||
			ma.descriptor != mb.descriptor ||
			ma.accessFlags != mb.accessFlags ||
			ma.hasCode != mb.hasCode ||
			!slices.Equal(ma.instructions, mb.instructions) ||
			!slices.Equal(ma.exceptionTable, mb.exceptionTable) ||
			!slices.Equal(ma.thrownExceptions, mb.thrownExceptions) {
			return false
		}
	}
	return true
}
