package tunnelproxy

import (
	"bufio"
	"cmp"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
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
	"noone/internal/store"
)

const (
	initialPeekTimeout      = 15 * time.Second
	httpReadHeaderTimeout   = 15 * time.Second
	socks5HandshakeTimeout  = 15 * time.Second
	relayBufferSize         = 64 * 1024
	latencySampleRingSize   = 64
	defaultProxyMaxStreams  = store.DefaultSiteTunnelMaxConcurrentStreams
	upstreamIdleConnTimeout = 10 * time.Second
	upstreamMaxIdleConns    = 16
	upstreamMaxIdlePerHost  = 2
	singleConnQueueCapacity = 64
	errnoWindowsAddrInUse   = syscall.Errno(10048)
)

var (
	ErrListenConflict    = errors.New("tunnel_proxy_listen_conflict")
	ErrInvalidListenHost = errors.New("invalid_listen_host")
	ErrInvalidConfig     = errors.New("invalid_tunnel_proxy_config")
	ErrManagerClosed     = errors.New("tunnel_proxy_manager_closed")
)

var relayBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, relayBufferSize)
		return &b
	},
}

type ProxyStatus struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	OutletSiteID        string  `json:"outlet_site_id"`
	ListenHost          string  `json:"listen_host"`
	ListenPort          int     `json:"listen_port"`
	BoundPort           int     `json:"bound_port"`
	ListenAddr          string  `json:"listen_addr"`
	Running             bool    `json:"running"`
	ActiveStreams       int64   `json:"active_streams"`
	TotalDials          int64   `json:"total_dials"`
	FailedDials         int64   `json:"failed_dials"`
	BytesIn             int64   `json:"bytes_in"`
	BytesOut            int64   `json:"bytes_out"`
	FirstByteLatencyP50 float64 `json:"first_byte_latency_p50_ms"`
	FirstByteLatencyP95 float64 `json:"first_byte_latency_p95_ms"`
	LastError           string  `json:"last_error"`
	StartedAt           string  `json:"started_at,omitempty"`
}

type ProxyMetrics struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	OutletSiteID        string  `json:"outlet_site_id"`
	ListenAddr          string  `json:"listen_addr"`
	Running             bool    `json:"running"`
	ActiveStreams       int64   `json:"active_streams"`
	TotalDials          int64   `json:"total_dials"`
	FailedDials         int64   `json:"failed_dials"`
	BytesIn             int64   `json:"bytes_in"`
	BytesOut            int64   `json:"bytes_out"`
	FirstByteLatencyP50 float64 `json:"first_byte_latency_p50_ms"`
	FirstByteLatencyP95 float64 `json:"first_byte_latency_p95_ms"`
	LastError           string  `json:"last_error"`
}

type MetricsSnapshot struct {
	ActiveProxies      int            `json:"active_proxies"`
	TotalActiveStreams int64          `json:"total_active_streams"`
	TotalDials         int64          `json:"total_dials"`
	TotalFailedDials   int64          `json:"total_failed_dials"`
	TotalBytesIn       int64          `json:"total_bytes_in"`
	TotalBytesOut      int64          `json:"total_bytes_out"`
	Proxies            []ProxyMetrics `json:"proxies"`
}

func ValidateListenHost(host string) error {
	return ValidateListenHostWithAllowlist(host, nil)
}

func ValidateListenHostWithAllowlist(host string, allowed []string) error {
	if store.IsLoopbackTunnelListenHost(host) {
		return nil
	}
	if len(allowed) == 0 {
		return fmt.Errorf("%w: listen_host %q must be literal 127.0.0.1 or ::1", ErrInvalidListenHost, host)
	}
	if host == "" || host != strings.TrimSpace(host) {
		return fmt.Errorf("%w: listen_host %q must be literal 127.0.0.1, ::1, or an allowed literal IP", ErrInvalidListenHost, host)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" || addr.Is4In6() || addr.IsUnspecified() || addr.IsMulticast() ||
		(addr.Is4() && addr == netip.AddrFrom4([4]byte{255, 255, 255, 255})) {
		return fmt.Errorf("%w: listen_host %q is not an allowed literal IP", ErrInvalidListenHost, host)
	}
	normAllowed, err := store.NormalizeTunnelAllowedListenHosts(allowed)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidListenHost, err)
	}
	if !slices.Contains(normAllowed, addr.String()) {
		return fmt.Errorf("%w: listen_host %q is not in allowed_listen_hosts", ErrInvalidListenHost, host)
	}
	return nil
}

func ValidateConfig(cfg store.TunnelProxy) error {
	return ValidateConfigWithAllowlist(cfg, nil)
}

