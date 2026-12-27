package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/javaexec"
	"noone/internal/tunnelproxy"
)

func TestExecuteNativeBOFRejectsConflictingArgsAndBase64(t *testing.T) {
	ctx := context.Background()
	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "BOF-Conflict-Args",
		Runtime:  "java",
		Endpoint: "http://127.0.0.1:1/unreachable",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	coff := make([]byte, 20+40)
	binary.LittleEndian.PutUint16(coff[0:2], 0x8664)
	binary.LittleEndian.PutUint16(coff[2:4], 1)

	_, execErr := svc.ExecuteNativeBOF(ctx, app.AdminActor(), site.ID, app.JavaNativeBOFInput{
		BOFBytesB64: base64.StdEncoding.EncodeToString(coff),
		Args:        []javaexec.BOFArg{{Type: "i", Value: "123"}},
		BOFArgsB64:  base64.StdEncoding.EncodeToString([]byte{0x04, 0, 0, 0, 1, 0, 0, 0}),
	})
	if execErr == nil {
		t.Fatal("expected invalid_argument error when both args and bof_args_b64 are supplied")
	}
	if code, ok := javaexec.IsErrorCode(execErr); !ok || code != "invalid_argument" {
		t.Fatalf("ExecuteNativeBOF conflicting args error = %v (code=%q, ok=%v), want invalid_argument", execErr, code, ok)
	}
}

func TestDeleteSiteAndDowngradeCleanUpReverseTunnelsAndPTY(t *testing.T) {
	ctx := context.Background()
	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	psk := bytes.Repeat([]byte{0x61}, 32)
	var bindOpenCount, bindCloseCount atomic.Int32
	var ptyClosed atomic.Bool

	remote := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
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
			case "bind_open":
				bindOpenCount.Add(1)
				return map[string]any{
					"status":     "ok",
					"op":         "bind_ack",
					"bind_id":    req["bind_id"],
					"ok":         true,
					"bound_host": "127.0.0.1",
					"bound_port": 29494,
				}
			case "bind_close":
				bindCloseCount.Add(1)
				return map[string]any{"status": "ok", "op": "bind_ack", "ok": true, "closed": true}
			}
			return map[string]any{"status": "ok", "runtime": "java"}
		},
		StreamHandler: func(_ context.Context, st *mux.Stream) {
			defer func() {
				ptyClosed.Store(true)
				_ = st.Close()
			}()
			readyInfo, _ := json.Marshal(cmdexec.PTYReadyInfo{PTYMode: "pty", PID: 3001, Shell: "/bin/sh", Cols: 80, Rows: 24})
			_, _ = st.Write(append([]byte{cmdexec.PtySubReady}, readyInfo...))
			buf := make([]byte, 512)
			for {
				if _, rErr := st.Read(buf); rErr != nil {
					return
				}
			}
		},
	})
	defer remote.HTTPServer.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RT-Site-Cleanup",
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

	ptySess, err := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("OpenTerminalPTY: %v", err)
	}
	defer func() { _ = ptySess.Close() }()

	enabled := true
	rtStatus, err := svc.CreateReverseTunnel(ctx, app.AdminActor(), app.ReverseTunnelInput{
		Name:            "RT-Site-Delete-Cleanup",
		SiteID:          site.ID,
		RemoteBindHost:  "127.0.0.1",
		RemoteBindPort:  29494,
		LocalTargetHost: "127.0.0.1",
		LocalTargetPort: 8080,
		Enabled:         &enabled,
	})
	if err != nil {
		t.Fatalf("CreateReverseTunnel: %v", err)
	}
	if !rtStatus.Running || bindOpenCount.Load() != 1 {
		t.Fatalf("expected active reverse tunnel before DeleteSite, got status=%+v bindOpen=%d", rtStatus, bindOpenCount.Load())
	}

	if err := svc.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}

	if bindCloseCount.Load() < 1 {
		t.Errorf("DeleteSite failed to close active reverse tunnel on remote endpoint: bindCloseCount=%d, want >= 1", bindCloseCount.Load())
	}

	deadline := time.Now().Add(2 * time.Second)
	for !ptyClosed.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !ptyClosed.Load() {
		t.Errorf("DeleteSite failed to close active PTY session on site")
	}

	var _ = tunnelproxy.ReverseTunnelStatus{}
}
