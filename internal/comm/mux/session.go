package mux

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

const (
	DefaultMaxStreams        = 16
	DefaultIdleTimeout       = 60 * time.Second
	DefaultKeepaliveInterval = 20 * time.Second
)

var (
	ErrSessionClosed  = errors.New("mux: session closed")
	ErrSessionRevoked = errors.New("mux: site session revoked")
	ErrMaxStreams     = errors.New("mux: max concurrent streams reached")
)

type Role uint8

const (
	RoleClient Role = iota // Control plane: opens odd StreamIDs (1, 3, 5...)
	RoleServer             // Endpoint: opens even StreamIDs (2, 4, 6...)
)

// FrameTransport delivers complete encrypted NNEP/2.0 wire frames.
type FrameTransport interface {
	ReadFrame(ctx context.Context) ([]byte, error)
	WriteFrame(ctx context.Context, wire []byte) error
	Close() error
}

// QueuedFrameTransport is optionally implemented by transports backed by an ordered
// outbound queue so Session only holds writeMu across nonce assignment, packing,
// and enqueue rather than across network round-trips.
type QueuedFrameTransport interface {
	EnqueueFrame(ctx context.Context, wire []byte) (<-chan error, error)
}

type UnaryHandler func(ctx context.Context, hdr envelope.Header, req map[string]any) (map[string]any, uint8, error)

type Config struct {
	Role              Role
	Keys              envelope.DerivedKeys
	EndpointID        [envelope.EndpointIDSize]byte
	InitialWindow     int
	MaxStreams        int
	IdleTimeout       time.Duration
	KeepaliveInterval time.Duration
	NowFunc           func() time.Time
	CheckRevoked      func() bool
	UnaryHandler      UnaryHandler
}

type Session struct {
	cfg       Config
	transport FrameTransport
	seqGuard  *envelope.StreamSeqGuard
	replay    *envelope.ReplayCache
	writeMu   sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	closedCh  chan struct{}
	closeOnce sync.Once
	closeErr  error

	mu           sync.Mutex
	nextStreamID uint32
	streams      map[uint32]*Stream
	pendingUnary map[[envelope.TraceIDSize]byte]chan unaryResponse
	idleTimer    *time.Timer
	acceptCh     chan *Stream
	winNotify    chan struct{}
	wg           sync.WaitGroup
}

type unaryResponse struct {
	hdr   envelope.Header
	plain []byte
	err   error
}

func NewSession(transport FrameTransport, cfg Config) (*Session, error) {
	if transport == nil {
		return nil, errors.New("mux: transport is required")
	}
	if cfg.InitialWindow <= 0 {
		cfg.InitialWindow = DefaultInitialWindow
	}
	if cfg.MaxStreams <= 0 {
		cfg.MaxStreams = DefaultMaxStreams
	}
	if cfg.NowFunc == nil {
		cfg.NowFunc = time.Now
	}

	var salt [4]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, err
	}

	nextID := uint32(1)
	if cfg.Role == RoleServer {
		nextID = 2
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{
		cfg:          cfg,
		transport:    transport,
		seqGuard:     envelope.NewStreamSeqGuard(salt),
		replay:       envelope.NewReplayCache(),
		ctx:          ctx,
		cancel:       cancel,
		closedCh:     make(chan struct{}),
		nextStreamID: nextID,
		streams:      make(map[uint32]*Stream),
		pendingUnary: make(map[[envelope.TraceIDSize]byte]chan unaryResponse),
		acceptCh:     make(chan *Stream, cfg.MaxStreams),
		winNotify:    make(chan struct{}, 1),
	}

	s.mu.Lock()
	s.armIdleTimerLocked()
	s.mu.Unlock()

	s.wg.Add(2)
	go s.readLoop()
	go s.windowLoop()

	if cfg.KeepaliveInterval > 0 {
		s.wg.Add(1)
		go s.keepaliveLoop()
	}

	return s, nil
}

