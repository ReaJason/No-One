package mux

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

const (
	DefaultMaxStreams        = DefaultMaxTotalStreams
	DefaultIdleTimeout       = 60 * time.Second
	DefaultKeepaliveInterval = 25 * time.Second

	pumpBatchMaxDuration = 2 * time.Millisecond
	pumpBatchMaxBytes    = 512 * 1024
)

var (
	ErrSessionClosed  = errors.New("mux: session closed")
	ErrSessionRevoked = errors.New("mux: site session revoked")
	ErrMaxStreams     = errors.New("mux: max concurrent streams reached")
	ErrBusy           = errors.New("mux: session receive buffer budget exhausted")
)

type Role uint8

const (
	RoleClient Role = iota // Control plane: opens odd StreamIDs (1, 3, 5...)
	RoleServer             // Endpoint: opens even StreamIDs (2, 4, 6...)
)

// FrameTransport delivers complete encrypted NNEP/3.0 wire frames.
type FrameTransport interface {
	ReadFrame(ctx context.Context) ([]byte, error)
	WriteFrame(ctx context.Context, wire []byte) error
	Close() error
}

// QueuedFrameTransport is optionally implemented by pipelined transports (such as binary HTTPDuplex).
type QueuedFrameTransport interface {
	EnqueueFrame(ctx context.Context, wire []byte) (<-chan error, error)
}

type UnaryHandler func(ctx context.Context, req map[string]any) (map[string]any, uint8, error)
type MuxHelloHandler func(ctx context.Context, peer MuxHello) (MuxHello, error)
type PolicySyncHandler func(ctx context.Context, rawPolicy []byte) (uint16, error)

type Config struct {
	Role              Role
	Codec             *envelope.SessionCodec
	LocalHello        *MuxHello
	CarrierMaxFrame   int
	InitialWindow     int
	MaxWindow         int
	MaxStreams        int
	MaxTunnelStreams  int
	ReservedAdmin     int
	SessionBufferSize int
	IdleTimeout       time.Duration
	KeepaliveInterval time.Duration
	NowFunc           func() time.Time
	CheckRevoked      func() bool
	OnReconnectNeeded func()
	UnaryHandler      UnaryHandler
	MuxHelloHandler   MuxHelloHandler
	PolicySyncHandler PolicySyncHandler
}

type controlFrame struct {
	mode     uint8
	flags    uint8
	streamID uint32
	payload  []byte
	highPrio bool
	waitAck  bool
	done     chan error
}

type unaryResponse struct {
	hdr   envelope.SessionHeader
	plain []byte
	err   error
}

type muxHelloResponse struct {
	hello MuxHello
	err   error
}

type policySyncResponse struct {
	epoch uint16
	err   error
}

type Session struct {
	cfg       Config
	transport FrameTransport
	codec     *envelope.SessionCodec
	ctx       context.Context
	cancel    context.CancelFunc
	closedCh  chan struct{}
	closeOnce sync.Once
	closeErr  error

	mu               sync.Mutex
	nextStreamID     uint32
	streams          map[uint32]*Stream
	activeTunnelCnt  int
	pendingUnary     map[uint32]chan unaryResponse
	pendingHello     chan muxHelloResponse
	pendingPolicy    chan policySyncResponse
	idleTimer        *time.Timer
	acceptCh         chan *Stream
	negotiatedHello  MuxHello
	helloNegotiated  bool
	appliedPolicyEp  uint16
	effectiveChunk   int
	maxTotalStreams  int
	reservedAdmin    int
	maxTunnelStreams int
	initialWindow    int
	maxWindow        int

	recvBudgetMu   sync.Mutex
	recvBudgetCap  int
	recvBudgetUsed int

	sendBudgetMu   sync.Mutex
	sendBudgetCap  int
	sendBudgetUsed int

	schedMu       sync.Mutex
	highCtrlQueue []controlFrame
	ctrlQueue     []controlFrame
	dataRing      []*Stream
	winStreams    map[uint32]*Stream
	schedNotify   chan struct{}

	nextReqID    atomic.Uint32
	lastActivity atomic.Int64
	reconnectSig atomic.Bool
	wg           sync.WaitGroup
}

