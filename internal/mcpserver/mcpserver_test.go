package mcpserver_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/relay"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func openTestApp(t *testing.T) *app.Service {
	t.Helper()
	wsDir := t.TempDir()
	svc, err := app.Open(app.Options{
		WorkspaceDir:   wsDir,
		PingTimeout:    2 * time.Second,
		CollectTimeout: 5 * time.Second,
		FileTimeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open app service: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func extractText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

func connectMCP(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "unit-test-client", Version: "1.0.0"}, nil)
	tr := &mcp.StreamableClientTransport{
		Endpoint: url,
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
			Transport: bearerRoundTripper{
				token: token,
				base:  http.DefaultTransport,
			},
		},
	}
	sess, err := c.Connect(context.Background(), tr, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func TestSinglePlatformKeyAndSitePluginAuthorization(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	httpCli := &http.Client{Timeout: 5 * time.Second}
	postRaw := func(token, origin, mcpMethod, mcpName, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if mcpMethod != "" {
			req.Header.Set("Mcp-Method", mcpMethod)
		}
		if mcpName != "" {
			req.Header.Set("Mcp-Name", mcpName)
		}
		resp, err := httpCli.Do(req)
		if err != nil {
			t.Fatalf("postRaw: %v", err)
		}
		return resp
	}

	listReq := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`

	// 1. Before key is generated, any token is rejected with 401
	resp := postRaw("noone_unconfigured", "", "", "", listReq)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 before key generated, got %d", resp.StatusCode)
	}

	// 2. Generate single Platform MCP Key
	issued1, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey(initial): %v", err)
	}
	if !strings.HasPrefix(issued1.Token, "noone_") || !issued1.Key.Configured || issued1.Key.Status != "active" {
		t.Fatalf("unexpected issued key: %+v", issued1)
	}

	// Origin & header consistency checks
	resp = postRaw(issued1.Token, "https://evil.example.com", "", "", listReq)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin, got %d", resp.StatusCode)
	}
	resp = postRaw(issued1.Token, "http://127.0.0.1:18760", "tools/call", "", listReq)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for Mcp-Method mismatch, got %d", resp.StatusCode)
	}

	// 3. Connect with Platform Key and inspect the required tools
	sess := connectMCP(t, st.URL, issued1.Token)
	toolsRes, err := sess.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	toolNames := make(map[string]bool, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		toolNames[tool.Name] = true
	}
	for _, name := range []string{"list_sites", "list_traffic_profiles", "preview_traffic_profile", "check_connection", "download_script"} {
		if !toolNames[name] {
			t.Fatalf("missing required MCP tool %q", name)
		}
	}

	// Verify list_traffic_profiles returns built-in presets
	tpListRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "list_traffic_profiles",
		Arguments: map[string]any{},
	})
	if err != nil || tpListRes.IsError {
		t.Fatalf("list_traffic_profiles failed: err=%v text=%s", err, extractText(tpListRes))
	}
	var tpListPayload struct {
		TrafficProfiles []struct {
			ID string `json:"id"`
		} `json:"traffic_profiles"`
	}
	if err := json.Unmarshal([]byte(extractText(tpListRes)), &tpListPayload); err != nil {
		t.Fatalf("decode list_traffic_profiles: %v", err)
	}
	if len(tpListPayload.TrafficProfiles) < 5 {
		t.Fatalf("expected at least 5 builtin traffic profiles, got %d", len(tpListPayload.TrafficProfiles))
	}

	// 4. Onboarding workflow via MCP: create_site -> download_script -> update_site
	createRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "create_site",
		Arguments: map[string]any{
			"name":    "MCP-PHP-Site",
			"runtime": "php",
		},
	})
	if err != nil || createRes.IsError {
		t.Fatalf("create_site failed: err=%v text=%s", err, extractText(createRes))
	}
	var createPayload struct {
		Site struct {
			ID                string `json:"id"`
			Runtime           string `json:"runtime"`
			PluginPermissions struct {
				Scopes []string `json:"scopes"`
			} `json:"plugin_permissions"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(extractText(createRes)), &createPayload); err != nil {
		t.Fatalf("decode create_site response: %v", err)
	}
	siteID := createPayload.Site.ID
	if siteID == "" || len(createPayload.Site.PluginPermissions.Scopes) != 0 {
		t.Fatalf("unexpected create_site payload: %+v", createPayload)
	}

	// download_script default (writes to disk, omits content)
	dlRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "download_script",
		Arguments: map[string]any{"site_id": siteID},
	})
	if err != nil || dlRes.IsError {
		t.Fatalf("download_script failed: err=%v text=%s", err, extractText(dlRes))
	}
	var dlPayload map[string]any
	if err := json.Unmarshal([]byte(extractText(dlRes)), &dlPayload); err != nil {
		t.Fatalf("decode download_script response: %v", err)
	}
	if _, hasContent := dlPayload["content"]; hasContent {
		t.Fatalf("expected download_script to omit content by default")
	}
	localPath, _ := dlPayload["local_path"].(string)
	info, err := os.Stat(localPath)
	if err != nil || info.Size() == 0 {
		t.Fatalf("downloaded script missing at %q: %v", localPath, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("downloaded script expected mode 0600, got %o", info.Mode().Perm())
	}

	// download_script with include_content=true returns script content matching file on disk
	dlWithContent, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "download_script",
		Arguments: map[string]any{"site_id": siteID, "include_content": true},
	})
	if err != nil || dlWithContent.IsError {
		t.Fatalf("download_script(include_content=true) failed: %v %s", err, extractText(dlWithContent))
	}
	var dlContentPayload struct {
		Content string `json:"content"`
	}
	_ = json.Unmarshal([]byte(extractText(dlWithContent)), &dlContentPayload)
	diskBytes, _ := os.ReadFile(localPath)
	if dlContentPayload.Content == "" || dlContentPayload.Content != string(diskBytes) {
		t.Fatalf("include_content mismatch with disk file")
	}

	// download_script path traversal must be blocked
	for _, badSaveAs := range []string{"../../escaped.php", "/tmp/noone-bad.php"} {
		badRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
			Name:      "download_script",
			Arguments: map[string]any{"site_id": siteID, "save_as": badSaveAs},
		})
		if err != nil || !badRes.IsError {
			t.Fatalf("expected save_as=%q to be rejected, got err=%v text=%s", badSaveAs, err, extractText(badRes))
		}
	}

	// Target dummy server to verify zero outbound traffic on unauthorized plugin calls
	var hits atomic.Int32
	dummySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("plain"))
	}))
	defer dummySrv.Close()

	// update_site sets initial endpoint -> CredentialBound remains true
	updRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "update_site",
		Arguments: map[string]any{"site_id": siteID, "endpoint": dummySrv.URL},
	})
	if err != nil || updRes.IsError {
		t.Fatalf("update_site failed: %v %s", err, extractText(updRes))
	}

	// 5. Plugin tools are DENIED by default on every site with zero outbound requests
	for _, tool := range []struct {
		name string
		args map[string]any
	}{
		{"file_list", map[string]any{"site_id": siteID, "path": "/sandbox"}},
		{"file_read", map[string]any{"site_id": siteID, "path": "/sandbox/a.txt"}},
		{"file_write", map[string]any{"site_id": siteID, "path": "/sandbox/a.txt", "content": "hi"}},
		{"file_delete", map[string]any{"site_id": siteID, "path": "/sandbox/a.txt"}},
		{"file_copy", map[string]any{"site_id": siteID, "path": "/sandbox/a.txt", "new_path": "/sandbox/b.txt"}},
		{"file_archive", map[string]any{"site_id": siteID, "paths": []any{"/sandbox/a.txt"}, "output": "/sandbox/out.zip"}},
		{"file_archive_list", map[string]any{"site_id": siteID, "archive": "/sandbox/out.zip"}},
		{"file_archive_extract", map[string]any{"site_id": siteID, "archive": "/sandbox/out.zip", "output": "/sandbox/out"}},
	} {
		res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: tool.name, Arguments: tool.args})
		if err != nil || !res.IsError {
			t.Fatalf("expected %s to be denied by default", tool.name)
		}
		if !strings.Contains(extractText(res), "authorization_required") {
			t.Fatalf("expected authorization_required for %s, got: %s", tool.name, extractText(res))
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("unauthorized plugin calls must send 0 requests to target, got %d", hits.Load())
	}

	// 6. Authorize ONLY file:read on siteID -> file_list passes auth gate (hits dummySrv), file_write stays denied!
	if _, err := svc.SetMCPSitePermission(ctx, siteID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeFileRead},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	listDeniedWrite, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "file_write",
		Arguments: map[string]any{"site_id": siteID, "path": "/sandbox/x.txt", "content": "x"},
	})
	if err != nil || !listDeniedWrite.IsError || !strings.Contains(extractText(listDeniedWrite), "authorization_required") {
		t.Fatalf("file_write must still be denied when only file:read is granted: %s", extractText(listDeniedWrite))
	}
	// file_list should now pass authorization and reach dummySrv (which returns non-NNEP -> unauthenticated_response, NOT authorization_required)
	listAllowed, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "file_list",
		Arguments: map[string]any{"site_id": siteID, "path": "/sandbox"},
	})
	if err != nil || !listAllowed.IsError || strings.Contains(extractText(listAllowed), "authorization_required") {
		t.Fatalf("file_list should have passed authorization gate, got: %s", extractText(listAllowed))
	}
	if hits.Load() == 0 {
		t.Fatalf("expected authorized file_list to reach upstream transport")
	}

	// 7. Expired site authorization fails closed with authorization_expired
	hits.Store(0)
	past := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339)
	if _, err := svc.SetMCPSitePermission(ctx, siteID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeFileRead, app.ScopeFileWrite},
		AllowedRoots: []string{"/sandbox"},
		ExpiresAt:    &past,
	}); err != nil {
		t.Fatalf("SetMCPSitePermission expired: %v", err)
	}
	expRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "file_list",
		Arguments: map[string]any{"site_id": siteID, "path": "/sandbox"},
	})
	if err != nil || !expRes.IsError || !strings.Contains(extractText(expRes), "authorization_expired") {
		t.Fatalf("expected authorization_expired, got: %s", extractText(expRes))
	}
	if hits.Load() != 0 {
		t.Fatalf("expired authorization must send 0 requests, got %d", hits.Load())
	}

	// 8. Disable Platform Key -> 401; Re-enable -> works; Rotate -> old key 401, new key works
	if _, err := svc.SetMCPKeyStatus(ctx, "disabled"); err != nil {
		t.Fatalf("disable key: %v", err)
	}
	resp = postRaw(issued1.Token, "", "", "", listReq)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled key expected 401, got %d", resp.StatusCode)
	}
	if _, err := svc.SetMCPKeyStatus(ctx, "active"); err != nil {
		t.Fatalf("enable key: %v", err)
	}
	issued2, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("rotate key: %v", err)
	}
	resp = postRaw(issued1.Token, "", "", "", listReq)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old rotated key expected 401, got %d", resp.StatusCode)
	}
	sess2 := connectMCP(t, st.URL, issued2.Token)
	if _, err := sess2.ListTools(ctx, &mcp.ListToolsParams{}); err != nil {
		t.Fatalf("new rotated key should work: %v", err)
	}

	// 9. Export DB via VACUUM INTO preserves the active Platform MCP Key in SQLite.
	exportPath := filepath.Join(t.TempDir(), "export.db")
	outPath, err := svc.ExportDatabase(ctx, exportPath)
	if err != nil {
		t.Fatalf("ExportDatabase: %v", err)
	}
	rawDB, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read exported db: %v", err)
	}
	if !bytes.Contains(rawDB, []byte(issued2.Token)) {
		t.Fatalf("expected active Platform MCP key %q persisted in exported SQLite DB", issued2.Token)
	}
}

