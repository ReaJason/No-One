package mcpserver_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/mcpserver"
	"noone/internal/secrets"
)

func openTestAppWithSecrets(t *testing.T) (*app.Service, secrets.Store) {
	t.Helper()
	wsDir := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(wsDir, "keyring"))
	if err != nil {
		t.Fatalf("new file secret store: %v", err)
	}
	svc, err := app.Open(app.Options{
		WorkspaceDir:   wsDir,
		SecretStore:    sec,
		PingTimeout:    2 * time.Second,
		CollectTimeout: 5 * time.Second,
		FileTimeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open app service: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc, sec
}

func startFakeNNEPServer(t *testing.T, psk []byte, handler func(ctx context.Context, kv map[string][]byte) (map[string][]byte, bool)) *httptest.Server {
	t.Helper()
	srv, _ := sessiontest.NewServer(t, psk, func(ctx context.Context, request map[string]any) map[string]any {
		kv := make(map[string][]byte, len(request))
		for key, value := range request {
			kv[key] = []byte(ntlv.ScalarString(value))
		}
		if args, ok := request["args"].(map[string]any); ok {
			legacyArgs := make(map[string][]byte, len(args))
			for key, value := range args {
				legacyArgs[key] = []byte(ntlv.ScalarString(value))
			}
			kv["args"], _ = ntlv.EncodeLegacyMap(legacyArgs)
		}
		respKV, ok := handler(ctx, kv)
		if !ok {
			return nil
		}
		resp := ntlv.LegacyArgs(respKV)
		if result, ok := respKV["result"]; ok {
			if decoded, err := ntlv.DecodeLegacyMap(result); err == nil {
				resp["data"] = ntlv.LegacyArgs(decoded)
			}
		}
		return resp
	})
	return srv
}

func connectMCPWithProgress(t *testing.T, endpoint, token string, onProgress func(*mcp.ProgressNotificationParams)) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "progress-test-client", Version: "1.0.0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			if onProgress != nil && req != nil && req.Params != nil {
				onProgress(req.Params)
			}
		},
	})
	tr := &mcp.StreamableClientTransport{
		Endpoint: endpoint,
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

func TestMCPProgressNotificationsCollectAndChunkedTransfer(t *testing.T) {
	ctx := context.Background()
	svc, sec := openTestAppWithSecrets(t)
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

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Fake-NNEP-Site",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := sec.Get(site.CredentialRef)
	if err != nil {
		t.Fatalf("sec.Get: %v", err)
	}

	var uploadMu sync.Mutex
	var uploadedBuf bytes.Buffer
	downloadData := bytes.Repeat([]byte("D"), 600*1024) // > 2 chunks at 256 KiB
	downloadSum := sha256.Sum256(downloadData)
	downloadSHA := hex.EncodeToString(downloadSum[:])

	fakeTarget := startFakeNNEPServer(t, psk, func(_ context.Context, kv map[string][]byte) (map[string][]byte, bool) {
		if string(kv["op"]) == session.OpPluginExec {
			pid := string(kv["plugin_id"])
			switch pid {
			case "diag.sys_info":
				reqAlloc := int64(1048576)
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
						Hostname: "fake-host",
					},
					Memory: &diag.MemoryInfo{
						Model:                 diag.MemoryModelRequestScoped,
						RequestAllocatedBytes: &reqAlloc,
					},
				})
				resKV := map[string][]byte{
					"schema": []byte("1.0"),
					"data":   snapBody,
				}
				encRes, _ := ntlv.EncodeLegacyMap(resKV)
				return map[string][]byte{
					"status":      []byte("ok"),
					"runtime":     []byte("php"),
					"plugin_id":   []byte(pid),
					"plugin_ver":  []byte("1.0.0"),
					"duration_ms": []byte("12"),
					"result":      encRes,
				}, true
			case fsmanager.PluginID:
				args, _ := ntlv.DecodeLegacyMap(kv["args"])
				action := string(args["action"])
				switch action {
				case "upload":
					uploadMu.Lock()
					if string(args["offset"]) == "0" {
						uploadedBuf.Reset()
					}
					uploadedBuf.Write(args["chunk"])
					sum := sha256.Sum256(uploadedBuf.Bytes())
					shaHex := hex.EncodeToString(sum[:])
					uploadMu.Unlock()
					resKV := map[string][]byte{
						"ok":            []byte("1"),
						"resolved_path": args["path"],
						"sha256":        []byte(shaHex),
					}
					encRes, _ := ntlv.EncodeLegacyMap(resKV)
					return map[string][]byte{
						"status":     []byte("ok"),
						"runtime":    []byte("php"),
						"plugin_id":  []byte(pid),
						"plugin_ver": []byte(fsmanager.PluginVer),
						"result":     encRes,
					}, true
				case "download":
					off, _ := strconv.ParseInt(string(args["offset"]), 10, 64)
					csz, _ := strconv.Atoi(string(args["chunk_size"]))
					if csz <= 0 {
						csz = fsmanager.DefaultChunkSize
					}
					end := off + int64(csz)
					eof := "0"
					if end >= int64(len(downloadData)) {
						end = int64(len(downloadData))
						eof = "1"
					}
					chunk := downloadData[off:end]
					resKV := map[string][]byte{
						"ok":            []byte("1"),
						"resolved_path": args["path"],
						"file_size":     []byte(strconv.Itoa(len(downloadData))),
						"mtime":         []byte("1700000000"),
						"chunk":         chunk,
						"eof":           []byte(eof),
					}
					if eof == "1" {
						resKV["sha256"] = []byte(downloadSHA)
					}
					encRes, _ := ntlv.EncodeLegacyMap(resKV)
					return map[string][]byte{
						"status":     []byte("ok"),
						"runtime":    []byte("php"),
						"plugin_id":  []byte(pid),
						"plugin_ver": []byte(fsmanager.PluginVer),
						"result":     encRes,
					}, true
				}
			}
		}
		return map[string][]byte{"status": []byte("error"), "error": []byte("unknown_op")}, true
	})

	ep := fakeTarget.URL
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &ep}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeFileRead, app.ScopeFileWrite},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	var mu sync.Mutex
	var events []*mcp.ProgressNotificationParams
	notifyCh := make(chan struct{}, 64)
	resetEvents := func() {
		mu.Lock()
		events = nil
		mu.Unlock()
		for {
			select {
			case <-notifyCh:
			default:
				return
			}
		}
	}
	snapshotEvents := func() []*mcp.ProgressNotificationParams {
		mu.Lock()
		defer mu.Unlock()
		cp := make([]*mcp.ProgressNotificationParams, len(events))
		copy(cp, events)
		return cp
	}
	waitForProgress := func(ready func([]*mcp.ProgressNotificationParams) bool) []*mcp.ProgressNotificationParams {
		deadline := time.NewTimer(2 * time.Second)
		defer deadline.Stop()
		for {
			got := snapshotEvents()
			if ready(got) {
				return got
			}
			select {
			case <-notifyCh:
			case <-deadline.C:
				return snapshotEvents()
			}
		}
	}

	sess := connectMCPWithProgress(t, st.URL, issued.Token, func(p *mcp.ProgressNotificationParams) {
		mu.Lock()
		events = append(events, p)
		mu.Unlock()
		select {
		case notifyCh <- struct{}{}:
		default:
		}
	})

	// 1. collect_snapshot emits monotonic progress notifications over SSE (0/3..3/3).
	collectParams := &mcp.CallToolParams{
		Name:      "collect_snapshot",
		Arguments: map[string]any{"site_id": site.ID},
	}
	collectParams.SetProgressToken("collect-1")
	res, err := sess.CallTool(ctx, collectParams)
	if err != nil || res.IsError {
		t.Fatalf("collect_snapshot failed: err=%v text=%s", err, extractText(res))
	}
	got := waitForProgress(func(ev []*mcp.ProgressNotificationParams) bool {
		return len(ev) >= 4 && ev[len(ev)-1].Progress == 3 && ev[len(ev)-1].Total == 3
	})
	if len(got) < 3 {
		t.Fatalf("expected >= 3 progress notifications for collect_snapshot, got %d", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].Progress <= got[i-1].Progress {
			t.Fatalf("collect_snapshot progress not strictly increasing: %v -> %v", got[i-1].Progress, got[i].Progress)
		}
	}
	if got[len(got)-1].Progress != got[len(got)-1].Total || got[len(got)-1].Total != 3 {
		t.Fatalf("expected final collect_snapshot progress 3/3, got %v/%v", got[len(got)-1].Progress, got[len(got)-1].Total)
	}

	// 2. Multi-chunk file_upload emits per-chunk progress notifications.
	resetEvents()
	uploadPayload := bytes.Repeat([]byte("U"), 600*1024)
	uploadParams := &mcp.CallToolParams{
		Name: "file_upload",
		Arguments: map[string]any{
			"site_id":        site.ID,
			"path":           "/sandbox/big.bin",
			"content_base64": base64.StdEncoding.EncodeToString(uploadPayload),
		},
	}
	uploadParams.SetProgressToken("upload-1")
	res, err = sess.CallTool(ctx, uploadParams)
	if err != nil || res.IsError {
		t.Fatalf("file_upload failed: err=%v text=%s", err, extractText(res))
	}
	got = waitForProgress(func(ev []*mcp.ProgressNotificationParams) bool {
		return len(ev) >= 3 && ev[len(ev)-1].Progress == float64(len(uploadPayload))
	})
	if len(got) != 3 {
		t.Fatalf("expected 3 chunk progress notifications for 600 KiB upload, got %d", len(got))
	}
	if got[len(got)-1].Progress != float64(len(uploadPayload)) || got[len(got)-1].Total != float64(len(uploadPayload)) {
		t.Fatalf("expected final upload progress %d/%d, got %v/%v", len(uploadPayload), len(uploadPayload), got[len(got)-1].Progress, got[len(got)-1].Total)
	}

	// 3. Multi-chunk file_download emits per-chunk progress notifications.
	resetEvents()
	dlParams := &mcp.CallToolParams{
		Name: "file_download",
		Arguments: map[string]any{
			"site_id": site.ID,
			"path":    "/sandbox/remote.bin",
			"save_as": "remote.bin",
		},
	}
	dlParams.SetProgressToken("download-1")
	res, err = sess.CallTool(ctx, dlParams)
	if err != nil || res.IsError {
		t.Fatalf("file_download failed: err=%v text=%s", err, extractText(res))
	}
	got = waitForProgress(func(ev []*mcp.ProgressNotificationParams) bool {
		return len(ev) >= 3 && ev[len(ev)-1].Progress == float64(len(downloadData))
	})
	if len(got) != 3 {
		t.Fatalf("expected 3 chunk progress notifications for 600 KiB download, got %d", len(got))
	}
	if got[len(got)-1].Progress != float64(len(downloadData)) || got[len(got)-1].Total != float64(len(downloadData)) {
		t.Fatalf("expected final download progress %d/%d, got %v/%v", len(downloadData), len(downloadData), got[len(got)-1].Progress, got[len(got)-1].Total)
	}
}

