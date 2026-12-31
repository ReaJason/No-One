package carrier

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/netdial"
	"noone/internal/comm/relay"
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

	MinTunnelCarrierFrameBytes = 2048
)

const (
	ErrCodeInvalidEndpoint         = "invalid_endpoint"
	ErrCodeInvalidProxy            = "invalid_proxy"
	ErrCodeInvalidTLSCA            = "invalid_tls_ca"
	ErrCodeInvalidTLSFP            = "invalid_tls_fingerprint"
	ErrCodeInvalidHeaders          = "invalid_headers"
	ErrCodeInvalidQuery            = "invalid_query_params"
	ErrCodePayloadTooLarge         = "payload_exceeds_carrier_limit"
	ErrCodeTimeout                 = "timeout"
	ErrCodeTLSError                = "tls_error"
	ErrCodeNetworkError            = "network_error"
	ErrCodeHTTPStatus              = "http_status"
	ErrCodeUpgradeRejected         = "upgrade_rejected"
	ErrCodeProtocolError           = "protocol_error"
	ErrCodeResponseTooLarge        = "response_too_large"
	ErrCodeRedirectBlocked         = "redirect_blocked"
	ErrCodeCarrierCapacityTooSmall = "proxy_carrier_capacity_insufficient"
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

func (e *TransportError) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type EndpointConfig struct {
	Endpoint           string
	OperationURLs      []string
	UploadURLs         []string
	RouteStrategy      string
	ProxyURL           string
	DialContext        netdial.DialFunc
	Stack              *netdial.EndpointStack
	TLSVerify          bool
	CACertPEM          string
	TLSFingerprint     string
	TLSJA3             string
	CustomHeaders      map[string]string
	CustomQueryParams  map[string]string
	TrafficProfile     *traffic.TrafficProfile
	RelayPipeline      *relay.PipelineSpec
	RelayVars          map[string]string
	Timeout            time.Duration
	Keys               envelope.DerivedKeys
	EndpointID         [envelope.EndpointIDSize]byte
	PreferredSuites    []envelope.CipherSuite
	DuplexConcurrency  int
	DuplexGraceTimeout time.Duration
	LocalMuxHello      []byte
	PolicyPayload      []byte
	OnBootstrap        func(epID [envelope.EndpointIDSize]byte, stubBootID [8]byte)
}

type UnaryCarrier interface {
	Exchange(ctx context.Context, wire []byte) ([]byte, error)
	CloseIdleConnections()
}

// DialedStream bundles a connected FrameTransport with its negotiated NNEP/5.0 SessionCodec.
type DialedStream struct {
	Transport      mux.FrameTransport
	Codec          *envelope.SessionCodec
	Suite          envelope.CipherSuite
	EndpointID     [envelope.EndpointIDSize]byte
	PeerMuxHello   *mux.MuxHello
	PolicyEpoch    uint16
	HasPolicyEpoch bool
}

type StreamCarrier interface {
	Mode() handshake.TransportMode
	MaxFrameBytes() int
	Dial(ctx context.Context) (*DialedStream, error)
}

func effectivePreferredSuites(suites []envelope.CipherSuite) []envelope.CipherSuite {
	if len(suites) > 0 {
		out := make([]envelope.CipherSuite, 0, len(suites))
		for _, s := range suites {
			if envelope.ValidCipherSuite(s) {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return []envelope.CipherSuite{
		envelope.SuiteAES128GCM,
		envelope.SuiteAES128CTRHMACSHA256,
		envelope.SuiteChaCha20Poly1305,
		envelope.SuiteChaCha20HMACSHA256,
	}
}

func primaryCipherSuite(suites []envelope.CipherSuite) envelope.CipherSuite {
	eff := effectivePreferredSuites(suites)
	return eff[0]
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
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "endpoint must be a valid http, https, ws, wss, or dubbo URL", Err: err}
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "ws", "wss", "dubbo":
	default:
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "endpoint must be a valid http, https, ws, wss, or dubbo URL"}
	}
	if strings.TrimSpace(u.Host) == "" || strings.TrimSpace(u.Hostname()) == "" {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "endpoint must be a valid http, https, ws, wss, or dubbo URL"}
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
	case "http", "https":
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	default:
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "HTTP carrier endpoint must use http://, https://, ws://, or wss://"}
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

func IsDubboEndpoint(raw string) bool {
	_, err := parseDubboEndpointURL(raw)
	return err == nil
}

func parseDubboEndpointURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "endpoint must be a valid dubbo://host:port URL", Err: err}
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "dubbo" {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "endpoint must use dubbo://"}
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "dubbo endpoint must include a host"}
	}
	portText := strings.TrimSpace(u.Port())
	if portText == "" {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "dubbo endpoint must include an explicit port"}
	}
	port, parseErr := strconv.Atoi(portText)
	if parseErr != nil || port < 1 || port > 65535 {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "dubbo endpoint port must be between 1 and 65535", Err: parseErr}
	}
	if u.User != nil {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "dubbo endpoint must not embed credentials"}
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "dubbo endpoint must not include query parameters or a fragment"}
	}
	if u.Path != "" && u.Path != "/" {
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "dubbo endpoint must not include a path"}
	}
	u.Path = ""
	return u, nil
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
	case "ws", "wss":
	default:
		return nil, &TransportError{Code: ErrCodeInvalidEndpoint, Message: "WebSocket endpoint must use http://, https://, ws://, or wss://"}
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

