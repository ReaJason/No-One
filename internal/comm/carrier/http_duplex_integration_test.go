package carrier

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

type profileDuplexTestBackend struct {
	profile          traffic.TrafficProfile
	channels         sync.Map
	upStatus         int
	rejectAuth       bool
	jsonBody         bool
	upStatusHook     func(map[string]any) int
	payload          []byte
	upDelay          time.Duration
	downlinkHold     chan struct{}
	requestHook      func(*http.Request)
	onUplinkBatch    func(int)
	expandRecvWindow int
}

func decodeProfileTestRequest(r *http.Request, profile traffic.TrafficProfile) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(profile.MaxEncodedRequestBytes())+1))
	if err != nil {
		return nil, err
	}
	payload := body
	if profile.Request.Carrier.Type == traffic.CarrierTemplate {
		start := bytes.Index(body, []byte(profile.Request.Carrier.LeftAnchor))
		if start < 0 {
			return nil, errors.New("missing request template prefix")
		}
		start += len(profile.Request.Carrier.LeftAnchor)
		end := bytes.Index(body[start:], []byte(profile.Request.Carrier.RightAnchor))
		if end < 0 {
			return nil, errors.New("missing request template suffix")
		}
		payload = body[start : start+end]
	}
	return traffic.DecodePayload(payload, profile.Request.Encoding)
}

func encodeProfileTestResponse(profile traffic.TrafficProfile, wire []byte) []byte {
	encoded, _ := traffic.EncodePayload(wire, profile.Response.Encoding)
	if profile.Response.Carrier.Type == traffic.CarrierTemplate {
		return []byte(profile.Response.Carrier.LeftAnchor + string(encoded) + profile.Response.Carrier.RightAnchor)
	}
	return encoded
}

