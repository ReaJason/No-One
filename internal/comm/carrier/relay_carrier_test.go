package carrier

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/envelope"
	"noone/internal/comm/mux"
	"noone/internal/comm/relay"
	"noone/internal/comm/traffic"
)

func packTestUnaryFrame(t *testing.T, keys envelope.DerivedKeys, ep [envelope.EndpointIDSize]byte, payload []byte) []byte {
	t.Helper()
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatalf("MakeStatelessNonce: %v", err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatalf("NewTraceID: %v", err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		CipherSuite: envelope.DefaultCipherSuite,
		EndpointID:  ep,
		Nonce:       nonce,
		TraceID:     traceID,
	}, payload)
	if err != nil {
		t.Fatalf("PackFrame: %v", err)
	}
	return wire
}

func echoTestUnaryFrame(keys envelope.DerivedKeys, rawReq []byte) ([]byte, error) {
	hdr, plain, err := envelope.UnpackFrame(keys, rawReq, envelope.UnpackOptions{
		NowUnix:            uint32(time.Now().Unix()),
		SkipTimestampCheck: true,
	})
	if err != nil {
		return nil, err
	}
	hdr.Flags |= envelope.FlagResponse
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		return nil, err
	}
	hdr.Nonce = nonce
	return envelope.PackFrame(keys, hdr, append([]byte("ack:"), plain...))
}