func NewSession(transport FrameTransport, cfg Config) (*Session, error) {
	if transport == nil {
		return nil, errors.New("mux: transport is required")
	}
	if cfg.Codec == nil {
		return nil, errors.New("mux: NNEP/3.0 SessionCodec is required")
	}
	localHello := DefaultControllerMuxHello()
	if cfg.LocalHello != nil {
		localHello = *cfg.LocalHello
	}
	if cfg.InitialWindow <= 0 {
		cfg.InitialWindow = int(localHello.InitialWindowBytes)
		if cfg.InitialWindow <= 0 {
			cfg.InitialWindow = DefaultInitialWindow
		}
	}
	if cfg.MaxWindow <= 0 {
		cfg.MaxWindow = int(localHello.MaxWindowBytes)
		if cfg.MaxWindow <= 0 {
			cfg.MaxWindow = DefaultMaxWindow
		}
	}
	if cfg.MaxWindow > MaxAllowedWindow {
		cfg.MaxWindow = MaxAllowedWindow
	}
	if cfg.InitialWindow > cfg.MaxWindow {
		cfg.InitialWindow = cfg.MaxWindow
	}
	if cfg.MaxStreams <= 0 {
		cfg.MaxStreams = int(localHello.MaxTotalStreams)
		if cfg.MaxStreams <= 0 {
			cfg.MaxStreams = DefaultMaxTotalStreams
		}
	}
	if cfg.ReservedAdmin <= 0 {
		cfg.ReservedAdmin = int(localHello.ReservedAdminStreams)
		if cfg.ReservedAdmin <= 0 {
			cfg.ReservedAdmin = DefaultReservedAdminStreams
		}
	}
	if cfg.ReservedAdmin >= cfg.MaxStreams {
		cfg.ReservedAdmin = cfg.MaxStreams / 4
	}
	if cfg.MaxTunnelStreams <= 0 {
		cfg.MaxTunnelStreams = int(localHello.MaxTunnelStreams)
		if cfg.MaxTunnelStreams <= 0 {
			cfg.MaxTunnelStreams = DefaultMaxTunnelStreams
		}
	}
	if cfg.MaxTunnelStreams > cfg.MaxStreams-cfg.ReservedAdmin {
		cfg.MaxTunnelStreams = cfg.MaxStreams - cfg.ReservedAdmin
	}
	if cfg.SessionBufferSize <= 0 {
		cfg.SessionBufferSize = int(localHello.SessionBufferBytes)
		if cfg.SessionBufferSize <= 0 {
			cfg.SessionBufferSize = DefaultSessionBufferBytes
		}
	}
	if cfg.NowFunc == nil {
		cfg.NowFunc = time.Now
	}

	effChunk := int(localHello.MaxChunkBytes)
	if effChunk <= 0 {
		effChunk = DefaultMaxChunkBytes
	}
	if cfg.CarrierMaxFrame > 0 && effChunk > cfg.CarrierMaxFrame {
		effChunk = cfg.CarrierMaxFrame
	}

	nextID := uint32(1)
	if cfg.Role == RoleServer {
		nextID = 2
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{
		cfg:              cfg,
		transport:        transport,
		codec:            cfg.Codec,
		ctx:              ctx,
		cancel:           cancel,
		closedCh:         make(chan struct{}),
		nextStreamID:     nextID,
		streams:          make(map[uint32]*Stream),
		pendingUnary:     make(map[uint32]chan unaryResponse),
		acceptCh:         make(chan *Stream, cfg.MaxStreams),
		negotiatedHello:  localHello,
		effectiveChunk:   effChunk,
		maxTotalStreams:  cfg.MaxStreams,
		reservedAdmin:    cfg.ReservedAdmin,
		maxTunnelStreams: cfg.MaxTunnelStreams,
		initialWindow:    cfg.InitialWindow,
		maxWindow:        cfg.MaxWindow,
		recvBudgetCap:    cfg.SessionBufferSize,
		sendBudgetCap:    DefaultSessionSendBufLimit,
		winStreams:       make(map[uint32]*Stream),
		schedNotify:      make(chan struct{}, 1),
	}
	s.lastActivity.Store(cfg.NowFunc().UnixNano())

	s.mu.Lock()
	s.armIdleTimerLocked()
	s.mu.Unlock()

	s.wg.Add(2)
	go s.readLoop()
	go s.sendPump()

	kaInterval := cfg.KeepaliveInterval
	if kaInterval == 0 {
		kaInterval = DefaultKeepaliveInterval
	}
	if kaInterval > 0 {
		s.wg.Add(1)
		go s.keepaliveLoop(kaInterval)
	}

	return s, nil
}

func (s *Session) Codec() *envelope.SessionCodec { return s.codec }
func (s *Session) CipherSuite() envelope.CipherSuite {
	return s.codec.Suite()
}

func (s *Session) NegotiatedHello() (MuxHello, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.negotiatedHello, s.helloNegotiated
}

func (s *Session) AppliedPolicyEpoch() uint16 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appliedPolicyEp
}

func (s *Session) effectiveMaxChunk() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.effectiveChunk <= 0 {
		return DefaultMaxChunkBytes
	}
	return s.effectiveChunk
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

