package webapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/linuxaudit"
	"noone/internal/mcpserver"
)

type mcpBearerRT struct {
	token string
}

func (b *mcpBearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(clone)
}

func buildMinimalTestCOFF(machine, sections uint16) []byte {
	buf := make([]byte, 20+int(sections)*40)
	binary.LittleEndian.PutUint16(buf[0:2], machine)
	binary.LittleEndian.PutUint16(buf[2:4], sections)
	return buf
}

func TestPhase3Security_BOFValidationAndMCPScopeAndAllowedRoots(t *testing.T) {
	ctx := context.Background()
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	sendJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(raw))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Origin", "mygo://localhost")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	phpSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "PHP-BOF-Reject", Runtime: "php", Endpoint: "http://127.0.0.1:1/x"})
	if err != nil {
		t.Fatal(err)
	}
	nonJavaRec := sendJSON(http.MethodPost, "/api/sites/"+phpSite.ID+"/java-exec/native/bof", map[string]any{
		"bof_bytes_b64": base64.StdEncoding.EncodeToString(buildMinimalTestCOFF(0x8664, 1)),
	})
	if nonJavaRec.Code != http.StatusBadRequest {
		t.Fatalf("non-Java BOF status = %d, want 400: %s", nonJavaRec.Code, nonJavaRec.Body.String())
	}
	if e := decodeAPIError(t, nonJavaRec); e.ErrorCode != "unsupported_runtime" {
		t.Fatalf("non-Java BOF error_code = %q, want unsupported_runtime", e.ErrorCode)
	}

	javaSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Java-BOF-Security", Runtime: "java", Endpoint: "http://127.0.0.1:1/x"})
	if err != nil {
		t.Fatal(err)
	}

	malformedCases := []struct {
		name     string
		raw      []byte
		wantCode int
	}{
		{"empty", []byte{}, http.StatusBadRequest},
		{"mz_pe", append([]byte("MZ"), make([]byte, 62)...), http.StatusBadRequest},
		{"short_10b", make([]byte, 10), http.StatusBadRequest},
		{"arm64_unsupported", buildMinimalTestCOFF(0xaa64, 1), http.StatusUnprocessableEntity},
		{"truncated_sections", buildMinimalTestCOFF(0x8664, 2)[:24], http.StatusBadRequest},
	}
	for _, tc := range malformedCases {
		r := sendJSON(http.MethodPost, "/api/sites/"+javaSite.ID+"/java-exec/native/bof", map[string]any{
			"bof_bytes_b64": base64.StdEncoding.EncodeToString(tc.raw),
		})
		if r.Code != tc.wantCode {
			t.Errorf("malformed %s: status = %d, want %d: %s", tc.name, r.Code, tc.wantCode, r.Body.String())
		}
	}

	oversized := sendJSON(http.MethodPost, "/api/sites/"+javaSite.ID+"/java-exec/native/bof", map[string]any{
		"bof_bytes_b64": base64.StdEncoding.EncodeToString(buildMinimalTestCOFF(0x8664, 1)),
		"args":          []map[string]string{{"type": "z", "value": strings.Repeat("A", 1024*1024+16)}},
	})
	if oversized.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized BOF args status = %d, want 413: %s", oversized.Code, oversized.Body.String())
	}

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "bof-sec", Version: "1.0.0"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   st.URL,
		HTTPClient: &http.Client{Transport: &mcpBearerRT{token: issued.Token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()

	if _, err := svc.SetMCPSitePermission(ctx, javaSite.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeCodeExecRead},
	}); err != nil {
		t.Fatal(err)
	}
	noScopeRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "java_exec_native_bof",
		Arguments: map[string]any{
			"site_id":       javaSite.ID,
			"bof_bytes_b64": base64.StdEncoding.EncodeToString(buildMinimalTestCOFF(0x8664, 1)),
		},
	})
	if err != nil || !noScopeRes.IsError {
		t.Fatalf("expected MCP denial without ScopeNativeExecute, got res=%+v err=%v", noScopeRes, err)
	}

	if _, err := svc.SetMCPSitePermission(ctx, javaSite.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeNativeExecute},
		AllowedRoots: []string{"/opt/bof"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{
		{"site_id": javaSite.ID, "bof_path": "/etc/evil.o"},
		{"site_id": javaSite.ID, "bof_bytes_b64": base64.StdEncoding.EncodeToString(buildMinimalTestCOFF(0x8664, 1)), "staging_path": "/tmp/outside"},
	} {
		res, callErr := sess.CallTool(ctx, &mcp.CallToolParams{Name: "java_exec_native_bof", Arguments: args})
		if callErr != nil || !res.IsError {
			t.Fatalf("expected allowed_roots denial for %+v, got res=%+v err=%v", args, res, callErr)
		}
	}
}