func TestMCPTrafficGateClosedLoop(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	sess := connectMCP(t, st.URL, issued.Token)

	// Capture inbound traffic gate header & query param on probe requests
	var gotHeader string
	var gotQuery string
	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-NoOne-Gate")
		gotQuery = r.URL.Query().Get("nn_gate")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("not-nnep"))
	}))
	defer probeSrv.Close()

	// 1. create_site with custom_headers and custom_query_params
	createRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "create_site",
		Arguments: map[string]any{
			"name":                "Gate-MCP-Site",
			"runtime":             "java",
			"endpoint":            probeSrv.URL,
			"custom_headers":      map[string]string{"X-NoOne-Gate": "initial-hdr"},
			"custom_query_params": map[string]string{"nn_gate": "initial-qry"},
		},
	})
	if err != nil || createRes.IsError {
		t.Fatalf("create_site failed: err=%v text=%s", err, extractText(createRes))
	}
	createText := extractText(createRes)
	if !strings.Contains(createText, "initial-hdr") || !strings.Contains(createText, "initial-qry") {
		t.Fatalf("create_site response omitted plaintext header/query values: %s", createText)
	}
	var createPayload struct {
		Site struct {
			ID                    string   `json:"id"`
			CustomHeaderNames     []string `json:"custom_header_names"`
			CustomQueryParamNames []string `json:"custom_query_param_names"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(createText), &createPayload); err != nil {
		t.Fatalf("decode create_site: %v", err)
	}
	siteID := createPayload.Site.ID
	if len(createPayload.Site.CustomHeaderNames) != 1 || createPayload.Site.CustomHeaderNames[0] != "X-NoOne-Gate" {
		t.Fatalf("expected custom_header_names=[X-NoOne-Gate], got %+v", createPayload.Site.CustomHeaderNames)
	}
	if len(createPayload.Site.CustomQueryParamNames) != 1 || createPayload.Site.CustomQueryParamNames[0] != "nn_gate" {
		t.Fatalf("expected custom_query_param_names=[nn_gate], got %+v", createPayload.Site.CustomQueryParamNames)
	}

	// 2. update_site omitting custom_headers/custom_query_params preserves existing values
	updKeep, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "update_site",
		Arguments: map[string]any{
			"site_id": siteID,
			"name":    "Gate-MCP-Site-Renamed",
		},
	})
	if err != nil || updKeep.IsError {
		t.Fatalf("update_site(preserve) failed: err=%v text=%s", err, extractText(updKeep))
	}
	hdrs, _ := svc.GetSiteCustomHeaders(ctx, siteID)
	qparams, _ := svc.GetSiteCustomQueryParams(ctx, siteID)
	if hdrs["X-NoOne-Gate"] != "initial-hdr" || qparams["nn_gate"] != "initial-qry" {
		t.Fatalf("expected omitted fields to preserve existing headers/query params, got hdrs=%v qparams=%v", hdrs, qparams)
	}

	// 3. update_site applies new connection_patch values and check_connection sends them to the target
	updPatch, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "update_site",
		Arguments: map[string]any{
			"site_id":             siteID,
			"custom_headers":      map[string]string{"X-NoOne-Gate": "patched-hdr"},
			"custom_query_params": map[string]string{"nn_gate": "patched-qry"},
		},
	})
	if err != nil || updPatch.IsError {
		t.Fatalf("update_site(patch) failed: err=%v text=%s", err, extractText(updPatch))
	}

	// Trigger probe (expected to fail NNEP decode against dummy server, while delivering gate header & query)
	_, _ = sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "check_connection",
		Arguments: map[string]any{"site_id": siteID},
	})
	if gotHeader != "patched-hdr" {
		t.Fatalf("expected probe to send X-NoOne-Gate=patched-hdr, got %q", gotHeader)
	}
	if gotQuery != "patched-qry" {
		t.Fatalf("expected probe to send nn_gate=patched-qry, got %q", gotQuery)
	}

	// 4. update_site with empty {} clears custom_headers and custom_query_params
	updClear, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "update_site",
		Arguments: map[string]any{
			"site_id":             siteID,
			"custom_headers":      map[string]string{},
			"custom_query_params": map[string]string{},
		},
	})
	if err != nil || updClear.IsError {
		t.Fatalf("update_site(clear) failed: err=%v text=%s", err, extractText(updClear))
	}
	hdrs, _ = svc.GetSiteCustomHeaders(ctx, siteID)
	qparams, _ = svc.GetSiteCustomQueryParams(ctx, siteID)
	if len(hdrs) != 0 || len(qparams) != 0 {
		t.Fatalf("expected empty {} to clear headers/query params, got hdrs=%v qparams=%v", hdrs, qparams)
	}
}

func TestMCPTrafficProfileLifecycleAndDownloadScript(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	sess := connectMCP(t, st.URL, issued.Token)

	// 1. Custom profile created in control plane is visible via list_traffic_profiles
	customProfile, err := svc.CreateTrafficProfile(ctx, traffic.TrafficProfile{
		Name: "MCP Custom Hex",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "text/plain",
			Headers:     map[string]string{"X-MCP-Gate": "hex"},
			Match:       []traffic.MatchRule{{Location: "header", Name: "X-MCP-Gate", Op: "exact", Value: "hex"}},
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "p={{payload}}"},
			Encoding:    traffic.EncodingHex,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "text/plain",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "r={{payload}}"},
			Encoding:    traffic.EncodingHex,
		},
	})
	if err != nil {
		t.Fatalf("CreateTrafficProfile: %v", err)
	}

	tpRes, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "list_traffic_profiles", Arguments: map[string]any{}})
	if err != nil || tpRes.IsError {
		t.Fatalf("list_traffic_profiles: err=%v text=%s", err, extractText(tpRes))
	}
	if !strings.Contains(extractText(tpRes), customProfile.ID) || !strings.Contains(extractText(tpRes), "nnep-json-api-v1") {
		t.Fatalf("list_traffic_profiles missing expected entries: %s", extractText(tpRes))
	}

	// 2. create_site with traffic_profile_id reports traffic_profile_* metadata in get_site/list_sites
	createRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "create_site",
		Arguments: map[string]any{
			"name":               "MCP-Traffic-Node",
			"runtime":            "nodejs",
			"traffic_profile_id": "nnep-json-api-v1",
		},
	})
	if err != nil || createRes.IsError {
		t.Fatalf("create_site: err=%v text=%s", err, extractText(createRes))
	}
	var siteWrap struct {
		Site struct {
			ID                  string `json:"id"`
			TrafficProfileID    string `json:"traffic_profile_id"`
			TrafficProfileHash  string `json:"traffic_profile_hash"`
			PendingHash         string `json:"pending_hash"`
			DeployedTrafficHash string `json:"deployed_traffic_hash"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(extractText(createRes)), &siteWrap); err != nil {
		t.Fatalf("decode create_site: %v", err)
	}
	siteID := siteWrap.Site.ID
	origHash := siteWrap.Site.TrafficProfileHash
	if siteWrap.Site.TrafficProfileID != "nnep-json-api-v1" || origHash == "" {
		t.Fatalf("unexpected site traffic metadata: %+v", siteWrap.Site)
	}

	// 3. download_script with another traffic_profile_id updates deployed_traffic_hash without mutating active site profile
	dlFormRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "download_script",
		Arguments: map[string]any{
			"site_id":            siteID,
			"profile":            "cjs",
			"traffic_profile_id": "nnep-form-submit-v1",
		},
	})
	if err != nil || dlFormRes.IsError {
		t.Fatalf("download_script(form): err=%v text=%s", err, extractText(dlFormRes))
	}
	var dlForm struct {
		LocalPath          string `json:"local_path"`
		TrafficProfileID   string `json:"traffic_profile_id"`
		TrafficProfileHash string `json:"traffic_profile_hash"`
	}
	if err := json.Unmarshal([]byte(extractText(dlFormRes)), &dlForm); err != nil {
		t.Fatalf("decode download_script: %v", err)
	}
	if dlForm.TrafficProfileID != "nnep-form-submit-v1" || dlForm.TrafficProfileHash == "" || dlForm.TrafficProfileHash == origHash {
		t.Fatalf("unexpected download_script metadata: %+v", dlForm)
	}

	getRes, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "get_site", Arguments: map[string]any{"site_id": siteID}})
	if err != nil || getRes.IsError {
		t.Fatalf("get_site: err=%v text=%s", err, extractText(getRes))
	}
	if err := json.Unmarshal([]byte(extractText(getRes)), &siteWrap); err != nil {
		t.Fatalf("decode get_site: %v", err)
	}
	if siteWrap.Site.TrafficProfileID != "nnep-json-api-v1" || siteWrap.Site.TrafficProfileHash != origHash {
		t.Fatalf("download_script mutated active site traffic profile: %+v", siteWrap.Site)
	}
	if siteWrap.Site.PendingHash != dlForm.TrafficProfileHash || siteWrap.Site.DeployedTrafficHash != "" {
		t.Fatalf("pending/deployed hashes = %q/%q, want %q/empty", siteWrap.Site.PendingHash, siteWrap.Site.DeployedTrafficHash, dlForm.TrafficProfileHash)
	}

	// 4. download_script with inline traffic_profile compiles custom profile without mutating active site profile
	dlInlineRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "download_script",
		Arguments: map[string]any{
			"site_id":         siteID,
			"profile":         "cjs",
			"traffic_profile": customProfile,
		},
	})
	if err != nil || dlInlineRes.IsError {
		t.Fatalf("download_script(inline): err=%v text=%s", err, extractText(dlInlineRes))
	}
	var dlInline struct {
		TrafficProfileHash string `json:"traffic_profile_hash"`
	}
	_ = json.Unmarshal([]byte(extractText(dlInlineRes)), &dlInline)
	if dlInline.TrafficProfileHash != customProfile.Hash {
		t.Fatalf("inline download_script hash = %q, want %q", dlInline.TrafficProfileHash, customProfile.Hash)
	}

	// 5. Real end-to-end closed loop via MCP: download_script(site active nnep-json-api-v1) -> run Node.js -> update_site(endpoint) -> connect_site
	nodeBin, lookErr := exec.LookPath("node")
	if lookErr != nil {
		t.Skip("node not installed in PATH")
	}
	dlActiveRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "download_script",
		Arguments: map[string]any{
			"site_id": siteID,
			"profile": "cjs",
			"save_as": "mcp-active/noone-middleware.js",
		},
	})
	if err != nil || dlActiveRes.IsError {
		t.Fatalf("download_script(active): err=%v text=%s", err, extractText(dlActiveRes))
	}
	var dlActive struct {
		LocalPath string `json:"local_path"`
	}
	_ = json.Unmarshal([]byte(extractText(dlActiveRes)), &dlActive)

	serverPath := filepath.Join(t.TempDir(), "server.js")
	serverCode := fmt.Sprintf(`const http = require('node:http');
const mw = require(%q);
const s = http.createServer((req, res) => mw(req, res, () => { res.writeHead(404); res.end('miss'); }));
s.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + s.address().port + '\n'));
`, dlActive.LocalPath)
	if err := os.WriteFile(serverPath, []byte(serverCode), 0o600); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, nodeBin, serverPath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start node server: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY:") {
		t.Fatalf("node server start failed: %q err=%v", line, err)
	}
	ep := "http://127.0.0.1:" + strings.TrimSpace(strings.TrimPrefix(line, "READY:")) + "/api/sync"

	updRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "update_site",
		Arguments: map[string]any{"site_id": siteID, "endpoint": ep},
	})
	if err != nil || updRes.IsError {
		t.Fatalf("update_site(endpoint): err=%v text=%s", err, extractText(updRes))
	}
	connRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "connect_site",
		Arguments: map[string]any{"site_id": siteID},
	})
	if err != nil || connRes.IsError {
		t.Fatalf("connect_site over nnep-json-api-v1 failed: err=%v text=%s", err, extractText(connRes))
	}
	if !strings.Contains(strings.ToLower(extractText(connRes)), "node") {
		t.Fatalf("connect_site response missing node runtime: %s", extractText(connRes))
	}
}

