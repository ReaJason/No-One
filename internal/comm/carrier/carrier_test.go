package carrier

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/bootstrap"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/traffic"
)

func builtinTrafficProfileForTest(t *testing.T, id string) traffic.TrafficProfile {
	t.Helper()
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		if profile.ID == id {
			return profile
		}
	}
	t.Fatalf("builtin traffic profile %q not found", id)
	return traffic.TrafficProfile{}
}

func testCarrierKeys(t *testing.T) (envelope.DerivedKeys, [envelope.EndpointIDSize]byte) {
	t.Helper()
	psk := make([]byte, envelope.KeySize)
	for i := range psk {
		psk[i] = byte(0x30 + i)
	}
	var base [envelope.SiteBaseIDSize]byte
	for i := range base {
		base[i] = byte(0x90 + i)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	return keys, envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})
}

func serverAcceptSessionOpen(keys envelope.DerivedKeys, ep [envelope.EndpointIDSize]byte, openWire []byte) (respWire []byte, codec *envelope.SessionCodec, err error) {
	hdr, plain, err := envelope.UnpackFrame(keys, openWire, envelope.UnpackOptions{
		ExpectResponse:     false,
		NowUnix:            uint32(time.Now().Unix()),
		SkipTimestampCheck: true,
	})
	if err != nil {
		return nil, nil, err
	}
	req, err := handshake.DecodeSessionOpenRequest(plain)
	if err != nil {
		return nil, nil, err
	}
	suite := req.Suites[0]
	var sSalt [envelope.SessionSaltSize]byte
	_, _ = rand.Read(sSalt[:])
	sk, err := envelope.DeriveSessionKeys(keys.PRK, suite, req.ClientSalt, sSalt)
	if err != nil {
		return nil, nil, err
	}
	codec, err = envelope.NewSessionCodec(sk, false)
	if err != nil {
		return nil, nil, err
	}
	respPlain, err := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{Suite: suite, ServerSalt: sSalt})
	if err != nil {
		return nil, nil, err
	}
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	respWire, err = envelope.PackFrame(keys, envelope.Header{
		Mode: envelope.ModeHandshake, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite,
		EndpointID: ep, Nonce: nonce, TraceID: hdr.TraceID,
	}, respPlain)
	return respWire, codec, err
}

func TestUnaryHTTPCarrierWithProfileAndNonBodyLimit(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Site-Extra") != "ok" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Query().Get("env") != "lab" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		hdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hdr.Flags |= envelope.FlagResponse
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		hdr.Nonce = nonce
		response, err := envelope.PackFrame(keys, hdr, plain)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(response)
	}))
	defer srv.Close()

	c, err := NewUnaryHTTPCarrier(EndpointConfig{
		Endpoint:          srv.URL,
		CustomHeaders:     map[string]string{"X-Site-Extra": "ok"},
		CustomQueryParams: map[string]string{"env": "lab"},
		Keys:              keys,
		EndpointID:        ep,
	})
	if err != nil {
		t.Fatalf("NewUnaryHTTPCarrier: %v", err)
	}
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	traceID, _ := envelope.NewTraceID()
	reqWire, err := envelope.PackFrame(keys, envelope.Header{
		Mode: envelope.ModeUnaryRPC, EndpointID: ep, Nonce: nonce, TraceID: traceID,
	}, bytes.Repeat([]byte{0xab}, 56))
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Exchange(context.Background(), reqWire)
	if err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	_, plain, err := envelope.UnpackFrame(keys, got, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil || !bytes.Equal(plain, bytes.Repeat([]byte{0xab}, 56)) {
		t.Fatalf("Exchange response mismatch: err=%v len=%d", err, len(plain))
	}

	getProfile := builtinTrafficProfileForTest(t, "nnep-get-header-v1")
	cGet, err := NewUnaryHTTPCarrier(EndpointConfig{
		Endpoint:       srv.URL,
		TrafficProfile: &getProfile,
		Keys:           keys,
		EndpointID:     ep,
	})
	if err != nil {
		t.Fatalf("NewUnaryHTTPCarrier GET: %v", err)
	}
	_, err = cGet.Exchange(context.Background(), make([]byte, 4096))
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodePayloadTooLarge {
		t.Fatalf("expected payload_exceeds_carrier_limit, got %v", err)
	}
}

func TestUnaryHTTPCarrierRejectsFallbackAndClassifiesRedirect(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer fallback.Close()
	c, err := NewUnaryHTTPCarrier(EndpointConfig{Endpoint: fallback.URL, Keys: keys, EndpointID: ep})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Exchange(context.Background(), []byte("request"))
	if transport, ok := errors.AsType[*TransportError](err); !ok || transport.Code != ErrCodeProtocolError || transport.HTTPStatus != http.StatusOK {
		t.Fatalf("expected protocol_error for HTTP 200 fallback, got %v", err)
	}

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/business")
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()
	c, err = NewUnaryHTTPCarrier(EndpointConfig{Endpoint: redirect.URL, Keys: keys, EndpointID: ep})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Exchange(context.Background(), []byte("request"))
	if transport, ok := errors.AsType[*TransportError](err); !ok || transport.Code != ErrCodeRedirectBlocked || transport.HTTPStatus != http.StatusFound {
		t.Fatalf("expected redirect_blocked, got %v", err)
	}
}

