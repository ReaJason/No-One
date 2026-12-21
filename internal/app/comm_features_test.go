package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

func negotiateTestWSCodec(ctx context.Context, tr mux.FrameTransport, keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte) (*envelope.SessionCodec, error) {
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

type appTestWSFrameTransport struct {
	conn *websocket.Conn
}

func (t *appTestWSFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	msgType, data, err := t.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if msgType != websocket.MessageBinary {
		return nil, io.ErrUnexpectedEOF
	}
	return data, nil
}

func (t *appTestWSFrameTransport) WriteFrame(ctx context.Context, wire []byte) error {
	return t.conn.Write(ctx, websocket.MessageBinary, wire)
}

func (t *appTestWSFrameTransport) Close() error {
	return t.conn.Close(websocket.StatusNormalClosure, "closed")
}

type residentHTTPStreamTestEndpoint struct {
	server       *httptest.Server
	staged       atomic.Bool
	rejectStream atomic.Bool
	bootID       atomic.Pointer[string]
	stageCount   atomic.Int32
}

func (ep *residentHTTPStreamTestEndpoint) setBootID(id string) {
	ep.bootID.Store(&id)
}

func (ep *residentHTTPStreamTestEndpoint) currentBootID() string {
	if p := ep.bootID.Load(); p != nil {
		return *p
	}
	return ""
}

func startResidentHTTPStreamTestEndpoint(t *testing.T, psk []byte) *residentHTTPStreamTestEndpoint {
	t.Helper()
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9})

	ep := &residentHTTPStreamTestEndpoint{}
	ep.setBootID("boot-1")

	makeCaps := func() *handshake.EndpointCapabilities {
		return &handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: ep.currentBootID(),
			Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17.0.10", WorkerModel: "resident"},
			Capabilities: handshake.Capabilities{
				MemoryResident:   true,
				LocalCacheStore:  handshake.CacheCollectibleLoader,
				WebSocketUpgrade: true,
				StreamStaged:     ep.staged.Load(),
				HostTrack:        "java_jakarta_servlet",
			},
			BuiltinAPIs: []string{"sys.env_probe", "fs.stat_read", "log.tail"},
		}
	}

	ep.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			if r.Header.Get(carrier.UpgradeAuthHeader) == "" || !ep.staged.Load() || ep.rejectStream.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			wsTr := &appTestWSFrameTransport{conn: conn}
			codec, err := negotiateTestWSCodec(r.Context(), wsTr, keys, epID)
			if err != nil {
				return
			}
			srvMux, err := mux.NewSession(wsTr, mux.Config{
				Role:  mux.RoleServer,
				Codec: codec,
				UnaryHandler: func(ctx context.Context, reqMap map[string]any) (map[string]any, uint8, error) {
					return map[string]any{"status": "ok", "boot_instance_id": ep.currentBootID()}, 0, nil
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
				ep.staged.Store(true)
				ep.stageCount.Add(1)
				respPlain, err = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"stream_staged":    true,
					"boot_instance_id": ep.currentBootID(),
					"capabilities": map[string]any{
						"websocket_upgrade": true,
						"http2_trailers":    false,
						"chunked_streaming": false,
						"host_track":        "java_jakarta_servlet",
					},
				})
			case "transport_unstage":
				ep.staged.Store(false)
				respPlain, err = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"stream_staged":    false,
					"boot_instance_id": ep.currentBootID(),
				})
			default:
				respPlain, err = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": ep.currentBootID(),
				})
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
	t.Cleanup(ep.server.Close)
	return ep
}