func ValidateConfigWithAllowlist(cfg store.TunnelProxy, allowed []string) error {
	if strings.TrimSpace(cfg.ID) == "" {
		return fmt.Errorf("%w: proxy id is required", ErrInvalidConfig)
	}
	if strings.TrimSpace(cfg.OutletSiteID) == "" {
		return fmt.Errorf("%w: outlet_site_id is required", ErrInvalidConfig)
	}
	if err := ValidateListenHostWithAllowlist(cfg.ListenHost, allowed); err != nil {
		return err
	}
	if err := store.ValidateTunnelProxyCredentials(
		cfg.ProxyUsername,
		cfg.ProxyPassword,
		!store.IsLoopbackTunnelListenHost(cfg.ListenHost),
	); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	if cfg.ListenPort < store.MinTunnelProxyListenPort || cfg.ListenPort > store.MaxTunnelProxyListenPort {
		return fmt.Errorf("%w: listen_port %d must be in [%d, %d]",
			ErrInvalidConfig, cfg.ListenPort, store.MinTunnelProxyListenPort, store.MaxTunnelProxyListenPort)
	}
	if cfg.ConnectTimeoutMS < 0 || cfg.ConnectTimeoutMS > store.MaxTunnelConnectTimeoutMS {
		return fmt.Errorf("%w: connect_timeout_ms %d out of range", ErrInvalidConfig, cfg.ConnectTimeoutMS)
	}
	if cfg.IdleTimeoutMS < 0 || cfg.IdleTimeoutMS > store.MaxTunnelIdleTimeoutMS {
		return fmt.Errorf("%w: idle_timeout_ms %d out of range", ErrInvalidConfig, cfg.IdleTimeoutMS)
	}
	if cfg.MaxConcurrentStreams < 0 || cfg.MaxConcurrentStreams > store.MaxSiteTunnelMaxConcurrentStreams {
		return fmt.Errorf("%w: max_concurrent_streams %d out of range", ErrInvalidConfig, cfg.MaxConcurrentStreams)
	}
	return nil
}

func constantTimeCredentialsMatch(gotUser, gotPass []byte, wantUser, wantPass string) bool {
	userOK := subtle.ConstantTimeCompare(gotUser, []byte(wantUser))
	passOK := subtle.ConstantTimeCompare(gotPass, []byte(wantPass))
	return (userOK & passOK) == 1
}

type Manager struct {
	tunnelMgr *tunnel.Manager

	mu                 sync.Mutex
	proxies            map[string]*proxyInstance
	opLocks            map[string]*sync.Mutex
	allowedListenHosts []string
	closed             bool
}

func NewManager(tunnelMgr *tunnel.Manager) *Manager {
	return &Manager{
		tunnelMgr:          tunnelMgr,
		proxies:            make(map[string]*proxyInstance),
		opLocks:            make(map[string]*sync.Mutex),
		allowedListenHosts: []string{},
	}
}

func (m *Manager) SetAllowedListenHosts(hosts []string) {
	cleaned := make([]string, 0, len(hosts))
	for _, raw := range hosts {
		norm, err := store.NormalizeTunnelAllowedListenHosts([]string{raw})
		if err != nil || len(norm) == 0 {
			continue
		}
		if !slices.Contains(cleaned, norm[0]) {
			cleaned = append(cleaned, norm[0])
		}
	}
	m.mu.Lock()
	m.allowedListenHosts = cleaned
	m.mu.Unlock()
}

func (m *Manager) AllowedListenHosts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.allowedListenHosts) == 0 {
		return []string{}
	}
	out := make([]string, len(m.allowedListenHosts))
	copy(out, m.allowedListenHosts)
	return out
}

func (m *Manager) lockProxyOp(proxyID string) func() {
	m.mu.Lock()
	opMu, ok := m.opLocks[proxyID]
	if !ok {
		opMu = &sync.Mutex{}
		m.opLocks[proxyID] = opMu
	}
	m.mu.Unlock()
	opMu.Lock()
	return opMu.Unlock
}

func (m *Manager) Start(ctx context.Context, cfg store.TunnelProxy) (ProxyStatus, error) {
	if err := ValidateConfigWithAllowlist(cfg, m.AllowedListenHosts()); err != nil {
		return ProxyStatus{}, err
	}
	if m.tunnelMgr == nil {
		return ProxyStatus{}, fmt.Errorf("%w: tunnel manager is nil", ErrInvalidConfig)
	}
	unlockOp := m.lockProxyOp(cfg.ID)
	defer unlockOp()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ProxyStatus{}, ErrManagerClosed
	}
	existing := m.proxies[cfg.ID]
	if existing != nil {
		oldCfg := existing.config()
		if sameRuntimeConfig(oldCfg, cfg) {
			existing.updateMetadata(cfg)
			st := existing.status()
			m.mu.Unlock()
			return st, nil
		}
		delete(m.proxies, cfg.ID)
	}
	m.mu.Unlock()

	if existing != nil {
		existing.stop("proxy restarted")
	}

	inst, err := m.startInstance(ctx, cfg)
	if err != nil {
		return ProxyStatus{}, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		inst.stop("manager closed")
		return ProxyStatus{}, ErrManagerClosed
	}
	m.proxies[cfg.ID] = inst
	st := inst.status()
	m.mu.Unlock()
	return st, nil
}

func (m *Manager) Stop(proxyID string) error {
	unlockOp := m.lockProxyOp(proxyID)
	defer unlockOp()

	m.mu.Lock()
	inst := m.proxies[proxyID]
	delete(m.proxies, proxyID)
	m.mu.Unlock()
	if inst != nil {
		inst.stop("proxy stopped")
	}
	return nil
}