func TestUnaryHTTPCarrierLoadBalancerRetryAndBoundaries(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	traceID, _ := envelope.NewTraceID()
	requestWire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		EndpointID:  ep,
		Nonce:       nonce,
		TraceID:     traceID,
		CipherSuite: envelope.SuiteAES128GCM,
	}, []byte("lb-unary-request"))
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name           string
		responses      []string
		wantAttempts   int32
		wantPlain      string
		wantErrCode    string
		wantHTTPStatus int
	}{
		{
			name:         "retry_404_405_fallback_then_success",
			responses:    []string{"404", "405", "fallback", "valid"},
			wantAttempts: 4,
			wantPlain:    "unary-ok",
		},
		{
			name:           "stop_after_max_lb_attempts",
			responses:      []string{"404", "404", "404", "404", "404", "404", "404", "valid"},
			wantAttempts:   maxLBUnaryAttempts,
			wantErrCode:    ErrCodeHTTPStatus,
			wantHTTPStatus: http.StatusNotFound,
		},
		{
			name:           "do_not_retry_401",
			responses:      []string{"401", "valid"},
			wantAttempts:   1,
			wantErrCode:    ErrCodeProtocolError,
			wantHTTPStatus: http.StatusUnauthorized,
		},
		{
			name:           "do_not_retry_403",
			responses:      []string{"403", "valid"},
			wantAttempts:   1,
			wantErrCode:    ErrCodeProtocolError,
			wantHTTPStatus: http.StatusForbidden,
		},
		{
			name:           "do_not_retry_500",
			responses:      []string{"500", "valid"},
			wantAttempts:   1,
			wantErrCode:    ErrCodeHTTPStatus,
			wantHTTPStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, readErr := io.ReadAll(r.Body)
				if readErr != nil || !bytes.Equal(raw, requestWire) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				index := int(attempts.Add(1)) - 1
				mode := "valid"
				if index < len(tc.responses) {
					mode = tc.responses[index]
				}
				switch mode {
				case "404":
					w.WriteHeader(http.StatusNotFound)
				case "405":
					w.WriteHeader(http.StatusMethodNotAllowed)
				case "401":
					w.WriteHeader(http.StatusUnauthorized)
				case "403":
					w.WriteHeader(http.StatusForbidden)
				case "500":
					w.WriteHeader(http.StatusInternalServerError)
				case "fallback":
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"status":"ok","fallback":true}`))
				case "valid":
					reqHdr, _, unpackErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
						ExpectResponse: false,
						NowUnix:        uint32(time.Now().Unix()),
					})
					if unpackErr != nil {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
					responseWire, packErr := envelope.PackFrame(keys, envelope.Header{
						Mode:        reqHdr.Mode,
						Flags:       envelope.FlagResponse,
						CipherSuite: reqHdr.CipherSuite,
						EndpointID:  ep,
						Nonce:       nonce,
						TraceID:     reqHdr.TraceID,
					}, []byte("unary-ok"))
					if packErr != nil {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					w.Header().Set("Content-Type", "application/octet-stream")
					_, _ = w.Write(responseWire)
				}
			}))
			defer srv.Close()

			carrier, err := NewUnaryHTTPCarrier(EndpointConfig{
				Endpoint:   srv.URL,
				Keys:       keys,
				EndpointID: ep,
			})
			if err != nil {
				t.Fatal(err)
			}
			responseWire, attemptErr := carrier.Exchange(context.Background(), requestWire)
			if attempts.Load() != tc.wantAttempts {
				t.Fatalf("attempts = %d, want %d", attempts.Load(), tc.wantAttempts)
			}
			if tc.wantErrCode != "" {
				if transportErr, ok := errors.AsType[*TransportError](attemptErr); !ok || transportErr.Code != tc.wantErrCode || transportErr.HTTPStatus != tc.wantHTTPStatus {
					t.Fatalf("error = %v, want code=%s status=%d", attemptErr, tc.wantErrCode, tc.wantHTTPStatus)
				}
				return
			}
			if attemptErr != nil {
				t.Fatalf("Exchange: %v", attemptErr)
			}
			_, plain, unpackErr := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{
				ExpectResponse: true,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if unpackErr != nil || string(plain) != tc.wantPlain {
				t.Fatalf("response = %q err=%v", plain, unpackErr)
			}
		})
	}
}

func TestHTTPDuplexUplinkRetriesNonEmptyFallbackAcrossLoadBalancer(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	var fallbackUplinks atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if _, _, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, body); upErr == nil {
			fallbackUplinks.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok","fallback":true}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer fallback.Close()

	var deployedUplinks atomic.Int32
	deployed := newProfileDuplexTestBackend(t, keys, ep, traffic.DefaultTrafficProfile(), func(backend *profileDuplexTestBackend) {
		backend.onBinaryUplink = func() {
			deployedUplinks.Add(1)
		}
	})
	defer deployed.Close()

	carrier, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:      fallback.URL,
		OperationURLs: []string{fallback.URL, deployed.URL},
		RouteStrategy: RouteStrategyRoundRobin,
		Keys:          keys,
		EndpointID:    ep,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dialed, err := carrier.Dial(ctx)
	if err != nil {
		t.Fatalf("Dial through load balancer: %v", err)
	}
	clientSess, err := mux.NewSession(dialed.Transport, mux.Config{
		Role:  mux.RoleClient,
		Codec: dialed.Codec,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer clientSess.Close()

	stream, err := clientSess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	_, _ = stream.Write([]byte("lb-duplex-uplink"))
	_ = stream.CloseWrite()
	echo, err := io.ReadAll(stream)
	if err != nil || string(echo) != "duplex-echo:lb-duplex-uplink" {
		t.Fatalf("echo = %q err=%v", echo, err)
	}
	if fallbackUplinks.Load() == 0 || deployedUplinks.Load() == 0 {
		t.Fatalf("uplink routing fallback=%d deployed=%d, want both handled", fallbackUplinks.Load(), deployedUplinks.Load())
	}
}

func TestHTTPDuplexUplinkLeastConnFindsDeployedPeer(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	var fallbackUplinks atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if _, _, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, body); upErr == nil {
			fallbackUplinks.Add(1)
		}
		time.Sleep(5 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok","fallback":true}`))
	}))
	defer fallback.Close()

	var deployedUplinks atomic.Int32
	deployed := newProfileDuplexTestBackend(t, keys, ep, traffic.DefaultTrafficProfile(), func(backend *profileDuplexTestBackend) {
		backend.onBinaryUplink = func() {
			deployedUplinks.Add(1)
		}
	})
	defer deployed.Close()

	targets := []*url.URL{mustParseCarrierURL(t, fallback.URL), mustParseCarrierURL(t, deployed.URL)}
	proxies := make([]*httputil.ReverseProxy, len(targets))
	for index, target := range targets {
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.FlushInterval = -1
		proxies[index] = proxy
	}
	var (
		active   [2]atomic.Int64
		selectMu sync.Mutex
		nextPeer int
	)
	leastConn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		selectMu.Lock()
		index := 0
		firstActive := active[0].Load()
		secondActive := active[1].Load()
		switch {
		case secondActive < firstActive:
			index = 1
		case secondActive == firstActive:
			index = nextPeer
			nextPeer = 1 - nextPeer
		}
		active[index].Add(1)
		selectMu.Unlock()
		defer active[index].Add(-1)
		proxies[index].ServeHTTP(w, r)
	}))
	defer leastConn.Close()

	carrier, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:   leastConn.URL,
		Keys:       keys,
		EndpointID: ep,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dialed, err := carrier.Dial(ctx)
	if err != nil {
		t.Fatalf("Dial through least_conn load balancer: %v", err)
	}
	clientSess, err := mux.NewSession(dialed.Transport, mux.Config{
		Role:  mux.RoleClient,
		Codec: dialed.Codec,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer clientSess.Close()

	stream, err := clientSess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	payload := bytes.Repeat([]byte("least-conn-"), 4096)
	if _, err := stream.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	echo, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	want := append([]byte("duplex-echo:"), payload...)
	if !bytes.Equal(echo, want) {
		t.Fatalf("echo mismatch: got %d bytes, want %d", len(echo), len(want))
	}
	if fallbackUplinks.Load() == 0 || deployedUplinks.Load() == 0 {
		t.Fatalf("least_conn uplink routing fallback=%d deployed=%d, want both handled", fallbackUplinks.Load(), deployedUplinks.Load())
	}
}

func mustParseCarrierURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestWebSocketCarrierFullDuplexMux(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(UpgradeAuthHeader) == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		wsTr := NewWebSocketFrameTransport(conn, "done")
		openWire, err := wsTr.ReadFrame(r.Context())
		if err != nil {
			return
		}
		respWire, codec, err := serverAcceptSessionOpen(keys, ep, openWire)
		if err != nil {
			return
		}
		if err := wsTr.WriteFrame(r.Context(), respWire); err != nil {
			return
		}
		serverSess, err := mux.NewSession(wsTr, mux.Config{
			Role:  mux.RoleServer,
			Codec: codec,
		})
		if err != nil {
			return
		}
		defer serverSess.Close()
		st, err := serverSess.AcceptStream(r.Context())
		if err != nil {
			return
		}
		data, _ := io.ReadAll(st)
		_, _ = st.Write(append([]byte("ws-echo:"), data...))
		_ = st.CloseWrite()
		<-r.Context().Done()
		serverSess.Wait()
	}))
	defer srv.Close()

	wsCarrier, err := NewWebSocketCarrier(EndpointConfig{
		Endpoint:   srv.URL,
		Keys:       keys,
		EndpointID: ep,
	})
	if err != nil {
		t.Fatalf("NewWebSocketCarrier: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dialed, err := wsCarrier.Dial(ctx)
	if err != nil {
		t.Fatalf("Dial WS: %v", err)
	}
	clientSess, err := mux.NewSession(dialed.Transport, mux.Config{
		Role:  mux.RoleClient,
		Codec: dialed.Codec,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer clientSess.Close()

	st, err := clientSess.OpenStream(ctx, "log.tail", map[string]any{"file": "/var/log/app.log"})
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	_, _ = st.Write([]byte("hello-ws"))
	_ = st.CloseWrite()

	got, err := io.ReadAll(st)
	if err != nil || string(got) != "ws-echo:hello-ws" {
		t.Fatalf("ws stream echo mismatch: got=%q err=%v", got, err)
	}
}

func TestGRPCStreamCarrierNativeH2FullDuplex(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.Header.Get("Content-Type") != ContentTypeGRPC {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		w.Header().Set("Content-Type", ContentTypeGRPC)
		w.Header().Set("Trailer", "grpc-status")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}

		srvTransport := &serverLPMTransport{r: r.Body, w: w, flusher: flusher}
		openWire, err := srvTransport.ReadFrame(r.Context())
		if err != nil {
			return
		}
		respWire, codec, err := serverAcceptSessionOpen(keys, ep, openWire)
		if err != nil {
			return
		}
		if err := srvTransport.WriteFrame(r.Context(), respWire); err != nil {
			return
		}

		serverSess, err := mux.NewSession(srvTransport, mux.Config{
			Role:  mux.RoleServer,
			Codec: codec,
		})
		if err != nil {
			return
		}
		st, err := serverSess.AcceptStream(r.Context())
		if err == nil {
			data, _ := io.ReadAll(st)
			_, _ = st.Write(append([]byte("h2-echo:"), data...))
			_ = st.CloseWrite()
			time.Sleep(50 * time.Millisecond)
		}
		_ = srvTransport.Close()
		_ = serverSess.Close()
		serverSess.Wait()
		w.Header().Set("grpc-status", "0")
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	_ = x509.Certificate{}

	grpcCarrier, err := NewGRPCStreamCarrier(EndpointConfig{
		Endpoint:   srv.URL,
		TLSVerify:  true,
		CACertPEM:  string(caPEM),
		Keys:       keys,
		EndpointID: ep,
	}, false)
	if err != nil {
		t.Fatalf("NewGRPCStreamCarrier: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dialed, err := grpcCarrier.Dial(ctx)
	if err != nil {
		t.Fatalf("Dial gRPC H2: %v", err)
	}
	clientSess, err := mux.NewSession(dialed.Transport, mux.Config{
		Role:  mux.RoleClient,
		Codec: dialed.Codec,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer clientSess.Close()

	st, err := clientSess.OpenStream(ctx, "proxy.tcp", map[string]any{"addr": "127.0.0.1:8080"})
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	_, _ = st.Write([]byte("hello-h2"))
	_ = st.CloseWrite()

	got, err := io.ReadAll(st)
	if err != nil || string(got) != "h2-echo:hello-h2" {
		t.Fatalf("grpc h2 echo mismatch: got=%q err=%v", got, err)
	}
}

type serverLPMTransport struct {
	r       io.ReadCloser
	w       io.Writer
	flusher http.Flusher
	mu      sync.Mutex
	closed  bool
}

func (s *serverLPMTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	_, payload, err := ReadLPMFrame(s.r, envelope.MinFrameSize+envelope.MaxFramePayloadBytes)
	return payload, err
}

func (s *serverLPMTransport) WriteFrame(ctx context.Context, wire []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	if err := WriteLPMFrame(s.w, LPMFlagData, wire); err != nil {
		return err
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return nil
}

func (s *serverLPMTransport) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	if s.r != nil {
		_ = s.r.Close()
	}
	return nil
}

func TestHTTPDuplexTransportClosesAfterUplinkFailure(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	upRequests := make(chan struct{}, 1)
	srv := newProfileDuplexTestBackend(t, keys, ep, traffic.DefaultTrafficProfile(), func(backend *profileDuplexTestBackend) {
		backend.upStatus = http.StatusServiceUnavailable
		backend.onBinaryUplink = func() {
			select {
			case upRequests <- struct{}{}:
			default:
			}
		}
	})
	defer srv.Close()
	c, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: srv.URL, Keys: keys, EndpointID: ep})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Transport.Close()

	frame, _ := dialed.Codec.SealFrame(envelope.ModeKeepalive, 0, 0, nil)
	writeDone := make(chan error, 1)
	go func() { writeDone <- dialed.Transport.WriteFrame(context.Background(), frame) }()
	select {
	case <-upRequests:
	case <-time.After(3 * time.Second):
		t.Fatal("uplink request was not sent")
	}
	select {
	case err := <-writeDone:
		if transportErr, ok := errors.AsType[*TransportError](err); !ok || transportErr.Code != ErrCodeHTTPStatus || transportErr.HTTPStatus != http.StatusServiceUnavailable {
			t.Fatalf("uplink failure = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("uplink write did not return")
	}
	closeDone := make(chan struct{})
	go func() {
		_ = dialed.Transport.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("uplink loop deadlocked while closing itself")
	}
}

func TestHTTPDuplexCarrierThroughRequestBufferingProxy(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	backend := newProfileDuplexTestBackend(t, keys, ep, traffic.DefaultTrafficProfile(), nil)
	defer backend.Close()

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		bufferedBody, _ := io.ReadAll(r.Body)
		fwdReq, _ := http.NewRequestWithContext(r.Context(), r.Method, backend.URL+r.URL.RequestURI(), bytes.NewReader(bufferedBody))
		for k, vals := range r.Header {
			for _, v := range vals {
				fwdReq.Header.Add(k, v)
			}
		}
		resp, err := http.DefaultClient.Do(fwdReq)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		flusher, _ := w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}
		buf := make([]byte, 4096)
		for {
			n, rErr := resp.Body.Read(buf)
			if n > 0 {
				_, _ = w.Write(buf[:n])
				if flusher != nil {
					flusher.Flush()
				}
			}
			if rErr != nil {
				break
			}
		}
	}))
	defer proxy.Close()

	wsC, _ := NewWebSocketCarrier(EndpointConfig{Endpoint: proxy.URL, Keys: keys, EndpointID: ep})
	_, wsErr := wsC.Dial(context.Background())
	if te, ok := errors.AsType[*TransportError](wsErr); !ok || te.Code != ErrCodeUpgradeRejected {
		t.Fatalf("expected upgrade_rejected through non-Upgrade proxy, got %v", wsErr)
	}

	dupC, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: proxy.URL, Keys: keys, EndpointID: ep})
	if err != nil {
		t.Fatalf("NewHTTPDuplexCarrier: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dialed, err := dupC.Dial(ctx)
	if err != nil {
		t.Fatalf("Dial HTTPDuplex: %v", err)
	}
	clientSess, err := mux.NewSession(dialed.Transport, mux.Config{
		Role:  mux.RoleClient,
		Codec: dialed.Codec,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer clientSess.Close()

	st, err := clientSess.OpenStream(ctx, "fs.download", map[string]any{"path": "/sandbox/f.bin"})
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	_, _ = st.Write([]byte("through-buffering-proxy"))
	_ = st.CloseWrite()

	got, err := io.ReadAll(st)
	if err != nil || string(got) != "duplex-echo:through-buffering-proxy" {
		t.Fatalf("duplex echo mismatch: got=%q err=%v", got, err)
	}
}

func TestHTTPDuplexStreamThroughputWithLatency(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	const payloadSize = 4 * 1024 * 1024 // 4 MiB
	payload := bytes.Repeat([]byte("abcdefgh01234567"), payloadSize/16)
	const simulatedRTT = 15 * time.Millisecond

	backend := newProfileDuplexTestBackend(t, keys, ep, traffic.DefaultTrafficProfile(), func(backend *profileDuplexTestBackend) {
		backend.payload = payload
		backend.upDelay = simulatedRTT
	})
	defer backend.Close()

	dupC, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: backend.URL, Keys: keys, EndpointID: ep})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dialed, err := dupC.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	clientSess, err := mux.NewSession(dialed.Transport, mux.Config{
		Role:  mux.RoleClient,
		Codec: dialed.Codec,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clientSess.Close()

	start := time.Now()
	st, err := clientSess.OpenStream(ctx, "fs.download", map[string]any{"path": "/big.bin"})
	if err != nil {
		t.Fatal(err)
	}
	st.ExpandReceiveWindow(mux.DefaultReceiveWindow)
	got, err := io.ReadAll(st)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d", len(got), len(payload))
	}
	maxElapsed := 600 * time.Millisecond
	if raceDetectorEnabled {
		maxElapsed = 2 * time.Second
	}
	if elapsed > maxElapsed {
		t.Fatalf("http_duplex stream download regressed: 4 MiB took %v (>%v)", elapsed, maxElapsed)
	}
}

func TestHTTPDuplexCarrierRejectsBufferedFixedContentLength(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := bytes.Repeat([]byte{0x42}, 758)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	c, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: srv.URL, Keys: keys, EndpointID: ep})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if dialed != nil {
		_ = dialed.Transport.Close()
	}
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodeUpgradeRejected {
		t.Fatalf("expected ErrCodeUpgradeRejected for fixed Content-Length downlink, got %v", err)
	}
}

func TestHTTPDuplexCarrierDialHeaderTimeout(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:   srv.URL,
		Keys:       keys,
		EndpointID: ep,
		Timeout:    150 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if dialed != nil {
		_ = dialed.Transport.Close()
	}
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodeTimeout {
		t.Fatalf("expected ErrCodeTimeout when streaming headers stall, got %v", err)
	}
}

func TestEndpointURLSupportsWSAndWSS(t *testing.T) {
	keys, ep := testCarrierKeys(t)

	newHandler := func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				if r.Header.Get(UpgradeAuthHeader) == "" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close(websocket.StatusNormalClosure, "done")
				wsTr := NewWebSocketFrameTransport(conn, "done")
				openWire, err := wsTr.ReadFrame(r.Context())
				if err != nil {
					return
				}
				respWire, codec, err := serverAcceptSessionOpen(keys, ep, openWire)
				if err != nil {
					return
				}
				if err := wsTr.WriteFrame(r.Context(), respWire); err != nil {
					return
				}
				serverSess, err := mux.NewSession(wsTr, mux.Config{
					Role:  mux.RoleServer,
					Codec: codec,
				})
				if err != nil {
					return
				}
				defer serverSess.Close()
				st, err := serverSess.AcceptStream(r.Context())
				if err != nil {
					return
				}
				data, _ := io.ReadAll(st)
				_, _ = st.Write(append([]byte("ws-ok:"), data...))
				_ = st.CloseWrite()
				<-r.Context().Done()
				serverSess.Wait()
				return
			}

			raw, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			hdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
			if err != nil {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			respWire, err := envelope.PackFrame(keys, envelope.Header{
				Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite,
				EndpointID: ep, Nonce: nonce, TraceID: hdr.TraceID,
			}, append([]byte("unary-ok:"), plain...))
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(respWire)
		})
	}

	httpSrv := httptest.NewServer(newHandler())
	defer httpSrv.Close()
	tlsSrv := httptest.NewTLSServer(newHandler())
	defer tlsSrv.Close()

	caPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: tlsSrv.Certificate().Raw,
	}))

	wsURL := "ws://" + strings.TrimPrefix(httpSrv.URL, "http://") + "/ws"
	wsUpperURL := "WS://" + strings.TrimPrefix(httpSrv.URL, "http://") + "/ws"
	wssURL := "wss://" + strings.TrimPrefix(tlsSrv.URL, "https://") + "/ws"
	wssUpperURL := "WSS://" + strings.TrimPrefix(tlsSrv.URL, "https://") + "/ws"

	packReq := func(payload string) []byte {
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		traceID, _ := envelope.NewTraceID()
		wire, err := envelope.PackFrame(keys, envelope.Header{
			Mode: envelope.ModeUnaryRPC, EndpointID: ep, Nonce: nonce, TraceID: traceID,
		}, []byte(payload))
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}

	cases := []struct {
		name      string
		endpoint  string
		tlsVerify bool
		caPEM     string
	}{
		{name: "ws", endpoint: wsURL},
		{name: "WS_uppercase", endpoint: wsUpperURL},
		{name: "wss_custom_ca", endpoint: wssURL, tlsVerify: true, caPEM: caPEM},
		{name: "wss_insecure", endpoint: wssUpperURL, tlsVerify: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := EndpointConfig{
				Endpoint:   tc.endpoint,
				TLSVerify:  tc.tlsVerify,
				CACertPEM:  tc.caPEM,
				Keys:       keys,
				EndpointID: ep,
			}

			unary, err := NewUnaryHTTPCarrier(cfg)
			if err != nil {
				t.Fatalf("NewUnaryHTTPCarrier(%q): %v", tc.endpoint, err)
			}
			defer unary.CloseIdleConnections()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			respWire, err := unary.Exchange(ctx, packReq("ping-"+tc.name))
			if err != nil {
				t.Fatalf("Unary Exchange(%q): %v", tc.endpoint, err)
			}
			_, plain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
				ExpectResponse: true,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil || string(plain) != "unary-ok:ping-"+tc.name {
				t.Fatalf("unary response mismatch: plain=%q err=%v", plain, err)
			}

			wsCarrier, err := NewWebSocketCarrier(cfg)
			if err != nil {
				t.Fatalf("NewWebSocketCarrier(%q): %v", tc.endpoint, err)
			}
			dialed, err := wsCarrier.Dial(ctx)
			if err != nil {
				t.Fatalf("WebSocket Dial(%q): %v", tc.endpoint, err)
			}
			clientSess, err := mux.NewSession(dialed.Transport, mux.Config{
				Role:  mux.RoleClient,
				Codec: dialed.Codec,
			})
			if err != nil {
				_ = dialed.Transport.Close()
				t.Fatalf("mux.NewSession(%q): %v", tc.endpoint, err)
			}
			defer clientSess.Close()

			st, err := clientSess.OpenStream(ctx, "log.tail", map[string]any{"file": "/tmp/ws.log"})
			if err != nil {
				t.Fatalf("OpenStream(%q): %v", tc.endpoint, err)
			}
			_, _ = st.Write([]byte("hello-" + tc.name))
			_ = st.CloseWrite()
			got, err := io.ReadAll(st)
			if err != nil || string(got) != "ws-ok:hello-"+tc.name {
				t.Fatalf("ws stream echo mismatch: got=%q err=%v", got, err)
			}

			if _, err := NewHTTPDuplexCarrier(cfg); err != nil {
				t.Fatalf("NewHTTPDuplexCarrier(%q): %v", tc.endpoint, err)
			}
			if _, err := NewGRPCStreamCarrier(cfg, false); err != nil {
				t.Fatalf("NewGRPCStreamCarrier(%q): %v", tc.endpoint, err)
			}
		})
	}

	t.Run("wss_strict_tls_failure", func(t *testing.T) {
		cfg := EndpointConfig{
			Endpoint:   wssURL,
			TLSVerify:  true,
			Keys:       keys,
			EndpointID: ep,
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		unary, err := NewUnaryHTTPCarrier(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer unary.CloseIdleConnections()
		_, err = unary.Exchange(ctx, packReq("strict"))
		if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodeTLSError {
			t.Fatalf("expected ErrCodeTLSError on unary wss strict TLS, got %v", err)
		}

		wsCarrier, err := NewWebSocketCarrier(cfg)
		if err != nil {
			t.Fatal(err)
		}
		dialed, err := wsCarrier.Dial(ctx)
		if dialed != nil {
			_ = dialed.Transport.Close()
		}
		if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodeTLSError {
			t.Fatalf("expected ErrCodeTLSError on websocket wss strict TLS, got %v", err)
		}
	})

	for _, bad := range []string{"ftp://127.0.0.1:8080/ws", "ws:///ws", "wss://", "://missing-scheme"} {
		_, err := parseEndpointURL(bad)
		if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodeInvalidEndpoint {
			t.Fatalf("parseEndpointURL(%q) expected invalid_endpoint, got %v", bad, err)
		}
	}
}

func TestUnaryWebSocketCarrierPureWSBootstrapAndWarmMuxSkip(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	var httpNonWSCount atomic.Int32
	var staged atomic.Bool
	var warmMux atomic.Bool
	var bootstrapNotified atomic.Int32
	stubBootID := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			httpNonWSCount.Add(1)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get(UpgradeAuthHeader) == "" || r.Header.Get("X-WS-Channel") != "live" {
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		conn.SetReadLimit(int64(envelope.MinFrameSize + envelope.MaxFramePayloadBytes))

		if warmMux.Load() {
			nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			unsolicited, _ := envelope.PackFrame(keys, envelope.Header{
				Mode: envelope.ModeHandshake, Flags: envelope.FlagResponse, EndpointID: ep, Nonce: nonce,
			}, []byte("unsolicited-mux-handshake"))
			_ = conn.Write(r.Context(), websocket.MessageBinary, unsolicited)
		}

		for {
			msgType, frame, err := conn.Read(r.Context())
			if err != nil || msgType != websocket.MessageBinary {
				return
			}
			hdr, plain, err := envelope.UnpackFrame(keys, frame, envelope.UnpackOptions{
				NowUnix: uint32(time.Now().Unix()),
			})
			if err != nil {
				return
			}
			respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			if !staged.Load() && hdr.Flags&envelope.FlagBootstrap == 0 {
				challenge := make([]byte, bootstrap.ChallengeSize)
				copy(challenge[:5], bootstrap.BootstrapMagic)
				challenge[5] = bootstrap.RuntimeJava
				challenge[6] = bootstrap.CapPersistMemory | bootstrap.CapGzipAccepted
				binary.BigEndian.PutUint32(challenge[8:12], 32)
				binary.BigEndian.PutUint32(challenge[12:16], 196608)
				copy(challenge[16:24], stubBootID[:])
				resp, _ := envelope.PackFrame(keys, envelope.Header{
					Mode: hdr.Mode, Flags: bootstrap.FlagChallenge, CipherSuite: hdr.CipherSuite,
					EndpointID: ep, Nonce: respNonce, TraceID: hdr.TraceID,
				}, challenge)
				_ = conn.Write(r.Context(), websocket.MessageBinary, resp)
				continue
			}
			if hdr.Flags&envelope.FlagBootstrap != 0 {
				staged.Store(true)
				resp, _ := envelope.PackFrame(keys, envelope.Header{
					Mode: envelope.ModeUnaryRPC, Flags: bootstrap.FlagStageAck, CipherSuite: hdr.CipherSuite,
					EndpointID: ep, Nonce: respNonce, TraceID: hdr.TraceID,
				}, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0})
				_ = conn.Write(r.Context(), websocket.MessageBinary, resp)
				continue
			}
			resp, _ := envelope.PackFrame(keys, envelope.Header{
				Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite,
				EndpointID: ep, Nonce: respNonce, TraceID: hdr.TraceID,
			}, append([]byte("ws-reply:"), plain...))
			_ = conn.Write(r.Context(), websocket.MessageBinary, resp)
		}
	}))
	defer srv.Close()

	wsProfile := builtinTrafficProfileForTest(t, "nnep-ws-channel-v1")
	unary, err := NewUnaryWebSocketCarrier(EndpointConfig{
		Endpoint:       "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws",
		TrafficProfile: &wsProfile,
		Keys:           keys,
		EndpointID:     ep,
		OnBootstrap: func(epID [envelope.EndpointIDSize]byte, bootID [8]byte) {
			if bootID == stubBootID {
				bootstrapNotified.Add(1)
			}
		},
	})
	if err != nil {
		t.Fatalf("NewUnaryWebSocketCarrier: %v", err)
	}
	defer unary.CloseIdleConnections()

	pack := func(mode uint8, payload string) []byte {
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		traceID, _ := envelope.NewTraceID()
		wire, err := envelope.PackFrame(keys, envelope.Header{
			Mode: mode, EndpointID: ep, Nonce: nonce, TraceID: traceID,
		}, []byte(payload))
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	respWire, err := unary.Exchange(ctx, pack(envelope.ModeHandshake, "cold-handshake"))
	if err != nil {
		t.Fatalf("cold start WS Exchange: %v", err)
	}
	_, plain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil || string(plain) != "ws-reply:cold-handshake" {
		t.Fatalf("cold start response mismatch: plain=%q err=%v", plain, err)
	}
	if bootstrapNotified.Load() != 1 {
		t.Fatalf("expected OnBootstrap called once, got %d", bootstrapNotified.Load())
	}
	if httpNonWSCount.Load() != 0 {
		t.Fatalf("expected 0 non-WS HTTP requests, got %d", httpNonWSCount.Load())
	}

	warmMux.Store(true)
	respWire, err = unary.Exchange(ctx, pack(envelope.ModeUnaryRPC, "warm-rpc"))
	if err != nil {
		t.Fatalf("warm mux WS Exchange: %v", err)
	}
	_, plain, err = envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil || string(plain) != "ws-reply:warm-rpc" {
		t.Fatalf("warm mux response mismatch: plain=%q err=%v", plain, err)
	}
}

