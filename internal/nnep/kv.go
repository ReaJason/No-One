package nnep

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
)

var (
	ErrKVKeyTooLong = errors.New("nnep: kv key exceeds 65535 bytes")
	ErrKVTruncated  = errors.New("nnep: truncated kv payload")
)

// EncodeKV serializes a flat map[string][]byte into repeated [u16 keyLen][key][u32 valLen][val] entries.
// Keys are sorted lexicographically so encoding is deterministic.
func EncodeKV(m map[string][]byte) ([]byte, error) {
	keys := make([]string, 0, len(m))
	total := 0
	for k, v := range m {
		if len(k) > 0xffff {
			return nil, ErrKVKeyTooLong
		}
		keys = append(keys, k)
		total += 2 + len(k) + 4 + len(v)
	}
	sort.Strings(keys)

	out := make([]byte, total)
	off := 0
	for _, k := range keys {
		v := m[k]
		binary.BigEndian.PutUint16(out[off:off+2], uint16(len(k)))
		off += 2
		copy(out[off:off+len(k)], k)
		off += len(k)
		binary.BigEndian.PutUint32(out[off:off+4], uint32(len(v)))
		off += 4
		copy(out[off:off+len(v)], v)
		off += len(v)
	}
	return out, nil
}

// DecodeKV parses a flat KV binary payload into map[string][]byte.
func DecodeKV(data []byte) (map[string][]byte, error) {
	out := make(map[string][]byte)
	off := 0
	for off < len(data) {
		if len(data)-off < 2 {
			return nil, ErrKVTruncated
		}
		kLen := int(binary.BigEndian.Uint16(data[off : off+2]))
		off += 2
		if len(data)-off < kLen+4 {
			return nil, ErrKVTruncated
		}
		key := string(data[off : off+kLen])
		off += kLen
		vLen := int(binary.BigEndian.Uint32(data[off : off+4]))
		off += 4
		if vLen < 0 || len(data)-off < vLen {
			return nil, fmt.Errorf("%w: val length %d exceeds remaining %d", ErrKVTruncated, vLen, len(data)-off)
		}
		val := make([]byte, vLen)
		copy(val, data[off:off+vLen])
		off += vLen
		out[key] = val
	}
	return out, nil
}
