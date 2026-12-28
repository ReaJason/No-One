package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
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
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/javaexec"
)

type ptyTestWSFrameTransport struct {
	conn *websocket.Conn
}

func (t *ptyTestWSFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	_, data, err := t.conn.Read(ctx)
	return data, err
}

func (t *ptyTestWSFrameTransport) WriteFrame(ctx context.Context, frame []byte) error {
	return t.conn.Write(ctx, websocket.MessageBinary, frame)
}

func (t *ptyTestWSFrameTransport) Close() error {
	return t.conn.Close(websocket.StatusNormalClosure, "closed")
}

func negotiatePTYTestWSCodec(
	ctx context.Context,
	tr mux.FrameTransport,
	keys envelope.DerivedKeys,
	epID [envelope.EndpointIDSize]byte,
	localHello mux.MuxHello,
) (*envelope.SessionCodec, error) {
	openWire, err := tr.ReadFrame(ctx)
	if err != nil {
		return nil, err
	}
	hdr, plain, err := envelope.UnpackFrame(keys, openWire, envelope.UnpackOptions{
		ExpectResponse:     false,
		NowUnix:            uint32(time.Now().Unix()),
		SkipTimestampCheck: true,
	})
	if err != nil {
		return nil, err
	}
	req, err := handshake.DecodeSessionOpenRequest(plain)
	if err != nil {
		return nil, err
	}
	suite, ok := handshake.NegotiateCipherSuite(req.Suites, []envelope.CipherSuite{
		envelope.SuiteAES128GCM,
		envelope.SuiteAES128CTRHMACSHA256,
		envelope.SuiteChaCha20Poly1305,
		envelope.SuiteChaCha20HMACSHA256,
	})
	if !ok {
		return nil, io.ErrUnexpectedEOF
	}
	var serverSalt [envelope.SessionSaltSize]byte
	_, _ = rand.Read(serverSalt[:])
	sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, suite, req.ClientSalt, serverSalt)
	if err != nil {
		return nil, err
	}
	codec, err := envelope.NewSessionCodec(sessKeys, false)
	if err != nil {
		return nil, err
	}
	var respHello []byte
	if len(req.MuxHello) > 0 {
		respHello = localHello.Encode()
	}
	respPlain, err := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
		Suite:      suite,
		ServerSalt: serverSalt,
		MuxHello:   respHello,
	})
	if err != nil {
		return nil, err
	}
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	respWire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeHandshake,
		Flags:       envelope.FlagResponse,
		CipherSuite: hdr.CipherSuite,
		EndpointID:  epID,
		Nonce:       nonce,
		TraceID:     hdr.TraceID,
	}, respPlain)
	if err != nil {
		return nil, err
	}
	if err := tr.WriteFrame(ctx, respWire); err != nil {
		return nil, err
	}
	return codec, nil
}