func TestUpgradeStreamStatePersistsAndAutoUpgradesOnReentry(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	actor := AdminActor()

	openSvc := func() *Service {
		t.Helper()
		svc, err := Open(Options{
			WorkspaceDir: ws,
			SkipLock:     true,
			PingTimeout:  5 * time.Second,
		})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		return svc
	}

	svc := openSvc()
	psk, err := generatePSK()
	if err != nil {
		t.Fatal(err)
	}
	ep := startResidentHTTPStreamTestEndpoint(t, psk)

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "Remember Stream HTTP Site",
		Runtime:  "java",
		Endpoint: ep.server.URL + "/agent",
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. Default HTTP site stays on unary_http before any manual upgrade.
	if _, err := svc.CheckConnection(ctx, actor, site.ID); err != nil {
		t.Fatalf("initial CheckConnection: %v", err)
	}
	if got := svc.ActiveTransportForSite(site.ID); got != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("initial active transport = %q, want unary_http", got)
	}
	if st, err := svc.GetSite(ctx, site.ID); err != nil || st.PreferredStreamMode != "" {
		t.Fatalf("initial preferred_stream_mode = %q (err=%v), want empty", st.PreferredStreamMode, err)
	}

	// 2. Explicit upgrade persists preferred_stream_mode = "auto".
	upRes, err := svc.UpgradeSiteTransport(ctx, actor, site.ID, "")
	if err != nil {
		t.Fatalf("UpgradeSiteTransport: %v", err)
	}
	if upRes.ActiveTransport != string(handshake.TransportWebSocket) {
		t.Fatalf("upgraded active transport = %q, want websocket", upRes.ActiveTransport)
	}
	if upRes.Site.PreferredStreamMode != "auto" {
		t.Fatalf("persisted preferred_stream_mode = %q, want auto", upRes.Site.PreferredStreamMode)
	}

	// 3. Reopen service (simulating app restart / fresh session manager) and re-enter site.
	if err := svc.Close(); err != nil {
		t.Fatalf("Close svc 1: %v", err)
	}
	svc = openSvc()
	stageBefore := ep.stageCount.Load()
	if _, err := svc.CheckConnection(ctx, actor, site.ID); err != nil {
		t.Fatalf("reentry CheckConnection after restart: %v", err)
	}
	if got := svc.ActiveTransportForSite(site.ID); got != string(handshake.TransportWebSocket) {
		t.Fatalf("active transport after restart reentry = %q, want websocket", got)
	}
	if ep.stageCount.Load() != stageBefore {
		t.Fatalf("expected warm remote stream_staged to be reused without restaging: before=%d after=%d", stageBefore, ep.stageCount.Load())
	}

	// 4. Remote endpoint restart clears remote stream_staged; re-entering automatically restages and upgrades.
	ep.setBootID("boot-2")
	ep.staged.Store(false)
	if _, err := svc.CheckConnection(ctx, actor, site.ID); err != nil {
		t.Fatalf("CheckConnection after remote restart: %v", err)
	}
	if got := svc.ActiveTransportForSite(site.ID); got != string(handshake.TransportWebSocket) {
		t.Fatalf("active transport after remote restart = %q, want websocket", got)
	}
	if ep.stageCount.Load() != stageBefore+1 {
		t.Fatalf("expected restaging after remote restart: before=%d after=%d", stageBefore, ep.stageCount.Load())
	}

	// 5. If stream dial fails during reentry (e.g. proxy blocks upgrade), site still connects over unary_http
	// and keeps preferred_stream_mode persisted.
	if err := svc.Close(); err != nil {
		t.Fatalf("Close svc 2: %v", err)
	}
	ep.rejectStream.Store(true)
	svc = openSvc()
	if _, err := svc.CheckConnection(ctx, actor, site.ID); err != nil {
		t.Fatalf("CheckConnection when stream blocked should fall back to unary_http, got err=%v", err)
	}
	if got := svc.ActiveTransportForSite(site.ID); got != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("active transport when stream blocked = %q, want unary_http", got)
	}
	if st, err := svc.GetSite(ctx, site.ID); err != nil || st.PreferredStreamMode != "auto" {
		t.Fatalf("preferred_stream_mode after transient dial failure = %q (err=%v), want auto", st.PreferredStreamMode, err)
	}

	// Once stream is allowed again on a fresh session, ConnectSite automatically resumes stream.
	if err := svc.Close(); err != nil {
		t.Fatalf("Close svc 3: %v", err)
	}
	ep.rejectStream.Store(false)
	svc = openSvc()
	connRes, err := svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite after stream unblocked: %v", err)
	}
	if connRes.Site == nil || connRes.Site.PreferredStreamMode != "auto" {
		t.Fatalf("ConnectSite site preferred_stream_mode mismatch: %+v", connRes.Site)
	}
	if got := svc.ActiveTransportForSite(site.ID); got != string(handshake.TransportWebSocket) {
		t.Fatalf("active transport after ConnectSite = %q, want websocket", got)
	}

	// 6. Explicit downgrade clears remembered state; subsequent restart reentry stays on unary_http.
	downRes, err := svc.DowngradeSiteTransport(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("DowngradeSiteTransport: %v", err)
	}
	if downRes.ActiveTransport != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("downgraded active transport = %q, want unary_http", downRes.ActiveTransport)
	}
	if downRes.Site.PreferredStreamMode != "" {
		t.Fatalf("downgraded preferred_stream_mode = %q, want empty", downRes.Site.PreferredStreamMode)
	}

	if err := svc.Close(); err != nil {
		t.Fatalf("Close svc 4: %v", err)
	}
	svc = openSvc()
	defer func() { _ = svc.Close() }()
	if _, err := svc.CheckConnection(ctx, actor, site.ID); err != nil {
		t.Fatalf("CheckConnection after downgrade + restart: %v", err)
	}
	if got := svc.ActiveTransportForSite(site.ID); got != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("active transport after downgrade + restart = %q, want unary_http", got)
	}
}
