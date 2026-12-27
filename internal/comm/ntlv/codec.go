package ntlv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
)

const (
	TagNull   byte = 0x00
	TagBool   byte = 0x01
	TagInt32  byte = 0x02
	TagInt64  byte = 0x03
	TagString byte = 0x04
	TagBytes  byte = 0x05
	TagList   byte = 0x06
	TagMap    byte = 0x07
)

const (
	MaxNTLVDepth    = 16
	MaxNTLVElements = 16384
	maxKeyLen       = 65535
)

var (
	ErrTruncated       = errors.New("ntlv: unexpected end of buffer")
	ErrTrailingBytes   = errors.New("ntlv: trailing bytes after root value")
	ErrUnknownTag      = errors.New("ntlv: unknown type tag")
	ErrInvalidBool     = errors.New("ntlv: invalid bool byte")
	ErrDepthExceeded   = errors.New("ntlv: max nesting depth exceeded")
	ErrElementsLimit   = errors.New("ntlv: max element count exceeded")
	ErrLengthOverflow  = errors.New("ntlv: declared length exceeds remaining bytes")
	ErrRootNotMap      = errors.New("ntlv: root value must be map")
	ErrUnsupportedType = errors.New("ntlv: unsupported go type")
	ErrKeyTooLong      = errors.New("ntlv: map key exceeds 65535 bytes")
)

func Encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := &encoder{buf: &buf}
	if err := enc.writeValue(v, 0); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func EncodeMap(m map[string]any) ([]byte, error) {
	if m == nil {
		m = map[string]any{}
	}
	return Encode(m)
}

func Decode(raw []byte) (any, error) {
	dec := &decoder{data: raw}
	val, err := dec.readValue(0)
	if err != nil {
		return nil, err
	}
	if dec.off != len(dec.data) {
		return nil, ErrTrailingBytes
	}
	return val, nil
}

func DecodeMap(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, ErrTruncated
	}
	if raw[0] != TagMap {
		return nil, ErrRootNotMap
	}
	val, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	m, ok := val.(map[string]any)
	if !ok {
		return nil, ErrRootNotMap
	}
	return m, nil
}

type encoder struct {
	buf      *bytes.Buffer
	elements int
}

func (e *encoder) countElement() error {
	e.elements++
	if e.elements > MaxNTLVElements {
		return ErrElementsLimit
	}
	return nil
}

func (e *encoder) writeValue(v any, depth int) error {
	if depth > MaxNTLVDepth {
		return ErrDepthExceeded
	}
	if err := e.countElement(); err != nil {
		return err
	}

	switch x := v.(type) {
	case nil:
		e.buf.WriteByte(TagNull)
		return nil
	case bool:
		e.buf.WriteByte(TagBool)
		if x {
			e.buf.WriteByte(0x01)
		} else {
			e.buf.WriteByte(0x00)
		}
		return nil
	case int32:
		e.buf.WriteByte(TagInt32)
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(x))
		e.buf.Write(b[:])
		return nil
	case int64:
		e.buf.WriteByte(TagInt64)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(x))
		e.buf.Write(b[:])
		return nil
	case int:
		if x >= math.MinInt32 && x <= math.MaxInt32 {
			e.buf.WriteByte(TagInt32)
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], uint32(int32(x)))
			e.buf.Write(b[:])
			return nil
		}
		e.buf.WriteByte(TagInt64)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(int64(x)))
		e.buf.Write(b[:])
		return nil
	case uint32:
		if x <= math.MaxInt32 {
			e.buf.WriteByte(TagInt32)
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], x)
			e.buf.Write(b[:])
			return nil
		}
		e.buf.WriteByte(TagInt64)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(x))
		e.buf.Write(b[:])
		return nil
	case uint64:
		if x > math.MaxInt64 {
			return fmt.Errorf("%w: uint64 %d overflows int64", ErrUnsupportedType, x)
		}
		e.buf.WriteByte(TagInt64)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], x)
		e.buf.Write(b[:])
		return nil
	case string:
		e.buf.WriteByte(TagString)
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(x)))
		e.buf.Write(lenBuf[:])
		e.buf.WriteString(x)
		return nil
	case []byte:
		e.buf.WriteByte(TagBytes)
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(x)))
		e.buf.Write(lenBuf[:])
		e.buf.Write(x)
		return nil
	case []any:
		return e.writeList(x, depth)
	case []string:
		items := make([]any, len(x))
		for i, s := range x {
			items[i] = s
		}
		return e.writeList(items, depth)
	case map[string]any:
		return e.writeMap(x, depth)
	case map[string]string:
		m := make(map[string]any, len(x))
		for k, val := range x {
			m[k] = val
		}
		return e.writeMap(m, depth)
	default:
		return fmt.Errorf("%w: %T", ErrUnsupportedType, v)
	}
}