func TestValidateCustomHeadersRejectsReservedNNEPPrefix(t *testing.T) {
	for _, name := range []string{"X-NNEP-Upgrade", "X-NNEP-Duplex", "X-NNEP-Channel", "x-nnep-custom"} {
		_, err := ValidateCustomHeaders(map[string]string{name: "value"})
		if te, ok := errors.AsType[*TransportError](err); !ok || te.Code != ErrCodeInvalidHeaders {
			t.Fatalf("ValidateCustomHeaders(%q) = %v, want invalid_headers error", name, err)
		}
	}
}

func TestUnaryHTTPCarrierSendsRandomizedBrowserUA(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	var seenUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA = r.Header.Get("User-Agent")
		raw, _ := io.ReadAll(r.Body)
		hdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hdr.Flags |= envelope.FlagResponse
		hdr.Nonce, _ = envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, hdr, plain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	c, err := NewUnaryHTTPCarrier(EndpointConfig{
		Endpoint:       srv.URL,
		TLSFingerprint: "firefox",
		Keys:           keys,
		EndpointID:     ep,
	})
	if err != nil {
		t.Fatal(err)
	}
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	traceID, _ := envelope.NewTraceID()
	wire, _ := envelope.PackFrame(keys, envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: ep, Nonce: nonce, TraceID: traceID}, []byte("ping"))
	if _, err := c.Exchange(context.Background(), wire); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seenUA, "Firefox/") || strings.Contains(strings.ToLower(seenUA), "go-http-client") {
		t.Fatalf("expected Firefox User-Agent matching TLS preset, got %q", seenUA)
	}

	_, badErr := NewUnaryHTTPCarrier(EndpointConfig{
		Endpoint:       srv.URL,
		TLSFingerprint: "custom",
		TLSJA3:         "invalid",
		Keys:           keys,
		EndpointID:     ep,
	})
	if te, ok := errors.AsType[*TransportError](badErr); !ok || te.Code != ErrCodeInvalidTLSFP {
		t.Fatalf("expected invalid_tls_fingerprint, got %v", badErr)
	}
}