func (s *Session) ActiveTunnelStreams() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeTunnelCnt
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
		s.activeTunnelCnt = 0
		pending := make([]chan unaryResponse, 0, len(s.pendingUnary))
		for id, ch := range s.pendingUnary {
			pending = append(pending, ch)
			delete(s.pendingUnary, id)
		}
		helloCh := s.pendingHello
		s.pendingHello = nil
		policyCh := s.pendingPolicy
		s.pendingPolicy = nil
		s.mu.Unlock()

		s.schedMu.Lock()
		for _, cf := range s.highCtrlQueue {
			if cf.done != nil {
				select {
				case cf.done <- err:
				default:
				}
			}
		}
		for _, cf := range s.ctrlQueue {
			if cf.done != nil {
				select {
				case cf.done <- err:
				default:
				}
			}
		}
		s.highCtrlQueue = nil
		s.ctrlQueue = nil
		s.dataRing = nil
		clear(s.winStreams)
		s.schedMu.Unlock()

		for _, st := range active {
			st.failSession(err)
		}
		for _, ch := range pending {
			select {
			case ch <- unaryResponse{err: err}:
			default:
			}
		}
		if helloCh != nil {
			select {
			case helloCh <- muxHelloResponse{err: err}:
			default:
			}
		}
		if policyCh != nil {
			select {
			case policyCh <- policySyncResponse{err: err}:
			default:
			}
		}
		signalChan(s.schedNotify)
	})
	return nil
}

// ExchangeMuxHello exchanges binary 29-byte MUX_HELLO on StreamID=0 and applies reconciled limits.
func (s *Session) ExchangeMuxHello(ctx context.Context, local MuxHello) (MuxHello, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return MuxHello{}, ErrSessionRevoked
	}
	if s.IsClosed() {
		return MuxHello{}, s.sessionErr()
	}

	respCh := make(chan muxHelloResponse, 1)
	s.mu.Lock()
	if s.IsClosed() {
		s.mu.Unlock()
		return MuxHello{}, s.sessionErr()
	}
	s.pendingHello = respCh
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.pendingHello == respCh {
			s.pendingHello = nil
		}
		if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
			s.armIdleTimerLocked()
		}
		s.mu.Unlock()
	}()

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     envelope.ModeMuxHello,
		streamID: 0,
		payload:  local.Encode(),
		highPrio: true,
	}); err != nil {
		return MuxHello{}, err
	}

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return MuxHello{}, resp.err
		}
		eff := ReconcileMuxHello(local, resp.hello, s.cfg.CarrierMaxFrame)
		s.applyNegotiatedHello(eff)
		return eff, nil
	case <-s.closedCh:
		return MuxHello{}, s.sessionErr()
	case <-ctx.Done():
		return MuxHello{}, ctx.Err()
	}
}

func (s *Session) applyNegotiatedHello(eff MuxHello) {
	s.mu.Lock()
	s.negotiatedHello = eff
	s.helloNegotiated = true
	if eff.MaxTotalStreams > 0 {
		s.maxTotalStreams = int(eff.MaxTotalStreams)
	}
	if eff.ReservedAdminStreams > 0 {
		s.reservedAdmin = int(eff.ReservedAdminStreams)
	}
	if eff.MaxTunnelStreams > 0 {
		s.maxTunnelStreams = int(eff.MaxTunnelStreams)
	}
	if eff.InitialWindowBytes > 0 {
		s.initialWindow = int(eff.InitialWindowBytes)
	}
	if eff.MaxWindowBytes > 0 {
		s.maxWindow = int(eff.MaxWindowBytes)
	}
	if eff.MaxChunkBytes > 0 {
		s.effectiveChunk = int(eff.MaxChunkBytes)
	}
	s.mu.Unlock()
}

// SendPolicySync sends a binary POLICY_SYNC frame on StreamID=0 and waits for the 2B AppliedPolicyEpoch ACK.
func (s *Session) SendPolicySync(ctx context.Context, binaryPolicy []byte) (uint16, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return 0, ErrSessionRevoked
	}
	if s.IsClosed() {
		return 0, s.sessionErr()
	}

	respCh := make(chan policySyncResponse, 1)
	s.mu.Lock()
	if s.IsClosed() {
		s.mu.Unlock()
		return 0, s.sessionErr()
	}
	s.pendingPolicy = respCh
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.pendingPolicy == respCh {
			s.pendingPolicy = nil
		}
		if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
			s.armIdleTimerLocked()
		}
		s.mu.Unlock()
	}()

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     envelope.ModePolicySync,
		streamID: 0,
		payload:  append([]byte(nil), binaryPolicy...),
		highPrio: true,
	}); err != nil {
		return 0, err
	}

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return 0, resp.err
		}
		s.mu.Lock()
		s.appliedPolicyEp = resp.epoch
		s.mu.Unlock()
		return resp.epoch, nil
	case <-s.closedCh:
		return 0, s.sessionErr()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (s *Session) OpenStream(ctx context.Context, target string, args map[string]any) (*Stream, error) {
	payload, err := EncodeGenericOpen(target, args)
	if err != nil {
		return nil, err
	}
	return s.openStreamInternal(ctx, StreamTargetGeneric, target, args, nil, payload)
}

