package webapi_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
)

type webapiWSFrameTransport struct {
	conn *websocket.Conn
}

func (t *webapiWSFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	msgType, data, err := t.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if msgType != websocket.MessageBinary {
		return nil, io.ErrUnexpectedEOF
	}
	return data, nil
}

func (t *webapiWSFrameTransport) WriteFrame(ctx context.Context, wire []byte) error {
	return t.conn.Write(ctx, websocket.MessageBinary, wire)
}

func (t *webapiWSFrameTransport) Close() error {
	return t.conn.Close(websocket.StatusNormalClosure, "closed")
}

func startRawWSProtocolEndpoint(t *testing.T, psk []byte, useTLS bool) (*httptest.Server, string, string) {
	t.Helper()
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 5})
	var staged atomic.Bool

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			srvMux, err := mux.NewSession(&webapiWSFrameTransport{conn: conn}, mux.Config{
				Role:       mux.RoleServer,
				Keys:       keys,
				EndpointID: epID,
				UnaryHandler: func(ctx context.Context, hdr envelope.Header, reqMap map[string]any) (map[string]any, uint8, error) {
					if hdr.Mode == envelope.ModeHandshake {
						raw, encErr := handshake.EncodeResponse(&handshake.EndpointCapabilities{
							Status:         "ok",
							BootInstanceID: "boot-ws-webapi",
							Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17.0.1", WorkerModel: "resident"},
							Capabilities: handshake.Capabilities{
								MemoryResident:   true,
								LocalCacheStore:  handshake.CacheCollectibleLoader,
								WebSocketUpgrade: true,
								StreamStaged:     true,
								HostTrack:        "java_raw_ws",
							},
						})
						if encErr != nil {
							return nil, 0, encErr
						}
						m, decErr := ntlv.DecodeMap(raw)
						return m, 0, decErr
					}
					return map[string]any{"status": "ok", "boot_instance_id": "boot-ws-webapi"}, 0, nil
				},
			})
			if err != nil {
				return
			}
			defer srvMux.Close()
			srvMux.Wait()
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hdr, plain, err := envelope.UnpackFrame(keys, body, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "boot-ws-webapi",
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
					"boot_instance_id": "boot-ws-webapi",
					"stream_staged":    true,
					"capabilities": map[string]any{
						"memory_resident":   true,
						"websocket_upgrade": true,
						"http2_trailers":    false,
						"chunked_streaming": false,
						"stream_staged":     true,
						"host_track":        "java_raw_ws",
					},
				})
			case "transport_unstage":
				staged.Store(false)
				respPlain, _ = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-ws-webapi",
					"stream_staged":    false,
				})
			default:
				respPlain, _ = ntlv.EncodeMap(map[string]any{"status": "ok", "boot_instance_id": "boot-ws-webapi"})
			}
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: hdr.Mode, Flags: envelope.FlagResponse, EndpointID: epID, Nonce: nonce, TraceID: hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	})

	if useTLS {
		srv := httptest.NewTLSServer(handler)
		t.Cleanup(srv.Close)
		caPEM := string(pem.EncodeToMemory(&pem.Block{
			Type:  "CERTIFICATE",
			Bytes: srv.Certificate().Raw,
		}))
		return srv, "wss://" + strings.TrimPrefix(srv.URL, "https://") + "/ws", caPEM
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/ws", ""
}