func TestUnaryWebSocketCarrierUpgradeMatchesRequestCipherSuite(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	var upgradeSuite atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		authWire, err := base64.RawURLEncoding.DecodeString(r.Header.Get(UpgradeAuthHeader))
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		authHdr, _, err := envelope.UnpackFrame(keys, authWire, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil || authHdr.Mode != envelope.ModeHandshake {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		upgradeSuite.Store(int32(authHdr.CipherSuite))
		if authHdr.CipherSuite != envelope.SuiteAES128GCM {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		msgType, raw, err := conn.Read(r.Context())
		if err != nil || msgType != websocket.MessageBinary {
			return
		}
		reqHdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil {
			return
		}
		respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode:        reqHdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: reqHdr.CipherSuite,
			EndpointID:  ep,
			Nonce:       respNonce,
			TraceID:     reqHdr.TraceID,
		}, plain)
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), websocket.MessageBinary, respWire)
	}))
	defer srv.Close()

	c, err := NewUnaryWebSocketCarrier(EndpointConfig{
		Endpoint:        "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/ws",
		Keys:            keys,
		EndpointID:      ep,
		PreferredSuites: []envelope.CipherSuite{envelope.SuiteAES128CTRHMACSHA256, envelope.SuiteAES128GCM},
	})
	if err != nil {
		t.Fatal(err)
	}
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	traceID, _ := envelope.NewTraceID()
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		CipherSuite: envelope.SuiteAES128GCM,
		EndpointID:  ep,
		Nonce:       nonce,
		TraceID:     traceID,
	}, []byte("ping"))
	if err != nil {
		t.Fatal(err)
	}
	respWire, err := c.Exchange(context.Background(), wire)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if got := envelope.CipherSuite(upgradeSuite.Load()); got != envelope.SuiteAES128GCM {
		t.Fatalf("upgrade auth suite = %d, want GCM", got)
	}
	respHdr, respPlain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("UnpackFrame response: %v", err)
	}
	if respHdr.CipherSuite != envelope.SuiteAES128GCM || !bytes.Equal(respPlain, []byte("ping")) {
		t.Fatalf("response suite=%d plain=%q, want GCM ping", respHdr.CipherSuite, respPlain)
	}
}

