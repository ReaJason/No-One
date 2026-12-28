package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/netdial"
	"noone/internal/comm/session"
)

const (
	DefaultConnectTimeoutMs = 15000
	DefaultIdleTimeoutMs    = 300000
	DefaultMaxHopDepth      = 4
	DefaultGlobalMaxStreams = 512
	DefaultDrainTimeoutMs   = 30000

	latencySampleRingSize = 64
)

type TunnelSettings struct {
	DefaultConnectTimeoutMs int  `json:"default_connect_timeout_ms"`
	DefaultIdleTimeoutMs    int  `json:"default_idle_timeout_ms"`
	MaxHopDepth             int  `json:"max_hop_depth"`
	GlobalMaxStreams        int  `json:"global_max_streams"`
	AutoUpgradeSiteProxy    bool `json:"auto_upgrade_site_proxy"`
	DrainTimeoutMs          int  `json:"drain_timeout_ms"`
}

func DefaultTunnelSettings() TunnelSettings {
	return TunnelSettings{
		DefaultConnectTimeoutMs: DefaultConnectTimeoutMs,
		DefaultIdleTimeoutMs:    DefaultIdleTimeoutMs,
		MaxHopDepth:             DefaultMaxHopDepth,
		GlobalMaxStreams:        DefaultGlobalMaxStreams,
		AutoUpgradeSiteProxy:    true,
		DrainTimeoutMs:          DefaultDrainTimeoutMs,
	}
}

func ValidateTunnelSettings(s TunnelSettings) error {
	if s.DefaultConnectTimeoutMs < 1000 || s.DefaultConnectTimeoutMs > 120000 {
		return &Error{Code: CodeInvalidArgument, Message: "default_connect_timeout_ms must be 1000..120000"}
	}
	if s.DefaultIdleTimeoutMs < 10000 || s.DefaultIdleTimeoutMs > 3600000 {
		return &Error{Code: CodeInvalidArgument, Message: "default_idle_timeout_ms must be 10000..3600000"}
	}
	if s.MaxHopDepth < 1 || s.MaxHopDepth > 8 {
		return &Error{Code: CodeInvalidArgument, Message: "max_hop_depth must be 1..8"}
	}
	if s.GlobalMaxStreams < 16 || s.GlobalMaxStreams > 4096 {
		return &Error{Code: CodeInvalidArgument, Message: "global_max_streams must be 16..4096"}
	}
	if s.DrainTimeoutMs < 1000 || s.DrainTimeoutMs > 120000 {
		return &Error{Code: CodeInvalidArgument, Message: "drain_timeout_ms must be 1000..120000"}
	}
	return nil
}

// HopDescriptor is the lock-free snapshot view of a candidate hop site.
type HopDescriptor struct {
	SiteID         string
	Runtime        string
	Available      bool
	CycleDetected  bool
	Generation     uint64
	RouteKey       string
	RouteChain     []string
	CompiledPolicy *CompiledPolicy
	MaxStreams     int
}

// TopologyProvider supplies lock-free topology snapshots and acquires hop EndpointSessions.
type TopologyProvider interface {
	ResolveHop(siteID string) (*HopDescriptor, bool)
	AcquireHopSession(ctx context.Context, hop *HopDescriptor) (session.EndpointSession, error)
}

type DialRequest struct {
	HopSiteID        string
	ExpectedRouteKey string
	Host             string
	Port             uint16
	Family           uint8
	ConnectTimeout   time.Duration
	IdleTimeout      time.Duration
	AllowAutoStage   *bool
	RecordCooldown   bool
	Optimistic       bool
}

type SiteMetrics struct {
	SiteID              string                  `json:"site_id"`
	ActiveStreams       int64                   `json:"active_streams"`
	TotalDials          int64                   `json:"total_dials"`
	FailedDials         int64                   `json:"failed_dials"`
	BytesIn             int64                   `json:"bytes_in"`
	BytesOut            int64                   `json:"bytes_out"`
	FirstByteLatencyP50 float64                 `json:"first_byte_latency_p50_ms"`
	FirstByteLatencyP95 float64                 `json:"first_byte_latency_p95_ms"`
	CipherSuite         envelope.CipherSuite    `json:"cipher_suite"`
	CarrierMode         handshake.TransportMode `json:"carrier_mode"`
}

