package javainspector

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"testing"
)

func TestIsInternalPluginIDAndVariants(t *testing.T) {
	if IsInternalPluginID(PluginID) {
		t.Fatal("base java.inspector must not be treated as internal layer")
	}
	if IsInternalPluginID(MemoryDumpPluginID) {
		t.Fatal("java.memory_dump must not be treated as internal layer")
	}
	for _, id := range AllInternalPluginIDs {
		if !IsInternalPluginID(id) {
			t.Fatalf("expected %s to be internal", id)
		}
		if VariantForLayer(id) == "" {
			t.Fatalf("missing variant mapping for %s", id)
		}
	}
}

func TestEncodeObjectsInspectPathSegments(t *testing.T) {
	idx := 2
	args, err := EncodeObjectsInspectArgs(ObjectsInspectRequest{
		RootKind:   "thread",
		ThreadName: "worker-1",
		Path: []ObjectPathSegment{
			{Type: "field", Name: "cache"},
			{Type: "map_key", KeyType: "string", Value: "token"},
			{Type: "map_entry", Index: &idx, Side: "value", Unstable: true},
		},
	})
	if err != nil {
		t.Fatalf("EncodeObjectsInspectArgs: %v", err)
	}
	if asBytesStr(t, args["path_count"]) != "3" {
		t.Fatalf("path_count = %s, want 3", args["path_count"])
	}
	if asBytesStr(t, args["path_1_key_type"]) != "string" || asBytesStr(t, args["path_1_value"]) != "token" {
		t.Fatalf("unexpected map_key segment encoding: %+v", args)
	}
	if asBytesStr(t, args["path_2_type"]) != "map_entry" || asBytesStr(t, args["path_2_index"]) != "2" {
		t.Fatalf("unexpected map_entry segment encoding: %+v", args)
	}
}

func asBytesStr(t *testing.T, v any) string {
	t.Helper()
	b, ok := v.([]byte)
	if !ok {
		t.Fatalf("expected []byte, got %T (%v)", v, v)
	}
	return string(b)
}

func TestDecodeJSONPayloadAndBytecode(t *testing.T) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	_, _ = gw.Write([]byte(`{"total":3,"truncated":true,"truncated_reason":"max_results"}`))
	_ = gw.Close()

	decoded, trunc, reason, err := DecodeJSONPayload(map[string]any{
		"ok": "1",
		"z":  "g",
		"d":  buf.Bytes(),
	})
	if err != nil {
		t.Fatalf("DecodeJSONPayload: %v", err)
	}
	total, ok := decoded["total"].(float64)
	if !ok || total != 3 || !trunc || reason != "max_results" {
		t.Fatalf("unexpected decoded payload: %+v trunc=%v reason=%q", decoded, trunc, reason)
	}

	rawClass := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34}
	bc, err := DecodeBytecodeResponse(map[string]any{
		"ok":              "1",
		"class_name":      "com.example.Demo",
		"size":            "8",
		"classfile_major": "52",
		"classfile_minor": "0",
		"sha256":          "abc",
		"bytes":           rawClass,
	})
	if err != nil {
		t.Fatalf("DecodeBytecodeResponse: %v", err)
	}
	if bc["encoding"] != "base64" || bc["bytes_base64"] != base64.StdEncoding.EncodeToString(rawClass) {
		t.Fatalf("unexpected bytecode response: %+v", bc)
	}

	_, err = DecodeBytecodeResponse(map[string]any{
		"ok":            "0",
		"error_code":    "bytecode_too_large",
		"error_message": "exceeds cap",
		"size":          "300000",
		"sha256":        "deadbeef",
		"code_source":   "file:///app.jar",
	})
	je, ok := errors.AsType[*Error](err)
	if !ok || je.Code != "bytecode_too_large" {
		t.Fatalf("expected bytecode_too_large error, got %v", err)
	}

	chunkArgs, err := EncodeClassesBytecodeArgs(ClassesBytecodeRequest{
		ClassName:  "com.example.Big",
		Offset:     4096,
		ChunkBytes: 999999,
		MaxBytes:   2 * 1024 * 1024,
	})
	if err != nil {
		t.Fatalf("EncodeClassesBytecodeArgs(chunked): %v", err)
	}
	if asBytesStr(t, chunkArgs["offset"]) != "4096" || asBytesStr(t, chunkArgs["chunk_bytes"]) != "196608" {
		t.Fatalf("unexpected chunked bytecode args: %+v", chunkArgs)
	}
	chunkDec, err := DecodeBytecodeResponse(map[string]any{
		"ok":           "1",
		"class_name":   "com.example.Big",
		"size":         "10000",
		"total_size":   "10000",
		"offset":       "4096",
		"chunk_length": "4",
		"has_more":     "1",
		"sha256":       "deadbeef",
		"bytes":        []byte{1, 2, 3, 4},
	})
	if err != nil {
		t.Fatalf("DecodeBytecodeResponse(chunked): %v", err)
	}
	if chunkDec["offset"] != 4096 || chunkDec["chunk_length"] != 4 || chunkDec["total_size"] != 10000 || chunkDec["has_more"] != true {
		t.Fatalf("unexpected chunked bytecode metadata: %+v", chunkDec)
	}
}
