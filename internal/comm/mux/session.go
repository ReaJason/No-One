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
	pumpBatchMaxBytes    = 1024 * 1024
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

// FrameTransport delivers complete encrypted NNEP/4.0 wire frames.
type FrameTransport interface {
	ReadFrame(ctx context.Context) ([]byte, error)
	WriteFrame(ctx context.Context, wire []byte) error
	Close() error
}

// SlabFrameTransport is optionally implemented by transports that read inbound
// session frames directly into a pooled envelope.Slab with zero extra copying.
type SlabFrameTransport interface {
	ReadFrameSlab(ctx context.Context) (*envelope.Slab, []byte, error)
}

// QueuedFrameTransport is optionally implemented by pipelined transports (such as binary HTTPDuplex and WebSocket).
type QueuedFrameTransport interface {
	EnqueueFrame(ctx context.Context, wire []byte) (<-chan error, error)
}

// QueuedSlabTransport is optionally implemented by pipelined transports that retain
// outbound envelope.Slab buffers until network write completion without copying wire bytes.
type QueuedSlabTransport interface {
	EnqueueSlabFrame(ctx context.Context, slab *envelope.Slab, wire []byte, needAck bool) (<-chan error, error)
}

// CoalescingFrameTransport is optionally implemented by transports (such as WebSocket)
// that can pack multiple NNEP/4.0 session frames into a single carrier message once negotiated.
type CoalescingFrameTransport interface {
	SetCoalesceFrames(enabled bool)
}

type UnaryHandler func(ctx context.Context, req map[string]any) (map[string]any, uint8, error)
type MuxHelloHandler func(ctx context.Context, peer MuxHello) (MuxHello, error)
type PolicySyncHandler func(ctx context.Context, rawPolicy []byte) (uint16, error)

type Config struct {
	Role                 Role
	Codec                *envelope.SessionCodec
	LocalHello           *MuxHello
	CarrierMaxFrame      int
	InitialWindow        int
	MaxWindow            int
	MaxStreams           int
	MaxTunnelStreams     int
	ReservedAdmin        int
	SessionBufferSize    int
	IdleTimeout          time.Duration
	KeepaliveInterval    time.Duration
	KeepaliveWhenIdle    bool
	NowFunc              func() time.Time
	CheckRevoked         func() bool
	OnReconnectNeeded    func()
	UnaryHandler         UnaryHandler
	MuxHelloHandler      MuxHelloHandler
	PolicySyncHandler    PolicySyncHandler
	ReverseAcceptHandler func(*Stream)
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

	mu               sync.RWMutex
	nextStreamID     uint32
	streams          map[uint32]*Stream
	activeTunnelCnt  int
	pendingUnary     map[uint32]chan unaryResponse
	pendingHello     chan muxHelloResponse
	pendingPolicy    chan policySyncResponse
	bindHandlers     map[uint32]func(*Stream)
	reverseHandler   func(*Stream)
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

	sendBudgetCap     int64
	sendBudgetUsed    atomic.Int64
	sendBudgetWaiters atomic.Int32
	budgetNotify      chan struct{}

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
		return nil, errors.New("mux: NNEP/4.0 SessionCodec is required")
	}
	localHello := DefaultControllerMuxHello()
	if cfg.LocalHello != nil {
		localHello = *cfg.LocalHello
	}
	if _, ok := transport.(CoalescingFrameTransport); ok && cfg.LocalHello == nil {
		localHello.Flags |= MuxHelloFlagCoalescedFrames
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
		bindHandlers:     make(map[uint32]func(*Stream)),
		reverseHandler:   cfg.ReverseAcceptHandler,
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
		budgetNotify:     make(chan struct{}, 1),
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
func (s *Session) CarrierMaxFrame() int { return s.cfg.CarrierMaxFrame }

func (s *Session) NegotiatedHello() (MuxHello, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.negotiatedHello, s.helloNegotiated
}

func (s *Session) AppliedPolicyEpoch() uint16 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.appliedPolicyEp
}

func (s *Session) SetAppliedPolicyEpoch(epoch uint16) {
	s.mu.Lock()
	s.appliedPolicyEp = epoch
	s.mu.Unlock()
}