type MetricsSnapshot struct {
	GlobalActiveStreams int64         `json:"global_active_streams"`
	GlobalTotalDials    int64         `json:"global_total_dials"`
	GlobalFailedDials   int64         `json:"global_failed_dials"`
	Sites               []SiteMetrics `json:"sites"`
}

type warmHopSession struct {
	gen      uint64
	routeKey string
	epSess   session.EndpointSession
	muxSess  *mux.Session
	mode     handshake.TransportMode
}

type hopState struct {
	activeStreams atomic.Int64
	totalDials    atomic.Int64
	failedDials   atomic.Int64
	bytesIn       atomic.Int64
	bytesOut      atomic.Int64
	cipherSuite   atomic.Uint32
	carrierMode   atomic.Value // handshake.TransportMode
	warm          atomic.Pointer[warmHopSession]
	invalidateGen atomic.Uint64

	latMu    sync.Mutex
	latRing  [latencySampleRingSize]float64
	latCount int
	latNext  int

	mu         sync.Mutex
	conns      map[*Conn]struct{}
	udpConns   map[*UDPConn]struct{}
	evictIDSeq uint64
	evictCbs   map[uint64]func()
}

func newHopState() *hopState {
	hs := &hopState{
		conns:    make(map[*Conn]struct{}),
		udpConns: make(map[*UDPConn]struct{}),
		evictCbs: make(map[uint64]func()),
	}
	hs.carrierMode.Store(handshake.TransportUnaryHTTP)
	return hs
}

func (h *hopState) recordLatency(ms float64) {
	h.latMu.Lock()
	h.latRing[h.latNext] = ms
	h.latNext = (h.latNext + 1) % latencySampleRingSize
	if h.latCount < latencySampleRingSize {
		h.latCount++
	}
	h.latMu.Unlock()
}

func (h *hopState) latencyPercentiles() (p50, p95 float64) {
	h.latMu.Lock()
	n := h.latCount
	if n == 0 {
		h.latMu.Unlock()
		return 0, 0
	}
	samples := make([]float64, n)
	copy(samples, h.latRing[:n])
	h.latMu.Unlock()
	slices.Sort(samples)
	return Percentile(samples, 0.50), Percentile(samples, 0.95)
}

func Percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := max(int(float64(len(sorted)-1)*q), 0)
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func (h *hopState) triggerEvictIdle() {
	h.mu.Lock()
	cbs := make([]func(), 0, len(h.evictCbs))
	for _, fn := range h.evictCbs {
		cbs = append(cbs, fn)
	}
	h.mu.Unlock()
	if len(cbs) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, fn := range cbs {
		wg.Add(1)
		go func(f func()) {
			defer wg.Done()
			f()
		}(fn)
	}
	wg.Wait()
}

type Manager struct {
	provider TopologyProvider
	settings atomic.Pointer[TunnelSettings]

	baseCtx    context.Context
	baseCancel context.CancelFunc

	OnHopAutoStaged func(siteID string, mode handshake.TransportMode)

	globalActive atomic.Int64
	globalTotal  atomic.Int64
	globalFailed atomic.Int64
	nextBindID   atomic.Uint32

	hopMu sync.Mutex
	hops  map[string]*hopState

	sf singleflight.Group
}

