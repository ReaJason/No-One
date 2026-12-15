package carrier

import (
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

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/traffic"
)

const (
	DefaultTimeout      = 15 * time.Second
	maxCustomHeaders    = 32
	maxCustomQueryParam = 32

	UpgradeAuthHeader = "X-NNEP-Upgrade"

	ContentTypeGRPC    = "application/grpc+nnep"
	ContentTypeGRPCWeb = "application/grpc-web+nnep"
)

const (
	ErrCodeInvalidEndpoint  = "invalid_endpoint"
	ErrCodeInvalidProxy     = "invalid_proxy"
	ErrCodeInvalidTLSCA     = "invalid_tls_ca"
	ErrCodeInvalidHeaders   = "invalid_headers"
	ErrCodeInvalidQuery     = "invalid_query_params"
	ErrCodePayloadTooLarge  = "payload_exceeds_carrier_limit"
	ErrCodeTimeout          = "timeout"
	ErrCodeTLSError         = "tls_error"
	ErrCodeNetworkError     = "network_error"
	ErrCodeHTTPStatus       = "http_status"
	ErrCodeUpgradeRejected  = "upgrade_rejected"
	ErrCodeProtocolError    = "protocol_error"
	ErrCodeResponseTooLarge = "response_too_large"
	ErrCodeRedirectBlocked  = "redirect_blocked"
)

type TransportError struct {
	Code       string
	HTTPStatus int
	Message    string
	Err        error
}

func (e *TransportError) Error() string {
	if e.HTTPStatus > 0 {
		return fmt.Sprintf("carrier %s (HTTP %d): %s", e.Code, e.HTTPStatus, e.Message)
	}
	return fmt.Sprintf("carrier %s: %s", e.Code, e.Message)
}

func (e *TransportError) Unwrap() error {
	return e.Err
}

type EndpointConfig struct {
	Endpoint          string
	ProxyURL          string
	TLSVerify         bool
	CACertPEM         string
	CustomHeaders     map[string]string
	CustomQueryParams map[string]string
	TrafficProfile    *traffic.TrafficProfile
	Timeout           time.Duration
	Keys              envelope.DerivedKeys
	EndpointID        [envelope.EndpointIDSize]byte
	OnBootstrap       func(epID [envelope.EndpointIDSize]byte, stubBootID [8]byte)
}

type UnaryCarrier interface {
	Exchange(ctx context.Context, wire []byte) ([]byte, error)
	CloseIdleConnections()
}

type StreamCarrier interface {
	Mode() handshake.TransportMode
	Dial(ctx context.Context) (mux.FrameTransport, error)
}

func ValidateCustomHeaders(headers map[string]string) (map[string]string, error) {
	if len(headers) == 0 {
		return nil, nil
	}
	if len(headers) > maxCustomHeaders {
		return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("at most %d custom headers are allowed", maxCustomHeaders)}
	}
	out := make(map[string]string, len(headers))
	seenLower := make(map[string]string, len(headers))
	for rawK, rawV := range headers {
		k := strings.TrimSpace(rawK)
		v := strings.TrimSpace(rawV)
		if k == "" && v == "" {
			continue
		}
		if k == "" {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: "custom header name cannot be empty"}
		}
		if len(k) > 128 {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("custom header name %q is too long", k)}
		}
		for i := 0; i < len(k); i++ {
			if !traffic.IsHeaderTokenChar(k[i]) {
				return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("invalid character in header name %q", k)}
			}
		}
		if strings.ContainsAny(v, "\r\n") {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("header %q value must not contain CR/LF", k)}
		}
		if len(v) > 8192 {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("header %q value exceeds 8 KiB", k)}
		}
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-nnep-") {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("header %q is reserved by NNEP protocol", k)}
		}
		switch lk {
		case "content-type", "content-length", "transfer-encoding":
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("header %q is reserved by NNEP framing", k)}
		}
		if prev, dup := seenLower[lk]; dup {
			delete(out, prev)
		}
		seenLower[lk] = k
		out[k] = v
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func ValidateCustomQueryParams(params map[string]string) (map[string]string, error) {
	if len(params) == 0 {
		return nil, nil
	}
	if len(params) > maxCustomQueryParam {
		return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("at most %d custom query parameters are allowed", maxCustomQueryParam)}
	}
	out := make(map[string]string, len(params))
	for rawK, rawV := range params {
		k := strings.TrimSpace(rawK)
		v := strings.TrimSpace(rawV)
		if k == "" && v == "" {
			continue
		}
		if k == "" {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: "custom query parameter name cannot be empty"}
		}
		if len(k) > 128 {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("custom query parameter name %q is too long", k)}
		}
		if strings.ContainsAny(k, "\r\n&=?") {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("invalid character in query parameter name %q", k)}
		}
		if strings.ContainsAny(v, "\r\n") {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("query parameter %q value must not contain CR/LF", k)}
		}
		if len(v) > 4096 {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("query parameter %q value exceeds 4 KiB", k)}
		}
		if _, dup := out[k]; dup {
			return nil, &TransportError{Code: ErrCodeInvalidHeaders, Message: fmt.Sprintf("duplicate query parameter %q", k)}
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func parseEndpointURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "endpoint must be a valid http, https, ws, or wss URL", Err: err}
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "ws", "wss":
	default:
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "endpoint must be a valid http, https, ws, or wss URL"}
	}
	if strings.TrimSpace(u.Host) == "" || strings.TrimSpace(u.Hostname()) == "" {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "endpoint must be a valid http, https, ws, or wss URL"}
	}
	u.Scheme = scheme
	return u, nil
}

