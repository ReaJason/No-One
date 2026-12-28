package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/traffic"
	"noone/internal/desktopscreenshot"
	"noone/internal/store"
)

type desktopConnectorFixture struct {
	fs       *sessiontest.FullServer
	siteID   string
	runtime  string
	requests atomic.Int32
	execs    atomic.Int32

	mu        sync.Mutex
	response  map[string]string
	lastArgs  map[string]string
	loadBytes int
}

func (f *desktopConnectorFixture) handle(_ context.Context, request map[string]any) map[string]any {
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
		payload, _ := ntlv.GetBytes(request, "payload")
		f.mu.Lock()
		f.loadBytes = len(payload)
		f.mu.Unlock()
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
		return map[string]any{
			"status":      "ok",
			"runtime":     f.runtime,
			"plugin_id":   pluginID,
			"plugin_ver":  pluginVer,
			"duration_ms": int64(7),
			"data":        data,
		}
	case "plugin_unload":
		return map[string]any{"status": "ok", "runtime": f.runtime, "unloaded": int64(1)}
	default:
		return map[string]any{"status": "ok"}
	}
}

func (f *desktopConnectorFixture) setResponse(response map[string]string) {
	f.mu.Lock()
	f.response = response
	f.mu.Unlock()
}

func (f *desktopConnectorFixture) execArgs() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]string, len(f.lastArgs))
	maps.Copy(out, f.lastArgs)
	return out
}

func newDesktopConnectorFixture(t *testing.T, svc *Service, runtimeName, osName, pathSep, version string) *desktopConnectorFixture {
	t.Helper()
	return newDesktopConnectorFixtureWithProfile(t, svc, runtimeName, osName, pathSep, version, nil)
}

func newDesktopConnectorFixtureWithProfile(t *testing.T, svc *Service, runtimeName, osName, pathSep, version string, profile *traffic.TrafficProfile) *desktopConnectorFixture {
	t.Helper()
	psk := bytes.Repeat([]byte{0x5a}, envelope.KeySize)
	tier := handshake.RuntimeTierNode16
	switch runtimeName {
	case "java":
		tier = handshake.RuntimeTierJava8
	case "dotnet":
		tier = handshake.RuntimeTierNet8
	}
	fixture := &desktopConnectorFixture{
		runtime:  runtimeName,
		response: map[string]string{"ok": "1"},
	}
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeTier:     tier,
		RuntimeLanguage: runtimeName,
		RuntimeVersion:  version,
		RuntimeOS:       osName,
		RuntimePathSep:  pathSep,
		Handler:         fixture.handle,
		TrafficProfile:  profile,
	})
	fixture.fs = fs
	originalHandler := fs.HTTPServer.Config.Handler
	fs.HTTPServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.requests.Add(1)
		originalHandler.ServeHTTP(w, r)
	})

	site, err := svc.CreateSite(context.Background(), CreateSiteInput{
		Name:           "desktop-" + runtimeName + "-" + strings.ReplaceAll(t.Name(), "/", "-"),
		Runtime:        runtimeName,
		Endpoint:       fs.HTTPServer.URL,
		PSKHex:         hex.EncodeToString(psk),
		TrafficProfile: profile,
	})
	if err != nil {
		t.Fatalf("CreateSite(%s): %v", runtimeName, err)
	}
	fixture.siteID = site.ID
	if _, err := svc.CheckConnection(context.Background(), AdminActor(), site.ID); err != nil {
		t.Fatalf("CheckConnection(%s): %v", runtimeName, err)
	}
	fixture.requests.Store(0)
	return fixture
}

func desktopBuiltinDescriptor(t *testing.T, resp *SitePluginsResponse) BuiltinPluginDescriptor {
	t.Helper()
	for _, item := range resp.Builtins {
		if item.PluginID == assets.PluginIDDesktopScreenshot {
			return item
		}
	}
	t.Fatal("desktop.screenshot descriptor is missing")
	return BuiltinPluginDescriptor{}
}