func NewManager(provider TopologyProvider, initial TunnelSettings) (*Manager, error) {
	if initial == (TunnelSettings{}) {
		initial = DefaultTunnelSettings()
	}
	if err := ValidateTunnelSettings(initial); err != nil {
		return nil, err
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	m := &Manager{
		provider:   provider,
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		hops:       make(map[string]*hopState),
	}
	cp := initial
	m.settings.Store(&cp)
	return m, nil
}

func (m *Manager) Settings() TunnelSettings {
	if p := m.settings.Load(); p != nil {
		return *p
	}
	return DefaultTunnelSettings()
}

func (m *Manager) UpdateSettings(next TunnelSettings) error {
	if err := ValidateTunnelSettings(next); err != nil {
		return err
	}
	cp := next
	m.settings.Store(&cp)
	return nil
}

func (m *Manager) getOrCreateHop(siteID string) *hopState {
	m.hopMu.Lock()
	defer m.hopMu.Unlock()
	hs, ok := m.hops[siteID]
	if !ok {
		hs = newHopState()
		m.hops[siteID] = hs
	}
	return hs
}

// RegisterEvictIdle registers a callback invoked when hopSiteID reaches >= 75% of its tunnel stream cap.
func (m *Manager) RegisterEvictIdle(hopSiteID string, fn func()) func() {
	if hopSiteID == "" || fn == nil {
		return func() {}
	}
	hs := m.getOrCreateHop(hopSiteID)
	hs.mu.Lock()
	hs.evictIDSeq++
	id := hs.evictIDSeq
	hs.evictCbs[id] = fn
	hs.mu.Unlock()
	return func() {
		hs.mu.Lock()
		delete(hs.evictCbs, id)
		hs.mu.Unlock()
	}
}

// InvalidateHop aborts all active tunnel connections using hopSiteID (e.g., on route/key/policy teardown).
func (m *Manager) InvalidateHop(hopSiteID string) {
	m.hopMu.Lock()
	hs := m.hops[hopSiteID]
	m.hopMu.Unlock()
	if hs == nil {
		return
	}
	hs.invalidateGen.Add(1)
	hs.warm.Store(nil)
	hs.cipherSuite.Store(0)
	hs.carrierMode.Store(handshake.TransportUnaryHTTP)
	hs.triggerEvictIdle()
	hs.mu.Lock()
	conns := make([]*Conn, 0, len(hs.conns))
	for c := range hs.conns {
		conns = append(conns, c)
	}
	udpConns := make([]*UDPConn, 0, len(hs.udpConns))
	for uc := range hs.udpConns {
		udpConns = append(udpConns, uc)
	}
	hs.mu.Unlock()
	for _, c := range conns {
		_ = c.Abort(mux.ResetCodeRouteInvalidated, "hop route invalidated")
	}
	for _, uc := range udpConns {
		_ = uc.Close()
	}
}

// RemoveHop invalidates and removes hopState for a deleted site when idle.
func (m *Manager) RemoveHop(hopSiteID string) {
	m.InvalidateHop(hopSiteID)
	m.hopMu.Lock()
	if hs, ok := m.hops[hopSiteID]; ok && hs.activeStreams.Load() == 0 {
		hs.mu.Lock()
		noCbs := len(hs.evictCbs) == 0 && len(hs.conns) == 0 && len(hs.udpConns) == 0
		hs.mu.Unlock()
		if noCbs {
			delete(m.hops, hopSiteID)
		}
	}
	m.hopMu.Unlock()
}

// Close aborts all active tunnel connections across all hops.
func (m *Manager) Close() {
	if m.baseCancel != nil {
		m.baseCancel()
	}
	m.hopMu.Lock()
	ids := make([]string, 0, len(m.hops))
	for id := range m.hops {
		ids = append(ids, id)
	}
	m.hopMu.Unlock()
	for _, id := range ids {
		m.InvalidateHop(id)
	}
}

// SiteNetDialer returns a netdial.DialFunc that routes TCP connections through hopSiteID.
func (m *Manager) SiteNetDialer(hopSiteID, expectedRouteKey string, allowAutoStage *bool, recordCooldown bool) netdial.DialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		var family uint8
		switch strings.ToLower(strings.TrimSpace(network)) {
		case "tcp", "":
			family = mux.FamilyAny
		case "tcp4":
			family = mux.FamilyIPv4
		case "tcp6":
			family = mux.FamilyIPv6
		default:
			return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("unsupported tunnel network %q", network)}
		}
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid target address %q", addr), Err: err}
		}
		portNum, err := strconv.Atoi(portStr)
		if err != nil || portNum < 1 || portNum > 65535 {
			return nil, &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf("invalid target port %q", portStr)}
		}
		return m.Dial(ctx, DialRequest{
			HopSiteID:        hopSiteID,
			ExpectedRouteKey: expectedRouteKey,
			Host:             host,
			Port:             uint16(portNum),
			Family:           family,
			AllowAutoStage:   allowAutoStage,
			RecordCooldown:   recordCooldown,
		})
	}
}