func TestMCPFileUploadAndDownloadBoundaries(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	sess := connectMCP(t, st.URL, issued.Token)

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCPFileBounds", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk := mustDecodePSK(t, site.PSKHex)

	var mu sync.Mutex
	files := map[string][]byte{
		"/sandbox/existing.txt":       []byte("already-here"),
		`C:\inetpub\wwwroot\web.conf`: []byte("<configuration/>"),
	}
	uploads := map[string]*bytes.Buffer{}

	ts := startFakeNNEPServer(t, psk, func(_ context.Context, reqKV map[string][]byte) (map[string][]byte, bool) {
		args, _ := ntlv.DecodeMap(reqKV["args"])
		action := ntlv.ScalarString(args["action"])
		target := ntlv.ScalarString(args["path"])

		mu.Lock()
		var res map[string]any
		switch action {
		case "read":
			data, ok := files[target]
			if !ok {
				res = map[string]any{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				res = map[string]any{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"offset":        []byte("0"),
					"next_offset":   []byte("1"),
					"eof":           []byte("1"),
					"is_binary":     []byte("0"),
					"encoding":      []byte("utf-8"),
					"content":       data[:1],
				}
			}
		case "upload":
			uid := ntlv.ScalarString(args["upload_id"])
			if ntlv.ScalarString(args["overwrite"]) == "0" {
				if _, exists := files[target]; exists {
					res = map[string]any{"ok": []byte("0"), "error_code": []byte("already_exists"), "error_message": []byte("exists")}
					break
				}
			}
			buf, ok := uploads[uid]
			if !ok {
				buf = &bytes.Buffer{}
				uploads[uid] = buf
			}
			chunk, _ := ntlv.GetBytes(args, "chunk")
			buf.Write(chunk)
			if ntlv.ScalarString(args["is_last"]) != "1" {
				res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target)}
			} else {
				data := append([]byte(nil), buf.Bytes()...)
				delete(uploads, uid)
				files[target] = data
				sum := sha256.Sum256(data)
				got := hex.EncodeToString(sum[:])
				res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target), "sha256": []byte(got), "checksum": []byte(got), "checksum_algo": []byte("sha256")}
			}
		case "download":
			data, ok := files[target]
			if !ok {
				res = map[string]any{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				sum := sha256.Sum256(data)
				res = map[string]any{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"mtime":         []byte("1700000001"),
					"chunk":         data,
					"eof":           []byte("1"),
					"sha256":        []byte(hex.EncodeToString(sum[:])),
				}
			}
		default:
			res = map[string]any{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		mu.Unlock()

		resBytes, _ := ntlv.EncodeMap(res)
		return map[string][]byte{
			"status": []byte("ok"), "runtime": []byte("node"),
			"cache_mode":  []byte(session.CacheModeVMContext),
			"duration_ms": []byte("2"), "result": resBytes,
		}, true
	})

	ep := ts.URL
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &ep}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := svc.ConfirmCredentialBinding(ctx, site.ID); err != nil {
		t.Fatalf("ConfirmCredentialBinding: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeFileRead, app.ScopeFileWrite},
		AllowedRoots: []string{"/sandbox", `C:\inetpub`},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	// 1. file_upload requires exactly one of local_path or content_base64
	emptyRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "file_upload",
		Arguments: map[string]any{"site_id": site.ID, "path": "/sandbox/empty.txt"},
	})
	if err != nil || !emptyRes.IsError || !strings.Contains(extractText(emptyRes), "invalid input") {
		t.Fatalf("expected invalid input when neither local_path nor content_base64 is set: err=%v text=%s", err, extractText(emptyRes))
	}
	mcpStageDir := filepath.Join(svc.DownloadsDir(), "mcp", filepath.Base(site.ID))
	if err := os.MkdirAll(mcpStageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mcpStageDir, "src.txt"), []byte("from-local"), 0o600); err != nil {
		t.Fatal(err)
	}
	bothRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "file_upload",
		Arguments: map[string]any{
			"site_id":        site.ID,
			"path":           "/sandbox/both.txt",
			"local_path":     "src.txt",
			"content_base64": base64.StdEncoding.EncodeToString([]byte("inline")),
		},
	})
	if err != nil || !bothRes.IsError || !strings.Contains(extractText(bothRes), "invalid input") {
		t.Fatalf("expected invalid input when both local_path and content_base64 are set: err=%v text=%s", err, extractText(bothRes))
	}

	// 2. file_upload overwrite=false rejects existing path and allows new path
	conflictRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "file_upload",
		Arguments: map[string]any{
			"site_id":        site.ID,
			"path":           "/sandbox/existing.txt",
			"content_base64": base64.StdEncoding.EncodeToString([]byte("overwrite-attempt")),
			"overwrite":      false,
		},
	})
	if err != nil || !conflictRes.IsError || !strings.Contains(extractText(conflictRes), "already_exists") {
		t.Fatalf("expected already_exists for overwrite=false: err=%v text=%s", err, extractText(conflictRes))
	}
	okUpload, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "file_upload",
		Arguments: map[string]any{
			"site_id":    site.ID,
			"path":       "/sandbox/from_local.txt",
			"local_path": "src.txt",
			"overwrite":  false,
		},
	})
	if err != nil || okUpload.IsError {
		t.Fatalf("file_upload local_path with overwrite=false failed: err=%v text=%s", err, extractText(okUpload))
	}

	// 3. file_upload rejects oversized inline content_base64 (> 2 MiB decoded, still inside 4 MiB MCP JSON-RPC HTTP body cap)
	tooLargeB64 := base64.StdEncoding.EncodeToString(make([]byte, (2<<20)+1024))
	largeRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "file_upload",
		Arguments: map[string]any{
			"site_id":        site.ID,
			"path":           "/sandbox/huge.bin",
			"content_base64": tooLargeB64,
		},
	})
	if err != nil || !largeRes.IsError || !strings.Contains(extractText(largeRes), "payload_too_large") {
		t.Fatalf("expected payload_too_large for >2MiB content_base64: err=%v text=%s", err, extractText(largeRes))
	}

	// 4. file_download on Windows remote path extracts basename web.conf cleanly
	winDlRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "file_download",
		Arguments: map[string]any{
			"site_id": site.ID,
			"path":    `C:\inetpub\wwwroot\web.conf`,
		},
	})
	if err != nil || winDlRes.IsError {
		t.Fatalf("file_download windows path failed: err=%v text=%s", err, extractText(winDlRes))
	}
	var dlOut struct {
		LocalPath string `json:"local_path"`
	}
	if err := json.Unmarshal([]byte(extractText(winDlRes)), &dlOut); err != nil {
		t.Fatalf("decode file_download response: %v", err)
	}
	if filepath.Base(dlOut.LocalPath) != "web.conf" {
		t.Fatalf("expected downloaded filename web.conf, got %q", dlOut.LocalPath)
	}
	if raw, err := os.ReadFile(dlOut.LocalPath); err != nil || string(raw) != "<configuration/>" {
		t.Fatalf("downloaded windows file content mismatch: %q err=%v", string(raw), err)
	}
}