func (m *Manager) Update(ctx context.Context, cfg store.TunnelProxy) (ProxyStatus, error) {
	if err := ValidateConfigWithAllowlist(cfg, m.AllowedListenHosts()); err != nil {
		return ProxyStatus{}, err
	}
	unlockOp := m.lockProxyOp(cfg.ID)
	defer unlockOp()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ProxyStatus{}, ErrManagerClosed
	}
	inst := m.proxies[cfg.ID]
	if inst == nil {
		m.mu.Unlock()
		return ProxyStatus{
			ID:           cfg.ID,
			Name:         cfg.Name,
			OutletSiteID: cfg.OutletSiteID,
			ListenHost:   cfg.ListenHost,
			ListenPort:   cfg.ListenPort,
			Running:      false,
		}, nil
	}

	oldCfg := inst.config()
	sameBind := oldCfg.ListenHost == cfg.ListenHost &&
		(oldCfg.ListenPort == cfg.ListenPort || (cfg.ListenPort != 0 && cfg.ListenPort == inst.boundPort))
	if sameBind {
		if sameRuntimeConfig(oldCfg, cfg) {
			inst.updateMetadata(cfg)
			st := inst.status()
			m.mu.Unlock()
			return st, nil
		}
		// Replace upstream transport for new dials and drain/teardown active streams on the old runtime epoch
		// while keeping the local TCP listener bound on the same port.
		oldRT := inst.hotSwapRuntime(cfg)
		st := inst.status()
		m.mu.Unlock()
		if oldRT != nil {
			drainTimeout := time.Duration(m.tunnelMgr.Settings().DrainTimeoutMs) * time.Millisecond
			switch {
			case oldCfg.OutletSiteID != cfg.OutletSiteID:
				oldRT.teardown("proxy outlet switched")
			case oldCfg.ProxyUsername != cfg.ProxyUsername || oldCfg.ProxyPassword != cfg.ProxyPassword:
				oldRT.teardown("proxy credentials updated")
			case drainTimeout > 0:
				go oldRT.drainAndTeardown(drainTimeout, "proxy config updated")
			default:
				oldRT.teardown("proxy config updated")
			}
		}
		return st, nil
	}
	m.mu.Unlock()

	// Listen address changed: bind new listener first so listen conflicts do not break the old listener.
	nextInst, err := m.startInstance(ctx, cfg)
	if err != nil {
		return ProxyStatus{}, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		nextInst.stop("manager closed")
		return ProxyStatus{}, ErrManagerClosed
	}
	prev := m.proxies[cfg.ID]
	m.proxies[cfg.ID] = nextInst
	st := nextInst.status()
	m.mu.Unlock()

	if prev != nil {
		prev.stop("proxy listen address updated")
	}
	return st, nil
}

func (m *Manager) Delete(proxyID string) error {
	return m.Stop(proxyID)
}

func (m *Manager) Status(proxyID string) (ProxyStatus, bool) {
	m.mu.Lock()
	inst := m.proxies[proxyID]
	m.mu.Unlock()
	if inst == nil {
		return ProxyStatus{}, false
	}
	return inst.status(), true
}

func (m *Manager) ListStatus() []ProxyStatus {
	m.mu.Lock()
	list := make([]*proxyInstance, 0, len(m.proxies))
	for _, inst := range m.proxies {
		list = append(list, inst)
	}
	m.mu.Unlock()

	out := make([]ProxyStatus, len(list))
	for i, inst := range list {
		out[i] = inst.status()
	}
	slices.SortFunc(out, func(a, b ProxyStatus) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func (m *Manager) MetricsSnapshot() MetricsSnapshot {
	statuses := m.ListStatus()
	snap := MetricsSnapshot{
		ActiveProxies: len(statuses),
		Proxies:       make([]ProxyMetrics, len(statuses)),
	}
	for i, st := range statuses {
		snap.TotalActiveStreams += st.ActiveStreams
		snap.TotalDials += st.TotalDials
		snap.TotalFailedDials += st.FailedDials
		snap.TotalBytesIn += st.BytesIn
		snap.TotalBytesOut += st.BytesOut
		snap.Proxies[i] = ProxyMetrics{
			ID:                  st.ID,
			Name:                st.Name,
			OutletSiteID:        st.OutletSiteID,
			ListenAddr:          st.ListenAddr,
			Running:             st.Running,
			ActiveStreams:       st.ActiveStreams,
			TotalDials:          st.TotalDials,
			FailedDials:         st.FailedDials,
			BytesIn:             st.BytesIn,
			BytesOut:            st.BytesOut,
			FirstByteLatencyP50: st.FirstByteLatencyP50,
			FirstByteLatencyP95: st.FirstByteLatencyP95,
			LastError:           st.LastError,
		}
	}
	return snap
}

func (m *Manager) InvalidateOutlet(siteID string) {
	siteID = strings.TrimSpace(siteID)
	if siteID == "" {
		return
	}

	m.mu.Lock()
	targets := make([]*proxyInstance, 0, len(m.proxies))
	for _, inst := range m.proxies {
		if inst.outletSiteID() == siteID {
			targets = append(targets, inst)
		}
	}
	m.mu.Unlock()

	for _, inst := range targets {
		oldRT := inst.rotateRuntimeForOutlet(siteID)
		if oldRT != nil {
			oldRT.teardown("outlet topology invalidated")
		}
	}
}

func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	list := make([]*proxyInstance, 0, len(m.proxies))
	for _, inst := range m.proxies {
		list = append(list, inst)
	}
	clear(m.proxies)
	m.mu.Unlock()

	for _, inst := range list {
		inst.stop("manager closed")
	}
	return nil
}

func (m *Manager) startInstance(ctx context.Context, cfg store.TunnelProxy) (*proxyInstance, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	network := "tcp4"
	if ip := net.ParseIP(cfg.ListenHost); ip != nil && ip.To4() == nil {
		network = "tcp6"
	}
	bindAddr := net.JoinHostPort(cfg.ListenHost, strconv.Itoa(cfg.ListenPort))
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, network, bindAddr)
	if err != nil {
		if isAddrInUse(err) {
			return nil, fmt.Errorf("%w: %s: %w", ErrListenConflict, bindAddr, err)
		}
		return nil, fmt.Errorf("tunnelproxy listen %s: %w", bindAddr, err)
	}

	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, fmt.Errorf("tunnelproxy: unexpected listener address type %T", ln.Addr())
	}

	inst := &proxyInstance{
		mgr:         m,
		tunnelMgr:   m.tunnelMgr,
		cfg:         cfg,
		ln:          ln,
		boundPort:   tcpAddr.Port,
		listenAddr:  net.JoinHostPort(cfg.ListenHost, strconv.Itoa(tcpAddr.Port)),
		startedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		httpLn:      newSingleConnListener(ln.Addr()),
		clientConns: make(map[*trackedClientConn]struct{}),
	}
	inst.lastError.Store("")
	inst.rt = inst.newRuntime(cfg)
	inst.httpServer = &http.Server{
		Handler:           http.HandlerFunc(inst.handleHTTP),
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ErrorLog:          log.New(io.Discard, "", 0),
	}

	inst.wg.Add(2)
	go func() {
		defer inst.wg.Done()
		_ = inst.httpServer.Serve(inst.httpLn)
	}()
	go func() {
		defer inst.wg.Done()
		inst.acceptLoop()
	}()

	return inst, nil
}

