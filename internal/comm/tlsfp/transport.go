package tlsfp

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/http2"
	"golang.org/x/net/proxy"
)

// ErrInvalidCACert is returned when CACertPEM cannot be parsed.
var ErrInvalidCACert = errors.New("failed to parse custom CA certificate PEM")

// ErrInvalidProxy is returned when ProxyURL cannot be parsed or is unsupported.
var ErrInvalidProxy = errors.New("invalid proxy URL")

// ClientOptions configures an outbound uTLS-backed HTTP client.
type ClientOptions struct {
	ProxyURL       string
	TLSVerify      bool
	CACertPEM      string
	Fingerprint    string
	JA3            string
	EnableHTTP2    bool
	Timeout        time.Duration
	HandshakeLimit time.Duration
}

// BuiltClient bundles the configured http.Client alongside its resolved TLS fingerprint metadata.
type BuiltClient struct {
	Client          *http.Client
	EffectivePreset string
	JA3Hash         string
	UAFamily        string
}

type preDialedConnKey struct{}

type preDialedSlot struct {
	mu   sync.Mutex
	conn *utls.UConn
}

func (s *preDialedSlot) take() *utls.UConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.conn
	s.conn = nil
	return c
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}

// NewHTTPClient creates an *http.Client using uTLS for all outbound TLS handshakes
// and randomized browser User-Agent strings whenever a request omits User-Agent.
func NewHTTPClient(opts ClientOptions) (*BuiltClient, error) {
	normFP, normJA3, ja3Hash, err := ValidateConfig(opts.Fingerprint, opts.JA3)
	if err != nil {
		return nil, err
	}

	resolvedPreset := normFP
	if resolvedPreset == PresetInherit || resolvedPreset == PresetRandomBrowser {
		resolvedPreset = PickRandomBrowserPreset()
	}

	var parsedJA3 *ParsedJA3
	if resolvedPreset == PresetCustomJA3 {
		parsedJA3, err = ParseJA3(normJA3)
		if err != nil {
			return nil, err
		}
		ja3Hash = parsedJA3.MD5Hex
	}

	var rootPool *x509.CertPool
	insecureSkip := !opts.TLSVerify
	if strings.TrimSpace(opts.CACertPEM) != "" {
		pool, poolErr := x509.SystemCertPool()
		if poolErr != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(opts.CACertPEM)) {
			return nil, ErrInvalidCACert
		}
		rootPool = pool
		insecureSkip = false
	}

	var proxyURL *url.URL
	var httpOnlyProxyFn func(*http.Request) (*url.URL, error)
	if strings.TrimSpace(opts.ProxyURL) != "" {
		pu, parseErr := url.Parse(strings.TrimSpace(opts.ProxyURL))
		if parseErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidProxy, parseErr)
		}
		if pu.Scheme == "" || pu.Host == "" {
			return nil, fmt.Errorf("%w: missing scheme or host", ErrInvalidProxy)
		}
		switch strings.ToLower(pu.Scheme) {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidProxy, pu.Scheme)
		}
		proxyURL = pu
		// Apply http.Transport.Proxy only for plaintext http:// targets so https://
		// always goes through DialTLSContext -> dialTunnel -> uTLS (never stdlib TLS).
		httpOnlyProxyFn = func(req *http.Request) (*url.URL, error) {
			if req != nil && req.URL != nil && strings.EqualFold(req.URL.Scheme, "https") {
				return nil, nil
			}
			return pu, nil
		}
	}

	hsTimeout := opts.HandshakeLimit
	if hsTimeout <= 0 {
		hsTimeout = 10 * time.Second
	}

	rt := &utlsRoundTripper{
		proxyURL:       proxyURL,
		rootPool:       rootPool,
		insecureSkip:   insecureSkip,
		preset:         resolvedPreset,
		parsedJA3:      parsedJA3,
		uaFamily:       UAFamilyForPreset(resolvedPreset),
		enableHTTP2:    opts.EnableHTTP2,
		handshakeLimit: hsTimeout,
		dialer: &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		},
		protoByAddr: make(map[string]string),
	}

	rt.h1 = &http.Transport{
		Proxy:                 httpOnlyProxyFn,
		DialContext:           rt.dialer.DialContext,
		DialTLSContext:        rt.dialTLSForH1,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   hsTimeout,
		ExpectContinueTimeout: 1 * time.Second,
		// Disable stdlib auto-H2 so ALPN dispatch is controlled strictly by utlsRoundTripper.
		TLSNextProto: make(map[string]func(authority string, c *tls.Conn) http.RoundTripper),
	}
	if opts.EnableHTTP2 {
		rt.h2 = &http2.Transport{
			DialTLSContext: rt.dialTLSForH2,
		}
	}

	return &BuiltClient{
		Client: &http.Client{
			Transport: rt,
			Timeout:   opts.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		EffectivePreset: resolvedPreset,
		JA3Hash:         ja3Hash,
		UAFamily:        rt.uaFamily,
	}, nil
}