func TestMCPClientDisconnectCancelsDownstreamRequest(t *testing.T) {
	ctx := context.Background()
	svc, sec := openTestAppWithSecrets(t)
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
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Slow-Target-Site",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := sec.Get(site.CredentialRef)
	if err != nil {
		t.Fatalf("sec.Get: %v", err)
	}

	started := make(chan struct{})
	canceled := make(chan struct{})
	slowTarget := startFakeNNEPServer(t, psk, func(rctx context.Context, _ map[string][]byte) (map[string][]byte, bool) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-rctx.Done():
			select {
			case <-canceled:
			default:
				close(canceled)
			}
			return nil, false
		case <-time.After(4 * time.Second):
			return map[string][]byte{"status": []byte("error"), "error": []byte("timeout")}, true
		}
	})

	ep := slowTarget.URL
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &ep}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	sess := connectMCP(t, st.URL, issued.Token)
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := sess.CallTool(callCtx, &mcp.CallToolParams{
			Name:      "collect_snapshot",
			Arguments: map[string]any{"site_id": site.ID},
		})
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for collect_snapshot to reach target server")
	}

	// Cancel client request; downstream NNEP HTTP call must abort promptly.
	cancel()

	select {
	case <-canceled:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("downstream NNEP request was not canceled when MCP client disconnected")
	}
	select {
	case callErr := <-done:
		if callErr == nil {
			t.Fatal("expected CallTool to return an error after cancellation")
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("CallTool did not return promptly after cancellation")
	}

	// Verify the collection run is marked failed with error_code=canceled (not stuck running).
	deadline := time.Now().Add(2 * time.Second)
	for {
		runs, err := svc.ListRuns(ctx, site.ID, 5)
		if err == nil && len(runs) > 0 && runs[0].Status != "running" {
			if runs[0].Status != "failed" || runs[0].ErrorCode != "canceled" {
				t.Fatalf("expected failed/canceled run after disconnect, got status=%q error_code=%q", runs[0].Status, runs[0].ErrorCode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("collection run remained stuck in running state after cancellation")
		}
		time.Sleep(25 * time.Millisecond)
	}
}