func (m *Manager) Dial(ctx context.Context, req DialRequest) (*Conn, error) {
	start := time.Now()
	settings := m.Settings()
	m.globalTotal.Add(1)

	var hs *hopState
	fail := func(err error) (*Conn, error) {
		m.globalFailed.Add(1)
		if hs != nil {
			hs.failedDials.Add(1)
		}
		return nil, err
	}

	if err := mux.ValidateTunnelHost(req.Host); err != nil {
		return fail(&Error{Code: CodeInvalidArgument, WireCode: mux.ResetCodeInvalidArgument, Message: err.Error(), Err: err})
	}
	if req.Port == 0 {
		return fail(&Error{Code: CodeInvalidArgument, WireCode: mux.ResetCodeInvalidArgument, Message: "port must be 1..65535"})
	}
	if m.provider == nil {
		return fail(&Error{Code: CodeProxySiteNotFound, Message: "topology provider not configured"})
	}

	hop, ok := m.provider.ResolveHop(req.HopSiteID)
	if !ok || hop == nil {
		return fail(&Error{Code: CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", req.HopSiteID)})
	}
	hs = m.getOrCreateHop(req.HopSiteID)
	hs.totalDials.Add(1)
	if hop.CycleDetected || hasCycle(hop.RouteChain) {
		return fail(&Error{Code: CodeProxyChainCycle, Message: "proxy route chain contains a cycle"})
	}
	if !hop.Available {
		return fail(&Error{Code: CodeProxySiteUnavailable, Message: fmt.Sprintf("proxy site %q is unavailable", req.HopSiteID)})
	}
	rtLower := strings.ToLower(strings.TrimSpace(hop.Runtime))
	if rtLower == "php" || rtLower == "asp" {
		return fail(&Error{Code: CodeProxySiteUnsupported, Message: fmt.Sprintf("runtime %q cannot act as a tunnel proxy hop", hop.Runtime)})
	}
	if req.ExpectedRouteKey != "" && hop.RouteKey != "" && hop.RouteKey != req.ExpectedRouteKey {
		return fail(&Error{Code: CodeRouteInvalidated, WireCode: mux.ResetCodeRouteInvalidated, Message: "hop route key changed"})
	}
	if len(hop.RouteChain) > settings.MaxHopDepth {
		return fail(&Error{Code: CodeProxyChainTooDeep, Message: fmt.Sprintf("proxy chain depth %d exceeds max_hop_depth %d", len(hop.RouteChain), settings.MaxHopDepth)})
	}

	policy := hop.CompiledPolicy
	if policy == nil {
		policy = DefaultAllowAllPolicy(0)
	}
	if err := policy.CheckHostPort(req.Host, req.Port); err != nil {
		return fail(err)
	}

	maxHopStreams := hop.MaxStreams
	if maxHopStreams <= 0 {
		maxHopStreams = mux.DefaultMaxTunnelStreams
	}

	// Trigger 75% watermark cross-site EvictIdle BEFORE rejecting on hop cap.
	watermark := max((maxHopStreams*3)/4, 1)
	if int(hs.activeStreams.Load()) >= watermark {
		hs.triggerEvictIdle()
	}

	if !tryAcquireAtomicSlot(&m.globalActive, int64(settings.GlobalMaxStreams)) {
		return fail(&Error{Code: CodeStreamLimit, WireCode: mux.ResetCodeStreamLimit, Message: "global tunnel stream limit reached"})
	}
	if !tryAcquireAtomicSlot(&hs.activeStreams, int64(maxHopStreams)) {
		m.globalActive.Add(-1)
		return fail(&Error{Code: CodeStreamLimit, WireCode: mux.ResetCodeStreamLimit, Message: "per-hop tunnel stream limit reached"})
	}
	released := false
	releaseSlots := func() {
		if !released {
			released = true
			hs.activeStreams.Add(-1)
			m.globalActive.Add(-1)
		}
	}

	connectTimeout := req.ConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = time.Duration(settings.DefaultConnectTimeoutMs) * time.Millisecond
	}
	idleTimeout := req.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = time.Duration(settings.DefaultIdleTimeoutMs) * time.Millisecond
	}

	allowAutoStage := settings.AutoUpgradeSiteProxy
	if req.AllowAutoStage != nil {
		allowAutoStage = *req.AllowAutoStage
	}

	dialCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	muxSess, carrierMode, err := m.ensureHopMuxSession(dialCtx, hs, hop, policy, allowAutoStage, req.RecordCooldown, connectTimeout)
	if err != nil {
		releaseSlots()
		return fail(ErrorFromMuxReset(err))
	}
	hs.cipherSuite.Store(uint32(muxSess.CipherSuite()))
	hs.carrierMode.Store(carrierMode)

	openReq := mux.TunnelOpenRequest{
		Version:          mux.TunnelOpenVersion,
		Family:           req.Family,
		Port:             req.Port,
		PolicyEpoch:      policy.Epoch,
		ConnectTimeoutMs: uint32(connectTimeout / time.Millisecond),
		IdleTimeoutMs:    uint32(idleTimeout / time.Millisecond),
		Host:             req.Host,
	}

	st, err := m.openAndWaitConnected(dialCtx, muxSess, openReq, req.Optimistic)
	if err != nil {
		if re, ok := errors.AsType[*mux.StreamResetError](err); ok && re.CodeUint16 == mux.ResetCodePolicyEpochMismatch {
			// PolicyEpoch mismatch: resync POLICY_SYNC and retry ONCE.
			if _, syncErr := muxSess.SendPolicySync(dialCtx, policy.BinaryPayload); syncErr == nil {
				st, err = m.openAndWaitConnected(dialCtx, muxSess, openReq, req.Optimistic)
			}
		}
	}
	if err != nil {
		releaseSlots()
		return fail(ErrorFromMuxReset(err))
	}

	hs.recordLatency(float64(time.Since(start).Microseconds()) / 1000.0)

	targetAddr := net.JoinHostPort(req.Host, strconv.Itoa(int(req.Port)))
	conn := &Conn{
		stream:     st,
		hopSiteID:  hop.SiteID,
		routeKey:   hop.RouteKey,
		localAddr:  tunnelAddr{network: "tcp", addr: "hop:" + hop.SiteID},
		remoteAddr: tunnelAddr{network: "tcp", addr: targetAddr},
		bytesIn:    &hs.bytesIn,
		bytesOut:   &hs.bytesOut,
	}
	conn.onClose = func() {
		hs.mu.Lock()
		delete(hs.conns, conn)
		hs.mu.Unlock()
		hs.activeStreams.Add(-1)
		m.globalActive.Add(-1)
	}
	released = true // ownership transferred to conn.onClose

	hs.mu.Lock()
	hs.conns[conn] = struct{}{}
	hs.mu.Unlock()

	return conn, nil
}