func newProfileDuplexTestBackend(t *testing.T, keys envelope.DerivedKeys, endpointID [envelope.EndpointIDSize]byte, profile traffic.TrafficProfile, configure func(*profileDuplexTestBackend)) *httptest.Server {
	t.Helper()
	backend := &profileDuplexTestBackend{profile: profile}
	if configure != nil {
		configure(backend)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if backend.requestHook != nil {
			backend.requestHook(r)
		}
		if backend.jsonBody {
			body, _ := io.ReadAll(r.Body)
			if !json.Valid(body) {
				t.Errorf("request body is not valid JSON: %q", body)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		wire, err := decodeProfileTestRequest(r, profile)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil && !backend.rejectAuth {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		control, err := ntlv.DecodeMap(plain)
		if backend.upStatusHook != nil {
			if status := backend.upStatusHook(control); status != 0 {
				w.Header().Set("Content-Length", "0")
				w.WriteHeader(status)
				return
			}
		}
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		op, _ := ntlv.GetString(control, "op")
		channel, _ := ntlv.GetString(control, "channel")
		if op == "duplex_up" {
			if backend.upStatus != 0 {
				w.Header().Set("Content-Length", "0")
				w.WriteHeader(backend.upStatus)
				return
			}
			backend.handleUplink(w, r, keys, endpointID, header, control, channel)
			return
		}
		if op != "duplex_down" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		backend.handleDownlink(w, r, keys, endpointID, channel)
		if backend.upStatus != 0 {
			return
		}
	}))
}

func (b *profileDuplexTestBackend) handleUplink(w http.ResponseWriter, r *http.Request, keys envelope.DerivedKeys, endpointID [envelope.EndpointIDSize]byte, request envelope.Header, control map[string]any, channel string) {
	if b.upDelay > 0 {
		time.Sleep(b.upDelay)
	}
	if b.upStatus != 0 {
		w.WriteHeader(b.upStatus)
		return
	}
	registered, ok := b.channels.Load(channel)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	upstream, ok := registered.(chan []byte)
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	frames, ok := control["frames"].([]any)
	if !ok || len(frames) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if b.onUplinkBatch != nil {
		b.onUplinkBatch(len(frames))
	}
	for _, value := range frames {
		frame, valid := value.([]byte)
		if !valid {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		upstream <- frame
	}
	plain, _ := ntlv.EncodeMap(map[string]any{"status": "ok"})
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	ack, _ := envelope.PackFrame(keys, envelope.Header{Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagResponse | envelope.FlagDuplex, EndpointID: endpointID, Nonce: nonce, TraceID: request.TraceID}, plain)
	w.Header().Set("Content-Type", b.profile.Response.ContentType)
	for key, value := range b.profile.Response.Headers {
		w.Header().Set(key, value)
	}
	w.WriteHeader(b.profile.Response.StatusCode)
	_, _ = w.Write(encodeProfileTestResponse(b.profile, ack))
}

func (b *profileDuplexTestBackend) handleDownlink(w http.ResponseWriter, r *http.Request, keys envelope.DerivedKeys, endpointID [envelope.EndpointIDSize]byte, channel string) {
	upstream := make(chan []byte, 256)
	b.channels.Store(channel, upstream)
	defer b.channels.Delete(channel)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	for key, value := range b.profile.Response.Headers {
		switch strings.ToLower(key) {
		case "content-type", "content-length", "transfer-encoding", "cache-control", "connection":
		default:
			w.Header().Set(key, value)
		}
	}
	w.WriteHeader(b.profile.Response.StatusCode)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	transport := &serverDuplexTransport{upCh: upstream, w: w, flusher: flusher, done: make(chan struct{}), profile: b.profile}
	session, err := mux.NewSession(transport, mux.Config{Role: mux.RoleServer, Keys: keys, EndpointID: endpointID})
	if err != nil {
		return
	}
	stream, err := session.AcceptStream(r.Context())
	if err == nil {
		if b.expandRecvWindow > 0 {
			stream.ExpandReceiveWindow(b.expandRecvWindow)
		}
		if b.payload != nil {
			_, _ = stream.Write(b.payload)
		} else {
			data, _ := io.ReadAll(stream)
			if stream.Target() == "test.sink" {
				_, _ = fmt.Fprintf(stream, "received:%d", len(data))
			} else {
				_, _ = stream.Write(append([]byte("duplex-echo:"), data...))
			}
		}
		_ = stream.Close()
		if b.downlinkHold != nil {
			<-b.downlinkHold
		} else {
			time.Sleep(100 * time.Millisecond)
		}
	}
	<-r.Context().Done()
	close(transport.done)
	_ = session.Close()
}

func (s *serverDuplexTransport) writeSSE(wire []byte) error {
	payload := []byte(base64.RawURLEncoding.EncodeToString(wire))
	if s.profile.Response.Carrier.Type == traffic.CarrierTemplate || (s.profile.Response.Carrier.Type == traffic.CarrierRawBody && s.profile.Response.Encoding != traffic.EncodingRaw) {
		payload = encodeProfileTestResponse(s.profile, wire)
	}
	for line := range strings.SplitSeq(strings.ReplaceAll(string(payload), "\r\n", "\n"), "\n") {
		if _, err := fmt.Fprintf(s.w, "data: %s\n", line); err != nil {
			return err
		}
	}
	_, err := io.WriteString(s.w, "\n")
	return err
}

func TestHTTPDuplexJSONTrafficProfileEndToEnd(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := builtinTrafficProfileForTest(t, "nnep-json-api-v1")
	profile.Request.Headers = map[string]string{"X-Api-Channel": "sync"}
	profile.Request.QueryParams = map[string]string{"tenant": "lab"}
	profile.Request.Cookies = map[string]string{"locale": "zh-CN"}
	profile.Response.Headers = map[string]string{"X-Api-Result": "accepted"}
	var err error
	var carrier *HTTPDuplexCarrier
	profile, err = profile.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var requests []*http.Request
	backend := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(backend *profileDuplexTestBackend) {
		backend.jsonBody = true
		backend.requestHook = func(r *http.Request) {
			mu.Lock()
			requests = append(requests, r.Clone(context.Background()))
			mu.Unlock()
			if r.Header.Get("X-Api-Channel") != "sync" || r.Header.Get("X-Site-Extra") != "configured" || r.URL.Query().Get("tenant") != "lab" || r.URL.Query().Get("region") != "test" {
				t.Errorf("profile request metadata was not merged")
			}
			cookie, err := r.Cookie("locale")
			if err != nil || cookie.Value != "zh-CN" {
				t.Errorf("profile cookie missing: %v", err)
			}
		}
	})
	defer backend.Close()
	carrier, err = NewHTTPDuplexCarrier(EndpointConfig{Endpoint: backend.URL, TrafficProfile: &profile, CustomHeaders: map[string]string{"X-Site-Extra": "configured"}, CustomQueryParams: map[string]string{"region": "test"}, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	transport, err := carrier.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	session, err := mux.NewSession(transport, mux.Config{Role: mux.RoleClient, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stream, err := session.OpenStream(context.Background(), "test.echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = stream.Write([]byte("json-profile"))
	_ = stream.CloseWrite()
	response, err := io.ReadAll(stream)
	if err != nil || string(response) != "duplex-echo:json-profile" {
		t.Fatalf("response=%q err=%v", response, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) < 2 {
		t.Fatalf("request count=%d, want downlink and uplink", len(requests))
	}
	for _, request := range requests {
		for name := range request.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-nnep-") {
				t.Errorf("unexpected protocol header %s", name)
			}
		}
		if request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content type=%q", request.Header.Get("Content-Type"))
		}
	}
}

func TestHTTPDuplexSSEEventParsingAndBounds(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := builtinTrafficProfileForTest(t, "nnep-json-api-v1")
	profile.Response.Carrier.Template = "{\"meta\":\n{\"status\":\"ok\"},\"data\":\"{{payload}}\"\n}"
	profile.Response.Carrier.LeftAnchor = "\"data\":\""
	profile.Response.Carrier.RightAnchor = "\"\n}"
	var err error
	profile, err = profile.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	backend := newProfileDuplexTestBackend(t, keys, endpointID, profile, nil)
	defer backend.Close()
	carrier, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: backend.URL, TrafficProfile: &profile, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	transport, err := carrier.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	session, err := mux.NewSession(transport, mux.Config{Role: mux.RoleClient, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stream, err := session.OpenStream(context.Background(), "test.echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = stream.Write([]byte("multiline-template"))
	_ = stream.CloseWrite()
	data, err := io.ReadAll(stream)
	if err != nil || string(data) != "duplex-echo:multiline-template" {
		t.Fatalf("response=%q err=%v", data, err)
	}
}

func TestHTTPDuplexRejectsOversizedSSEEvent(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader(":" + strings.Repeat("x", duplexMaxSSEEventBytes+1) + "\n\n"))
	var data bytes.Buffer
	_, err := readSSEDataLine(reader, &data)
	var transportErr *TransportError
	if !errors.As(err, &transportErr) || transportErr.Code != ErrCodeProtocolError {
		t.Fatalf("expected bounded SSE event error, got %v", err)
	}
}

func TestHTTPDuplexSSECommentsEmptyEventsAndLineEndings(t *testing.T) {
	for _, lineEnding := range []string{"\n", "\r\n", "\r"} {
		t.Run(fmt.Sprintf("line-ending-%q", lineEnding), func(t *testing.T) {
			reader := bufio.NewReader(strings.NewReader(":keepalive" + lineEnding + lineEnding + "data: first" + lineEnding + "data: second" + lineEnding + lineEnding))
			var data bytes.Buffer
			complete, err := readSSEDataLine(reader, &data)
			if err != nil || complete || data.Len() != 0 {
				t.Fatalf("comment parsing: complete=%v data=%q err=%v", complete, data.String(), err)
			}
			complete, err = readSSEDataLine(reader, &data)
			for err == nil && !complete {
				complete, err = readSSEDataLine(reader, &data)
			}
			if err != nil || !complete || data.String() != "first\nsecond" {
				t.Fatalf("event parsing: complete=%v data=%q err=%v", complete, data.String(), err)
			}
		})
	}
}

func TestHTTPDuplexDefersNonBodyBatchOverflow(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := builtinTrafficProfileForTest(t, "nnep-get-header-v1")
	var requestCount atomic.Int32
	var receivedMu sync.Mutex
	var received [][]byte
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		encoded := r.Header.Get(profile.Request.Carrier.FieldName)
		wire, err := traffic.DecodePayload([]byte(encoded), profile.Request.Encoding)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil || header.Mode != envelope.ModeUnaryRPC || header.StreamID != 0 || header.Flags != envelope.FlagDuplex {
			t.Errorf("invalid duplex control frame: header=%+v err=%v", header, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		control, err := ntlv.DecodeMap(plain)
		op, _ := ntlv.GetString(control, "op")
		channel, _ := ntlv.GetString(control, "channel")
		frames, valid := control["frames"].([]any)
		if err != nil || op != "duplex_up" || channel != "0123456789abcdef0123456789abcdef" || !valid || len(frames) != 1 {
			t.Errorf("invalid duplex_up control: op=%q channel=%q frames=%v err=%v", op, channel, frames, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		frame, valid := frames[0].([]byte)
		if !valid {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		receivedMu.Lock()
		received = append(received, append([]byte(nil), frame...))
		receivedMu.Unlock()
		plain, _ = ntlv.EncodeMap(map[string]any{"status": "ok"})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		ack, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagResponse | envelope.FlagDuplex,
			EndpointID: endpointID, Nonce: nonce, TraceID: header.TraceID,
		}, plain)
		w.Header().Set(profile.Response.Carrier.FieldName, base64.RawURLEncoding.EncodeToString(ack))
		w.Header().Set("Content-Type", profile.Response.ContentType)
		w.WriteHeader(profile.Response.StatusCode)
	}))
	defer backend.Close()
	transport := &httpDuplexTransport{
		cfg:        EndpointConfig{Endpoint: backend.URL, Keys: keys, EndpointID: endpointID},
		profile:    profile,
		upClient:   &http.Client{Timeout: time.Second},
		channelID:  "0123456789abcdef0123456789abcdef",
		upCh:       make(chan uplinkItem, 2),
		doneCh:     make(chan struct{}),
		downCancel: func() {},
	}
	first := uplinkItem{wire: bytes.Repeat([]byte{1}, duplexNonBodyBatchMax-5), errCh: make(chan error, 1)}
	second := uplinkItem{wire: []byte("next"), errCh: make(chan error, 1)}
	transport.upCh <- first
	transport.upCh <- second
	transport.wg.Add(1)
	go transport.uplinkLoop()
	defer transport.Close()
	for index, item := range []uplinkItem{first, second} {
		select {
		case err := <-item.errCh:
			if err != nil {
				t.Fatalf("uplink %d failed: %v", index, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("uplink %d did not finish", index)
		}
	}
	if requestCount.Load() != 2 {
		t.Fatalf("uplink HTTP request count=%d, want 2", requestCount.Load())
	}
	receivedMu.Lock()
	defer receivedMu.Unlock()
	if len(received) != 2 {
		t.Fatalf("received uplink frame count=%d, want 2", len(received))
	}
	if !bytes.Equal(received[0], first.wire) || !bytes.Equal(received[1], second.wire) {
		t.Fatalf("uplink order or payloads differ: lengths=%d,%d", len(received[0]), len(received[1]))
	}
}

func TestHTTPDuplexValidatesAuthenticatedUplinkAck(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	var wrongTraceID [envelope.TraceIDSize]byte
	copy(wrongTraceID[:], "different-trace!")
	for _, testCase := range []struct {
		name      string
		mutate    func(*envelope.Header, map[string]any)
		wantError bool
	}{
		{name: "accepted"},
		{name: "wrong_trace", mutate: func(header *envelope.Header, _ map[string]any) { header.TraceID = wrongTraceID }, wantError: true},
		{name: "missing_duplex_flag", mutate: func(header *envelope.Header, _ map[string]any) { header.Flags = envelope.FlagResponse }, wantError: true},
		{name: "wrong_mode", mutate: func(header *envelope.Header, _ map[string]any) { header.Mode = envelope.ModeHandshake }, wantError: true},
		{name: "wrong_stream", mutate: func(header *envelope.Header, _ map[string]any) { header.StreamID = 1 }, wantError: true},
		{name: "rejected_status", mutate: func(_ *envelope.Header, payload map[string]any) { payload["status"] = "rejected" }, wantError: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				wire, err := io.ReadAll(io.LimitReader(r.Body, envelope.MaxFramePayloadBytes+envelope.HeaderSize))
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				header, _, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
				if err != nil || header.Mode != envelope.ModeUnaryRPC || header.StreamID != 0 || header.Flags != envelope.FlagDuplex {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				payload := map[string]any{"status": "ok"}
				ackHeader := envelope.Header{
					Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagResponse | envelope.FlagDuplex,
					EndpointID: endpointID, TraceID: header.TraceID,
				}
				if testCase.mutate != nil {
					testCase.mutate(&ackHeader, payload)
				}
				ackHeader.Nonce, err = envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
				if err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				plain, err := ntlv.EncodeMap(payload)
				if err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				ack, err := envelope.PackFrame(keys, ackHeader, plain)
				if err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(ack)
			}))
			defer backend.Close()
			transport := &httpDuplexTransport{
				cfg:     EndpointConfig{Endpoint: backend.URL, Keys: keys, EndpointID: endpointID},
				profile: traffic.DefaultTrafficProfile(), upClient: backend.Client(),
				channelID: "0123456789abcdef0123456789abcdef",
			}
			err := transport.postBatch([]uplinkItem{{wire: []byte("inner-frame")}})
			if testCase.wantError && err == nil {
				t.Fatal("expected invalid acknowledgement rejection")
			}
			if !testCase.wantError && err != nil {
				t.Fatalf("valid acknowledgement rejected: %v", err)
			}
		})
	}
}

func TestHTTPDuplexNonBodyBatchLimit(t *testing.T) {
	profile := builtinTrafficProfileForTest(t, "nnep-get-header-v1")
	transport := &httpDuplexTransport{profile: profile}
	if got := transport.batchLimit(); got != duplexNonBodyBatchMax {
		t.Fatalf("non-body batch limit=%d, want %d", got, duplexNonBodyBatchMax)
	}
	profile.Request.Carrier.Type = traffic.CarrierRawBody
	profile.Request.Encoding = traffic.EncodingRaw
	transport.profile = profile
	if got := transport.batchLimit(); got != duplexBatchMaxBytes {
		t.Fatalf("body batch limit=%d, want %d", got, duplexBatchMaxBytes)
	}
}
func TestHTTPDuplexRejectsNonSSESuccessfulResponse(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	}))
	defer backend.Close()
	carrier, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: backend.URL, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	transport, err := carrier.Dial(context.Background())
	if transport != nil {
		_ = transport.Close()
	}
	var transportErr *TransportError
	if !errors.As(err, &transportErr) || transportErr.Code != ErrCodeUpgradeRejected {
		t.Fatalf("expected rejected non-SSE response, got %v", err)
	}
}

func TestHTTPDuplexSSESkipsFilteredResponseHeaders(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := builtinTrafficProfileForTest(t, "nnep-json-api-v1")
	profile.Response.Headers = map[string]string{
		"X-Api-Result":  "accepted",
		"Cache-Control": "private",
		"Connection":    "keep-alive",
	}
	var err error
	profile, err = profile.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	backend := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.jsonBody = true
	})
	defer backend.Close()
	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:       backend.URL,
		TrafficProfile: &profile,
		Keys:           keys,
		EndpointID:     endpointID,
	})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	sess, err := mux.NewSession(tr, mux.Config{Role: mux.RoleClient, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	st, err := sess.OpenStream(context.Background(), "test.echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write([]byte("filtered-headers-sse")); err != nil {
		t.Fatal(err)
	}
	_ = st.CloseWrite()
	got, err := io.ReadAll(st)
	if err != nil || string(got) != "duplex-echo:filtered-headers-sse" {
		t.Fatalf("SSE with filtered Cache-Control/Connection failed: got=%q err=%v", got, err)
	}
}

func TestHTTPDuplexWriteFrameCanceledBeforeSendNotDispatched(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var mu sync.Mutex
	var received [][]byte
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		control, err := ntlv.DecodeMap(plain)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		frames, _ := control["frames"].([]any)
		isFirst := false
		mu.Lock()
		for _, item := range frames {
			frame, ok := item.([]byte)
			if !ok {
				mu.Unlock()
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			received = append(received, append([]byte(nil), frame...))
			if string(frame) == "first-frame" {
				isFirst = true
			}
		}
		mu.Unlock()
		if isFirst {
			close(firstEntered)
			<-releaseFirst
		}
		ackPlain, _ := ntlv.EncodeMap(map[string]any{"status": "ok"})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		ack, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagResponse | envelope.FlagDuplex,
			EndpointID: endpointID, Nonce: nonce, TraceID: header.TraceID,
		}, ackPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(ack)
	}))
	defer backend.Close()
	upCtx, upCancel := context.WithCancel(context.Background())
	tr := &httpDuplexTransport{
		cfg:        EndpointConfig{Endpoint: backend.URL, Keys: keys, EndpointID: endpointID},
		profile:    traffic.DefaultTrafficProfile(),
		upClient:   backend.Client(),
		channelID:  "0123456789abcdef0123456789abcdef",
		upCtx:      upCtx,
		upCancel:   upCancel,
		downCancel: func() {},
		upCh:       make(chan uplinkItem, 8),
		doneCh:     make(chan struct{}),
	}
	tr.wg.Add(1)
	go tr.uplinkLoop()
	defer tr.Close()

	firstErrCh := make(chan error, 1)
	go func() {
		firstErrCh <- tr.WriteFrame(context.Background(), []byte("first-frame"))
	}()
	<-firstEntered

	// Queue a second frame while first is in-flight, then cancel its context before first finishes.
	cancelCtx, cancelSecond := context.WithCancel(context.Background())
	secondErrCh := make(chan error, 1)
	go func() {
		secondErrCh <- tr.WriteFrame(cancelCtx, []byte("canceled-frame"))
	}()
	// Wait briefly until second frame is queued in upCh, then cancel it.
	deadline := time.Now().Add(time.Second)
	for len(tr.upCh) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancelSecond()
	if err := <-secondErrCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for queued frame, got %v", err)
	}
	// Pre-canceled WriteFrame must also fail immediately without queueing.
	preCanceled, cancelPre := context.WithCancel(context.Background())
	cancelPre()
	if err := tr.WriteFrame(preCanceled, []byte("pre-canceled-frame")); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for pre-canceled frame, got %v", err)
	}

	close(releaseFirst)
	if err := <-firstErrCh; err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if err := tr.WriteFrame(context.Background(), []byte("third-frame")); err != nil {
		t.Fatalf("third frame failed after canceled frame: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, frame := range received {
		if string(frame) == "canceled-frame" || string(frame) == "pre-canceled-frame" {
			t.Fatalf("canceled frame %q was dispatched to backend", string(frame))
		}
	}
	if len(received) != 2 || string(received[0]) != "first-frame" || string(received[1]) != "third-frame" {
		t.Fatalf("unexpected received frames: %q", received)
	}
}

