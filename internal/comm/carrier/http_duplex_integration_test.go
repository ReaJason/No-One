package carrier

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

type profileDuplexTestBackend struct {
	profile              traffic.TrafficProfile
	channels             sync.Map
	upStatus             int
	jsonBody             bool
	payload              []byte
	upDelay              time.Duration
	downlinkHold         chan struct{}
	requestHook          func(*http.Request)
	onUplinkBatch        func(int)
	onUplinkBatchSeq     func(uint64)
	onBinaryUplink       func()
	missingChannelStatus int
	expandRecvWindow     int
}

type serverDuplexChannel struct {
	w         io.Writer
	flusher   http.Flusher
	detached  bool
	profile   traffic.TrafficProfile
	rawBinary bool
	codec     *envelope.SessionCodec
	inCh      chan []byte
	pending   []byte
	done      chan struct{}
	closeOnce sync.Once
	writeMu   sync.Mutex

	reorderMu  sync.Mutex
	nextSeq    uint64
	reorderBuf map[uint64][]byte
	onBatch    func(int)
}

func newServerDuplexChannel(w io.Writer, flusher http.Flusher, profile traffic.TrafficProfile, rawBinary bool, codec *envelope.SessionCodec, onBatch func(int)) *serverDuplexChannel {
	return &serverDuplexChannel{
		w:          w,
		flusher:    flusher,
		profile:    profile,
		rawBinary:  rawBinary,
		codec:      codec,
		inCh:       make(chan []byte, 512),
		done:       make(chan struct{}),
		reorderBuf: make(map[uint64][]byte),
		onBatch:    onBatch,
	}
}

func (c *serverDuplexChannel) pushBatch(batchSeq uint64, raw []byte) error {
	if len(raw) > 0 && len(raw) < envelope.SessionMinFrameSize {
		return errors.New("truncated 25B session frame")
	}
	c.reorderMu.Lock()
	defer c.reorderMu.Unlock()
	if batchSeq < c.nextSeq {
		return nil
	}
	if batchSeq >= c.nextSeq+24 {
		return errors.New("reorder overflow")
	}
	if _, dup := c.reorderBuf[batchSeq]; dup {
		return nil
	}
	c.reorderBuf[batchSeq] = append([]byte(nil), raw...)
	for {
		ready, ok := c.reorderBuf[c.nextSeq]
		if !ok {
			break
		}
		delete(c.reorderBuf, c.nextSeq)
		c.nextSeq++
		if len(ready) == 0 {
			continue
		}
		select {
		case c.inCh <- ready:
		case <-c.done:
			return nil
		}
	}
	return nil
}

