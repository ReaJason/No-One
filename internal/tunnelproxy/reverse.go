package tunnelproxy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"noone/internal/comm/mux"
	"noone/internal/comm/tunnel"
)

type ReverseTunnelConfig struct {
	ID              string `json:"id"`
	SiteID          string `json:"site_id"`
	Name            string `json:"name"`
	RemoteBindHost  string `json:"remote_bind_host"`
	RemoteBindPort  int    `json:"remote_bind_port"`
	LocalTargetHost string `json:"local_target_host"`
	LocalTargetPort int    `json:"local_target_port"`
	Enabled         bool   `json:"enabled"`
}

type ReverseTunnelStatus struct {
	ID              string `json:"id"`
	SiteID          string `json:"site_id"`
	Name            string `json:"name"`
	RemoteBindHost  string `json:"remote_bind_host"`
	RemoteBindPort  int    `json:"remote_bind_port"`
	BoundPort       int    `json:"bound_port"`
	LocalTargetHost string `json:"local_target_host"`
	LocalTargetPort int    `json:"local_target_port"`
	Running         bool   `json:"running"`
	ActiveConns     int64  `json:"active_conns"`
	TotalConns      int64  `json:"total_conns"`
	BytesIn         int64  `json:"bytes_in"`
	BytesOut        int64  `json:"bytes_out"`
	LastError       string `json:"last_error"`
	StartedAt       string `json:"started_at,omitempty"`
}

func ValidateReverseTunnelConfig(cfg ReverseTunnelConfig) error {
	if strings.TrimSpace(cfg.ID) == "" {
		return fmt.Errorf("%w: reverse tunnel id is required", ErrInvalidConfig)
	}
	if strings.TrimSpace(cfg.SiteID) == "" {
		return fmt.Errorf("%w: site_id is required", ErrInvalidConfig)
	}
	bindHost := strings.TrimSpace(cfg.RemoteBindHost)
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	if err := mux.ValidateTunnelHost(bindHost); err != nil {
		return fmt.Errorf("%w: invalid remote_bind_host %q: %w", ErrInvalidConfig, bindHost, err)
	}
	if cfg.RemoteBindPort < 0 || cfg.RemoteBindPort > 65535 {
		return fmt.Errorf("%w: remote_bind_port %d must be 0..65535", ErrInvalidConfig, cfg.RemoteBindPort)
	}
	localHost := strings.TrimSpace(cfg.LocalTargetHost)
	if localHost == "" {
		return fmt.Errorf("%w: local_target_host is required", ErrInvalidConfig)
	}
	if err := mux.ValidateTunnelHost(localHost); err != nil {
		return fmt.Errorf("%w: invalid local_target_host %q: %w", ErrInvalidConfig, localHost, err)
	}
	if cfg.LocalTargetPort < 1 || cfg.LocalTargetPort > 65535 {
		return fmt.Errorf("%w: local_target_port %d must be 1..65535", ErrInvalidConfig, cfg.LocalTargetPort)
	}
	return nil
}

type ReverseManager struct {
	tunnelMgr       *tunnel.Manager
	isProtectedPort func(port int) bool

	mu      sync.Mutex
	rules   map[string]*reverseInstance
	opLocks map[string]*sync.Mutex
	closed  bool
}

func NewReverseManager(tunnelMgr *tunnel.Manager, isProtectedPort func(port int) bool) *ReverseManager {
	return &ReverseManager{
		tunnelMgr:       tunnelMgr,
		isProtectedPort: isProtectedPort,
		rules:           make(map[string]*reverseInstance),
		opLocks:         make(map[string]*sync.Mutex),
	}
}

func (m *ReverseManager) lockRuleOp(id string) func() {
	m.mu.Lock()
	opMu, ok := m.opLocks[id]
	if !ok {
		opMu = &sync.Mutex{}
		m.opLocks[id] = opMu
	}
	m.mu.Unlock()
	opMu.Lock()
	return opMu.Unlock
}