func findBuiltinRelay(t *testing.T, id string) relay.PipelineSpec {
	t.Helper()
	for _, p := range relay.BuiltinPipelines() {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("builtin relay pipeline %q not found", id)
	return relay.PipelineSpec{}
}

func TestUnaryHTTPCarrierSerialCSRFConcurrencyAndRetry(t *testing.T) {
	keys, ep := testCarrierKeys(t)

	// Strict single-slot CSRF server: each GET /csrf replaces the single active token,
	// and each POST /op consumes it. Without serial concurrency, concurrent callers overwrite
	// each other's token and fail. Also force the very first POST to return 419 once to verify retry.
	var (
		mu          sync.Mutex
		activeToken string
		seq         int
		forced419   atomic.Bool
		retryCount  atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/csrf":
			mu.Lock()
			seq++
			activeToken = fmt.Sprintf("tok-%d", seq)
			tok := activeToken
			mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "csrf_sid", Value: "sid-" + tok, Path: "/"})
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `<form><input type="hidden" name="csrf_token" value="%s"></form>`, tok)
		case "/op":
			if !forced419.Swap(true) {
				retryCount.Add(1)
				w.WriteHeader(419)
				_, _ = w.Write([]byte("stale token"))
				return
			}
			gotTok := r.Header.Get("X-CSRF-Token")
			ck, ckErr := r.Cookie("csrf_sid")
			mu.Lock()
			expected := activeToken
			if gotTok != expected || expected == "" || ckErr != nil || ck.Value != "sid-"+expected {
				mu.Unlock()
				w.WriteHeader(http.StatusForbidden)
				return
			}
			activeToken = ""
			mu.Unlock()
			raw, _ := io.ReadAll(r.Body)
			respWire, err := echoTestUnaryFrame(keys, raw)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(respWire)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	pipeline := findBuiltinRelay(t, "relay-html-form-token-v1")
	c, err := NewUnaryHTTPCarrier(EndpointConfig{
		Endpoint:      srv.URL + "/op",
		Keys:          keys,
		EndpointID:    ep,
		RelayPipeline: &pipeline,
		RelayVars: map[string]string{
			"token_path": "/csrf",
			"input_name": "csrf_token",
		},
	})
	if err != nil {
		t.Fatalf("NewUnaryHTTPCarrier: %v", err)
	}
	defer c.CloseIdleConnections()

	const workers = 12
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := range workers {
		wg.Go(func() {
			msg := fmt.Sprintf("req-%d", i)
			wire := packTestUnaryFrame(t, keys, ep, []byte(msg))
			respWire, exErr := c.Exchange(context.Background(), wire)
			if exErr != nil {
				errCh <- fmt.Errorf("worker %d Exchange: %w", i, exErr)
				return
			}
			_, plain, uErr := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
				ExpectResponse:     true,
				NowUnix:            uint32(time.Now().Unix()),
				SkipTimestampCheck: true,
			})
			if uErr != nil || string(plain) != "ack:"+msg {
				errCh <- fmt.Errorf("worker %d mismatch: plain=%q err=%w", i, plain, uErr)
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if retryCount.Load() != 1 {
		t.Fatalf("expected 1 forced 419 retry, got %d", retryCount.Load())
	}
}

func TestUnaryHTTPCarrierHMACSigningAndRelayPlaceholders(t *testing.T) {
	keys, ep := testCarrierKeys(t)

	t.Run("HMAC signs real final body SHA256", func(t *testing.T) {
		const secret = "hmac-lab-secret"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			ts := r.Header.Get("X-Timestamp")
			gotSig := r.Header.Get("X-Signature")
			sum := sha256.Sum256(raw)
			canonical := fmt.Sprintf("%s\n%s\n%s\n%s", ts, r.Method, r.URL.Path, hex.EncodeToString(sum[:]))
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(canonical))
			wantSig := hex.EncodeToString(mac.Sum(nil))
			if gotSig != wantSig {
				t.Errorf("signature mismatch: got %q want %q (canonical=%q)", gotSig, wantSig, canonical)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			respWire, err := echoTestUnaryFrame(keys, raw)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(respWire)
		}))
		defer srv.Close()

		hmacPipe := findBuiltinRelay(t, "relay-hmac-request-sign-v1")
		c, err := NewUnaryHTTPCarrier(EndpointConfig{
			Endpoint:      srv.URL + "/api/v1/exec",
			Keys:          keys,
			EndpointID:    ep,
			RelayPipeline: &hmacPipe,
			RelayVars:     map[string]string{"secret": secret},
		})
		if err != nil {
			t.Fatalf("NewUnaryHTTPCarrier: %v", err)
		}
		defer c.CloseIdleConnections()

		respWire, err := c.Exchange(context.Background(), packTestUnaryFrame(t, keys, ep, []byte("signed-payload")))
		if err != nil {
			t.Fatalf("Exchange: %v", err)
		}
		_, plain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
			ExpectResponse:     true,
			NowUnix:            uint32(time.Now().Unix()),
			SkipTimestampCheck: true,
		})
		if err != nil || string(plain) != "ack:signed-payload" {
			t.Fatalf("unexpected response: plain=%q err=%v", plain, err)
		}
	})

	t.Run("JSON traffic profile relay placeholder injection", func(t *testing.T) {
		profile := traffic.TrafficProfile{
			ID:   "json-with-relay",
			Name: "JSON With Relay",
			Request: traffic.RequestSpec{
				Method:      http.MethodPost,
				ContentType: "application/json",
				Carrier: traffic.CarrierSpec{
					Type:     traffic.CarrierTemplate,
					Template: `{"csrf":"{{relay.token}}","data":"{{payload}}"}`,
				},
				Encoding: traffic.EncodingBase64URL,
			},
			Response: traffic.ResponseSpec{
				StatusCode:  http.StatusOK,
				ContentType: "application/json",
				Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
				Encoding:    traffic.EncodingBase64URL,
			},
		}
		profile, err := profile.WithHash()
		if err != nil {
			t.Fatalf("profile.WithHash: %v", err)
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/token" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"csrf":"tok-json-77"}`))
				return
			}
			body, _ := io.ReadAll(r.Body)
			var parsed map[string]string
			if err := json.Unmarshal(body, &parsed); err != nil || parsed["csrf"] != "tok-json-77" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			wire, err := traffic.DecodePayload([]byte(parsed["data"]), traffic.EncodingBase64URL)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			respWire, err := echoTestUnaryFrame(keys, wire)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(encodeProfileTestResponse(profile, respWire))
		}))
		defer srv.Close()

		jsonPipe := findBuiltinRelay(t, "relay-json-token-v1")
		c, err := NewUnaryHTTPCarrier(EndpointConfig{
			Endpoint:       srv.URL + "/rpc",
			Keys:           keys,
			EndpointID:     ep,
			TrafficProfile: &profile,
			RelayPipeline:  &jsonPipe,
			RelayVars: map[string]string{
				"token_path":      "/token",
				"json_path":       "csrf",
				"placeholder_key": "token",
			},
		})
		if err != nil {
			t.Fatalf("NewUnaryHTTPCarrier: %v", err)
		}
		defer c.CloseIdleConnections()

		respWire, err := c.Exchange(context.Background(), packTestUnaryFrame(t, keys, ep, []byte("json-placeholder-ok")))
		if err != nil {
			t.Fatalf("Exchange: %v", err)
		}
		_, plain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
			ExpectResponse:     true,
			NowUnix:            uint32(time.Now().Unix()),
			SkipTimestampCheck: true,
		})
		if err != nil || string(plain) != "ack:json-placeholder-ok" {
			t.Fatalf("unexpected response: plain=%q err=%v", plain, err)
		}
	})
}