func (c *serverDuplexChannel) ReadFrame(ctx context.Context) ([]byte, error) {
	for {
		if len(c.pending) >= envelope.SessionHeaderSize {
			hdr, err := c.codec.PeekRecvHeader(c.pending[:envelope.SessionHeaderSize])
			if err != nil {
				return nil, err
			}
			fl := envelope.SessionMinFrameSize + int(hdr.PayloadLen)
			if len(c.pending) >= fl {
				frame := append([]byte(nil), c.pending[:fl]...)
				c.pending = c.pending[fl:]
				return frame, nil
			}
		}
		select {
		case batch := <-c.inCh:
			if c.onBatch != nil && len(batch) > 0 {
				// Count frames in batch once we observe a batch arrival with >1 frames:
				// conservatively notify >=2 if batch exceeds 1 small frame or count exact on read.
				// Track exact batch frame count by peeking when pending is empty below.
				c.pending = append(c.pending, batch...)
				if len(c.pending) == len(batch) {
					// Record batch size in bytes / estimated frames via frameCount helper on drain.
					if hdr, err := c.codec.PeekRecvHeader(c.pending[:envelope.SessionHeaderSize]); err == nil {
						firstLen := envelope.SessionMinFrameSize + int(hdr.PayloadLen)
						if len(batch) > firstLen {
							c.onBatch(2)
						} else {
							c.onBatch(1)
						}
					}
				}
			} else {
				c.pending = append(c.pending, batch...)
			}
		case <-c.done:
			return nil, io.EOF
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *serverDuplexChannel) WriteFrame(ctx context.Context, wire []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.detached {
		return io.ErrClosedPipe
	}
	select {
	case <-c.done:
		return io.ErrClosedPipe
	default:
	}
	if c.rawBinary {
		if _, err := c.w.Write(wire); err != nil {
			return err
		}
	} else {
		payload := []byte(base64.RawURLEncoding.EncodeToString(wire))
		if c.profile.Response.Carrier.Type == traffic.CarrierTemplate || (c.profile.Response.Carrier.Type == traffic.CarrierRawBody && c.profile.Response.Encoding != traffic.EncodingRaw) {
			payload = encodeProfileTestResponse(c.profile, wire)
		}
		for line := range strings.SplitSeq(strings.ReplaceAll(string(payload), "\r\n", "\n"), "\n") {
			if _, err := fmt.Fprintf(c.w, "data: %s\n", line); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(c.w, "\n"); err != nil {
			return err
		}
	}
	if c.flusher != nil {
		c.flusher.Flush()
	}
	return nil
}

func (c *serverDuplexChannel) Close() error {
	c.closeOnce.Do(func() { close(c.done) })
	return nil
}

func (c *serverDuplexChannel) detachWriter() {
	c.writeMu.Lock()
	c.detached = true
	c.w = nil
	c.flusher = nil
	c.writeMu.Unlock()
}

func decodeProfileTestRequest(r *http.Request, profile traffic.TrafficProfile) ([]byte, error) {
	if profile.Request.Carrier.Type == traffic.CarrierHeader {
		val := r.Header.Get(profile.Request.Carrier.FieldName)
		if val == "" {
			return nil, errors.New("missing request header carrier")
		}
		raw := []byte(val)
		if profile.Request.Carrier.LeftAnchor != "" {
			start := bytes.Index(raw, []byte(profile.Request.Carrier.LeftAnchor))
			if start < 0 {
				return nil, errors.New("missing request header prefix")
			}
			raw = raw[start+len(profile.Request.Carrier.LeftAnchor):]
		}
		if profile.Request.Carrier.RightAnchor != "" {
			end := bytes.Index(raw, []byte(profile.Request.Carrier.RightAnchor))
			if end < 0 {
				return nil, errors.New("missing request header suffix")
			}
			raw = raw[:end]
		}
		return traffic.DecodePayload(raw, profile.Request.Encoding)
	}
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

		// Opaque binary uplink route: [52B opaque uplink header][25B+ opaque session frames...]
		if chID, batchSeq, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, wire); upErr == nil {
			if backend.onBinaryUplink != nil {
				backend.onBinaryUplink()
			}
			if backend.upDelay > 0 {
				time.Sleep(backend.upDelay)
			}
			if backend.upStatus != 0 {
				w.WriteHeader(backend.upStatus)
				return
			}
			channelHex := hex.EncodeToString(chID[:])
			if backend.onUplinkBatchSeq != nil {
				backend.onUplinkBatchSeq(batchSeq)
			}
			val, ok := backend.channels.Load(channelHex)
			if !ok {
				status := backend.missingChannelStatus
				if status == 0 {
					status = http.StatusNotFound
				}
				w.WriteHeader(status)
				return
			}
			ch, ok := val.(*serverDuplexChannel)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if batchSeq == duplexCloseBatchSeq {
				_ = ch.Close()
				backend.channels.Delete(channelHex)
				w.WriteHeader(profile.Response.StatusCode)
				return
			}
			pErr := ch.pushBatch(batchSeq, wire[envelope.DuplexUplinkHeaderSize:])
			if pErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(profile.Response.StatusCode)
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
		op, _ := ntlv.GetString(control, "op")
		if op != "duplex_open" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		channelHex, _ := ntlv.GetString(control, "channel")
		rawSuites, _ := ntlv.GetBytes(control, "suites")
		clientSaltBytes, _ := ntlv.GetBytes(control, "client_salt")
		rawBinary, _ := ntlv.GetBool(control, "raw_binary")

		var cSalt, sSalt [envelope.SessionSaltSize]byte
		copy(cSalt[:], clientSaltBytes)
		_, _ = rand.Read(sSalt[:])
		suite := envelope.CipherSuite(rawSuites[0])
		sk, err := envelope.DeriveSessionKeys(keys.PRK, suite, cSalt, sSalt)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		codec, err := envelope.NewSessionCodec(sk, false)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		respPlain, _ := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{Suite: suite, ServerSalt: sSalt})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		hsRespWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: envelope.ModeHandshake, Flags: envelope.FlagResponse, CipherSuite: header.CipherSuite,
			EndpointID: endpointID, Nonce: nonce, TraceID: header.TraceID,
		}, respPlain)

		flusher, _ := w.(http.Flusher)
		ch := newServerDuplexChannel(w, flusher, profile, rawBinary, codec, backend.onUplinkBatch)
		backend.channels.Store(channelHex, ch)
		defer func() {
			_ = ch.Close()
			ch.detachWriter()
			backend.channels.Delete(channelHex)
		}()

		if rawBinary {
			w.Header().Set("Content-Type", "application/octet-stream")
		} else {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		w.Header().Set("Cache-Control", "no-store, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		for key, value := range profile.Response.Headers {
			switch strings.ToLower(key) {
			case "content-type", "content-length", "transfer-encoding", "cache-control", "connection":
			default:
				w.Header().Set(key, value)
			}
		}
		w.WriteHeader(profile.Response.StatusCode)
		if rawBinary {
			mask := envelope.DeriveDuplexInitLenMask(keys.PRK, cSalt)
			var lenHdr [4]byte
			binary.BigEndian.PutUint32(lenHdr[:], uint32(len(hsRespWire)))
			for i := range 4 {
				lenHdr[i] ^= mask[i]
			}
			_, _ = w.Write(lenHdr[:])
		}
		_ = ch.WriteFrame(r.Context(), hsRespWire)

		sess, err := mux.NewSession(ch, mux.Config{Role: mux.RoleServer, Codec: codec})
		if err != nil {
			return
		}
		defer func() {
			_ = ch.Close()
			_ = sess.Close()
			sess.Wait()
		}()
		stream, err := sess.AcceptStream(r.Context())
		if err == nil {
			if backend.expandRecvWindow > 0 {
				stream.ExpandReceiveWindow(backend.expandRecvWindow)
			}
			if backend.payload != nil {
				_, _ = stream.Write(backend.payload)
			} else {
				data, _ := io.ReadAll(stream)
				if stream.Target() == "test.sink" {
					_, _ = fmt.Fprintf(stream, "received:%d", len(data))
				} else {
					_, _ = stream.Write(append([]byte("duplex-echo:"), data...))
				}
			}
			_ = stream.CloseWrite()
			if backend.downlinkHold != nil {
				<-backend.downlinkHold
			} else {
				time.Sleep(100 * time.Millisecond)
			}
		}
		<-r.Context().Done()
	}))
}

