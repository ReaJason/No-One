package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

type mcpDesktopConnectorFixture struct {
	fs       *sessiontest.FullServer
	siteID   string
	runtime  string
	requests atomic.Int32
	execs    atomic.Int32

	mu       sync.Mutex
	response map[string]string
	lastArgs map[string]string
}

func (f *mcpDesktopConnectorFixture) handle(_ context.Context, request map[string]any) map[string]any {
	op, _ := ntlv.GetString(request, "op")
	switch op {
	case "plugin_list":
		return map[string]any{
			"status":      "ok",
			"runtime":     f.runtime,
			"cache_mode":  "vm_context",
			"plugins":     []any{},
			"cache_count": int64(0),
		}
	case "plugin_load":
		pluginID, _ := ntlv.GetString(request, "plugin_id")
		pluginVer, _ := ntlv.GetString(request, "plugin_ver")
		return map[string]any{
			"status":     "ok",
			"runtime":    f.runtime,
			"plugin_id":  pluginID,
			"plugin_ver": pluginVer,
		}
	case "plugin_exec":
		f.execs.Add(1)
		pluginID, _ := ntlv.GetString(request, "plugin_id")
		pluginVer, _ := ntlv.GetString(request, "plugin_ver")
		rawArgs, _ := ntlv.GetMap(request, "args")
		args := make(map[string]string, len(rawArgs))
		for key, value := range rawArgs {
			args[key] = ntlv.ScalarString(value)
		}
		f.mu.Lock()
		f.lastArgs = args
		data := make(map[string]any, len(f.response))
		for key, value := range f.response {
			data[key] = value
		}
		f.mu.Unlock()
		if args["inline"] != "1" {
			data["inline_included"] = "0"
			delete(data, "image_base64")
		}
		return map[string]any{
			"status":      "ok",
			"runtime":     f.runtime,
			"plugin_id":   pluginID,
			"plugin_ver":  pluginVer,
			"duration_ms": int64(5),
			"data":        data,
		}
	case "plugin_unload":
		return map[string]any{"status": "ok", "runtime": f.runtime, "unloaded": int64(1)}
	default:
		return map[string]any{"status": "ok"}
	}
}

func (f *mcpDesktopConnectorFixture) setResponse(response map[string]string) {
	f.mu.Lock()
	f.response = response
	f.mu.Unlock()
}

func (f *mcpDesktopConnectorFixture) execArgs() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]string, len(f.lastArgs))
	maps.Copy(out, f.lastArgs)
	return out
}

func newMCPDesktopConnectorFixture(t *testing.T, svc *app.Service, runtimeName, osName, pathSep, version string) *mcpDesktopConnectorFixture {
	t.Helper()
	psk := bytes.Repeat([]byte{0x6b}, envelope.KeySize)
	tier := handshake.RuntimeTierNode16
	switch runtimeName {
	case "java":
		tier = handshake.RuntimeTierJava8
	case "dotnet":
		tier = handshake.RuntimeTierNet8
	}
	fixture := &mcpDesktopConnectorFixture{
		runtime:  runtimeName,
		response: map[string]string{"ok": "1"},
	}
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeTier:     tier,
		RuntimeLanguage: runtimeName,
		RuntimeVersion:  version,
		RuntimeOS:       osName,
		RuntimeArch:     "amd64",
		RuntimePathSep:  pathSep,
		Handler:         fixture.handle,
	})
	fixture.fs = fs
	originalHandler := fs.HTTPServer.Config.Handler
	fs.HTTPServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.requests.Add(1)
		originalHandler.ServeHTTP(w, r)
	})

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "mcp-desktop-" + runtimeName + "-" + strings.ReplaceAll(t.Name(), "/", "-"),
		Runtime:  runtimeName,
		Endpoint: fs.HTTPServer.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite(%s): %v", runtimeName, err)
	}
	fixture.siteID = site.ID
	if _, err := svc.CheckConnection(context.Background(), app.AdminActor(), site.ID); err != nil {
		t.Fatalf("CheckConnection(%s): %v", runtimeName, err)
	}
	fixture.requests.Store(0)
	return fixture
}

type desktopMCPEnv struct {
	svc     *app.Service
	sess    *mcp.ClientSession
	fixture *mcpDesktopConnectorFixture
}

func startTestMCPSession(t *testing.T, svc *app.Service) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start MCP server: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(context.Background()) })
	return connectMCP(t, st.URL, issued.Token)
}

