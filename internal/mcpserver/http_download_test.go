package mcpserver_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/httpdownload"
	"noone/internal/mcpserver"
)

func mcpHTTPDownloadPluginResponse(state httpdownload.TaskState, code, message string) map[string][]byte {
	result := map[string]any{"ok": []byte("1")}
	if code != "" {
		result["ok"] = []byte("0")
		result["error_code"] = []byte(code)
		result["error_message"] = []byte(message)
	}
	if state.ID != "" {
		raw, _ := json.Marshal(state)
		result["status"] = []byte(state.Status)
		result["task_id"] = []byte(state.ID)
		result["mode"] = []byte(state.Mode)
		result["bytes_downloaded"] = []byte(strconv.FormatInt(state.BytesDownloaded, 10))
		result["total_bytes"] = []byte(strconv.FormatInt(state.TotalBytes, 10))
		result["next_offset"] = []byte(strconv.FormatInt(state.NextOffset, 10))
		result["can_retry"] = []byte(httpdownload.BoolArg(state.CanRetry))
		result["error_code"] = []byte(state.ErrorCode)
		result["error_message"] = []byte(state.ErrorMessage)
		result["state_json"] = raw
	}
	encoded, _ := ntlv.EncodeMap(result)
	return map[string][]byte{
		"status":  []byte("ok"),
		"runtime": []byte("nodejs"),
		"result":  encoded,
	}
}

func waitMCPHTTPDownloadStatus(
	t *testing.T,
	svc *app.Service,
	siteID string,
	taskID string,
	want string,
) httpdownload.TaskState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state, err := svc.GetHTTPDownload(context.Background(), siteID, taskID)
		if err == nil && state.Status == want {
			return *state
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach %s", taskID, want)
	return httpdownload.TaskState{}
}