func (s *Session) ApplyInlineMuxHello(local, peer MuxHello) MuxHello {
	eff := ReconcileMuxHello(local, peer, s.cfg.CarrierMaxFrame)
	s.applyNegotiatedHello(eff)
	return eff
}

func (s *Session) streamGzipEnabled() bool {
	s.mu.RLock()
	enabled := s.helloNegotiated && (s.negotiatedHello.Flags&MuxHelloFlagStreamGzip) != 0
	s.mu.RUnlock()
	return enabled
}

func (s *Session) effectiveMaxChunk() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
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
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.streams)
}

func (s *Session) ActiveTunnelStreams() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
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
		signalChan(s.budgetNotify)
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
	if ct, ok := s.transport.(CoalescingFrameTransport); ok {
		ct.SetCoalesceFrames((eff.Flags & MuxHelloFlagCoalescedFrames) != 0)
	}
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

// SendTunnelOpenAck emits an empty high-priority ModeStreamOpen|SessFlagResponse control frame
// confirming target TCP connection establishment without consuming stream data window bytes.
func (s *Session) SendTunnelOpenAck(streamID uint32) error {
	return s.enqueueControl(controlFrame{
		mode:     envelope.ModeStreamOpen,
		flags:    envelope.SessFlagResponse,
		streamID: streamID,
		highPrio: true,
	})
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

func (s *Session) OpenPTYStream(ctx context.Context, req PtyOpenRequest) (*Stream, error) {
	payload, err := EncodePtyOpen(req)
	if err != nil {
		return nil, err
	}
	st, err := s.openStreamInternal(ctx, StreamTargetPTY, "cmd.pty", nil, nil, payload)
	if err != nil {
		return nil, err
	}
	reqCopy := req
	st.mu.Lock()
	st.ptyOpen = &reqCopy
	st.mu.Unlock()
	return st, nil
}

func (s *Session) OpenUDPTunnelStream(ctx context.Context, req UDPOpenRequest) (*Stream, error) {
	payload, err := EncodeUDPOpen(req)
	if err != nil {
		return nil, err
	}
	st, err := s.openStreamInternal(ctx, StreamTargetUDPTunnel, "", nil, nil, payload)
	if err != nil {
		return nil, err
	}
	reqCopy := req
	st.mu.Lock()
	st.udpOpen = &reqCopy
	st.mu.Unlock()
	return st, nil
}

func (s *Session) OpenReverseAcceptStream(ctx context.Context, info ReverseAcceptInfo) (*Stream, error) {
	payload, err := EncodeReverseAccept(info)
	if err != nil {
		return nil, err
	}
	st, err := s.openStreamInternal(ctx, StreamTargetReverseAccept, "", nil, nil, payload)
	if err != nil {
		return nil, err
	}
	infoCopy := info
	st.mu.Lock()
	st.reverseAccept = &infoCopy
	st.mu.Unlock()
	return st, nil
}

func (s *Session) RegisterReverseBindHandler(bindID uint32, fn func(*Stream)) {
	if s == nil || bindID == 0 || fn == nil {
		return
	}
	s.mu.Lock()
	if s.bindHandlers == nil {
		s.bindHandlers = make(map[uint32]func(*Stream))
	}
	s.bindHandlers[bindID] = fn
	s.mu.Unlock()
}

func (s *Session) UnregisterReverseBindHandler(bindID uint32) {
	if s == nil || bindID == 0 {
		return
	}
	s.mu.Lock()
	delete(s.bindHandlers, bindID)
	s.mu.Unlock()
}

func (s *Session) BindOpen(ctx context.Context, req BindOpenRequest) (BindAckResponse, error) {
	if req.BindID == 0 {
		return BindAckResponse{}, errors.New("mux: bind_id must be non-zero")
	}
	if req.BindHost == "" {
		req.BindHost = "0.0.0.0"
	}
	if err := ValidateTunnelHost(req.BindHost); err != nil {
		return BindAckResponse{}, err
	}
	body, err := ntlv.EncodeMap(map[string]any{
		"op":            "bind_open",
		"bind_id":       int64(req.BindID),
		"bind_host":     req.BindHost,
		"bind_port":     int32(req.BindPort),
		"target_host":   req.TargetHost,
		"target_port":   int32(req.TargetPort),
		"single_accept": req.SingleAccept,
	})
	if err != nil {
		return BindAckResponse{}, err
	}
	_, respPlain, err := s.ExchangeUnary(ctx, envelope.ModeUnaryRPC, 0, body)
	if err != nil {
		return BindAckResponse{}, err
	}
	respMap, err := ntlv.DecodeMap(respPlain)
	if err != nil {
		return BindAckResponse{}, err
	}
	ack := BindAckResponse{
		BindID: req.BindID,
	}
	if v, ok := ntlv.GetInt64(respMap, "bind_id"); ok && v > 0 {
		ack.BindID = uint32(v)
	}
	if v, ok := ntlv.GetBool(respMap, "ok"); ok {
		ack.OK = v
	} else {
		op, _ := ntlv.GetString(respMap, "op")
		st, _ := ntlv.GetString(respMap, "status")
		if st == "ok" && op == "bind_ack" {
			ack.OK = true
		}
	}
	ack.BoundHost, _ = ntlv.GetString(respMap, "bound_host")
	if v, ok := ntlv.GetInt64(respMap, "bound_port"); ok && v >= 0 && v <= 65535 {
		ack.BoundPort = uint16(v)
	}
	ack.ErrorCode, _ = ntlv.GetString(respMap, "error_code")
	ack.ErrorMessage, _ = ntlv.GetString(respMap, "error_message")
	if ack.ErrorMessage == "" {
		ack.ErrorMessage, _ = ntlv.GetString(respMap, "error_detail")
	}
	if !ack.OK && ack.ErrorMessage == "" {
		ack.ErrorMessage = ack.ErrorCode
	}
	return ack, nil
}

func (s *Session) BindClose(ctx context.Context, bindID uint32) error {
	if bindID == 0 {
		return errors.New("mux: bind_id must be non-zero")
	}
	body, err := ntlv.EncodeMap(map[string]any{
		"op":      "bind_close",
		"bind_id": int64(bindID),
	})
	if err != nil {
		return err
	}
	_, _, err = s.ExchangeUnary(ctx, envelope.ModeUnaryRPC, 0, body)
	return err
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
	isTunnelSlot := targetType == StreamTargetTunnel || targetType == StreamTargetUDPTunnel || targetType == StreamTargetReverseAccept
	if isTunnelSlot {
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
	if isTunnelSlot {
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

	sendFlags := flags & 0x0f
	if (sendFlags&envelope.SessFlagGzip) == 0 && s.streamGzipEnabled() && len(framed) >= envelope.MinGzipBytes {
		if comp, ok := envelope.TryCompressGzipAdaptive(framed); ok {
			framed = comp
			sendFlags |= envelope.SessFlagGzip
		}
	}

	if err := s.enqueueControlWait(ctx, controlFrame{
		mode:     mode,
		flags:    sendFlags,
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
	rem := s.sendBudgetCap - s.sendBudgetUsed.Load()
	if rem < 0 {
		return 0
	}
	return int(rem)
}

func (s *Session) tryReserveSendBudget(bytes int) bool {
	if bytes <= 0 {
		return true
	}
	b := int64(bytes)
	for {
		cur := s.sendBudgetUsed.Load()
		if cur+b > s.sendBudgetCap {
			return false
		}
		if s.sendBudgetUsed.CompareAndSwap(cur, cur+b) {
			return true
		}
	}
}

func (s *Session) releaseSendBudget(bytes int) {
	if bytes <= 0 {
		return
	}
	b := int64(bytes)
	for {
		cur := s.sendBudgetUsed.Load()
		next := max(cur-b, 0)
		if s.sendBudgetUsed.CompareAndSwap(cur, next) {
			break
		}
	}
	if s.sendBudgetWaiters.Load() > 0 {
		signalChan(s.budgetNotify)
	}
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
		s.mu.RLock()
		empty := len(s.streams) == 0 && len(s.pendingUnary) == 0
		s.mu.RUnlock()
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

// sendPump is the single goroutine that seals 25B NNEP/4.0 frames in strict monotonic seq order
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
	gzipEnabled := s.streamGzipEnabled()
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
			var err error
			sentCompressed := false
			if gzipEnabled && st.shouldTryCompress(chunk.n) {
				raw := chunk.slab.PayloadSlice(chunk.n)
				if comp, ok := envelope.TryCompressGzipAdaptive(raw); ok {
					st.onCompressResult(true)
					compSlab := envelope.AcquireSlab(len(comp))
					copy(compSlab.PayloadSlice(len(comp)), comp)
					compChunk := sendChunk{slab: compSlab, n: len(comp)}
					err = s.writeEncodedFrame(envelope.ModeStreamData, envelope.SessFlagGzip, st.id, nil, &compChunk, false)
					compSlab.Release()
					sentCompressed = true
				} else {
					st.onCompressResult(false)
				}
			}
			if !sentCompressed {
				err = s.writeEncodedFrame(envelope.ModeStreamData, 0, st.id, nil, &chunk, false)
			}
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

	var (
		activeSlab *envelope.Slab
		ownSlab    bool
		payloadLen int
	)
	if slabChunk != nil && slabChunk.slab != nil {
		activeSlab = slabChunk.slab
		payloadLen = slabChunk.n
	} else {
		payloadLen = len(payload)
		if payloadLen <= envelope.MaxFramePayloadBytes {
			activeSlab = envelope.AcquireSlab(payloadLen)
			ownSlab = true
			if payloadLen > 0 {
				copy(activeSlab.PayloadSlice(payloadLen), payload)
			}
		}
	}
	if ownSlab {
		defer activeSlab.Release()
	}

	var (
		wire []byte
		err  error
	)
	if activeSlab != nil {
		wire, err = s.codec.SealInPlace(activeSlab, mode, flags, streamID, payloadLen)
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

	if activeSlab != nil {
		if qst, ok := s.transport.(QueuedSlabTransport); ok {
			doneCh, enqErr := qst.EnqueueSlabFrame(s.ctx, activeSlab, wire, waitAck)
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
	slabTr, hasSlabTr := s.transport.(SlabFrameTransport)
	for {
		var (
			slab *envelope.Slab
			wire []byte
			err  error
		)
		if hasSlabTr {
			slab, wire, err = slabTr.ReadFrameSlab(s.ctx)
		} else {
			wire, err = s.transport.ReadFrame(s.ctx)
		}
		if err != nil {
			if slab != nil {
				slab.Release()
			}
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			_ = s.closeWithErr(err)
			return
		}
		if s.cfg.CheckRevoked != nil && s.cfg.CheckRevoked() {
			if slab != nil {
				slab.Release()
			}
			_ = s.closeWithErr(ErrSessionRevoked)
			return
		}

		hdr, plain, err := s.codec.OpenInPlace(wire)
		if err != nil {
			if slab != nil {
				slab.Release()
			}
			_ = s.closeWithErr(err)
			return
		}
		s.lastActivity.Store(s.cfg.NowFunc().UnixNano())
		if s.codec.NeedsReconnect() && s.cfg.OnReconnectNeeded != nil && s.reconnectSig.CompareAndSwap(false, true) {
			go s.cfg.OnReconnectNeeded()
		}

		if err := s.dispatchFrame(hdr, plain, slab); err != nil {
			_ = s.closeWithErr(err)
			return
		}
	}
}

func (s *Session) dispatchFrame(hdr envelope.SessionHeader, plain []byte, slab *envelope.Slab) error {
	defer func() {
		if slab != nil {
			slab.Release()
		}
	}()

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
			if _, ok := s.transport.(CoalescingFrameTransport); ok && s.cfg.LocalHello == nil {
				local.Flags |= MuxHelloFlagCoalescedFrames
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
			if (hdr.Flags & envelope.SessFlagGzip) != 0 {
				decomp, err := envelope.DecompressGzipLimited(plain, envelope.MaxFramePayloadBytes+4)
				if err != nil {
					return fmt.Errorf("mux: decompress StreamID=0 UnaryRPC: %w", err)
				}
				plain = decomp
				hdr.Flags &^= envelope.SessFlagGzip
			}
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
				sendFlags := respFlags & 0x0f
				if (sendFlags&envelope.SessFlagGzip) == 0 && s.streamGzipEnabled() && len(framed) >= envelope.MinGzipBytes {
					if comp, ok := envelope.TryCompressGzipAdaptive(framed); ok {
						framed = comp
						sendFlags |= envelope.SessFlagGzip
					}
				}
				_ = s.enqueueControl(controlFrame{
					mode:     envelope.ModeUnaryRPC,
					flags:    sendFlags,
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
		// 0-byte ModeStreamOpen|SessFlagResponse is a TunnelOpenAck on an existing stream.
		if len(plain) == 0 && (hdr.Flags&envelope.SessFlagResponse) != 0 {
			if st := s.getStream(hdr.StreamID); st != nil {
				st.markConnected()
			}
			return nil
		}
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
		var ptyReq *PtyOpenRequest
		var udpReq *UDPOpenRequest
		var revAccept *ReverseAcceptInfo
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
		case StreamTargetPTY:
			parsed, err := DecodePtyOpen(plain)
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
			ptyReq = &parsed
		case StreamTargetUDPTunnel:
			parsed, err := DecodeUDPOpen(plain)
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
			udpReq = &parsed
		case StreamTargetReverseAccept:
			parsed, err := DecodeReverseAccept(plain)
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
			revAccept = &parsed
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

		isTunnelSlot := targetType == StreamTargetTunnel || targetType == StreamTargetUDPTunnel || targetType == StreamTargetReverseAccept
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
		if isTunnelSlot {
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
		st.ptyOpen = ptyReq
		st.udpOpen = udpReq
		st.reverseAccept = revAccept
		if revAccept != nil {
			st.markConnected()
		}
		s.streams[hdr.StreamID] = st
		if isTunnelSlot {
			s.activeTunnelCnt++
		}
		var revHandler func(*Stream)
		if revAccept != nil {
			revHandler = s.bindHandlers[revAccept.BindID]
			if revHandler == nil {
				revHandler = s.reverseHandler
			}
		}
		s.stopIdleTimerLocked()
		s.mu.Unlock()

		if revHandler != nil {
			s.wg.Go(func() { revHandler(st) })
			return nil
		}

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
		if (hdr.Flags&envelope.SessFlagGzip) != 0 && len(plain) > 0 {
			limit := min(st.remainingRecvWindowCap(), envelope.MaxFramePayloadBytes)
			if limit <= 0 {
				st.abortWindowViolation()
				_ = s.enqueueControl(controlFrame{
					mode:     envelope.ModeStreamReset,
					flags:    envelope.SessFlagError,
					streamID: hdr.StreamID,
					payload:  EncodeReset(ResetCodeWindowViolation, ErrWindowViolation.Error()),
					highPrio: true,
				})
				return nil
			}
			decomp, err := envelope.DecompressGzipLimited(plain, limit)
			if err != nil {
				code := ResetCodeProtocolError
				if errors.Is(err, envelope.ErrGzipDecompressLimit) {
					code = ResetCodeWindowViolation
					st.abortWindowViolation()
				}
				_ = s.enqueueControl(controlFrame{
					mode:     envelope.ModeStreamReset,
					flags:    envelope.SessFlagError,
					streamID: hdr.StreamID,
					payload:  EncodeReset(code, err.Error()),
					highPrio: true,
				})
				return nil
			}
			if err := st.pushData(decomp, fin); err != nil {
				_ = s.enqueueControl(controlFrame{
					mode:     envelope.ModeStreamReset,
					flags:    envelope.SessFlagError,
					streamID: hdr.StreamID,
					payload:  EncodeReset(ResetCodeWindowViolation, err.Error()),
					highPrio: true,
				})
			}
			return nil
		}

		var err error
		if slab != nil && len(plain) > 0 {
			owned := slab
			slab = nil
			err = st.pushDataSlab(owned, plain, fin)
		} else {
			err = st.pushData(plain, fin)
		}
		if err != nil {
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
			return nil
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
	s.mu.RLock()
	st := s.streams[id]
	s.mu.RUnlock()
	return st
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
			if s.ActiveStreams() == 0 && !s.cfg.KeepaliveWhenIdle {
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
