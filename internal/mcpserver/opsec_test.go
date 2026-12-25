package mcpserver

import (
	"context"
	"strings"
	"testing"
)

func TestAnnotateToolOpsecWarning(t *testing.T) {
	enabledCtx := context.WithValue(context.Background(), opsecEnabledContextKey{}, true)
	out := annotateToolOpsec(enabledCtx, "exec_command", nil, map[string]any{"stdout": "ok"})
	warning, _ := out["opsec_warning"].(string)
	if !strings.Contains(warning, "NO OPSEC") || out["opsec_operation"] != "cmd.exec" {
		t.Fatalf("enabled exec_command annotation missing: %+v", out)
	}
	if out["stdout"] != "ok" {
		t.Fatalf("annotation changed existing result fields: %+v", out)
	}
	disabledCtx := context.WithValue(context.Background(), opsecEnabledContextKey{}, false)
	if got := annotateToolOpsec(disabledCtx, "exec_command", nil, map[string]any{"stdout": "ok"}); got["opsec_warning"] != nil {
		t.Fatalf("disabled OPSEC mode must not add warning: %+v", got)
	}
	if got := annotateToolOpsec(enabledCtx, "file_list", nil, map[string]any{"entries": "[]"}); got["opsec_warning"] != nil {
		t.Fatalf("read-only tool must not get NO OPSEC warning: %+v", got)
	}
	if got := annotateToolOpsecForInput(enabledCtx, "manage_http_download", manageHTTPDownloadArgs{Action: "list"}, nil, map[string]any{}); got["opsec_warning"] != nil {
		t.Fatalf("manage_http_download list must not get NO OPSEC warning: %+v", got)
	}
	for _, action := range []string{"cancel", "retry"} {
		got := annotateToolOpsecForInput(enabledCtx, "manage_http_download", manageHTTPDownloadArgs{Action: action}, nil, map[string]any{})
		warning, ok := got["opsec_warning"].(string)
		if got["opsec_operation"] != "net.http_download" || !ok || !strings.Contains(warning, "NO OPSEC") {
			t.Fatalf("manage_http_download %s annotation missing: %+v", action, got)
		}
	}
}