func TestOpenTerminalPTYAutoStageHelperCachesAndRestagesOnBootChange(t *testing.T) {
	runtimes := []struct {
		name           string
		runtime        string
		runtimeVersion string
		runtimeTier    uint8
	}{
		{
			name:           "java",
			runtime:        "java",
			runtimeVersion: "17.0.10",
			runtimeTier:    handshake.RuntimeTierJava11Plus,
		},
		{
			name:           "dotnet",
			runtime:        "dotnet",
			runtimeVersion: "8.0.4",
			runtimeTier:    handshake.RuntimeTierNet8,
		},
	}

	for _, tc := range runtimes {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
			if err != nil {
				t.Fatalf("app.Open: %v", err)
			}
			t.Cleanup(func() { _ = svc.Close() })

			psk := bytes.Repeat([]byte{0x52}, 32)
			var stageCalls atomic.Int32

			remote := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
				PSK:             psk,
				EnableWebSocket: true,
				StreamStaged:    true,
				BootInstanceID:  "boot-helper-1",
				RuntimeTier:     tc.runtimeTier,
				RuntimeLanguage: tc.runtime,
				RuntimeVersion:  tc.runtimeVersion,
				RuntimeOS:       "Linux",
				RuntimeArch:     "x86_64",
				Handler: func(_ context.Context, req map[string]any) map[string]any {
					op, _ := ntlv.GetString(req, "op")
					if op != "plugin_exec" {
						return map[string]any{"status": "ok", "runtime": tc.runtime}
					}
					pluginID, _ := ntlv.GetString(req, "plugin_id")
					args, _ := req["args"].(map[string]any)
					switch tc.runtime {
					case "java":
						if pluginID == assets.PluginIDJavaCodeExecHost &&
							ntlv.ScalarString(args["action"]) == "layer_exec" &&
							ntlv.ScalarString(args["layer_id"]) == javaexec.NativeHelperID {
							layerArgs, _ := args["layer_args"].(map[string]any)
							helperBytes, _ := layerArgs["helper_bytes"].([]byte)
							if ntlv.ScalarString(layerArgs["action"]) == "native_probe" &&
								ntlv.ScalarString(layerArgs["verify_helper"]) == "1" &&
								len(helperBytes) > 0 &&
								ntlv.ScalarString(layerArgs["helper_sha256"]) != "" {
								stageCalls.Add(1)
								return map[string]any{
									"status":  "ok",
									"runtime": "java",
									"data": map[string]any{
										"ok":            "1",
										"host_id":       "host-pty-stage",
										"helper_staged": "1",
									},
								}
							}
						}
					case "dotnet":
						if pluginID == assets.PluginIDDotNetNativeHelper {
							helperBytes, _ := args["helper_bytes"].([]byte)
							if ntlv.ScalarString(args["action"]) == "native_probe" &&
								ntlv.ScalarString(args["verify_helper"]) == "1" &&
								len(helperBytes) > 0 &&
								ntlv.ScalarString(args["helper_sha256"]) != "" {
								stageCalls.Add(1)
								return map[string]any{
									"status":  "ok",
									"runtime": "dotnet",
									"data": map[string]any{
										"ok":            "1",
										"host_id":       "dotnet-pty-stage",
										"helper_staged": "1",
									},
								}
							}
						}
					}
					return map[string]any{
						"status":  "ok",
						"runtime": tc.runtime,
						"data":    map[string]any{"ok": "1"},
					}
				},
				StreamHandler: func(_ context.Context, st *mux.Stream) {
					defer func() { _ = st.Close() }()
					readyInfo, _ := json.Marshal(cmdexec.PTYReadyInfo{
						PTYMode: "pty",
						PID:     5001,
						Shell:   "/bin/sh",
						Cols:    80,
						Rows:    24,
					})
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
				Name:             "PTY-AutoStage-" + tc.name,
				Runtime:          tc.runtime,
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
			if _, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), site.ID, "websocket"); err != nil {
				t.Fatalf("UpgradeSiteTransport: %v", err)
			}

			// First open stages the helper once.
			sess1, err := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{Cols: 80, Rows: 24})
			if err != nil {
				t.Fatalf("OpenTerminalPTY #1: %v", err)
			}
			_ = sess1.Close()
			if got := stageCalls.Load(); got != 1 {
				t.Fatalf("stageCalls after #1 = %d, want 1", got)
			}

			// Second open with identical (siteID, bootInstanceID) hits cache with zero extra RPCs.
			sess2, err := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{Cols: 80, Rows: 24})
			if err != nil {
				t.Fatalf("OpenTerminalPTY #2: %v", err)
			}
			_ = sess2.Close()
			if got := stageCalls.Load(); got != 1 {
				t.Fatalf("stageCalls after cached #2 = %d, want 1", got)
			}

			// Rotate remote BootInstanceID and re-establish session; helper must re-stage.
			remote.SetBootInstanceID("boot-helper-2")
			remote.SetStreamStaged(true)
			if _, err := svc.ConnectSite(ctx, app.AdminActor(), site.ID); err != nil {
				t.Fatalf("ConnectSite after boot rotation: %v", err)
			}
			if _, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), site.ID, "websocket"); err != nil {
				t.Fatalf("UpgradeSiteTransport after boot rotation: %v", err)
			}

			sess3, err := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{Cols: 80, Rows: 24})
			if err != nil {
				t.Fatalf("OpenTerminalPTY #3 after boot change: %v", err)
			}
			_ = sess3.Close()
			if got := stageCalls.Load(); got != 2 {
				t.Fatalf("stageCalls after boot change #3 = %d, want 2", got)
			}

			// Fourth open under new bootInstanceID hits cache again.
			sess4, err := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{Cols: 80, Rows: 24})
			if err != nil {
				t.Fatalf("OpenTerminalPTY #4: %v", err)
			}
			_ = sess4.Close()
			if got := stageCalls.Load(); got != 2 {
				t.Fatalf("stageCalls after cached #4 = %d, want 2", got)
			}
		})
	}
}