func resolveEndpointStack(cfg EndpointConfig) (stack *netdial.EndpointStack, owned bool, err error) {
	if cfg.Stack != nil {
		return cfg.Stack, false, nil
	}
	fp, ja3, _, err := resolveTLSAndUAFamily(cfg)
	if err != nil {
		return nil, false, err
	}
	stack, err = netdial.NewEndpointStack(netdial.StackConfig{
		ProxyURL:       cfg.ProxyURL,
		DialContext:    cfg.DialContext,
		TLSVerify:      cfg.TLSVerify,
		CACertPEM:      cfg.CACertPEM,
		TLSFingerprint: fp,
		TLSJA3:         ja3,
	})
	if err != nil {
		switch {
		case errors.Is(err, tlsfp.ErrInvalidCACert):
			return nil, false, &TransportError{Code: ErrCodeInvalidTLSCA, Message: err.Error(), Err: err}
		case errors.Is(err, tlsfp.ErrInvalidProxy), errors.Is(err, netdial.ErrProxyConflict):
			return nil, false, &TransportError{Code: ErrCodeInvalidProxy, Message: err.Error(), Err: err}
		default:
			return nil, false, &TransportError{Code: ErrCodeInvalidTLSFP, Message: err.Error(), Err: err}
		}
	}
	return stack, true, nil
}

func buildUpgradeAuthValue(keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte, suite envelope.CipherSuite, now time.Time) (string, error) {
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
		Mode:        envelope.ModeHandshake,
		CipherSuite: suite,
		EndpointID:  epID,
		Nonce:       nonce,
		TraceID:     traceID,
	}, reqBytes)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(wire), nil
}

func buildSessionOpenFrame(keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte, suites []envelope.CipherSuite, localMuxHello, policyPayload []byte, now time.Time) (wire []byte, clientSalt [envelope.SessionSaltSize]byte, traceID [envelope.TraceIDSize]byte, err error) {
	if _, err = rand.Read(clientSalt[:]); err != nil {
		return nil, clientSalt, traceID, err
	}
	if traceID, err = envelope.NewTraceID(); err != nil {
		return nil, clientSalt, traceID, err
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(now.Unix()))
	if err != nil {
		return nil, clientSalt, traceID, err
	}
	effSuites := effectivePreferredSuites(suites)
	plain, err := handshake.EncodeSessionOpenRequest(handshake.SessionOpenRequest{
		Suites:        effSuites,
		ClientSalt:    clientSalt,
		MuxHello:      localMuxHello,
		PolicyPayload: policyPayload,
	})
	if err != nil {
		return nil, clientSalt, traceID, err
	}
	wire, err = envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeHandshake,
		CipherSuite: effSuites[0],
		EndpointID:  epID,
		Nonce:       nonce,
		TraceID:     traceID,
	}, plain)
	if err != nil {
		return nil, clientSalt, traceID, err
	}
	return wire, clientSalt, traceID, nil
}

