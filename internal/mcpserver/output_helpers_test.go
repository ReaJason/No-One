package mcpserver

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestToMapCheckedAndOkToolResult(t *testing.T) {
	type sample struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}

	m, err := toMapChecked(sample{Name: "alpha", Count: 3})
	if err != nil {
		t.Fatalf("toMapChecked(valid): unexpected error: %v", err)
	}
	if m["name"] != "alpha" || m["count"] != float64(3) {
		t.Fatalf("toMapChecked(valid) = %+v", m)
	}

	if _, err := toMapChecked(make(chan int)); err == nil {
		t.Fatalf("toMapChecked(chan) expected marshal error, got nil")
	}
	if _, err := toMapChecked([]string{"not-an-object"}); err == nil {
		t.Fatalf("toMapChecked(slice) expected unmarshal error, got nil")
	}

	res, out, err := okToolResult(sample{Name: "beta", Count: 7})
	if err != nil || res != nil || out["name"] != "beta" || out["count"] != float64(7) {
		t.Fatalf("okToolResult(valid) = (%v, %+v, %v)", res, out, err)
	}

	errRes, errOut, protoErr := okToolResult(make(chan int))
	if protoErr != nil {
		t.Fatalf("okToolResult(chan) protocol error = %v, want nil", protoErr)
	}
	if errOut != nil {
		t.Fatalf("okToolResult(chan) output = %+v, want nil", errOut)
	}
	if errRes == nil || !errRes.IsError {
		t.Fatalf("okToolResult(chan) result = %+v, want IsError=true", errRes)
	}
	var text string
	if len(errRes.Content) > 0 {
		if tc, ok := errRes.Content[0].(*mcp.TextContent); ok {
			text = tc.Text
		}
	}
	if !strings.Contains(text, "marshal tool output:") {
		t.Fatalf("okToolResult(chan) text = %q, want marshal tool output prefix", text)
	}
}

func TestToAnySliceChecked(t *testing.T) {
	type item struct {
		ID string `json:"id"`
	}

	got, err := toAnySliceChecked([]item{{ID: "c1"}, {ID: "c2"}})
	if err != nil {
		t.Fatalf("toAnySliceChecked(valid): unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("toAnySliceChecked(valid) len = %d, want 2", len(got))
	}

	var empty []item
	gotEmpty, err := toAnySliceChecked(empty)
	if err != nil {
		t.Fatalf("toAnySliceChecked(nil): unexpected error: %v", err)
	}
	if gotEmpty == nil || len(gotEmpty) != 0 {
		t.Fatalf("toAnySliceChecked(nil) = %#v, want non-nil empty slice", gotEmpty)
	}

	if _, err := toAnySliceChecked([]chan int{make(chan int)}); err == nil {
		t.Fatalf("toAnySliceChecked([]chan int) expected error, got nil")
	}
}

func TestFormatOpsecToolDescription(t *testing.T) {
	const rawDesc = "Execute a shell command."
	prefixed := formatOpsecToolDescription("exec_command", rawDesc, true)
	if prefixed != "[NO OPSEC] "+rawDesc {
		t.Fatalf("formatOpsecToolDescription(enabled) = %q, want [NO OPSEC] prefix", prefixed)
	}
	if second := formatOpsecToolDescription("exec_command", prefixed, true); second != prefixed {
		t.Fatalf("formatOpsecToolDescription must be idempotent, got %q", second)
	}
	if disabled := formatOpsecToolDescription("exec_command", rawDesc, false); disabled != rawDesc {
		t.Fatalf("formatOpsecToolDescription(disabled) = %q, want %q", disabled, rawDesc)
	}
	if readOnly := formatOpsecToolDescription("file_list", "List files.", true); readOnly != "List files." {
		t.Fatalf("formatOpsecToolDescription(read-only) = %q, want unprefixed", readOnly)
	}
}