func TestOpenTerminalPTYAutoStageFailureIsNonFatal(t *testing.T) {
	ctx := context.Background()
	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	psk := bytes.Repeat([]byte{0x53}, 32)
	var stageAttempts atomic.Int32

	remote := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		EnableWebSocket: true,
		StreamStaged:    true,
		BootInstanceID:  "boot-stage-fail",
		RuntimeTier:     handshake.RuntimeTierJava11Plus,
		RuntimeLanguage: "java",
		RuntimeVersion:  "17.0.10",
		RuntimeOS:       "Linux",
		RuntimeArch:     "x86_64",
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			op, _ := ntlv.GetString(req, "op")
			if op == "plugin_exec" {
				stageAttempts.Add(1)
				return map[string]any{
					"status":        "error",
					"runtime":       "java",
					"error_code":    "helper_stage_denied",
					"error_message": "simulated helper staging failure",
				}
			}
			return map[string]any{"status": "ok", "runtime": "java"}
		},
		StreamHandler: func(_ context.Context, st *mux.Stream) {
			defer func() { _ = st.Close() }()
			readyInfo, _ := json.Marshal(cmdexec.PTYReadyInfo{
				PTYMode: "pipe",
				PID:     5002,
				Shell:   "/bin/sh",
				Cols:    80,
				Rows:    24,
			})
			_, _ = st.Write(append([]byte{cmdexec.PtySubReady}, readyInfo...))
			buf := make([]byte, 512)
			for {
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
		Name:             "PTY-Stage-Fail-NonFatal",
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
	if _, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), site.ID, "websocket"); err != nil {
		t.Fatalf("UpgradeSiteTransport: %v", err)
	}

	ptySess, err := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("OpenTerminalPTY must succeed when helper staging fails: %v", err)
	}
	defer func() { _ = ptySess.Close() }()

	if stageAttempts.Load() < 1 {
		t.Fatalf("expected at least 1 staging attempt, got %d", stageAttempts.Load())
	}

	select {
	case ev := <-ptySess.Events():
		if ev.Type != "ready" || ev.PTYMode != "pipe" {
			t.Fatalf("first event = %+v, want ready with pty_mode=pipe", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PTY ready event")
	}

	if err := ptySess.SendInput([]byte("ping-pipe\n")); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	select {
	case ev := <-ptySess.Events():
		if ev.Type != "output" {
			t.Fatalf("second event = %+v, want output", ev)
		}
		decoded, decErr := base64.StdEncoding.DecodeString(ev.DataB64)
		if decErr != nil || string(decoded) != "ping-pipe\n" {
			t.Fatalf("decoded output = %q (err=%v), want %q", string(decoded), decErr, "ping-pipe\n")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PTY output event")
	}

	_ = ptySess.Close()

	// Failed staging must not be cached, so a subsequent open retries staging.
	beforeRetry := stageAttempts.Load()
	ptySess2, err := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("OpenTerminalPTY #2: %v", err)
	}
	_ = ptySess2.Close()
	if stageAttempts.Load() <= beforeRetry {
		t.Fatalf("expected failed helper staging to retry on next open (before=%d, after=%d)", beforeRetry, stageAttempts.Load())
	}
}

func TestOpenTerminalPTYRejectsMuxEngineWithoutPTYCapability(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}

	psk := bytes.Repeat([]byte{0x54}, 32)
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("DefaultSiteBaseID: %v", err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})

	noPTYHello := mux.DefaultControllerMuxHello()
	noPTYHello.Flags &^= mux.MuxHelloFlagPTYSupported

	var ptyStreamOpens atomic.Int32
	var wsMu sync.Mutex
	var wsClosing bool
	var wg sync.WaitGroup

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			if r.Header.Get(carrier.UpgradeAuthHeader) == "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			wsMu.Lock()
			if wsClosing {
				wsMu.Unlock()
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			wg.Add(1)
			wsMu.Unlock()
			defer wg.Done()

			conn, wsErr := websocket.Accept(w, r, nil)
			if wsErr != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			wsTr := &ptyTestWSFrameTransport{conn: conn}
			codec, cErr := negotiatePTYTestWSCodec(r.Context(), wsTr, keys, epID, noPTYHello)
			if cErr != nil {
				return
			}
			srvMux, mErr := mux.NewSession(wsTr, mux.Config{
				Role:       mux.RoleServer,
				Codec:      codec,
				LocalHello: &noPTYHello,
				UnaryHandler: func(_ context.Context, _ map[string]any) (map[string]any, uint8, error) {
					return map[string]any{"status": "ok", "boot_instance_id": "boot-no-pty"}, 0, nil
				},
			})
			if mErr != nil {
				return
			}
			defer srvMux.Close()

			muxDone := make(chan struct{})
			defer close(muxDone)
			wg.Go(func() {
				select {
				case <-ctx.Done():
					_ = srvMux.Close()
				case <-muxDone:
				}
			})
			wg.Go(func() {
				for {
					st, accErr := srvMux.AcceptStream(ctx)
					if accErr != nil {
						return
					}
					if st.TargetType() == mux.StreamTargetPTY {
						ptyStreamOpens.Add(1)
					}
					_ = st.AbortLocal(mux.ResetCodeUnsupported, "pty unsupported")
				}
			})
			srvMux.Wait()
			return
		}

		body, rErr := io.ReadAll(r.Body)
		if rErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hdr, plain, uErr := envelope.UnpackFrame(keys, body, envelope.UnpackOptions{
			ExpectResponse:     false,
			NowUnix:            uint32(time.Now().Unix()),
			SkipTimestampCheck: true,
		})
		if uErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "boot-no-pty",
				Runtime: handshake.RuntimeInfo{
					Language:    "nodejs",
					Version:     "20.0.0",
					OS:          "Linux",
					Arch:        "x86_64",
					WorkerModel: "resident",
				},
				Capabilities: handshake.Capabilities{
					MemoryResident:   true,
					LocalCacheStore:  handshake.CacheProcessMem,
					WebSocketUpgrade: true,
					StreamStaged:     true,
				},
			})
		} else {
			reqMap, _ := ntlv.DecodeMap(plain)
			op, _ := ntlv.GetString(reqMap, "op")
			respPlain, _ = ntlv.EncodeMap(map[string]any{
				"status":           "ok",
				"op":               op,
				"boot_instance_id": "boot-no-pty",
			})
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
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer func() {
		_ = svc.Close()
		cancel()
		wsMu.Lock()
		wsClosing = true
		wsMu.Unlock()
		remote.Close()
		wg.Wait()
	}()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "PTY-Unsupported-Mux",
		Runtime:          "nodejs",
		Endpoint:         remote.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.ConnectSite(ctx, app.AdminActor(), site.ID); err != nil {
		t.Fatalf("ConnectSite: %v", err)
	}
	if _, err := svc.UpgradeSiteTransport(ctx, app.AdminActor(), site.ID, "websocket"); err != nil {
		t.Fatalf("UpgradeSiteTransport: %v", err)
	}

	_, openErr := svc.OpenTerminalPTY(ctx, app.AdminActor(), site.ID, cmdexec.PTYOpenRequest{Cols: 80, Rows: 24})
	if openErr == nil {
		t.Fatal("expected unsupported_runtime error when peer MuxHello does not advertise PTY capability")
	}
	if cmdErr, ok := errors.AsType[*cmdexec.Error](openErr); !ok || cmdErr.Code != "unsupported_runtime" {
		t.Fatalf("OpenTerminalPTY err = %v, want *cmdexec.Error(code=%q)", openErr, "unsupported_runtime")
	}
	if ptyStreamOpens.Load() != 0 {
		t.Fatalf("ptyStreamOpens = %d, want 0", ptyStreamOpens.Load())
	}
}