func TestHTTPDuplexCarrierSerialRelayNoDeadlock(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()

	// Wrap profileDuplexTestBackend with a strict single-slot CSRF gate.
	// If the serial lease were held across the streaming downlink body, the first uplink POST
	// would deadlock waiting on Acquire().
	duplexBackend := newProfileDuplexTestBackend(t, keys, ep, profile, nil)
	defer duplexBackend.Close()

	var (
		mu          sync.Mutex
		activeToken string
		seq         int
		tokenChecks atomic.Int32
	)
	gatedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			mu.Lock()
			seq++
			activeToken = fmt.Sprintf("duplex-tok-%d", seq)
			tok := activeToken
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"token":"%s"}`, tok)
			return
		}
		got := r.Header.Get("X-CSRF-Token")
		mu.Lock()
		valid := got != "" && got == activeToken
		if valid {
			activeToken = ""
		}
		mu.Unlock()
		if !valid {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		tokenChecks.Add(1)
		duplexBackend.Config.Handler.ServeHTTP(w, r)
	}))
	defer gatedSrv.Close()

	jsonPipe := findBuiltinRelay(t, "relay-json-token-v1")
	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:          gatedSrv.URL + "/duplex",
		Keys:              keys,
		EndpointID:        ep,
		TrafficProfile:    &profile,
		RelayPipeline:     &jsonPipe,
		RelayVars:         map[string]string{"token_path": "/token", "json_path": "token"},
		DuplexConcurrency: 8, // must be clamped to 1 for serial relay
	})
	if err != nil {
		t.Fatalf("NewHTTPDuplexCarrier: %v", err)
	}
	if c.concurrency != 1 {
		t.Fatalf("expected serial relay to clamp duplex concurrency to 1, got %d", c.concurrency)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dialed, err := c.Dial(ctx)
	if err != nil {
		t.Fatalf("Duplex Dial: %v", err)
	}
	sess, err := mux.NewSession(dialed.Transport, mux.Config{
		Role:  mux.RoleClient,
		Codec: dialed.Codec,
	})
	if err != nil {
		_ = dialed.Transport.Close()
		t.Fatalf("mux.NewSession: %v", err)
	}
	defer sess.Close()

	stream, err := sess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	payload := "duplex-serial-relay-payload"
	if _, err := stream.Write([]byte(payload)); err != nil {
		t.Fatalf("stream.Write: %v", err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatalf("stream.CloseWrite: %v", err)
	}
	got, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("io.ReadAll: %v", err)
	}
	if string(got) != "duplex-echo:"+payload {
		t.Fatalf("echo mismatch: got %q, want %q", string(got), "duplex-echo:"+payload)
	}
	if tokenChecks.Load() < 2 {
		t.Fatalf("expected at least downlink + uplink token validations, got %d", tokenChecks.Load())
	}
}

func TestWebSocketCarrierHandshakeMutation(t *testing.T) {
	keys, ep := testCarrierKeys(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws-token" {
			http.SetCookie(w, &http.Cookie{Name: "ws_ck", Value: "ck-ok", Path: "/"})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"ws-csrf-88"}`))
			return
		}
		if r.Header.Get("X-WS-CSRF") != "ws-csrf-88" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if ck, err := r.Cookie("ws_ck"); err != nil || ck.Value != "ck-ok" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Query().Get("relay_q") != "ws-csrf-88" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		_, openWire, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		respWire, codec, err := serverAcceptSessionOpen(keys, ep, openWire)
		if err != nil {
			return
		}
		if err := conn.Write(r.Context(), websocket.MessageBinary, respWire); err != nil {
			return
		}
		// Echo one session frame.
		_, frameWire, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		hdr, plain, err := codec.OpenFrame(frameWire)
		if err != nil {
			return
		}
		echoWire, err := codec.SealFrame(hdr.Mode, hdr.Flags, hdr.StreamID, append([]byte("ws-ack:"), plain...))
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), websocket.MessageBinary, echoWire)
	}))
	defer srv.Close()

	wsPipe := relay.PipelineSpec{
		ID:          "ws-handshake-pipe",
		Name:        "WS Handshake",
		Concurrency: relay.ConcurrencySerial,
		PreRequest: []relay.StepSpec{
			{ID: "fetch", Type: relay.StepHTTPRequest, HTTPRequest: &relay.HTTPRequestStepSpec{Path: "/ws-token"}},
			{ID: "extract", Type: relay.StepExtract, Extract: &relay.ExtractStepSpec{From: relay.ExtractFromLastBody, Mode: relay.ExtractJSONPath, Path: "token", SaveTo: "tok"}},
			{
				ID:   "mutate",
				Type: relay.StepSetRequest,
				SetRequest: &relay.SetRequestStepSpec{
					Headers: map[string]string{"X-WS-CSRF": "{{vars.tok}}"},
					Query:   map[string]string{"relay_q": "{{vars.tok}}"},
				},
			},
		},
	}

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	c, err := NewWebSocketCarrier(EndpointConfig{
		Endpoint:      wsURL,
		Keys:          keys,
		EndpointID:    ep,
		RelayPipeline: &wsPipe,
	})
	if err != nil {
		t.Fatalf("NewWebSocketCarrier: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dialed, err := c.Dial(ctx)
	if err != nil {
		t.Fatalf("WebSocket Dial: %v", err)
	}
	defer dialed.Transport.Close()

	// Verify serial lease was already released after upgrade handshake.
	lease, err := c.relayRuntime.Acquire(ctx)
	if err != nil {
		t.Fatalf("serial lease remained locked after WebSocket Dial: %v", err)
	}
	lease.Release()

	frame, err := dialed.Codec.SealFrame(envelope.ModeStreamData, 0, 1, []byte("ping"))
	if err != nil {
		t.Fatalf("SealFrame: %v", err)
	}
	if err := dialed.Transport.WriteFrame(ctx, frame); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	gotWire, err := dialed.Transport.ReadFrame(ctx)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	_, plain, err := dialed.Codec.OpenFrame(gotWire)
	if err != nil || !bytes.Equal(plain, []byte("ws-ack:ping")) {
		t.Fatalf("unexpected WS echo: plain=%q err=%v", plain, err)
	}
}

func TestHTTPDuplexCarrierIndependentRelayLBRetryPreservesRelayHooks(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()

	duplexBackend := newProfileDuplexTestBackend(t, keys, ep, profile, nil)
	defer duplexBackend.Close()

	const secret = "duplex-independent-secret"
	var (
		forcedFirstUplink404 atomic.Bool
		verifiedRequests     atomic.Int32
		unsignedRequests     atomic.Int32
	)
	gatedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		ts := r.Header.Get("X-Timestamp")
		gotSig := r.Header.Get("X-Signature")
		sum := sha256.Sum256(raw)
		canonical := fmt.Sprintf("%s\n%s\n%s\n%s", ts, r.Method, r.URL.Path, hex.EncodeToString(sum[:]))
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(canonical))
		wantSig := hex.EncodeToString(mac.Sum(nil))
		if ts == "" || gotSig != wantSig {
			unsignedRequests.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		verifiedRequests.Add(1)

		// Detect binary uplink frame and force a 404 sibling miss on the very first uplink
		// so HTTPDuplex enters its LB retry loop.
		isUplink := len(raw) >= 24 && raw[0] == keys.Magic[0] && raw[1] == keys.Magic[1] && raw[2] == 0x3F && raw[3] == 0x40
		if isUplink && !forcedFirstUplink404.Swap(true) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		duplexBackend.Config.Handler.ServeHTTP(w, r)
	}))
	defer gatedSrv.Close()

	hmacPipe := findBuiltinRelay(t, "relay-hmac-request-sign-v1")
	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:       gatedSrv.URL + "/duplex",
		Keys:           keys,
		EndpointID:     ep,
		TrafficProfile: &profile,
		RelayPipeline:  &hmacPipe,
		RelayVars:      map[string]string{"secret": secret},
	})
	if err != nil {
		t.Fatalf("NewHTTPDuplexCarrier: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dialed, err := c.Dial(ctx)
	if err != nil {
		t.Fatalf("Duplex Dial: %v", err)
	}
	sess, err := mux.NewSession(dialed.Transport, mux.Config{
		Role:  mux.RoleClient,
		Codec: dialed.Codec,
	})
	if err != nil {
		_ = dialed.Transport.Close()
		t.Fatalf("mux.NewSession: %v", err)
	}
	defer sess.Close()

	stream, err := sess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	if _, err := stream.Write([]byte("lb-retry-hmac")); err != nil {
		t.Fatalf("stream.Write: %v", err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatalf("stream.CloseWrite: %v", err)
	}
	got, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("io.ReadAll: %v", err)
	}
	if string(got) != "duplex-echo:lb-retry-hmac" {
		t.Fatalf("echo mismatch: got %q", string(got))
	}
	if unsignedRequests.Load() != 0 {
		t.Fatalf("expected 0 unsigned requests during independent relay LB retry, got %d", unsignedRequests.Load())
	}
	if verifiedRequests.Load() < 3 {
		t.Fatalf("expected downlink + failed uplink + retried uplink all signed, got %d verified", verifiedRequests.Load())
	}
}

func TestProfileRequestFormFieldsBodySHA256AndUnsetRelayPlaceholder(t *testing.T) {
	keys, ep := testCarrierKeys(t)

	profile := traffic.TrafficProfile{
		ID:   "form-body-sha256-relay",
		Name: "Form Body SHA256 Relay",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/x-www-form-urlencoded",
			Headers: map[string]string{
				"X-Body-Hash": "sha256={{body_sha256}}",
				"X-Opt-Relay": "{{relay.optional_key}}",
			},
			Carrier: traffic.CarrierSpec{
				Type:        traffic.CarrierFormField,
				FieldName:   "payload",
				ExtraFields: map[string]string{"action": "submit"},
			},
			Encoding: traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/octet-stream",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierRawBody},
			Encoding:    traffic.EncodingRaw,
		},
	}
	profile, err := profile.WithHash()
	if err != nil {
		t.Fatalf("profile.WithHash: %v", err)
	}

	var (
		gotBodyHash string
		wantHash    string
		gotOptRelay string
		gotFormCSRF string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(rawBody)
		wantHash = "sha256=" + hex.EncodeToString(sum[:])
		gotBodyHash = r.Header.Get("X-Body-Hash")
		gotOptRelay = r.Header.Get("X-Opt-Relay")

		r.Body = io.NopCloser(bytes.NewReader(rawBody))
		_ = r.ParseForm()
		gotFormCSRF = r.FormValue("_csrf")
		wire, err := traffic.DecodePayload([]byte(r.FormValue("payload")), traffic.EncodingBase64URL)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		respWire, err := echoTestUnaryFrame(keys, wire)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	// Relay pipeline injects FormFields only (Placeholders left empty).
	formPipe := relay.PipelineSpec{
		ID:          "form-fields-only",
		Name:        "Form Fields Only",
		Concurrency: relay.ConcurrencyIndependent,
		PreRequest: []relay.StepSpec{
			{
				ID:   "inject_form",
				Type: relay.StepSetRequest,
				SetRequest: &relay.SetRequestStepSpec{
					FormFields: map[string]string{"_csrf": "form-tok-99"},
				},
			},
		},
	}

	c, err := NewUnaryHTTPCarrier(EndpointConfig{
		Endpoint:       srv.URL + "/submit",
		Keys:           keys,
		EndpointID:     ep,
		TrafficProfile: &profile,
		RelayPipeline:  &formPipe,
	})
	if err != nil {
		t.Fatalf("NewUnaryHTTPCarrier: %v", err)
	}
	defer c.CloseIdleConnections()

	respWire, err := c.Exchange(context.Background(), packTestUnaryFrame(t, keys, ep, []byte("form-check")))
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	_, plain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
		ExpectResponse:     true,
		NowUnix:            uint32(time.Now().Unix()),
		SkipTimestampCheck: true,
	})
	if err != nil || string(plain) != "ack:form-check" {
		t.Fatalf("unexpected response: plain=%q err=%v", plain, err)
	}
	if gotFormCSRF != "form-tok-99" {
		t.Fatalf("got form _csrf=%q, want form-tok-99", gotFormCSRF)
	}
	if gotBodyHash != wantHash {
		t.Fatalf("X-Body-Hash mismatch after FormFields merge: got %q, want %q", gotBodyHash, wantHash)
	}
	if gotOptRelay != "" {
		t.Fatalf("unset {{relay.*}} with active relay should expand to empty string, got %q", gotOptRelay)
	}
}
