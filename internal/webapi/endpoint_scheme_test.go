package webapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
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

	"noone/internal/app"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/webapi"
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

func negotiateWebAPITestWSCodec(ctx context.Context, tr mux.FrameTransport, keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte) (*envelope.SessionCodec, error) {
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
	respPlain, err := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
		Suite:      suite,
		ServerSalt: serverSalt,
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
		handleStateless := func(hdr envelope.Header, plain []byte) []byte {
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
				Mode:        hdr.Mode,
				Flags:       envelope.FlagResponse,
				CipherSuite: hdr.CipherSuite,
				EndpointID:  epID,
				Nonce:       nonce,
				TraceID:     hdr.TraceID,
			}, respPlain)
			return respWire
		}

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
			firstWire, err := wsTr.ReadFrame(r.Context())
			if err != nil {
				return
			}
			firstHdr, firstPlain, err := envelope.UnpackFrame(keys, firstWire, envelope.UnpackOptions{
				ExpectResponse:     false,
				NowUnix:            uint32(time.Now().Unix()),
				SkipTimestampCheck: true,
			})
			if err != nil {
				return
			}
			if firstHdr.Mode == envelope.ModeHandshake {
				if openReq, openErr := handshake.DecodeSessionOpenRequest(firstPlain); openErr == nil && len(openReq.Suites) > 0 {
					suite, ok := handshake.NegotiateCipherSuite(openReq.Suites, []envelope.CipherSuite{
						envelope.SuiteAES128GCM,
						envelope.SuiteAES128CTRHMACSHA256,
						envelope.SuiteChaCha20Poly1305,
						envelope.SuiteChaCha20HMACSHA256,
					})
					if !ok {
						return
					}
					var serverSalt [envelope.SessionSaltSize]byte
					_, _ = rand.Read(serverSalt[:])
					sessKeys, kErr := envelope.DeriveSessionKeys(keys.PRK, suite, openReq.ClientSalt, serverSalt)
					if kErr != nil {
						return
					}
					codec, cErr := envelope.NewSessionCodec(sessKeys, false)
					if cErr != nil {
						return
					}
					respPlain, eErr := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
						Suite:      suite,
						ServerSalt: serverSalt,
					})
					if eErr != nil {
						return
					}
					nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
					respWire, pErr := envelope.PackFrame(keys, envelope.Header{
						Mode:        envelope.ModeHandshake,
						Flags:       envelope.FlagResponse,
						CipherSuite: firstHdr.CipherSuite,
						EndpointID:  epID,
						Nonce:       nonce,
						TraceID:     firstHdr.TraceID,
					}, respPlain)
					if pErr != nil || wsTr.WriteFrame(r.Context(), respWire) != nil {
						return
					}
					srvMux, mErr := mux.NewSession(wsTr, mux.Config{
						Role:  mux.RoleServer,
						Codec: codec,
						UnaryHandler: func(ctx context.Context, reqMap map[string]any) (map[string]any, uint8, error) {
							return map[string]any{"status": "ok", "boot_instance_id": "boot-ws-webapi"}, 0, nil
						},
					})
					if mErr != nil {
						return
					}
					defer srvMux.Close()
					srvMux.Wait()
					return
				}
			}
			// Stateless unary exchange over WebSocket.
			_ = wsTr.WriteFrame(r.Context(), handleStateless(firstHdr, firstPlain))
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
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(handleStateless(hdr, plain))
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

func startHTTPStreamProtocolEndpoint(t *testing.T, psk []byte) (*httptest.Server, string) {
	t.Helper()
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})
	var staged atomic.Bool

	makeCaps := func() *handshake.EndpointCapabilities {
		return &handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: "boot-http-webapi",
			Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17.0.1", WorkerModel: "resident"},
			Capabilities: handshake.Capabilities{
				MemoryResident:   true,
				LocalCacheStore:  handshake.CacheCollectibleLoader,
				WebSocketUpgrade: true,
				StreamStaged:     staged.Load(),
				HostTrack:        "java_jakarta_servlet",
			},
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				UnaryHandler: func(ctx context.Context, reqMap map[string]any) (map[string]any, uint8, error) {
					return map[string]any{"status": "ok", "boot_instance_id": "boot-http-webapi"}, 0, nil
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
		switch hdr.Mode {
		case envelope.ModeHandshake:
			respPlain, err = handshake.EncodeResponse(makeCaps())
		case envelope.ModeUnaryRPC:
			reqMap, decErr := ntlv.DecodeMap(plain)
			if decErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			op, _ := ntlv.GetString(reqMap, "op")
			switch op {
			case "transport_stage":
				staged.Store(true)
				respPlain, err = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"stream_staged":    true,
					"boot_instance_id": "boot-http-webapi",
					"capabilities": map[string]any{
						"websocket_upgrade": true,
						"http2_trailers":    false,
						"chunked_streaming": false,
						"host_track":        "java_jakarta_servlet",
					},
				})
			case "transport_unstage":
				staged.Store(false)
				respPlain, err = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"stream_staged":    false,
					"boot_instance_id": "boot-http-webapi",
				})
			default:
				respPlain, err = ntlv.EncodeMap(map[string]any{"status": "ok", "boot_instance_id": "boot-http-webapi"})
			}
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epID,
			Nonce:       respNonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respWire)
	}))
	t.Cleanup(srv.Close)
	return srv, srv.URL + "/agent"
}