func (e *encoder) writeList(items []any, depth int) error {
	e.buf.WriteByte(TagList)
	var cntBuf [4]byte
	binary.BigEndian.PutUint32(cntBuf[:], uint32(len(items)))
	e.buf.Write(cntBuf[:])
	for _, item := range items {
		if err := e.writeValue(item, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (e *encoder) writeMap(m map[string]any, depth int) error {
	e.buf.WriteByte(TagMap)
	var cntBuf [4]byte
	binary.BigEndian.PutUint32(cntBuf[:], uint32(len(m)))
	e.buf.Write(cntBuf[:])

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var kLenBuf [2]byte
	for _, k := range keys {
		if len(k) > maxKeyLen {
			return ErrKeyTooLong
		}
		binary.BigEndian.PutUint16(kLenBuf[:], uint16(len(k)))
		e.buf.Write(kLenBuf[:])
		e.buf.WriteString(k)
		if err := e.writeValue(m[k], depth+1); err != nil {
			return err
		}
	}
	return nil
}

type decoder struct {
	data     []byte
	off      int
	elements int
}

func (d *decoder) remaining() int {
	return len(d.data) - d.off
}

func (d *decoder) readU16() (uint16, error) {
	if d.remaining() < 2 {
		return 0, ErrTruncated
	}
	v := binary.BigEndian.Uint16(d.data[d.off : d.off+2])
	d.off += 2
	return v, nil
}

func (d *decoder) readU32() (uint32, error) {
	if d.remaining() < 4 {
		return 0, ErrTruncated
	}
	v := binary.BigEndian.Uint32(d.data[d.off : d.off+4])
	d.off += 4
	return v, nil
}

func (d *decoder) readValue(depth int) (any, error) {
	if depth > MaxNTLVDepth {
		return nil, ErrDepthExceeded
	}
	d.elements++
	if d.elements > MaxNTLVElements {
		return nil, ErrElementsLimit
	}
	if d.remaining() < 1 {
		return nil, ErrTruncated
	}
	tag := d.data[d.off]
	d.off++

	switch tag {
	case TagNull:
		return nil, nil
	case TagBool:
		if d.remaining() < 1 {
			return nil, ErrTruncated
		}
		b := d.data[d.off]
		d.off++
		switch b {
		case 0x00:
			return false, nil
		case 0x01:
			return true, nil
		default:
			return nil, fmt.Errorf("%w: 0x%02x", ErrInvalidBool, b)
		}
	case TagInt32:
		u, err := d.readU32()
		if err != nil {
			return nil, err
		}
		return int32(u), nil
	case TagInt64:
		if d.remaining() < 8 {
			return nil, ErrTruncated
		}
		u := binary.BigEndian.Uint64(d.data[d.off : d.off+8])
		d.off += 8
		return int64(u), nil
	case TagString:
		n, err := d.readU32()
		if err != nil {
			return nil, err
		}
		if uint64(n) > uint64(d.remaining()) {
			return nil, ErrLengthOverflow
		}
		s := string(d.data[d.off : d.off+int(n)])
		d.off += int(n)
		return s, nil
	case TagBytes:
		n, err := d.readU32()
		if err != nil {
			return nil, err
		}
		if uint64(n) > uint64(d.remaining()) {
			return nil, ErrLengthOverflow
		}
		out := make([]byte, int(n))
		copy(out, d.data[d.off:d.off+int(n)])
		d.off += int(n)
		return out, nil
	case TagList:
		cnt, err := d.readU32()
		if err != nil {
			return nil, err
		}
		if uint64(cnt) > uint64(d.remaining()) {
			return nil, ErrLengthOverflow
		}
		items := make([]any, int(cnt))
		for i := 0; i < int(cnt); i++ {
			v, err := d.readValue(depth + 1)
			if err != nil {
				return nil, err
			}
			items[i] = v
		}
		return items, nil
	case TagMap:
		cnt, err := d.readU32()
		if err != nil {
			return nil, err
		}
		// Each map entry requires at least 2 bytes for key length + 1 byte for value tag.
		if uint64(cnt)*3 > uint64(d.remaining()) {
			return nil, ErrLengthOverflow
		}
		m := make(map[string]any, int(cnt))
		for i := 0; i < int(cnt); i++ {
			kLen, err := d.readU16()
			if err != nil {
				return nil, err
			}
			if int(kLen) > d.remaining() {
				return nil, ErrLengthOverflow
			}
			key := string(d.data[d.off : d.off+int(kLen)])
			d.off += int(kLen)
			val, err := d.readValue(depth + 1)
			if err != nil {
				return nil, err
			}
			m[key] = val
		}
		return m, nil
	default:
		return nil, fmt.Errorf("%w: 0x%02x", ErrUnknownTag, tag)
	}
}
