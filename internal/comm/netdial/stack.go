package netdial

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noone/internal/comm/tlsfp"
)

var (
	ErrStackClosed   = errors.New("netdial: endpoint stack closed")
	ErrProxyConflict = tlsfp.ErrProxyDialConflict
)

type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type PoolOptions struct {
	DialTimeout           time.Duration
	KeepAlive             time.Duration
	MaxIdleConns          int
	MaxIdleConnsPerHost   int
	MaxConnsPerHost       int
	IdleConnTimeout       time.Duration
	TLSHandshakeTimeout   time.Duration
	ExpectContinueTimeout time.Duration
	HTTP2SendPingTimeout  time.Duration
	HTTP2PingTimeout      time.Duration
}

func DirectPoolOptions() PoolOptions {
	return PoolOptions{
		DialTimeout:           10 * time.Second,
		KeepAlive:             30 * time.Second,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		MaxConnsPerHost:       0,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		HTTP2SendPingTimeout:  30 * time.Second,
		HTTP2PingTimeout:      15 * time.Second,
	}
}

func SiteProxyPoolOptions() PoolOptions {
	return PoolOptions{
		DialTimeout:           15 * time.Second,
		KeepAlive:             30 * time.Second,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   1,
		MaxConnsPerHost:       16,
		IdleConnTimeout:       10 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		HTTP2SendPingTimeout:  30 * time.Second,
		HTTP2PingTimeout:      15 * time.Second,
	}
}

type StackConfig struct {
	RouteKey       string
	ProxyURL       string
	DialContext    DialFunc
	TLSVerify      bool
	CACertPEM      string
	TLSFingerprint string
	TLSJA3         string
	Pool           PoolOptions
}

type EndpointStack struct {
	routeKey        string
	effectivePreset string
	ja3Hash         string
	uaFamily        string
	h2Client        *http.Client
	h1Client        *http.Client
	stickyCookies   *StickyCookieStore
	dialTunnel      func(ctx context.Context, network, addr string) (net.Conn, error)

	closed    atomic.Bool
	mu        sync.Mutex
	openConns map[*trackedConn]struct{}
}

func NewEndpointStack(cfg StackConfig) (*EndpointStack, error) {
	if strings.TrimSpace(cfg.ProxyURL) != "" && cfg.DialContext != nil {
		return nil, ErrProxyConflict
	}

	pool := cfg.Pool
	if pool == (PoolOptions{}) {
		if cfg.DialContext != nil {
			pool = SiteProxyPoolOptions()
		} else {
			pool = DirectPoolOptions()
		}
	}

	stack := &EndpointStack{
		routeKey:      cfg.RouteKey,
		stickyCookies: NewStickyCookieStore(),
		openConns:     make(map[*trackedConn]struct{}),
	}

	var wrappedDial DialFunc
	if cfg.DialContext != nil {
		baseDial := cfg.DialContext
		wrappedDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if stack.closed.Load() {
				return nil, ErrStackClosed
			}
			conn, err := baseDial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return stack.trackConn(conn), nil
		}
	}

	baseOpts := tlsfp.ClientOptions{
		ProxyURL:              cfg.ProxyURL,
		DialContext:           wrappedDial,
		TLSVerify:             cfg.TLSVerify,
		CACertPEM:             cfg.CACertPEM,
		Fingerprint:           cfg.TLSFingerprint,
		JA3:                   cfg.TLSJA3,
		Timeout:               0,
		HandshakeLimit:        pool.TLSHandshakeTimeout,
		DialTimeout:           pool.DialTimeout,
		KeepAlive:             pool.KeepAlive,
		MaxIdleConns:          pool.MaxIdleConns,
		MaxIdleConnsPerHost:   pool.MaxIdleConnsPerHost,
		MaxConnsPerHost:       pool.MaxConnsPerHost,
		IdleConnTimeout:       pool.IdleConnTimeout,
		ExpectContinueTimeout: pool.ExpectContinueTimeout,
		HTTP2SendPingTimeout:  pool.HTTP2SendPingTimeout,
		HTTP2PingTimeout:      pool.HTTP2PingTimeout,
	}

	spec, err := tlsfp.ResolveTransportSpec(baseOpts)
	if err != nil {
		return nil, err
	}

	h2Opts := baseOpts
	h2Opts.EnableHTTP2 = true
	h2Built := tlsfp.NewHTTPClientFromSpec(spec, h2Opts)

	h1Opts := baseOpts
	h1Opts.EnableHTTP2 = false
	h1Built := tlsfp.NewHTTPClientFromSpec(spec, h1Opts)

	stack.effectivePreset = spec.EffectivePreset
	stack.ja3Hash = spec.JA3Hash
	stack.uaFamily = spec.UAFamily
	stack.h2Client = h2Built.Client
	stack.h1Client = h1Built.Client
	stack.dialTunnel = h1Built.DialTunnel
	return stack, nil
}

func (s *EndpointStack) HTTPClient(enableHTTP2 bool) *http.Client {
	if s == nil {
		return nil
	}
	if enableHTTP2 {
		return s.h2Client
	}
	return s.h1Client
}

func (s *EndpointStack) RouteKey() string        { return s.routeKey }
func (s *EndpointStack) UAFamily() string        { return s.uaFamily }
func (s *EndpointStack) EffectivePreset() string { return s.effectivePreset }
func (s *EndpointStack) JA3Hash() string         { return s.ja3Hash }
func (s *EndpointStack) StickyCookies() *StickyCookieStore {
	if s == nil {
		return nil
	}
	return s.stickyCookies
}

func (s *EndpointStack) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if s == nil {
		return nil, ErrStackClosed
	}
	if s.closed.Load() {
		return nil, ErrStackClosed
	}
	if s.dialTunnel == nil {
		return nil, errors.New("netdial: tunnel dialer unavailable")
	}
	conn, err := s.dialTunnel(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return s.trackConn(conn), nil
}

func (s *EndpointStack) CloseIdleConnections() {
	if s == nil {
		return
	}
	if s.h2Client != nil {
		s.h2Client.CloseIdleConnections()
	}
	if s.h1Client != nil {
		s.h1Client.CloseIdleConnections()
	}
}

func (s *EndpointStack) Close() {
	if s == nil {
		return
	}
	s.closed.Store(true)
	s.CloseIdleConnections()

	s.mu.Lock()
	conns := make([]*trackedConn, 0, len(s.openConns))
	for tc := range s.openConns {
		conns = append(conns, tc)
	}
	clear(s.openConns)
	s.mu.Unlock()

	for _, tc := range conns {
		_ = tc.Conn.Close()
	}
}

func (s *EndpointStack) trackConn(c net.Conn) net.Conn {
	if tracked, ok := c.(*trackedConn); ok && tracked.stack == s {
		return tracked
	}
	tc := &trackedConn{Conn: c, stack: s}
	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		_ = c.Close()
		return tc
	}
	s.openConns[tc] = struct{}{}
	s.mu.Unlock()
	return tc
}

type trackedConn struct {
	net.Conn
	stack     *EndpointStack
	closeOnce sync.Once
}

func (tc *trackedConn) Close() error {
	var err error
	tc.closeOnce.Do(func() {
		tc.stack.mu.Lock()
		delete(tc.stack.openConns, tc)
		tc.stack.mu.Unlock()
		err = tc.Conn.Close()
	})
	return err
}