func testSessionCodecPair(t *testing.T) (clientCodec, serverCodec *envelope.SessionCodec) {
	t.Helper()
	keys, _ := testCarrierKeys(t)
	var cSalt, sSalt [envelope.SessionSaltSize]byte
	for i := range cSalt {
		cSalt[i] = byte(0x10 + i)
		sSalt[i] = byte(0x40 + i)
	}
	sk, err := envelope.DeriveSessionKeys(keys.PRK, envelope.SuiteAES128GCM, cSalt, sSalt)
	if err != nil {
		t.Fatalf("DeriveSessionKeys: %v", err)
	}
	clientCodec, err = envelope.NewSessionCodec(sk, true)
	if err != nil {
		t.Fatalf("NewSessionCodec client: %v", err)
	}
	serverCodec, err = envelope.NewSessionCodec(sk, false)
	if err != nil {
		t.Fatalf("NewSessionCodec server: %v", err)
	}
	return clientCodec, serverCodec
}

func dialRawTestWS(t *testing.T, handler func(conn *websocket.Conn, r *http.Request)) (*wsFrameTransport, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		handler(conn, r)
	}))
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dialCancel()
	conn, _, err := websocket.Dial(dialCtx, wsURL, nil)
	if err != nil {
		srv.Close()
		t.Fatalf("websocket.Dial: %v", err)
	}
	tr, ok := NewWebSocketFrameTransport(conn, "test").(*wsFrameTransport)
	if !ok {
		_ = conn.CloseNow()
		srv.Close()
		t.Fatal("NewWebSocketFrameTransport did not return *wsFrameTransport")
	}
	cleanup := func() {
		_ = tr.Close()
		srv.Close()
	}
	return tr, cleanup
}