func TestPhase3Security_PTYAuthOriginArchivedAndConcurrentRace(t *testing.T) {
	ctx := context.Background()
	srv, svc, token := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	psk := bytes.Repeat([]byte{0x44}, 32)
	var streamClosed atomic.Bool
	remote := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		EnableWebSocket: true,
		StreamStaged:    true,
		RuntimeLanguage: "java",
		RuntimeOS:       "Linux",
		RuntimeArch:     "x86_64",
		StreamHandler: func(sCtx context.Context, st *mux.Stream) {
			defer func() {
				streamClosed.Store(true)
				_ = st.Close()
			}()
			readyInfo, _ := json.Marshal(cmdexec.PTYReadyInfo{PTYMode: "pty", PID: 1001, Shell: "/bin/sh", Cols: 80, Rows: 24})
			_, _ = st.Write(append([]byte{cmdexec.PtySubReady}, readyInfo...))
			buf := make([]byte, 4096)
			for {
				select {
				case <-sCtx.Done():
					return
				default:
				}
				n, rErr := st.Read(buf)
				if rErr != nil {
					return
				}
				if n > 0 && buf[0] == cmdexec.PtySubInput {
					_, _ = st.Write(append([]byte{cmdexec.PtySubOutput}, buf[1:n]...))
				}
			}
		},
	})
	defer remote.HTTPServer.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "PTY-Security-Site",
		Runtime:          "java",
		Endpoint:         remote.HTTPServer.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConnectSite(ctx, app.AdminActor(), site.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), site.ID, "websocket"); err != nil {
		t.Fatal(err)
	}

	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/sites/" + site.ID + "/terminal/pty"

	_, respMissing, errMissing := websocket.Dial(ctx, wsBase, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if errMissing == nil || respMissing == nil || respMissing.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token PTY: resp=%+v err=%v", respMissing, errMissing)
	}

	_, respBadTok, errBadTok := websocket.Dial(ctx, wsBase+"?token=wrong-token", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if errBadTok == nil || respBadTok == nil || respBadTok.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid token PTY: resp=%+v err=%v", respBadTok, errBadTok)
	}

	_, respEvilOrigin, errEvilOrigin := websocket.Dial(ctx, wsBase+"?token="+token, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if errEvilOrigin == nil || respEvilOrigin == nil || respEvilOrigin.StatusCode != http.StatusForbidden {
		t.Fatalf("non-loopback origin PTY: resp=%+v err=%v", respEvilOrigin, errEvilOrigin)
	}

	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatal(err)
	}

	conn, _, err := websocket.Dial(ctx, wsBase+"?cols=80&rows=24&token="+token, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if err != nil {
		t.Fatalf("valid PTY dial failed: %v", err)
	}
	var ptyID string
	for ptyID == "" {
		_, raw, rErr := conn.Read(ctx)
		if rErr != nil {
			t.Fatalf("read ready: %v", rErr)
		}
		var m cmdexec.PTYMessage
		_ = json.Unmarshal(raw, &m)
		if m.Type == "ready" && m.PTYID != "" {
			ptyID = m.PTYID
		}
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := range 10 {
				msg, _ := json.Marshal(cmdexec.PTYMessage{
					Type:    "input",
					DataB64: base64.StdEncoding.EncodeToString([]byte("ping\n")),
				})
				_ = conn.Write(ctx, websocket.MessageText, msg)
				rsz, _ := json.Marshal(cmdexec.PTYMessage{
					Type: "resize",
					Cols: uint16(80 + idx + j),
					Rows: uint16(24 + j),
				})
				_ = conn.Write(ctx, websocket.MessageText, rsz)
			}
		}(i)
	}
	wg.Go(func() {
		for k := range 5 {
			body, _ := json.Marshal(map[string]int{"cols": 100 + k, "rows": 30 + k})
			req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sites/"+site.ID+"/terminal/pty/"+ptyID+"/resize", bytes.NewReader(body))
			req.Header.Set("X-NoOne-Token", token)
			req.Header.Set("Content-Type", "application/json")
			resp, rErr := http.DefaultClient.Do(req)
			if rErr == nil {
				_ = resp.Body.Close()
			}
		}
	})
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			if _, _, rErr := conn.Read(ctx); rErr != nil {
				return
			}
		}
	}()
	wg.Wait()
	_ = conn.CloseNow()
	<-readDone

	deadline := time.Now().Add(3 * time.Second)
	for !streamClosed.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !streamClosed.Load() {
		t.Fatalf("remote mux stream was NOT closed after abrupt WebSocket disconnect")
	}

	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/sites/"+site.ID+"/terminal/pty/"+ptyID, http.NoBody)
	delReq.Header.Set("X-NoOne-Token", token)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after abrupt disconnect cleanup, got %d", delResp.StatusCode)
	}

	if _, err := svc.ArchiveSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	_, respArch, errArch := websocket.Dial(ctx, wsBase+"?token="+token, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if errArch == nil || respArch == nil || respArch.StatusCode != http.StatusConflict {
		t.Fatalf("archived site PTY expected 409, got resp=%+v err=%v", respArch, errArch)
	}
}