func (m *ReverseManager) Start(ctx context.Context, cfg ReverseTunnelConfig) (ReverseTunnelStatus, error) {
	if err := ValidateReverseTunnelConfig(cfg); err != nil {
		return ReverseTunnelStatus{}, err
	}
	if m.tunnelMgr == nil {
		return ReverseTunnelStatus{}, fmt.Errorf("%w: tunnel manager is nil", ErrInvalidConfig)
	}
	if strings.TrimSpace(cfg.RemoteBindHost) == "" {
		cfg.RemoteBindHost = "0.0.0.0"
	}
	if ctx == nil {
		ctx = context.Background()
	}

	unlockOp := m.lockRuleOp(cfg.ID)
	defer unlockOp()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ReverseTunnelStatus{}, ErrManagerClosed
	}
	existing := m.rules[cfg.ID]
	if existing != nil && existing.matches(cfg) && !existing.stopped.Load() && (existing.muxSess == nil || !existing.muxSess.IsClosed()) {
		st := existing.status()
		m.mu.Unlock()
		return st, nil
	}
	delete(m.rules, cfg.ID)
	m.mu.Unlock()

	if existing != nil {
		existing.stop()
	}

	inst := &reverseInstance{
		mgr:         m,
		cfg:         cfg,
		startedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		activePairs: make(map[io.Closer]struct{}),
	}
	inst.lastError.Store("")

	ack, muxSess, bindID, err := m.tunnelMgr.OpenReverseBind(ctx, cfg.SiteID, mux.BindOpenRequest{
		BindHost:     cfg.RemoteBindHost,
		BindPort:     uint16(cfg.RemoteBindPort),
		TargetHost:   cfg.LocalTargetHost,
		TargetPort:   uint16(cfg.LocalTargetPort),
		SingleAccept: false,
	}, inst.handleAcceptedStream)
	if err != nil {
		return ReverseTunnelStatus{}, err
	}

	inst.muxSess = muxSess
	inst.bindID = bindID
	inst.boundPort = int(ack.BoundPort)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		inst.stop()
		return ReverseTunnelStatus{}, ErrManagerClosed
	}
	m.rules[cfg.ID] = inst
	st := inst.status()
	m.mu.Unlock()
	return st, nil
}

func (m *ReverseManager) Stop(id string) error {
	unlockOp := m.lockRuleOp(id)
	defer unlockOp()

	m.mu.Lock()
	inst := m.rules[id]
	delete(m.rules, id)
	m.mu.Unlock()
	if inst != nil {
		inst.stop()
	}
	return nil
}

func (m *ReverseManager) Status(id string) (ReverseTunnelStatus, bool) {
	m.mu.Lock()
	inst := m.rules[id]
	m.mu.Unlock()
	if inst == nil {
		return ReverseTunnelStatus{}, false
	}
	return inst.status(), true
}

func (m *ReverseManager) ListStatus() []ReverseTunnelStatus {
	m.mu.Lock()
	list := make([]*reverseInstance, 0, len(m.rules))
	for _, inst := range m.rules {
		list = append(list, inst)
	}
	m.mu.Unlock()

	out := make([]ReverseTunnelStatus, len(list))
	for i, inst := range list {
		out[i] = inst.status()
	}
	slices.SortFunc(out, func(a, b ReverseTunnelStatus) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

func (m *ReverseManager) InvalidateSite(siteID string) {
	siteID = strings.TrimSpace(siteID)
	if siteID == "" {
		return
	}
	m.mu.Lock()
	targets := make([]*reverseInstance, 0)
	for id, inst := range m.rules {
		if inst.cfg.SiteID == siteID {
			targets = append(targets, inst)
			delete(m.rules, id)
		}
	}
	m.mu.Unlock()
	for _, inst := range targets {
		inst.stop()
	}
}

func (m *ReverseManager) Close() error {
	m.mu.Lock()
	m.closed = true
	list := make([]*reverseInstance, 0, len(m.rules))
	for _, inst := range m.rules {
		list = append(list, inst)
	}
	clear(m.rules)
	m.mu.Unlock()

	for _, inst := range list {
		inst.stop()
	}
	return nil
}

type reverseInstance struct {
	mgr       *ReverseManager
	cfg       ReverseTunnelConfig
	muxSess   *mux.Session
	bindID    uint32
	boundPort int
	startedAt string

	stopped     atomic.Bool
	activeConns atomic.Int64
	totalConns  atomic.Int64
	bytesIn     atomic.Int64
	bytesOut    atomic.Int64
	lastError   atomic.Value

	mu          sync.Mutex
	activePairs map[io.Closer]struct{}
	wg          sync.WaitGroup
}

func (r *reverseInstance) matches(cfg ReverseTunnelConfig) bool {
	return r.cfg.SiteID == cfg.SiteID &&
		r.cfg.Name == cfg.Name &&
		r.cfg.RemoteBindHost == cfg.RemoteBindHost &&
		r.cfg.RemoteBindPort == cfg.RemoteBindPort &&
		r.cfg.LocalTargetHost == cfg.LocalTargetHost &&
		r.cfg.LocalTargetPort == cfg.LocalTargetPort
}

func isLocalTargetAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	unmapped := addr.WithZone("").Unmap()
	return unmapped.IsLoopback() || unmapped.IsUnspecified()
}

func (r *reverseInstance) dialControl(_, address string, _ syscall.RawConn) error {
	if r.mgr == nil || r.mgr.isProtectedPort == nil {
		return nil
	}
	host, portStr, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: invalid resolved target %q: %w", ErrInvalidConfig, address, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return fmt.Errorf("%w: invalid resolved target port %q: %w", ErrInvalidConfig, portStr, err)
	}
	if !r.mgr.isProtectedPort(port) {
		return nil
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: invalid resolved target IP %q: %w", ErrInvalidConfig, host, err)
	}
	if isLocalTargetAddr(addr) {
		return fmt.Errorf("%w: resolved local target %s targets an active NoOne control-plane port", ErrInvalidConfig, address)
	}
	return nil
}