func sameRuntimeConfig(a, b store.TunnelProxy) bool {
	return a.Name == b.Name &&
		a.OutletSiteID == b.OutletSiteID &&
		a.ListenHost == b.ListenHost &&
		a.ListenPort == b.ListenPort &&
		a.ConnectTimeoutMS == b.ConnectTimeoutMS &&
		a.IdleTimeoutMS == b.IdleTimeoutMS &&
		a.MaxConcurrentStreams == b.MaxConcurrentStreams &&
		a.ProxyUsername == b.ProxyUsername &&
		a.ProxyPassword == b.ProxyPassword
}

func isAddrInUse(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	if errno, ok := errors.AsType[syscall.Errno](err); ok && (errno == syscall.EADDRINUSE || errno == errnoWindowsAddrInUse) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "address already in use") ||
		strings.Contains(msg, "only one usage of each socket address")
}

// proxyRuntime owns a single generation of upstream HTTP transport, EvictIdle registration,
// and active tunnel.Conn registry so hot updates and invalidations cleanly isolate epochs.
type proxyRuntime struct {
	inst                 *proxyInstance
	outletSiteID         string
	connectTimeout       time.Duration
	idleTimeout          time.Duration
	maxConcurrentStreams int
	transport            *http.Transport
	unregEvict           func()
	ctx                  context.Context
	cancel               context.CancelFunc

	mu          sync.Mutex
	closed      bool
	activeConns map[*trackedTunnelConn]struct{}
	activeMisc  map[io.Closer]struct{}
}

type proxyInstance struct {
	mgr        *Manager
	tunnelMgr  *tunnel.Manager
	ln         net.Listener
	boundPort  int
	listenAddr string
	startedAt  string
	httpLn     *singleConnListener
	httpServer *http.Server

	stateMu     sync.Mutex
	cfg         store.TunnelProxy
	rt          *proxyRuntime
	stopping    bool
	clientConns map[*trackedClientConn]struct{}

	wg sync.WaitGroup

	activeStreams atomic.Int64
	totalDials    atomic.Int64
	failedDials   atomic.Int64
	bytesIn       atomic.Int64
	bytesOut      atomic.Int64
	lastError     atomic.Value // string
	lastErrorSeq  atomic.Uint64

	latMu    sync.Mutex
	latRing  [latencySampleRingSize]float64
	latCount int
	latNext  int
}

func (p *proxyInstance) newRuntime(cfg store.TunnelProxy) *proxyRuntime {
	maxStreams := cfg.MaxConcurrentStreams
	if maxStreams <= 0 {
		maxStreams = defaultProxyMaxStreams
	}
	rtCtx, rtCancel := context.WithCancel(context.Background())
	rt := &proxyRuntime{
		inst:                 p,
		outletSiteID:         cfg.OutletSiteID,
		connectTimeout:       time.Duration(cfg.ConnectTimeoutMS) * time.Millisecond,
		idleTimeout:          time.Duration(cfg.IdleTimeoutMS) * time.Millisecond,
		maxConcurrentStreams: maxStreams,
		ctx:                  rtCtx,
		cancel:               rtCancel,
		activeConns:          make(map[*trackedTunnelConn]struct{}),
		activeMisc:           make(map[io.Closer]struct{}),
	}
	rt.transport = &http.Transport{
		DialContext:           rt.dialAddr,
		Proxy:                 nil,
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		MaxIdleConns:          upstreamMaxIdleConns,
		MaxIdleConnsPerHost:   upstreamMaxIdlePerHost,
		MaxConnsPerHost:       maxStreams,
		IdleConnTimeout:       upstreamIdleConnTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	rt.unregEvict = p.tunnelMgr.RegisterEvictIdle(cfg.OutletSiteID, func() {
		rt.transport.CloseIdleConnections()
	})
	return rt
}

func (rt *proxyRuntime) drainAndTeardown(timeout time.Duration, reason string) {
	if rt == nil {
		return
	}
	if rt.transport != nil {
		rt.transport.CloseIdleConnections()
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		rt.mu.Lock()
		empty := len(rt.activeConns) == 0 || rt.closed
		rt.mu.Unlock()
		if empty {
			rt.teardown(reason)
			return
		}
		select {
		case <-deadline.C:
			rt.teardown(reason)
			return
		case <-ticker.C:
		}
	}
}

func (rt *proxyRuntime) teardown(reason string) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		return
	}
	rt.closed = true
	conns := make([]*trackedTunnelConn, 0, len(rt.activeConns))
	for c := range rt.activeConns {
		conns = append(conns, c)
	}
	clear(rt.activeConns)
	misc := make([]io.Closer, 0, len(rt.activeMisc))
	for c := range rt.activeMisc {
		misc = append(misc, c)
	}
	clear(rt.activeMisc)
	rt.mu.Unlock()

	if rt.cancel != nil {
		rt.cancel()
	}
	if rt.unregEvict != nil {
		rt.unregEvict()
	}
	if rt.transport != nil {
		rt.transport.CloseIdleConnections()
	}
	for _, c := range conns {
		_ = c.abort(mux.ResetCodeRouteInvalidated, reason)
	}
	for _, c := range misc {
		_ = c.Close()
	}
}

