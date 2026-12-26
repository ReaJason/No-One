package webapi_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/opsec"
	"noone/internal/store"
)

func TestPhase3Security_OpenTerminalPTYOpsecGateBoundaries(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	psk := make([]byte, envelope.KeySize)
	for i := range psk {
		psk[i] = byte(0x41 + i)
	}
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("DefaultSiteBaseID: %v", err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9})

	var staged atomic.Bool
	var ptyStreamOpens atomic.Int32
	var wg sync.WaitGroup

	mockEP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			if r.Header.Get(carrier.UpgradeAuthHeader) == "" || !staged.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			wsTr := &webapiWSFrameTransport{conn: conn}
			codec, err := negotiateWebAPITestWSCodec(r.Context(), wsTr, keys, epID)
			if err != nil {
				return
			}
			srvMux, err := mux.NewSession(wsTr, mux.Config{
				Role:  mux.RoleServer,
				Codec: codec,
				UnaryHandler: func(_ context.Context, _ map[string]any) (map[string]any, uint8, error) {
					return map[string]any{"status": "ok", "boot_instance_id": "boot-pty-opsec"}, 0, nil
				},
			})
			if err != nil {
				return
			}
			defer srvMux.Close()

			wg.Go(func() {
				for {
					st, accErr := srvMux.AcceptStream(ctx)
					if accErr != nil {
						return
					}
					if st.TargetType() != mux.StreamTargetPTY {
						_ = st.AbortLocal(mux.ResetCodeInvalidArgument, "unexpected stream target")
						continue
					}
					ptyStreamOpens.Add(1)
					go func(stream *mux.Stream) {
						_, _ = stream.Write([]byte{cmdexec.PtySubReady})
						_, _ = stream.Write([]byte(`{"pty_mode":"pty","pid":4242,"shell":"/bin/sh","cols":80,"rows":24}`))
						buf := make([]byte, 512)
						for {
							n, rErr := stream.Read(buf)
							if n > 0 && buf[0] == cmdexec.PtySubInput {
								_, _ = stream.Write(append([]byte{cmdexec.PtySubOutput}, buf[1:n]...))
							}
							if rErr != nil {
								break
							}
						}
						var exit [5]byte
						exit[0] = cmdexec.PtySubExit
						binary.BigEndian.PutUint32(exit[1:5], 0)
						_, _ = stream.Write(exit[:])
						_ = stream.CloseWrite()
					}(st)
				}
			})
			srvMux.Wait()
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hdr, plain, err := envelope.UnpackFrame(keys, body, envelope.UnpackOptions{
			ExpectResponse:     false,
			NowUnix:            uint32(time.Now().Unix()),
			SkipTimestampCheck: true,
		})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "boot-pty-opsec",
				Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17.0.1", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:   true,
					LocalCacheStore:  handshake.CacheCollectibleLoader,
					WebSocketUpgrade: true,
					StreamStaged:     staged.Load(),
					HostTrack:        "java_raw_ws",
				},
			})
		} else {
			reqMap, _ := ntlv.DecodeMap(plain)
			op, _ := ntlv.GetString(reqMap, "op")
			switch op {
			case "transport_stage":
				staged.Store(true)
				respPlain, _ = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-pty-opsec",
					"stream_staged":    true,
					"capabilities": map[string]any{
						"memory_resident":   true,
						"websocket_upgrade": true,
						"stream_staged":     true,
						"host_track":        "java_raw_ws",
					},
				})
			default:
				respPlain, _ = ntlv.EncodeMap(map[string]any{"status": "ok", "boot_instance_id": "boot-pty-opsec"})
			}
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epID,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respWire)
	}))
	t.Cleanup(func() {
		cancel()
		mockEP.Close()
		wg.Wait()
	})

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "pty-opsec-boundary",
		Runtime:  "java",
		Endpoint: mockEP.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), site.ID, "websocket"); err != nil {
		t.Fatalf("UpgradeSiteTransport(websocket): %v", err)
	}

	ts := httptest.NewServer(h)
	defer ts.Close()
	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/sites/" + site.ID + "/terminal/pty"

	// 1. Default workspace OPSEC must be enabled.
	opsecStatus, err := svc.GetOpsecStatus(ctx)
	if err != nil || !opsecStatus.Enabled {
		t.Fatalf("expected OPSEC enabled by default, got status=%+v err=%v", opsecStatus, err)
	}

	// 2. Auth and Origin enforcement must reject before OPSEC check without emitting X-NoOne-OPSEC: enabled.
	_, unauthResp, unauthErr := websocket.Dial(ctx, wsBase+"?cols=80&rows=24", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if unauthErr == nil || unauthResp == nil || unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status = %+v (err=%v), want 401", unauthResp, unauthErr)
	}
	if got := unauthResp.Header.Get(opsec.HeaderOpsec); got != "" {
		t.Fatalf("401 response unexpectedly set %s = %q", opsec.HeaderOpsec, got)
	}
	_ = unauthResp.Body.Close()

	_, badOrigResp, badOrigErr := websocket.Dial(ctx, wsBase+"?cols=80&rows=24&token="+token, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if badOrigErr == nil || badOrigResp == nil || badOrigResp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad origin status = %+v (err=%v), want 403", badOrigResp, badOrigErr)
	}
	badOrigBody, _ := io.ReadAll(badOrigResp.Body)
	_ = badOrigResp.Body.Close()
	if !strings.Contains(string(badOrigBody), "forbidden_origin") || badOrigResp.Header.Get(opsec.HeaderOpsec) != "" {
		t.Fatalf("bad origin body=%q header=%q, want forbidden_origin without OPSEC header", string(badOrigBody), badOrigResp.Header.Get(opsec.HeaderOpsec))
	}

	// 3. Invalid query inputs must still return 400 before OPSEC interception.
	for _, tc := range []struct {
		query    string
		wantCode string
	}{
		{"?cols=0&rows=24&token=" + token, "invalid_input"},
		{"?cols=80&rows=-1&token=" + token, "invalid_input"},
		{"?cols=80&rows=24&allow_pipe_fallback=notabool&token=" + token, "invalid_input"},
		{"?cols=80&rows=24&shell=sh%00bad&token=" + token, "invalid_argument"},
	} {
		_, badResp, badErr := websocket.Dial(ctx, wsBase+tc.query, &websocket.DialOptions{
			HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
		})
		if badErr == nil || badResp == nil || badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("query %s status = %+v (err=%v), want 400", tc.query, badResp, badErr)
		}
		badBody, _ := io.ReadAll(badResp.Body)
		_ = badResp.Body.Close()
		if !strings.Contains(string(badBody), tc.wantCode) {
			t.Fatalf("query %s body = %q, want %s", tc.query, string(badBody), tc.wantCode)
		}
		if got := badResp.Header.Get(opsec.HeaderOpsec); got != "" {
			t.Fatalf("400 response for %s unexpectedly carried %s=%q", tc.query, opsec.HeaderOpsec, got)
		}
	}

	// 4. OPSEC enabled blocks WebSocket PTY upgrade with 403, X-NoOne-OPSEC: enabled, error_code=opsec_blocked,
	//    cannot be bypassed via query parameters, and never opens a remote Mux PTY stream.
	_, blockedResp, blockedErr := websocket.Dial(ctx, wsBase+"?cols=80&rows=24&enforce_opsec=false&EnforceOpsec=false&token="+token, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if blockedErr == nil || blockedResp == nil || blockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("OPSEC-blocked PTY status = %+v (err=%v), want 403", blockedResp, blockedErr)
	}
	if got := blockedResp.Header.Get(opsec.HeaderOpsec); got != "enabled" {
		t.Fatalf("OPSEC-blocked PTY %s = %q, want %q", opsec.HeaderOpsec, got, "enabled")
	}
	if gotOp := blockedResp.Header.Get(opsec.HeaderOpsecOperation); gotOp != "" {
		t.Fatalf("OPSEC-blocked PTY %s = %q, want empty", opsec.HeaderOpsecOperation, gotOp)
	}
	blockedBody, _ := io.ReadAll(blockedResp.Body)
	_ = blockedResp.Body.Close()
	if !strings.Contains(string(blockedBody), cmdexec.CodeOpsecBlocked) {
		t.Fatalf("OPSEC-blocked PTY body = %q, want %q", string(blockedBody), cmdexec.CodeOpsecBlocked)
	}
	if ptyStreamOpens.Load() != 0 {
		t.Fatalf("ptyStreamOpens = %d while OPSEC enabled, want 0", ptyStreamOpens.Load())
	}

	// Verify audit activity entry for the OPSEC-blocked attempt.
	activities, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{
		SiteID: site.ID,
		Action: "cmd.pty",
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("ListActivityFiltered: %v", err)
	}
	foundDeny := false
	for _, act := range activities {
		if act.Decision == "deny" && act.ResultCode == cmdexec.CodeOpsecBlocked {
			foundDeny = true
			break
		}
	}
	if !foundDeny {
		t.Fatalf("expected cmd.pty deny/opsec_blocked activity entry, got %+v", activities)
	}

	// 5. Service.OpenTerminalPTY directly honors EnforceOpsec=true vs EnforceOpsec=false while OPSEC is enabled.
	_, directBlockedErr := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{
		Cols:         80,
		Rows:         24,
		EnforceOpsec: true,
	})
	var cmdErr *cmdexec.Error
	if !errors.As(directBlockedErr, &cmdErr) || cmdErr.Code != cmdexec.CodeOpsecBlocked {
		t.Fatalf("direct OpenTerminalPTY(EnforceOpsec:true) err = %v, want *cmdexec.Error(%q)", directBlockedErr, cmdexec.CodeOpsecBlocked)
	}
	if ptyStreamOpens.Load() != 0 {
		t.Fatalf("ptyStreamOpens = %d after direct OPSEC block, want 0", ptyStreamOpens.Load())
	}

	internalSess, err := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{
		Cols:         80,
		Rows:         24,
		EnforceOpsec: false,
	})
	if err != nil {
		t.Fatalf("direct OpenTerminalPTY(EnforceOpsec:false) failed while OPSEC enabled: %v", err)
	}
	if ptyStreamOpens.Load() != 1 {
		t.Fatalf("ptyStreamOpens = %d after EnforceOpsec:false open, want 1", ptyStreamOpens.Load())
	}
	_ = svc.CloseTerminalPTY(ctx, app.AdminActor(), site.ID, internalSess.ID)

	// 6. Dynamic OPSEC toggle: disable -> connect WS PTY -> re-enable -> new WS PTY is blocked again,
	//    while resize & close on the already-open PTY remain functional and emit NO OPSEC warning headers.
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}
	conn, openResp, err := websocket.Dial(ctx, wsBase+"?cols=80&rows=24&token="+token, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if err != nil {
		t.Fatalf("websocket.Dial with OPSEC disabled failed: resp=%+v err=%v", openResp, err)
	}
	defer func() { _ = conn.CloseNow() }()

	var activePTYID string
	readCtx, readCancel := context.WithTimeout(ctx, 3*time.Second)
	_, rawReady, err := conn.Read(readCtx)
	readCancel()
	if err != nil {
		t.Fatalf("read ready frame: %v", err)
	}
	var readyMsg cmdexec.PTYMessage
	if err := json.Unmarshal(rawReady, &readyMsg); err != nil || readyMsg.PTYID == "" {
		t.Fatalf("unexpected ready message %q (err=%v)", string(rawReady), err)
	}
	activePTYID = readyMsg.PTYID

	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), true); err != nil {
		t.Fatalf("SetOpsecEnabled(true): %v", err)
	}

	_, secondBlockedResp, secondBlockedErr := websocket.Dial(ctx, wsBase+"?cols=80&rows=24&token="+token, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if secondBlockedErr == nil || secondBlockedResp == nil || secondBlockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("re-enabled OPSEC second PTY status = %+v (err=%v), want 403", secondBlockedResp, secondBlockedErr)
	}
	if got := secondBlockedResp.Header.Get(opsec.HeaderOpsec); got != "enabled" {
		t.Fatalf("re-enabled OPSEC second PTY %s = %q, want %q", opsec.HeaderOpsec, got, "enabled")
	}
	_ = secondBlockedResp.Body.Close()

	// Resize and close on existing active session still succeed with NO OPSEC warning headers.
	resizeBody, _ := json.Marshal(map[string]any{"cols": 120, "rows": 36})
	resizeReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sites/"+site.ID+"/terminal/pty/"+activePTYID+"/resize", bytes.NewReader(resizeBody))
	resizeReq.Header.Set("X-NoOne-Token", token)
	resizeReq.Header.Set("Content-Type", "application/json")
	resizeResp, err := http.DefaultClient.Do(resizeReq)
	if err != nil {
		t.Fatalf("POST resize: %v", err)
	}
	_ = resizeResp.Body.Close()
	if resizeResp.StatusCode != http.StatusOK {
		t.Fatalf("POST resize status = %d, want 200", resizeResp.StatusCode)
	}
	if got := resizeResp.Header.Get(opsec.HeaderOpsec); got != opsec.HeaderValueNoOpsec {
		t.Fatalf("POST resize %s = %q, want %q", opsec.HeaderOpsec, got, opsec.HeaderValueNoOpsec)
	}
	if gotOp := resizeResp.Header.Get(opsec.HeaderOpsecOperation); gotOp != opsec.OperationCmdPTY {
		t.Fatalf("POST resize %s = %q, want %q", opsec.HeaderOpsecOperation, gotOp, opsec.OperationCmdPTY)
	}

	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/sites/"+site.ID+"/terminal/pty/"+activePTYID, http.NoBody)
	delReq.Header.Set("X-NoOne-Token", token)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE pty: %v", err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE pty status = %d, want 200", delResp.StatusCode)
	}
}