func parseHTTPEndpointURL(raw string) (*url.URL, error) {
	u, err := parseEndpointURL(raw)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	}
	return u, nil
}

func IsWebSocketEndpoint(raw string) bool {
	u, err := parseEndpointURL(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "ws" || u.Scheme == "wss"
}

func parseWebSocketEndpointURL(raw string) (*url.URL, error) {
	u, err := parseEndpointURL(raw)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	return u, nil
}

func buildHTTPClient(cfg EndpointConfig, enableHTTP2 bool, timeout time.Duration) (*http.Client, error) {
	tlsCfg := &tls.Config{
		InsecureSkipVerify: !cfg.TLSVerify,
		MinVersion:         tls.VersionTLS12,
	}
	if strings.TrimSpace(cfg.CACertPEM) != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(cfg.CACertPEM)) {
			return nil, &TransportError{Code: ErrCodeInvalidTLSCA, Message: "failed to parse custom CA certificate PEM"}
		}
		tlsCfg.RootCAs = pool
		tlsCfg.InsecureSkipVerify = false
	}

	var proxyFn func(*http.Request) (*url.URL, error)
	if strings.TrimSpace(cfg.ProxyURL) != "" {
		pu, err := url.Parse(strings.TrimSpace(cfg.ProxyURL))
		if err != nil || pu.Scheme == "" || pu.Host == "" {
			return nil, &TransportError{Code: ErrCodeInvalidProxy, Message: "invalid proxy URL", Err: err}
		}
		proxyFn = http.ProxyURL(pu)
	}

	tr := &http.Transport{
		Proxy:                 proxyFn,
		TLSClientConfig:       tlsCfg,
		ForceAttemptHTTP2:     enableHTTP2,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
	}
	if !enableHTTP2 {
		// Prevent implicit H2 upgrade when HTTP/1.1 semantics (e.g. WebSocket Upgrade or chunked duplex) are required.
		tr.TLSNextProto = make(map[string]func(authority string, c *tls.Conn) http.RoundTripper)
	}

	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

func buildUpgradeAuthValue(keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte, now time.Time) (string, error) {
	reqBytes, err := handshake.EncodeRequest()
	if err != nil {
		return "", err
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(now.Unix()))
	if err != nil {
		return "", err
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		return "", err
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:       envelope.ModeHandshake,
		EndpointID: epID,
		Nonce:      nonce,
		TraceID:    traceID,
		StreamID:   0,
	}, reqBytes)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(wire), nil
}

func applyProfileGateHeadersAndQuery(hdrs http.Header, query url.Values, cfg EndpointConfig) {
	for k, v := range cfg.CustomHeaders {
		hdrs.Set(k, v)
	}
	for k, v := range cfg.CustomQueryParams {
		query.Set(k, v)
	}
	if cfg.TrafficProfile == nil {
		return
	}
	p := cfg.TrafficProfile.Normalized()
	cookies := make([]string, 0, len(p.Request.Cookies)+len(p.Request.Match))
	for k, v := range p.Request.Headers {
		if hdrs.Get(k) == "" {
			hdrs.Set(k, v)
		}
	}
	for k, v := range p.Request.QueryParams {
		if !query.Has(k) {
			query.Set(k, v)
		}
	}
	cookieSeen := make(map[string]bool, len(p.Request.Cookies)+len(p.Request.Match))
	for k, v := range p.Request.Cookies {
		cookies = append(cookies, k+"="+v)
		cookieSeen[k] = true
	}
	for _, rule := range p.Request.Match {
		op := strings.ToLower(strings.TrimSpace(rule.Op))
		val := rule.Value
		if op == "exists" && val == "" {
			val = "1"
		}
		if val == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rule.Location)) {
		case "header":
			if hdrs.Get(rule.Name) == "" {
				hdrs.Set(rule.Name, val)
			}
		case "query":
			if !query.Has(rule.Name) {
				query.Set(rule.Name, val)
			}
		case "cookie":
			if rule.Name != "" && !cookieSeen[rule.Name] {
				cookies = append(cookies, rule.Name+"="+val)
				cookieSeen[rule.Name] = true
			}
		}
	}
	if len(cookies) > 0 {
		existing := strings.TrimSpace(hdrs.Get("Cookie"))
		joined := strings.Join(cookies, "; ")
		if existing != "" {
			hdrs.Set("Cookie", existing+"; "+joined)
		} else {
			hdrs.Set("Cookie", joined)
		}
	}
}

func classifyNetError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*TransportError](err); ok {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &TransportError{Code: ErrCodeTimeout, Message: "request timed out", Err: err}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &TransportError{Code: ErrCodeTimeout, Message: "network timeout", Err: err}
	}
	var x509Err x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var certErr x509.CertificateInvalidError
	if errors.As(err, &x509Err) || errors.As(err, &hostErr) || errors.As(err, &certErr) {
		return &TransportError{Code: ErrCodeTLSError, Message: err.Error(), Err: err}
	}
	return &TransportError{Code: ErrCodeNetworkError, Message: err.Error(), Err: err}
}
