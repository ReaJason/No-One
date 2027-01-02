package webapi_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"noone/internal/app"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/httpdownload"
	"noone/internal/mcpserver"
	"noone/internal/store"
	"noone/internal/webapi"
)

type httpDownloadPluginResponder func(ctx context.Context, args map[string]string) (map[string]string, error)

func decodeHTTPDownloadPluginArgs(raw any) (map[string]string, error) {
	out := map[string]string{}
	switch typed := raw.(type) {
	case nil:
		return out, nil
	case map[string]any:
		for key, value := range typed {
			out[key] = ntlv.ScalarString(value)
		}
		return out, nil
	case []byte:
		decoded, err := ntlv.DecodeMap(typed)
		if err != nil {
			return nil, err
		}
		for key, value := range decoded {
			out[key] = ntlv.ScalarString(value)
		}
		return out, nil
	default:
		return nil, httpdownload.Errorf(httpdownload.CodeInvalidArgument, "unsupported plugin args type %T", raw)
	}
}

func newHTTPDownloadTestSite(
	t *testing.T,
	svc *app.Service,
	runtimeName string,
	version string,
	responder httpDownloadPluginResponder,
) string {
	t.Helper()
	psk := make([]byte, 32)
	if _, err := rand.Read(psk); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	full := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeLanguage: runtimeName,
		RuntimeVersion:  version,
		Handler: func(ctx context.Context, request map[string]any) map[string]any {
			op := ntlv.ScalarString(request["op"])
			if op != session.OpPluginExec {
				return map[string]any{
					"status":     []byte("error"),
					"error_code": []byte("unexpected_op"),
					"error":      []byte("unexpected op " + op),
				}
			}
			if pluginID := ntlv.ScalarString(request["plugin_id"]); pluginID != httpdownload.PluginID {
				return map[string]any{
					"status":     []byte("error"),
					"error_code": []byte("unexpected_plugin"),
					"error":      []byte("unexpected plugin " + pluginID),
				}
			}
			args, err := decodeHTTPDownloadPluginArgs(request["args"])
			if err != nil {
				return map[string]any{
					"status":     []byte("error"),
					"error_code": []byte("invalid_args"),
					"error":      []byte(err.Error()),
				}
			}
			values, err := responder(ctx, args)
			if err != nil {
				return map[string]any{
					"status":     []byte("error"),
					"error_code": []byte("plugin_stub_error"),
					"error":      []byte(err.Error()),
				}
			}
			data := make(map[string]any, len(values))
			for key, value := range values {
				data[key] = []byte(value)
			}
			return map[string]any{
				"status":  []byte("ok"),
				"runtime": []byte(runtimeName),
				"data":    data,
			}
		},
	})
	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "HTTP Download " + runtimeName,
		Runtime:  runtimeName,
		Endpoint: full.HTTPServer.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite(%s): %v", runtimeName, err)
	}
	if _, err := svc.CheckConnection(context.Background(), app.AdminActor(), site.ID); err != nil {
		t.Fatalf("CheckConnection(%s): %v", runtimeName, err)
	}
	return site.ID
}

func httpDownloadStatePluginResult(state httpdownload.TaskState) (map[string]string, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"ok":                 "1",
		"status":             state.Status,
		"task_id":            state.ID,
		"mode":               state.Mode,
		"bytes_downloaded":   strconv.FormatInt(state.BytesDownloaded, 10),
		"total_bytes":        strconv.FormatInt(state.TotalBytes, 10),
		"next_offset":        strconv.FormatInt(state.NextOffset, 10),
		"slice_completed":    httpdownload.BoolArg(state.SliceCompleted),
		"can_retry":          httpdownload.BoolArg(state.CanRetry),
		"resume_invalidated": httpdownload.BoolArg(state.ResumeInvalidated),
		"http_status":        strconv.Itoa(state.HTTPStatus),
		"final_url":          state.FinalURL,
		"etag":               state.ETag,
		"last_modified":      state.LastModified,
		"accept_ranges":      httpdownload.BoolArg(state.AcceptRanges),
		"content_length":     strconv.FormatInt(state.TotalBytes, 10),
		"sha256":             state.SHA256,
		"checksum_verified":  httpdownload.BoolArg(state.ChecksumVerified),
		"error_code":         state.ErrorCode,
		"error_message":      state.ErrorMessage,
		"state_json":         string(raw),
	}, nil
}

