package mux

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/comm/envelope"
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

func (s *Session) sessionErr() error {
	if s.closeErr != nil {
		return s.closeErr
	}
	return ErrSessionClosed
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
