package session

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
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

	// Binary pipelined HTTPDuplex uplink: [16B ChannelToken (Magic||0x3F||0x40||Rand12)][8B BatchSeq BE][25B frames...]
	if len(wire) >= 24 && wire[0] == keys.Magic[0] && wire[1] == keys.Magic[1] && wire[2] == 0x3F && wire[3] == 0x40 {
		return wire, testDuplexControl{
			op:        "duplex_up",
			channel:   hex.EncodeToString(wire[:16]),
			batchSeq:  binary.BigEndian.Uint64(wire[16:24]),
			rawFrames: wire[24:],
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
			done:       make(chan struct{}),
			reorderBuf: make(map[uint64][][]byte),
		}
		channels.Store(control.channel, tr)
		defer func() {
			tr.Close()
			channels.Delete(control.channel)
		}()

		w.Header().Set("Cache-Control", "no-store, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		if control.rawBinary {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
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
	w          io.Writer
	flusher    http.Flusher
	rawBinary  bool
	done       chan struct{}
	closeOnce  sync.Once
	mu         sync.Mutex
	closed     bool
	reorderMu  sync.Mutex
	nextSeq    uint64
	reorderBuf map[uint64][][]byte
}

func (s *testDuplexSrv) pushUplinkBatch(seq uint64, raw []byte) error {
	var frames [][]byte
	off := 0
	for off < len(raw) {
		if len(raw)-off < envelope.SessionMinFrameSize {
			return errors.New("truncated 25B session frame in duplex batch")
		}
		hdr, err := envelope.DecodeSessionHeader(raw[off:])
		if err != nil {
			return err
		}
		fLen := envelope.SessionMinFrameSize + int(hdr.PayloadLen)
		if off+fLen > len(raw) {
			return errors.New("session frame exceeds duplex batch length")
		}
		frames = append(frames, append([]byte(nil), raw[off:off+fLen]...))
		off += fLen
	}

	s.reorderMu.Lock()
	defer s.reorderMu.Unlock()
	if seq < s.nextSeq {
		return nil
	}
	if seq >= s.nextSeq+24 {
		return errors.New("batch seq exceeds reorder window")
	}
	s.reorderBuf[seq] = frames
	for {
		ready, ok := s.reorderBuf[s.nextSeq]
		if !ok {
			break
		}
		delete(s.reorderBuf, s.nextSeq)
		s.nextSeq++
		for _, f := range ready {
			select {
			case s.upCh <- f:
			case <-s.done:
				return io.ErrClosedPipe
			}
		}
	}
	return nil
}

func (s *testDuplexSrv) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case f := <-s.upCh:
		return f, nil
	case <-s.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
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
