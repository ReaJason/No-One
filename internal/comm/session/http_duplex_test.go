package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

type testDuplexControl struct {
	header     envelope.Header
	op         string // "duplex_open" | "duplex_up"
	channel    string
	suites     []envelope.CipherSuite
	clientSalt [envelope.SessionSaltSize]byte
	rawBinary  bool
	batchSeq   uint64
	rawFrames  []byte
}

type testDuplexTransportFunc func(*http.Request, mux.FrameTransport, *envelope.SessionCodec)

func decodeTestDuplexControl(r *http.Request, keys envelope.DerivedKeys) ([]byte, testDuplexControl, bool) {
	profile := traffic.DefaultTrafficProfile()
	wire, err := io.ReadAll(io.LimitReader(r.Body, int64(profile.MaxEncodedRequestBytes())+1))
	if err != nil || len(wire) > profile.MaxEncodedRequestBytes() {
		return wire, testDuplexControl{}, false
	}

	// Opaque binary pipelined HTTPDuplex uplink: [52B opaque uplink header][25B+ opaque session frames...]
	if chID, batchSeq, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, wire); upErr == nil {
		return wire, testDuplexControl{
			op:        "duplex_up",
			channel:   hex.EncodeToString(chID[:]),
			batchSeq:  batchSeq,
			rawFrames: wire[envelope.DuplexUplinkHeaderSize:],
		}, true
	}

	header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
		NowUnix:            uint32(time.Now().Unix()),
		SkipTimestampCheck: true,
	})
	if err != nil || header.Mode != envelope.ModeUnaryRPC || header.Flags != envelope.FlagDuplex {
		return wire, testDuplexControl{}, false
	}
	control, err := ntlv.DecodeMap(plain)
	if err != nil {
		return wire, testDuplexControl{}, false
	}
	op, ok := ntlv.GetString(control, "op")
	if !ok || op != "duplex_open" {
		return wire, testDuplexControl{}, false
	}
	channel, ok := ntlv.GetString(control, "channel")
	if !ok || len(channel) != 32 {
		return wire, testDuplexControl{}, false
	}
	rawSuites, ok := ntlv.GetBytes(control, "suites")
	if !ok || len(rawSuites) == 0 {
		return wire, testDuplexControl{}, false
	}
	saltBytes, ok := ntlv.GetBytes(control, "client_salt")
	if !ok || len(saltBytes) != envelope.SessionSaltSize {
		return wire, testDuplexControl{}, false
	}
	rawBinary, _ := ntlv.GetBool(control, "raw_binary")

	suites := make([]envelope.CipherSuite, len(rawSuites))
	for i, b := range rawSuites {
		suites[i] = envelope.CipherSuite(b)
	}
	decoded := testDuplexControl{
		header:    header,
		op:        op,
		channel:   channel,
		suites:    suites,
		rawBinary: rawBinary,
	}
	copy(decoded.clientSalt[:], saltBytes)
	return wire, decoded, true
}

func handleTestHTTPDuplex(
	w http.ResponseWriter,
	r *http.Request,
	channels *sync.Map,
	keys envelope.DerivedKeys,
	endpointID [envelope.EndpointIDSize]byte,
	control testDuplexControl,
	serve testDuplexTransportFunc,
) bool {
	if control.op == "duplex_open" {
		suite, ok := handshake.NegotiateCipherSuite(control.suites, []envelope.CipherSuite{
			envelope.SuiteAES128GCM,
			envelope.SuiteAES128CTRHMACSHA256,
			envelope.SuiteChaCha20Poly1305,
			envelope.SuiteChaCha20HMACSHA256,
		})
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return true
		}
		var serverSalt [envelope.SessionSaltSize]byte
		_, _ = rand.Read(serverSalt[:])
		sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, suite, control.clientSalt, serverSalt)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		codec, err := envelope.NewSessionCodec(sessKeys, false)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		respPlain, err := handshake.EncodeSessionOpenResponse(handshake.SessionOpenResponse{
			Suite:      suite,
			ServerSalt: serverSalt,
		})
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		hsRespWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode:        envelope.ModeHandshake,
			Flags:       envelope.FlagResponse,
			CipherSuite: control.header.CipherSuite,
			EndpointID:  endpointID,
			Nonce:       nonce,
			TraceID:     control.header.TraceID,
		}, respPlain)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}

		flusher, _ := w.(http.Flusher)
		tr := &testDuplexSrv{
			upCh:       make(chan []byte, 512),
			w:          w,
			flusher:    flusher,
			rawBinary:  control.rawBinary,
			codec:      codec,
			done:       make(chan struct{}),
			reorderBuf: make(map[uint64][]byte),
		}
		channels.Store(control.channel, tr)
		defer func() {
			tr.Close()
			channels.Delete(control.channel)
		}()

		w.Header().Set("Cache-Control", "no-store, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		if control.rawBinary {
			mask := envelope.DeriveDuplexInitLenMask(keys.PRK, control.clientSalt)
			var lenHdr [4]byte
			binary.BigEndian.PutUint32(lenHdr[:], uint32(len(hsRespWire)))
			for i := range 4 {
				lenHdr[i] ^= mask[i]
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(lenHdr[:])
			_, _ = w.Write(hsRespWire)
		} else {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", base64.RawURLEncoding.EncodeToString(hsRespWire))
		}
		if flusher != nil {
			flusher.Flush()
		}

		serve(r, tr, codec)
		return true
	}

	value, ok := channels.Load(control.channel)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return true
	}
	tr, ok := value.(*testDuplexSrv)
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	if control.batchSeq == ^uint64(0) {
		_ = tr.Close()
		channels.Delete(control.channel)
		w.WriteHeader(http.StatusOK)
		return true
	}
	if err := tr.pushUplinkBatch(control.batchSeq, control.rawFrames); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return true
	}
	w.WriteHeader(http.StatusOK)
	return true
}