type sessionOpenResult struct {
	codec          *envelope.SessionCodec
	suite          envelope.CipherSuite
	endpointID     [envelope.EndpointIDSize]byte
	peerHello      *mux.MuxHello
	policyEpoch    uint16
	hasPolicyEpoch bool
}

func completeSessionOpenResponse(keys envelope.DerivedKeys, respWire []byte, clientSalt [envelope.SessionSaltSize]byte, expectedTrace [envelope.TraceIDSize]byte, proposedSuites []envelope.CipherSuite, now time.Time) (sessionOpenResult, error) {
	hdr, plain, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
		ExpectResponse:     true,
		NowUnix:            uint32(now.Unix()),
		SkipTimestampCheck: true,
	})
	if err != nil {
		return sessionOpenResult{}, &TransportError{Code: ErrCodeProtocolError, Message: "invalid NNEP/5.0 session_open response frame", Err: err}
	}
	if hdr.Mode != envelope.ModeHandshake || (hdr.Flags&envelope.FlagResponse) == 0 {
		return sessionOpenResult{}, &TransportError{Code: ErrCodeProtocolError, Message: "unexpected NNEP/5.0 session_open response mode"}
	}
	var zeroTrace [envelope.TraceIDSize]byte
	if expectedTrace != zeroTrace && hdr.TraceID != zeroTrace && hdr.TraceID != expectedTrace {
		return sessionOpenResult{}, &TransportError{Code: ErrCodeProtocolError, Message: "NNEP/5.0 session_open trace_id mismatch"}
	}
	resp, err := handshake.DecodeSessionOpenResponse(plain)
	if err != nil {
		return sessionOpenResult{}, &TransportError{Code: ErrCodeUpgradeRejected, Message: err.Error(), Err: err}
	}
	effProposed := effectivePreferredSuites(proposedSuites)
	if !slices.Contains(effProposed, resp.Suite) {
		return sessionOpenResult{}, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("endpoint selected unproposed cipher suite 0x%02x", uint8(resp.Suite))}
	}
	if !slices.Contains(effProposed, hdr.CipherSuite) {
		return sessionOpenResult{}, &TransportError{Code: ErrCodeProtocolError, Message: fmt.Sprintf("endpoint replied with unproposed outer cipher suite 0x%02x", uint8(hdr.CipherSuite))}
	}
	var peerHello *mux.MuxHello
	if len(resp.MuxHello) > 0 {
		decodedHello, decErr := mux.DecodeMuxHello(resp.MuxHello)
		if decErr != nil {
			return sessionOpenResult{}, &TransportError{Code: ErrCodeProtocolError, Message: decErr.Error(), Err: decErr}
		}
		peerHello = &decodedHello
	}
	sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, resp.Suite, clientSalt, resp.ServerSalt)
	if err != nil {
		return sessionOpenResult{}, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
	}
	codec, err := envelope.NewSessionCodec(sessKeys, true)
	if err != nil {
		return sessionOpenResult{}, &TransportError{Code: ErrCodeProtocolError, Message: err.Error(), Err: err}
	}
	return sessionOpenResult{
		codec:          codec,
		suite:          resp.Suite,
		endpointID:     hdr.EndpointID,
		peerHello:      peerHello,
		policyEpoch:    resp.PolicyEpoch,
		hasPolicyEpoch: resp.HasPolicyEpoch,
	}, nil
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
	now := time.Now()
	cookies := make([]string, 0, len(p.Request.Cookies)+len(p.Request.Match))
	for k, v := range p.Request.Headers {
		if hdrs.Get(k) == "" {
			expanded := strings.NewReplacer("\r", "", "\n", "").Replace(traffic.ExpandTemplate(v, now))
			hdrs.Set(k, expanded)
		}
	}
	for k, v := range p.Request.QueryParams {
		if !query.Has(k) {
			query.Set(k, traffic.ExpandTemplate(v, now))
		}
	}
	cookieSeen := make(map[string]bool, len(p.Request.Cookies)+len(p.Request.Match))
	for k, v := range p.Request.Cookies {
		expanded := strings.NewReplacer("\r", "", "\n", "", ";", "").Replace(traffic.ExpandTemplate(v, now))
		cookies = append(cookies, k+"="+expanded)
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

func applyStickyCookiesToHeader(hdrs http.Header, reqURL *url.URL, stack *netdial.EndpointStack) {
	if hdrs == nil || reqURL == nil || stack == nil || stack.StickyCookies() == nil {
		return
	}
	sticky := stack.StickyCookies().CookiesForRequest(reqURL)
	if len(sticky) == 0 {
		return
	}
	merged := mergeCookieHeaderWithSticky(sticky, hdrs.Get("Cookie"), nil)
	if merged != "" {
		hdrs.Set("Cookie", merged)
	}
}

type stickyCookieJar struct {
	store *netdial.StickyCookieStore
}

func (j stickyCookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if j.store != nil {
		j.store.SetCookies(u, cookies)
	}
}

func (j stickyCookieJar) Cookies(u *url.URL) []*http.Cookie {
	if j.store == nil {
		return nil
	}
	m := j.store.CookiesForRequest(u)
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]*http.Cookie, 0, len(keys))
	for _, k := range keys {
		out = append(out, &http.Cookie{Name: k, Value: m[k]})
	}
	return out
}

