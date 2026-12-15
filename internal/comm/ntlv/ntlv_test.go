package ntlv

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"reflect"
	"testing"

	"noone/internal/comm/envelope"
)

func TestNTLVRoundTripAllTagsAndBoundaries(t *testing.T) {
	input := map[string]any{
		"a_null":    nil,
		"b_true":    true,
		"c_false":   false,
		"d_i32_min": int32(math.MinInt32),
		"e_i32_max": int32(math.MaxInt32),
		"f_i64_min": int64(math.MinInt64),
		"g_i64_max": int64(math.MaxInt64),
		"h_js_safe": int64(9007199254740991),
		"i_js_neg":  int64(-9007199254740991),
		"j_str":     "中文 UTF-8 字符串",
		"k_bytes":   []byte{0x00, 0x01, 0xfe, 0xff},
		"l_list":    []any{nil, true, int32(42), int64(1 << 40), "x", []byte{0x09}},
		"m_map": map[string]any{
			"inner": []any{
				map[string]any{"k": "v", "n": int32(7)},
			},
		},
	}

	b1, err := EncodeMap(input)
	if err != nil {
		t.Fatalf("EncodeMap: %v", err)
	}
	b2, err := EncodeMap(input)
	if err != nil {
		t.Fatalf("EncodeMap second pass: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatal("EncodeMap must be deterministic")
	}

	got, err := DecodeMap(b1)
	if err != nil {
		t.Fatalf("DecodeMap: %v", err)
	}
	if !reflect.DeepEqual(got, input) {
		t.Fatalf("round-trip mismatch:\ngot:  %#v\nwant: %#v", got, input)
	}

	// Verify typed accessors including string/bytes cross-extraction for PHP compatibility
	if s, ok := GetString(got, "k_bytes"); !ok || len(s) != 4 {
		t.Fatalf("GetString on bytes failed: %q %v", s, ok)
	}
	if raw, ok := GetBytes(got, "j_str"); !ok || string(raw) != "中文 UTF-8 字符串" {
		t.Fatalf("GetBytes on string failed: %q %v", raw, ok)
	}
	if v, ok := GetInt64(got, "e_i32_max"); !ok || v != math.MaxInt32 {
		t.Fatalf("GetInt64 on int32 failed: %d %v", v, ok)
	}
}

func TestNTLVDoSGuardrails(t *testing.T) {
	// 1. Depth exceeded (17 nested lists)
	depthRaw := make([]byte, 0, 18*5+1)
	for i := 0; i < MaxNTLVDepth+1; i++ {
		depthRaw = append(depthRaw, TagList, 0, 0, 0, 1)
	}
	depthRaw = append(depthRaw, TagNull)
	if _, err := Decode(depthRaw); !errors.Is(err, ErrDepthExceeded) {
		t.Fatalf("expected ErrDepthExceeded, got %v", err)
	}

	// 2. Exact MaxNTLVDepth (16) succeeds
	okDepth := make([]byte, 0, 17*5+1)
	for i := 0; i < MaxNTLVDepth; i++ {
		okDepth = append(okDepth, TagList, 0, 0, 0, 1)
	}
	okDepth = append(okDepth, TagNull)
	if _, err := Decode(okDepth); err != nil {
		t.Fatalf("depth %d should succeed, got %v", MaxNTLVDepth, err)
	}

	// 3. Declared length exceeds remaining bytes (String, Bytes, List, Map)
	overflowCases := [][]byte{
		{TagString, 0x00, 0x00, 0x10, 0x00, 'a'},
		{TagBytes, 0x7f, 0xff, 0xff, 0xff, 0x01},
		{TagList, 0x00, 0x00, 0x00, 0x05, TagNull, TagNull},
		{TagMap, 0x00, 0x00, 0x00, 0x02, 0x00, 0x01, 'a', TagNull},
	}
	for i, raw := range overflowCases {
		if _, err := Decode(raw); !errors.Is(err, ErrLengthOverflow) {
			t.Fatalf("overflow case %d: expected ErrLengthOverflow, got %v", i, err)
		}
	}

	// 4. MaxElements exceeded
	tooMany := make([]byte, 0, 5+MaxNTLVElements+1)
	tooMany = append(tooMany, TagList, 0x00, 0x00, byte((MaxNTLVElements>>8)&0xff), byte(MaxNTLVElements&0xff))
	for i := 0; i < MaxNTLVElements; i++ {
		tooMany = append(tooMany, TagNull)
	}
	// Root list (1) + MaxNTLVElements children = MaxNTLVElements + 1
	if _, err := Decode(tooMany); !errors.Is(err, ErrElementsLimit) {
		t.Fatalf("expected ErrElementsLimit, got %v", err)
	}

	// 5. Trailing bytes, invalid bool, non-map root
	if _, err := Decode([]byte{TagNull, TagNull}); !errors.Is(err, ErrTrailingBytes) {
		t.Fatalf("expected ErrTrailingBytes, got %v", err)
	}
	if _, err := Decode([]byte{TagBool, 0x02}); !errors.Is(err, ErrInvalidBool) {
		t.Fatalf("expected ErrInvalidBool, got %v", err)
	}
	if _, err := DecodeMap([]byte{TagList, 0, 0, 0, 0}); !errors.Is(err, ErrRootNotMap) {
		t.Fatalf("expected ErrRootNotMap, got %v", err)
	}
}

func TestGoldenVectorsSelfConsistent(t *testing.T) {
	v, keys, err := BuildGoldenVectors()
	if err != nil {
		t.Fatalf("BuildGoldenVectors: %v", err)
	}

	// Verify all NTLV golden payloads decode cleanly
	for name, hexStr := range map[string]string{
		"empty":     v.NTLV.EmptyMapHex,
		"all_tags":  v.NTLV.AllTagsHex,
		"int_bound": v.NTLV.IntBoundariesHex,
		"handshake": v.NTLV.NestedHandshakeHex,
	} {
		raw, err := hex.DecodeString(hexStr)
		if err != nil {
			t.Fatalf("decode hex %s: %v", name, err)
		}
		if _, err := DecodeMap(raw); err != nil {
			t.Fatalf("DecodeMap %s: %v", name, err)
		}
	}

	// Verify frames unpack and satisfy mode/length specs
	hsReq, _ := hex.DecodeString(v.Frames.HandshakeReqWireHex)
	hdr, plain, err := envelope.UnpackFrame(keys, hsReq, envelope.UnpackOptions{
		ExpectResponse: false,
		NowUnix:        v.Frames.TimestampUnix,
	})
	if err != nil || hdr.Mode != envelope.ModeHandshake {
		t.Fatalf("handshake req unpack failed: hdr=%+v err=%v", hdr, err)
	}
	if m, err := DecodeMap(plain); err != nil {
		t.Fatalf("handshake req ntlv: %v", err)
	} else if ver, ok := GetInt32(m, "ver"); !ok || ver != 2 {
		t.Fatalf("unexpected handshake ver: %v %v", ver, ok)
	}

	winWire, _ := hex.DecodeString(v.Frames.StreamWindowWireHex)
	if len(winWire) != 76 {
		t.Fatalf("StreamWindow frame size = %d, want 76", len(winWire))
	}
	kaWire, _ := hex.DecodeString(v.Frames.KeepaliveWireHex)
	if len(kaWire) != 72 {
		t.Fatalf("Keepalive frame size = %d, want 72", len(kaWire))
	}

	// Verify negative vectors fail as expected
	for _, neg := range []string{
		v.Negative.TamperedAADWireHex,
		v.Negative.TamperedCiphertextWireHex,
		v.Negative.TamperedTagWireHex,
	} {
		raw, _ := hex.DecodeString(neg)
		if _, _, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        v.Frames.TimestampUnix,
		}); !errors.Is(err, envelope.ErrAuthFailed) {
			t.Fatalf("expected ErrAuthFailed, got %v", err)
		}
	}
	depthBytes, _ := hex.DecodeString(v.Negative.NTLVDepthExceededHex)
	if _, err := Decode(depthBytes); !errors.Is(err, ErrDepthExceeded) {
		t.Fatalf("expected ErrDepthExceeded, got %v", err)
	}
	overflowBytes, _ := hex.DecodeString(v.Negative.NTLVLengthOverflowHex)
	if _, err := Decode(overflowBytes); !errors.Is(err, ErrLengthOverflow) {
		t.Fatalf("expected ErrLengthOverflow, got %v", err)
	}
}
