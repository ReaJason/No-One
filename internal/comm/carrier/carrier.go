package carrier

import (
	"context"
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
	"noone/internal/comm/tlsfp"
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
	ErrCodeInvalidTLSFP     = "invalid_tls_fingerprint"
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
	OperationURLs     []string
	UploadURLs        []string
	RouteStrategy     string
	ProxyURL          string
	TLSVerify         bool
	CACertPEM         string
	TLSFingerprint    string
	TLSJA3            string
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

func resolveTLSAndUAFamily(cfg EndpointConfig) (fp, ja3, uaFamily string, err error) {
	var profFP, profJA3 string
	if cfg.TrafficProfile != nil {
		profFP = cfg.TrafficProfile.TLSFingerprint
		profJA3 = cfg.TrafficProfile.TLSJA3
	}
	rawFP, rawJA3 := tlsfp.ResolveEffectiveConfig(cfg.TLSFingerprint, cfg.TLSJA3, profFP, profJA3)
	normFP, normJA3, _, verr := tlsfp.ValidateConfig(rawFP, rawJA3)
	if verr != nil {
		return "", "", "", &TransportError{Code: ErrCodeInvalidTLSFP, Message: verr.Error(), Err: verr}
	}
	return normFP, normJA3, tlsfp.UAFamilyForPreset(normFP), nil
}

func buildBuiltHTTPClient(cfg EndpointConfig, enableHTTP2 bool, timeout time.Duration) (*tlsfp.BuiltClient, error) {
	fp, ja3, _, err := resolveTLSAndUAFamily(cfg)
	if err != nil {
		return nil, err
	}
	built, err := tlsfp.NewHTTPClient(tlsfp.ClientOptions{
		ProxyURL:    cfg.ProxyURL,
		TLSVerify:   cfg.TLSVerify,
		CACertPEM:   cfg.CACertPEM,
		Fingerprint: fp,
		JA3:         ja3,
		EnableHTTP2: enableHTTP2,
		Timeout:     timeout,
	})
	if err != nil {
		switch {
		case errors.Is(err, tlsfp.ErrInvalidCACert):
			return nil, &TransportError{Code: ErrCodeInvalidTLSCA, Message: err.Error(), Err: err}
		case errors.Is(err, tlsfp.ErrInvalidProxy):
			return nil, &TransportError{Code: ErrCodeInvalidProxy, Message: err.Error(), Err: err}
		default:
			return nil, &TransportError{Code: ErrCodeInvalidTLSFP, Message: err.Error(), Err: err}
		}
	}
	return built, nil
}

func buildHTTPClient(cfg EndpointConfig, enableHTTP2 bool, timeout time.Duration) (*http.Client, error) {
	built, err := buildBuiltHTTPClient(cfg, enableHTTP2, timeout)
	if err != nil {
		return nil, err
	}
	return built.Client, nil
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