func (s *Session) IsClosed() bool {
	select {
	case <-s.closedCh:
		return true
	default:
		return false
	}
}

func (s *Session) ActiveStreams() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.streams)
}

func (s *Session) Close() error {
	return s.closeWithErr(ErrSessionClosed)
}

func (s *Session) Wait() {
	s.wg.Wait()
}

func (s *Session) closeWithErr(err error) error {
	s.closeOnce.Do(func() {
		s.closeErr = err
		s.cancel()
		close(s.closedCh)
		_ = s.transport.Close()

		s.mu.Lock()
		if s.idleTimer != nil {
			s.idleTimer.Stop()
			s.idleTimer = nil
		}
		active := make([]*Stream, 0, len(s.streams))
		for id, st := range s.streams {
			active = append(active, st)
			delete(s.streams, id)
		}
		pending := make([]chan unaryResponse, 0, len(s.pendingUnary))
		for traceID, ch := range s.pendingUnary {
			pending = append(pending, ch)
			delete(s.pendingUnary, traceID)
		}
		s.mu.Unlock()

		for _, st := range active {
			st.failSession(err)
		}
		for _, ch := range pending {
			select {
			case ch <- unaryResponse{err: err}:
			default:
			}
		}
	})
	return nil
}

func (s *Session) OpenStream(ctx context.Context, target string, args map[string]any) (*Stream, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return nil, ErrSessionRevoked
	}
	if s.IsClosed() {
		return nil, ErrSessionClosed
	}

	traceID, err := envelope.NewTraceID()
	if err != nil {
		return nil, err
	}
	payload, err := ntlv.EncodeMap(map[string]any{
		"target": target,
		"args":   args,
	})
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if len(s.streams) >= s.cfg.MaxStreams {
		s.mu.Unlock()
		return nil, ErrMaxStreams
	}
	id := s.nextStreamID
	s.nextStreamID += 2
	st := newStream(s, id, target, args, traceID, s.cfg.InitialWindow)
	s.streams[id] = st
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	if err := s.sendFrameCtx(ctx, envelope.ModeStreamOpen, 0, id, traceID, payload); err != nil {
		s.removeStream(id)
		return nil, err
	}
	return st, nil
}

func (s *Session) AcceptStream(ctx context.Context) (*Stream, error) {
	select {
	case st := <-s.acceptCh:
		return st, nil
	case <-s.closedCh:
		if s.closeErr != nil {
			return nil, s.closeErr
		}
		return nil, ErrSessionClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Session) SendKeepalive(ctx context.Context) error {
	var traceID [envelope.TraceIDSize]byte
	return s.sendFrameCtx(ctx, envelope.ModeKeepalive, 0, 0, traceID, nil)
}

func (s *Session) ExchangeUnary(ctx context.Context, mode, flags uint8, plaintext []byte) (envelope.Header, []byte, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return envelope.Header{}, nil, ErrSessionRevoked
	}
	if s.IsClosed() {
		if s.closeErr != nil {
			return envelope.Header{}, nil, s.closeErr
		}
		return envelope.Header{}, nil, ErrSessionClosed
	}

	traceID, err := envelope.NewTraceID()
	if err != nil {
		return envelope.Header{}, nil, err
	}
	respCh := make(chan unaryResponse, 1)

	s.mu.Lock()
	if s.IsClosed() {
		closeErr := s.closeErr
		s.mu.Unlock()
		if closeErr != nil {
			return envelope.Header{}, nil, closeErr
		}
		return envelope.Header{}, nil, ErrSessionClosed
	}
	s.pendingUnary[traceID] = respCh
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pendingUnary, traceID)
		if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
			s.armIdleTimerLocked()
		}
		s.mu.Unlock()
	}()

	if err := s.sendFrameCtx(ctx, mode, flags, 0, traceID, plaintext); err != nil {
		return envelope.Header{}, nil, err
	}

	select {
	case resp := <-respCh:
		return resp.hdr, resp.plain, resp.err
	case <-s.closedCh:
		if s.closeErr != nil {
			return envelope.Header{}, nil, s.closeErr
		}
		return envelope.Header{}, nil, ErrSessionClosed
	case <-ctx.Done():
		return envelope.Header{}, nil, ctx.Err()
	}
}