func (s *Session) OpenTunnelStream(ctx context.Context, req TunnelOpenRequest) (*Stream, error) {
	payload, err := EncodeTunnelOpen(req)
	if err != nil {
		return nil, err
	}
	reqCopy := req
	return s.openStreamInternal(ctx, StreamTargetTunnel, "", nil, &reqCopy, payload)
}

func (s *Session) openStreamInternal(ctx context.Context, targetType uint8, target string, args map[string]any, tunnelReq *TunnelOpenRequest, payload []byte) (*Stream, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return nil, ErrSessionRevoked
	}
	if s.IsClosed() {
		return nil, s.sessionErr()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	if len(s.streams) >= s.maxTotalStreams {
		s.mu.Unlock()
		return nil, ErrMaxStreams
	}
	if targetType == StreamTargetTunnel {
		maxTunnel := min(s.maxTunnelStreams, s.maxTotalStreams-s.reservedAdmin)
		if s.activeTunnelCnt >= maxTunnel {
			s.mu.Unlock()
			return nil, ErrMaxStreams
		}
	}
	initWin := s.initialWindow
	maxWin := s.maxWindow
	if !s.tryReserveRecvBudget(initWin) {
		s.mu.Unlock()
		return nil, ErrBusy
	}
	id := s.nextStreamID
	s.nextStreamID += 2
	st := newStream(s, id, targetType, target, args, tunnelReq, initWin, maxWin)
	s.streams[id] = st
	if targetType == StreamTargetTunnel {
		s.activeTunnelCnt++
	}
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     envelope.ModeStreamOpen,
		streamID: id,
		payload:  payload,
		highPrio: true,
	}); err != nil {
		st.cleanupAndRemove()
		return nil, err
	}
	return st, nil
}

func (s *Session) AcceptStream(ctx context.Context) (*Stream, error) {
	select {
	case st := <-s.acceptCh:
		return st, nil
	case <-s.closedCh:
		return nil, s.sessionErr()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Session) SendKeepalive(ctx context.Context) error {
	return s.enqueueControlWait(ctx, controlFrame{
		mode:     envelope.ModeKeepalive,
		streamID: 0,
		highPrio: true,
		waitAck:  true,
	})
}

// ExchangeUnary sends a StreamID=0 ModeUnaryRPC frame carrying [4B ReqID BE][plaintext]
// and returns the correlated response header and payload.
func (s *Session) ExchangeUnary(ctx context.Context, mode, flags uint8, plaintext []byte) (envelope.SessionHeader, []byte, error) {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		_ = s.closeWithErr(ErrSessionRevoked)
		return envelope.SessionHeader{}, nil, ErrSessionRevoked
	}
	if s.IsClosed() {
		return envelope.SessionHeader{}, nil, s.sessionErr()
	}

	reqID := s.nextReqID.Add(1)
	respCh := make(chan unaryResponse, 1)

	s.mu.Lock()
	if s.IsClosed() {
		s.mu.Unlock()
		return envelope.SessionHeader{}, nil, s.sessionErr()
	}
	s.pendingUnary[reqID] = respCh
	s.stopIdleTimerLocked()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pendingUnary, reqID)
		if len(s.streams) == 0 && len(s.pendingUnary) == 0 && !s.IsClosed() {
			s.armIdleTimerLocked()
		}
		s.mu.Unlock()
	}()

	framed := make([]byte, 4+len(plaintext))
	binary.BigEndian.PutUint32(framed[:4], reqID)
	copy(framed[4:], plaintext)

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     mode,
		flags:    flags & 0x0f,
		streamID: 0,
		payload:  framed,
		highPrio: true,
	}); err != nil {
		return envelope.SessionHeader{}, nil, err
	}

	select {
	case resp := <-respCh:
		return resp.hdr, resp.plain, resp.err
	case <-s.closedCh:
		return envelope.SessionHeader{}, nil, s.sessionErr()
	case <-ctx.Done():
		return envelope.SessionHeader{}, nil, ctx.Err()
	}
}

func (s *Session) sessionErr() error {
	if s.closeErr != nil {
		return s.closeErr
	}
	return ErrSessionClosed
}

func (s *Session) tryReserveRecvBudget(bytes int) bool {
	if bytes <= 0 {
		return true
	}
	s.recvBudgetMu.Lock()
	defer s.recvBudgetMu.Unlock()
	if s.recvBudgetUsed+bytes > s.recvBudgetCap {
		return false
	}
	s.recvBudgetUsed += bytes
	return true
}

func (s *Session) releaseRecvBudget(bytes int) {
	if bytes <= 0 {
		return
	}
	s.recvBudgetMu.Lock()
	s.recvBudgetUsed -= bytes
	if s.recvBudgetUsed < 0 {
		s.recvBudgetUsed = 0
	}
	s.recvBudgetMu.Unlock()
}