func (rt *proxyRuntime) dialAddr(ctx context.Context, network, addr string) (net.Conn, error) {
	var family uint8
	switch strings.ToLower(strings.TrimSpace(network)) {
	case "tcp", "":
		family = mux.FamilyAny
	case "tcp4":
		family = mux.FamilyIPv4
	case "tcp6":
		family = mux.FamilyIPv6
	default:
		return nil, &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: fmt.Sprintf("unsupported network %q", network)}
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: fmt.Sprintf("invalid address %q", addr), Err: err}
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return nil, &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: fmt.Sprintf("invalid port %q", portStr)}
	}
	if family == mux.FamilyAny {
		if ip := net.ParseIP(host); ip != nil {
			if ip.To4() != nil {
				family = mux.FamilyIPv4
			} else {
				family = mux.FamilyIPv6
			}
		}
	}
	return rt.dialTunnel(ctx, host, uint16(portNum), family)
}

func (rt *proxyRuntime) dialTunnel(ctx context.Context, host string, port uint16, family uint8) (*trackedTunnelConn, error) {
	p := rt.inst
	start := time.Now()
	p.totalDials.Add(1)

	fail := func(err error) (*trackedTunnelConn, error) {
		p.failedDials.Add(1)
		p.recordError(err.Error())
		return nil, err
	}

	rt.mu.Lock()
	isClosed := rt.closed
	rt.mu.Unlock()
	if isClosed {
		return fail(&tunnel.Error{
			Code:     tunnel.CodeRouteInvalidated,
			WireCode: mux.ResetCodeRouteInvalidated,
			Message:  "proxy runtime closed or replaced",
		})
	}

	if !p.acquireStreamSlot(rt.maxConcurrentStreams) {
		if rt.transport != nil {
			rt.transport.CloseIdleConnections()
		}
		if !p.acquireStreamSlot(rt.maxConcurrentStreams) {
			return fail(&tunnel.Error{
				Code:     tunnel.CodeStreamLimit,
				WireCode: mux.ResetCodeStreamLimit,
				Message:  fmt.Sprintf("proxy %s concurrent stream limit %d reached", p.cfg.ID, rt.maxConcurrentStreams),
			})
		}
	}

	if ctx == nil {
		ctx = context.Background()
	}
	dialCtx, cancelDial := context.WithCancel(ctx)
	stopAfter := context.AfterFunc(rt.ctx, cancelDial)
	conn, err := p.tunnelMgr.Dial(dialCtx, tunnel.DialRequest{
		HopSiteID:      rt.outletSiteID,
		Host:           host,
		Port:           port,
		Family:         family,
		ConnectTimeout: rt.connectTimeout,
		IdleTimeout:    rt.idleTimeout,
	})
	stopAfter()
	cancelDial()
	if err != nil {
		p.activeStreams.Add(-1)
		return fail(err)
	}

	tc := &trackedTunnelConn{
		Conn: conn,
		rt:   rt,
		inst: p,
	}

	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		_ = tc.abort(mux.ResetCodeRouteInvalidated, "proxy runtime invalidated during dial")
		return fail(&tunnel.Error{
			Code:     tunnel.CodeRouteInvalidated,
			WireCode: mux.ResetCodeRouteInvalidated,
			Message:  "proxy runtime invalidated during dial",
		})
	}
	rt.activeConns[tc] = struct{}{}
	rt.mu.Unlock()

	p.clearErrorIfUnchanged(p.lastErrorSeq.Load())
	p.clearErrorIfUnchanged(p.lastErrorSeq.Load())
	p.recordLatency(float64(time.Since(start).Microseconds()) / 1000.0)
	return tc, nil
}

func (rt *proxyRuntime) dialUDPTunnel(ctx context.Context, family uint8) (*trackedUDPConn, error) {
	p := rt.inst
	p.totalDials.Add(1)

	fail := func(err error) (*trackedUDPConn, error) {
		p.failedDials.Add(1)
		p.recordError(err.Error())
		return nil, err
	}

	rt.mu.Lock()
	isClosed := rt.closed
	rt.mu.Unlock()
	if isClosed {
		return fail(&tunnel.Error{
			Code:     tunnel.CodeRouteInvalidated,
			WireCode: mux.ResetCodeRouteInvalidated,
			Message:  "proxy runtime closed or replaced",
		})
	}
	if !p.acquireStreamSlot(rt.maxConcurrentStreams) {
		return fail(&tunnel.Error{
			Code:     tunnel.CodeStreamLimit,
			WireCode: mux.ResetCodeStreamLimit,
			Message:  fmt.Sprintf("proxy %s concurrent stream limit %d reached", p.cfg.ID, rt.maxConcurrentStreams),
		})
	}
	if ctx == nil {
		ctx = context.Background()
	}
	dialCtx, cancelDial := context.WithCancel(ctx)
	stopAfter := context.AfterFunc(rt.ctx, cancelDial)
	conn, err := p.tunnelMgr.DialUDP(dialCtx, rt.outletSiteID, family, rt.idleTimeout)
	stopAfter()
	cancelDial()
	if err != nil {
		p.activeStreams.Add(-1)
		return fail(err)
	}
	uc := &trackedUDPConn{
		UDPConn: conn,
		rt:      rt,
		inst:    p,
	}
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		_ = uc.Close()
		return fail(&tunnel.Error{
			Code:     tunnel.CodeRouteInvalidated,
			WireCode: mux.ResetCodeRouteInvalidated,
			Message:  "proxy runtime closed during UDP dial",
		})
	}
	rt.activeMisc[uc] = struct{}{}
	rt.mu.Unlock()

	p.clearErrorIfUnchanged(p.lastErrorSeq.Load())
	return uc, nil
}