func TestListSitePluginsDesktopScreenshotSupportMatrix(t *testing.T) {
	cases := []struct {
		name          string
		runtime       string
		osName        string
		pathSep       string
		version       string
		wantSupported bool
		wantVariant   string
		wantReason    string
	}{
		{"java-linux", "java", "Linux", "/", "1.8.0_342", true, "java5-universal", ""},
		{"dotnet-windows", "dotnet", "Windows", `\`, "8.0.0", true, "net8-windows", ""},
		{"dotnet-linux", "dotnet", "Linux", "/", "8.0.0", false, "", desktopscreenshot.CodeUnsupportedPlatform},
		{"dotnet-unknown-os", "dotnet", "", "", "8.0.0", false, "", desktopscreenshot.ReasonTargetOSUnknown},
		{"php", "php", "Linux", "/", "8.3.6", false, "", desktopscreenshot.CodeUnsupportedRuntime},
		{"nodejs", "nodejs", "Linux", "/", "20.0.0", false, "", desktopscreenshot.CodeUnsupportedRuntime},
		{"asp", "asp", "Windows", `\`, "5.8", false, "", desktopscreenshot.CodeUnsupportedRuntime},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestService(t)
			fixture := newDesktopConnectorFixture(t, svc, tc.runtime, tc.osName, tc.pathSep, tc.version)
			resp, err := svc.ListSitePlugins(context.Background(), AdminActor(), fixture.siteID)
			if err != nil {
				t.Fatalf("ListSitePlugins: %v", err)
			}
			descriptor := desktopBuiltinDescriptor(t, resp)
			if descriptor.Supported != tc.wantSupported || descriptor.UnsupportedReason != tc.wantReason {
				t.Fatalf("descriptor = supported:%v reason:%q, want supported:%v reason:%q",
					descriptor.Supported, descriptor.UnsupportedReason, tc.wantSupported, tc.wantReason)
			}
			if descriptor.Variant != tc.wantVariant {
				t.Fatalf("variant = %q, want %q", descriptor.Variant, tc.wantVariant)
			}
			if tc.wantSupported && descriptor.SizeBytes <= 0 {
				t.Fatalf("supported descriptor has size %d", descriptor.SizeBytes)
			}
			if !tc.wantSupported && descriptor.SizeBytes != 0 {
				t.Fatalf("unsupported descriptor has size %d, want 0", descriptor.SizeBytes)
			}
		})
	}
}

func TestDesktopScreenshotPreflightRejectsUnsupportedTargetsWithoutDispatch(t *testing.T) {
	cases := []struct {
		name     string
		runtime  string
		osName   string
		pathSep  string
		version  string
		wantCode string
	}{
		{"php", "php", "Linux", "/", "8.3.6", desktopscreenshot.CodeUnsupportedRuntime},
		{"nodejs", "nodejs", "Linux", "/", "20.0.0", desktopscreenshot.CodeUnsupportedRuntime},
		{"asp", "asp", "Windows", `\`, "5.8", desktopscreenshot.CodeUnsupportedRuntime},
		{"dotnet-linux", "dotnet", "Linux", "/", "8.0.0", desktopscreenshot.CodeUnsupportedPlatform},
		{"dotnet-unknown-os", "dotnet", "", "", "8.0.0", desktopscreenshot.CodeUnsupportedPlatform},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestService(t)
			fixture := newDesktopConnectorFixture(t, svc, tc.runtime, tc.osName, tc.pathSep, tc.version)
			_, err := svc.ExecSitePlugin(context.Background(), AdminActor(), fixture.siteID, ExecSitePluginInput{
				BuiltinID: assets.PluginIDDesktopScreenshot,
				Args:      map[string]string{"action": "probe"},
			})
			var target *desktopscreenshot.Error
			if !errors.As(err, &target) || target.Code != tc.wantCode {
				t.Fatalf("ExecSitePlugin error = %v, want %s", err, tc.wantCode)
			}
			if fixture.requests.Load() != 0 || fixture.execs.Load() != 0 {
				t.Fatalf("rejected execution dispatched requests=%d execs=%d, want 0",
					fixture.requests.Load(), fixture.execs.Load())
			}
			cache, err := svc.QuerySitePluginsCache(context.Background(), fixture.siteID, store.PluginActionHistoryQuery{
				Limit:        10,
				ResponseMode: store.PluginHistoryResponseAll,
			})
			if err != nil {
				t.Fatalf("QuerySitePluginsCache: %v", err)
			}
			if len(cache.History) != 1 {
				t.Fatalf("history entries = %d, want 1", len(cache.History))
			}
			if cache.History[0].HasResponse || !strings.Contains(cache.History[0].ErrorMessage, tc.wantCode) {
				t.Fatalf("failure history = %+v", cache.History[0])
			}
			activities, err := svc.ListActivityFiltered(context.Background(), store.ActivityFilter{
				SiteID: fixture.siteID,
				Action: "plugin.exec",
				Limit:  10,
			})
			if err != nil {
				t.Fatalf("ListActivityFiltered: %v", err)
			}
			if len(activities) == 0 || activities[0].Decision != "deny" || activities[0].ResultCode != tc.wantCode {
				t.Fatalf("audit entries = %+v", activities)
			}
		})
	}
}

func TestDesktopScreenshotAllowedRootsRejectedBeforeDispatchAndAudited(t *testing.T) {
	svc := newTestService(t)
	fixture := newDesktopConnectorFixture(t, svc, "java", "Linux", "/", "1.8.0_342")
	root := t.TempDir()
	outside := t.TempDir()
	cases := []struct {
		name       string
		outputPath string
		wantReason string
	}{
		{"missing-output", "", desktopscreenshot.ReasonPathRequiredForAllowedRoots},
		{"outside-root", filepath.Join(outside, "shot.png"), desktopscreenshot.ReasonPathOutsideAllowedRoots},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture.requests.Store(0)
			fixture.execs.Store(0)
			_, err := svc.ExecSitePlugin(context.Background(), AdminActor(), fixture.siteID, ExecSitePluginInput{
				BuiltinID: assets.PluginIDDesktopScreenshot,
				Args: map[string]string{
					"action":        "capture",
					"output_path":   tc.outputPath,
					"allowed_roots": root,
				},
			})
			var target *desktopscreenshot.Error
			if !errors.As(err, &target) ||
				target.Code != desktopscreenshot.CodePermissionDenied ||
				target.ReasonCode != tc.wantReason {
				t.Fatalf("ExecSitePlugin error = %v, want permission_denied/%s", err, tc.wantReason)
			}
			if fixture.requests.Load() != 0 || fixture.execs.Load() != 0 {
				t.Fatalf("rejected capture dispatched requests=%d execs=%d", fixture.requests.Load(), fixture.execs.Load())
			}
			activities, err := svc.ListActivityFiltered(context.Background(), store.ActivityFilter{
				SiteID: fixture.siteID,
				Action: "plugin.exec",
				Limit:  10,
			})
			if err != nil {
				t.Fatalf("ListActivityFiltered: %v", err)
			}
			if len(activities) == 0 {
				t.Fatal("missing denied activity")
			}
			activity := activities[0]
			if activity.Decision != "deny" || activity.ResultCode != desktopscreenshot.CodePermissionDenied ||
				activity.Details == nil || activity.Details.Result["reason_code"] != tc.wantReason {
				t.Fatalf("denied activity = %+v", activity)
			}
		})
	}
}

func TestDesktopScreenshotNonBodyCarrierForcesInlineOff(t *testing.T) {
	svc := newTestService(t)
	profile := traffic.DefaultTrafficProfile()
	profile.Response.ContentType = "application/octet-stream"
	profile.Response.Encoding = traffic.EncodingBase64URL
	profile.Response.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Data"}
	profile, err := profile.WithHash()
	if err != nil {
		t.Fatalf("WithHash: %v", err)
	}
	fixture := newDesktopConnectorFixtureWithProfile(t, svc, "java", "Linux", "/", "1.8.0_342", &profile)
	const pngBase64 = "iVBORw0KGgo_TEST_DESKTOP_PNG_BASE64"
	fixture.setResponse(map[string]string{
		"ok":               "1",
		"action":           "capture",
		"runtime":          "java",
		"path":             "/tmp/desktop.png",
		"temporary":        "0",
		"file_size":        "64",
		"inline_included":  "1",
		"max_inline_bytes": "262144",
		"image_base64":     pngBase64,
	})

	resp, err := svc.ExecSitePlugin(context.Background(), AdminActor(), fixture.siteID, ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args: map[string]string{
			"action":      "capture",
			"output_path": "/tmp/desktop.png",
			"inline":      "1",
		},
	})
	if err != nil {
		t.Fatalf("ExecSitePlugin: %v", err)
	}
	if got := fixture.execArgs()["inline"]; got != "0" {
		t.Fatalf("target inline arg = %q, want 0", got)
	}
	if resp.Result["image_base64"] != "" ||
		resp.Result["inline_included"] != "0" ||
		resp.Result["inline_skipped_reason"] != "non_body_response_carrier" ||
		resp.Result["path"] != "/tmp/desktop.png" {
		t.Fatalf("control-plane result = %+v", resp.Result)
	}
	cache, err := svc.QuerySitePluginsCache(context.Background(), fixture.siteID, store.PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: store.PluginHistoryResponseAll,
	})
	if err != nil {
		t.Fatalf("QuerySitePluginsCache: %v", err)
	}
	if len(cache.History) != 1 {
		t.Fatalf("history entries = %d, want 1", len(cache.History))
	}
	rawResponse := string(cache.History[0].Response)
	if strings.Contains(rawResponse, pngBase64) {
		t.Fatalf("stored response retained inline PNG: %s", rawResponse)
	}
}

func TestDesktopScreenshotHistoryResponseModes(t *testing.T) {
	svc := newTestService(t)
	fixture := newDesktopConnectorFixture(t, svc, "java", "Linux", "/", "1.8.0_342")
	ctx := context.Background()

	fixture.setResponse(map[string]string{
		"ok":            "1",
		"action":        "probe",
		"runtime":       "java",
		"available":     "0",
		"reason_code":   "headless_jvm",
		"display_count": "0",
		"displays_json": "[]",
	})
	if _, err := svc.ExecSitePlugin(ctx, AdminActor(), fixture.siteID, ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args:      map[string]string{"action": "probe"},
	}); err != nil {
		t.Fatalf("probe execution: %v", err)
	}

	const pngBase64 = "iVBORw0KGgo_TEST_DESKTOP_PNG_BASE64"
	fixture.setResponse(map[string]string{
		"ok":              "1",
		"action":          "capture",
		"runtime":         "java",
		"path":            "/tmp/history.png",
		"temporary":       "0",
		"width":           "640",
		"height":          "480",
		"file_size":       "64",
		"sha256":          strings.Repeat("a", 64),
		"inline_included": "1",
		"image_base64":    pngBase64,
	})
	if _, err := svc.ExecSitePlugin(ctx, AdminActor(), fixture.siteID, ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args: map[string]string{
			"action":      "capture",
			"output_path": "/tmp/history.png",
			"inline":      "1",
		},
	}); err != nil {
		t.Fatalf("capture execution: %v", err)
	}

	all, err := svc.QuerySitePluginsCache(ctx, fixture.siteID, store.PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: store.PluginHistoryResponseAll,
	})
	if err != nil {
		t.Fatalf("QuerySitePluginsCache(all): %v", err)
	}
	if len(all.History) != 2 {
		t.Fatalf("all history entries = %d, want 2", len(all.History))
	}
	captureEntry := all.History[0]
	probeEntry := all.History[1]
	if captureEntry.Action != "exec" || !captureEntry.HasResponse ||
		strings.Count(string(captureEntry.Response), pngBase64) != 1 {
		t.Fatalf("capture history response = %s", captureEntry.Response)
	}
	var stored struct {
		Result map[string]string `json:"result"`
		Logs   json.RawMessage   `json:"logs"`
	}
	if err := json.Unmarshal(captureEntry.Response, &stored); err != nil {
		t.Fatalf("decode capture history response: %v", err)
	}
	if stored.Result["image_base64"] != pngBase64 || strings.Contains(string(stored.Logs), pngBase64) {
		t.Fatalf("stored response result/logs mismatch: %+v logs=%s", stored.Result, stored.Logs)
	}
	var storedLogs []PluginRunLogEntry
	if err := json.Unmarshal(stored.Logs, &storedLogs); err != nil {
		t.Fatalf("decode stored logs: %v", err)
	}
	foundResponseMeta := false
	for _, entry := range storedLogs {
		if entry.Phase != "response" {
			continue
		}
		resMap, ok := entry.Data["result"].(map[string]any)
		if !ok {
			t.Fatalf("response log missing result metadata map: %+v", entry.Data)
		}
		if resMap["path"] != "/tmp/history.png" || resMap["sha256"] != strings.Repeat("a", 64) {
			t.Fatalf("response log result metadata = %+v", resMap)
		}
		if _, hasB64 := resMap["image_base64"]; hasB64 {
			t.Fatalf("response log duplicated image_base64: %+v", resMap)
		}
		foundResponseMeta = true
	}
	if !foundResponseMeta {
		t.Fatalf("response phase log entry missing: %+v", storedLogs)
	}

	fixture.setResponse(map[string]string{
		"ok":            "0",
		"action":        "capture",
		"runtime":       "java",
		"error_code":    "capability_unavailable",
		"error_message": "JVM is headless",
		"reason_code":   "headless_jvm",
	})
	if _, err := svc.ExecSitePlugin(ctx, AdminActor(), fixture.siteID, ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args: map[string]string{
			"action":      "capture",
			"output_path": "/tmp/headless-fail.png",
			"inline":      "0",
		},
	}); err != nil {
		t.Fatalf("headless capture execution: %v", err)
	}

	none, err := svc.QuerySitePluginsCache(ctx, fixture.siteID, store.PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: store.PluginHistoryResponseNone,
	})
	if err != nil {
		t.Fatalf("QuerySitePluginsCache(none): %v", err)
	}
	if len(none.History) != 3 {
		t.Fatalf("none history entries = %d, want 3", len(none.History))
	}
	for _, entry := range none.History {
		if !entry.HasResponse || len(entry.Response) != 0 {
			t.Fatalf("none-mode entry retained response: %+v", entry)
		}
	}
	if none.History[0].ResultOK != "0" ||
		none.History[0].ResultErrorCode != "capability_unavailable" ||
		none.History[0].ResultErrorMessage != "JVM is headless" {
		t.Fatalf("none-mode failed entry summary = %+v", none.History[0])
	}
	if none.History[1].ResultOK != "1" || none.History[2].ResultOK != "1" {
		t.Fatalf("none-mode ok summaries = %+v, %+v", none.History[1], none.History[2])
	}

	latest, err := svc.QuerySitePluginsCache(ctx, fixture.siteID, store.PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: store.PluginHistoryResponseLatest,
	})
	if err != nil {
		t.Fatalf("QuerySitePluginsCache(latest): %v", err)
	}
	if len(latest.History[0].Response) == 0 || len(latest.History[1].Response) != 0 || len(latest.History[2].Response) != 0 {
		t.Fatalf("latest mode responses: newest=%d middle=%d older=%d",
			len(latest.History[0].Response), len(latest.History[1].Response), len(latest.History[2].Response))
	}

	byID, err := svc.QuerySitePluginsCache(ctx, fixture.siteID, store.PluginActionHistoryQuery{
		EntryID: probeEntry.ID,
	})
	if err != nil {
		t.Fatalf("QuerySitePluginsCache(entry_id): %v", err)
	}
	if len(byID.History) != 1 || len(byID.History[0].Response) == 0 {
		t.Fatalf("entry_id history = %+v", byID.History)
	}
}

func TestDesktopScreenshotLoadSitePluginPreflightRejectsWithoutDispatch(t *testing.T) {
	cases := []struct {
		name     string
		runtime  string
		osName   string
		pathSep  string
		version  string
		input    LoadSitePluginInput
		wantCode string
	}{
		{"php-builtin", "php", "Linux", "/", "8.3.6", LoadSitePluginInput{BuiltinID: assets.PluginIDDesktopScreenshot}, desktopscreenshot.CodeUnsupportedRuntime},
		{"nodejs-plugin-id", "nodejs", "Linux", "/", "20.0.0", LoadSitePluginInput{PluginID: assets.PluginIDDesktopScreenshot}, desktopscreenshot.CodeUnsupportedRuntime},
		{"asp-builtin", "asp", "Windows", `\`, "5.8", LoadSitePluginInput{BuiltinID: assets.PluginIDDesktopScreenshot}, desktopscreenshot.CodeUnsupportedRuntime},
		{"dotnet-linux", "dotnet", "Linux", "/", "8.0.0", LoadSitePluginInput{BuiltinID: assets.PluginIDDesktopScreenshot}, desktopscreenshot.CodeUnsupportedPlatform},
		{"dotnet-unknown-os", "dotnet", "", "", "8.0.0", LoadSitePluginInput{PluginID: assets.PluginIDDesktopScreenshot}, desktopscreenshot.CodeUnsupportedPlatform},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestService(t)
			fixture := newDesktopConnectorFixture(t, svc, tc.runtime, tc.osName, tc.pathSep, tc.version)
			_, err := svc.LoadSitePlugin(context.Background(), AdminActor(), fixture.siteID, tc.input)
			var target *desktopscreenshot.Error
			if !errors.As(err, &target) || target.Code != tc.wantCode {
				t.Fatalf("LoadSitePlugin error = %v, want %s", err, tc.wantCode)
			}
			if fixture.requests.Load() != 0 {
				t.Fatalf("rejected LoadSitePlugin dispatched %d requests, want 0", fixture.requests.Load())
			}
			activities, err := svc.ListActivityFiltered(context.Background(), store.ActivityFilter{
				SiteID: fixture.siteID,
				Action: "plugin.load",
				Limit:  10,
			})
			if err != nil {
				t.Fatalf("ListActivityFiltered: %v", err)
			}
			if len(activities) == 0 || activities[0].Decision != "deny" || activities[0].ResultCode != tc.wantCode {
				t.Fatalf("audit entries = %+v", activities)
			}
		})
	}
}