func TestMCPDynamicToolPruningBySiteCapabilities(t *testing.T) {
	ctx := context.Background()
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
	defer func() { _ = mcpSrv.Stop(ctx) }()

	listToolNames := func(endpointURL, siteHeader string) map[string]bool {
		t.Helper()
		reqBody := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, strings.NewReader(reqBody))
		if err != nil {
			t.Fatalf("new request: %v", err)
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
		var rpcResp struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
			t.Fatalf("decode tools/list: %v", err)
		}
		out := make(map[string]bool, len(rpcResp.Result.Tools))
		for _, tool := range rpcResp.Result.Tools {
			out[tool.Name] = true
		}
		return out
	}

	// 1. Empty workspace exposes full registry for initial discovery.
	allTools := listToolNames(st.URL, "")
	if !allTools["file_list"] || !allTools["exec_command"] || !allTools["list_plugins"] || !allTools["upgrade_site_transport"] || !allTools["downgrade_site_transport"] {
		t.Fatalf("empty workspace should expose full toolset, got %d tools", len(allTools))
	}

	// 2. Classic ASP-only workspace hides file_*, exec_command, and transport upgrade/downgrade tools.
	aspSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "ASP-Only",
		Runtime:  "asp",
		Endpoint: "http://127.0.0.1:19001/connector.asp",
	})
	if err != nil {
		t.Fatalf("CreateSite(asp): %v", err)
	}
	aspOnlyTools := listToolNames(st.URL, "")
	if aspOnlyTools["file_list"] || aspOnlyTools["file_write"] || aspOnlyTools["file_copy"] || aspOnlyTools["file_archive"] || aspOnlyTools["file_archive_list"] || aspOnlyTools["file_archive_extract"] || aspOnlyTools["exec_command"] || aspOnlyTools["upgrade_site_transport"] || aspOnlyTools["downgrade_site_transport"] {
		t.Fatalf("ASP-only workspace unexpectedly exposed unsupported tools: %+v", aspOnlyTools)
	}
	if !aspOnlyTools["list_sites"] || !aspOnlyTools["check_connection"] || !aspOnlyTools["collect_snapshot"] || !aspOnlyTools["list_plugins"] {
		t.Fatalf("ASP-only workspace missing core tools: %+v", aspOnlyTools)
	}

	// 3. Adding a PHP site exposes file_* and exec_command in workspace union while keeping transport upgrade/downgrade hidden.
	phpSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "PHP-Stateless",
		Runtime:  "php",
		Endpoint: "http://127.0.0.1:19002/connector.php",
	})
	if err != nil {
		t.Fatalf("CreateSite(php): %v", err)
	}
	mixedTools := listToolNames(st.URL, "")
	if !mixedTools["file_list"] || !mixedTools["file_upload"] || !mixedTools["file_copy"] || !mixedTools["file_archive"] || !mixedTools["file_archive_list"] || !mixedTools["file_archive_extract"] || !mixedTools["exec_command"] {
		t.Fatalf("workspace with PHP site should expose file and cmd_exec tools")
	}
	if mixedTools["upgrade_site_transport"] || mixedTools["downgrade_site_transport"] {
		t.Fatalf("workspace without resident stream sites must hide transport tools")
	}
	// Explicit site_id query / header scopes strictly to the targeted site.
	scopedASPQuery := listToolNames(st.URL+"?site_id="+aspSite.ID, "")
	if scopedASPQuery["file_list"] || scopedASPQuery["exec_command"] || scopedASPQuery["upgrade_site_transport"] {
		t.Fatalf("query-scoped ASP site should hide file, cmd_exec, and transport tools")
	}
	scopedASPHeader := listToolNames(st.URL, aspSite.ID)
	if scopedASPHeader["file_list"] || scopedASPHeader["exec_command"] || scopedASPHeader["upgrade_site_transport"] {
		t.Fatalf("header-scoped ASP site should hide file, cmd_exec, and transport tools")
	}

	// 4. Handshaking a resident Java site with stream capability unlocks transport tools for workspace union and that site.
	var javaKeys envelope.DerivedKeys
	var javaEpID [envelope.EndpointIDSize]byte
	javaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		hdr, _, unpackErr := envelope.UnpackFrame(javaKeys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if unpackErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		respPlain, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: "boot-java-mcp",
			Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17", WorkerModel: "resident"},
			Capabilities: handshake.Capabilities{
				MemoryResident:   true,
				WebSocketUpgrade: true,
				ChunkedStreaming: true,
				HostTrack:        "java_servlet",
			},
			BuiltinAPIs: []string{"fs.stat_read", "log.tail"},
		})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		wire, _ := envelope.PackFrame(javaKeys, envelope.Header{
			Mode: hdr.Mode, Flags: envelope.FlagResponse, EndpointID: javaEpID, Nonce: nonce, TraceID: hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	defer javaSrv.Close()

	javaSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Java-Resident",
		Runtime:  "java",
		Endpoint: javaSrv.URL,
	})
	if err != nil {
		t.Fatalf("CreateSite(java): %v", err)
	}
	javaPSK := mustDecodePSK(t, javaSite.PSKHex)
	javaSiteBaseID, err := envelope.DefaultSiteBaseID(javaPSK)
	if err != nil {
		t.Fatalf("DefaultSiteBaseID: %v", err)
	}
	javaKeys, err = envelope.DeriveKeys(javaPSK, javaSiteBaseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	javaEpID = envelope.MakeEndpointID(javaSiteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})

	if _, err := svc.CheckConnection(ctx, app.Actor{Type: "ui"}, javaSite.ID); err != nil {
		t.Fatalf("CheckConnection(java): %v", err)
	}

	wsUnionAfterJava := listToolNames(st.URL, "")
	if !wsUnionAfterJava["upgrade_site_transport"] || !wsUnionAfterJava["downgrade_site_transport"] {
		t.Fatalf("workspace with resident Java stream site should expose transport tools")
	}
	scopedJava := listToolNames(st.URL+"?site_id="+javaSite.ID, "")
	if !scopedJava["file_list"] || !scopedJava["upgrade_site_transport"] || !scopedJava["downgrade_site_transport"] {
		t.Fatalf("scoped Java resident site missing expected tools")
	}
	scopedPHP := listToolNames(st.URL+"?site_id="+phpSite.ID, "")
	if !scopedPHP["file_list"] || scopedPHP["upgrade_site_transport"] || scopedPHP["downgrade_site_transport"] {
		t.Fatalf("scoped PHP site should expose file tools and hide transport tools")
	}

	// 5. Native WebSocket site (ws://) exposes file tools but hides upgrade/downgrade transport tools.
	rawWSSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Java-Raw-WS",
		Runtime:  "java",
		Endpoint: "ws://127.0.0.1:19003/ws",
	})
	if err != nil {
		t.Fatalf("CreateSite(ws): %v", err)
	}
	scopedWS := listToolNames(st.URL+"?site_id="+rawWSSite.ID, "")
	if !scopedWS["file_list"] || scopedWS["upgrade_site_transport"] || scopedWS["downgrade_site_transport"] {
		t.Fatalf("native WebSocket site should expose file tools and hide transport upgrade/downgrade tools")
	}

	// 6. Unknown site_id scope exposes only base platform tools.
	scopedUnknown := listToolNames(st.URL+"?site_id=site_unknown_scope", "")
	if scopedUnknown["file_list"] || scopedUnknown["upgrade_site_transport"] || !scopedUnknown["list_sites"] {
		t.Fatalf("unknown site_id scope should expose only base platform tools")
	}
}