func (rt *proxyRuntime) openReverseBind(ctx context.Context, bindHost string, bindPort uint16, singleAccept bool, onAccept func(*mux.Stream)) (mux.BindAckResponse, *mux.Session, uint32, error) {
	p := rt.inst
	p.totalDials.Add(1)

	rt.mu.Lock()
	isClosed := rt.closed
	rt.mu.Unlock()
	if isClosed {
		err := &tunnel.Error{
			Code:     tunnel.CodeRouteInvalidated,
			WireCode: mux.ResetCodeRouteInvalidated,
			Message:  "proxy runtime closed or replaced",
		}
		p.failedDials.Add(1)
		p.recordError(err.Error())
		return mux.BindAckResponse{}, nil, 0, err
	}
	if !p.acquireStreamSlot(rt.maxConcurrentStreams) {
		err := &tunnel.Error{
			Code:     tunnel.CodeStreamLimit,
			WireCode: mux.ResetCodeStreamLimit,
			Message:  fmt.Sprintf("proxy %s concurrent stream limit %d reached", p.cfg.ID, rt.maxConcurrentStreams),
		}
		p.failedDials.Add(1)
		p.recordError(err.Error())
		return mux.BindAckResponse{}, nil, 0, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	dialCtx, cancelDial := context.WithCancel(ctx)
	stopAfter := context.AfterFunc(rt.ctx, cancelDial)
	ack, sess, bindID, err := p.tunnelMgr.OpenReverseBind(dialCtx, rt.outletSiteID, mux.BindOpenRequest{
		BindHost:     bindHost,
		BindPort:     bindPort,
		SingleAccept: singleAccept,
	}, onAccept)
	stopAfter()
	cancelDial()
	if err != nil {
		p.activeStreams.Add(-1)
		p.failedDials.Add(1)
		p.recordError(err.Error())
		return mux.BindAckResponse{}, nil, 0, err
	}
	rt.mu.Lock()
	closedNow := rt.closed
	rt.mu.Unlock()
	if closedNow {
		_ = p.tunnelMgr.CloseReverseBind(context.Background(), sess, bindID)
		p.activeStreams.Add(-1)
		err := &tunnel.Error{
			Code:     tunnel.CodeRouteInvalidated,
			WireCode: mux.ResetCodeRouteInvalidated,
			Message:  "proxy runtime closed during reverse bind",
		}
		p.failedDials.Add(1)
		p.recordError(err.Error())
		return mux.BindAckResponse{}, nil, 0, err
	}
	p.clearErrorIfUnchanged(p.lastErrorSeq.Load())
	return ack, sess, bindID, nil
}

func (rt *proxyRuntime) releasePendingBindSlot() {
	if rt != nil && rt.inst != nil {
		rt.inst.activeStreams.Add(-1)
	}
}

func (rt *proxyRuntime) closeReverseBind(sess *mux.Session, bindID uint32) {
	if rt == nil || rt.inst == nil {
		return
	}
	if rt.inst.tunnelMgr != nil {
		_ = rt.inst.tunnelMgr.CloseReverseBind(context.Background(), sess, bindID)
	}
	rt.inst.activeStreams.Add(-1)
}

func (rt *proxyRuntime) wrapReverseAcceptedStream(st *mux.Stream) *trackedReverseStream {
	if st == nil || rt == nil || rt.inst == nil {
		return nil
	}
	p := rt.inst
	if !p.acquireStreamSlot(rt.maxConcurrentStreams) {
		p.failedDials.Add(1)
		_ = st.AbortLocal(mux.ResetCodeStreamLimit, "proxy concurrent stream limit reached")
		return nil
	}
	trs := &trackedReverseStream{
		Stream: st,
		rt:     rt,
		inst:   p,
	}
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		p.activeStreams.Add(-1)
		_ = st.Close()
		return nil
	}
	rt.activeMisc[trs] = struct{}{}
	rt.mu.Unlock()
	return trs
}

type trackedUDPConn struct {
	*tunnel.UDPConn
	rt        *proxyRuntime
	inst      *proxyInstance
	closeOnce sync.Once
}

func (c *trackedUDPConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		if c.rt != nil {
			c.rt.mu.Lock()
			delete(c.rt.activeMisc, c)
			c.rt.mu.Unlock()
		}
		c.inst.activeStreams.Add(-1)
		err = c.UDPConn.Close()
	})
	return err
}

type trackedReverseStream struct {
	*mux.Stream
	rt        *proxyRuntime
	inst      *proxyInstance
	closeOnce sync.Once
}

func (c *trackedReverseStream) Read(p []byte) (int, error) {
	n, err := c.Stream.Read(p)
	if n > 0 {
		c.inst.bytesIn.Add(int64(n))
	}
	return n, err
}

