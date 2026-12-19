package ntlv

import (
	"bytes"
	"reflect"
	"testing"
)

func FuzzNTLVDecode(f *testing.F) {
	seeds := []any{
		nil,
		true,
		false,
		int32(0),
		int32(-1),
		int64(1 << 40),
		"",
		"hello\x00world",
		[]byte{0x00, 0x01, 0xff},
		[]any{nil, true, int32(7), "a", []byte("b")},
		map[string]any{
			"ok":     true,
			"count":  int32(42),
			"nested": map[string]any{"list": []any{"x", []byte{1, 2, 3}}},
		},
	}
	for _, seed := range seeds {
		if raw, err := Encode(seed); err == nil {
			f.Add(raw)
		}
	}
	f.Add([]byte{})
	f.Add([]byte{TagMap, 0xff, 0xff, 0xff, 0xff})
	f.Add([]byte{TagList, 0x00, 0x00, 0x00, 0x01, TagBool, 0x02})
	f.Add([]byte{0x99})

	f.Fuzz(func(t *testing.T, raw []byte) {
		val, err := Decode(raw)
		if err != nil {
			_, _ = DecodeMap(raw)
			return
		}

		reencoded, err := Encode(val)
		if err != nil {
			t.Fatalf("Encode(Decode(raw)) failed: %v", err)
		}
		roundTripped, err := Decode(reencoded)
		if err != nil {
			t.Fatalf("Decode(Encode(Decode(raw))) failed: %v", err)
		}
		if !reflect.DeepEqual(val, roundTripped) {
			t.Fatalf("NTLV round-trip mismatch:\n first:  %#v\n second: %#v", val, roundTripped)
		}

		reencodedAgain, err := Encode(roundTripped)
		if err != nil {
			t.Fatalf("second Encode failed: %v", err)
		}
		if !bytes.Equal(reencoded, reencodedAgain) {
			t.Fatalf("NTLV canonical encoding is non-deterministic")
		}

		if _, isMap := val.(map[string]any); isMap {
			if m, err := DecodeMap(reencoded); err != nil || !reflect.DeepEqual(m, val) {
				t.Fatalf("DecodeMap mismatch: err=%v val=%#v", err, m)
			}
		} else if _, err := DecodeMap(reencoded); err == nil {
			t.Fatalf("DecodeMap accepted non-map value %T", val)
		}
	})
}

func FuzzNTLVRoundTrip(f *testing.F) {
	f.Add("k1", "val", []byte("bin"), int64(1234567890123), true)
	f.Add("", "\x00\xff", []byte{}, int64(-1), false)

	f.Fuzz(func(t *testing.T, key, strVal string, binVal []byte, num int64, flag bool) {
		if len(key) > maxKeyLen {
			key = key[:maxKeyLen]
		}
		input := map[string]any{
			key:       strVal,
			"bytes":   binVal,
			"num":     num,
			"flag":    flag,
			"null":    nil,
			"nested":  map[string]any{"items": []any{strVal, flag, binVal}},
			"empty":   []any{},
			"empty_m": map[string]any{},
		}

		encoded, err := EncodeMap(input)
		if err != nil {
			t.Fatalf("EncodeMap failed: %v", err)
		}
		decoded, err := DecodeMap(encoded)
		if err != nil {
			t.Fatalf("DecodeMap failed: %v", err)
		}
		if !reflect.DeepEqual(input, decoded) {
			t.Fatalf("EncodeMap/DecodeMap mismatch:\n want: %#v\n got:  %#v", input, decoded)
		}
	})
}