func (s *Session) availableSendBudget() int {
	s.sendBudgetMu.Lock()
	defer s.sendBudgetMu.Unlock()
	rem := s.sendBudgetCap - s.sendBudgetUsed
	if rem < 0 {
		return 0
	}
	return rem
}

func (s *Session) tryReserveSendBudget(bytes int) bool {
	if bytes <= 0 {
		return true
	}
	s.sendBudgetMu.Lock()
	defer s.sendBudgetMu.Unlock()
	if s.sendBudgetUsed+bytes > s.sendBudgetCap {
		return false
	}
	s.sendBudgetUsed += bytes
	return true
}

func (s *Session) releaseSendBudget(bytes int) {
	if bytes <= 0 {
		return
	}
	s.sendBudgetMu.Lock()
	s.sendBudgetUsed -= bytes
	if s.sendBudgetUsed < 0 {
		s.sendBudgetUsed = 0
	}
	s.sendBudgetMu.Unlock()

	s.mu.Lock()
	for _, st := range s.streams {
		signalChan(st.sendNotify)
	}
	s.mu.Unlock()
}

func (s *Session) removeStream(id uint32, isTunnel bool) {
	s.mu.Lock()
	if _, existed := s.streams[id]; existed {
		delete(s.streams, id)
		if isTunnel && s.activeTunnelCnt > 0 {
			s.activeTunnelCnt--
		}
	}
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

func (s *Session) enqueueControl(cf controlFrame) error {
	if s.IsClosed() {
		return s.sessionErr()
	}
	s.schedMu.Lock()
	if s.IsClosed() {
		s.schedMu.Unlock()
		return s.sessionErr()
	}
	if cf.highPrio {
		s.highCtrlQueue = append(s.highCtrlQueue, cf)
	} else {
		s.ctrlQueue = append(s.ctrlQueue, cf)
	}
	s.schedMu.Unlock()
	signalChan(s.schedNotify)
	return nil
}

func (s *Session) enqueueControlWait(ctx context.Context, cf controlFrame) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cf.done = make(chan error, 1)
	if err := s.enqueueControl(cf); err != nil {
		return err
	}
	select {
	case err := <-cf.done:
		return err
	case <-s.closedCh:
		return s.sessionErr()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Session) scheduleWindowUpdate(st *Stream) {
	if s.IsClosed() {
		return
	}
	s.schedMu.Lock()
	if !s.IsClosed() {
		s.winStreams[st.id] = st
	}
	s.schedMu.Unlock()
	signalChan(s.schedNotify)
}

func (s *Session) enqueueStreamData(st *Stream) {
	if s.IsClosed() {
		return
	}
	s.schedMu.Lock()
	if !s.IsClosed() && !st.inSendRing {
		st.inSendRing = true
		s.dataRing = append(s.dataRing, st)
	}
	s.schedMu.Unlock()
	signalChan(s.schedNotify)
}

// sendPump is the single goroutine that seals 25B NNEP/3.0 frames in strict monotonic seq order
// using a two-level fair scheduler (control intents > round-robin data chunks with 2ms/512KiB cap).
func (s *Session) sendPump() {
	defer s.wg.Done()
	for {
		if !s.pumpOnce() {
			select {
			case <-s.schedNotify:
			case <-s.closedCh:
				return
			}
		}
		if s.IsClosed() {
			return
		}
	}
}

func (s *Session) pumpOnce() bool {
	didWork := false
	// Level 1a: high-priority control queue
	for {
		s.schedMu.Lock()
		if len(s.highCtrlQueue) == 0 {
			s.schedMu.Unlock()
			break
		}
		cf := s.highCtrlQueue[0]
		s.highCtrlQueue[0] = controlFrame{}
		s.highCtrlQueue = s.highCtrlQueue[1:]
		if len(s.highCtrlQueue) == 0 {
			s.highCtrlQueue = nil
		}
		s.schedMu.Unlock()

		didWork = true
		err := s.writeEncodedFrame(cf.mode, cf.flags, cf.streamID, cf.payload, nil, cf.waitAck)
		if cf.done != nil {
			cf.done <- err
		}
		if err != nil {
			_ = s.closeWithErr(err)
			return false
		}
	}

	// Level 1b: coalesced WINDOW updates
	s.schedMu.Lock()
	var winList []*Stream
	if len(s.winStreams) > 0 {
		winList = make([]*Stream, 0, len(s.winStreams))
		for id, st := range s.winStreams {
			winList = append(winList, st)
			delete(s.winStreams, id)
		}
	}
	s.schedMu.Unlock()
	for _, st := range winList {
		credit := st.takePendingWinCredit()
		if credit == 0 {
			continue
		}
		didWork = true
		var buf [4]byte
		binary.BigEndian.PutUint32(buf[:], credit)
		if err := s.writeEncodedFrame(envelope.ModeStreamWindow, 0, st.id, buf[:], nil, false); err != nil {
			_ = s.closeWithErr(err)
			return false
		}
	}

	// Level 1c: normal control queue
	for {
		s.schedMu.Lock()
		if len(s.ctrlQueue) == 0 {
			s.schedMu.Unlock()
			break
		}
		cf := s.ctrlQueue[0]
		s.ctrlQueue[0] = controlFrame{}
		s.ctrlQueue = s.ctrlQueue[1:]
		if len(s.ctrlQueue) == 0 {
			s.ctrlQueue = nil
		}
		s.schedMu.Unlock()

		didWork = true
		err := s.writeEncodedFrame(cf.mode, cf.flags, cf.streamID, cf.payload, nil, cf.waitAck)
		if cf.done != nil {
			cf.done <- err
		}
		if err != nil {
			_ = s.closeWithErr(err)
			return false
		}
	}

	// Level 2: round-robin data streams bounded by 2ms time slice and 512KiB batch cap
	start := time.Now()
	batchBytes := 0
	for batchBytes < pumpBatchMaxBytes && time.Since(start) < pumpBatchMaxDuration {
		s.schedMu.Lock()
		if len(s.highCtrlQueue) > 0 || len(s.winStreams) > 0 {
			s.schedMu.Unlock()
			return true
		}
		if len(s.dataRing) == 0 {
			s.schedMu.Unlock()
			break
		}
		st := s.dataRing[0]
		s.dataRing[0] = nil
		s.dataRing = s.dataRing[1:]
		st.inSendRing = false
		if len(s.dataRing) == 0 {
			s.dataRing = nil
		}
		s.schedMu.Unlock()

		chunk, sendFIN, hasMore := st.popNextSendChunk()
		if chunk.slab != nil {
			didWork = true
			batchBytes += chunk.n
			err := s.writeEncodedFrame(envelope.ModeStreamData, 0, st.id, nil, &chunk, false)
			chunk.slab.Release()
			s.releaseSendBudget(chunk.n)
			signalChan(st.sendNotify)
			if err != nil {
				_ = s.closeWithErr(err)
				return false
			}
		} else if sendFIN {
			didWork = true
			err := s.writeEncodedFrame(envelope.ModeStreamClose, envelope.SessFlagFIN, st.id, nil, nil, false)
			if err != nil {
				_ = s.closeWithErr(err)
				return false
			}
			st.afterFINSent()
		}

		if hasMore {
			s.enqueueStreamData(st)
		}
	}

	return didWork
}

func (s *Session) writeEncodedFrame(mode, flags uint8, streamID uint32, payload []byte, slabChunk *sendChunk, waitAck bool) error {
	if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
		return ErrSessionRevoked
	}
	if s.IsClosed() {
		return s.sessionErr()
	}
	if s.cfg.Role == RoleServer {
		flags |= envelope.SessFlagResponse
	}

	var wire []byte
	var err error
	if slabChunk != nil {
		wire, err = s.codec.SealInPlace(slabChunk.slab, mode, flags, streamID, slabChunk.n)
	} else {
		wire, err = s.codec.SealFrame(mode, flags, streamID, payload)
	}
	if err != nil {
		return err
	}

	s.lastActivity.Store(s.cfg.NowFunc().UnixNano())
	if s.codec.NeedsReconnect() && s.cfg.OnReconnectNeeded != nil && s.reconnectSig.CompareAndSwap(false, true) {
		go s.cfg.OnReconnectNeeded()
	}

	if qt, ok := s.transport.(QueuedFrameTransport); ok {
		doneCh, enqErr := qt.EnqueueFrame(s.ctx, wire)
		if enqErr != nil {
			return enqErr
		}
		if !waitAck {
			return nil
		}
		select {
		case err := <-doneCh:
			return err
		case <-s.closedCh:
			return s.sessionErr()
		}
	}
	return s.transport.WriteFrame(s.ctx, wire)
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

		hdr, plain, err := s.codec.OpenInPlace(wire)
		if err != nil {
			_ = s.closeWithErr(err)
			return
		}
		s.lastActivity.Store(s.cfg.NowFunc().UnixNano())
		if s.codec.NeedsReconnect() && s.cfg.OnReconnectNeeded != nil && s.reconnectSig.CompareAndSwap(false, true) {
			go s.cfg.OnReconnectNeeded()
		}

		if err := s.dispatchFrame(hdr, plain); err != nil {
			_ = s.closeWithErr(err)
			return
		}
	}
}