func newDesktopMCPEnv(t *testing.T, runtimeName, osName, pathSep, version string, roots []string) *desktopMCPEnv {
	t.Helper()
	svc := openTestApp(t)
	fixture := newMCPDesktopConnectorFixture(t, svc, runtimeName, osName, pathSep, version)
	if _, err := svc.SetMCPSitePermission(context.Background(), fixture.siteID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopePluginManage},
		AllowedRoots: roots,
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	return &desktopMCPEnv{
		svc:     svc,
		sess:    startTestMCPSession(t, svc),
		fixture: fixture,
	}
}

func TestDesktopScreenshotMCPRuntimeProjection(t *testing.T) {
	cases := []struct {
		runtime string
		want    bool
	}{
		{"java", true},
		{"dotnet", true},
		{"php", false},
		{"nodejs", false},
		{"asp", false},
	}
	for _, tc := range cases {
		t.Run(tc.runtime, func(t *testing.T) {
			ctx := context.Background()
			svc := openTestApp(t)
			site, err := svc.CreateSite(ctx, app.CreateSiteInput{
				Name:    "mcp-desktop-projection-" + tc.runtime,
				Runtime: tc.runtime,
			})
			if err != nil {
				t.Fatalf("CreateSite: %v", err)
			}
			sess := startTestMCPSession(t, svc)
			listed, err := sess.ListTools(ctx, &mcp.ListToolsParams{})
			if err != nil {
				t.Fatalf("ListTools: %v", err)
			}
			listedDesktop := false
			for _, tool := range listed.Tools {
				if tool.Name == "capture_desktop" {
					listedDesktop = true
					break
				}
			}
			if listedDesktop != tc.want {
				t.Fatalf("tools/list capture_desktop = %v, want %v", listedDesktop, tc.want)
			}

			raw := callToolOK(t, ctx, sess, "get_site", map[string]any{"site_id": site.ID})
			var payload struct {
				Site struct {
					SupportedTools []string `json:"supported_tools"`
				} `json:"site"`
			}
			if err := json.Unmarshal([]byte(raw), &payload); err != nil {
				t.Fatalf("decode get_site: %v", err)
			}
			siteDesktop := slices.Contains(payload.Site.SupportedTools, "capture_desktop")
			if siteDesktop != tc.want {
				t.Fatalf("get_site.supported_tools capture_desktop = %v, want %v", siteDesktop, tc.want)
			}
		})
	}
}

