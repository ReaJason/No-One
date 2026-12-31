package carrier

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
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
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/netdial"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

func parseCookieHeaderToMap(raw string) map[string]string {
	out := make(map[string]string)
	for part := range strings.SplitSeq(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func TestStickyCookieMergeUnaryAndDuplexSharedStack(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Cookies = map[string]string{
		"prof":  "1",
		"theme": "from_profile",
	}
	var err error
	profile, err = profile.WithHash()
	if err != nil {
		t.Fatalf("profile.WithHash: %v", err)
	}

	var unaryReqCount atomic.Int32
	var duplexCookieSnap atomic.Value
	var lastUnaryCookies atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if bytesIndex := strings.Index(r.URL.Path, "/api"); bytesIndex >= 0 {
			// Check unary vs duplex by decoding frame or NTLV if unary
			if r.Header.Get("Accept") == "text/event-stream" || r.Method == http.MethodGet {
				duplexCookieSnap.Store(r.Header.Get("Cookie"))
			}
		}

		reqHdr, reqPlain, err := envelope.UnpackFrame(keys, body, envelope.UnpackOptions{
			ExpectResponse:     false,
			NowUnix:            uint32(time.Now().Unix()),
			SkipTimestampCheck: true,
		})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if reqHdr.Mode == envelope.ModeUnaryRPC {
			dec, dErr := ntlv.Decode(reqPlain)
			m, ok := dec.(map[string]any)
			op := ""
			if dErr == nil && ok {
				op, _ = ntlv.GetString(m, "op")
			}
			if op == "duplex_open" {
				duplexCookieSnap.Store(r.Header.Get("Cookie"))
				rawSuites, _ := ntlv.GetBytes(m, "suites")
				cSaltB, _ := ntlv.GetBytes(m, "client_salt")
				var cSalt, sSalt [envelope.SessionSaltSize]byte
				copy(cSalt[:], cSaltB)
				_, _ = rand.Read(sSalt[:])
				respPlain, _ := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
					Suite: envelope.CipherSuite(rawSuites[0]), ServerSalt: sSalt,
				})
				nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
				hsRespWire, _ := envelope.PackFrame(keys, envelope.Header{
					Mode: envelope.ModeHandshake, Flags: envelope.FlagResponse, CipherSuite: reqHdr.CipherSuite,
					EndpointID: ep, Nonce: nonce, TraceID: reqHdr.TraceID,
				}, respPlain)
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", base64.RawURLEncoding.EncodeToString(hsRespWire))
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				<-r.Context().Done()
				return
			}
			n := unaryReqCount.Add(1)
			lastUnaryCookies.Store(r.Header.Get("Cookie"))
			switch n {
			case 1:
				// First response sets sticky cookies.
				http.SetCookie(w, &http.Cookie{Name: "STICKY", Value: "node-a", Path: "/"})
				http.SetCookie(w, &http.Cookie{Name: "theme", Value: "from_sticky", Path: "/"})
			case 2:
				// Simulate 404 LB sibling miss to trigger StickyCookies().Reset() and retry
				w.WriteHeader(http.StatusNotFound)
				return
			case 3:
				http.SetCookie(w, &http.Cookie{Name: "STICKY", Value: "node-b", Path: "/"})
			}
			nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			respWire, _ := envelope.PackFrame(keys, envelope.Header{
				Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagResponse, CipherSuite: reqHdr.CipherSuite,
				EndpointID: ep, Nonce: nonce, TraceID: reqHdr.TraceID,
			}, reqPlain)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(respWire)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	stack, err := netdial.NewEndpointStack(netdial.StackConfig{})
	if err != nil {
		t.Fatalf("NewEndpointStack: %v", err)
	}
	defer stack.CloseIdleConnections()

	cfg := EndpointConfig{
		Endpoint:       srv.URL + "/api",
		Stack:          stack,
		Keys:           keys,
		EndpointID:     ep,
		TrafficProfile: &profile,
		CustomHeaders: map[string]string{
			"Cookie": "custom_only=1; theme=from_custom",
		},
		Timeout: 3 * time.Second,
	}

	unary, err := NewUnaryHTTPCarrier(cfg)
	if err != nil {
		t.Fatalf("NewUnaryHTTPCarrier: %v", err)
	}
	duplex, err := NewHTTPDuplexCarrier(cfg)
	if err != nil {
		t.Fatalf("NewHTTPDuplexCarrier: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	makeReqWire := func() []byte {
		reqBody, _ := ntlv.Encode(map[string]any{"op": "ping"})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		traceID, _ := envelope.NewTraceID()
		w, err := envelope.PackFrame(keys, envelope.Header{
			Mode: envelope.ModeUnaryRPC, EndpointID: ep, Nonce: nonce, TraceID: traceID,
		}, reqBody)
		if err != nil {
			t.Fatalf("PackFrame: %v", err)
		}
		return w
	}

	// 1. Unary call #1 acquires STICKY=node-a and theme=from_sticky.
	if _, err := unary.Exchange(ctx, makeReqWire()); err != nil {
		t.Fatalf("unary call #1: %v", err)
	}

	// 2. Shared stack now sends merged cookies on Duplex Dial:
	//    STICKY=node-a (sticky), custom_only=1 (CustomHeaders), prof=1 & theme=from_profile (Profile wins!).
	ds, err := duplex.Dial(ctx)
	if err != nil {
		t.Fatalf("duplex.Dial: %v", err)
	}
	_ = ds.Transport.Close()

	dupCookies := parseCookieHeaderToMap(fmt.Sprint(duplexCookieSnap.Load()))
	if dupCookies["STICKY"] != "node-a" {
		t.Fatalf("expected STICKY=node-a on duplex request, got %#v", dupCookies)
	}
	if dupCookies["custom_only"] != "1" {
		t.Fatalf("expected custom_only=1 merged, got %#v", dupCookies)
	}
	if dupCookies["prof"] != "1" || dupCookies["theme"] != "from_profile" {
		t.Fatalf("expected profile cookies to take highest precedence, got %#v", dupCookies)
	}

	// 3. Unary call #2 hits 503 -> retries -> resets STICKY=node-a and gets STICKY=node-b.
	if _, err := unary.Exchange(ctx, makeReqWire()); err != nil {
		t.Fatalf("unary call #2 (with failover retry): %v", err)
	}
	// Call #3 verifies STICKY=node-b is now active (node-a was reset before retry).
	if _, err := unary.Exchange(ctx, makeReqWire()); err != nil {
		t.Fatalf("unary call #3: %v", err)
	}
	c3 := parseCookieHeaderToMap(fmt.Sprint(lastUnaryCookies.Load()))
	if c3["STICKY"] != "node-b" {
		t.Fatalf("expected STICKY=node-b after failover reset, got %#v", c3)
	}
}

type rebindableTestChannel struct {
	mu          sync.Mutex
	w           io.Writer
	flusher     http.Flusher
	detached    bool
	codec       *envelope.SessionCodec
	downRing    [][]byte // indexed by seq (0-based)
	inCh        chan []byte
	pending     []byte
	done        chan struct{}
	closeOnce   sync.Once
	onFirstSent chan struct{}
}

func newRebindableTestChannel(w io.Writer, flusher http.Flusher, codec *envelope.SessionCodec) *rebindableTestChannel {
	return &rebindableTestChannel{
		w:           w,
		flusher:     flusher,
		codec:       codec,
		inCh:        make(chan []byte, 128),
		done:        make(chan struct{}),
		onFirstSent: make(chan struct{}),
	}
}

func (c *rebindableTestChannel) pushUplink(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	cp := append([]byte(nil), raw...)
	select {
	case c.inCh <- cp:
		return nil
	case <-c.done:
		return io.EOF
	}
}

func (c *rebindableTestChannel) ReadFrame(ctx context.Context) ([]byte, error) {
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
			c.pending = append(c.pending, batch...)
		case <-c.done:
			return nil, io.EOF
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *rebindableTestChannel) writeSSEWireLocked(wire []byte) error {
	encoded := base64.RawURLEncoding.EncodeToString(wire)
	if _, err := fmt.Fprintf(c.w, "data: %s\n\n", encoded); err != nil {
		return err
	}
	if c.flusher != nil {
		c.flusher.Flush()
	}
	return nil
}

func (c *rebindableTestChannel) WriteFrame(ctx context.Context, wire []byte) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.downRing = append(c.downRing, append([]byte(nil), wire...))
	if c.detached || c.w == nil {
		return nil // buffered in downRing until rebind
	}
	if err := c.writeSSEWireLocked(wire); err != nil {
		c.detached = true
		c.w = nil
		c.flusher = nil
		return nil
	}
	select {
	case <-c.onFirstSent:
	default:
		close(c.onFirstSent)
	}
	return nil
}

func (c *rebindableTestChannel) detach() {
	c.mu.Lock()
	c.detached = true
	c.w = nil
	c.flusher = nil
	c.mu.Unlock()
}

func (c *rebindableTestChannel) detachWriter(w io.Writer) {
	c.mu.Lock()
	if c.w == w {
		c.detached = true
		c.w = nil
		c.flusher = nil
	}
	c.mu.Unlock()
}

func (c *rebindableTestChannel) rebind(w io.Writer, flusher http.Flusher, ackSeq int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.w = w
	c.flusher = flusher
	c.detached = false
	// Send >4096B SSE comment padding before replayed events to exercise comment filtering.
	if _, err := fmt.Fprintf(c.w, ": %s\n\n", strings.Repeat("p", 4096)); err != nil {
		return err
	}
	if c.flusher != nil {
		c.flusher.Flush()
	}
	for i := max(0, ackSeq); i < len(c.downRing); i++ {
		if err := c.writeSSEWireLocked(c.downRing[i]); err != nil {
			return err
		}
	}
	return nil
}

func (c *rebindableTestChannel) Close() error {
	c.detach()
	c.closeOnce.Do(func() { close(c.done) })
	return nil
}

func TestHTTPDuplexSSECommentPaddingAndRebindLosslessResume(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()

	var channels sync.Map
	var serverWG sync.WaitGroup
	defer serverWG.Wait()
	defer func() {
		channels.Range(func(_, v any) bool {
			if ch, ok := v.(*rebindableTestChannel); ok {
				_ = ch.Close()
			}
			return true
		})
	}()
	var rebindObserved atomic.Int32
	var rebindCookieObserved atomic.Value
	var rebindAckSeq atomic.Int64
	dropDownlink := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if chID, _, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, body); upErr == nil {
			tokenHex := hex.EncodeToString(chID[:])
			v, ok := channels.Load(tokenHex)
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			ch, ok := v.(*rebindableTestChannel)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = ch.pushUplink(body[duplexUplinkHeaderSize:])
			w.WriteHeader(http.StatusNoContent)
			return
		}

		hdr, plain, err := envelope.UnpackFrame(keys, body, envelope.UnpackOptions{
			ExpectResponse: false, NowUnix: uint32(time.Now().Unix()), SkipTimestampCheck: true,
		})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		dec, err := ntlv.Decode(plain)
		ctrl, ok := dec.(map[string]any)
		if err != nil || !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		op, _ := ntlv.GetString(ctrl, "op")
		chHex, _ := ntlv.GetString(ctrl, "channel")

		if op == "duplex_open" {
			rawSuites, _ := ntlv.GetBytes(ctrl, "suites")
			cSaltB, _ := ntlv.GetBytes(ctrl, "client_salt")
			var cSalt, sSalt [envelope.SessionSaltSize]byte
			copy(cSalt[:], cSaltB)
			_, _ = rand.Read(sSalt[:])
			sk, _ := envelope.DeriveSessionKeys(keys.PRK, envelope.CipherSuite(rawSuites[0]), cSalt, sSalt)
			codec, _ := envelope.NewSessionCodec(sk, false)
			respPlain, _ := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
				Suite: envelope.CipherSuite(rawSuites[0]), ServerSalt: sSalt,
			})
			nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			hsWire, _ := envelope.PackFrame(keys, envelope.Header{
				Mode: envelope.ModeHandshake, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite,
				EndpointID: ep, Nonce: nonce, TraceID: hdr.TraceID,
			}, respPlain)

			flusher, _ := w.(http.Flusher)
			ch := newRebindableTestChannel(w, flusher, codec)
			defer ch.detachWriter(w)
			channels.Store(chHex, ch)

			http.SetCookie(w, &http.Cookie{Name: "STICKY", Value: "node-rebind", Path: "/"})
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)

			// D2: Write >4096B SSE comment padding before handshake event.
			_, _ = fmt.Fprintf(w, ": %s\n\n", strings.Repeat("x", 4096))
			_, _ = fmt.Fprintf(w, "data: %s\n\n", base64.RawURLEncoding.EncodeToString(hsWire))
			if flusher != nil {
				flusher.Flush()
			}

			sess, err := mux.NewSession(ch, mux.Config{Role: mux.RoleServer, Codec: codec})
			if err != nil {
				return
			}
			serverWG.Go(func() {
				defer func() {
					_ = ch.Close()
					_ = sess.Close()
					channels.Delete(chHex)
				}()
				st, err := sess.AcceptStream(context.Background())
				if err != nil {
					return
				}
				// Send chunk 1 BEFORE disconnect.
				_, _ = st.Write([]byte("before-drop|"))
				<-dropDownlink
				// Detach initial writer and send chunk 2 & 3 while disconnected!
				ch.detach()
				_, _ = st.Write([]byte("during-drop|"))
				_, _ = st.Write([]byte("after-rebind"))
				_ = st.CloseWrite()
				sess.Wait()
			})

			// Wait until initial frame is sent, then forcibly close first HTTP response!
			<-ch.onFirstSent
			close(dropDownlink)
			time.Sleep(40 * time.Millisecond)
			ch.detach()
			return
		}

		if op == "duplex_rebind" {
			v, ok := channels.Load(chHex)
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			ch, ok := v.(*rebindableTestChannel)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			ackSeq, _ := ntlv.GetInt64(ctrl, "ack_seq")
			rebindObserved.Add(1)
			rebindAckSeq.Store(ackSeq)
			rebindCookieObserved.Store(r.Header.Get("Cookie"))

			flusher, _ := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			defer ch.detachWriter(w)
			if err := ch.rebind(w, flusher, int(ackSeq)); err != nil {
				return
			}
			select {
			case <-r.Context().Done():
			case <-ch.done:
			}
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:           srv.URL + "/api",
		Keys:               keys,
		EndpointID:         ep,
		TrafficProfile:     &profile,
		DuplexGraceTimeout: 5 * time.Second,
		Timeout:            5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewHTTPDuplexCarrier: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ds, err := c.Dial(ctx)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	sess, err := mux.NewSession(ds.Transport, mux.Config{Role: mux.RoleClient, Codec: ds.Codec})
	if err != nil {
		t.Fatalf("mux.NewSession: %v", err)
	}
	defer sess.Close()

	st, err := sess.OpenStream(ctx, "echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	all, err := io.ReadAll(st)
	if err != nil {
		t.Fatalf("io.ReadAll: %v", err)
	}
	want := "before-drop|during-drop|after-rebind"
	if string(all) != want {
		t.Fatalf("stream payload mismatch: got %q, want %q", string(all), want)
	}
	if rebindObserved.Load() < 1 {
		t.Fatalf("expected duplex_rebind to be invoked")
	}
	if rebindAckSeq.Load() < 1 {
		t.Fatalf("expected ack_seq >= 1, got %d", rebindAckSeq.Load())
	}
	cookies := parseCookieHeaderToMap(fmt.Sprint(rebindCookieObserved.Load()))
	if cookies["STICKY"] != "node-rebind" {
		t.Fatalf("expected rebind request to carry sticky cookie STICKY=node-rebind, got %#v", cookies)
	}
}

func TestHTTPDuplexGraceTimeoutNegativeSendsZeroGraceAndUplinkBurstResetsSticky(t *testing.T) {
	keys, ep := testCarrierKeys(t)
	profile := traffic.DefaultTrafficProfile()

	var observedGrace atomic.Int64
	observedGrace.Store(-999)
	var uplinkCount atomic.Int32
	var burstSawSticky atomic.Bool
	var channels sync.Map

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if chID, _, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, body); upErr == nil {
			n := uplinkCount.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if strings.Contains(r.Header.Get("Cookie"), "STICKY=node-old") {
				burstSawSticky.Store(true)
			}
			tokenHex := hex.EncodeToString(chID[:])
			if v, ok := channels.Load(tokenHex); ok {
				if ch, ok := v.(*rebindableTestChannel); ok {
					_ = ch.pushUplink(body[duplexUplinkHeaderSize:])
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		hdr, plain, err := envelope.UnpackFrame(keys, body, envelope.UnpackOptions{
			ExpectResponse: false, NowUnix: uint32(time.Now().Unix()), SkipTimestampCheck: true,
		})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		dec, _ := ntlv.Decode(plain)
		ctrl, ok := dec.(map[string]any)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		op, _ := ntlv.GetString(ctrl, "op")
		chHex, _ := ntlv.GetString(ctrl, "channel")
		if op == "duplex_open" {
			if g, hasGrace := ntlv.GetInt64(ctrl, "grace_ms"); hasGrace {
				observedGrace.Store(g)
			}
			rawSuites, _ := ntlv.GetBytes(ctrl, "suites")
			cSaltB, _ := ntlv.GetBytes(ctrl, "client_salt")
			var cSalt, sSalt [envelope.SessionSaltSize]byte
			copy(cSalt[:], cSaltB)
			_, _ = rand.Read(sSalt[:])
			respPlain, _ := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
				Suite: envelope.CipherSuite(rawSuites[0]), ServerSalt: sSalt,
			})
			nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			hsWire, _ := envelope.PackFrame(keys, envelope.Header{
				Mode: envelope.ModeHandshake, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite,
				EndpointID: ep, Nonce: nonce, TraceID: hdr.TraceID,
			}, respPlain)

			flusher, _ := w.(http.Flusher)
			ch := newRebindableTestChannel(w, flusher, nil)
			channels.Store(chHex, ch)
			defer func() {
				_ = ch.Close()
				channels.Delete(chHex)
			}()

			http.SetCookie(w, &http.Cookie{Name: "STICKY", Value: "node-old", Path: "/"})
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", base64.RawURLEncoding.EncodeToString(hsWire))
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	c, err := NewHTTPDuplexCarrier(EndpointConfig{
		Endpoint:           srv.URL + "/api",
		Keys:               keys,
		EndpointID:         ep,
		TrafficProfile:     &profile,
		DuplexGraceTimeout: -1, // explicitly disabled -> must send grace_ms: 0
		Timeout:            3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewHTTPDuplexCarrier: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ds, err := c.Dial(ctx)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer ds.Transport.Close()

	if got := observedGrace.Load(); got != 0 {
		t.Fatalf("expected explicit grace_ms=0 when DuplexGraceTimeout<0, got %d", got)
	}
	// Trigger binary uplink so first 404 forces sticky.Reset() before LB burst retry.
	dummyFrame := make([]byte, envelope.SessionMinFrameSize)
	if err := ds.Transport.WriteFrame(ctx, dummyFrame); err != nil {
		t.Fatalf("WriteFrame after LB burst: %v", err)
	}
	if uplinkCount.Load() < 2 {
		t.Fatalf("expected LB burst retry after 404, got uplinkCount=%d", uplinkCount.Load())
	}
	if burstSawSticky.Load() {
		t.Fatalf("expected StickyCookieStore to be reset before LB burst retries")
	}
}