func TestMCPHTTPDownloadAllowedRootsAndDynamicOPSEC(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), true); err != nil {
		t.Fatalf("SetOpsecEnabled: %v", err)
	}
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP HTTP Download", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk := mustDecodePSK(t, site.PSKHex)
	var mu sync.Mutex
	taskStates := map[string]httpdownload.TaskState{}
	deniedOutboundHits := 0
	nnepSrv := startFakeNNEPServer(t, psk, func(_ context.Context, kv map[string][]byte) (map[string][]byte, bool) {
		if string(kv["op"]) != session.OpPluginExec {
			return map[string][]byte{"status": []byte("ok")}, true
		}
		if string(kv["plugin_id"]) != httpdownload.PluginID {
			return map[string][]byte{
				"status":     []byte("error"),
				"error_code": []byte("unexpected_plugin"),
				"error":      []byte("unexpected plugin"),
			}, true
		}
		args, _ := ntlv.DecodeMap(kv["args"])
		argURL := ntlv.ScalarString(args["url"])
		argDestPath := ntlv.ScalarString(args["dest_path"])
		if strings.Contains(argURL, "denied.bin") ||
			strings.Contains(argDestPath, "/tmp/denied.bin") {
			mu.Lock()
			deniedOutboundHits++
			mu.Unlock()
		}
		action := ntlv.ScalarString(args["action"])
		taskID := ntlv.ScalarString(args["task_id"])
		state := httpdownload.TaskState{
			ID: taskID, Mode: httpdownload.ModeBackground,
			Request: httpdownload.RequestSnapshot{
				URL: argURL, DestPath: argDestPath,
			},
		}
		mu.Lock()
		prev := taskStates[taskID]
		mu.Unlock()
		switch action {
		case httpdownload.ActionStart:
			if strings.Contains(argURL, "slow.bin") {
				state.Status = httpdownload.StatusRunning
			} else {
				state.Status = httpdownload.StatusCompleted
				state.BytesDownloaded = 32
				state.TotalBytes = 32
				state.TotalBytesKnown = true
				state.NextOffset = 32
				state.HTTPStatus = 200
			}
		case httpdownload.ActionStatus:
			state = prev
			if state.ID == "" {
				state.ID = taskID
			}
			if state.Status == "" {
				state.Status = httpdownload.StatusRunning
			}
		case httpdownload.ActionCancel:
			state.Status = httpdownload.StatusCanceled
			state.ErrorCode = httpdownload.CodeCanceled
			state.ErrorMessage = "download canceled"
			state.CanRetry = true
		case httpdownload.ActionList:
			mu.Lock()
			all := make([]httpdownload.TaskState, 0, len(taskStates))
			for _, item := range taskStates {
				all = append(all, item)
			}
			mu.Unlock()
			tasksJSON, _ := json.Marshal(all)
			rawMap := map[string]any{
				"ok":         []byte("1"),
				"tasks_json": tasksJSON,
			}
			encoded, _ := ntlv.EncodeMap(rawMap)
			return map[string][]byte{
				"status":  []byte("ok"),
				"runtime": []byte("nodejs"),
				"result":  encoded,
			}, true
		default:
			return mcpHTTPDownloadPluginResponse(state, httpdownload.CodeInvalidArgument, "unexpected action"), true
		}
		mu.Lock()
		taskStates[taskID] = state
		mu.Unlock()
		return mcpHTTPDownloadPluginResponse(state, "", ""), true
	})
	defer nnepSrv.Close()
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &nnepSrv.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := svc.CheckConnection(ctx, app.AdminActor(), site.ID); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeFileRead, app.ScopeFileWrite, app.ScopePluginManage},
		AllowedRoots: []string{"/sandbox/uploads"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	inside, err := svc.StartHTTPDownload(ctx, app.AdminActor(), site.ID, map[string]string{
		"url": "http://artifacts.internal/inside.bin", "dest_path": "/sandbox/uploads/inside.bin",
	})
	if err != nil {
		t.Fatalf("StartHTTPDownload(inside): %v", err)
	}
	outside, err := svc.StartHTTPDownload(ctx, app.AdminActor(), site.ID, map[string]string{
		"url": "http://artifacts.internal/outside.bin", "dest_path": "/tmp/outside.bin",
		"headers":        "Authorization: Bearer plain-mcp-token",
		"proxy_password": "plain-mcp-proxy-password",
	})
	if err != nil {
		t.Fatalf("StartHTTPDownload(outside): %v", err)
	}
	slow, err := svc.StartHTTPDownload(ctx, app.AdminActor(), site.ID, map[string]string{
		"url": "http://artifacts.internal/slow.bin", "dest_path": "/sandbox/uploads/slow.bin",
	})
	if err != nil {
		t.Fatalf("StartHTTPDownload(slow): %v", err)
	}
	waitMCPHTTPDownloadStatus(t, svc, site.ID, inside.ID, httpdownload.StatusCompleted)
	waitMCPHTTPDownloadStatus(t, svc, site.ID, outside.ID, httpdownload.StatusCompleted)

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()
	sess := connectMCP(t, st.URL, issued.Token)

	listText := callToolOK(t, ctx, sess, "manage_http_download", map[string]any{
		"site_id": site.ID, "action": "list", "limit": 50,
	})
	if !strings.Contains(listText, inside.ID) || !strings.Contains(listText, slow.ID) {
		t.Fatalf("manage list missing in-root tasks: %s", listText)
	}
	if strings.Contains(listText, outside.ID) {
		t.Fatalf("manage list leaked outside-root task %s: %s", outside.ID, listText)
	}
	if strings.Contains(listText, "opsec_warning") || strings.Contains(listText, "opsec_operation") {
		t.Fatalf("manage list unexpectedly emitted OPSEC annotation: %s", listText)
	}

	getText := callToolOK(t, ctx, sess, "manage_http_download", map[string]any{
		"site_id": site.ID, "action": "get", "task_id": inside.ID,
	})
	if !strings.Contains(getText, inside.ID) || strings.Contains(getText, "opsec_warning") {
		t.Fatalf("unexpected manage get output: %s", getText)
	}
	assertToolErrorContains(t, ctx, sess, "manage_http_download", map[string]any{
		"site_id": site.ID, "action": "get", "task_id": outside.ID,
	}, "path_outside_allowed_roots")
	assertToolErrorContains(t, ctx, sess, "manage_http_download", map[string]any{
		"site_id": site.ID, "action": "cancel", "task_id": outside.ID,
	}, "path_outside_allowed_roots")
	assertToolErrorContains(t, ctx, sess, "manage_http_download", map[string]any{
		"site_id": site.ID, "action": "retry", "task_id": outside.ID,
	}, "path_outside_allowed_roots")

	mu.Lock()
	beforeDenied := deniedOutboundHits
	mu.Unlock()
	assertToolErrorContains(t, ctx, sess, "start_http_download", map[string]any{
		"site_id": site.ID, "url": "http://artifacts.internal/denied.bin", "dest_path": "/tmp/denied.bin",
	}, "allowed_roots")
	assertToolErrorContains(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":    site.ID,
		"plugin_id":  httpdownload.PluginID,
		"plugin_ver": "1.0.0",
		"args": map[string]any{
			"action": "start", "url": "http://artifacts.internal/denied.bin", "dest_path": "/tmp/denied.bin",
		},
	}, "allowed_roots")
	mu.Lock()
	afterDenied := deniedOutboundHits
	mu.Unlock()
	if afterDenied != beforeDenied {
		t.Fatalf("denied MCP calls sent %d outbound plugin requests, want 0", afterDenied-beforeDenied)
	}

	cancelArgs := map[string]any{"site_id": site.ID, "action": "cancel", "task_id": slow.ID}
	cancelRes, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "manage_http_download", Arguments: cancelArgs})
	if err != nil || cancelRes.IsError {
		t.Fatalf("manage cancel failed: err=%v text=%s", err, extractText(cancelRes))
	}
	cancelText := extractText(cancelRes)
	if !strings.Contains(cancelText, `"opsec_operation":"net.http_download"`) ||
		!strings.Contains(cancelText, "NO OPSEC") || !strings.Contains(cancelText, `"status":"canceled"`) {
		t.Fatalf("manage cancel output missing dynamic OPSEC or canceled state: %s", cancelText)
	}

	retryArgs := map[string]any{
		"site_id": site.ID, "action": "retry", "task_id": slow.ID, "restart": true, "max_bytes": 1024,
	}
	retryRes, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "manage_http_download", Arguments: retryArgs})
	if err != nil || retryRes.IsError {
		t.Fatalf("manage retry failed: err=%v text=%s", err, extractText(retryRes))
	}
	retryText := extractText(retryRes)
	if !strings.Contains(retryText, `"opsec_operation":"net.http_download"`) ||
		!strings.Contains(retryText, "NO OPSEC") || !strings.Contains(retryText, `"retry_count":1`) {
		t.Fatalf("manage retry output missing dynamic OPSEC or retry state: %s", retryText)
	}

	// Verify exec_plugin(action=list) filters tasks_json by allowed_roots.
	execListText := callToolOK(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":    site.ID,
		"plugin_id":  httpdownload.PluginID,
		"plugin_ver": "1.0.0",
		"args":       map[string]any{"action": "list"},
	})
	if strings.Contains(execListText, outside.ID) {
		t.Fatalf("exec_plugin list leaked outside-root task %s: %s", outside.ID, execListText)
	}

	// Verify manage_http_download(list) pagination with limit=1 preserves full in-root summary.
	pagedListText := callToolOK(t, ctx, sess, "manage_http_download", map[string]any{
		"site_id": site.ID, "action": "list", "limit": 1, "offset": 0,
	})
	if !strings.Contains(pagedListText, `"total":2`) {
		t.Fatalf("manage list paged summary lost in-root total: %s", pagedListText)
	}

	// Verify exec_plugin requires file:write for start/cancel and file:read for status/list.
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopePluginManage},
		AllowedRoots: []string{"/sandbox/uploads"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(plugin:manage only): %v", err)
	}
	assertToolErrorContains(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":    site.ID,
		"plugin_id":  httpdownload.PluginID,
		"plugin_ver": "1.0.0",
		"args": map[string]any{
			"action": "start", "url": "http://artifacts.internal/a.bin", "dest_path": "/sandbox/uploads/a.bin",
		},
	}, "permission_denied")
	assertToolErrorContains(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":    site.ID,
		"plugin_id":  httpdownload.PluginID,
		"plugin_ver": "1.0.0",
		"args":       map[string]any{"action": "list"},
	}, "permission_denied")
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopePluginManage, app.ScopeFileRead},
		AllowedRoots: []string{"/sandbox/uploads"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(plugin:manage+file:read): %v", err)
	}
	_ = callToolOK(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":    site.ID,
		"plugin_id":  httpdownload.PluginID,
		"plugin_ver": "1.0.0",
		"args":       map[string]any{"action": "list"},
	})
	assertToolErrorContains(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":    site.ID,
		"plugin_id":  httpdownload.PluginID,
		"plugin_ver": "1.0.0",
		"args": map[string]any{
			"action": "start", "url": "http://artifacts.internal/a.bin", "dest_path": "/sandbox/uploads/a.bin",
		},
	}, "permission_denied")
}