func TestMCPCaptureDesktopDefaultInlineOffAndInlineImage(t *testing.T) {
	cases := []struct {
		name    string
		runtime string
		osName  string
		pathSep string
		version string
		root    string
		output  string
	}{
		{
			name:    "java-linux",
			runtime: "java",
			osName:  "Linux",
			pathSep: "/",
			version: "1.8.0_342",
			root:    "/var/tmp/desktop-shots",
			output:  "/var/tmp/desktop-shots/shot.png",
		},
		{
			name:    "dotnet-windows",
			runtime: "dotnet",
			osName:  "Windows",
			pathSep: `\`,
			version: "8.0.0",
			root:    `C:\desktop-shots`,
			output:  `C:\desktop-shots\shot.png`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			env := newDesktopMCPEnv(t, tc.runtime, tc.osName, tc.pathSep, tc.version, []string{tc.root})
			pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
			encoded := base64.StdEncoding.EncodeToString(pngBytes)
			env.fixture.setResponse(map[string]string{
				"ok":               "1",
				"action":           "capture",
				"runtime":          tc.runtime,
				"path":             tc.output,
				"format":           "png",
				"width":            "1280",
				"height":           "720",
				"file_size":        strconv.Itoa(len(pngBytes)),
				"sha256":           strings.Repeat("a", 64),
				"temporary":        "0",
				"inline_included":  "1",
				"max_inline_bytes": "262144",
				"image_base64":     encoded,
			})

			res, err := env.sess.CallTool(ctx, &mcp.CallToolParams{
				Name: "capture_desktop",
				Arguments: map[string]any{
					"site_id":     env.fixture.siteID,
					"action":      "capture",
					"target":      "primary",
					"output_path": tc.output,
				},
			})
			if err != nil || res.IsError {
				t.Fatalf("default capture failed: err=%v text=%s", err, extractText(res))
			}
			result := structuredDesktopResult(t, res)
			if result["inline_included"] != "0" {
				t.Fatalf("default inline_included = %v, want 0", result["inline_included"])
			}
			if _, exists := result["image_base64"]; exists {
				t.Fatalf("default capture unexpectedly returned image_base64")
			}
			if image := firstImageContent(res); image != nil {
				t.Fatalf("default capture unexpectedly returned image content")
			}
			for key, want := range map[string]string{
				"path":    tc.output,
				"format":  "png",
				"width":   "1280",
				"height":  "720",
				"sha256":  strings.Repeat("a", 64),
				"runtime": tc.runtime,
			} {
				if result[key] != want {
					t.Fatalf("default result[%q] = %v, want %q", key, result[key], want)
				}
			}
			args := env.fixture.execArgs()
			for key, want := range map[string]string{
				"action":        "capture",
				"target":        "primary",
				"output_path":   tc.output,
				"allowed_roots": tc.root,
				"inline":        "0",
			} {
				if args[key] != want {
					t.Fatalf("default target arg %q = %q, want %q", key, args[key], want)
				}
			}

			res, err = env.sess.CallTool(ctx, &mcp.CallToolParams{
				Name: "capture_desktop",
				Arguments: map[string]any{
					"site_id":          env.fixture.siteID,
					"action":           "capture",
					"output_path":      tc.output,
					"overwrite":        true,
					"inline":           true,
					"max_inline_bytes": 262144,
				},
			})
			if err != nil || res.IsError {
				t.Fatalf("inline capture failed: err=%v text=%s", err, extractText(res))
			}
			result = structuredDesktopResult(t, res)
			if result["inline_included"] != "1" || result["image_base64"] != encoded {
				t.Fatalf("inline result = %v", result)
			}
			image := firstImageContent(res)
			if image == nil {
				t.Fatalf("inline capture missing MCP image content")
			}
			if image.MIMEType != "image/png" || !bytes.Equal(image.Data, pngBytes) {
				t.Fatalf("image content MIME=%q bytes=%x", image.MIMEType, image.Data)
			}
			args = env.fixture.execArgs()
			for key, want := range map[string]string{
				"inline":           "1",
				"overwrite":        "1",
				"max_inline_bytes": "262144",
			} {
				if args[key] != want {
					t.Fatalf("inline target arg %q = %q, want %q", key, args[key], want)
				}
			}
		})
	}
}

func TestMCPCaptureDesktopMaxInlineBytesZeroRejected(t *testing.T) {
	ctx := context.Background()
	env := newDesktopMCPEnv(t, "java", "Linux", "/", "1.8.0_342", nil)
	env.fixture.setResponse(map[string]string{
		"ok":               "1",
		"action":           "capture",
		"runtime":          "java",
		"path":             "/tmp/desktop.png",
		"inline_included":  "1",
		"max_inline_bytes": "262144",
	})
	res, err := env.sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "capture_desktop",
		Arguments: map[string]any{
			"site_id":          env.fixture.siteID,
			"action":           "capture",
			"inline":           true,
			"max_inline_bytes": 0,
		},
	})
	if err != nil {
		t.Fatalf("CallTool protocol error: %v", err)
	}
	if !res.IsError || !strings.Contains(extractText(res), "invalid input") ||
		!strings.Contains(extractText(res), "max_inline_bytes") {
		t.Fatalf("max_inline_bytes=0 result: IsError=%v text=%q", res.IsError, extractText(res))
	}
	if env.fixture.requests.Load() != 0 || env.fixture.execs.Load() != 0 {
		t.Fatalf("invalid max_inline_bytes dispatched requests=%d execs=%d",
			env.fixture.requests.Load(), env.fixture.execs.Load())
	}
	cache, err := env.svc.QuerySitePluginsCache(ctx, env.fixture.siteID, store.PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: store.PluginHistoryResponseAll,
	})
	if err != nil {
		t.Fatalf("QuerySitePluginsCache: %v", err)
	}
	if len(cache.History) == 0 || cache.History[0].HasResponse ||
		!strings.Contains(cache.History[0].ErrorMessage, "max_inline_bytes") {
		t.Fatalf("failed history = %+v", cache.History)
	}
	requireDeniedActivity(t, env.svc, env.fixture.siteID, "plugin.exec", "invalid_input", "")
}

func TestMCPDesktopScreenshotAllowedRootsRejectedBeforeDispatch(t *testing.T) {
	const (
		root    = "/var/tmp/desktop-allowed"
		outside = "/var/tmp/desktop-outside/shot.png"
	)
	cases := []struct {
		name  string
		args  func(siteID string) map[string]any
		audit string
	}{
		{
			name: "capture_desktop",
			args: func(siteID string) map[string]any {
				return map[string]any{
					"site_id":     siteID,
					"action":      "capture",
					"output_path": outside,
				}
			},
			audit: "mcp.capture_desktop",
		},
		{
			name: "exec_plugin",
			args: func(siteID string) map[string]any {
				return map[string]any{
					"site_id":   siteID,
					"plugin_id": assets.PluginIDDesktopScreenshot,
					"args": map[string]string{
						"action":      "capture",
						"output_path": outside,
					},
				}
			},
			audit: "mcp.exec_plugin",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			env := newDesktopMCPEnv(t, "java", "Linux", "/", "1.8.0_342", []string{root})
			res, err := env.sess.CallTool(ctx, &mcp.CallToolParams{
				Name:      tc.name,
				Arguments: tc.args(env.fixture.siteID),
			})
			if err != nil {
				t.Fatalf("CallTool protocol error: %v", err)
			}
			text := extractText(res)
			if !res.IsError || !strings.Contains(text, "permission_denied") ||
				!strings.Contains(text, "path_outside_allowed_roots") {
				t.Fatalf("tool result: IsError=%v text=%q", res.IsError, text)
			}
			if env.fixture.requests.Load() != 0 || env.fixture.execs.Load() != 0 {
				t.Fatalf("path denial dispatched requests=%d execs=%d",
					env.fixture.requests.Load(), env.fixture.execs.Load())
			}
			requireDeniedActivity(t, env.svc, env.fixture.siteID, tc.audit, "permission_denied", "path_outside_allowed_roots")
			cache, err := env.svc.QuerySitePluginsCache(ctx, env.fixture.siteID, store.PluginActionHistoryQuery{
				Limit:        10,
				ResponseMode: store.PluginHistoryResponseAll,
			})
			if err != nil {
				t.Fatalf("QuerySitePluginsCache: %v", err)
			}
			if len(cache.History) != 0 {
				t.Fatalf("pre-dispatch path denial created plugin history: %+v", cache.History)
			}
		})
	}
}

func TestMCPExecPluginDesktopScreenshotSharedValidationPreflightAndToolkitBoundary(t *testing.T) {
	const root = "/var/tmp/desktop-allowed"
	const output = "/var/tmp/desktop-allowed/shot.png"
	t.Run("invalid-max-inline", func(t *testing.T) {
		ctx := context.Background()
		env := newDesktopMCPEnv(t, "java", "Linux", "/", "1.8.0_342", []string{root})
		res, err := env.sess.CallTool(ctx, &mcp.CallToolParams{
			Name: "exec_plugin",
			Arguments: map[string]any{
				"site_id":   env.fixture.siteID,
				"plugin_id": assets.PluginIDDesktopScreenshot,
				"args": map[string]string{
					"action":           "capture",
					"output_path":      output,
					"inline":           "1",
					"max_inline_bytes": "0",
				},
			},
		})
		if err != nil {
			t.Fatalf("CallTool protocol error: %v", err)
		}
		if !res.IsError || !strings.Contains(extractText(res), "invalid input") ||
			!strings.Contains(extractText(res), "max_inline_bytes") {
			t.Fatalf("exec_plugin invalid max result: IsError=%v text=%q", res.IsError, extractText(res))
		}
		if env.fixture.requests.Load() != 0 || env.fixture.execs.Load() != 0 {
			t.Fatalf("invalid exec_plugin args dispatched requests=%d execs=%d",
				env.fixture.requests.Load(), env.fixture.execs.Load())
		}
		cache, err := env.svc.QuerySitePluginsCache(ctx, env.fixture.siteID, store.PluginActionHistoryQuery{
			Limit:        10,
			ResponseMode: store.PluginHistoryResponseAll,
		})
		if err != nil {
			t.Fatalf("QuerySitePluginsCache: %v", err)
		}
		if len(cache.History) == 0 || cache.History[0].HasResponse ||
			!strings.Contains(cache.History[0].ErrorMessage, "max_inline_bytes") {
			t.Fatalf("failed history = %+v", cache.History)
		}
		requireDeniedActivity(t, env.svc, env.fixture.siteID, "plugin.exec", "invalid_input", "")
	})

	t.Run("unsupported-platform-preflight", func(t *testing.T) {
		ctx := context.Background()
		env := newDesktopMCPEnv(t, "dotnet", "Linux", "/", "8.0.0", []string{root})
		res, err := env.sess.CallTool(ctx, &mcp.CallToolParams{
			Name: "exec_plugin",
			Arguments: map[string]any{
				"site_id":   env.fixture.siteID,
				"plugin_id": assets.PluginIDDesktopScreenshot,
				"args": map[string]string{
					"action":      "probe",
					"output_path": output,
				},
			},
		})
		if err != nil {
			t.Fatalf("CallTool protocol error: %v", err)
		}
		if !res.IsError || !strings.Contains(extractText(res), "unsupported_platform") {
			t.Fatalf("exec_plugin unsupported platform result: IsError=%v text=%q", res.IsError, extractText(res))
		}
		if env.fixture.requests.Load() != 0 || env.fixture.execs.Load() != 0 {
			t.Fatalf("unsupported platform dispatched requests=%d execs=%d",
				env.fixture.requests.Load(), env.fixture.execs.Load())
		}
		cache, err := env.svc.QuerySitePluginsCache(ctx, env.fixture.siteID, store.PluginActionHistoryQuery{
			Limit:        10,
			ResponseMode: store.PluginHistoryResponseAll,
		})
		if err != nil {
			t.Fatalf("QuerySitePluginsCache: %v", err)
		}
		if len(cache.History) == 0 || cache.History[0].HasResponse ||
			!strings.Contains(cache.History[0].ErrorMessage, "unsupported_platform") {
			t.Fatalf("preflight history = %+v", cache.History)
		}
	})

	t.Run("toolkit-whitelist", func(t *testing.T) {
		ctx := context.Background()
		env := newDesktopMCPEnv(t, "java", "Linux", "/", "1.8.0_342", []string{root})
		res, err := env.sess.CallTool(ctx, &mcp.CallToolParams{
			Name: "run_target_toolkit",
			Arguments: map[string]any{
				"site_id":   env.fixture.siteID,
				"plugin_id": assets.PluginIDDesktopScreenshot,
				"args": map[string]string{
					"action": "capture",
				},
			},
		})
		if err != nil {
			t.Fatalf("CallTool protocol error: %v", err)
		}
		if !res.IsError || !strings.Contains(extractText(res), "invalid_input") ||
			!strings.Contains(extractText(res), "unsupported toolkit plugin_id") {
			t.Fatalf("run_target_toolkit result: IsError=%v text=%q", res.IsError, extractText(res))
		}
		if env.fixture.requests.Load() != 0 || env.fixture.execs.Load() != 0 {
			t.Fatalf("toolkit boundary dispatched requests=%d execs=%d",
				env.fixture.requests.Load(), env.fixture.execs.Load())
		}
		cache, err := env.svc.QuerySitePluginsCache(ctx, env.fixture.siteID, store.PluginActionHistoryQuery{
			Limit:        10,
			ResponseMode: store.PluginHistoryResponseAll,
		})
		if err != nil {
			t.Fatalf("QuerySitePluginsCache: %v", err)
		}
		if len(cache.History) != 0 {
			t.Fatalf("toolkit rejection created plugin history: %+v", cache.History)
		}
	})
}

func structuredDesktopResult(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	if res.StructuredContent == nil {
		t.Fatal("missing structured content")
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("decode structured content: %v", err)
	}
	result, ok := top["result"].(map[string]any)
	if !ok {
		t.Fatalf("structured content missing result object: %s", raw)
	}
	return result
}

func firstImageContent(res *mcp.CallToolResult) *mcp.ImageContent {
	if res == nil {
		return nil
	}
	for _, content := range res.Content {
		if image, ok := content.(*mcp.ImageContent); ok {
			return image
		}
	}
	return nil
}

func requireDeniedActivity(t *testing.T, svc *app.Service, siteID, action, resultCode, reasonCode string) {
	t.Helper()
	entries, err := svc.ListActivityFiltered(context.Background(), store.ActivityFilter{
		SiteID:   siteID,
		Action:   action,
		Decision: "deny",
		Limit:    20,
	})
	if err != nil {
		t.Fatalf("ListActivityFiltered(%s): %v", action, err)
	}
	for _, entry := range entries {
		if entry.ResultCode != resultCode {
			continue
		}
		if reasonCode == "" {
			return
		}
		if entry.Details != nil && entry.Details.Result["reason_code"] == reasonCode {
			return
		}
	}
	t.Fatalf("missing denied activity action=%q code=%q reason=%q entries=%+v", action, resultCode, reasonCode, entries)
}
