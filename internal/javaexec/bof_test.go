package javaexec

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"testing"
)

func TestPackBOFArgsBinaryLayout(t *testing.T) {
	packed, err := PackBOFArgs([]BOFArg{
		{Type: "i", Value: "42"},
		{Type: "s", Value: "-7"},
		{Type: "z", Value: "whoami"},
		{Type: "Z", Value: "C:\\Windows"},
		{Type: "b", Value: base64.StdEncoding.EncodeToString([]byte{0xDE, 0xAD, 0xBE, 0xEF})},
	})
	if err != nil {
		t.Fatalf("PackBOFArgs: %v", err)
	}
	if len(packed) < 4 {
		t.Fatalf("packed buffer too short: %d", len(packed))
	}
	bodyLen := binary.LittleEndian.Uint32(packed[0:4])
	if int(bodyLen) != len(packed)-4 {
		t.Fatalf("header total length = %d, want %d", bodyLen, len(packed)-4)
	}
	pos := 4

	// "i": 42 (int32 LE)
	if got := int32(binary.LittleEndian.Uint32(packed[pos : pos+4])); got != 42 {
		t.Fatalf("int32 = %d, want 42", got)
	}
	pos += 4

	// "s": -7 (int16 LE)
	if got := int16(binary.LittleEndian.Uint16(packed[pos : pos+2])); got != -7 {
		t.Fatalf("int16 = %d, want -7", got)
	}
	pos += 2

	// "z": "whoami\x00"
	zLen := binary.LittleEndian.Uint32(packed[pos : pos+4])
	pos += 4
	if zLen != 7 || string(packed[pos:pos+7]) != "whoami\x00" {
		t.Fatalf("ansi string = (%d, %q), want (7, whoami\\x00)", zLen, packed[pos:pos+int(zLen)])
	}
	pos += int(zLen)

	// "Z": "C:\Windows\x00" in UTF-16LE
	wLen := binary.LittleEndian.Uint32(packed[pos : pos+4])
	pos += 4
	wantWide := []byte{
		'C', 0, ':', 0, '\\', 0, 'W', 0, 'i', 0, 'n', 0, 'd', 0, 'o', 0, 'w', 0, 's', 0, 0, 0,
	}
	if int(wLen) != len(wantWide) || !bytes.Equal(packed[pos:pos+int(wLen)], wantWide) {
		t.Fatalf("wide string = (%d, %x), want (%d, %x)", wLen, packed[pos:pos+int(wLen)], len(wantWide), wantWide)
	}
	pos += int(wLen)

	// "b": 4 bytes
	bLen := binary.LittleEndian.Uint32(packed[pos : pos+4])
	pos += 4
	if bLen != 4 || !bytes.Equal(packed[pos:pos+4], []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Fatalf("binary arg = (%d, %x)", bLen, packed[pos:pos+4])
	}
	pos += 4
	if pos != len(packed) {
		t.Fatalf("trailing bytes: pos=%d len=%d", pos, len(packed))
	}
}

func TestPackBOFArgsValidationAndResolve(t *testing.T) {
	empty, err := PackBOFArgs(nil)
	if err != nil || empty != nil {
		t.Fatalf("PackBOFArgs(nil) = (%v, %v), want (nil, nil)", empty, err)
	}
	for _, tc := range []BOFArg{
		{Type: "i", Value: "not-an-int"},
		{Type: "s", Value: "99999"},
		{Type: "z", Value: "a\x00b"},
		{Type: "Z", Value: "a\x00b"},
		{Type: "b", Value: "!!!invalid-base64!!!"},
		{Type: "x", Value: "bad-type"},
	} {
		if _, err := PackBOFArgs([]BOFArg{tc}); err == nil {
			t.Errorf("expected error for invalid BOFArg %+v", tc)
		}
	}

	hexPacked, err := PackBOFArgs([]BOFArg{{Type: "b", Value: "hex:cafe0102"}})
	if err != nil {
		t.Fatalf("PackBOFArgs(hex): %v", err)
	}
	if !bytes.Equal(hexPacked[8:], []byte{0xCA, 0xFE, 0x01, 0x02}) {
		t.Fatalf("unexpected hex packed bytes: %x", hexPacked)
	}

	rawB64 := base64.StdEncoding.EncodeToString([]byte{0x04, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00})
	resolved, err := ResolveBOFArgs(nil, rawB64)
	if err != nil || len(resolved) != 8 {
		t.Fatalf("ResolveBOFArgs(b64) = (%x, %v)", resolved, err)
	}
	if _, err := ResolveBOFArgs([]BOFArg{{Type: "i", Value: "1"}}, rawB64); err == nil {
		t.Fatal("expected error when both args and bof_args_b64 are specified")
	}
}

func TestNormalizeMemoryLoadModeAndPEAndBOFRequests(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "auto", true},
		{" AUTO ", "auto", true},
		{"memfd", "memfd", true},
		{"DISK", "disk", true},
		{"shm", "", false},
	} {
		got, err := NormalizeMemoryLoadMode(tc.in)
		if tc.ok && (err != nil || got != tc.want) {
			t.Errorf("NormalizeMemoryLoadMode(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("NormalizeMemoryLoadMode(%q) expected error", tc.in)
		}
	}

	peReq, err := NormalizeNativePERequest(NativePayloadRequest{
		ExportName:     "Run",
		ArgText:        `--target "C:\Program Files\Demo" --flag`,
		MemoryLoadMode: "memfd",
	})
	if err != nil {
		t.Fatalf("NormalizeNativePERequest: %v", err)
	}
	if !peReq.ArgTextSupported || peReq.ArgText != `--target "C:\Program Files\Demo" --flag` || peReq.MemoryLoadMode != "memfd" {
		t.Fatalf("unexpected PE request: %+v", peReq)
	}

	bofReq, err := NormalizeBOFRequest(JavaExecNativeBOFRequest{})
	if err != nil {
		t.Fatalf("NormalizeBOFRequest: %v", err)
	}
	if bofReq.BOFEntry != "go" || bofReq.MemoryLoadMode != "auto" || bofReq.TimeoutMS != DefaultHelperTimeoutMS {
		t.Fatalf("unexpected normalized BOF request: %+v", bofReq)
	}
}

func TestDetectCOFFMachine(t *testing.T) {
	buildCOFF := func(machine uint16, sections uint16) []byte {
		buf := make([]byte, 20+int(sections)*40)
		binary.LittleEndian.PutUint16(buf[0:2], machine)
		binary.LittleEndian.PutUint16(buf[2:4], sections)
		return buf
	}
	if got, err := DetectCOFFMachine(buildCOFF(0x8664, 3)); err != nil || got != "x86_64" {
		t.Fatalf("COFF x64 got (%q, %v)", got, err)
	}
	if got, err := DetectCOFFMachine(buildCOFF(0x014c, 2)); err != nil || got != "x86" {
		t.Fatalf("COFF x86 got (%q, %v)", got, err)
	}
	pe := make([]byte, 64)
	pe[0], pe[1] = 'M', 'Z'
	if _, err := DetectCOFFMachine(pe); err == nil {
		t.Fatal("expected MZ rejection")
	}
	if _, err := DetectCOFFMachine(buildCOFF(0xaa64, 1)); err == nil {
		t.Fatal("expected unsupported COFF machine rejection")
	}
}
