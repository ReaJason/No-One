package webapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/linuxaudit"
	"noone/internal/opsec"
)

func TestPhase3ReverseTunnelsLinuxAuditBOFAndPTYHandlers(t *testing.T) {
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
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	psk := bytes.Repeat([]byte{0x44}, 32)
	var resized atomic.Bool
	remote := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		EnableWebSocket: true,
		StreamStaged:    true,
		RuntimeLanguage: "java",
		RuntimeVersion:  "17.0.10",
		RuntimeOS:       "Linux",
		RuntimeArch:     "x86_64",
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			op, _ := ntlv.GetString(req, "op")
			if op == "plugin_exec" {
				pluginID, _ := ntlv.GetString(req, "plugin_id")
				if pluginID == linuxaudit.PluginID {
					uid := 0
					rawPayload, _ := json.Marshal(linuxaudit.RawPluginPayload{
						Action:    linuxaudit.ActionAll,
						ElapsedMS: 12,
						Capabilities: &linuxaudit.RawCapabilitiesPayload{
							UID:       &uid,
							StatusRaw: "CapEff:\t00000000a80425fb\n",
							CapEff:    "00000000a80425fb",
						},
					})
					return map[string]any{
						"status":  "ok",
						"runtime": "java",
						"data": map[string]any{
							"ok":   "1",
							"data": string(rawPayload),
						},
					}
				}
				return map[string]any{
					"status":  "ok",
					"runtime": "java",
					"data": map[string]any{
						"ok":      "1",
						"host_id": "host_p3_1",
						"os":      "linux",
						"arch":    "x86_64",
						"bits":    "64",
					},
				}
			}
			return map[string]any{"status": "ok", "runtime": "java"}
		},
		StreamHandler: func(sCtx context.Context, st *mux.Stream) {
			defer func() { _ = st.Close() }()
			readyInfo, _ := json.Marshal(cmdexec.PTYReadyInfo{
				PTYMode: "pty",
				PID:     4321,
				Shell:   "/bin/sh",
				Cols:    100,
				Rows:    28,
			})
			if _, wErr := st.Write(append([]byte{cmdexec.PtySubReady}, readyInfo...)); wErr != nil {
				return
			}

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
				if n == 0 {
					continue
				}
				switch buf[0] {
				case cmdexec.PtySubInput:
					_, _ = st.Write(append([]byte{cmdexec.PtySubOutput}, buf[1:n]...))
				case cmdexec.PtySubResize:
					resized.Store(true)
				}
			}
		},
	})
	defer remote.HTTPServer.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Phase3JavaSite",
		Runtime:          "java",
		Endpoint:         remote.HTTPServer.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.ConnectSite(ctx, app.AdminActor(), site.ID); err != nil {
		t.Fatalf("ConnectSite: %v", err)
	}

	// 1. Linux Priv Audit + History routes
	auditRec := sendJSON(http.MethodPost, "/api/sites/"+site.ID+"/linux-audit", map[string]any{"action": "all"})
	if auditRec.Code != http.StatusOK {
		t.Fatalf("POST linux-audit status = %d: %s", auditRec.Code, auditRec.Body.String())
	}
	var report linuxaudit.AuditReport
	if err := json.Unmarshal(auditRec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode linux-audit report: %v", err)
	}
	if report.PluginVer != linuxaudit.PluginVer || report.Action != linuxaudit.ActionAll || report.Capabilities == nil {
		t.Fatalf("unexpected linux-audit report: %+v", report)
	}
	histRec := sendJSON(http.MethodGet, "/api/sites/"+site.ID+"/linux-audit/history?limit=10", nil)
	if histRec.Code != http.StatusOK {
		t.Fatalf("GET linux-audit/history status = %d: %s", histRec.Code, histRec.Body.String())
	}
	var histPayload struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(histRec.Body.Bytes(), &histPayload); err != nil || len(histPayload.Entries) == 0 {
		t.Fatalf("unexpected linux-audit history payload: %s (err=%v)", histRec.Body.String(), err)
	}

	// 2. Java Exec Native BOF route validation (returns structured 400 on invalid COFF payload)
	bofRec := sendJSON(http.MethodPost, "/api/sites/"+site.ID+"/java-exec/native/bof", map[string]any{
		"bof_bytes_hex": "00010203",
	})
	if bofRec.Code != http.StatusBadRequest {
		t.Fatalf("POST java-exec/native/bof invalid COFF status = %d: %s", bofRec.Code, bofRec.Body.String())
	}
	if errBody := decodeAPIError(t, bofRec); errBody.ErrorCode == "" {
		t.Fatalf("expected error_code for invalid COFF BOF: %s", bofRec.Body.String())
	}

	// 3. Reverse tunnel CRUD + list routes
	createRTun := sendJSON(http.MethodPost, "/api/reverse-tunnels", map[string]any{
		"name":              "LabRTun",
		"site_id":           site.ID,
		"remote_bind_host":  "127.0.0.1",
		"remote_bind_port":  19090,
		"local_target_host": "127.0.0.1",
		"local_target_port": 8080,
		"enabled":           false,
	})
	if createRTun.Code != http.StatusCreated {
		t.Fatalf("POST /api/reverse-tunnels status = %d: %s", createRTun.Code, createRTun.Body.String())
	}
	var createdWrap struct {
		ReverseTunnel struct {
			ID string `json:"id"`
		} `json:"reverse_tunnel"`
	}
	if err := json.Unmarshal(createRTun.Body.Bytes(), &createdWrap); err != nil || createdWrap.ReverseTunnel.ID == "" {
		t.Fatalf("decode created reverse_tunnel: %s (err=%v)", createRTun.Body.String(), err)
	}
	rtunID := createdWrap.ReverseTunnel.ID

	listRTun := sendJSON(http.MethodGet, "/api/reverse-tunnels", nil)
	if listRTun.Code != http.StatusOK || !strings.Contains(listRTun.Body.String(), rtunID) {
		t.Fatalf("GET /api/reverse-tunnels status=%d body=%s", listRTun.Code, listRTun.Body.String())
	}
	stopRTun := sendJSON(http.MethodPost, "/api/reverse-tunnels/"+rtunID+"/stop", map[string]any{})
	if stopRTun.Code != http.StatusOK {
		t.Fatalf("POST /api/reverse-tunnels/{id}/stop status = %d: %s", stopRTun.Code, stopRTun.Body.String())
	}
	delRTun := sendJSON(http.MethodDelete, "/api/reverse-tunnels/"+rtunID, nil)
	if delRTun.Code != http.StatusOK {
		t.Fatalf("DELETE /api/reverse-tunnels/{id} status = %d: %s", delRTun.Code, delRTun.Body.String())
	}

	// 4. PTY WebSocket OPSEC gate enforcement (403 opsec_blocked + X-NoOne-OPSEC: enabled),
	//    followed by real WebSocket handshake, input/output echo, REST resize & REST close once disabled.
	if _, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), site.ID, "websocket"); err != nil {
		t.Fatalf("UpgradeSiteTransport(websocket): %v", err)
	}

	ts := httptest.NewServer(h)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/sites/" + site.ID + "/terminal/pty?cols=100&rows=28&token=" + token
	_, blockedResp, blockedErr := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if blockedErr == nil {
		t.Fatal("expected WebSocket PTY upgrade to be blocked when OPSEC is enabled")
	}
	if blockedResp == nil || blockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("OPSEC-blocked PTY status = %+v (err=%v), want 403", blockedResp, blockedErr)
	}
	if gotHdr := blockedResp.Header.Get(opsec.HeaderOpsec); gotHdr != "enabled" {
		t.Fatalf("OPSEC-blocked PTY %s header = %q, want %q", opsec.HeaderOpsec, gotHdr, "enabled")
	}
	blockedBody, _ := io.ReadAll(blockedResp.Body)
	_ = blockedResp.Body.Close()
	if !strings.Contains(string(blockedBody), "opsec_blocked") {
		t.Fatalf("OPSEC-blocked PTY body = %q, want error_code opsec_blocked", string(blockedBody))
	}

	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}

	conn, wsResp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if err != nil {
		t.Fatalf("websocket.Dial PTY failed: resp=%+v err=%v", wsResp, err)
	}
	defer func() { _ = conn.CloseNow() }()

	var ptyID string
	var gotEcho bool
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (!gotEcho || ptyID == "") {
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, raw, rErr := conn.Read(readCtx)
		cancel()
		if rErr != nil {
			t.Fatalf("ws read failed: %v", rErr)
		}
		var msg cmdexec.PTYMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("decode PTYMessage: %v (%s)", err, string(raw))
		}
		switch msg.Type {
		case "ready":
			if msg.PTYID != "" && ptyID == "" {
				ptyID = msg.PTYID
				inPayload, _ := json.Marshal(cmdexec.PTYMessage{
					Type:    "input",
					DataB64: base64.StdEncoding.EncodeToString([]byte("id\n")),
				})
				if err := conn.Write(ctx, websocket.MessageText, inPayload); err != nil {
					t.Fatalf("ws write input: %v", err)
				}
			}
		case "output":
			rawOut, _ := base64.StdEncoding.DecodeString(msg.DataB64)
			if string(rawOut) == "id\n" {
				gotEcho = true
			}
		}
	}
	if ptyID == "" || !gotEcho {
		t.Fatalf("PTY handshake/echo incomplete: ptyID=%q gotEcho=%v", ptyID, gotEcho)
	}

	resizeRec := sendJSON(http.MethodPost, "/api/sites/"+site.ID+"/terminal/pty/"+ptyID+"/resize", map[string]any{"cols": 132, "rows": 40})
	if resizeRec.Code != http.StatusOK {
		t.Fatalf("POST pty resize status = %d: %s", resizeRec.Code, resizeRec.Body.String())
	}
	closeRec := sendJSON(http.MethodDelete, "/api/sites/"+site.ID+"/terminal/pty/"+ptyID, nil)
	if closeRec.Code != http.StatusOK {
		t.Fatalf("DELETE pty close status = %d: %s", closeRec.Code, closeRec.Body.String())
	}
}