func negotiateTestWSSession(ctx context.Context, tr mux.FrameTransport, keys envelope.DerivedKeys, ep [envelope.EndpointIDSize]byte) (*envelope.SessionCodec, error) {
	openWire, err := tr.ReadFrame(ctx)
	if err != nil {
		return nil, err
	}
	return negotiateTestWSSessionFromWire(ctx, tr, keys, ep, openWire)
}

func negotiateTestWSSessionFromWire(ctx context.Context, tr mux.FrameTransport, keys envelope.DerivedKeys, ep [envelope.EndpointIDSize]byte, openWire []byte) (*envelope.SessionCodec, error) {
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
		return nil, errors.New("no common cipher suite")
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
		EndpointID:  ep,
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

func makeDummyClientCodec(keys envelope.DerivedKeys) *envelope.SessionCodec {
	var cs, ss [envelope.SessionSaltSize]byte
	sk, _ := envelope.DeriveSessionKeys(keys.PRK, envelope.SuiteAES128GCM, cs, ss)
	c, _ := envelope.NewSessionCodec(sk, true)
	return c
}

type testDuplexSrv struct {
	upCh       chan []byte
	pending    []byte
	w          io.Writer
	flusher    http.Flusher
	rawBinary  bool
	codec      *envelope.SessionCodec
	done       chan struct{}
	closeOnce  sync.Once
	mu         sync.Mutex
	closed     bool
	reorderMu  sync.Mutex
	nextSeq    uint64
	reorderBuf map[uint64][]byte
}

func (s *testDuplexSrv) pushUplinkBatch(seq uint64, raw []byte) error {
	if len(raw) > 0 && len(raw) < envelope.SessionMinFrameSize {
		return errors.New("truncated 25B session frame in duplex batch")
	}

	s.reorderMu.Lock()
	defer s.reorderMu.Unlock()
	if seq < s.nextSeq {
		return nil
	}
	if seq >= s.nextSeq+24 {
		return errors.New("batch seq exceeds reorder window")
	}
	s.reorderBuf[seq] = append([]byte(nil), raw...)
	for {
		ready, ok := s.reorderBuf[s.nextSeq]
		if !ok {
			break
		}
		delete(s.reorderBuf, s.nextSeq)
		s.nextSeq++
		if len(ready) == 0 {
			continue
		}
		select {
		case s.upCh <- ready:
		case <-s.done:
			return io.ErrClosedPipe
		}
	}
	return nil
}

func (s *testDuplexSrv) ReadFrame(ctx context.Context) ([]byte, error) {
	for {
		if len(s.pending) >= envelope.SessionHeaderSize {
			hdr, err := s.codec.PeekRecvHeader(s.pending[:envelope.SessionHeaderSize])
			if err != nil {
				return nil, err
			}
			fLen := envelope.SessionMinFrameSize + int(hdr.PayloadLen)
			if len(s.pending) >= fLen {
				frame := append([]byte(nil), s.pending[:fLen]...)
				s.pending = s.pending[fLen:]
				return frame, nil
			}
		}
		select {
		case batch := <-s.upCh:
			s.pending = append(s.pending, batch...)
		case <-s.done:
			return nil, io.EOF
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *testDuplexSrv) WriteFrame(ctx context.Context, wire []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	if s.rawBinary {
		if _, err := s.w.Write(wire); err != nil {
			return err
		}
	} else {
		if _, err := io.WriteString(s.w, "data: "+base64.RawURLEncoding.EncodeToString(wire)+"\n\n"); err != nil {
			return err
		}
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return nil
}

func (s *testDuplexSrv) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.done)
	})
	return nil
}