func TestHTTPDuplexCloseInterruptsStalledAck(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	stalled := make(chan struct{})
	reqCanceled := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		close(stalled)
		<-r.Context().Done()
		close(reqCanceled)
	}))
	defer backend.Close()
	defer backend.CloseClientConnections()
	upCtx, upCancel := context.WithCancel(context.Background())
	tr := &httpDuplexTransport{
		cfg:        EndpointConfig{Endpoint: backend.URL, Keys: keys, EndpointID: endpointID},
		profile:    traffic.DefaultTrafficProfile(),
		upClient:   &http.Client{Timeout: 30 * time.Second},
		channelID:  "0123456789abcdef0123456789abcdef",
		upCtx:      upCtx,
		upCancel:   upCancel,
		downCancel: func() {},
		upCh:       make(chan uplinkItem, 4),
		doneCh:     make(chan struct{}),
	}
	tr.wg.Add(1)
	go tr.uplinkLoop()

	writeErrCh := make(chan error, 1)
	go func() {
		writeErrCh <- tr.WriteFrame(context.Background(), []byte("stalled-frame"))
	}()
	<-stalled

	start := time.Now()
	closeDone := make(chan error, 1)
	go func() {
		closeDone <- tr.Close()
	}()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Close took %v waiting on stalled ACK", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close deadlocked waiting for stalled uplink ACK")
	}
	select {
	case <-reqCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("backend did not observe canceled uplink request on Close")
	}
	if err := <-writeErrCh; err == nil {
		t.Fatal("expected WriteFrame to fail when transport closes")
	}
}