func buildRelayRuntime(
	cfg EndpointConfig,
	stack *netdial.EndpointStack,
	customHeaders, customQuery map[string]string,
	enableHTTP2 bool,
) (*relay.Runtime, error) {
	if cfg.RelayPipeline == nil {
		return nil, nil
	}
	var client *http.Client
	var jar http.CookieJar
	if stack != nil {
		client = stack.HTTPClient(enableHTTP2)
		if stack.StickyCookies() != nil {
			jar = stickyCookieJar{store: stack.StickyCookies()}
		}
	}
	return relay.NewRuntime(relay.RuntimeOptions{
		Spec:        *cfg.RelayPipeline,
		RelayVars:   cfg.RelayVars,
		Client:      client,
		CookieJar:   jar,
		SiteHeaders: customHeaders,
		SiteQuery:   customQuery,
		Timeout:     cfg.Timeout,
	})
}

func httpURLForRelayTarget(raw string) string {
	u, err := parseHTTPEndpointURL(raw)
	if err != nil {
		return raw
	}
	return u.String()
}

func applyRelayMutationToHeadersAndQuery(hdrs http.Header, query url.Values, mutation relay.RequestMutation) {
	if mutation.Empty() {
		return
	}
	for k, v := range mutation.Query {
		if strings.TrimSpace(k) != "" {
			query.Set(k, v)
		}
	}
	var headerCookies string
	for k, v := range mutation.Headers {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if strings.EqualFold(k, "Cookie") {
			headerCookies = v
			continue
		}
		hdrs.Set(k, v)
	}
	if headerCookies != "" || len(mutation.Cookies) > 0 {
		existing := hdrs.Get("Cookie")
		if headerCookies != "" {
			if existing != "" {
				existing = existing + "; " + headerCookies
			} else {
				existing = headerCookies
			}
		}
		merged := mergeCookieHeaderWithSticky(nil, existing, mutation.Cookies)
		if merged != "" {
			hdrs.Set("Cookie", merged)
		}
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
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
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return &TransportError{Code: ErrCodeTimeout, Message: "network timeout", Err: err}
	}
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return &TransportError{Code: ErrCodeTLSError, Message: err.Error(), Err: err}
	}
	if _, ok := errors.AsType[x509.HostnameError](err); ok {
		return &TransportError{Code: ErrCodeTLSError, Message: err.Error(), Err: err}
	}
	if _, ok := errors.AsType[x509.CertificateInvalidError](err); ok {
		return &TransportError{Code: ErrCodeTLSError, Message: err.Error(), Err: err}
	}
	return &TransportError{Code: ErrCodeNetworkError, Message: err.Error(), Err: err}
}