func (s *Session) removeStream(id uint32) {
	s.mu.Lock()
	delete(s.streams, id)
	if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
		s.armIdleTimerLocked()
	}
	s.mu.Unlock()
}

func (s *Session) armIdleTimerLocked() {
	if s.cfg.IdleTimeout <= 0 || len(s.streams) > 0 || len(s.pendingUnary) > 0 {
		return
	}
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.idleTimer = time.AfterFunc(s.cfg.IdleTimeout, func() {
		s.mu.Lock()
		empty := len(s.streams) == 0 && len(s.pendingUnary) == 0
		s.mu.Unlock()
		if empty {
			_ = s.closeWithErr(ErrSessionClosed)
		}
	})
}

func (s *Session) stopIdleTimerLocked() {
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

func (s *Session) sendFrame(mode, flags uint8, streamID uint32, traceID [envelope.TraceIDSize]byte, payload []byte) error {
	return s.sendFrameCtx(s.ctx, mode, flags, streamID, traceID, payload)
}

func (s *Session) sendFrameCtx(ctx context.Context, mode, flags uint8, streamID uint32, traceID [envelope.TraceIDSize]byte, payload []byte) error {
	if ctx == nil {
		ctx = s.ctx
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return ErrSessionRevoked
	}
	if s.IsClosed() {
		return ErrSessionClosed
	}

	if s.cfg.Role == RoleServer {
		flags |= envelope.FlagResponse
	}

	qt, isQueued := s.transport.(QueuedFrameTransport)
	waitAck := mode == envelope.ModeKeepalive || mode == envelope.ModeStreamClose

	// Hold writeMu across NextSendNonce + PackFrame + ordered send/enqueue so stream
	// sequence numbers arrive on the wire in strict ascending order.
	s.writeMu.Lock()

	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		s.writeMu.Unlock()
		_ = s.closeWithErr(ErrSessionRevoked)
		return ErrSessionRevoked
	}
	if s.IsClosed() {
		s.writeMu.Unlock()
		return ErrSessionClosed
	}
	if err := ctx.Err(); err != nil {
		s.writeMu.Unlock()
		return err
	}

	var nonce [envelope.NonceSize]byte
	if streamID == 0 {
		var err error
		nonce, err = envelope.MakeStatelessNonce(uint32(s.cfg.NowFunc().Unix()))
		if err != nil {
			s.writeMu.Unlock()
			return err
		}
	} else {
		nonce = s.seqGuard.NextSendNonce()
	}

	hdr := envelope.Header{
		Mode:       mode,
		Flags:      flags,
		EndpointID: s.cfg.EndpointID,
		Nonce:      nonce,
		TraceID:    traceID,
		StreamID:   streamID,
	}
	wire, err := envelope.PackFrame(s.cfg.Keys, hdr, payload)
	if err != nil {
		s.writeMu.Unlock()
		return err
	}

	if isQueued {
		// Only synchronous stateless probes (ModeKeepalive) bind their uplink HTTP request to
		// the caller context; sequenced stream frames and async unary frames bind to s.ctx so a
		// caller defer-canceling its context after receiving an SSE response cannot abort an
		// in-flight duplex_up ACK and tear down the shared session.
		enqueueCtx := s.ctx
		if waitAck && streamID == 0 {
			enqueueCtx = ctx
		}
		doneCh, enqErr := qt.EnqueueFrame(enqueueCtx, wire)
		s.writeMu.Unlock()
		if enqErr != nil {
			_ = s.closeWithErr(enqErr)
			return enqErr
		}
		if !waitAck {
			return nil
		}
		select {
		case err := <-doneCh:
			if err != nil {
				_ = s.closeWithErr(err)
				return err
			}
			return nil
		case <-s.closedCh:
			if s.closeErr != nil {
				return s.closeErr
			}
			return ErrSessionClosed
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	err = s.transport.WriteFrame(ctx, wire)
	s.writeMu.Unlock()
	if err != nil {
		_ = s.closeWithErr(err)
		return err
	}
	return nil
}

func (s *Session) readLoop() {
	defer s.wg.Done()
	for {
		wire, err := s.transport.ReadFrame(s.ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			_ = s.closeWithErr(err)
			return
		}
		if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
			_ = s.closeWithErr(ErrSessionRevoked)
			return
		}

		hdr, plain, err := envelope.UnpackFrame(s.cfg.Keys, wire, envelope.UnpackOptions{
			ExpectResponse: s.cfg.Role == RoleClient,
			NowUnix:        uint32(s.cfg.NowFunc().Unix()),
			ReplayCache:    s.replay,
			SeqGuard:       s.seqGuard,
		})
		if err != nil {
			_ = s.closeWithErr(err)
			return
		}

		if err := s.dispatchFrame(hdr, plain); err != nil {
			_ = s.closeWithErr(err)
			return
		}
	}
}

func (s *Session) dispatchFrame(hdr envelope.Header, plain []byte) error {
	if hdr.StreamID == 0 {
		switch hdr.Mode {
		case envelope.ModeKeepalive:
			return nil
		case envelope.ModeUnaryRPC, envelope.ModeHandshake:
			if s.cfg.Role == RoleClient {
				s.mu.Lock()
				respCh, ok := s.pendingUnary[hdr.TraceID]
				if ok {
					delete(s.pendingUnary, hdr.TraceID)
				}
				s.mu.Unlock()
				if ok {
					respCh <- unaryResponse{hdr: hdr, plain: plain}
				}
				return nil
			}
			if s.cfg.UnaryHandler == nil {
				return nil
			}
			reqMap, err := ntlv.DecodeMap(plain)
			if err != nil {
				return err
			}
			s.wg.Go(func() {
				respMap, respFlags, hErr := s.cfg.UnaryHandler(s.ctx, hdr, reqMap)
				if hErr != nil {
					respMap = map[string]any{"status": "error", "error": hErr.Error()}
					respFlags |= envelope.FlagError
				}
				respBytes, encErr := ntlv.EncodeMap(respMap)
				if encErr != nil {
					return
				}
				_ = s.sendFrame(hdr.Mode, respFlags, 0, hdr.TraceID, respBytes)
			})
			return nil
		default:
			return nil
		}
	}

	switch hdr.Mode {
	case envelope.ModeStreamOpen:
		reqMap, err := ntlv.DecodeMap(plain)
		if err != nil {
			return err
		}
		target, _ := ntlv.GetString(reqMap, "target")
		args, _ := ntlv.GetMap(reqMap, "args")

		s.mu.Lock()
		if _, exists := s.streams[hdr.StreamID]; exists {
			s.mu.Unlock()
			return errors.New("mux: duplicate stream id")
		}
		if len(s.streams) >= s.cfg.MaxStreams {
			s.mu.Unlock()
			resetPayload, _ := ntlv.EncodeMap(map[string]any{"code": "max_streams", "message": "concurrent stream limit exceeded"})
			_ = s.sendFrame(envelope.ModeStreamReset, envelope.FlagError, hdr.StreamID, hdr.TraceID, resetPayload)
			return nil
		}
		st := newStream(s, hdr.StreamID, target, args, hdr.TraceID, s.cfg.InitialWindow)
		s.streams[hdr.StreamID] = st
		s.stopIdleTimerLocked()
		s.mu.Unlock()

		select {
		case s.acceptCh <- st:
		case <-s.closedCh:
		}
		return nil

	case envelope.ModeStreamData:
		st := s.getStream(hdr.StreamID)
		if st == nil {
			return nil
		}
		fin := (hdr.Flags & envelope.FlagFIN) != 0
		if err := st.pushData(plain, fin); err != nil {
			resetPayload, _ := ntlv.EncodeMap(map[string]any{"code": "window_violation", "message": err.Error()})
			_ = s.sendFrame(envelope.ModeStreamReset, envelope.FlagError, hdr.StreamID, hdr.TraceID, resetPayload)
		}
		return nil

	case envelope.ModeStreamWindow:
		if len(plain) != 4 {
			return errors.New("mux: invalid stream window payload length")
		}
		st := s.getStream(hdr.StreamID)
		if st == nil {
			return nil
		}
		st.addSendWindow(binary.BigEndian.Uint32(plain))
		return nil

	case envelope.ModeStreamClose:
		st := s.getStream(hdr.StreamID)
		if st != nil {
			st.handleRemoteClose()
		}
		return nil

	case envelope.ModeStreamReset:
		st := s.getStream(hdr.StreamID)
		if st == nil {
			return nil
		}
		code, msg := "reset", ""
		if m, err := ntlv.DecodeMap(plain); err == nil {
			if c, ok := ntlv.GetString(m, "code"); ok {
				code = c
			}
			if ms, ok := ntlv.GetString(m, "message"); ok {
				msg = ms
			}
		}
		st.handleRemoteReset(&StreamResetError{Code: code, Message: msg})
		return nil

	default:
		return nil
	}
}

func (s *Session) getStream(id uint32) *Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[id]
}