type utlsRoundTripper struct {
	proxyURL       *url.URL
	rootPool       *x509.CertPool
	insecureSkip   bool
	preset         string
	parsedJA3      *ParsedJA3
	uaFamily       string
	enableHTTP2    bool
	handshakeLimit time.Duration
	dialer         *net.Dialer

	h1 *http.Transport
	h2 *http2.Transport

	protoMu     sync.RWMutex
	protoByAddr map[string]string
}

func (rt *utlsRoundTripper) CloseIdleConnections() {
	if rt.h1 != nil {
		rt.h1.CloseIdleConnections()
	}
	if rt.h2 != nil {
		rt.h2.CloseIdleConnections()
	}
}

func (rt *utlsRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header == nil || !HasExplicitUserAgent(req.Header) {
		cloned := req.Clone(req.Context())
		EnsureRequestUserAgent(cloned.Header, rt.uaFamily)
		req = cloned
	}

	if !strings.EqualFold(req.URL.Scheme, "https") {
		return rt.h1.RoundTrip(req)
	}
	if !rt.enableHTTP2 || rt.h2 == nil {
		return rt.h1.RoundTrip(req)
	}

	addr := canonicalAddr(req.URL)
	rt.protoMu.RLock()
	proto, known := rt.protoByAddr[addr]
	rt.protoMu.RUnlock()

	if known {
		if proto == "h2" {
			return rt.h2.RoundTrip(req)
		}
		return rt.h1.RoundTrip(req)
	}

	// First HTTPS request to addr: perform uTLS handshake, detect ALPN, then pass the conn to h2 or h1.
	uconn, err := rt.dialUTLS(req.Context(), "tcp", addr, true)
	if err != nil {
		return nil, err
	}
	negotiated := uconn.ConnectionState().NegotiatedProtocol
	if negotiated != "h2" {
		negotiated = "http/1.1"
	}

	rt.protoMu.Lock()
	rt.protoByAddr[addr] = negotiated
	rt.protoMu.Unlock()

	slot := &preDialedSlot{conn: uconn}
	ctx := context.WithValue(req.Context(), preDialedConnKey{}, slot)
	reqWithConn := req.WithContext(ctx)
	defer func() {
		if leftover := slot.take(); leftover != nil {
			_ = leftover.Close()
		}
	}()

	if negotiated == "h2" {
		return rt.h2.RoundTrip(reqWithConn)
	}
	return rt.h1.RoundTrip(reqWithConn)
}

func (rt *utlsRoundTripper) dialTLSForH1(ctx context.Context, network, addr string) (net.Conn, error) {
	if slot, ok := ctx.Value(preDialedConnKey{}).(*preDialedSlot); ok {
		if c := slot.take(); c != nil {
			return c, nil
		}
	}
	return rt.dialUTLS(ctx, network, addr, false)
}

func (rt *utlsRoundTripper) dialTLSForH2(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
	if slot, ok := ctx.Value(preDialedConnKey{}).(*preDialedSlot); ok {
		if c := slot.take(); c != nil {
			return c, nil
		}
	}
	return rt.dialUTLS(ctx, network, addr, true)
}

func (rt *utlsRoundTripper) dialUTLS(ctx context.Context, network, addr string, allowH2 bool) (*utls.UConn, error) {
	rawConn, err := rt.dialTunnel(ctx, network, addr)
	if err != nil {
		return nil, err
	}

	host, _, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		host = addr
	}

	ucfg := &utls.Config{
		ServerName:         host,
		InsecureSkipVerify: rt.insecureSkip,
		RootCAs:            rt.rootPool,
		MinVersion:         utls.VersionTLS12,
	}

	uconn, err := rt.buildUConn(rawConn, ucfg, allowH2)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}

	hsCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		hsCtx, cancel = context.WithTimeout(ctx, rt.handshakeLimit)
		defer cancel()
	}

	if err := uconn.HandshakeContext(hsCtx); err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	return uconn, nil
}