func (c *trackedReverseStream) WriteTo(w io.Writer) (int64, error) {
	n, err := c.Stream.WriteTo(w)
	if n > 0 {
		c.inst.bytesIn.Add(n)
	}
	return n, err
}

func (c *trackedReverseStream) Write(p []byte) (int, error) {
	n, err := c.Stream.Write(p)
	if n > 0 {
		c.inst.bytesOut.Add(int64(n))
	}
	return n, err
}

func (c *trackedReverseStream) Close() error {
	var err error
	c.closeOnce.Do(func() {
		if c.rt != nil {
			c.rt.mu.Lock()
			delete(c.rt.activeMisc, c)
			c.rt.mu.Unlock()
		}
		c.inst.activeStreams.Add(-1)
		err = c.Stream.Close()
	})
	return err
}

type trackedTunnelConn struct {
	*tunnel.Conn
	rt        *proxyRuntime
	inst      *proxyInstance
	closeOnce sync.Once
}

func (c *trackedTunnelConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.inst.bytesIn.Add(int64(n))
	}
	return n, err
}

func (c *trackedTunnelConn) WriteTo(w io.Writer) (int64, error) {
	n, err := c.Conn.WriteTo(w)
	if n > 0 {
		c.inst.bytesIn.Add(n)
	}
	return n, err
}

func (c *trackedTunnelConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.inst.bytesOut.Add(int64(n))
	}
	return n, err
}

func (c *trackedTunnelConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.rt.mu.Lock()
		delete(c.rt.activeConns, c)
		c.rt.mu.Unlock()
		c.inst.activeStreams.Add(-1)
		err = c.Conn.Close()
	})
	return err
}

func (c *trackedTunnelConn) abort(code uint16, msg string) error {
	var err error
	c.closeOnce.Do(func() {
		c.rt.mu.Lock()
		delete(c.rt.activeConns, c)
		c.rt.mu.Unlock()
		c.inst.activeStreams.Add(-1)
		err = c.Abort(code, msg)
	})
	return err
}

func (p *proxyInstance) config() store.TunnelProxy {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.cfg
}

func (p *proxyInstance) outletSiteID() string {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.cfg.OutletSiteID
}

func (p *proxyInstance) currentRuntime() *proxyRuntime {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	if p.stopping {
		return nil
	}
	return p.rt
}

func (p *proxyInstance) allowedListenHosts() []string {
	if p == nil || p.mgr == nil {
		return nil
	}
	return p.mgr.AllowedListenHosts()
}

func (p *proxyInstance) updateMetadata(cfg store.TunnelProxy) {
	p.stateMu.Lock()
	p.cfg.Name = cfg.Name
	p.cfg.AutoStart = cfg.AutoStart
	p.cfg.ProxyUsername = cfg.ProxyUsername
	p.cfg.ProxyPassword = cfg.ProxyPassword
	p.cfg.OwnerTokenID = cfg.OwnerTokenID
	p.cfg.UpdatedAt = cfg.UpdatedAt
	p.stateMu.Unlock()
}

func (p *proxyInstance) hotSwapRuntime(cfg store.TunnelProxy) *proxyRuntime {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	if p.stopping {
		return nil
	}
	oldRT := p.rt
	p.cfg = cfg
	p.rt = p.newRuntime(cfg)
	p.clearError()
	return oldRT
}

func (p *proxyInstance) rotateRuntimeForOutlet(siteID string) *proxyRuntime {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	if p.stopping || p.cfg.OutletSiteID != siteID {
		return nil
	}
	oldRT := p.rt
	p.rt = p.newRuntime(p.cfg)
	p.clearError()
	return oldRT
}

func (p *proxyInstance) trackGoroutine() bool {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	if p.stopping {
		return false
	}
	p.wg.Add(1)
	return true
}

func (p *proxyInstance) trackClientConn(raw net.Conn) (*trackedClientConn, bool) {
	tc := &trackedClientConn{Conn: raw, inst: p}
	p.stateMu.Lock()
	if p.stopping {
		p.stateMu.Unlock()
		_ = raw.Close()
		return nil, false
	}
	p.clientConns[tc] = struct{}{}
	p.stateMu.Unlock()
	return tc, true
}

func (p *proxyInstance) stop(reason string) {
	p.stateMu.Lock()
	if p.stopping {
		p.stateMu.Unlock()
		return
	}
	p.stopping = true
	oldRT := p.rt
	p.rt = nil
	conns := make([]*trackedClientConn, 0, len(p.clientConns))
	for c := range p.clientConns {
		conns = append(conns, c)
	}
	clear(p.clientConns)
	p.stateMu.Unlock()

	_ = p.ln.Close()
	_ = p.httpServer.Close()
	_ = p.httpLn.Close()
	if oldRT != nil {
		oldRT.teardown(reason)
	}
	for _, c := range conns {
		_ = c.Close()
	}
	p.wg.Wait()
}