func TestHTTPDuplexMultiWorkerEndpointIDSyncPreservesActiveMux(t *testing.T) {
	psk := make([]byte, 32)
	var base [envelope.SiteBaseIDSize]byte
	for i := range psk {
		psk[i] = byte(i + 7)
	}
	for i := range base {
		base[i] = byte(0x50 + i)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	var epNodeA, epNodeB [envelope.EndpointIDSize]byte
	copy(epNodeA[:12], base[:])
	copy(epNodeA[12:], []byte{0x01, 0x00, 0x00, 0x01})
	copy(epNodeB[:12], base[:])
	copy(epNodeB[12:], []byte{0x02, 0x00, 0x00, 0x02})

	capsMap := func(bootID string) map[string]any {
		return map[string]any{
			"status":           "ok",
			"boot_instance_id": bootID,
			"runtime": map[string]any{
				"language":     "nodejs",
				"worker_model": "resident",
			},
			"capabilities": map[string]any{
				"memory_resident":   true,
				"local_cache_store": string(handshake.CacheVMContext),
				"websocket_upgrade": true,
				"chunked_streaming": true,
				"stream_staged":     true,
				"host_track":        "nodejs_http",
			},
		}
	}
	encodeCaps := func(bootID string) []byte {
		b, encErr := ntlv.EncodeMap(capsMap(bootID))
		if encErr != nil {
			t.Fatalf("EncodeMap: %v", encErr)
		}
		return b
	}

	var duplexChannels sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, control, isDuplex := decodeTestDuplexControl(r, keys)
		if isDuplex {
			handleTestHTTPDuplex(w, r, &duplexChannels, keys, epNodeA, control, func(r *http.Request, tr mux.FrameTransport, codec *envelope.SessionCodec) {
				srvMux, mErr := mux.NewSession(tr, mux.Config{
					Role:  mux.RoleServer,
					Codec: codec,
					UnaryHandler: func(_ context.Context, req map[string]any) (map[string]any, uint8, error) {
						if op, _ := ntlv.GetString(req, "op"); op == "handshake" {
							return capsMap("boot-node-a"), 0, nil
						}
						return map[string]any{"status": "ok", "boot_instance_id": "boot-node-a"}, 0, nil
					},
				})
				if mErr != nil {
					return
				}
				defer func() {
					_ = srvMux.Close()
					srvMux.Wait()
				}()
				go func() {
					for {
						st, aErr := srvMux.AcceptStream(r.Context())
						if aErr != nil {
							return
						}
						go func(stream *mux.Stream) {
							defer stream.Close()
							buf := make([]byte, 4096)
							for {
								n, rErr := stream.Read(buf)
								if n > 0 {
									if _, wErr := stream.Write(buf[:n]); wErr != nil {
										return
									}
								}
								if rErr != nil {
									return
								}
							}
						}(st)
					}
				}()
				<-r.Context().Done()
			})
			return
		}

		hdr, plain, uErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			NowUnix:            uint32(time.Now().Unix()),
			SkipTimestampCheck: true,
		})
		if uErr != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain = encodeCaps("boot-node-b")
		} else {
			reqMap, _ := ntlv.DecodeMap(plain)
			if op, _ := ntlv.GetString(reqMap, "op"); op == "transport_stage" {
				respPlain, _ = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-node-b",
					"stream_staged":    true,
				})
			} else {
				respPlain, _ = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-node-b",
				})
			}
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epNodeB,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID:     "site-lb-sync",
		SiteBaseID: base,
		PSK:        psk,
		Endpoint:   srv.URL,
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Stateless handshake lands on worker B (epNodeB / boot-node-b).
	ecB, err := sess.Handshake(ctx)
	if err != nil {
		t.Fatalf("initial Handshake: %v", err)
	}
	if ecB.BootInstanceID != "boot-node-b" {
		t.Fatalf("initial BootInstanceID = %q, want boot-node-b", ecB.BootInstanceID)
	}

	// HTTPDuplex dial lands on worker A (epNodeA / boot-node-a).
	if _, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("UpgradeTransport(http_duplex): %v", err)
	}
	st, err := sess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	defer st.Close()

	// Subsequent Handshake over active mux returns worker A's boot-node-a and must NOT evict activeMux.
	ecA, err := sess.Handshake(ctx)
	if err != nil {
		t.Fatalf("mux Handshake: %v", err)
	}
	if ecA.BootInstanceID != "boot-node-a" {
		t.Fatalf("mux BootInstanceID = %q, want boot-node-a", ecA.BootInstanceID)
	}
	if got := sess.ActiveTransport(); got != handshake.TransportHTTPDuplex {
		t.Fatalf("ActiveTransport after mux Handshake = %s, want %s", got, handshake.TransportHTTPDuplex)
	}

	payload := []byte("still-alive-after-worker-sync")
	if _, err := st.Write(payload); err != nil {
		t.Fatalf("stream Write after mux Handshake: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(st, got); err != nil {
		t.Fatalf("stream Read after mux Handshake: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo payload = %q, want %q", got, payload)
	}
}