func (r *reverseInstance) handleAcceptedStream(st *mux.Stream) {
	if st == nil {
		return
	}
	if r.stopped.Load() {
		_ = st.Close()
		return
	}
	r.totalConns.Add(1)
	r.activeConns.Add(1)

	targetAddr := net.JoinHostPort(r.cfg.LocalTargetHost, strconv.Itoa(r.cfg.LocalTargetPort))
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: r.dialControl,
	}
	localConn, err := dialer.Dial("tcp", targetAddr)
	if err != nil {
		r.lastError.Store(fmt.Sprintf("reverse forward local dial %s failed: %v", targetAddr, err))
		r.activeConns.Add(-1)
		_ = st.AbortLocal(mux.ResetCodeConnectFailed, err.Error())
		return
	}

	wrapped := &countedReverseStream{
		Stream:   st,
		bytesIn:  &r.bytesIn,
		bytesOut: &r.bytesOut,
	}

	r.mu.Lock()
	if r.stopped.Load() {
		r.mu.Unlock()
		r.activeConns.Add(-1)
		_ = localConn.Close()
		_ = wrapped.Close()
		return
	}
	r.activePairs[localConn] = struct{}{}
	r.activePairs[wrapped] = struct{}{}
	r.mu.Unlock()

	r.wg.Go(func() {
		defer func() {
			r.mu.Lock()
			delete(r.activePairs, localConn)
			delete(r.activePairs, wrapped)
			r.mu.Unlock()
			_ = localConn.Close()
			_ = wrapped.Close()
			r.activeConns.Add(-1)
		}()
		relayBidirectional(localConn, wrapped)
	})
}

func (r *reverseInstance) stop() {
	if !r.stopped.CompareAndSwap(false, true) {
		r.wg.Wait()
		return
	}
	if r.mgr != nil && r.mgr.tunnelMgr != nil && r.muxSess != nil && r.bindID != 0 {
		_ = r.mgr.tunnelMgr.CloseReverseBind(context.Background(), r.muxSess, r.bindID)
	}
	r.mu.Lock()
	closers := make([]io.Closer, 0, len(r.activePairs))
	for c := range r.activePairs {
		closers = append(closers, c)
	}
	clear(r.activePairs)
	r.mu.Unlock()
	for _, c := range closers {
		_ = c.Close()
	}
	r.wg.Wait()
}

func (r *reverseInstance) status() ReverseTunnelStatus {
	lastErr, _ := r.lastError.Load().(string)
	running := !r.stopped.Load() && (r.muxSess == nil || !r.muxSess.IsClosed())
	if !r.stopped.Load() && r.muxSess != nil && r.muxSess.IsClosed() && lastErr == "" {
		lastErr = errors.New("mux session closed").Error()
	}
	return ReverseTunnelStatus{
		ID:              r.cfg.ID,
		SiteID:          r.cfg.SiteID,
		Name:            r.cfg.Name,
		RemoteBindHost:  r.cfg.RemoteBindHost,
		RemoteBindPort:  r.cfg.RemoteBindPort,
		BoundPort:       r.boundPort,
		LocalTargetHost: r.cfg.LocalTargetHost,
		LocalTargetPort: r.cfg.LocalTargetPort,
		Running:         running,
		ActiveConns:     r.activeConns.Load(),
		TotalConns:      r.totalConns.Load(),
		BytesIn:         r.bytesIn.Load(),
		BytesOut:        r.bytesOut.Load(),
		LastError:       lastErr,
		StartedAt:       r.startedAt,
	}
}

type countedReverseStream struct {
	*mux.Stream
	bytesIn  *atomic.Int64
	bytesOut *atomic.Int64
}

func (c *countedReverseStream) Read(p []byte) (int, error) {
	n, err := c.Stream.Read(p)
	if n > 0 && c.bytesIn != nil {
		c.bytesIn.Add(int64(n))
	}
	return n, err
}

func (c *countedReverseStream) WriteTo(w io.Writer) (int64, error) {
	n, err := c.Stream.WriteTo(w)
	if n > 0 && c.bytesIn != nil {
		c.bytesIn.Add(n)
	}
	return n, err
}

func (c *countedReverseStream) Write(p []byte) (int, error) {
	n, err := c.Stream.Write(p)
	if n > 0 && c.bytesOut != nil {
		c.bytesOut.Add(int64(n))
	}
	return n, err
}