func (p *proxyInstance) acquireStreamSlot(maxStreams int) bool {
	for {
		cur := p.activeStreams.Load()
		if maxStreams > 0 && int(cur) >= maxStreams {
			return false
		}
		if p.activeStreams.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

func (p *proxyInstance) recordError(msg string) {
	p.lastErrorSeq.Add(1)
	p.lastError.Store(msg)
}

func (p *proxyInstance) clearError() {
	p.lastErrorSeq.Add(1)
	p.lastError.Store("")
}

func (p *proxyInstance) clearErrorIfUnchanged(seq uint64) {
	if p.lastErrorSeq.Load() == seq {
		p.lastError.Store("")
	}
}

func (p *proxyInstance) recordLatency(ms float64) {
	p.latMu.Lock()
	p.latRing[p.latNext] = ms
	p.latNext = (p.latNext + 1) % latencySampleRingSize
	if p.latCount < latencySampleRingSize {
		p.latCount++
	}
	p.latMu.Unlock()
}

func (p *proxyInstance) latencyPercentiles() (p50, p95 float64) {
	p.latMu.Lock()
	n := p.latCount
	if n == 0 {
		p.latMu.Unlock()
		return 0, 0
	}
	samples := make([]float64, n)
	copy(samples, p.latRing[:n])
	p.latMu.Unlock()

	slices.Sort(samples)
	return tunnel.Percentile(samples, 0.50), tunnel.Percentile(samples, 0.95)
}

func (p *proxyInstance) status() ProxyStatus {
	p.stateMu.Lock()
	cfg := p.cfg
	running := !p.stopping
	p.stateMu.Unlock()

	p50, p95 := p.latencyPercentiles()
	lastErr, _ := p.lastError.Load().(string)
	return ProxyStatus{
		ID:                  cfg.ID,
		Name:                cfg.Name,
		OutletSiteID:        cfg.OutletSiteID,
		ListenHost:          cfg.ListenHost,
		ListenPort:          cfg.ListenPort,
		BoundPort:           p.boundPort,
		ListenAddr:          p.listenAddr,
		Running:             running,
		ActiveStreams:       p.activeStreams.Load(),
		TotalDials:          p.totalDials.Load(),
		FailedDials:         p.failedDials.Load(),
		BytesIn:             p.bytesIn.Load(),
		BytesOut:            p.bytesOut.Load(),
		FirstByteLatencyP50: p50,
		FirstByteLatencyP95: p95,
		LastError:           lastErr,
		StartedAt:           p.startedAt,
	}
}

func (p *proxyInstance) acceptLoop() {
	for {
		rawConn, err := p.ln.Accept()
		if err != nil {
			return
		}
		if tc, ok := rawConn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		conn, ok := p.trackClientConn(rawConn)
		if !ok {
			continue
		}
		if !p.trackGoroutine() {
			_ = conn.Close()
			return
		}
		go func() {
			defer p.wg.Done()
			p.dispatchConn(conn)
		}()
	}
}

func (p *proxyInstance) dispatchConn(conn *trackedClientConn) {
	br := bufio.NewReaderSize(conn, 8192)
	_ = conn.SetReadDeadline(time.Now().Add(initialPeekTimeout))
	peek, err := br.Peek(1)
	if err != nil {
		if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
			p.failedDials.Add(1)
			p.recordError(fmt.Sprintf("initial protocol peek failed: %v", err))
		}
		_ = conn.Close()
		return
	}

	first := peek[0]
	switch {
	case first == 0x05:
		defer conn.Close()
		p.handleSOCKS5(conn, br)
	case first == 0x04:
		p.failedDials.Add(1)
		p.recordError("unsupported protocol: SOCKS4 (0x04) rejected on loopback proxy")
		_ = conn.Close()
	case first == 0x16:
		p.failedDials.Add(1)
		p.recordError("unsupported protocol: TLS ClientHello (0x16) rejected on plaintext loopback proxy")
		_ = conn.Close()
	case (first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z'):
		_ = conn.SetReadDeadline(time.Time{})
		bc := &bufferedConn{Conn: conn, r: br}
		if !p.httpLn.enqueue(bc) {
			_ = bc.Close()
		}
	default:
		p.failedDials.Add(1)
		p.recordError(fmt.Sprintf("unsupported protocol: unexpected initial byte 0x%02x", first))
		_ = conn.Close()
	}
}

type closeWriter interface {
	CloseWrite() error
}

type closeReader interface {
	CloseRead() error
}

type trackedClientConn struct {
	net.Conn
	inst      *proxyInstance
	closeOnce sync.Once
}

func (c *trackedClientConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.inst.stateMu.Lock()
		delete(c.inst.clientConns, c)
		c.inst.stateMu.Unlock()
		err = c.Conn.Close()
	})
	return err
}

func (c *trackedClientConn) CloseWrite() error {
	if cw, ok := c.Conn.(closeWriter); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (c *trackedClientConn) CloseRead() error {
	if cr, ok := c.Conn.(closeReader); ok {
		return cr.CloseRead()
	}
	return nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}

func (c *bufferedConn) CloseWrite() error {
	if cw, ok := c.Conn.(closeWriter); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (c *bufferedConn) CloseRead() error {
	if cr, ok := c.Conn.(closeReader); ok {
		return cr.CloseRead()
	}
	return nil
}

func propagateHalfClose(dst io.ReadWriteCloser) {
	if cw, ok := dst.(closeWriter); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = dst.Close()
}

func relayBidirectional(a, b io.ReadWriteCloser) {
	var wg sync.WaitGroup
	wg.Add(2)

	copyOneWay := func(dst, src io.ReadWriteCloser) {
		defer wg.Done()
		bufPtr, ok := relayBufPool.Get().(*[]byte)
		if !ok {
			b := make([]byte, 32*1024)
			bufPtr = &b
		}
		defer relayBufPool.Put(bufPtr)

		_, err := io.CopyBuffer(dst, src, *bufPtr)
		if err == nil {
			propagateHalfClose(dst)
			return
		}
		_ = dst.Close()
		_ = src.Close()
	}

	go copyOneWay(b, a)
	go copyOneWay(a, b)
	wg.Wait()
}
