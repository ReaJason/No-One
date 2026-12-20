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
	"time"

	utls "github.com/refraction-networking/utls"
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

type plainHTTPTargetKey struct{}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}

// utlsConnAdapter bridges *utls.UConn to Go 1.27 stdlib net/http.Transport's
// ConnectionState() tls.ConnectionState interface so ALPN ("h2" vs "http/1.1")
// is negotiated natively on a single connection pool.
type utlsConnAdapter struct {
	net.Conn
	uconn *utls.UConn
}

func (c *utlsConnAdapter) ConnectionState() tls.ConnectionState {
	ucs := c.uconn.ConnectionState()
	return tls.ConnectionState{
		Version:                     ucs.Version,
		HandshakeComplete:           ucs.HandshakeComplete,
		DidResume:                   ucs.DidResume,
		CipherSuite:                 ucs.CipherSuite,
		NegotiatedProtocol:          ucs.NegotiatedProtocol,
		ServerName:                  ucs.ServerName,
		PeerCertificates:            ucs.PeerCertificates,
		VerifiedChains:              ucs.VerifiedChains,
		SignedCertificateTimestamps: ucs.SignedCertificateTimestamps,
		OCSPResponse:                ucs.OCSPResponse,
	}
}

// NewHTTPClient creates an *http.Client using uTLS for all outbound TLS handshakes
// and randomized browser User-Agent strings matching the resolved TLS browser family.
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

	uaFamily := UAFamilyForConfig(resolvedPreset, parsedJA3)

	rt := &utlsRoundTripper{
		proxyURL:       proxyURL,
		rootPool:       rootPool,
		insecureSkip:   insecureSkip,
		preset:         resolvedPreset,
		parsedJA3:      parsedJA3,
		uaFamily:       uaFamily,
		enableHTTP2:    opts.EnableHTTP2,
		handshakeLimit: hsTimeout,
		sessionCache:   utls.NewLRUClientSessionCache(64),
		dialer: &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		},
	}

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(opts.EnableHTTP2)

	rt.tr = &http.Transport{
		Proxy:                 httpOnlyProxyFn,
		DialContext:           rt.dialer.DialContext,
		DialTLSContext:        rt.dialTLSContext,
		Protocols:             protocols,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   hsTimeout,
		ExpectContinueTimeout: 1 * time.Second,
		HTTP2: &http.HTTP2Config{
			SendPingTimeout: 30 * time.Second,
			PingTimeout:     15 * time.Second,
		},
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
		UAFamily:        uaFamily,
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
	sessionCache   utls.ClientSessionCache
	dialer         *net.Dialer
	tr             *http.Transport
}

func (rt *utlsRoundTripper) CloseIdleConnections() {
	if rt.tr != nil {
		rt.tr.CloseIdleConnections()
	}
}

func (rt *utlsRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	needClone := req.Header == nil || !HasExplicitUserAgent(req.Header)
	plainViaHTTPSProxy := req.URL != nil &&
		strings.EqualFold(req.URL.Scheme, "http") &&
		rt.proxyURL != nil &&
		strings.EqualFold(rt.proxyURL.Scheme, "https")

	if needClone || plainViaHTTPSProxy {
		ctx := req.Context()
		if plainViaHTTPSProxy {
			ctx = context.WithValue(ctx, plainHTTPTargetKey{}, true)
		}
		cloned := req.Clone(ctx)
		if needClone {
			EnsureRequestUserAgent(cloned.Header, rt.uaFamily)
		}
		req = cloned
	}
	return rt.tr.RoundTrip(req)
}