func TestWebSocketReadFrameSlabCancellationAndContextSwitch(t *testing.T) {
	clientCodec, serverCodec := testSessionCodecPair(t)
	sendFrame := make(chan []byte, 4)
	releaseServer := make(chan struct{})
	tr, cleanup := dialRawTestWS(t, func(conn *websocket.Conn, r *http.Request) {
		for {
			select {
			case frame := <-sendFrame:
				if err := conn.Write(r.Context(), websocket.MessageBinary, frame); err != nil {
					return
				}
			case <-releaseServer:
				return
			case <-r.Context().Done():
				return
			}
		}
	})
	defer func() {
		close(releaseServer)
		cleanup()
	}()
	tr.BindSessionCodec(clientCodec)

	f1, err := serverCodec.SealFrame(envelope.ModeStreamData, 0, 1, []byte("frame-1"))
	if err != nil {
		t.Fatal(err)
	}
	f2, err := serverCodec.SealFrame(envelope.ModeStreamData, 0, 1, []byte("frame-2"))
	if err != nil {
		t.Fatal(err)
	}

	// Read frame 1 with cancellable ctx1 (no deadline).
	ctx1, cancel1 := context.WithCancel(context.Background())
	sendFrame <- f1
	slab1, wire1, err := tr.ReadFrameSlab(ctx1)
	if err != nil {
		t.Fatalf("ReadFrameSlab(ctx1): %v", err)
	}
	_, plain1, err := clientCodec.OpenFrame(wire1)
	slab1.Release()
	if err != nil || string(plain1) != "frame-1" {
		t.Fatalf("frame-1 mismatch: plain=%q err=%v", plain1, err)
	}

	// Switch to ctx2 and read frame 2; cancelling old ctx1 must NOT close the connection.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	sendFrame <- f2
	slab2, wire2, err := tr.ReadFrameSlab(ctx2)
	if err != nil {
		t.Fatalf("ReadFrameSlab(ctx2): %v", err)
	}
	_, plain2, err := clientCodec.OpenFrame(wire2)
	slab2.Release()
	if err != nil || string(plain2) != "frame-2" {
		t.Fatalf("frame-2 mismatch: plain=%q err=%v", plain2, err)
	}

	// Cancel old ctx1; tr must still be alive and able to read frame 3 under ctx2.
	cancel1()
	f3, err := serverCodec.SealFrame(envelope.ModeStreamData, 0, 1, []byte("frame-3"))
	if err != nil {
		t.Fatal(err)
	}
	sendFrame <- f3
	slab3, wire3, err := tr.ReadFrameSlab(ctx2)
	if err != nil {
		t.Fatalf("ReadFrameSlab(ctx2) after cancel1: %v", err)
	}
	_, plain3, err := clientCodec.OpenFrame(wire3)
	slab3.Release()
	if err != nil || string(plain3) != "frame-3" {
		t.Fatalf("frame-3 mismatch: plain=%q err=%v", plain3, err)
	}

	// Now block in ReadFrameSlab(ctx2) and cancel ctx2 without calling Close().
	errCh := make(chan error, 1)
	go func() {
		slab, _, rErr := tr.ReadFrameSlab(ctx2)
		if slab != nil {
			slab.Release()
		}
		errCh <- rErr
	}()
	time.Sleep(25 * time.Millisecond)
	cancel2()
	select {
	case rErr := <-errCh:
		if !errors.Is(rErr, context.Canceled) {
			t.Fatalf("ReadFrameSlab after cancel2 = %v, want context.Canceled", rErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ReadFrameSlab did not unblock after cancelling ctx2")
	}
}

func TestWebSocketReadFrameSlabDeadlineBehavior(t *testing.T) {
	clientCodec, serverCodec := testSessionCodecPair(t)
	sendFrame := make(chan []byte, 4)
	releaseServer := make(chan struct{})
	tr, cleanup := dialRawTestWS(t, func(conn *websocket.Conn, r *http.Request) {
		for {
			select {
			case frame := <-sendFrame:
				if err := conn.Write(r.Context(), websocket.MessageBinary, frame); err != nil {
					return
				}
			case <-releaseServer:
				return
			case <-r.Context().Done():
				return
			}
		}
	})
	defer func() {
		close(releaseServer)
		cleanup()
	}()
	tr.BindSessionCodec(clientCodec)

	f1, _ := serverCodec.SealFrame(envelope.ModeStreamData, 0, 1, []byte("deadline-1"))
	f2, _ := serverCodec.SealFrame(envelope.ModeStreamData, 0, 1, []byte("deadline-2"))

	// Per-call deadline that succeeds must NOT close the connection prematurely.
	dlCtx1, dlCancel1 := context.WithTimeout(context.Background(), 2*time.Second)
	defer dlCancel1()
	sendFrame <- f1
	slab1, wire1, err := tr.ReadFrameSlab(dlCtx1)
	if err != nil {
		t.Fatalf("ReadFrameSlab(deadline1): %v", err)
	}
	_, plain1, err := clientCodec.OpenFrame(wire1)
	slab1.Release()
	if err != nil || string(plain1) != "deadline-1" {
		t.Fatalf("deadline-1 mismatch: plain=%q err=%v", plain1, err)
	}

	// Connection must remain usable for a subsequent non-deadline read.
	sessCtx := t.Context()
	sendFrame <- f2
	slab2, wire2, err := tr.ReadFrameSlab(sessCtx)
	if err != nil {
		t.Fatalf("ReadFrameSlab(sessCtx) after deadline read: %v", err)
	}
	_, plain2, err := clientCodec.OpenFrame(wire2)
	slab2.Release()
	if err != nil || string(plain2) != "deadline-2" {
		t.Fatalf("deadline-2 mismatch: plain=%q err=%v", plain2, err)
	}

	// Short per-call deadline when peer is idle must return context.DeadlineExceeded promptly.
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer shortCancel()
	start := time.Now()
	slab3, _, err := tr.ReadFrameSlab(shortCtx)
	if slab3 != nil {
		slab3.Release()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ReadFrameSlab(shortCtx) = %v, want context.DeadlineExceeded", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("ReadFrameSlab(shortCtx) took too long: %v", time.Since(start))
	}
}

func TestWebSocketCloseUnblocksBlockedReadAndWrite(t *testing.T) {
	t.Run("unblocks_blocked_read", func(t *testing.T) {
		releaseServer := make(chan struct{})
		tr, cleanup := dialRawTestWS(t, func(conn *websocket.Conn, r *http.Request) {
			select {
			case <-releaseServer:
			case <-r.Context().Done():
			}
		})
		defer func() {
			close(releaseServer)
			cleanup()
		}()

		readDone := make(chan error, 1)
		go func() {
			slab, _, err := tr.ReadFrameSlab(context.Background())
			if slab != nil {
				slab.Release()
			}
			readDone <- err
		}()
		time.Sleep(25 * time.Millisecond)

		closeDone := make(chan struct{})
		go func() {
			_ = tr.Close()
			close(closeDone)
		}()

		select {
		case err := <-readDone:
			if err == nil {
				t.Fatal("expected error from ReadFrameSlab after Close")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("ReadFrameSlab did not unblock after Close")
		}
		select {
		case <-closeDone:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not return promptly while ReadFrameSlab was blocked")
		}
	})

	t.Run("unblocks_blocked_write", func(t *testing.T) {
		releaseServer := make(chan struct{})
		tr, cleanup := dialRawTestWS(t, func(conn *websocket.Conn, r *http.Request) {
			// Intentionally do not read from conn so the TCP receive/send buffers fill up
			// and client writeLoop blocks inside t.conn.Write.
			select {
			case <-releaseServer:
			case <-r.Context().Done():
			}
		})
		defer func() {
			close(releaseServer)
			cleanup()
		}()

		payload := bytes.Repeat([]byte{0x5a}, 64*1024)
		writeBlocked := make(chan struct{})
		writeDone := make(chan error, 1)
		go func() {
			for i := range 256 {
				if i == 8 {
					close(writeBlocked)
				}
				if err := tr.WriteFrame(context.Background(), payload); err != nil {
					writeDone <- err
					return
				}
			}
			writeDone <- nil
		}()

		select {
		case <-writeBlocked:
		case <-time.After(2 * time.Second):
			// Even if the very first few writes already saturated the buffer, proceed to Close.
		}
		time.Sleep(25 * time.Millisecond)

		closeDone := make(chan struct{})
		go func() {
			_ = tr.Close()
			close(closeDone)
		}()

		select {
		case <-closeDone:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not return promptly while writeLoop was blocked")
		}
		select {
		case err := <-writeDone:
			if err == nil {
				t.Fatal("expected write error after Close")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("WriteFrame did not unblock after Close")
		}
	})
}

func TestEnqueueSlabFrameNeedAckWebSocketAndHTTPDuplex(t *testing.T) {
	t.Run("websocket", func(t *testing.T) {
		clientCodec, serverCodec := testSessionCodecPair(t)
		received := make(chan string, 4)
		tr, cleanup := dialRawTestWS(t, func(conn *websocket.Conn, r *http.Request) {
			srvTr, ok := NewWebSocketFrameTransport(conn, "server").(*wsFrameTransport)
			if !ok {
				return
			}
			srvTr.BindSessionCodec(serverCodec)
			defer func() { _ = srvTr.Close() }()
			for range 2 {
				slab, wire, err := srvTr.ReadFrameSlab(r.Context())
				if err != nil {
					return
				}
				_, plain, err := serverCodec.OpenFrame(wire)
				slab.Release()
				if err != nil {
					return
				}
				received <- string(plain)
			}
		})
		defer cleanup()

		// needAck=false: must return nil channel and still deliver the frame.
		slab1 := envelope.AcquireSlab(len("no-ack"))
		copy(slab1.PayloadSlice(len("no-ack")), "no-ack")
		wire1, err := clientCodec.SealInPlace(slab1, envelope.ModeStreamData, 0, 1, len("no-ack"))
		if err != nil {
			slab1.Release()
			t.Fatal(err)
		}
		errCh1, err := tr.EnqueueSlabFrame(context.Background(), slab1, wire1, envelope.ModeStreamData<<4, false)
		slab1.Release()
		if err != nil {
			t.Fatalf("EnqueueSlabFrame(needAck=false): %v", err)
		}
		if errCh1 != nil {
			t.Fatalf("EnqueueSlabFrame(needAck=false) returned non-nil errCh")
		}

		// needAck=true: must return non-nil channel and receive nil on completion.
		slab2 := envelope.AcquireSlab(len("with-ack"))
		copy(slab2.PayloadSlice(len("with-ack")), "with-ack")
		wire2, err := clientCodec.SealInPlace(slab2, envelope.ModeStreamData, 0, 1, len("with-ack"))
		if err != nil {
			slab2.Release()
			t.Fatal(err)
		}
		errCh2, err := tr.EnqueueSlabFrame(context.Background(), slab2, wire2, envelope.ModeStreamData<<4, true)
		slab2.Release()
		if err != nil {
			t.Fatalf("EnqueueSlabFrame(needAck=true): %v", err)
		}
		if errCh2 == nil {
			t.Fatalf("EnqueueSlabFrame(needAck=true) returned nil errCh")
		}
		select {
		case wErr := <-errCh2:
			if wErr != nil {
				t.Fatalf("EnqueueSlabFrame(needAck=true) ack error: %v", wErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for needAck=true ack")
		}

		for _, want := range []string{"no-ack", "with-ack"} {
			select {
			case got := <-received:
				if got != want {
					t.Fatalf("server received %q, want %q", got, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for %q on server", want)
			}
		}
	})

	t.Run("http_duplex", func(t *testing.T) {
		keys, ep := testCarrierKeys(t)
		srv := newProfileDuplexTestBackend(t, keys, ep, traffic.DefaultTrafficProfile(), nil)
		defer srv.Close()

		c, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: srv.URL, Keys: keys, EndpointID: ep})
		if err != nil {
			t.Fatal(err)
		}
		dialed, err := c.Dial(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer dialed.Transport.Close()

		qst, ok := dialed.Transport.(mux.QueuedSlabTransport)
		if !ok {
			t.Fatal("httpDuplexTransport does not implement mux.QueuedSlabTransport")
		}

		slab1 := envelope.AcquireSlab(len("duplex-no-ack"))
		copy(slab1.PayloadSlice(len("duplex-no-ack")), "duplex-no-ack")
		wire1, err := dialed.Codec.SealInPlace(slab1, envelope.ModeStreamData, 0, 1, len("duplex-no-ack"))
		if err != nil {
			slab1.Release()
			t.Fatal(err)
		}
		errCh1, err := qst.EnqueueSlabFrame(context.Background(), slab1, wire1, envelope.ModeStreamData<<4, false)
		slab1.Release()
		if err != nil {
			t.Fatalf("httpDuplex EnqueueSlabFrame(needAck=false): %v", err)
		}
		if errCh1 != nil {
			t.Fatalf("httpDuplex EnqueueSlabFrame(needAck=false) returned non-nil errCh")
		}

		slab2 := envelope.AcquireSlab(len("duplex-with-ack"))
		copy(slab2.PayloadSlice(len("duplex-with-ack")), "duplex-with-ack")
		wire2, err := dialed.Codec.SealInPlace(slab2, envelope.ModeStreamData, 0, 1, len("duplex-with-ack"))
		if err != nil {
			slab2.Release()
			t.Fatal(err)
		}
		errCh2, err := qst.EnqueueSlabFrame(context.Background(), slab2, wire2, envelope.ModeStreamData<<4, true)
		slab2.Release()
		if err != nil {
			t.Fatalf("httpDuplex EnqueueSlabFrame(needAck=true): %v", err)
		}
		if errCh2 == nil {
			t.Fatalf("httpDuplex EnqueueSlabFrame(needAck=true) returned nil errCh")
		}
		select {
		case wErr := <-errCh2:
			if wErr != nil {
				t.Fatalf("httpDuplex EnqueueSlabFrame(needAck=true) ack error: %v", wErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for httpDuplex needAck=true ack")
		}
	})
}