func TestHTTPDuplexJSONTrafficProfileEndToEnd(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := builtinTrafficProfileForTest(t, "nnep-json-api-v1")
	profile.Request.Headers = map[string]string{"X-Api-Channel": "sync"}
	profile.Request.QueryParams = map[string]string{"tenant": "lab"}
	profile.Request.Cookies = map[string]string{"locale": "zh-CN"}
	profile.Response.Headers = map[string]string{"X-Api-Result": "accepted"}
	var err error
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
	c, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: backend.URL, TrafficProfile: &profile, CustomHeaders: map[string]string{"X-Site-Extra": "configured"}, CustomQueryParams: map[string]string{"region": "test"}, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sess, err := mux.NewSession(dialed.Transport, mux.Config{Role: mux.RoleClient, Codec: dialed.Codec})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	stream, err := sess.OpenStream(context.Background(), "test.echo", nil)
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
	c, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: backend.URL, TrafficProfile: &profile, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Transport.Close()
	sess, err := mux.NewSession(dialed.Transport, mux.Config{Role: mux.RoleClient, Codec: dialed.Codec})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	stream, err := sess.OpenStream(context.Background(), "test.echo", nil)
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
	if transportErr, ok := errors.AsType[*TransportError](err); !ok || transportErr.Code != ErrCodeProtocolError {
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

func TestHTTPDuplexNonBodyBatchLimitAndMaxFrameBytes(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	profile := builtinTrafficProfileForTest(t, "nnep-get-header-v1")
	c, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: "http://127.0.0.1:8080/ep", TrafficProfile: &profile, Keys: keys, EndpointID: ep})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.MaxFrameBytes(); got != duplexNonBodyBatchMax {
		t.Fatalf("non-body MaxFrameBytes=%d, want %d", got, duplexNonBodyBatchMax)
	}
	if got := c.concurrency; got != duplexNonBodyDefaultConcurrency {
		t.Fatalf("non-body default concurrency=%d, want %d", got, duplexNonBodyDefaultConcurrency)
	}

	rawProfile := traffic.DefaultTrafficProfile()
	cRaw, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: "http://127.0.0.1:8080/ep", TrafficProfile: &rawProfile, Keys: keys, EndpointID: ep})
	if err != nil {
		t.Fatal(err)
	}
	if got := cRaw.MaxFrameBytes(); got != envelope.MaxFramePayloadBytes {
		t.Fatalf("raw body MaxFrameBytes=%d, want %d", got, envelope.MaxFramePayloadBytes)
	}
	if got := cRaw.concurrency; got != duplexDefaultConcurrency {
		t.Fatalf("raw body default concurrency=%d, want %d", got, duplexDefaultConcurrency)
	}
}