func TestHTTPStreamPreferencePersistsAcrossServerRestart(t *testing.T) {
	ws := t.TempDir()
	token := "test-token-stream-persist"

	openAPI := func() (*app.Service, http.Handler) {
		t.Helper()
		svc, err := app.Open(app.Options{
			WorkspaceDir: ws,
			SkipLock:     true,
		})
		if err != nil {
			t.Fatalf("app.Open: %v", err)
		}
		srv := webapi.NewWithToken(svc, nil, nil, "", token)
		return svc, srv.Handler()
	}

	doReq := func(handler http.Handler, method, path string, payload any) *httptest.ResponseRecorder {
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

	psk := bytes.Repeat([]byte{0x55}, envelope.KeySize)
	_, ep := startHTTPStreamProtocolEndpoint(t, psk)

	svc1, h1 := openAPI()
	createRec := doReq(h1, http.MethodPost, "/api/sites", map[string]any{
		"name":     "Persisted HTTP Stream",
		"runtime":  "java",
		"endpoint": ep,
		"psk_hex":  hex.EncodeToString(psk),
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create site status=%d body=%s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	siteID := created.Site.ID

	// 1. Initial check stays on unary_http.
	checkRec1 := doReq(h1, http.MethodPost, "/api/sites/"+siteID+"/check", nil)
	if checkRec1.Code != http.StatusOK {
		t.Fatalf("initial check status=%d body=%s", checkRec1.Code, checkRec1.Body.String())
	}
	if !strings.Contains(checkRec1.Body.String(), `"active_transport":"unary_http"`) {
		t.Fatalf("expected unary_http before upgrade, got %s", checkRec1.Body.String())
	}

	// 2. Manual upgrade remembers preferred_stream_mode = "auto".
	upRec := doReq(h1, http.MethodPost, "/api/sites/"+siteID+"/transport/upgrade", map[string]any{})
	if upRec.Code != http.StatusOK {
		t.Fatalf("upgrade status=%d body=%s", upRec.Code, upRec.Body.String())
	}
	if !strings.Contains(upRec.Body.String(), `"active_transport":"websocket"`) || !strings.Contains(upRec.Body.String(), `"preferred_stream_mode":"auto"`) {
		t.Fatalf("expected websocket + preferred_stream_mode=auto, got %s", upRec.Body.String())
	}
	if err := svc1.Close(); err != nil {
		t.Fatalf("close svc1: %v", err)
	}

	// 3. Reopen server on same workspace; re-entering via /check auto-upgrades to websocket.
	svc2, h2 := openAPI()
	checkRec2 := doReq(h2, http.MethodPost, "/api/sites/"+siteID+"/check", nil)
	if checkRec2.Code != http.StatusOK {
		t.Fatalf("reentry check status=%d body=%s", checkRec2.Code, checkRec2.Body.String())
	}
	if !strings.Contains(checkRec2.Body.String(), `"active_transport":"websocket"`) || !strings.Contains(checkRec2.Body.String(), `"preferred_stream_mode":"auto"`) {
		t.Fatalf("expected auto-upgraded websocket after restart, got %s", checkRec2.Body.String())
	}

	// 4. Downgrade clears preferred_stream_mode; next restart check stays unary_http.
	downRec := doReq(h2, http.MethodPost, "/api/sites/"+siteID+"/transport/downgrade", nil)
	if downRec.Code != http.StatusOK {
		t.Fatalf("downgrade status=%d body=%s", downRec.Code, downRec.Body.String())
	}
	if strings.Contains(downRec.Body.String(), `"preferred_stream_mode"`) {
		t.Fatalf("expected preferred_stream_mode to be cleared on downgrade, got %s", downRec.Body.String())
	}
	if err := svc2.Close(); err != nil {
		t.Fatalf("close svc2: %v", err)
	}

	svc3, h3 := openAPI()
	defer func() { _ = svc3.Close() }()
	checkRec3 := doReq(h3, http.MethodPost, "/api/sites/"+siteID+"/check", nil)
	if checkRec3.Code != http.StatusOK {
		t.Fatalf("post-downgrade check status=%d body=%s", checkRec3.Code, checkRec3.Body.String())
	}
	if !strings.Contains(checkRec3.Body.String(), `"active_transport":"unary_http"`) {
		t.Fatalf("expected unary_http after downgrade + restart, got %s", checkRec3.Body.String())
	}
}