func TestPhase3Security_JavaPrivOSGateAndLinuxAuditFullVisibilityAndReverseBindConflict(t *testing.T) {
	ctx := context.Background()
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	sendJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(raw))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Origin", "mygo://localhost")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	psk := bytes.Repeat([]byte{0x55}, 32)
	saToken := "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJzeXN0ZW06c2VydmljZWFjY291bnQifQ.VERBATIM_K8S_TOKEN"
	imdsAK := "ASIAIOSFODNN7VERBATIM"
	imdsSK := "wJalrXUtnFEMI/K7MDENG/bPxRfiCYVERBATIMKEY"

	var privInvoked atomic.Bool
	var bindOpenCalls atomic.Int32
	linuxSrv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
		RuntimeLanguage: "java",
		RuntimeOS:       "Linux",
		RuntimeArch:     "x86_64",
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			op, _ := ntlv.GetString(req, "op")
			switch op {
			case "plugin_exec":
				pid, _ := ntlv.GetString(req, "plugin_id")
				if pid == "priv.core" {
					privInvoked.Store(true)
				}
				if pid == linuxaudit.PluginID {
					uid := 0
					raw, _ := json.Marshal(linuxaudit.RawPluginPayload{
						Action:    linuxaudit.ActionAll,
						ElapsedMS: 7,
						Capabilities: &linuxaudit.RawCapabilitiesPayload{
							UID:       &uid,
							StatusRaw: "CapEff:\t0000000000200000\n",
							CapEff:    "0000000000200000",
						},
						K8sRBAC: &linuxaudit.RawK8sRBACPayload{
							Detected: true,
							APIHost:  "10.96.0.1",
							APIPort:  "443",
							Token:    saToken,
						},
						CloudIMDS: json.RawMessage(`[{"provider":"aws","version":"v2","reachable":true,"access_key_id":"` + imdsAK + `","secret_access_key":"` + imdsSK + `"}]`),
					})
					return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "data": string(raw)}}
				}
			case "bind_open":
				call := bindOpenCalls.Add(1)
				if call > 1 {
					return map[string]any{
						"status":        "error",
						"op":            "bind_ack",
						"bind_id":       req["bind_id"],
						"ok":            false,
						"bound_port":    0,
						"error_code":    "bind_failed",
						"error_message": "Address already in use",
					}
				}
				return map[string]any{
					"status":     "ok",
					"op":         "bind_ack",
					"bind_id":    req["bind_id"],
					"ok":         true,
					"bound_host": "127.0.0.1",
					"bound_port": 29191,
				}
			case "bind_close":
				return map[string]any{"status": "ok", "op": "bind_ack", "ok": true, "closed": true}
			}
			return map[string]any{"status": "ok", "runtime": "java"}
		},
	})
	defer linuxSrv.HTTPServer.Close()

	linuxSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Linux-Java-Sec",
		Runtime:          "java",
		Endpoint:         linuxSrv.HTTPServer.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConnectSite(ctx, app.AdminActor(), linuxSite.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), linuxSite.ID, "websocket"); err != nil {
		t.Fatal(err)
	}

	// Non-Windows Java site must reject Windows privilege elevation
	elevRec := sendJSON(http.MethodPost, "/api/sites/"+linuxSite.ID+"/privilege/elevate", map[string]any{})
	if elevRec.Code != http.StatusForbidden || privInvoked.Load() {
		t.Fatalf("Linux Java elevate got status=%d privInvoked=%v body=%s", elevRec.Code, privInvoked.Load(), elevRec.Body.String())
	}

	// Windows Java site must reject Linux Audit
	winSrv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeLanguage: "java",
		RuntimeOS:       "Windows Server 2022",
		RuntimeArch:     "amd64",
	})
	defer winSrv.HTTPServer.Close()
	winSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Win-Java-Sec",
		Runtime:          "java",
		Endpoint:         winSrv.HTTPServer.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConnectSite(ctx, app.AdminActor(), winSite.ID); err != nil {
		t.Fatal(err)
	}
	winAuditRec := sendJSON(http.MethodPost, "/api/sites/"+winSite.ID+"/linux-audit", map[string]any{"action": "all"})
	if winAuditRec.Code != http.StatusForbidden {
		t.Fatalf("Windows Java linux-audit status=%d, want 403: %s", winAuditRec.Code, winAuditRec.Body.String())
	}

	// Linux Audit Full-Visibility via WebAPI
	laRec := sendJSON(http.MethodPost, "/api/sites/"+linuxSite.ID+"/linux-audit", map[string]any{"action": "all"})
	if laRec.Code != http.StatusOK {
		t.Fatalf("POST linux-audit status=%d: %s", laRec.Code, laRec.Body.String())
	}
	if !strings.Contains(laRec.Body.String(), saToken) || !strings.Contains(laRec.Body.String(), imdsAK) || !strings.Contains(laRec.Body.String(), imdsSK) {
		t.Fatalf("Full-Visibility violated in /linux-audit response: %s", laRec.Body.String())
	}

	// Reverse Tunnel illegal ports 65536 / -1
	for _, badPort := range []int{65536, -1} {
		r := sendJSON(http.MethodPost, "/api/reverse-tunnels", map[string]any{
			"name":              "BadPort",
			"site_id":           linuxSite.ID,
			"remote_bind_host":  "127.0.0.1",
			"remote_bind_port":  badPort,
			"local_target_host": "127.0.0.1",
			"local_target_port": 8080,
			"enabled":           false,
		})
		if r.Code != http.StatusBadRequest {
			t.Fatalf("remote_bind_port=%d status=%d, want 400: %s", badPort, r.Code, r.Body.String())
		}
	}

	// Reverse Tunnel duplicate port bind conflict on start
	rt1Rec := sendJSON(http.MethodPost, "/api/reverse-tunnels", map[string]any{
		"name":              "RT-Primary",
		"site_id":           linuxSite.ID,
		"remote_bind_host":  "127.0.0.1",
		"remote_bind_port":  29191,
		"local_target_host": "127.0.0.1",
		"local_target_port": 8080,
		"enabled":           true,
	})
	if rt1Rec.Code != http.StatusCreated {
		t.Fatalf("RT-Primary status=%d: %s", rt1Rec.Code, rt1Rec.Body.String())
	}
	rt2Rec := sendJSON(http.MethodPost, "/api/reverse-tunnels", map[string]any{
		"name":              "RT-Conflict",
		"site_id":           linuxSite.ID,
		"remote_bind_host":  "127.0.0.1",
		"remote_bind_port":  29191,
		"local_target_host": "127.0.0.1",
		"local_target_port": 8081,
		"enabled":           false,
	})
	if rt2Rec.Code != http.StatusCreated {
		t.Fatalf("RT-Conflict create status=%d: %s", rt2Rec.Code, rt2Rec.Body.String())
	}
	var rt2Wrap struct {
		ReverseTunnel struct {
			ID string `json:"id"`
		} `json:"reverse_tunnel"`
	}
	_ = json.Unmarshal(rt2Rec.Body.Bytes(), &rt2Wrap)
	startConflict := sendJSON(http.MethodPost, "/api/reverse-tunnels/"+rt2Wrap.ReverseTunnel.ID+"/start", map[string]any{})
	if startConflict.Code < 400 {
		t.Fatalf("expected error starting conflicting reverse tunnel, got status=%d body=%s", startConflict.Code, startConflict.Body.String())
	}
	t.Logf("Duplicate reverse bind start conflict response: status=%d body=%s", startConflict.Code, startConflict.Body.String())
}