func (rt *utlsRoundTripper) dialTLSContext(ctx context.Context, network, addr string) (net.Conn, error) {
	// When net/http.Transport connects to an https:// proxy for a plaintext http:// target,
	// dial the proxy directly via raw TCP + HTTP/1.1 uTLS without re-entering dialTunnel.
	if plain, _ := ctx.Value(plainHTTPTargetKey{}).(bool); plain {
		rawProxyConn, err := rt.dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		uconn, err := rt.handshakeUTLS(ctx, rawProxyConn, addr, false)
		if err != nil {
			return nil, err
		}
		return &utlsConnAdapter{Conn: uconn, uconn: uconn}, nil
	}

	rawConn, err := rt.dialTunnel(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	uconn, err := rt.handshakeUTLS(ctx, rawConn, addr, rt.enableHTTP2)
	if err != nil {
		return nil, err
	}
	return &utlsConnAdapter{Conn: uconn, uconn: uconn}, nil
}

func (rt *utlsRoundTripper) handshakeUTLS(ctx context.Context, rawConn net.Conn, addr string, allowH2 bool) (*utls.UConn, error) {
	host, _, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		host = addr
	}

	minVer := uint16(utls.VersionTLS12)
	if rt.parsedJA3 != nil && rt.parsedJA3.TLSVersion < utls.VersionTLS12 {
		minVer = rt.parsedJA3.TLSVersion
	}

	ucfg := &utls.Config{
		ServerName:                         host,
		InsecureSkipVerify:                 rt.insecureSkip,
		RootCAs:                            rt.rootPool,
		MinVersion:                         minVer,
		ClientSessionCache:                 rt.sessionCache,
		OmitEmptyPsk:                       true,
		PreferSkipResumptionOnNilExtension: true,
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
		spec, err := utls.UTLSIdToSpec(utls.HelloRandomizedALPN)
		if err != nil {
			return nil, err
		}
		reconcileRandomizedExtensions(spec.Extensions)
		if !allowH2 {
			spec.Extensions = forceHTTP1Extensions(spec.Extensions)
		}
		uconn := utls.UClient(rawConn, ucfg, utls.HelloCustom)
		if err := uconn.ApplyPreset(&spec); err != nil {
			return nil, err
		}
		return uconn, nil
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
		return nil, fmt.Errorf("unsupported tls_fingerprint %q", rt.preset)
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

// reconcileRandomizedExtensions aligns uTLS HelloRandomized SupportedCurves and KeyShares
// so X25519MLKEM768 is never advertised without a matching initial KeyShare (avoiding
// unsupported HelloRetryRequest selection) and every KeyShare belongs to SupportedCurves.
func reconcileRandomizedExtensions(exts []utls.TLSExtension) {
	var curvesExt *utls.SupportedCurvesExtension
	var ksExt *utls.KeyShareExtension
	for _, ext := range exts {
		switch e := ext.(type) {
		case *utls.SupportedCurvesExtension:
			curvesExt = e
		case *utls.KeyShareExtension:
			ksExt = e
		}
	}
	if curvesExt == nil || ksExt == nil {
		return
	}
	allowed := make(map[utls.CurveID]bool, len(curvesExt.Curves))
	var firstECDHE utls.CurveID
	for _, c := range curvesExt.Curves {
		allowed[c] = true
		if firstECDHE == 0 && (c == utls.X25519 || c == utls.CurveP256 || c == utls.CurveP384 || c == utls.CurveP521) {
			firstECDHE = c
		}
	}
	filtered := make([]utls.KeyShare, 0, len(ksExt.KeyShares)+1)
	hasMLKEMShare := false
	realShares := 0
	for _, ks := range ksExt.KeyShares {
		if IsGREASEUint16(uint16(ks.Group)) || ks.Group == utls.CurveID(utls.GREASE_PLACEHOLDER) {
			filtered = append(filtered, ks)
			continue
		}
		if !allowed[ks.Group] {
			continue
		}
		if ks.Group == utls.X25519MLKEM768 {
			hasMLKEMShare = true
		}
		realShares++
		filtered = append(filtered, ks)
	}
	if allowed[utls.X25519MLKEM768] && !hasMLKEMShare {
		filtered = append([]utls.KeyShare{{Group: utls.X25519MLKEM768}}, filtered...)
		realShares++
	}
	if realShares == 0 {
		if firstECDHE == 0 {
			firstECDHE = utls.X25519
			curvesExt.Curves = append(curvesExt.Curves, firstECDHE)
		}
		filtered = append(filtered, utls.KeyShare{Group: firstECDHE})
	}
	ksExt.KeyShares = filtered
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
		rawProxyConn, err := rt.dialer.DialContext(ctx, network, proxyAddr)
		if err != nil {
			return nil, err
		}
		proxyConn := rawProxyConn
		if scheme == "https" {
			uconn, hsErr := rt.handshakeUTLS(ctx, rawProxyConn, proxyAddr, false)
			if hsErr != nil {
				return nil, hsErr
			}
			proxyConn = uconn
		}
		return rt.sendHTTPConnect(ctx, proxyConn, addr)

	default:
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidProxy, scheme)
	}
}

func (rt *utlsRoundTripper) sendHTTPConnect(ctx context.Context, conn net.Conn, targetAddr string) (net.Conn, error) {
	connectDeadline := time.Now().Add(rt.handshakeLimit)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(connectDeadline) {
		connectDeadline = ctxDeadline
	}
	_ = conn.SetDeadline(connectDeadline)
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
	})
	defer func() {
		stopCancel()
		_ = conn.SetDeadline(time.Time{})
	}()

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
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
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