func TestHTTPDuplexRejectsNonStreamSuccessfulResponse(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	}))
	defer backend.Close()
	c, err := NewHTTPDuplexCarrier(EndpointConfig{Endpoint: backend.URL, Keys: keys, EndpointID: endpointID})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if dialed != nil {
		_ = dialed.Transport.Close()
	}
	if transportErr, ok := errors.AsType[*TransportError](err); !ok || transportErr.Code != ErrCodeUpgradeRejected {
		t.Fatalf("expected rejected non-stream response, got %v", err)
	}
}

func TestHTTPDuplexMuxSessionCoalescesBinaryUplinkBatches(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()
	var batchMu sync.Mutex
	var batchSizes []int
	downlinkHold := make(chan struct{})

	backend := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.upDelay = 20 * time.Millisecond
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
		Endpoint:          backend.URL,
		TrafficProfile:    &profile,
		Keys:              keys,
		EndpointID:        endpointID,
		DuplexConcurrency: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Transport.Close()

	sess, err := mux.NewSession(dialed.Transport, mux.Config{Role: mux.RoleClient, Codec: dialed.Codec})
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
	payload := bytes.Repeat([]byte("0123456789abcdef"), 128*1024) // 2 MiB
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
		t.Fatalf("expected binary uplink batch coalescing (>=2 frames/POST), got batches=%v", batchSizes)
	}
	if len(batchSizes) >= totalFrames {
		t.Fatalf("expected fewer POSTs than frames, posts=%d frames=%d batches=%v", len(batchSizes), totalFrames, batchSizes)
	}
}