func httpDownloadErrorPluginResult(code, message string, canRetry bool) map[string]string {
	return map[string]string{
		"ok":            "0",
		"error_code":    code,
		"error_message": message,
		"can_retry":     httpdownload.BoolArg(canRetry),
	}
}

func waitHTTPDownloadStatus(
	t *testing.T,
	h http.Handler,
	token string,
	siteID string,
	taskID string,
	want string,
) httpdownload.TaskState {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID+"/http-downloads/"+taskID, nil)
		if rec.Code == http.StatusOK {
			var body struct {
				Task httpdownload.TaskState `json:"task"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err == nil && body.Task.Status == want {
				return body.Task
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach status %s", taskID, want)
	return httpdownload.TaskState{}
}

func waitHTTPDownloadSummary(
	t *testing.T,
	h http.Handler,
	token string,
	siteID string,
	match func(httpdownload.TaskSummary) bool,
) httpdownload.TaskListResponse {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID+"/http-downloads", nil)
		if rec.Code == http.StatusOK {
			var body httpdownload.TaskListResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err == nil && match(body.Summary) {
				return body
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("download summary did not reach expected state")
	return httpdownload.TaskListResponse{}
}

func newHTTPDownloadTestServer(t *testing.T, workspaceDir string) (*webapi.Server, *app.Service, string) {
	t.Helper()
	svc, err := app.Open(app.Options{WorkspaceDir: workspaceDir})
	if err != nil {
		t.Fatalf("open app: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	mcpSrv := mcpserver.New(svc)
	staticFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte("<!doctype html><html><head><title>NoOne</title></head><body>ok</body></html>"),
		},
	}
	token := "{{SECRET_8t5rv9hl}}"
	return webapi.NewWithToken(svc, mcpSrv, staticFS, "", token), svc, token
}

func TestHTTPDownloadAPIPHPChunkedLifecycleAndPlaintext(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	sha := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	var mu sync.Mutex
	startArgs := map[string]string{}
	probeCalls := 0

	siteID := newHTTPDownloadTestSite(t, svc, "php", "8.3.0", func(_ context.Context, args map[string]string) (map[string]string, error) {
		switch args["action"] {
		case "probe":
			mu.Lock()
			probeCalls++
			mu.Unlock()
			return map[string]string{
				"ok":             "1",
				"http_status":    "206",
				"final_url":      "http://artifacts.internal/final/pkg.bin",
				"headers_json":   `[{"name":"Content-Type","value":"application/octet-stream"},{"name":"X-Trace","value":"plain-trace"}]`,
				"redirects_json": `[{"url":"http://artifacts.internal/start","status_code":302,"location":"/final/pkg.bin"}]`,
				"content_length": "4096",
				"accept_ranges":  "1",
				"etag":           `"v1"`,
				"last_modified":  "Wed, 01 Jan 2026 00:00:00 GMT",
				"filename_hint":  "pkg.bin",
				"events_json":    `[{"timestamp":"2026-01-01T00:00:00Z","level":"info","kind":"probe","message":"HEAD ok"}]`,
			}, nil
		case "start":
			mu.Lock()
			startArgs = maps.Clone(args)
			mu.Unlock()
			state := httpdownload.TaskState{
				ID: args["task_id"], Status: httpdownload.StatusCompleted, Mode: httpdownload.ModeChunked,
				BytesDownloaded: 4096, TotalBytes: 4096, TotalBytesKnown: true, NextOffset: 4096,
				HTTPStatus: 200, FinalURL: "http://artifacts.internal/final/pkg.bin",
				ResponseHeaders: []httpdownload.HeaderEntry{
					{Name: "Content-Type", Value: "application/octet-stream"},
					{Name: "X-Trace", Value: "plain-trace"},
				},
				Redirects: []httpdownload.RedirectHop{
					{URL: "http://artifacts.internal/start", StatusCode: 302, Location: "/final/pkg.bin"},
				},
				AcceptRanges: true, ETag: `"v1"`, LastModified: "Wed, 01 Jan 2026 00:00:00 GMT",
				SHA256: sha, ChecksumVerified: true,
				Events: []httpdownload.Event{
					{Timestamp: "2026-01-01T00:00:00Z", Level: "info", Kind: "complete", Message: "Download completed"},
				},
			}
			return httpDownloadStatePluginResult(state)
		default:
			return httpDownloadErrorPluginResult(httpdownload.CodeInvalidArgument, "unexpected action", false), nil
		}
	})

	probeRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/probe", map[string]any{
		"url":       "http://artifacts.internal/start",
		"headers":   "Authorization: Bearer " + "plain-probe-token",
		"proxy_url": "http://127.0.0.1:8080",
	})
	if probeRec.Code != http.StatusOK {
		t.Fatalf("probe status = %d body=%s", probeRec.Code, probeRec.Body.String())
	}
	var probe httpdownload.ProbeResult
	if err := json.Unmarshal(probeRec.Body.Bytes(), &probe); err != nil {
		t.Fatalf("decode probe: %v", err)
	}
	if probe.StatusCode != http.StatusPartialContent || probe.FinalURL != "http://artifacts.internal/final/pkg.bin" ||
		probe.FilenameHint != "pkg.bin" || len(probe.Redirects) != 1 || len(probe.ResponseHeaders) != 2 {
		t.Fatalf("unexpected probe result: %+v", probe)
	}
	mu.Lock()
	if probeCalls != 1 {
		t.Fatalf("probe plugin calls = %d, want 1", probeCalls)
	}
	mu.Unlock()

	startRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"url":             "http://artifacts.internal/start",
		"dest_path":       "/sandbox/pkg.bin",
		"overwrite":       true,
		"create_parents":  true,
		"headers":         "Authorization: Bearer " + "plain-task-token\nX-Custom: plain-header",
		"proxy_url":       "http://127.0.0.1:8080",
		"proxy_username":  "plain-proxy-user",
		"proxy_password":  "plain-proxy-password",
		"expected_sha256": sha,
	})
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("start status = %d body=%s", startRec.Code, startRec.Body.String())
	}
	var startBody struct {
		Task httpdownload.TaskState `json:"task"`
	}
	if err := json.Unmarshal(startRec.Body.Bytes(), &startBody); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if startBody.Task.ID == "" || startBody.Task.Mode != httpdownload.ModeChunked {
		t.Fatalf("unexpected queued task: %+v", startBody.Task)
	}
	done := waitHTTPDownloadStatus(t, h, token, siteID, startBody.Task.ID, httpdownload.StatusCompleted)
	if done.BytesDownloaded != 4096 || done.SHA256 != sha || !done.ChecksumVerified ||
		done.HTTPStatus != 200 || len(done.ResponseHeaders) != 2 || len(done.Redirects) != 1 {
		t.Fatalf("unexpected completed task: %+v", done)
	}

	mu.Lock()
	if startArgs["action"] != httpdownload.ActionStart || startArgs["slice_bytes"] == "" ||
		startArgs["resume"] != "0" || startArgs["restart"] != "0" {
		t.Fatalf("unexpected chunked start args: %+v", startArgs)
	}
	mu.Unlock()

	detailRec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID+"/http-downloads/"+done.ID, nil)
	for _, plaintext := range []string{"plain-task-token", "plain-header", "plain-proxy-user", "plain-proxy-password", "plain-trace"} {
		if !json.Valid(detailRec.Body.Bytes()) || !containsJSONText(detailRec.Body.Bytes(), plaintext) {
			t.Fatalf("task detail lost plaintext %q: %s", plaintext, detailRec.Body.String())
		}
	}

	listRec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID+"/http-downloads?status=completed&limit=1&offset=0", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", listRec.Code, listRec.Body.String())
	}
	var list httpdownload.TaskListResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Total != 1 || len(list.Tasks) != 1 || list.Summary.Completed != 1 || list.Limit != 1 {
		t.Fatalf("unexpected list response: %+v", list)
	}
	if bad := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID+"/http-downloads?status=unknown", nil); bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid status filter = %d, want 400", bad.Code)
	}

	if del := doAuthedJSON(t, h, token, http.MethodDelete, "/api/sites/"+siteID+"/http-downloads/"+done.ID, nil); del.Code != http.StatusOK {
		t.Fatalf("delete completed task = %d body=%s", del.Code, del.Body.String())
	}
	if missing := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID+"/http-downloads/"+done.ID, nil); missing.Code != http.StatusNotFound {
		t.Fatalf("deleted task detail = %d, want 404", missing.Code)
	}

	startRec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"url": "http://artifacts.internal/start", "dest_path": "/sandbox/second.bin",
	})
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("second start = %d body=%s", startRec.Code, startRec.Body.String())
	}
	var second struct {
		Task httpdownload.TaskState `json:"task"`
	}
	_ = json.Unmarshal(startRec.Body.Bytes(), &second)
	waitHTTPDownloadStatus(t, h, token, siteID, second.Task.ID, httpdownload.StatusCompleted)
	clearRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/clear", nil)
	if clearRec.Code != http.StatusOK || !containsJSONText(clearRec.Body.Bytes(), `"cleared":1`) {
		t.Fatalf("clear terminal tasks = %d body=%s", clearRec.Code, clearRec.Body.String())
	}
}

func containsJSONText(raw []byte, text string) bool {
	return json.Valid(raw) && len(raw) > 0 && stringContains(string(raw), text)
}

func stringContains(value, needle string) bool {
	for idx := 0; idx+len(needle) <= len(value); idx++ {
		if value[idx:idx+len(needle)] == needle {
			return true
		}
	}
	return false
}

func TestHTTPDownloadRestartReconciliationAndRuntimeGuards(t *testing.T) {
	wsDir := t.TempDir()
	svc1, err := app.Open(app.Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("open initial app: %v", err)
	}
	site, err := svc1.CreateSite(context.Background(), app.CreateSiteInput{Name: "Restart PHP", Runtime: "php"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if err := svc1.Close(); err != nil {
		t.Fatalf("close initial app: %v", err)
	}
	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	active := httpdownload.TaskState{
		ID: "httpdl_restart", SiteID: site.ID, Status: httpdownload.StatusRunning, Mode: httpdownload.ModeChunked,
		Request:         httpdownload.RequestSnapshot{URL: "http://artifacts.internal/pkg.bin", DestPath: "/sandbox/pkg.bin"},
		BytesDownloaded: 1024, NextOffset: 1024, CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:01:00Z",
	}
	raw, _ := json.Marshal(active)
	if err := st.UpsertHTTPDownloadTask(context.Background(), store.HTTPDownloadTaskRecord{
		ID: active.ID, SiteID: site.ID, Status: active.Status, DestPath: active.Request.DestPath,
		CreatedAt: active.CreatedAt, UpdatedAt: active.UpdatedAt, Task: raw,
	}, store.DefaultHTTPDownloadTaskLimit); err != nil {
		t.Fatalf("UpsertHTTPDownloadTask: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	srv, svc2, token := newHTTPDownloadTestServer(t, wsDir)
	h := srv.Handler()
	rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+site.ID+"/http-downloads/"+active.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reconciled task detail = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Task httpdownload.TaskState `json:"task"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode reconciled task: %v", err)
	}
	if body.Task.Status != httpdownload.StatusFailed || body.Task.ErrorCode != httpdownload.CodeInterrupted ||
		!body.Task.CanRetry || body.Task.FinishedAt == "" {
		t.Fatalf("unexpected reconciled task: %+v", body.Task)
	}
	list := waitHTTPDownloadSummary(t, h, token, site.ID, func(summary httpdownload.TaskSummary) bool {
		return summary.Failed == 1 && summary.Interrupted == 1
	})
	if list.Summary.Total != 1 || list.Summary.Active != 0 {
		t.Fatalf("unexpected reconciled summary: %+v", list.Summary)
	}

	aspSite, err := svc2.CreateSite(context.Background(), app.CreateSiteInput{Name: "Classic ASP", Runtime: "asp"})
	if err != nil {
		t.Fatalf("CreateSite(asp): %v", err)
	}
	aspRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+aspSite.ID+"/http-downloads", map[string]any{
		"url": "http://artifacts.internal/a.bin", "dest_path": "/sandbox/a.bin",
	})
	if aspRec.Code != http.StatusForbidden || !containsJSONText(aspRec.Body.Bytes(), httpdownload.CodeUnsupportedRuntime) {
		t.Fatalf("ASP start = %d body=%s", aspRec.Code, aspRec.Body.String())
	}
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/sites/" + aspSite.ID + "/http-downloads", nil},
		{http.MethodGet, "/api/sites/" + aspSite.ID + "/http-downloads/task-1", nil},
		{http.MethodPost, "/api/sites/" + aspSite.ID + "/http-downloads/task-1/cancel", nil},
		{http.MethodDelete, "/api/sites/" + aspSite.ID + "/http-downloads/task-1", nil},
		{http.MethodPost, "/api/sites/" + aspSite.ID + "/http-downloads/clear", nil},
	} {
		rec := doAuthedJSON(t, h, token, tc.method, tc.path, tc.body)
		if rec.Code != http.StatusForbidden || !containsJSONText(rec.Body.Bytes(), httpdownload.CodeUnsupportedRuntime) {
			t.Fatalf("ASP %s %s = %d body=%s, want 403 unsupported_runtime", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if _, err := svc2.ArchiveSite(context.Background(), site.ID); err != nil {
		t.Fatalf("ArchiveSite: %v", err)
	}
	archivedRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+site.ID+"/http-downloads", map[string]any{
		"url": "http://artifacts.internal/a.bin", "dest_path": "/sandbox/a.bin",
	})
	if archivedRec.Code != http.StatusConflict || !containsJSONText(archivedRec.Body.Bytes(), "site_archived") {
		t.Fatalf("archived start = %d body=%s", archivedRec.Code, archivedRec.Body.String())
	}
}

func TestHTTPDownloadTerminalGetSynchronizesWithList(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	siteID := newHTTPDownloadTestSite(t, svc, "php", "8.3.0", func(_ context.Context, args map[string]string) (map[string]string, error) {
		if args["action"] != "start" {
			return httpDownloadErrorPluginResult(httpdownload.CodeInvalidArgument, "unexpected action", false), nil
		}
		return httpDownloadStatePluginResult(httpdownload.TaskState{
			ID: args["task_id"], Status: httpdownload.StatusCompleted, Mode: httpdownload.ModeChunked,
			BytesDownloaded: 4096, TotalBytes: 4096, TotalBytesKnown: true, NextOffset: 4096,
			HTTPStatus: 200, FinalURL: "http://artifacts.internal/final/pkg.bin",
		})
	})

	for i := range 20 {
		startRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
			"url":       "http://artifacts.internal/start",
			"dest_path": "/sandbox/sync-" + strconv.Itoa(i) + ".bin",
		})
		if startRec.Code != http.StatusAccepted {
			t.Fatalf("iter %d start = %d body=%s", i, startRec.Code, startRec.Body.String())
		}
		var startBody struct {
			Task httpdownload.TaskState `json:"task"`
		}
		if err := json.Unmarshal(startRec.Body.Bytes(), &startBody); err != nil {
			t.Fatalf("iter %d decode start: %v", i, err)
		}
		deadline := time.Now().Add(8 * time.Second)
		completed := false
		for time.Now().Before(deadline) {
			rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID+"/http-downloads/"+startBody.Task.ID, nil)
			if rec.Code == http.StatusOK {
				var body struct {
					Task httpdownload.TaskState `json:"task"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err == nil && body.Task.Status == httpdownload.StatusCompleted {
					completed = true
					break
				}
			}
			runtime.Gosched()
		}
		if !completed {
			t.Fatalf("iter %d task %s did not complete", i, startBody.Task.ID)
		}
		listRec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID+"/http-downloads?status=completed&limit=1&offset=0", nil)
		if listRec.Code != http.StatusOK {
			t.Fatalf("iter %d list = %d body=%s", i, listRec.Code, listRec.Body.String())
		}
		var list httpdownload.TaskListResponse
		if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
			t.Fatalf("iter %d decode list: %v", i, err)
		}
		if list.Total != 1 || len(list.Tasks) != 1 || list.Summary.Completed != 1 || list.Limit != 1 {
			t.Fatalf("iter %d list saw stale state right after completed get: %+v", i, list)
		}
		if del := doAuthedJSON(t, h, token, http.MethodDelete, "/api/sites/"+siteID+"/http-downloads/"+startBody.Task.ID, nil); del.Code != http.StatusOK {
			t.Fatalf("iter %d delete = %d body=%s", i, del.Code, del.Body.String())
		}
	}
}
