package javaclass

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"regexp"
	"strings"
)

const (
	classMagic                = 0xCAFEBABE
	cpTagUtf8                 = 1
	cpTagInteger              = 3
	cpTagFloat                = 4
	cpTagLong                 = 5
	cpTagDouble               = 6
	cpTagClass                = 7
	cpTagString               = 8
	cpTagFieldref             = 9
	cpTagMethodref            = 10
	cpTagInterfaceMethodref   = 11
	cpTagNameAndType          = 12
	cpTagMethodHandle         = 15
	cpTagMethodType           = 16
	cpTagDynamic              = 17
	cpTagInvokeDynamic        = 18
	cpTagModule               = 19
	cpTagPackage              = 20
	maxConstantPoolEntryCount = 0xFFFF
)

var reJavaFQCN = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(\.[A-Za-z_$][A-Za-z0-9_$]*)*$`)

type cpEntry struct {
	tag  byte
	raw  []byte
	utf8 string
	u1   uint16
	u2   uint16
}

type classFieldOrMethod struct {
	accessFlags     uint16
	nameIndex       uint16
	descriptorIndex uint16
	attributes      []classAttribute
}

type classAttribute struct {
	nameIndex uint16
	info      []byte
}

type parsedClass struct {
	minorVersion uint16
	majorVersion uint16
	pool         []cpEntry
	accessFlags  uint16
	thisClass    uint16
	superClass   uint16
	interfaces   []uint16
	fields       []classFieldOrMethod
	methods      []classFieldOrMethod
	attributes   []classAttribute
}

func validateTargetFQCN(fqcn string) (string, error) {
	trimmed := strings.TrimSpace(fqcn)
	if !reJavaFQCN.MatchString(trimmed) {
		return "", fmt.Errorf("javaclass: invalid target FQCN %q", fqcn)
	}
	if strings.HasPrefix(trimmed, "java.") {
		return "", fmt.Errorf("javaclass: target FQCN must not use prohibited java.* package: %q", trimmed)
	}
	return trimmed, nil
}

func ReadClassVersion(classBytes []byte) (major, minor uint16, err error) {
	if len(classBytes) < 8 {
		return 0, 0, fmt.Errorf("javaclass: unexpected EOF")
	}
	if binary.BigEndian.Uint32(classBytes[0:4]) != classMagic {
		return 0, 0, fmt.Errorf("javaclass: invalid magic 0x%08x", binary.BigEndian.Uint32(classBytes[0:4]))
	}
	minor = binary.BigEndian.Uint16(classBytes[4:6])
	major = binary.BigEndian.Uint16(classBytes[6:8])
	return major, minor, nil
}

func ReadClassName(classBytes []byte) (string, error) {
	cf, err := parseClassFile(classBytes)
	if err != nil {
		return "", err
	}
	internal, err := cf.resolveClassInternalName(cf.thisClass)
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(internal, "/", "."), nil
}

func RandomizeClassName(classBytes []byte, suffix string) ([]byte, string, error) {
	fqcn, err := SampleClassName(suffix)
	if err != nil {
		return nil, "", err
	}
	renamed, err := RenameClass(classBytes, fqcn)
	if err != nil {
		return nil, "", err
	}
	return renamed, fqcn, nil
}

func RenameClass(classBytes []byte, targetFQCN string) ([]byte, error) {
	fqcn, err := validateTargetFQCN(targetFQCN)
	if err != nil {
		return nil, err
	}
	cf, err := parseClassFile(classBytes)
	if err != nil {
		return nil, err
	}
	oldInternal, err := cf.resolveClassInternalName(cf.thisClass)
	if err != nil {
		return nil, err
	}
	newInternal := strings.ReplaceAll(fqcn, ".", "/")
	if oldInternal == newInternal {
		out := make([]byte, len(classBytes))
		copy(out, classBytes)
		return out, nil
	}

	// Track utf8 entries referenced by CONSTANT_String so string literals are never mutated in place.
	stringUtf8 := make(map[uint16]bool)
	for i := 1; i < len(cf.pool); i++ {
		if cf.pool[i].tag == cpTagString {
			stringUtf8[cf.pool[i].u1] = true
		}
	}

	// Track utf8 entries rewritten in place vs needing an appended copy when shared across roles.
	inPlaceTarget := make(map[uint16]string)
	appendedUtf8 := make(map[string]uint16)

	rewriteUtf8Index := func(idx uint16, mapped string) (uint16, error) {
		if int(idx) <= 0 || int(idx) >= len(cf.pool) || cf.pool[idx].tag != cpTagUtf8 {
			return 0, fmt.Errorf("javaclass: invalid utf8 constant pool index %d", idx)
		}
		if cf.pool[idx].utf8 == mapped {
			return idx, nil
		}
		if !stringUtf8[idx] {
			prev, already := inPlaceTarget[idx]
			if !already || prev == mapped {
				inPlaceTarget[idx] = mapped
				return idx, nil
			}
		}
		if existing, ok := appendedUtf8[mapped]; ok {
			return existing, nil
		}
		if len(cf.pool) >= maxConstantPoolEntryCount {
			return 0, fmt.Errorf("javaclass: constant pool overflow while renaming %q to %q", oldInternal, newInternal)
		}
		newIdx := uint16(len(cf.pool))
		cf.pool = append(cf.pool, cpEntry{tag: cpTagUtf8, utf8: mapped})
		appendedUtf8[mapped] = newIdx
		return newIdx, nil
	}

	poolCount := len(cf.pool)
	for i := 1; i < poolCount; i++ {
		switch cf.pool[i].tag {
		case cpTagClass:
			u1 := cf.pool[i].u1
			orig, err := cf.utf8At(u1)
			if err != nil {
				return nil, err
			}
			mapped := remapClassEntry(orig, oldInternal, newInternal)
			if mapped != orig {
				newIdx, err := rewriteUtf8Index(u1, mapped)
				if err != nil {
					return nil, err
				}
				cf.pool[i].u1 = newIdx
			}
		case cpTagNameAndType:
			u2 := cf.pool[i].u2
			orig, err := cf.utf8At(u2)
			if err != nil {
				return nil, err
			}
			mapped := remapDescriptor(orig, oldInternal, newInternal)
			if mapped != orig {
				newIdx, err := rewriteUtf8Index(u2, mapped)
				if err != nil {
					return nil, err
				}
				cf.pool[i].u2 = newIdx
			}
		case cpTagMethodType:
			u1 := cf.pool[i].u1
			orig, err := cf.utf8At(u1)
			if err != nil {
				return nil, err
			}
			mapped := remapDescriptor(orig, oldInternal, newInternal)
			if mapped != orig {
				newIdx, err := rewriteUtf8Index(u1, mapped)
				if err != nil {
					return nil, err
				}
				cf.pool[i].u1 = newIdx
			}
		}
	}

	var rewriteAttrs func(attrs []classAttribute) error
	rewriteAttrs = func(attrs []classAttribute) error {
		for i := range attrs {
			name, err := cf.utf8At(attrs[i].nameIndex)
			if err != nil {
				return err
			}
			switch name {
			case "Signature":
				if len(attrs[i].info) == 2 {
					sigIdx := binary.BigEndian.Uint16(attrs[i].info)
					orig, err := cf.utf8At(sigIdx)
					if err != nil {
						return err
					}
					mapped := remapSignature(orig, oldInternal, newInternal)
					if mapped != orig {
						newIdx, err := rewriteUtf8Index(sigIdx, mapped)
						if err != nil {
							return err
						}
						infoCopy := make([]byte, 2)
						binary.BigEndian.PutUint16(infoCopy, newIdx)
						attrs[i].info = infoCopy
					}
				}
			case "Record":
				updated, err := rewriteRecordAttr(attrs[i].info, cf, oldInternal, newInternal, rewriteUtf8Index, rewriteAttrs)
				if err != nil {
					return err
				}
				if updated != nil {
					attrs[i].info = updated
				}
			case "Code":
				updated, err := rewriteCodeAttr(attrs[i].info, cf, oldInternal, newInternal, rewriteUtf8Index)
				if err != nil {
					return err
				}
				if updated != nil {
					attrs[i].info = updated
				}
			}
		}
		return nil
	}

	rewriteMembers := func(members []classFieldOrMethod) error {
		for i := range members {
			orig, err := cf.utf8At(members[i].descriptorIndex)
			if err != nil {
				return err
			}
			mapped := remapDescriptor(orig, oldInternal, newInternal)
			if mapped != orig {
				newIdx, err := rewriteUtf8Index(members[i].descriptorIndex, mapped)
				if err != nil {
					return err
				}
				members[i].descriptorIndex = newIdx
			}
			if err := rewriteAttrs(members[i].attributes); err != nil {
				return err
			}
		}
		return nil
	}

	if err := rewriteMembers(cf.fields); err != nil {
		return nil, err
	}
	if err := rewriteMembers(cf.methods); err != nil {
		return nil, err
	}
	if err := rewriteAttrs(cf.attributes); err != nil {
		return nil, err
	}

	for idx, mapped := range inPlaceTarget {
		cf.pool[idx].utf8 = mapped
	}

	return cf.encode()
}

func rewriteRecordAttr(
	info []byte,
	cf *parsedClass,
	oldInternal, newInternal string,
	rewriteUtf8 func(uint16, string) (uint16, error),
	rewriteAttrs func([]classAttribute) error,
) ([]byte, error) {
	r := &classReader{data: info}
	compCount, err := r.u2()
	if err != nil {
		return nil, err
	}
	type recComp struct {
		nameIdx uint16
		descIdx uint16
		attrs   []classAttribute
	}
	comps := make([]recComp, compCount)
	for i := range comps {
		ni, err := r.u2()
		if err != nil {
			return nil, err
		}
		di, err := r.u2()
		if err != nil {
			return nil, err
		}
		ac, err := r.u2()
		if err != nil {
			return nil, err
		}
		attrs := make([]classAttribute, ac)
		for j := range attrs {
			ani, err := r.u2()
			if err != nil {
				return nil, err
			}
			alen, err := r.u4()
			if err != nil {
				return nil, err
			}
			adata, err := r.slice(int(alen))
			if err != nil {
				return nil, err
			}
			attrs[j] = classAttribute{nameIndex: ani, info: adata}
		}
		origDesc, err := cf.utf8At(di)
		if err != nil {
			return nil, err
		}
		mappedDesc := remapDescriptor(origDesc, oldInternal, newInternal)
		if mappedDesc != origDesc {
			di, err = rewriteUtf8(di, mappedDesc)
			if err != nil {
				return nil, err
			}
		}
		if err := rewriteAttrs(attrs); err != nil {
			return nil, err
		}
		comps[i] = recComp{nameIdx: ni, descIdx: di, attrs: attrs}
	}
	if r.pos != len(info) {
		return nil, fmt.Errorf("javaclass: trailing bytes in Record attribute")
	}
	var out bytes.Buffer
	var tmp2 [2]byte
	var tmp4 [4]byte
	binary.BigEndian.PutUint16(tmp2[:], compCount)
	out.Write(tmp2[:])
	for _, c := range comps {
		binary.BigEndian.PutUint16(tmp2[:], c.nameIdx)
		out.Write(tmp2[:])
		binary.BigEndian.PutUint16(tmp2[:], c.descIdx)
		out.Write(tmp2[:])
		binary.BigEndian.PutUint16(tmp2[:], uint16(len(c.attrs)))
		out.Write(tmp2[:])
		for _, a := range c.attrs {
			binary.BigEndian.PutUint16(tmp2[:], a.nameIndex)
			out.Write(tmp2[:])
			binary.BigEndian.PutUint32(tmp4[:], uint32(len(a.info)))
			out.Write(tmp4[:])
			out.Write(a.info)
		}
	}
	return out.Bytes(), nil
}

func rewriteCodeAttr(
	info []byte,
	cf *parsedClass,
	oldInternal, newInternal string,
	rewriteUtf8 func(uint16, string) (uint16, error),
) ([]byte, error) {
	if len(info) < 10 {
		return nil, nil
	}
	r := &classReader{data: info}
	if _, err := r.slice(4); err != nil { // max_stack, max_locals
		return nil, nil //nolint:nilerr // malformed Code attribute preserves unrewritten table
	}
	codeLen, err := r.u4()
	if err != nil {
		return nil, nil //nolint:nilerr // malformed Code attribute preserves unrewritten table
	}
	if _, err := r.slice(int(codeLen)); err != nil {
		return nil, nil //nolint:nilerr // malformed Code attribute preserves unrewritten table
	}
	excCount, err := r.u2()
	if err != nil {
		return nil, nil //nolint:nilerr // malformed Code attribute preserves unrewritten table
	}
	if _, err := r.slice(int(excCount) * 8); err != nil {
		return nil, nil //nolint:nilerr // malformed Code attribute preserves unrewritten table
	}
	attrOffset := r.pos
	attrCount, err := r.u2()
	if err != nil {
		return nil, nil //nolint:nilerr // malformed Code attribute preserves unrewritten table
	}
	attrs := make([]classAttribute, attrCount)
	changed := false
	for i := range attrs {
		ani, err := r.u2()
		if err != nil {
			return nil, nil //nolint:nilerr // malformed sub-attribute preserves unrewritten table
		}
		alen, err := r.u4()
		if err != nil {
			return nil, nil //nolint:nilerr // malformed sub-attribute preserves unrewritten table
		}
		adata, err := r.slice(int(alen))
		if err != nil {
			return nil, nil //nolint:nilerr // malformed sub-attribute preserves unrewritten table
		}
		aname, err := cf.utf8At(ani)
		if err != nil {
			return nil, err
		}
		if (aname == "LocalVariableTable" || aname == "LocalVariableTypeTable") && len(adata) >= 2 {
			count := int(binary.BigEndian.Uint16(adata[0:2]))
			if 2+count*10 == len(adata) {
				copied := make([]byte, len(adata))
				copy(copied, adata)
				for j := range count {
					descPos := 2 + j*10 + 6
					idx := binary.BigEndian.Uint16(copied[descPos : descPos+2])
					orig, err := cf.utf8At(idx)
					if err != nil {
						return nil, err
					}
					var mapped string
					if aname == "LocalVariableTypeTable" {
						mapped = remapSignature(orig, oldInternal, newInternal)
					} else {
						mapped = remapDescriptor(orig, oldInternal, newInternal)
					}
					if mapped != orig {
						newIdx, err := rewriteUtf8(idx, mapped)
						if err != nil {
							return nil, err
						}
						binary.BigEndian.PutUint16(copied[descPos:descPos+2], newIdx)
						changed = true
					}
				}
				adata = copied
			}
		}
		attrs[i] = classAttribute{nameIndex: ani, info: adata}
	}
	if !changed {
		return nil, nil
	}
	var out bytes.Buffer
	out.Write(info[:attrOffset])
	var tmp2 [2]byte
	var tmp4 [4]byte
	binary.BigEndian.PutUint16(tmp2[:], attrCount)
	out.Write(tmp2[:])
	for _, a := range attrs {
		binary.BigEndian.PutUint16(tmp2[:], a.nameIndex)
		out.Write(tmp2[:])
		binary.BigEndian.PutUint32(tmp4[:], uint32(len(a.info)))
		out.Write(tmp4[:])
		out.Write(a.info)
	}
	return out.Bytes(), nil
}

func remapClassEntry(name, oldInternal, newInternal string) string {
	if name == oldInternal {
		return newInternal
	}
	if strings.HasPrefix(name, "[") {
		return remapDescriptor(name, oldInternal, newInternal)
	}
	return name
}

func remapDescriptor(desc, oldInternal, newInternal string) string {
	if !strings.Contains(desc, oldInternal) {
		return desc
	}
	var out strings.Builder
	out.Grow(len(desc) + len(newInternal))
	i := 0
	for i < len(desc) {
		if desc[i] == 'L' {
			semi := strings.IndexByte(desc[i+1:], ';')
			if semi >= 0 {
				cls := desc[i+1 : i+1+semi]
				out.WriteByte('L')
				if cls == oldInternal {
					out.WriteString(newInternal)
				} else {
					out.WriteString(cls)
				}
				out.WriteByte(';')
				i += semi + 2
				continue
			}
		}
		out.WriteByte(desc[i])
		i++
	}
	return out.String()
}

func remapSignature(sig, oldInternal, newInternal string) string {
	if !strings.Contains(sig, oldInternal) {
		return sig
	}
	var out strings.Builder
	out.Grow(len(sig) + len(newInternal))
	i := 0
	for i < len(sig) {
		if sig[i] == 'L' {
			end := i + 1
			for end < len(sig) && sig[end] != ';' && sig[end] != '<' && sig[end] != '.' {
				end++
			}
			if end < len(sig) {
				cls := sig[i+1 : end]
				out.WriteByte('L')
				if cls == oldInternal {
					out.WriteString(newInternal)
				} else {
					out.WriteString(cls)
				}
				out.WriteByte(sig[end])
				i = end + 1
				continue
			}
		}
		out.WriteByte(sig[i])
		i++
	}
	return out.String()
}

func (cf *parsedClass) utf8At(idx uint16) (string, error) {
	if int(idx) <= 0 || int(idx) >= len(cf.pool) || cf.pool[idx].tag != cpTagUtf8 {
		return "", fmt.Errorf("javaclass: constant pool index %d is not CONSTANT_Utf8", idx)
	}
	return cf.pool[idx].utf8, nil
}

func (cf *parsedClass) resolveClassInternalName(classIdx uint16) (string, error) {
	if int(classIdx) <= 0 || int(classIdx) >= len(cf.pool) || cf.pool[classIdx].tag != cpTagClass {
		return "", fmt.Errorf("javaclass: invalid this_class index %d", classIdx)
	}
	return cf.utf8At(cf.pool[classIdx].u1)
}

type classReader struct {
	data []byte
	pos  int
}

func (r *classReader) u1() (byte, error) {
	if r.pos+1 > len(r.data) {
		return 0, fmt.Errorf("javaclass: unexpected EOF")
	}
	v := r.data[r.pos]
	r.pos++
	return v, nil
}

func (r *classReader) u2() (uint16, error) {
	if r.pos+2 > len(r.data) {
		return 0, fmt.Errorf("javaclass: unexpected EOF")
	}
	v := binary.BigEndian.Uint16(r.data[r.pos : r.pos+2])
	r.pos += 2
	return v, nil
}

func (r *classReader) u4() (uint32, error) {
	if r.pos+4 > len(r.data) {
		return 0, fmt.Errorf("javaclass: unexpected EOF")
	}
	v := binary.BigEndian.Uint32(r.data[r.pos : r.pos+4])
	r.pos += 4
	return v, nil
}

func (r *classReader) slice(n int) ([]byte, error) {
	if n < 0 || r.pos+n > len(r.data) {
		return nil, fmt.Errorf("javaclass: unexpected EOF")
	}
	out := r.data[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func parseClassFile(data []byte) (*parsedClass, error) {
	r := &classReader{data: data}
	magic, err := r.u4()
	if err != nil {
		return nil, err
	}
	if magic != classMagic {
		return nil, fmt.Errorf("javaclass: invalid magic 0x%08x", magic)
	}
	minor, err := r.u2()
	if err != nil {
		return nil, err
	}
	major, err := r.u2()
	if err != nil {
		return nil, err
	}
	cpCount, err := r.u2()
	if err != nil {
		return nil, err
	}
	if cpCount < 1 {
		return nil, fmt.Errorf("javaclass: invalid constant_pool_count %d", cpCount)
	}

	pool := make([]cpEntry, cpCount)
	for i := 1; i < int(cpCount); i++ {
		tag, err := r.u1()
		if err != nil {
			return nil, err
		}
		entry := cpEntry{tag: tag}
		switch tag {
		case cpTagUtf8:
			n, err := r.u2()
			if err != nil {
				return nil, err
			}
			raw, err := r.slice(int(n))
			if err != nil {
				return nil, err
			}
			entry.utf8 = string(raw)
		case cpTagInteger, cpTagFloat:
			raw, err := r.slice(4)
			if err != nil {
				return nil, err
			}
			entry.raw = raw
		case cpTagLong, cpTagDouble:
			raw, err := r.slice(8)
			if err != nil {
				return nil, err
			}
			entry.raw = raw
			pool[i] = entry
			i++
			continue
		case cpTagClass, cpTagString, cpTagMethodType, cpTagModule, cpTagPackage:
			u1, err := r.u2()
			if err != nil {
				return nil, err
			}
			entry.u1 = u1
		case cpTagFieldref, cpTagMethodref, cpTagInterfaceMethodref, cpTagNameAndType, cpTagDynamic, cpTagInvokeDynamic:
			u1, err := r.u2()
			if err != nil {
				return nil, err
			}
			u2, err := r.u2()
			if err != nil {
				return nil, err
			}
			entry.u1 = u1
			entry.u2 = u2
		case cpTagMethodHandle:
			raw, err := r.slice(3)
			if err != nil {
				return nil, err
			}
			entry.raw = raw
		default:
			return nil, fmt.Errorf("javaclass: unsupported constant pool tag %d at index %d", tag, i)
		}
		pool[i] = entry
	}

	accessFlags, err := r.u2()
	if err != nil {
		return nil, err
	}
	thisClass, err := r.u2()
	if err != nil {
		return nil, err
	}
	superClass, err := r.u2()
	if err != nil {
		return nil, err
	}
	ifaceCount, err := r.u2()
	if err != nil {
		return nil, err
	}
	ifaces := make([]uint16, ifaceCount)
	for i := range ifaces {
		ifaces[i], err = r.u2()
		if err != nil {
			return nil, err
		}
	}

	readAttrs := func() ([]classAttribute, error) {
		count, err := r.u2()
		if err != nil {
			return nil, err
		}
		attrs := make([]classAttribute, count)
		for i := range attrs {
			nameIdx, err := r.u2()
			if err != nil {
				return nil, err
			}
			length, err := r.u4()
			if err != nil {
				return nil, err
			}
			info, err := r.slice(int(length))
			if err != nil {
				return nil, err
			}
			attrs[i] = classAttribute{nameIndex: nameIdx, info: info}
		}
		return attrs, nil
	}

	readMembers := func() ([]classFieldOrMethod, error) {
		count, err := r.u2()
		if err != nil {
			return nil, err
		}
		members := make([]classFieldOrMethod, count)
		for i := range members {
			af, err := r.u2()
			if err != nil {
				return nil, err
			}
			ni, err := r.u2()
			if err != nil {
				return nil, err
			}
			di, err := r.u2()
			if err != nil {
				return nil, err
			}
			attrs, err := readAttrs()
			if err != nil {
				return nil, err
			}
			members[i] = classFieldOrMethod{
				accessFlags:     af,
				nameIndex:       ni,
				descriptorIndex: di,
				attributes:      attrs,
			}
		}
		return members, nil
	}

	fields, err := readMembers()
	if err != nil {
		return nil, err
	}
	methods, err := readMembers()
	if err != nil {
		return nil, err
	}
	attrs, err := readAttrs()
	if err != nil {
		return nil, err
	}
	if r.pos != len(r.data) {
		return nil, fmt.Errorf("javaclass: trailing %d bytes after classfile end", len(r.data)-r.pos)
	}

	return &parsedClass{
		minorVersion: minor,
		majorVersion: major,
		pool:         pool,
		accessFlags:  accessFlags,
		thisClass:    thisClass,
		superClass:   superClass,
		interfaces:   ifaces,
		fields:       fields,
		methods:      methods,
		attributes:   attrs,
	}, nil
}

func (cf *parsedClass) encode() ([]byte, error) {
	if len(cf.pool) > maxConstantPoolEntryCount {
		return nil, fmt.Errorf("javaclass: constant_pool_count %d exceeds 65535", len(cf.pool))
	}
	var buf bytes.Buffer
	writeU2 := func(v uint16) {
		var tmp [2]byte
		binary.BigEndian.PutUint16(tmp[:], v)
		buf.Write(tmp[:])
	}
	writeU4 := func(v uint32) {
		var tmp [4]byte
		binary.BigEndian.PutUint32(tmp[:], v)
		buf.Write(tmp[:])
	}

	writeU4(classMagic)
	writeU2(cf.minorVersion)
	writeU2(cf.majorVersion)
	writeU2(uint16(len(cf.pool)))

	for i := 1; i < len(cf.pool); i++ {
		e := cf.pool[i]
		buf.WriteByte(e.tag)
		switch e.tag {
		case cpTagUtf8:
			if len(e.utf8) > 0xFFFF {
				return nil, fmt.Errorf("javaclass: utf8 constant exceeds 65535 bytes")
			}
			writeU2(uint16(len(e.utf8)))
			buf.WriteString(e.utf8)
		case cpTagInteger, cpTagFloat, cpTagMethodHandle:
			buf.Write(e.raw)
		case cpTagLong, cpTagDouble:
			buf.Write(e.raw)
			i++
		case cpTagClass, cpTagString, cpTagMethodType, cpTagModule, cpTagPackage:
			writeU2(e.u1)
		case cpTagFieldref, cpTagMethodref, cpTagInterfaceMethodref, cpTagNameAndType, cpTagDynamic, cpTagInvokeDynamic:
			writeU2(e.u1)
			writeU2(e.u2)
		default:
			return nil, fmt.Errorf("javaclass: unexpected constant pool tag %d at index %d", e.tag, i)
		}
	}

	writeU2(cf.accessFlags)
	writeU2(cf.thisClass)
	writeU2(cf.superClass)
	writeU2(uint16(len(cf.interfaces)))
	for _, iface := range cf.interfaces {
		writeU2(iface)
	}

	writeAttrs := func(attrs []classAttribute) {
		writeU2(uint16(len(attrs)))
		for _, a := range attrs {
			writeU2(a.nameIndex)
			writeU4(uint32(len(a.info)))
			buf.Write(a.info)
		}
	}
	writeMembers := func(members []classFieldOrMethod) {
		writeU2(uint16(len(members)))
		for _, m := range members {
			writeU2(m.accessFlags)
			writeU2(m.nameIndex)
			writeU2(m.descriptorIndex)
			writeAttrs(m.attributes)
		}
	}

	writeMembers(cf.fields)
	writeMembers(cf.methods)
	writeAttrs(cf.attributes)

	return buf.Bytes(), nil
}