func TestHTTPDuplexMuxKeepaliveWaitForAck(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()
	var failUplink atomic.Bool
	backend := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.onBinaryUplink = func() {
			if failUplink.Load() {
				b.upStatus = http.StatusInternalServerError
			}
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
	dialed, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Transport.Close()

	sess, err := mux.NewSession(dialed.Transport, mux.Config{Role: mux.RoleClient, Codec: dialed.Codec})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	failUplink.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sess.SendKeepalive(ctx); err == nil {
		t.Fatal("expected SendKeepalive to synchronously fail when binary uplink returns HTTP 500")
	}
}

func TestHTTPDuplexSequenceWindowPreventsReorderOverflow(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := builtinTrafficProfileForTest(t, "nnep-get-header-v1")
	var delayedOnce atomic.Bool
	var maxBatchSeq atomic.Uint64
	downlinkHold := make(chan struct{})

	backend := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.downlinkHold = downlinkHold
		b.onUplinkBatchSeq = func(seq uint64) {
			for {
				prev := maxBatchSeq.Load()
				if seq <= prev || maxBatchSeq.CompareAndSwap(prev, seq) {
					break
				}
			}
			if seq == 1 && delayedOnce.CompareAndSwap(false, true) {
				time.Sleep(60 * time.Millisecond)
			}
		}
	})
	defer backend.Close()
	defer close(downlinkHold)

	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:          backend.URL,
		TrafficProfile:    &profile,
		Keys:              keys,
		EndpointID:        endpointID,
		DuplexConcurrency: duplexDefaultConcurrency,
	})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Transport.Close()

	sess, err := mux.NewSession(dialed.Transport, mux.Config{Role: mux.RoleClient, Codec: dialed.Codec})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := sess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}

	// Non-body header profile caps each uplink batch at 2 KiB, producing >64 batches for 128 KiB
	// so delaying batchSeq=1 would trigger reorder overflow without sliding sequence windowing.
	const chunkCount = 64
	const chunkSize = 2048
	expected := make([]byte, 0, chunkCount*chunkSize)
	for i := range chunkCount {
		chunk := bytes.Repeat([]byte{byte('a' + (i % 26))}, chunkSize)
		expected = append(expected, chunk...)
		if _, err := st.Write(chunk); err != nil {
			t.Fatalf("Write chunk %d: %v", i, err)
		}
	}
	if err := st.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	got, err := io.ReadAll(st)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	want := append([]byte("duplex-echo:"), expected...)
	if !bytes.Equal(got, want) {
		t.Fatalf("echo payload mismatch: got %d bytes, want %d bytes", len(got), len(want))
	}
	if maxBatchSeq.Load() < 24 {
		t.Fatalf("expected at least 24 uplink batches to exercise reorder window, got maxBatchSeq=%d", maxBatchSeq.Load())
	}
}