func TestMCPServerStopForcesCloseOnTimeoutAndAllowsRestart(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	mcpSrv := mcpserver.New(svc)

	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Simulate an expired Shutdown context so Stop must fall back to Close and wait for Serve exit.
	expiredCtx, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	_ = mcpSrv.Stop(expiredCtx)

	if got := mcpSrv.Status(); got.Running {
		t.Fatalf("expected MCP server to be stopped after Stop, got %+v", got)
	}

	// Re-starting on the same port must succeed cleanly once Stop has finished closing the listener.
	restarted, err := mcpSrv.Start(st.Address)
	if err != nil {
		t.Fatalf("Restart on %s failed: %v", st.Address, err)
	}
	if !restarted.Running || restarted.Address != st.Address {
		t.Fatalf("unexpected restarted status: %+v", restarted)
	}
	if err := mcpSrv.Stop(ctx); err != nil {
		t.Fatalf("final Stop: %v", err)
	}
}

func TestMCPMultiHopProxyAuthorizationAndDotNetDownloadScript(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcp Start: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(ctx) })

	sess := connectMCP(t, st.URL, issued.Token)
	t.Cleanup(func() { _ = sess.Close() })

	// Create 2-hop upstream chain: hop1 (direct) <- hop2 (via hop1).
	hop1, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "MCPHop1",
		Runtime:  "java",
		Endpoint: "http://127.0.0.1:19831/hop1",
	})
	if err != nil {
		t.Fatalf("CreateSite hop1: %v", err)
	}
	hop2, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:        "MCPHop2",
		Runtime:     "nodejs",
		Endpoint:    "http://127.0.0.1:19832/hop2",
		ProxyMode:   "site_proxy",
		ProxySiteID: hop1.ID,
	})
	if err != nil {
		t.Fatalf("CreateSite hop2: %v", err)
	}

	// 1. Neither hop authorized -> create_site denied with mcp_proxy_site_unauthorized.
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "create_site",
		Arguments: map[string]any{
			"name":          "TargetViaChain",
			"runtime":       "dotnet",
			"endpoint":      "http://127.0.0.1:19833/target",
			"proxy_mode":    "site_proxy",
			"proxy_site_id": hop2.ID,
		},
	})
	if err != nil {
		t.Fatalf("CallTool create_site: %v", err)
	}
	if !res.IsError || !strings.Contains(extractText(res), "mcp_proxy_site_unauthorized") {
		t.Fatalf("expected mcp_proxy_site_unauthorized when no hops authorized, got isError=%v text=%q", res.IsError, extractText(res))
	}

	// 2. Only hop2 authorized (missing hop1) -> still denied!
	if _, err := svc.SetMCPSitePermission(ctx, hop2.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeDiagRead},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission hop2: %v", err)
	}
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "create_site",
		Arguments: map[string]any{
			"name":          "TargetViaChain",
			"runtime":       "dotnet",
			"endpoint":      "http://127.0.0.1:19833/target",
			"proxy_mode":    "site_proxy",
			"proxy_site_id": hop2.ID,
		},
	})
	if err != nil {
		t.Fatalf("CallTool create_site partial auth: %v", err)
	}
	if !res.IsError || !strings.Contains(extractText(res), "mcp_proxy_site_unauthorized") {
		t.Fatalf("expected mcp_proxy_site_unauthorized when hop1 unauthorized, got isError=%v text=%q", res.IsError, extractText(res))
	}

	// 3. Grant hop1 as well -> entire chain authorized -> create_site succeeds!
	if _, err := svc.SetMCPSitePermission(ctx, hop1.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeDiagRead},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission hop1: %v", err)
	}
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "create_site",
		Arguments: map[string]any{
			"name":          "TargetViaChain",
			"runtime":       "dotnet",
			"endpoint":      "http://127.0.0.1:19833/target",
			"proxy_mode":    "site_proxy",
			"proxy_site_id": hop2.ID,
		},
	})
	if err != nil {
		t.Fatalf("CallTool create_site authorized: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected create_site to succeed when full chain authorized, got error: %s", extractText(res))
	}
	var createOut struct {
		Site struct {
			ID              string   `json:"id"`
			ProxyMode       string   `json:"proxy_mode"`
			ProxySiteID     string   `json:"proxy_site_id"`
			ProxyChainDepth int      `json:"proxy_chain_depth"`
			ProxyChainIDs   []string `json:"proxy_chain_ids"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(extractText(res)), &createOut); err != nil {
		t.Fatalf("decode create_site output: %v (raw=%s)", err, extractText(res))
	}
	if createOut.Site.ProxyMode != "site_proxy" || createOut.Site.ProxySiteID != hop2.ID || createOut.Site.ProxyChainDepth != 2 {
		t.Fatalf("unexpected created site proxy metadata: %+v", createOut.Site)
	}

	// 4. Revoke hop1 permission -> update_site pointing to hop2 must be denied.
	if err := svc.RevokeMCPSitePermission(ctx, hop1.ID); err != nil {
		t.Fatalf("RevokeMCPSitePermission hop1: %v", err)
	}
	directSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "DirectTarget",
		Runtime:  "dotnet",
		Endpoint: "http://127.0.0.1:19834/direct",
	})
	if err != nil {
		t.Fatalf("CreateSite directSite: %v", err)
	}
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "update_site",
		Arguments: map[string]any{
			"site_id":       directSite.ID,
			"proxy_mode":    "site_proxy",
			"proxy_site_id": hop2.ID,
		},
	})
	if err != nil {
		t.Fatalf("CallTool update_site: %v", err)
	}
	if !res.IsError || !strings.Contains(extractText(res), "mcp_proxy_site_unauthorized") {
		t.Fatalf("expected mcp_proxy_site_unauthorized on update_site, got isError=%v text=%q", res.IsError, extractText(res))
	}

	// Re-grant hop1 -> update_site succeeds.
	if _, err := svc.SetMCPSitePermission(ctx, hop1.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeDiagRead},
	}); err != nil {
		t.Fatalf("re-grant hop1: %v", err)
	}
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "update_site",
		Arguments: map[string]any{
			"site_id":       directSite.ID,
			"proxy_mode":    "site_proxy",
			"proxy_site_id": hop2.ID,
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("expected update_site to succeed when chain authorized, err=%v text=%s", err, extractText(res))
	}

	// 5. download_script with dotnet_options returns target_tier & preferred_cipher_suite.
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "download_script",
		Arguments: map[string]any{
			"site_id": directSite.ID,
			"profile": "aspnet-core",
			"dotnet_options": map[string]any{
				"target_version": "net8",
			},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("download_script dotnet net8 failed: err=%v text=%s", err, extractText(res))
	}
	var dlOut struct {
		TargetTier           string `json:"target_tier"`
		PreferredCipherSuite uint8  `json:"preferred_cipher_suite"`
	}
	if err := json.Unmarshal([]byte(extractText(res)), &dlOut); err != nil {
		t.Fatalf("decode download_script output: %v (raw=%s)", err, extractText(res))
	}
	if dlOut.TargetTier != "net8_modern" || dlOut.PreferredCipherSuite != 1 {
		t.Fatalf("unexpected download_script dotnet net8 metadata: %+v", dlOut)
	}

	// Invalid dotnet_options combination (iis-ashx + net8) must error.
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "download_script",
		Arguments: map[string]any{
			"site_id": directSite.ID,
			"profile": "iis-ashx",
			"dotnet_options": map[string]any{
				"target_version": "net8",
			},
		},
	})
	if err != nil || !res.IsError {
		t.Fatalf("expected error for iis-ashx + net8, err=%v isError=%v text=%s", err, res.IsError, extractText(res))
	}
}

func TestMCPConnectSiteDiagReadGate(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcp Start: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(ctx) })

	sess := connectMCP(t, st.URL, issued.Token)

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "DiagReadGateSite",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk := mustDecodePSK(t, site.PSKHex)

	var diagCalls atomic.Int32
	fakeTarget := startFakeNNEPServer(t, psk, func(_ context.Context, kv map[string][]byte) (map[string][]byte, bool) {
		if string(kv["op"]) == session.OpPluginExec && string(kv["plugin_id"]) == "diag.sys_info" {
			diagCalls.Add(1)
			reqAlloc := int64(2048)
			snapBody, _ := json.Marshal(&diag.SysInfoSnapshot{
				SchemaVersion: "1.0",
				Runtime: diag.RuntimeInfo{
					Language:        "php",
					LanguageVersion: "8.3.0",
					SAPIOrHost:      "fpm-fcgi",
				},
				Host: diag.HostInfo{
					OSFamily: "linux",
					Arch:     "amd64",
					Hostname: "diag-gate-host",
				},
				Memory: &diag.MemoryInfo{
					Model:                 diag.MemoryModelRequestScoped,
					RequestAllocatedBytes: &reqAlloc,
				},
			})
			resKV := map[string]any{
				"schema": []byte("1.0"),
				"data":   snapBody,
			}
			encRes, _ := ntlv.EncodeMap(resKV)
			return map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("php"),
				"plugin_id":  []byte("diag.sys_info"),
				"plugin_ver": []byte("1.0.0"),
				"result":     encRes,
			}, true
		}
		return nil, false
	})

	ep := fakeTarget.URL
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &ep}); err != nil {
		t.Fatalf("UpdateSite endpoint: %v", err)
	}

	// 1. Zero permissions: collect_snapshot denied, connect_site verifies connectivity without running diag.sys_info.
	collectRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "collect_snapshot",
		Arguments: map[string]any{"site_id": site.ID},
	})
	if err != nil {
		t.Fatalf("collect_snapshot protocol error: %v", err)
	}
	if !collectRes.IsError || !strings.Contains(extractText(collectRes), "authorization_required") {
		t.Fatalf("expected collect_snapshot authorization_required, got isError=%v text=%q", collectRes.IsError, extractText(collectRes))
	}

	connRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "connect_site",
		Arguments: map[string]any{"site_id": site.ID},
	})
	if err != nil {
		t.Fatalf("connect_site protocol error: %v", err)
	}
	if connRes.IsError {
		t.Fatalf("connect_site should still verify connectivity without diag:read, got error: %s", extractText(connRes))
	}
	var connOut struct {
		OK              bool   `json:"ok"`
		AutoCollected   bool   `json:"auto_collected"`
		AutoCollectErr  string `json:"auto_collect_error"`
		InitialSnapshot any    `json:"initial_snapshot"`
	}
	if err := json.Unmarshal([]byte(extractText(connRes)), &connOut); err != nil {
		t.Fatalf("decode connect_site response: %v (raw=%s)", err, extractText(connRes))
	}
	if !connOut.OK || connOut.AutoCollected || connOut.AutoCollectErr != "authorization_required" || connOut.InitialSnapshot != nil {
		t.Fatalf("unexpected connect_site output without diag:read: %+v", connOut)
	}
	if got := diagCalls.Load(); got != 0 {
		t.Fatalf("expected 0 diag.sys_info executions without diag:read, got %d", got)
	}
	snaps, err := svc.ListSnapshotMetas(ctx, site.ID, 10)
	if err != nil {
		t.Fatalf("ListSnapshotMetas: %v", err)
	}
	if len(snaps) != 0 {
		t.Fatalf("expected 0 snapshots created without diag:read, got %d", len(snaps))
	}

	// Verify denied diag.collect activity was logged.
	logs, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{SiteID: site.ID, Limit: 20})
	if err != nil {
		t.Fatalf("ListActivityFiltered: %v", err)
	}
	foundDiagDenied := false
	for _, entry := range logs {
		if entry.ActorType == "mcp" && entry.Action == "diag.collect" && entry.Decision == "deny" && entry.ResultCode == "authorization_required" {
			foundDiagDenied = true
			break
		}
	}
	if !foundDiagDenied {
		t.Fatalf("expected denied diag.collect MCP activity log, got %+v", logs)
	}

	// 2. Expired diag:read permission -> connect_site still skips auto-collection with authorization_expired.
	past := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:    []string{app.ScopeDiagRead},
		ExpiresAt: &past,
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(expired): %v", err)
	}
	connRes, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "connect_site",
		Arguments: map[string]any{"site_id": site.ID},
	})
	if err != nil || connRes.IsError {
		t.Fatalf("connect_site with expired diag:read failed: err=%v text=%s", err, extractText(connRes))
	}
	connOut = struct {
		OK              bool   `json:"ok"`
		AutoCollected   bool   `json:"auto_collected"`
		AutoCollectErr  string `json:"auto_collect_error"`
		InitialSnapshot any    `json:"initial_snapshot"`
	}{}
	if err := json.Unmarshal([]byte(extractText(connRes)), &connOut); err != nil {
		t.Fatalf("decode connect_site expired response: %v (raw=%s)", err, extractText(connRes))
	}
	if !connOut.OK || connOut.AutoCollected || connOut.AutoCollectErr != "authorization_expired" {
		t.Fatalf("unexpected connect_site output with expired diag:read: %+v", connOut)
	}
	if got := diagCalls.Load(); got != 0 {
		t.Fatalf("expected 0 diag.sys_info executions with expired diag:read, got %d", got)
	}

	// 3. Active diag:read permission -> connect_site auto-collects and saves snapshot.
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:         []string{app.ScopeDiagRead},
		ClearExpiresAt: true,
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(active): %v", err)
	}
	connRes, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "connect_site",
		Arguments: map[string]any{"site_id": site.ID},
	})
	if err != nil || connRes.IsError {
		t.Fatalf("connect_site with diag:read failed: err=%v text=%s", err, extractText(connRes))
	}
	connOut = struct {
		OK              bool   `json:"ok"`
		AutoCollected   bool   `json:"auto_collected"`
		AutoCollectErr  string `json:"auto_collect_error"`
		InitialSnapshot any    `json:"initial_snapshot"`
	}{}
	if err := json.Unmarshal([]byte(extractText(connRes)), &connOut); err != nil {
		t.Fatalf("decode connect_site authorized response: %v (raw=%s)", err, extractText(connRes))
	}
	if !connOut.OK || !connOut.AutoCollected || connOut.AutoCollectErr != "" || connOut.InitialSnapshot == nil {
		t.Fatalf("expected auto_collected=true with diag:read, got %+v", connOut)
	}
	if got := diagCalls.Load(); got != 1 {
		t.Fatalf("expected 1 diag.sys_info execution with diag:read, got %d", got)
	}
	snaps, err = svc.ListSnapshotMetas(ctx, site.ID, 10)
	if err != nil {
		t.Fatalf("ListSnapshotMetas after authorized connect: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("expected 1 snapshot after authorized connect, got %d", len(snaps))
	}

	// 4. Desktop/admin actor still auto-collects on a fresh site without any MCP permissions.
	adminSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "AdminAutoCollectSite",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite(adminSite): %v", err)
	}
	adminPSK := mustDecodePSK(t, adminSite.PSKHex)
	adminTarget := startFakeNNEPServer(t, adminPSK, func(_ context.Context, kv map[string][]byte) (map[string][]byte, bool) {
		if string(kv["op"]) == session.OpPluginExec && string(kv["plugin_id"]) == "diag.sys_info" {
			snapBody, _ := json.Marshal(&diag.SysInfoSnapshot{
				SchemaVersion: "1.0",
				Runtime:       diag.RuntimeInfo{Language: "php", LanguageVersion: "8.3.0"},
				Host:          diag.HostInfo{OSFamily: "linux", Arch: "amd64", Hostname: "admin-host"},
			})
			encRes, _ := ntlv.EncodeMap(map[string]any{"schema": []byte("1.0"), "data": snapBody})
			return map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("php"),
				"plugin_id":  []byte("diag.sys_info"),
				"plugin_ver": []byte("1.0.0"),
				"result":     encRes,
			}, true
		}
		return nil, false
	})
	adminEP := adminTarget.URL
	if _, err := svc.UpdateSite(ctx, adminSite.ID, app.UpdateSiteInput{Endpoint: &adminEP}); err != nil {
		t.Fatalf("UpdateSite(adminSite): %v", err)
	}
	adminRes, err := svc.ConnectSite(ctx, app.AdminActor(), adminSite.ID)
	if err != nil {
		t.Fatalf("ConnectSite(AdminActor): %v", err)
	}
	if !adminRes.AutoCollected || adminRes.AutoCollectErr != "" || adminRes.InitialSnapshot == nil {
		t.Fatalf("expected AdminActor ConnectSite to auto-collect, got %+v", adminRes)
	}
}

func TestMCPNetworkToolsProxyChainPermission(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcp Start: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(ctx) })

	sess := connectMCP(t, st.URL, issued.Token)

	// Build 2-hop proxy chain: hop1 <- hop2 <- downstream.
	hop1, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "NetProxyHop1",
		Runtime:  "java",
		Endpoint: "http://127.0.0.1:19941/hop1",
	})
	if err != nil {
		t.Fatalf("CreateSite hop1: %v", err)
	}
	hop2, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:        "NetProxyHop2",
		Runtime:     "nodejs",
		Endpoint:    "http://127.0.0.1:19942/hop2",
		ProxyMode:   "site_proxy",
		ProxySiteID: hop1.ID,
	})
	if err != nil {
		t.Fatalf("CreateSite hop2: %v", err)
	}
	downstream, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:        "NetProxyDownstream",
		Runtime:     "nodejs",
		Endpoint:    "http://127.0.0.1:19943/downstream",
		ProxyMode:   "site_proxy",
		ProxySiteID: hop2.ID,
	})
	if err != nil {
		t.Fatalf("CreateSite downstream: %v", err)
	}

	// Grant downstream & hop2, but leave hop1 unauthorized.
	if _, err := svc.SetMCPSitePermission(ctx, downstream.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeDiagRead},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission downstream: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, hop2.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeDiagRead},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission hop2: %v", err)
	}

	networkTools := []struct {
		name string
		args map[string]any
	}{
		{"check_connection", map[string]any{"site_id": downstream.ID}},
		{"connect_site", map[string]any{"site_id": downstream.ID}},
		{"upgrade_site_transport", map[string]any{"site_id": downstream.ID, "preferred": "auto"}},
		{"downgrade_site_transport", map[string]any{"site_id": downstream.ID}},
	}

	assertDeniedAll := func(label string) {
		t.Helper()
		for _, tc := range networkTools {
			res, callErr := sess.CallTool(ctx, &mcp.CallToolParams{
				Name:      tc.name,
				Arguments: tc.args,
			})
			if callErr != nil {
				t.Fatalf("%s (%s) protocol error: %v", tc.name, label, callErr)
			}
			text := extractText(res)
			if !res.IsError || !strings.Contains(text, "mcp_proxy_site_unauthorized") {
				t.Fatalf("%s (%s): expected mcp_proxy_site_unauthorized, got isError=%v text=%q", tc.name, label, res.IsError, text)
			}
		}
	}

	// 1. Missing upstream hop1 permission -> all four tools must fail with mcp_proxy_site_unauthorized.
	assertDeniedAll("hop1-missing")

	// 2. Expired upstream hop1 permission -> all four tools must still fail with mcp_proxy_site_unauthorized.
	past := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	if _, err := svc.SetMCPSitePermission(ctx, hop1.ID, app.MCPSitePermissionInput{
		Scopes:    []string{app.ScopeDiagRead},
		ExpiresAt: &past,
	}); err != nil {
		t.Fatalf("SetMCPSitePermission hop1 expired: %v", err)
	}
	assertDeniedAll("hop1-expired")

	// Verify denials were recorded in activity log for all four tools.
	logs, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{SiteID: downstream.ID, Limit: 50})
	if err != nil {
		t.Fatalf("ListActivityFiltered: %v", err)
	}
	seenActions := map[string]bool{}
	for _, entry := range logs {
		if entry.ActorType == "mcp" && entry.Decision == "deny" && entry.ResultCode == "mcp_proxy_site_unauthorized" {
			seenActions[entry.Action] = true
		}
	}
	for _, tc := range networkTools {
		wantAction := "mcp." + tc.name
		if !seenActions[wantAction] {
			t.Fatalf("expected denied activity log for %s, got seen=%v", wantAction, seenActions)
		}
	}

	// 3. Unknown site_id still returns ErrAccessDenied uniformly without leaking site existence.
	for _, tc := range networkTools {
		res, callErr := sess.CallTool(ctx, &mcp.CallToolParams{
			Name:      tc.name,
			Arguments: map[string]any{"site_id": "site_does_not_exist"},
		})
		if callErr != nil {
			t.Fatalf("%s (unknown) protocol error: %v", tc.name, callErr)
		}
		if !res.IsError || extractText(res) != app.ErrAccessDenied.Error() {
			t.Fatalf("%s (unknown): expected %q, got isError=%v text=%q", tc.name, app.ErrAccessDenied.Error(), res.IsError, extractText(res))
		}
	}
}

func TestMCPSiteRelayPipelineFields(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	sess := connectMCP(t, st.URL, issued.Token)

	builtins := relay.BuiltinPipelines()
	builtinID := builtins[0].ID

	// 1. create_site with relay_pipeline_id & relay_vars
	createRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "create_site",
		Arguments: map[string]any{
			"name":              "MCP-Relay-Site",
			"runtime":           "php",
			"relay_pipeline_id": builtinID,
			"relay_vars":        map[string]string{"token_endpoint": "/csrf", "secret": "raw-relay-secret"},
		},
	})
	if err != nil || createRes.IsError {
		t.Fatalf("create_site with relay: err=%v text=%s", err, extractText(createRes))
	}
	var createWrap struct {
		Site struct {
			ID              string              `json:"id"`
			RelayPipelineID string              `json:"relay_pipeline_id"`
			RelayPipeline   *relay.PipelineSpec `json:"relay_pipeline"`
			RelayVars       map[string]string   `json:"relay_vars"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(extractText(createRes)), &createWrap); err != nil {
		t.Fatalf("decode create_site: %v", err)
	}
	if createWrap.Site.RelayPipelineID != builtinID || createWrap.Site.RelayPipeline == nil || createWrap.Site.RelayVars["secret"] != "raw-relay-secret" {
		t.Fatalf("unexpected create_site relay fields: %+v", createWrap.Site)
	}
	siteID := createWrap.Site.ID

	// 2. get_site returns relay_pipeline_id, relay_pipeline, and plaintext relay_vars
	getRes, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "get_site", Arguments: map[string]any{"site_id": siteID}})
	if err != nil || getRes.IsError {
		t.Fatalf("get_site: err=%v text=%s", err, extractText(getRes))
	}
	if !strings.Contains(extractText(getRes), "raw-relay-secret") || !strings.Contains(extractText(getRes), builtinID) {
		t.Fatalf("get_site missing relay fields: %s", extractText(getRes))
	}

	// 3. list_sites returns relay_pipeline_id and relay_vars
	listRes, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "list_sites", Arguments: map[string]any{}})
	if err != nil || listRes.IsError {
		t.Fatalf("list_sites: err=%v text=%s", err, extractText(listRes))
	}
	if !strings.Contains(extractText(listRes), "raw-relay-secret") || !strings.Contains(extractText(listRes), builtinID) {
		t.Fatalf("list_sites missing relay fields: %s", extractText(listRes))
	}

	// 4. update_site updates relay_vars and then clears relay_pipeline_id with ""
	updVarsRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "update_site",
		Arguments: map[string]any{
			"site_id":    siteID,
			"relay_vars": map[string]string{"token_endpoint": "/csrf-v2"},
		},
	})
	if err != nil || updVarsRes.IsError {
		t.Fatalf("update_site relay_vars: err=%v text=%s", err, extractText(updVarsRes))
	}
	if !strings.Contains(extractText(updVarsRes), "/csrf-v2") {
		t.Fatalf("update_site did not persist updated relay_vars: %s", extractText(updVarsRes))
	}

	clearRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "update_site",
		Arguments: map[string]any{
			"site_id":           siteID,
			"relay_pipeline_id": "",
		},
	})
	if err != nil || clearRes.IsError {
		t.Fatalf("update_site clear relay: err=%v text=%s", err, extractText(clearRes))
	}
	var clearWrap struct {
		Site struct {
			RelayPipelineID string            `json:"relay_pipeline_id"`
			RelayVars       map[string]string `json:"relay_vars"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(extractText(clearRes)), &clearWrap); err != nil {
		t.Fatalf("decode clear response: %v", err)
	}
	if clearWrap.Site.RelayPipelineID != "" || len(clearWrap.Site.RelayVars) != 0 {
		t.Fatalf("expected cleared relay binding, got %+v", clearWrap.Site)
	}
}
