package mcpserver_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/comm/traffic"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

func TestMCPDotNetContainerAuthorizationRuntimeAndProjection(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start MCP server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	var hits atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "unexpected remote request", http.StatusInternalServerError)
	}))
	defer remote.Close()

	dotnetSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "MCP .NET Site",
		Runtime:  "dotnet",
		Endpoint: remote.URL,
	})
	if err != nil {
		t.Fatalf("CreateSite(dotnet): %v", err)
	}
	phpSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "MCP PHP Site",
		Runtime:  "php",
		Endpoint: remote.URL,
	})
	if err != nil {
		t.Fatalf("CreateSite(php): %v", err)
	}
	sess := connectMCP(t, st.URL, issued.Token)

	listArgs := map[string]any{"site_id": dotnetSite.ID}
	removeArgs := map[string]any{
		"site_id":          dotnetSite.ID,
		"type":             "middleware",
		"application_path": "/",
		"name":             "LabMiddleware",
	}
	assertToolErrorContains(t, ctx, sess, "list_dotnet_components", listArgs, "authorization_required")
	assertToolErrorContains(t, ctx, sess, "remove_dotnet_component", removeArgs, "authorization_required")
	for _, action := range []string{"mcp.list_dotnet_components", "mcp.remove_dotnet_component"} {
		count, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{
			SiteID:   dotnetSite.ID,
			Action:   action,
			Decision: "deny",
		})
		if err != nil {
			t.Fatalf("CountActivityFiltered(%s): %v", action, err)
		}
		if count != 1 {
			t.Errorf("%s deny audit count = %d, want 1", action, count)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("unauthorized container tool calls sent %d remote requests, want 0", got)
	}

	if _, err := svc.SetMCPSitePermission(ctx, phpSite.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeJavaContainerRead, app.ScopeJavaContainerWrite},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(php): %v", err)
	}
	assertToolErrorContains(t, ctx, sess, "list_dotnet_components", map[string]any{
		"site_id": phpSite.ID,
	}, "unsupported_runtime")
	assertToolErrorContains(t, ctx, sess, "remove_dotnet_component", map[string]any{
		"site_id":          phpSite.ID,
		"type":             "middleware",
		"application_path": "/",
		"name":             "LabMiddleware",
	}, "unsupported_runtime")
	if got := hits.Load(); got != 0 {
		t.Fatalf("non-.NET container tool calls sent %d remote requests, want 0", got)
	}

	supportedTools := func(siteID string) []string {
		t.Helper()
		raw := callToolOK(t, ctx, sess, "get_site", map[string]any{"site_id": siteID})
		var payload struct {
			Site struct {
				SupportedTools []string `json:"supported_tools"`
			} `json:"site"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatalf("decode get_site(%s): %v", siteID, err)
		}
		return payload.Site.SupportedTools
	}
	dotnetTools := supportedTools(dotnetSite.ID)
	phpTools := supportedTools(phpSite.ID)
	for _, toolName := range []string{"list_dotnet_components", "remove_dotnet_component"} {
		if !slices.Contains(dotnetTools, toolName) {
			t.Errorf(".NET get_site.supported_tools is missing %q", toolName)
		}
		if slices.Contains(phpTools, toolName) {
			t.Errorf("PHP get_site.supported_tools unexpectedly contains %q", toolName)
		}
	}

	listToolNames := func(endpointURL, siteHeader string) map[string]bool {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
		if err != nil {
			t.Fatalf("new tools/list request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+issued.Token)
		if siteHeader != "" {
			req.Header.Set("X-NoOne-Site-ID", siteHeader)
		}
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("tools/list request: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tools/list status = %d, want 200", resp.StatusCode)
		}
		var rpc struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
			t.Fatalf("decode tools/list: %v", err)
		}
		names := make(map[string]bool, len(rpc.Result.Tools))
		for _, tool := range rpc.Result.Tools {
			names[tool.Name] = true
		}
		return names
	}
	for _, scoped := range []map[string]bool{
		listToolNames(st.URL+"?site_id="+dotnetSite.ID, ""),
		listToolNames(st.URL, dotnetSite.ID),
	} {
		if !scoped["list_dotnet_components"] || !scoped["remove_dotnet_component"] {
			t.Fatalf(".NET scoped tools/list is missing container tools: %+v", scoped)
		}
	}
	for _, scoped := range []map[string]bool{
		listToolNames(st.URL+"?site_id="+phpSite.ID, ""),
		listToolNames(st.URL, phpSite.ID),
	} {
		if scoped["list_dotnet_components"] || scoped["remove_dotnet_component"] {
			t.Fatalf("PHP scoped tools/list unexpectedly exposes container tools: %+v", scoped)
		}
	}
}

func TestMCPDownloadScriptAdvancedDotNetArtifactContract(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start MCP server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "MCP Advanced .NET",
		Runtime: "dotnet",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	sess := connectMCP(t, st.URL, issued.Token)
	profile := traffic.DefaultTrafficProfile()
	profile.ID = "mcp-dotnet-advanced-profile"
	profile.Name = "MCP .NET advanced traffic profile"
	profile.Request.Match = []traffic.MatchRule{{
		Location: "header",
		Name:     "X-MCP-DotNet-Gate",
		Op:       "exact",
		Value:    "mcp-open",
	}}
	profile.Request.Headers = map[string]string{"X-MCP-DotNet-Gate": "mcp-open"}
	profileWithHash, err := profile.WithHash()
	if err != nil {
		t.Fatalf("TrafficProfile.WithHash: %v", err)
	}
	dotnetOptions := map[string]any{
		"mode":           "advanced",
		"container":      "aspnet_core",
		"component":      "middleware",
		"target_version": "net8",
		"packer":         "cs",
		"route_pattern":  "/api/mcp-dotnet",
		"http_methods":   []string{"POST"},
		"namespace":      "Lab.McpWeb",
		"class_name":     "McpLabMiddleware",
		"assembly_name":  "Lab.McpWeb.Connector",
	}
	raw := callToolOK(t, ctx, sess, "download_script", map[string]any{
		"site_id":         site.ID,
		"dotnet_options":  dotnetOptions,
		"traffic_profile": profileWithHash,
	})
	var omitted map[string]any
	if err := json.Unmarshal([]byte(raw), &omitted); err != nil {
		t.Fatalf("decode default download_script response: %v", err)
	}
	if _, exists := omitted["content"]; exists {
		t.Fatalf("default download_script response unexpectedly contains script content")
	}
	rawArtifacts, ok := omitted["artifacts"].([]any)
	if !ok || len(rawArtifacts) != 1 {
		t.Fatalf("download_script artifacts = %#v, want 1", omitted["artifacts"])
	}
	for index, rawArtifact := range rawArtifacts {
		artifact, ok := rawArtifact.(map[string]any)
		if !ok {
			t.Fatalf("artifact %d has unexpected shape: %#v", index, rawArtifact)
		}
		if _, exists := artifact["content"]; exists {
			t.Fatalf("artifact %d unexpectedly contains content by default", index)
		}
	}

	type artifactPayload struct {
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		Encoding    string `json:"encoding"`
		LocalPath   string `json:"local_path"`
		SizeBytes   int64  `json:"size_bytes"`
		SHA256      string `json:"sha256"`
		Content     string `json:"content"`
	}
	var metadata struct {
		Content              string            `json:"content"`
		SiteBaseIDHex        string            `json:"site_base_id_hex"`
		TargetTier           string            `json:"target_tier"`
		PreferredCipherSuite uint8             `json:"preferred_cipher_suite"`
		TrafficProfileID     string            `json:"traffic_profile_id"`
		TrafficProfileHash   string            `json:"traffic_profile_hash"`
		ConnectorSHA256      string            `json:"connector_sha256"`
		Artifacts            []artifactPayload `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
		t.Fatalf("decode download_script metadata: %v", err)
	}
	if metadata.SiteBaseIDHex == "" || metadata.TargetTier != "net8_modern" ||
		metadata.PreferredCipherSuite != 1 || metadata.TrafficProfileID != profileWithHash.ID ||
		metadata.TrafficProfileHash != profileWithHash.Hash || metadata.ConnectorSHA256 == "" {
		t.Fatalf("advanced download metadata is incomplete: %+v", metadata)
	}
	if metadata.Content != "" {
		t.Fatalf("default download_script returned content: %q", metadata.Content)
	}
	for _, artifact := range metadata.Artifacts {
		fileBytes, err := os.ReadFile(artifact.LocalPath)
		if err != nil {
			t.Fatalf("read artifact %s: %v", artifact.Filename, err)
		}
		sum := sha256.Sum256(fileBytes)
		if got := hex.EncodeToString(sum[:]); got != artifact.SHA256 {
			t.Errorf("artifact %s on-disk sha256 = %s, want %s", artifact.Filename, got, artifact.SHA256)
		}
		if int64(len(fileBytes)) != artifact.SizeBytes ||
			artifact.ContentType == "" || artifact.Encoding != "utf8" || artifact.LocalPath == "" {
			t.Errorf("artifact metadata mismatch: %+v", artifact)
		}
	}

	withContentRaw := callToolOK(t, ctx, sess, "download_script", map[string]any{
		"site_id":         site.ID,
		"dotnet_options":  dotnetOptions,
		"traffic_profile": profileWithHash,
		"include_content": true,
	})
	var withContent struct {
		Content   string            `json:"content"`
		Artifacts []artifactPayload `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(withContentRaw), &withContent); err != nil {
		t.Fatalf("decode include_content response: %v", err)
	}
	if withContent.Content == "" || withContent.Content != withContent.Artifacts[0].Content {
		t.Fatalf("include_content script content does not match the primary artifact")
	}
	for _, artifact := range withContent.Artifacts {
		fileBytes, err := os.ReadFile(artifact.LocalPath)
		if err != nil {
			t.Fatalf("read include_content artifact %s: %v", artifact.Filename, err)
		}
		if artifact.Content == "" || artifact.Content != string(fileBytes) {
			t.Errorf("include_content artifact %s does not match disk", artifact.Filename)
		}
	}

	assertToolErrorContains(t, ctx, sess, "download_script", map[string]any{
		"site_id": site.ID,
		"dotnet_options": map[string]any{
			"mode":           "advanced",
			"container":      "iis_aspnet",
			"component":      "mvc_route",
			"target_version": "net35",
		},
	}, "unsupported_combination")

	assertToolErrorContains(t, ctx, sess, "download_script", map[string]any{
		"site_id": site.ID,
		"dotnet_options": map[string]any{
			"mode":      "advanced",
			"container": "aspnet_core",
			"component": "middleware",
			"packer":    "aspx",
		},
	}, "unsupported_packer")
}