func TestHTTPDuplexLeastConnMultiNodeReverseProxy(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()
	downlinkHoldA := make(chan struct{})
	downlinkHoldB := make(chan struct{})

	nodeA := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.missingChannelStatus = http.StatusForbidden
		b.upDelay = 2 * time.Millisecond
		b.downlinkHold = downlinkHoldA
	})
	defer nodeA.Close()
	defer close(downlinkHoldA)

	nodeB := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.missingChannelStatus = http.StatusForbidden
		b.upDelay = 2 * time.Millisecond
		b.downlinkHold = downlinkHoldB
	})
	defer nodeB.Close()
	defer close(downlinkHoldB)

	urlA, err := url.Parse(nodeA.URL)
	if err != nil {
		t.Fatal(err)
	}
	urlB, err := url.Parse(nodeB.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyA := httputil.NewSingleHostReverseProxy(urlA)
	proxyA.FlushInterval = -1
	proxyB := httputil.NewSingleHostReverseProxy(urlB)
	proxyB.FlushInterval = -1

	var (
		activeA, activeB int64
		selectMu         sync.Mutex
		opened           bool
		tiePreferA       bool
	)
	lb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent net/http's chunkWriter.writeHeader from closing r.Body while ReverseProxy's
		// Transport.writeLoop is still finishing its trailing EOF drain (ErrBodyReadAfterClose).
		if rcErr := http.NewResponseController(w).EnableFullDuplex(); rcErr != nil {
			t.Errorf("EnableFullDuplex: %v", rcErr)
		}
		selectMu.Lock()
		var pickA bool
		switch {
		case !opened:
			opened = true
			pickA = true
		case activeA < activeB:
			pickA = true
		case activeB < activeA:
			pickA = false
		default:
			pickA = tiePreferA
			tiePreferA = !tiePreferA
		}
		if pickA {
			activeA++
		} else {
			activeB++
		}
		selectMu.Unlock()

		defer func() {
			selectMu.Lock()
			if pickA {
				activeA--
			} else {
				activeB--
			}
			selectMu.Unlock()
		}()
		if pickA {
			proxyA.ServeHTTP(w, r)
			return
		}
		proxyB.ServeHTTP(w, r)
	}))
	defer lb.Close()

	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:       lb.URL,
		TrafficProfile: &profile,
		Keys:           keys,
		EndpointID:     endpointID,
	})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Transport.Close()

	sess, err := mux.NewSession(dialed.Transport, mux.Config{Role: mux.RoleClient, Codec: dialed.Codec})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	st, err := sess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	payload := bytes.Repeat([]byte("least-conn-duplex-payload-012345"), 8*1024) // 256 KiB
	var kaErr atomic.Value
	var kaWG sync.WaitGroup
	kaWG.Go(func() {
		for range 5 {
			if err := sess.SendKeepalive(ctx); err != nil {
				kaErr.Store(err)
				return
			}
		}
	})
	if _, err := st.Write(payload); err != nil {
		t.Fatalf("Write 256KiB: %v", err)
	}
	if err := st.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	got, err := io.ReadAll(st)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	kaWG.Wait()
	if v := kaErr.Load(); v != nil {
		t.Fatalf("SendKeepalive under least_conn failed: %v", v)
	}
	want := append([]byte("duplex-echo:"), payload...)
	if !bytes.Equal(got, want) {
		t.Fatalf("echo mismatch under least_conn: got %d bytes, want %d bytes", len(got), len(want))
	}
}

func TestHTTPDuplexBurstContinuesOnMixedProxyFailureWithSiblingMiss(t *testing.T) {
	keys, endpointID := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()
	downlinkHold := make(chan struct{})

	nodeA := newProfileDuplexTestBackend(t, keys, endpointID, profile, func(b *profileDuplexTestBackend) {
		b.missingChannelStatus = http.StatusForbidden
		b.downlinkHold = downlinkHold
	})
	defer nodeA.Close()
	defer close(downlinkHold)

	urlA, err := url.Parse(nodeA.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyA := httputil.NewSingleHostReverseProxy(urlA)
	proxyA.FlushInterval = -1

	var seq0Hits atomic.Int32
	lb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, seq, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, body); upErr == nil {
			if seq == 0 {
				hit := seq0Hits.Add(1)
				switch {
				case hit == 3:
					w.WriteHeader(http.StatusBadGateway)
					return
				case hit <= 1+minLBDuplexUplinkBurst:
					w.WriteHeader(http.StatusForbidden)
					return
				}
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		proxyA.ServeHTTP(w, r)
	}))
	defer lb.Close()

	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:       lb.URL,
		TrafficProfile: &profile,
		Keys:           keys,
		EndpointID:     endpointID,
	})
	if err != nil {
		t.Fatal(err)
	}
	dialed, err := c.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Transport.Close()

	sess, err := mux.NewSession(dialed.Transport, mux.Config{Role: mux.RoleClient, Codec: dialed.Codec})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st, err := sess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	if _, err := st.Write([]byte("mixed-burst-ok")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := st.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	got, err := io.ReadAll(st)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != "duplex-echo:mixed-burst-ok" {
		t.Fatalf("echo = %q, want %q", got, "duplex-echo:mixed-burst-ok")
	}
}
