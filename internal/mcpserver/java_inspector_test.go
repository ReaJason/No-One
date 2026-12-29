package mcpserver_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

func TestJavaInspectorMCPProjectionAndAuditDenials(t *testing.T) {
	ctx := t.Context()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(context.Background()) }) //nolint:usetesting // t.Context() is already canceled during t.Cleanup

	javaSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP-JI-Java", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite java: %v", err)
	}
	phpSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP-JI-PHP", Runtime: "php"})
	if err != nil {
		t.Fatalf("CreateSite php: %v", err)
	}

	allowedDir := t.TempDir()
	outsideFile := filepath.Join(t.TempDir(), "escape.hprof")
	for _, sid := range []string{javaSite.ID, phpSite.ID} {
		if _, err := svc.SetMCPSitePermission(ctx, sid, app.MCPSitePermissionInput{
			Scopes:       []string{app.ScopeJavaInspectorRead, app.ScopeJavaInspectorManage},
			AllowedRoots: []string{allowedDir},
		}); err != nil {
			t.Fatalf("SetMCPSitePermission(%s): %v", sid, err)
		}
	}

	sess := connectMCP(t, st.URL, issued.Token)

	// 1. Verify get_site_capabilities projects all 9 java_inspector tools for Java and omits them for PHP.
	expectedTools := []string{
		"inspect_java_runtime",
		"inspect_java_threads",
		"interrupt_java_thread",
		"search_java_objects",
		"search_java_classes",
		"inspect_java_classloaders",
		"inspect_java_heap",
		"histogram_java_heap",
		"dump_java_heap",
	}
	getCapsTools := func(siteID string) []string {
		res, err := sess.CallTool(ctx, &mcp.CallToolParams{
			Name:      "get_site",
			Arguments: map[string]any{"site_id": siteID},
		})
		if err != nil || res.IsError {
			t.Fatalf("get_site(%s) err=%v text=%s", siteID, err, extractText(res))
		}
		var payload struct {
			Site struct {
				SupportedTools []string `json:"supported_tools"`
			} `json:"site"`
			SupportedTools []string `json:"supported_tools"`
		}
		if err := json.Unmarshal([]byte(extractText(res)), &payload); err != nil {
			t.Fatalf("unmarshal get_site(%s): %v", siteID, err)
		}
		if len(payload.Site.SupportedTools) > 0 {
			return payload.Site.SupportedTools
		}
		return payload.SupportedTools
	}
	javaTools := getCapsTools(javaSite.ID)
	for _, want := range expectedTools {
		if !slices.Contains(javaTools, want) {
			t.Fatalf("Java site capabilities missing %q; got %v", want, javaTools)
		}
	}
	phpTools := getCapsTools(phpSite.ID)
	for _, forbidden := range expectedTools {
		if slices.Contains(phpTools, forbidden) {
			t.Fatalf("PHP site capabilities must omit %q; got %v", forbidden, phpTools)
		}
	}

	// 2. Non-Java site call returns unsupported_runtime and logs denied MCP activity.
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "inspect_java_runtime",
		Arguments: map[string]any{"site_id": phpSite.ID},
	})
	if err != nil || !res.IsError || !strings.Contains(extractText(res), "unsupported_runtime") {
		t.Fatalf("expected unsupported_runtime on PHP site, got err=%v isError=%v text=%s", err, res.IsError, extractText(res))
	}
	deniedPHP, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{
		Action:   "mcp.inspect_java_runtime",
		SiteID:   phpSite.ID,
		Decision: "deny",
	})
	if err != nil || deniedPHP == 0 {
		t.Fatalf("expected denied audit for non-Java inspect_java_runtime, got count=%d err=%v", deniedPHP, err)
	}

	// 3. dump_java_heap outside allowed_roots returns permission_denied and records denied MCP activity.
	dumpRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "dump_java_heap",
		Arguments: map[string]any{"site_id": javaSite.ID, "path": outsideFile},
	})
	if err != nil || !dumpRes.IsError || !strings.Contains(strings.ToLower(extractText(dumpRes)), "permission_denied") {
		t.Fatalf("expected permission_denied for outside allowed_roots dump, got err=%v isError=%v text=%s", err, dumpRes.IsError, extractText(dumpRes))
	}
	deniedDump, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{
		Action:   "mcp.dump_java_heap",
		SiteID:   javaSite.ID,
		Decision: "deny",
	})
	if err != nil || deniedDump == 0 {
		t.Fatalf("expected denied audit for outside allowed_roots dump_java_heap, got count=%d err=%v", deniedDump, err)
	}
}