func (s *Session) notifyWindowUpdate() {
	select {
	case s.winNotify <- struct{}{}:
	default:
	}
}

func (s *Session) windowLoop() {
	defer s.wg.Done()
	for {
		select {
		case <-s.winNotify:
		case <-s.closedCh:
			return
		}
		for {
			s.mu.Lock()
			streams := make([]*Stream, 0, len(s.streams))
			for _, st := range s.streams {
				streams = append(streams, st)
			}
			s.mu.Unlock()

			sentAny := false
			for _, st := range streams {
				credit := st.takePendingWinCredit()
				if credit == 0 {
					continue
				}
				sentAny = true
				var buf [4]byte
				binary.BigEndian.PutUint32(buf[:], credit)
				if err := s.sendFrame(envelope.ModeStreamWindow, 0, st.id, st.traceID, buf[:]); err != nil {
					return
				}
			}
			if !sentAny {
				break
			}
		}
	}
}

func (s *Session) keepaliveLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.cfg.KeepaliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := s.SendKeepalive(s.ctx); err != nil {
				return
			}
		case <-s.closedCh:
			return
		}
	}
}

// NewPipeTransports returns a connected pair of in-memory FrameTransports.
func NewPipeTransports() (FrameTransport, FrameTransport) {
	a2b := make(chan []byte, 64)
	b2a := make(chan []byte, 64)
	done := make(chan struct{})
	var closeOnce sync.Once
	closeBoth := func() error {
		closeOnce.Do(func() { close(done) })
		return nil
	}
	return &pipeTransport{in: b2a, out: a2b, done: done, closeFn: closeBoth},
		&pipeTransport{in: a2b, out: b2a, done: done, closeFn: closeBoth}
}

type pipeTransport struct {
	in      chan []byte
	out     chan []byte
	done    chan struct{}
	closeFn func() error
}

func (p *pipeTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case b := <-p.in:
		return b, nil
	case <-p.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *pipeTransport) WriteFrame(ctx context.Context, wire []byte) error {
	cp := append([]byte(nil), wire...)
	select {
	case p.out <- cp:
		return nil
	case <-p.done:
		return io.ErrClosedPipe
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *pipeTransport) Close() error {
	return p.closeFn()
}
