package integration_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/diag"
	"noone/internal/javagen"
)

type integrationWSFrameTransport struct {
	conn *websocket.Conn
}

func (t *integrationWSFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	msgType, data, err := t.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if msgType != websocket.MessageBinary {
		return nil, io.ErrUnexpectedEOF
	}
	return data, nil
}

func (t *integrationWSFrameTransport) WriteFrame(ctx context.Context, wire []byte) error {
	return t.conn.Write(ctx, websocket.MessageBinary, wire)
}

func (t *integrationWSFrameTransport) Close() error {
	return t.conn.Close(websocket.StatusNormalClosure, "closed")
}

func startRawWSIntegrationEndpoint(t *testing.T, pskHex, gateHeader, gateValue string, useTLS bool) (*httptest.Server, string, string) {
	t.Helper()
	pskRaw, err := hex.DecodeString(pskHex)
	if err != nil {
		t.Fatalf("decode psk: %v", err)
	}
	baseID, err := envelope.DefaultSiteBaseID(pskRaw)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(pskRaw, baseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 11})
	var staged atomic.Bool

	buildCapabilities := func() *handshake.EndpointCapabilities {
		return &handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: "integration-raw-ws",
			Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17.0.0", WorkerModel: "resident"},
			Capabilities: handshake.Capabilities{
				MemoryResident:   true,
				LocalCacheStore:  handshake.CacheCollectibleLoader,
				WebSocketUpgrade: true,
				StreamStaged:     staged.Load(),
				HostTrack:        "java_raw_ws",
			},
			BuiltinAPIs: []string{"sys.env_probe"},
		}
	}

	handleStatelessFrame := func(hdr envelope.Header, plain []byte) ([]byte, error) {
		var respPlain []byte
		var err error
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, err = handshake.EncodeResponse(buildCapabilities())
		} else {
			reqMap, decodeErr := ntlv.DecodeMap(plain)
			if decodeErr != nil {
				return nil, decodeErr
			}
			op, _ := ntlv.GetString(reqMap, "op")
			switch op {
			case "transport_stage":
				staged.Store(true)
				respPlain, err = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "integration-raw-ws",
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
				respPlain, err = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "integration-raw-ws",
					"stream_staged":    false,
				})
			default:
				respPlain, err = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "integration-raw-ws",
				})
			}
		}
		if err != nil {
			return nil, err
		}
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			return nil, err
		}
		return envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epID,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" || r.Header.Get(gateHeader) != gateValue {
			http.NotFound(w, r)
			return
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
			tr := &integrationWSFrameTransport{conn: conn}
			for {
				firstWire, err := tr.ReadFrame(r.Context())
				if err != nil {
					return
				}
				hdr, plain, err := envelope.UnpackFrame(keys, firstWire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
				if err != nil {
					return
				}
				if hdr.Mode == envelope.ModeHandshake {
					if hsReq, sErr := handshake.DecodeSessionOpenRequest(plain); sErr == nil {
						var serverSalt [envelope.SessionSaltSize]byte
						if _, err := rand.Read(serverSalt[:]); err != nil {
							return
						}
						suite := hdr.CipherSuite
						if !envelope.ValidCipherSuite(suite) {
							suite = envelope.DefaultCipherSuite
						}
						sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, suite, hsReq.ClientSalt, serverSalt)
						if err != nil {
							return
						}
						hsRespPlain, err := ntlv.EncodeMap(map[string]any{
							"status":      "ok",
							"suite":       int32(suite),
							"server_salt": serverSalt[:],
						})
						if err != nil {
							return
						}
						hsNonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
						if err != nil {
							return
						}
						hsRespWire, err := envelope.PackFrame(keys, envelope.Header{
							Mode:        envelope.ModeHandshake,
							Flags:       envelope.FlagResponse,
							CipherSuite: suite,
							EndpointID:  epID,
							Nonce:       hsNonce,
							TraceID:     hdr.TraceID,
						}, hsRespPlain)
						if err != nil || tr.WriteFrame(r.Context(), hsRespWire) != nil {
							return
						}
						sessCodec, err := envelope.NewSessionCodec(sessKeys, false)
						if err != nil {
							return
						}
						srvMux, err := mux.NewSession(tr, mux.Config{
							Role:  mux.RoleServer,
							Codec: sessCodec,
							UnaryHandler: func(ctx context.Context, reqMap map[string]any) (map[string]any, uint8, error) {
								return map[string]any{
									"status":           "ok",
									"boot_instance_id": "integration-raw-ws",
								}, 0, nil
							},
						})
						if err != nil {
							return
						}
						srvMux.Wait()
						srvMux.Close()
						return
					}
				}
				respWire, err := handleStatelessFrame(hdr, plain)
				if err != nil || tr.WriteFrame(r.Context(), respWire) != nil {
					return
				}
			}
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read error", http.StatusBadRequest)
			return
		}
		hdr, plain, err := envelope.UnpackFrame(keys, body, envelope.UnpackOptions{
			NowUnix: uint32(time.Now().Unix()),
		})
		if err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		respWire, err := handleStatelessFrame(hdr, plain)
		if err != nil {
			http.Error(w, "response error", http.StatusInternalServerError)
			return
		}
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