func (rt *utlsRoundTripper) buildUConn(rawConn net.Conn, ucfg *utls.Config, allowH2 bool) (*utls.UConn, error) {
	if rt.preset == PresetRandomizedTLS {
		if allowH2 {
			return utls.UClient(rawConn, ucfg, utls.HelloRandomizedALPN), nil
		}
		ucfg.NextProtos = []string{"http/1.1"}
		return utls.UClient(rawConn, ucfg, utls.HelloRandomizedNoALPN), nil
	}

	if rt.preset == PresetCustomJA3 {
		spec, err := BuildClientHelloSpec(rt.parsedJA3, allowH2)
		if err != nil {
			return nil, err
		}
		uconn := utls.UClient(rawConn, ucfg, utls.HelloCustom)
		if err := uconn.ApplyPreset(&spec); err != nil {
			return nil, err
		}
		return uconn, nil
	}

	helloID, ok := clientHelloIDForPreset(rt.preset)
	if !ok {
		helloID = utls.HelloChrome_133
	}
	spec, err := utls.UTLSIdToSpec(helloID)
	if err != nil {
		return nil, err
	}
	if !allowH2 {
		spec.Extensions = forceHTTP1Extensions(spec.Extensions)
	}
	uconn := utls.UClient(rawConn, ucfg, utls.HelloCustom)
	if err := uconn.ApplyPreset(&spec); err != nil {
		return nil, err
	}
	return uconn, nil
}

func forceHTTP1Extensions(exts []utls.TLSExtension) []utls.TLSExtension {
	out := make([]utls.TLSExtension, 0, len(exts))
	for _, ext := range exts {
		switch e := ext.(type) {
		case *utls.ALPNExtension:
			out = append(out, &utls.ALPNExtension{AlpnProtocols: []string{"http/1.1"}})
		case *utls.ApplicationSettingsExtension, *utls.ApplicationSettingsExtensionNew:
			// ALPS extensions require h2; drop when forcing HTTP/1.1 (e.g. WebSocket Upgrade / Duplex).
			continue
		default:
			out = append(out, e)
		}
	}
	return out
}

func (rt *utlsRoundTripper) dialTunnel(ctx context.Context, network, addr string) (net.Conn, error) {
	if rt.proxyURL == nil {
		return rt.dialer.DialContext(ctx, network, addr)
	}

	scheme := strings.ToLower(rt.proxyURL.Scheme)
	switch scheme {
	case "socks5", "socks5h":
		d, err := proxy.FromURL(rt.proxyURL, rt.dialer)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidProxy, err)
		}
		if cd, ok := d.(proxy.ContextDialer); ok {
			return cd.DialContext(ctx, network, addr)
		}
		return d.Dial(network, addr)

	case "http", "https":
		proxyAddr := canonicalProxyAddr(rt.proxyURL)
		var proxyConn net.Conn
		var err error
		if scheme == "https" {
			proxyConn, err = rt.dialUTLS(ctx, network, proxyAddr, false)
		} else {
			proxyConn, err = rt.dialer.DialContext(ctx, network, proxyAddr)
		}
		if err != nil {
			return nil, err
		}
		return rt.sendHTTPConnect(ctx, proxyConn, addr)

	default:
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidProxy, scheme)
	}
}

func (rt *utlsRoundTripper) sendHTTPConnect(ctx context.Context, conn net.Conn, targetAddr string) (net.Conn, error) {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
		defer func() { _ = conn.SetDeadline(time.Time{}) }()
	}

	var buf strings.Builder
	fmt.Fprintf(&buf, "CONNECT %s HTTP/1.1\r\n", targetAddr)
	fmt.Fprintf(&buf, "Host: %s\r\n", targetAddr)
	fmt.Fprintf(&buf, "User-Agent: %s\r\n", RandomUserAgent(rt.uaFamily))
	if rt.proxyURL != nil && rt.proxyURL.User != nil {
		user := rt.proxyURL.User.Username()
		pass, _ := rt.proxyURL.User.Password()
		creds := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		fmt.Fprintf(&buf, "Proxy-Authorization: Basic %s\r\n", creds)
	}
	buf.WriteString("\r\n")

	if _, err := conn.Write([]byte(buf.String())); err != nil {
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy CONNECT %s failed with HTTP %d %s", targetAddr, resp.StatusCode, resp.Status)
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

func canonicalAddr(u *url.URL) string {
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "wss") {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}

func canonicalProxyAddr(u *url.URL) string {
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}