type ensuredHopResult struct {
	muxSess *mux.Session
	mode    handshake.TransportMode
}

func tryAcquireAtomicSlot(counter *atomic.Int64, limit int64) bool {
	for {
		cur := counter.Load()
		if cur >= limit {
			return false
		}
		if counter.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

func (m *Manager) ensureHopMuxSession(ctx context.Context, hs *hopState, hop *HopDescriptor, policy *CompiledPolicy, allowAutoStage, recordCooldown bool, connectTimeout time.Duration) (*mux.Session, handshake.TransportMode, error) {
	if cached := hs.warm.Load(); cached != nil {
		if cached.gen == hs.invalidateGen.Load() &&
			cached.routeKey == hop.RouteKey &&
			cached.epSess != nil &&
			cached.muxSess != nil &&
			!cached.muxSess.IsClosed() &&
			cached.epSess.MuxSession() == cached.muxSess {
			tunnelOK := true
			if hello, ok := cached.muxSess.NegotiatedHello(); ok && !hello.TunnelSupported() {
				tunnelOK = false
			}
			if tunnelOK && cached.muxSess.AppliedPolicyEpoch() == policy.Epoch {
				return cached.muxSess, cached.mode, nil
			}
		}
		hs.warm.CompareAndSwap(cached, nil)
	}

	key := hop.SiteID + "\x00" + hop.RouteKey + "\x00" + strconv.FormatBool(allowAutoStage)
	sfTimeout := max(connectTimeout, time.Duration(m.Settings().DefaultConnectTimeoutMs)*time.Millisecond)
	if sfTimeout <= 0 {
		sfTimeout = time.Duration(DefaultConnectTimeoutMs) * time.Millisecond
	}
	ch := m.sf.DoChan(key, func() (any, error) {
		parent := m.baseCtx
		if parent == nil {
			parent = context.Background()
		}
		sfCtx, sfCancel := context.WithTimeout(parent, sfTimeout)
		defer sfCancel()
		gen := hs.invalidateGen.Load()
		epSess, err := m.provider.AcquireHopSession(sfCtx, hop)
		if err != nil {
			return nil, err
		}
		prevMux := epSess.MuxSession()
		wasUpgraded := prevMux != nil && !prevMux.IsClosed()
		ms, mode, err := epSess.EnsureStreamSession(sfCtx, session.EnsureStreamOptions{
			AllowAutoStage: allowAutoStage,
			RecordCooldown: recordCooldown,
			RequireTunnel:  true,
			PolicyPayload:  policy.BinaryPayload,
		})
		if err != nil {
			return nil, err
		}
		if hs.invalidateGen.Load() == gen {
			entry := &warmHopSession{
				gen:      gen,
				routeKey: hop.RouteKey,
				epSess:   epSess,
				muxSess:  ms,
				mode:     mode,
			}
			hs.warm.Store(entry)
			if hs.invalidateGen.Load() != gen {
				hs.warm.CompareAndSwap(entry, nil)
			}
		}
		if !wasUpgraded && m.OnHopAutoStaged != nil {
			cb := m.OnHopAutoStaged
			go cb(hop.SiteID, mode)
		}
		return ensuredHopResult{muxSess: ms, mode: mode}, nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, handshake.TransportUnaryHTTP, res.Err
		}
		r, ok := res.Val.(ensuredHopResult)
		if !ok {
			return nil, handshake.TransportUnaryHTTP, &Error{Code: CodeProtocolError, WireCode: mux.ResetCodeProtocolError, Message: "unexpected singleflight result type"}
		}
		return r.muxSess, r.mode, nil
	case <-ctx.Done():
		return nil, handshake.TransportUnaryHTTP, &Error{
			Code:     CodeConnectTimeout,
			WireCode: mux.ResetCodeConnectTimeout,
			Message:  ctx.Err().Error(),
			Err:      ctx.Err(),
		}
	}
}

func (m *Manager) openAndWaitConnected(ctx context.Context, muxSess *mux.Session, req mux.TunnelOpenRequest, optimistic bool) (*mux.Stream, error) {
	st, err := muxSess.OpenTunnelStream(ctx, req)
	if err != nil {
		return nil, err
	}
	if optimistic && muxSess.AppliedPolicyEpoch() == req.PolicyEpoch {
		return st, nil
	}
	if err := st.WaitConnected(ctx); err != nil {
		_ = st.AbortLocal(mux.ResetCodeConnectFailed, err.Error())
		if errors.Is(err, mux.ErrDeadlineExceeded) {
			return nil, &Error{Code: CodeConnectTimeout, WireCode: mux.ResetCodeConnectTimeout, Message: "timed out waiting for tunnel connect acknowledgement", Err: err}
		}
		return nil, err
	}
	return st, nil
}

func (m *Manager) MetricsSnapshot() MetricsSnapshot {
	m.hopMu.Lock()
	ids := make([]string, 0, len(m.hops))
	for id := range m.hops {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	states := make([]*hopState, len(ids))
	for i, id := range ids {
		states[i] = m.hops[id]
	}
	m.hopMu.Unlock()

	snap := MetricsSnapshot{
		GlobalActiveStreams: m.globalActive.Load(),
		GlobalTotalDials:    m.globalTotal.Load(),
		GlobalFailedDials:   m.globalFailed.Load(),
		Sites:               make([]SiteMetrics, len(ids)),
	}
	for i, id := range ids {
		hs := states[i]
		p50, p95 := hs.latencyPercentiles()
		mode, _ := hs.carrierMode.Load().(handshake.TransportMode)
		snap.Sites[i] = SiteMetrics{
			SiteID:              id,
			ActiveStreams:       hs.activeStreams.Load(),
			TotalDials:          hs.totalDials.Load(),
			FailedDials:         hs.failedDials.Load(),
			BytesIn:             hs.bytesIn.Load(),
			BytesOut:            hs.bytesOut.Load(),
			FirstByteLatencyP50: p50,
			FirstByteLatencyP95: p95,
			CipherSuite:         envelope.CipherSuite(hs.cipherSuite.Load()),
			CarrierMode:         mode,
		}
	}
	return snap
}

func hasCycle(chain []string) bool {
	if len(chain) <= 1 {
		return false
	}
	seen := make(map[string]struct{}, len(chain))
	for _, id := range chain {
		if _, dup := seen[id]; dup {
			return true
		}
		seen[id] = struct{}{}
	}
	return false
}