func TestWebAPISupportsWSAndWSSEndpointsEndToEnd(t *testing.T) {
	srv, _, token := newTestServer(t)
	handler := srv.Handler()

	doReq := func(method, path string, payload any) *httptest.ResponseRecorder {
		var body bytes.Buffer
		if payload != nil {
			if err := json.NewEncoder(&body).Encode(payload); err != nil {
				t.Fatalf("encode payload: %v", err)
			}
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, &body)
		req.Host = "127.0.0.1:18760"
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Reject invalid ws/wss endpoint variants (embedded credentials, query parameters, unsupported scheme).
	for _, bad := range []string{
		"ws://user:pass@127.0.0.1:8080/ws",
		"wss://127.0.0.1:8443/ws?gate=1",
		"ftp://127.0.0.1:21/ws",
		"ws:///ws",
	} {
		rec := doReq(http.MethodPost, "/api/sites", map[string]any{
			"name":     "Bad Endpoint",
			"runtime":  "java",
			"endpoint": bad,
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for endpoint %q, got %d body=%s", bad, rec.Code, rec.Body.String())
		}
	}

	// Verify ws:// and wss:// protocol/tls_mode calculation + draft test + site test + transport upgrade/downgrade.
	cases := []struct {
		name         string
		useTLS       bool
		upperScheme  bool
		tlsVerify    bool
		useCustomCA  bool
		wantProtocol string
		wantTLSMode  string
	}{
		{
			name:         "ws_plain",
			useTLS:       false,
			upperScheme:  true,
			wantProtocol: "ws",
			wantTLSMode:  "ws",
		},
		{
			name:         "wss_insecure",
			useTLS:       true,
			tlsVerify:    false,
			useCustomCA:  false,
			wantProtocol: "wss",
			wantTLSMode:  "wss_insecure",
		},
		{
			name:         "wss_custom_ca",
			useTLS:       true,
			tlsVerify:    true,
			useCustomCA:  true,
			wantProtocol: "wss",
			wantTLSMode:  "wss_custom_ca",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			psk := bytes.Repeat([]byte{0x44}, envelope.KeySize)
			pskHex := hex.EncodeToString(psk)
			_, ep, caPEM := startRawWSProtocolEndpoint(t, psk, tc.useTLS)
			inputEP := ep
			if tc.upperScheme {
				inputEP = "WS://" + strings.TrimPrefix(ep, "ws://")
			}
			sendCA := ""
			if tc.useCustomCA {
				sendCA = caPEM
			}

			// 1. Draft connection test over ws:// / wss://
			draftRec := doReq(http.MethodPost, "/api/sites/test-draft", map[string]any{
				"runtime":     "java",
				"endpoint":    inputEP,
				"psk_hex":     pskHex,
				"tls_verify":  tc.tlsVerify,
				"ca_cert_pem": sendCA,
			})
			if draftRec.Code != http.StatusOK {
				t.Fatalf("draft test-connection status=%d body=%s", draftRec.Code, draftRec.Body.String())
			}

			// 2. Create site with ws:// / wss://
			createRec := doReq(http.MethodPost, "/api/sites", map[string]any{
				"name":        "RawWS " + tc.name,
				"runtime":     "java",
				"endpoint":    inputEP,
				"psk_hex":     pskHex,
				"tls_verify":  tc.tlsVerify,
				"ca_cert_pem": sendCA,
			})
			if createRec.Code != http.StatusCreated {
				t.Fatalf("create site status=%d body=%s", createRec.Code, createRec.Body.String())
			}
			var created struct {
				Site struct {
					ID       string `json:"id"`
					Endpoint string `json:"endpoint"`
					Protocol string `json:"protocol"`
					TLSMode  string `json:"tls_mode"`
				} `json:"site"`
			}
			if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
				t.Fatalf("decode create response: %v", err)
			}
			if created.Site.Endpoint != ep {
				t.Fatalf("normalized endpoint = %q, want %q", created.Site.Endpoint, ep)
			}
			if created.Site.Protocol != tc.wantProtocol || created.Site.TLSMode != tc.wantTLSMode {
				t.Fatalf("site view protocol=%q tls_mode=%q, want %q/%q",
					created.Site.Protocol, created.Site.TLSMode, tc.wantProtocol, tc.wantTLSMode)
			}

			// 3. Test site connection: native ws:// / wss:// endpoint auto-upgrades to active WebSocket stream.
			testRec := doReq(http.MethodPost, "/api/sites/"+created.Site.ID+"/check", nil)
			if testRec.Code != http.StatusOK {
				t.Fatalf("test site connection status=%d body=%s", testRec.Code, testRec.Body.String())
			}
			if !strings.Contains(testRec.Body.String(), `"active_transport":"websocket"`) {
				t.Fatalf("expected auto-upgraded active_transport=websocket on check, got body=%s", testRec.Body.String())
			}

			// 4. Explicit upgrade remains idempotent on active WebSocket stream.
			upRec := doReq(http.MethodPost, "/api/sites/"+created.Site.ID+"/transport/upgrade", map[string]any{
				"preferred": "websocket",
			})
			if upRec.Code != http.StatusOK {
				t.Fatalf("upgrade transport status=%d body=%s", upRec.Code, upRec.Body.String())
			}
			if !strings.Contains(upRec.Body.String(), `"active_transport":"websocket"`) {
				t.Fatalf("expected active_transport=websocket, got body=%s", upRec.Body.String())
			}

			// 5. Downgrade transport back to unary_http
			downRec := doReq(http.MethodPost, "/api/sites/"+created.Site.ID+"/transport/downgrade", nil)
			if downRec.Code != http.StatusOK {
				t.Fatalf("downgrade transport status=%d body=%s", downRec.Code, downRec.Body.String())
			}
			if !strings.Contains(downRec.Body.String(), `"active_transport":"unary_http"`) {
				t.Fatalf("expected active_transport=unary_http, got body=%s", downRec.Body.String())
			}
		})
	}

	// Verify wss_strict tls_mode when tls_verify=true without custom CA.
	strictRec := doReq(http.MethodPost, "/api/sites", map[string]any{
		"name":       "WSS Strict",
		"runtime":    "java",
		"endpoint":   "wss://127.0.0.1:8443/ws",
		"tls_verify": true,
	})
	if strictRec.Code != http.StatusCreated {
		t.Fatalf("create wss strict site status=%d body=%s", strictRec.Code, strictRec.Body.String())
	}
	if !strings.Contains(strictRec.Body.String(), `"protocol":"wss"`) || !strings.Contains(strictRec.Body.String(), `"tls_mode":"wss_strict"`) {
		t.Fatalf("expected protocol=wss tls_mode=wss_strict, got body=%s", strictRec.Body.String())
	}
}