func (s *Session) dispatchFrame(hdr envelope.SessionHeader, plain []byte) error {
	if hdr.StreamID == 0 {
		switch hdr.Mode {
		case envelope.ModeKeepalive:
			return nil

		case envelope.ModeMuxHello:
			peerHello, err := DecodeMuxHello(plain)
			if err != nil {
				return err
			}
			if s.cfg.Role == RoleClient {
				s.mu.Lock()
				ch := s.pendingHello
				s.pendingHello = nil
				s.mu.Unlock()
				if ch != nil {
					ch <- muxHelloResponse{hello: peerHello}
				}
				return nil
			}
			local := DefaultControllerMuxHello()
			if s.cfg.LocalHello != nil {
				local = *s.cfg.LocalHello
			}
			if s.cfg.MuxHelloHandler != nil {
				var hErr error
				local, hErr = s.cfg.MuxHelloHandler(s.ctx, peerHello)
				if hErr != nil {
					return hErr
				}
			}
			eff := ReconcileMuxHello(local, peerHello, s.cfg.CarrierMaxFrame)
			s.applyNegotiatedHello(eff)
			return s.enqueueControl(controlFrame{
				mode:     envelope.ModeMuxHello,
				flags:    envelope.SessFlagResponse,
				streamID: 0,
				payload:  local.Encode(),
				highPrio: true,
			})

		case envelope.ModePolicySync:
			if s.cfg.Role == RoleClient {
				if len(plain) < 2 {
					return errors.New("mux: truncated POLICY_SYNC ACK")
				}
				epoch := binary.BigEndian.Uint16(plain[0:2])
				s.mu.Lock()
				ch := s.pendingPolicy
				s.pendingPolicy = nil
				s.mu.Unlock()
				if ch != nil {
					ch <- policySyncResponse{epoch: epoch}
				}
				return nil
			}
			var appliedEpoch uint16
			if len(plain) >= 2 {
				appliedEpoch = binary.BigEndian.Uint16(plain[0:2])
			}
			if s.cfg.PolicySyncHandler != nil {
				var err error
				appliedEpoch, err = s.cfg.PolicySyncHandler(s.ctx, append([]byte(nil), plain...))
				if err != nil {
					return err
				}
			}
			s.mu.Lock()
			s.appliedPolicyEp = appliedEpoch
			s.mu.Unlock()
			var ack [2]byte
			binary.BigEndian.PutUint16(ack[:], appliedEpoch)
			return s.enqueueControl(controlFrame{
				mode:     envelope.ModePolicySync,
				flags:    envelope.SessFlagResponse,
				streamID: 0,
				payload:  ack[:],
				highPrio: true,
			})

		case envelope.ModeUnaryRPC:
			if len(plain) < 4 {
				return errors.New("mux: truncated StreamID=0 UnaryRPC frame")
			}
			reqID := binary.BigEndian.Uint32(plain[:4])
			body := append([]byte(nil), plain[4:]...)
			if s.cfg.Role == RoleClient {
				s.mu.Lock()
				respCh, ok := s.pendingUnary[reqID]
				if ok {
					delete(s.pendingUnary, reqID)
				}
				s.mu.Unlock()
				if ok {
					respCh <- unaryResponse{hdr: hdr, plain: body}
				}
				return nil
			}
			if s.cfg.UnaryHandler == nil {
				return nil
			}
			reqMap, err := ntlv.DecodeMap(body)
			if err != nil {
				return err
			}
			s.wg.Go(func() {
				respMap, respFlags, hErr := s.cfg.UnaryHandler(s.ctx, reqMap)
				if hErr != nil {
					respMap = map[string]any{"status": "error", "error": hErr.Error()}
					respFlags |= envelope.SessFlagError
				}
				respBytes, encErr := ntlv.EncodeMap(respMap)
				if encErr != nil {
					return
				}
				framed := make([]byte, 4+len(respBytes))
				binary.BigEndian.PutUint32(framed[:4], reqID)
				copy(framed[4:], respBytes)
				_ = s.enqueueControl(controlFrame{
					mode:     envelope.ModeUnaryRPC,
					flags:    respFlags & 0x0f,
					streamID: 0,
					payload:  framed,
					highPrio: true,
				})
			})
			return nil
		default:
			return nil
		}
	}

	switch hdr.Mode {
	case envelope.ModeStreamOpen:
		if len(plain) < 2 {
			_ = s.enqueueControl(controlFrame{
				mode:     envelope.ModeStreamReset,
				flags:    envelope.SessFlagError,
				streamID: hdr.StreamID,
				payload:  EncodeReset(ResetCodeProtocolError, "truncated OPEN payload"),
				highPrio: true,
			})
			return nil
		}
		targetType := plain[0]
		var target string
		var args map[string]any
		var tunnelReq *TunnelOpenRequest
		switch targetType {
		case StreamTargetGeneric:
			var err error
			target, args, err = DecodeGenericOpen(plain)
			if err != nil {
				_ = s.enqueueControl(controlFrame{
					mode:     envelope.ModeStreamReset,
					flags:    envelope.SessFlagError,
					streamID: hdr.StreamID,
					payload:  EncodeReset(ResetCodeProtocolError, err.Error()),
					highPrio: true,
				})
				return nil
			}
		case StreamTargetTunnel:
			parsed, err := DecodeTunnelOpen(plain)
			if err != nil {
				_ = s.enqueueControl(controlFrame{
					mode:     envelope.ModeStreamReset,
					flags:    envelope.SessFlagError,
					streamID: hdr.StreamID,
					payload:  EncodeReset(ResetCodeInvalidArgument, err.Error()),
					highPrio: true,
				})
				return nil
			}
			tunnelReq = &parsed
		default:
			_ = s.enqueueControl(controlFrame{
				mode:     envelope.ModeStreamReset,
				flags:    envelope.SessFlagError,
				streamID: hdr.StreamID,
				payload:  EncodeReset(ResetCodeProtocolError, fmt.Sprintf("unsupported OPEN target type 0x%02x", targetType)),
				highPrio: true,
			})
			return nil
		}

		wantOdd := s.cfg.Role == RoleServer
		if hdr.StreamID == 0 || (hdr.StreamID%2 == 1) != wantOdd {
			_ = s.enqueueControl(controlFrame{
				mode:     envelope.ModeStreamReset,
				flags:    envelope.SessFlagError,
				streamID: hdr.StreamID,
				payload:  EncodeReset(ResetCodeProtocolError, fmt.Sprintf("invalid peer stream id parity %d", hdr.StreamID)),
				highPrio: true,
			})
			return nil
		}

		s.mu.Lock()
		if _, exists := s.streams[hdr.StreamID]; exists {
			s.mu.Unlock()
			return errors.New("mux: duplicate stream id")
		}
		if len(s.streams) >= s.maxTotalStreams {
			s.mu.Unlock()
			_ = s.enqueueControl(controlFrame{
				mode:     envelope.ModeStreamReset,
				flags:    envelope.SessFlagError,
				streamID: hdr.StreamID,
				payload:  EncodeReset(ResetCodeStreamLimit, "concurrent stream limit exceeded"),
				highPrio: true,
			})
			return nil
		}
		if targetType == StreamTargetTunnel {
			maxTunnel := min(s.maxTunnelStreams, s.maxTotalStreams-s.reservedAdmin)
			if s.activeTunnelCnt >= maxTunnel {
				s.mu.Unlock()
				_ = s.enqueueControl(controlFrame{
					mode:     envelope.ModeStreamReset,
					flags:    envelope.SessFlagError,
					streamID: hdr.StreamID,
					payload:  EncodeReset(ResetCodeStreamLimit, "tunnel stream limit exceeded"),
					highPrio: true,
				})
				return nil
			}
		}
		initWin := s.initialWindow
		maxWin := s.maxWindow
		if !s.tryReserveRecvBudget(initWin) {
			s.mu.Unlock()
			_ = s.enqueueControl(controlFrame{
				mode:     envelope.ModeStreamReset,
				flags:    envelope.SessFlagError,
				streamID: hdr.StreamID,
				payload:  EncodeReset(ResetCodeBusy, "session receive buffer budget exhausted"),
				highPrio: true,
			})
			return nil
		}
		st := newStream(s, hdr.StreamID, targetType, target, args, tunnelReq, initWin, maxWin)
		s.streams[hdr.StreamID] = st
		if targetType == StreamTargetTunnel {
			s.activeTunnelCnt++
		}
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
		fin := (hdr.Flags & envelope.SessFlagFIN) != 0
		if err := st.pushData(plain, fin); err != nil {
			_ = s.enqueueControl(controlFrame{
				mode:     envelope.ModeStreamReset,
				flags:    envelope.SessFlagError,
				streamID: hdr.StreamID,
				payload:  EncodeReset(ResetCodeWindowViolation, err.Error()),
				highPrio: true,
			})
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
		if err := st.addSendWindow(binary.BigEndian.Uint32(plain)); err != nil {
			_ = st.AbortLocal(ResetCodeWindowViolation, err.Error())
		}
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
		codeU16, msg, decErr := DecodeReset(plain)
		if decErr != nil {
			st.handleRemoteReset(&StreamResetError{CodeUint16: ResetCodeProtocolError, Code: ResetCodeName(ResetCodeProtocolError), Message: decErr.Error()})
			return nil //nolint:nilerr // malformed RESET payload is handled on the stream without tearing down the session
		}
		st.handleRemoteReset(&StreamResetError{
			CodeUint16: codeU16,
			Code:       ResetCodeName(codeU16),
			Message:    msg,
		})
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

func (s *Session) keepaliveLoop(interval time.Duration) {
	defer s.wg.Done()
	checkEvery := min(interval/2, 5*time.Second)
	if checkEvery < 10*time.Millisecond {
		checkEvery = interval
	}
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if s.ActiveStreams() == 0 && s.cfg.KeepaliveInterval == 0 {
				continue
			}
			last := time.Unix(0, s.lastActivity.Load())
			if s.cfg.NowFunc().Sub(last) < interval {
				continue
			}
			if err := s.enqueueControl(controlFrame{
				mode:     envelope.ModeKeepalive,
				streamID: 0,
				highPrio: true,
			}); err != nil {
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