func TestJavaGenRawWebSocketMCPAndWebAPIWithWSAndWSSEndpoints(t *testing.T) {
	requireRealJavaGenDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	env := newTestEnv(t)
	issued, err := env.svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	st, err := env.mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcpSrv.Start: %v", err)
	}
	t.Cleanup(func() { _ = env.mcpSrv.Stop(context.Background()) })

	client := mcp.NewClient(&mcp.Implementation{Name: "ws-integration-client", Version: "1.0.0"}, nil)
	httpClient := &http.Client{Transport: authRoundTripper{token: issued.Token, base: http.DefaultTransport}}
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   st.URL,
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("MCP connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	callToolJSON := func(t *testing.T, name string, args map[string]any) (map[string]any, bool, string) {
		t.Helper()
		res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("CallTool(%s): %v", name, err)
		}
		tc, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("CallTool(%s) unexpected content type %T", name, res.Content[0])
		}
		raw := tc.Text
		var parsed map[string]any
		_ = json.Unmarshal([]byte(raw), &parsed)
		return parsed, res.IsError, raw
	}

	cases := []struct {
		name         string
		component    string
		targetJDK    int
		useTLS       bool
		wantProtocol string
		wantTLSMode  string
	}{
		{
			name:         "raw_websocket_ws",
			component:    "raw_websocket",
			targetJDK:    8,
			useTLS:       false,
			wantProtocol: "ws",
			wantTLSMode:  "ws",
		},
		{
			name:         "jakarta_raw_websocket_wss",
			component:    "jakarta_raw_websocket",
			targetJDK:    17,
			useTLS:       true,
			wantProtocol: "wss",
			wantTLSMode:  "wss_custom_ca",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const gateHeader = "X-NoOne-Gate"
			gateValue := "gate-" + tc.name

			createOut, isErr, raw := callToolJSON(t, "create_site", map[string]any{
				"name":    "MCP " + tc.name,
				"runtime": "java",
			})
			if isErr {
				t.Fatalf("create_site failed: %s", raw)
			}
			siteObj, ok := createOut["site"].(map[string]any)
			if !ok {
				t.Fatalf("create_site missing site object: %s", raw)
			}
			siteID, ok := siteObj["id"].(string)
			if !ok {
				t.Fatalf("create_site missing site id: %s", raw)
			}

			storedSite, err := env.svc.GetSite(ctx, siteID)
			if err != nil {
				t.Fatalf("GetSite: %v", err)
			}
			_, endpointURL, caPEM := startRawWSIntegrationEndpoint(t, storedSite.PSKHex, gateHeader, gateValue, tc.useTLS)

			dlOut, isErr, raw := callToolJSON(t, "download_script", map[string]any{
				"site_id": siteID,
				"java_options": map[string]any{
					"container":   "tomcat",
					"component":   tc.component,
					"target_jdk":  tc.targetJDK,
					"packer":      "jsp",
					"url_pattern": "/ws",
					"traffic_match": map[string]any{
						"mode":  "header",
						"name":  gateHeader,
						"value": gateValue,
					},
				},
			})
			if isErr {
				t.Fatalf("download_script(%s) failed: %s", tc.component, raw)
			}
			patchObj, ok := dlOut["connection_patch"].(map[string]any)
			if !ok {
				t.Fatalf("download_script(%s) missing connection_patch: %s", tc.component, raw)
			}
			suggestedHeadersRaw, ok := patchObj["suggested_headers"].(map[string]any)
			if !ok {
				t.Fatalf("download_script(%s) missing suggested_headers: %s", tc.component, raw)
			}
			suggestedHeaders := make(map[string]string, len(suggestedHeadersRaw))
			for k, v := range suggestedHeadersRaw {
				suggestedHeaders[k], _ = v.(string)
			}

			updateArgs := map[string]any{
				"site_id":        siteID,
				"endpoint":       endpointURL,
				"custom_headers": suggestedHeaders,
			}
			if tc.useTLS {
				updateArgs["tls_verify"] = true
				updateArgs["ca_cert_pem"] = caPEM
			}
			if _, isErr, raw = callToolJSON(t, "update_site", updateArgs); isErr {
				t.Fatalf("update_site failed: %s", raw)
			}

			// Verify WebAPI site view exposes ws/wss protocol and tls_mode accurately.
			resp := doJSONReq(t, env.ts, env.token, http.MethodGet, "/api/sites/"+siteID, nil)
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/sites/%s status=%d", siteID, resp.StatusCode)
			}
			var view struct {
				Site struct {
					Endpoint string `json:"endpoint"`
					Protocol string `json:"protocol"`
					TLSMode  string `json:"tls_mode"`
				} `json:"site"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&view); err != nil {
				t.Fatalf("decode site view: %v", err)
			}
			if view.Site.Endpoint != endpointURL || view.Site.Protocol != tc.wantProtocol || view.Site.TLSMode != tc.wantTLSMode {
				t.Fatalf("site view mismatch: got endpoint=%q protocol=%q tls_mode=%q, want %q %q %q",
					view.Site.Endpoint, view.Site.Protocol, view.Site.TLSMode, endpointURL, tc.wantProtocol, tc.wantTLSMode)
			}

			// Connect via MCP over ws:// or wss://: auto-establishes persistent WebSocket transport.
			connOut, isErr, raw := callToolJSON(t, "connect_site", map[string]any{"site_id": siteID})
			if isErr {
				t.Fatalf("connect_site(%s) failed: %s", endpointURL, raw)
			}
			if connOut["ok"] != true {
				t.Fatalf("connect_site ok != true: %s", raw)
			}
			if got := env.svc.ActiveTransportForSite(siteID); got != "websocket" {
				t.Fatalf("active transport right after connect_site(%s) = %q, want websocket", endpointURL, got)
			}

			// Explicit upgrade remains idempotent on an active WebSocket stream.
			upOut, isErr, raw := callToolJSON(t, "upgrade_site_transport", map[string]any{
				"site_id":   siteID,
				"preferred": "websocket",
			})
			if isErr {
				t.Fatalf("upgrade_site_transport(%s) failed: %s", endpointURL, raw)
			}
			if upOut["active_transport"] != "websocket" {
				t.Fatalf("expected active_transport=websocket, got: %s", raw)
			}

			// Check connection while upgraded to WebSocket
			chkOut, isErr, raw := callToolJSON(t, "check_connection", map[string]any{"site_id": siteID})
			if isErr || chkOut["ok"] != true {
				t.Fatalf("check_connection over active websocket failed: isErr=%v raw=%s", isErr, raw)
			}

			// Downgrade transport back to unary_http
			downOut, isErr, raw := callToolJSON(t, "downgrade_site_transport", map[string]any{"site_id": siteID})
			if isErr || downOut["active_transport"] != "unary_http" {
				t.Fatalf("downgrade_site_transport failed: isErr=%v raw=%s", isErr, raw)
			}
		})
	}
}

func TestTomcatRawWebSocketRealContainerWSAndWSS(t *testing.T) {
	javaMatrixRequireDocker(t)
	javaMatrixRequireJavaGen(t)
	requireContainerMatrixTimeoutBudget(t, 6*time.Minute)

	cases := []struct {
		name      string
		target    javaMatrixTarget
		component string
		useWSS    bool
	}{
		{
			name:      "tomcat9_raw_websocket_ws",
			target:    javaMatrixTarget{version: "9", image: "tomcat:9-jre9", framework: "servlet", targetJDK: 8, javaPrefix: "9.", classMajor: 53, servletAPI: "javax.servlet"},
			component: "raw_websocket",
			useWSS:    false,
		},
		{
			name:      "tomcat10_jakarta_raw_websocket_wss",
			target:    javaMatrixTarget{version: "10.1", image: "tomcat:10.1-jre11", framework: "servlet", targetJDK: 11, jakarta: true, javaPrefix: "11.", classMajor: 55, servletAPI: "jakarta.servlet"},
			component: "jakarta_raw_websocket",
			useWSS:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
			defer cancel()

			env := newTestEnv(t)
			ctr := startTomcatMatrixContainer(t, ctx, tc.target)

			const gateHeader = javaMatrixGateHeader
			gateValue := "rawws-real-" + tc.name

			wsProfile, err := env.svc.GetTrafficProfile(ctx, "nnep-ws-channel-v1")
			if err != nil {
				t.Fatalf("GetTrafficProfile(nnep-ws-channel-v1): %v", err)
			}
			if wsProfile.EffectiveProtocol() != "ws" {
				t.Fatalf("builtin ws profile protocol = %q, want ws", wsProfile.Protocol)
			}

			site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
				Name:             "Real RawWS " + tc.name,
				Runtime:          "java",
				TrafficProfileID: wsProfile.ID,
				CustomHeaders:    map[string]string{gateHeader: gateValue},
			})
			if err != nil {
				t.Fatalf("CreateSite: %v", err)
			}

			opts := javagen.JavaOptions{
				Container:  "tomcat",
				Component:  tc.component,
				TargetJDK:  tc.target.targetJDK,
				Packer:     "jsp",
				URLPattern: "/ws",
			}
			gen, err := env.svc.GenerateScriptWithRequest(ctx, app.AdminActor(), site.ID, app.GenerateScriptRequest{
				JavaOptions:    &opts,
				TrafficProfile: wsProfile,
			})
			if err != nil {
				t.Fatalf("GenerateScriptWithRequest(%s): %v", tc.component, err)
			}
			if gen.ConnectionPatch == nil || gen.ConnectionPatch.SuggestedHeaders["X-WS-Channel"] != "live" {
				t.Fatalf("expected X-WS-Channel=live in connection_patch, got %+v", gen.ConnectionPatch)
			}
			ctr.triggerInjector(t, ctx, gen.Content)
			assertBusinessOK(t, ctr.baseURL+ctr.contextPath+"/"+javaMatrixBusinessName)

			pskHex := site.PSKHex

			// Verify pure-WebSocket RawWebSocket rejects non-WebSocket HTTP POST before bootstrap (passes through to Tomcat 404).
			httpEndpoint := ctr.baseURL + ctr.contextPath + "/ws"
			if _, httpErr := env.svc.TestDraftConnection(ctx, app.DraftConnectionInput{
				Runtime:          "java",
				Endpoint:         httpEndpoint,
				PSKHex:           pskHex,
				TrafficProfileID: wsProfile.ID,
				CustomHeaders:    map[string]string{gateHeader: gateValue},
			}); httpErr == nil {
				t.Fatalf("expected cold-start HTTP endpoint %s to be rejected by pure-WebSocket %s", httpEndpoint, tc.component)
			}

			endpoint := "ws://" + strings.TrimPrefix(ctr.baseURL, "http://") + ctr.contextPath + "/ws"
			var tlsVerify bool
			var caPEM string
			if tc.useWSS {
				targetURL, parseErr := url.Parse(ctr.baseURL)
				if parseErr != nil {
					t.Fatalf("parse container baseURL: %v", parseErr)
				}
				proxy := httputil.NewSingleHostReverseProxy(targetURL)
				tlsProxy := httptest.NewTLSServer(proxy)
				t.Cleanup(tlsProxy.Close)
				endpoint = "wss://" + strings.TrimPrefix(tlsProxy.URL, "https://") + ctr.contextPath + "/ws"
				tlsVerify = true
				caPEM = string(pem.EncodeToMemory(&pem.Block{
					Type:  "CERTIFICATE",
					Bytes: tlsProxy.Certificate().Raw,
				}))
			}

			upd := app.UpdateSiteInput{Endpoint: &endpoint}
			if tc.useWSS {
				upd.TLSVerify = &tlsVerify
				upd.CACertPEM = &caPEM
			}
			if _, err := env.svc.UpdateSite(ctx, site.ID, upd); err != nil {
				t.Fatalf("UpdateSite(%s): %v", endpoint, err)
			}

			result, err := env.svc.ConnectSite(ctx, app.AdminActor(), site.ID)
			if err != nil {
				t.Fatalf("ConnectSite %s: %v\n%s", endpoint, err, ctr.diagnostics())
			}
			wantPrefix := "java " + tc.target.javaPrefix
			if !strings.HasPrefix(result.RuntimeReported, wantPrefix) {
				t.Fatalf("runtime = %q, want prefix %q", result.RuntimeReported, wantPrefix)
			}
			if !result.AutoCollected || result.InitialSnapshot == nil {
				t.Fatalf("expected auto-collected diagnostics on first connect, auto_collected=%v err=%q\n%s",
					result.AutoCollected, result.AutoCollectErr, ctr.diagnostics())
			}
			var snapshot diag.SysInfoSnapshot
			if err := json.Unmarshal([]byte(result.InitialSnapshot.BodyJSON), &snapshot); err != nil {
				t.Fatalf("decode snapshot: %v", err)
			}
			assertJavaMatrixDiagnostics(t, &snapshot, "Apache Tomcat", javaMatrixCase{target: tc.target})

			stored, err := env.svc.GetSite(ctx, site.ID)
			if err != nil {
				t.Fatalf("GetSite: %v", err)
			}
			if stored.Capabilities == nil || !stored.Capabilities.Capabilities.WebSocketUpgrade || stored.Capabilities.Capabilities.HostTrack != "java_raw_ws" {
				t.Fatalf("unexpected raw_websocket capabilities: %+v", stored.Capabilities)
			}
			if active := env.svc.ActiveTransportForSite(site.ID); active != string(handshake.TransportWebSocket) {
				t.Fatalf("active transport immediately after ConnectSite(%s) = %q, want websocket", endpoint, active)
			}

			// Verify live operations work directly over the auto-established WebSocket transport.
			rtLabel, err := env.svc.CheckConnection(ctx, app.AdminActor(), site.ID)
			if err != nil || !strings.HasPrefix(rtLabel, wantPrefix) {
				t.Fatalf("CheckConnection over active raw_websocket failed: runtime=%q err=%v", rtLabel, err)
			}

			// Verify diagnostics collection over the auto-established WebSocket transport.
			snap, _, err := env.svc.CollectSnapshot(ctx, app.AdminActor(), site.ID, "rawws-snap-"+tc.name)
			if err != nil || snap == nil || snap.SummaryText == "" {
				t.Fatalf("CollectSnapshot over active raw_websocket failed: snap=%+v err=%v", snap, err)
			}

			// Verify pure-WebSocket RawWebSocket still rejects non-WebSocket HTTP POST even after warm bootstrap + mux stage.
			if _, httpErr := env.svc.TestDraftConnection(ctx, app.DraftConnectionInput{
				Runtime:          "java",
				Endpoint:         httpEndpoint,
				PSKHex:           pskHex,
				TrafficProfileID: wsProfile.ID,
				CustomHeaders:    map[string]string{gateHeader: gateValue},
			}); httpErr == nil {
				t.Fatalf("expected warm-start HTTP endpoint %s to be rejected by pure-WebSocket %s", httpEndpoint, tc.component)
			}

			// Downgrade back to unary_http cleanly.
			downRes, err := env.svc.DowngradeSiteTransport(ctx, app.AdminActor(), site.ID)
			if err != nil {
				t.Fatalf("DowngradeSiteTransport(%s): %v", endpoint, err)
			}
			if downRes.ActiveTransport != string(handshake.TransportUnaryHTTP) {
				t.Fatalf("active transport after downgrade = %q, want unary_http", downRes.ActiveTransport)
			}
		})
	}
}