func TestHTTPDuplexMuxSessionCoalescesUplinkBatches(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()
	var batchMu sync.Mutex
	var batchSizes []int
	downlinkHold := make(chan struct{})

	backend := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.upDelay = 25 * time.Millisecond
		b.expandRecvWindow = mux.DefaultReceiveWindow
		b.downlinkHold = downlinkHold
		b.onUplinkBatch = func(n int) {
			batchMu.Lock()
			batchSizes = append(batchSizes, n)
			batchMu.Unlock()
		}
	})
	defer backend.Close()
	defer close(downlinkHold)

	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:       backend.URL,
		TrafficProfile: &profile,
		Keys:           keys,
		EndpointID:     endpointID,
	})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	sess, err := mux.NewSession(tr, mux.Config{Role: mux.RoleClient, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := sess.OpenStream(ctx, "test.sink", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	// Send 2 MiB (8 x 256 KiB frames). With writeMu decoupled and 800 KiB batching,
	// multiple full 256 KiB frames must coalesce into single duplex_up HTTP POSTs.
	payload := bytes.Repeat([]byte("0123456789abcdef"), 128*1024)
	if _, err := st.Write(payload); err != nil {
		t.Fatalf("Write 2MiB: %v", err)
	}
	if err := st.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	ack, err := io.ReadAll(st)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(ack) != fmt.Sprintf("received:%d", len(payload)) {
		t.Fatalf("unexpected sink ack %q", ack)
	}

	batchMu.Lock()
	defer batchMu.Unlock()
	maxBatch := 0
	totalFrames := 0
	for _, n := range batchSizes {
		totalFrames += n
		if n > maxBatch {
			maxBatch = n
		}
	}
	if maxBatch < 2 {
		t.Fatalf("expected uplink batch coalescing (>=2 frames/POST), got batches=%v", batchSizes)
	}
	if len(batchSizes) >= totalFrames {
		t.Fatalf("expected fewer POSTs than frames, posts=%d frames=%d batches=%v", len(batchSizes), totalFrames, batchSizes)
	}
}

func TestHTTPDuplexMuxKeepaliveAndCloseWaitForAck(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()
	var failUplink atomic.Bool
	backend := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.upStatusHook = func(control map[string]any) int {
			op, _ := ntlv.GetString(control, "op")
			if op == "duplex_up" && failUplink.Load() {
				return http.StatusInternalServerError
			}
			return 0
		}
	})
	defer backend.Close()

	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:       backend.URL,
		TrafficProfile: &profile,
		Keys:           keys,
		EndpointID:     endpointID,
	})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	sess, err := mux.NewSession(tr, mux.Config{Role: mux.RoleClient, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	failUplink.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sess.SendKeepalive(ctx); err == nil {
		t.Fatal("expected SendKeepalive to synchronously fail when duplex_up returns HTTP 500")
	}
}
