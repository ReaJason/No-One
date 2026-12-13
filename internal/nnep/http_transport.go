package nnep

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"syscall"
	"time"
)

const MaxHTTPFrameBytes = MaxWireFrameBytes

// TransportErrorCode categorizes HTTP/HTTPS transport failures for UI & audit reporting.
type TransportErrorCode string

const (
	TransportErrRedirectBlocked            TransportErrorCode = "redirect_blocked"
	TransportErrTLSVerifyFailed            TransportErrorCode = "tls_verify_failed"
	TransportErrTimeout                    TransportErrorCode = "timeout"
	TransportErrUnauthenticated            TransportErrorCode = "unauthenticated_response"
	TransportErrScriptNotDeployed          TransportErrorCode = "script_not_deployed"
	TransportErrConnectionRefused          TransportErrorCode = "connection_refused"
	TransportErrDNSFailed                  TransportErrorCode = "dns_failed"
	TransportErrProxyFailed                TransportErrorCode = "proxy_failed"
	TransportErrNetwork                    TransportErrorCode = "network_error"
	TransportErrInvalidCACert              TransportErrorCode = "invalid_ca_cert"
	TransportErrInvalidEndpoint            TransportErrorCode = "invalid_endpoint"
	TransportErrInvalidProxy               TransportErrorCode = "invalid_proxy"
	TransportErrInvalidHeaders             TransportErrorCode = "invalid_headers"
	TransportErrPayloadExceedsCarrierLimit TransportErrorCode = "payload_exceeds_carrier_limit"
)

// TransportError wraps an underlying error with a normalized error code.
type TransportError struct {
	Code    TransportErrorCode
	Message string
	Cause   error
}

func (e *TransportError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Code, e.Cause)
	}
	return string(e.Code)
}

func (e *TransportError) Unwrap() error { return e.Cause }

// HTTPTransportOptions configures an NNEP HTTP/HTTPS endpoint client.
type HTTPTransportOptions struct {
	Endpoint          string
	ProxyURL          string
	TLSVerify         bool
	CACertPEM         string
	CustomHeaders     map[string]string
	CustomQueryParams map[string]string
	TrafficProfile    *TrafficProfile
	Timeout           time.Duration
}

const maxCustomHeaders = 32

func isHeaderTokenChar(c byte) bool {
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}

// ValidateCustomHeaders validates and normalizes optional HTTP headers sent with NNEP requests.
func ValidateCustomHeaders(headers map[string]string) (map[string]string, error) {
	if len(headers) == 0 {
		return nil, nil
	}
	if len(headers) > maxCustomHeaders {
		return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("at most %d custom headers are allowed", maxCustomHeaders)}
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
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: "custom header name cannot be empty"}
		}
		if len(k) > 128 {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("custom header name %q is too long", k)}
		}
		for i := 0; i < len(k); i++ {
			if !isHeaderTokenChar(k[i]) {
				return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("invalid character in header name %q", k)}
			}
		}
		if strings.ContainsAny(v, "\r\n") {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("header %q value must not contain CR/LF", k)}
		}
		if len(v) > 8192 {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("header %q value exceeds 8 KiB", k)}
		}
		lk := strings.ToLower(k)
		switch lk {
		case "content-type", "content-length", "transfer-encoding":
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("header %q is reserved by NNEP framing", k)}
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

// SortedHeaderNames returns sorted header names without values (safe for non-secret persistence & display).
func SortedHeaderNames(headers map[string]string) []string {
	if len(headers) == 0 {
		return nil
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		li, lj := strings.ToLower(names[i]), strings.ToLower(names[j])
		if li != lj {
			return li < lj
		}
		return names[i] < names[j]
	})
	return names
}

// ValidateCustomQueryParams validates and normalizes optional URL query parameters sent with NNEP requests.
func ValidateCustomQueryParams(params map[string]string) (map[string]string, error) {
	if len(params) == 0 {
		return nil, nil
	}
	if len(params) > maxCustomHeaders {
		return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("at most %d custom query parameters are allowed", maxCustomHeaders)}
	}
	out := make(map[string]string, len(params))
	for rawK, rawV := range params {
		k := strings.TrimSpace(rawK)
		v := strings.TrimSpace(rawV)
		if k == "" && v == "" {
			continue
		}
		if k == "" {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: "custom query parameter name cannot be empty"}
		}
		if len(k) > 128 {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("custom query parameter name %q is too long", k)}
		}
		if strings.ContainsAny(k, "\r\n&=?") {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("invalid character in query parameter name %q", k)}
		}
		if strings.ContainsAny(v, "\r\n") {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("query parameter %q value must not contain CR/LF", k)}
		}
		if len(v) > 4096 {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("query parameter %q value exceeds 4 KiB", k)}
		}
		if _, dup := out[k]; dup {
			return nil, &TransportError{Code: TransportErrInvalidHeaders, Message: fmt.Sprintf("duplicate query parameter %q", k)}
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// SortedQueryParamNames returns sorted query parameter names without values.
func SortedQueryParamNames(params map[string]string) []string {
	if len(params) == 0 {
		return nil
	}
	names := make([]string, 0, len(params))
	for k := range params {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// ValidateProxyURL validates and normalizes an optional HTTP/HTTPS/SOCKS5 proxy URL.
// Empty input means direct connection (no proxy).
func ValidateProxyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", &TransportError{Code: TransportErrInvalidProxy, Message: "invalid proxy URL", Cause: err}
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", &TransportError{
			Code:    TransportErrInvalidProxy,
			Message: "proxy scheme must be http://, https://, socks5://, or socks5h://",
		}
	}
	if strings.TrimSpace(u.Host) == "" || strings.TrimSpace(u.Hostname()) == "" {
		return "", &TransportError{Code: TransportErrInvalidProxy, Message: "proxy URL must include host"}
	}
	if u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", &TransportError{Code: TransportErrInvalidProxy, Message: "proxy URL must not contain path, query, or fragment"}
	}
	u.Scheme = scheme
	u.Path = ""
	return u.String(), nil
}

// RedactProxyURL returns a display-safe proxy URL without embedded credentials (e.g. socks5://127.0.0.1:1080).
func RedactProxyURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + u.Host
}

// SplitProxyURL validates a proxy URL and separates any embedded userinfo from the credential-free base URL.
func SplitProxyURL(raw string) (baseURL, username, password string, hasAuth bool, err error) {
	normalized, err := ValidateProxyURL(raw)
	if err != nil || normalized == "" {
		return "", "", "", false, err
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return "", "", "", false, &TransportError{Code: TransportErrInvalidProxy, Message: "invalid proxy URL", Cause: err}
	}
	if u.User != nil {
		username = u.User.Username()
		password, _ = u.User.Password()
		hasAuth = true
		u.User = nil
	}
	return u.String(), username, password, hasAuth, nil
}

// ComposeProxyURL attaches optional username/password credentials onto a credential-free proxy base URL in memory.
func ComposeProxyURL(baseURL, username, password string) string {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" || (username == "" && password == "") {
		return trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	if password != "" {
		u.User = url.UserPassword(username, password)
	} else {
		u.User = url.User(username)
	}
	return u.String()
}

// HTTPTransport exchanges NNEP binary frames over HTTP or HTTPS.
type HTTPTransport struct {
	endpoint          string
	client            *http.Client
	ctx               context.Context
	customHeaders     map[string]string
	customQueryParams map[string]string
	codec             HTTPFrameCodec
}

var errRedirectBlocked = errors.New("cross-endpoint redirect blocked")

const defaultPoolConnectTimeout = 15 * time.Second

// NewHTTPTransportPool constructs a reusable underlying *http.Transport for a site's TLS & proxy configuration.
func NewHTTPTransportPool(opts HTTPTransportOptions) (*http.Transport, error) {
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
	caPEM := strings.TrimSpace(opts.CACertPEM)
	if caPEM != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(caPEM)) {
			return nil, &TransportError{Code: TransportErrInvalidCACert, Message: "failed to parse custom CA certificate PEM"}
		}
		tlsCfg.RootCAs = pool
		tlsCfg.InsecureSkipVerify = false
	} else {
		tlsCfg.InsecureSkipVerify = !opts.TLSVerify
	}

	proxyStr, err := ValidateProxyURL(opts.ProxyURL)
	if err != nil {
		return nil, err
	}
	var proxyFunc func(*http.Request) (*url.URL, error)
	if proxyStr != "" {
		proxyU, perr := url.Parse(proxyStr)
		if perr != nil {
			return nil, &TransportError{Code: TransportErrInvalidProxy, Message: "invalid proxy URL", Cause: perr}
		}
		proxyFunc = http.ProxyURL(proxyU)
	}

	return &http.Transport{
		Proxy:           proxyFunc,
		TLSClientConfig: tlsCfg,
		// Keep pool dial and TLS handshake bounds independent from whichever request created the pool.
		DialContext:         (&net.Dialer{Timeout: defaultPoolConnectTimeout, KeepAlive: 15 * time.Second}).DialContext,
		TLSHandshakeTimeout: defaultPoolConnectTimeout,
		// Leave ResponseHeaderTimeout unset so pooled transports never clamp
		// longer operations (collect/upload/exec) to an earlier ping's timeout.
		ResponseHeaderTimeout: 0,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		DisableCompression:    true,
	}, nil
}

// BindHTTPTransportWithOptions wraps a shared *http.Transport with optional custom HTTP headers and query parameters.
func BindHTTPTransportWithOptions(ctx context.Context, endpoint string, tr *http.Transport, timeout time.Duration, customHeaders, customQueryParams map[string]string) (*HTTPTransport, error) {
	return bindHTTPTransportWithProfile(ctx, endpoint, tr, timeout, customHeaders, customQueryParams, nil)
}

// BindHTTPTransportWithProfile binds a reusable network transport and a declarative HTTP traffic profile.
func BindHTTPTransportWithProfile(ctx context.Context, endpoint string, tr *http.Transport, timeout time.Duration, customHeaders, customQueryParams map[string]string, profile TrafficProfile) (*HTTPTransport, error) {
	return bindHTTPTransportWithProfile(ctx, endpoint, tr, timeout, customHeaders, customQueryParams, &profile)
}

func bindHTTPTransportWithProfile(ctx context.Context, endpoint string, tr *http.Transport, timeout time.Duration, customHeaders, customQueryParams map[string]string, profile *TrafficProfile) (*HTTPTransport, error) {
	ep := strings.TrimSpace(endpoint)
	if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
		return nil, &TransportError{Code: TransportErrInvalidEndpoint, Message: "endpoint must start with http:// or https://"}
	}
	validHeaders, err := ValidateCustomHeaders(customHeaders)
	if err != nil {
		return nil, err
	}
	validQueryParams, err := ValidateCustomQueryParams(customQueryParams)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if ctx == nil {
		ctx = context.Background()
	}
	trafficProfile := DefaultTrafficProfile()
	if profile != nil {
		trafficProfile = profile.Normalized()
	}
	if err := trafficProfile.Validate(); err != nil {
		return nil, err
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return errRedirectBlocked
		},
	}
	return &HTTPTransport{
		endpoint:          ep,
		client:            client,
		ctx:               ctx,
		customHeaders:     validHeaders,
		customQueryParams: validQueryParams,
		codec:             HTTPFrameCodec{Profile: trafficProfile},
	}, nil
}

// NewHTTPTransport constructs a configured HTTP/HTTPS transport for an endpoint.
func NewHTTPTransport(ctx context.Context, opts HTTPTransportOptions) (*HTTPTransport, error) {
	ep := strings.TrimSpace(opts.Endpoint)
	if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
		return nil, &TransportError{Code: TransportErrInvalidEndpoint, Message: "endpoint must start with http:// or https://"}
	}
	tr, err := NewHTTPTransportPool(opts)
	if err != nil {
		return nil, err
	}
	return bindHTTPTransportWithProfile(ctx, ep, tr, opts.Timeout, opts.CustomHeaders, opts.CustomQueryParams, opts.TrafficProfile)
}

// Close releases any idle connections held by this transport.
func (t *HTTPTransport) Close() {
	if t != nil && t.client != nil {
		t.client.CloseIdleConnections()
	}
}

// RoundTrip sends a single NNEP request frame using the transport's bound context.
func (t *HTTPTransport) RoundTrip(reqWire []byte) ([]byte, error) {
	return t.RoundTripContext(t.ctx, reqWire)
}

// RoundTripContext sends a single NNEP request frame with an explicit per-request context.
func (t *HTTPTransport) RoundTripContext(ctx context.Context, reqWire []byte) ([]byte, error) {
	if t == nil || t.client == nil {
		return nil, &TransportError{Code: TransportErrInvalidEndpoint, Message: "HTTP transport is not initialized"}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	encodedRequest, err := t.codec.EncodeRequest(reqWire, time.Now())
	if err != nil {
		return nil, err
	}
	if err := validateEncodedRequestSize(t.codec.Profile, encodedRequest); err != nil {
		return nil, err
	}
	targetURL := t.endpoint
	queryParams := cloneMap(t.customQueryParams)
	for key, value := range encodedRequest.Query {
		queryParams[key] = value
	}
	if len(queryParams) > 0 {
		u, err := url.Parse(t.endpoint)
		if err != nil {
			return nil, &TransportError{Code: TransportErrInvalidEndpoint, Cause: err}
		}
		q := u.Query()
		for _, k := range SortedQueryParamNames(queryParams) {
			q.Set(k, queryParams[k])
		}
		u.RawQuery = q.Encode()
		targetURL = u.String()
	}
	var body io.Reader = http.NoBody
	if len(encodedRequest.Body) > 0 {
		body = bytes.NewReader(encodedRequest.Body)
	}
	req, err := http.NewRequestWithContext(ctx, encodedRequest.Method, targetURL, body)
	if err != nil {
		return nil, &TransportError{Code: TransportErrInvalidEndpoint, Cause: err}
	}
	for k, v := range t.customHeaders {
		if strings.EqualFold(k, "host") {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	for k, v := range encodedRequest.Headers {
		if strings.EqualFold(k, "host") {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	if encodedRequest.ContentType != "" {
		req.Header.Set("Content-Type", encodedRequest.ContentType)
	}
	if len(encodedRequest.Cookies) > 0 {
		cookieValues := parseCookieHeader(req.Header.Get("Cookie"))
		for key, value := range encodedRequest.Cookies {
			cookieValues[key] = value
		}
		keys := make([]string, 0, len(cookieValues))
		for key := range cookieValues {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, key+"="+cookieValues[key])
		}
		req.Header.Set("Cookie", strings.Join(parts, "; "))
	}
	if len(encodedRequest.Body) > 0 {
		req.ContentLength = int64(len(encodedRequest.Body))
	}
	req.Header.Set("Accept-Encoding", "identity")

	proxyHost := resolveRequestProxyHost(t.client.Transport, req)

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, classifyHTTPError(err, proxyHost)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusProxyAuthRequired {
		return nil, &TransportError{
			Code:    TransportErrProxyFailed,
			Message: "proxy authentication required (HTTP 407)",
		}
	}

	respBody, err := readHTTPResponseBody(resp, t.codec.MaxEncodedResponseBodyBytes(), proxyHost)
	if err != nil {
		return nil, err
	}

	respWire, decodeErr := t.codec.DecodeResponse(FrameResponse{StatusCode: resp.StatusCode, Headers: resp.Header, Body: respBody, Cookies: resp.Cookies()})
	if decodeErr != nil || len(respWire) < MinFrameSize || len(respWire) > MaxWireFrameBytes {
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusGone {
			return nil, &TransportError{
				Code:    TransportErrScriptNotDeployed,
				Message: fmt.Sprintf("endpoint returned HTTP %d (%s): connector script not found or method not allowed", resp.StatusCode, resp.Header.Get("Content-Type")),
			}
		}
		return nil, &TransportError{
			Code:    TransportErrUnauthenticated,
			Message: fmt.Sprintf("endpoint returned invalid NNEP response HTTP %d (%s): %v", resp.StatusCode, resp.Header.Get("Content-Type"), decodeErr),
		}
	}
	return respWire, nil
}

func resolveRequestProxyHost(rt http.RoundTripper, req *http.Request) string {
	tr, ok := rt.(*http.Transport)
	if !ok || tr == nil || tr.Proxy == nil {
		return ""
	}
	pu, err := tr.Proxy(req)
	if err != nil || pu == nil {
		return ""
	}
	return pu.Host
}

func readHTTPResponseBody(resp *http.Response, maxBytes int, proxyHost string) ([]byte, error) {
	limitedRaw := io.LimitReader(resp.Body, int64(maxBytes)+1)
	rawBody, err := io.ReadAll(limitedRaw)
	if err != nil {
		return nil, classifyHTTPError(err, proxyHost)
	}
	if len(rawBody) > maxBytes {
		return nil, &TransportError{Code: TransportErrUnauthenticated, Message: "response exceeds max frame size"}
	}
	if !strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		return rawBody, nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(rawBody))
	if err != nil {
		return nil, &TransportError{Code: TransportErrUnauthenticated, Message: fmt.Sprintf("invalid gzip response: %v", err)}
	}
	defer gz.Close()
	decompressed, err := io.ReadAll(io.LimitReader(gz, int64(maxBytes)+1))
	if err != nil {
		return nil, &TransportError{Code: TransportErrUnauthenticated, Message: fmt.Sprintf("failed to decompress gzip response: %v", err)}
	}
	if len(decompressed) > maxBytes {
		return nil, &TransportError{Code: TransportErrUnauthenticated, Message: "decompressed response exceeds max frame size"}
	}
	return decompressed, nil
}

func validateEncodedRequestSize(profile TrafficProfile, request FrameRequest) error {
	profile = profile.Normalized()
	if isBodyCarrier(profile.Request.Carrier.Type) {
		limit := profile.MaxEncodedRequestBytes()
		if len(request.Body) > limit {
			return &TransportError{Code: TransportErrPayloadExceedsCarrierLimit, Message: fmt.Sprintf("encoded request body is %d bytes, limit is %d", len(request.Body), limit)}
		}
		return nil
	}
	limit := MaxNonBodyCarrierBytes
	carrier := profile.Request.Carrier.Type
	var size int
	switch carrier {
	case CarrierHeader:
		size = len(request.Headers[http.CanonicalHeaderKey(strings.TrimSpace(profile.Request.Carrier.FieldName))])
	case CarrierCookie:
		size = len(request.Cookies[profile.Request.Carrier.FieldName])
	case CarrierQuery:
		value := request.Query[profile.Request.Carrier.FieldName]
		size = len(url.QueryEscape(profile.Request.Carrier.FieldName)) + 1 + len(url.QueryEscape(value))
	default:
		return nil
	}
	if size > limit {
		return &TransportError{Code: TransportErrPayloadExceedsCarrierLimit, Message: fmt.Sprintf("encoded %s carrier is %d bytes, limit is %d", carrier, size, limit)}
	}
	return nil
}

func parseCookieHeader(raw string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(raw, ";") {
		pair := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(pair) == 2 && strings.TrimSpace(pair[0]) != "" {
			out[strings.TrimSpace(pair[0])] = strings.TrimSpace(pair[1])
		}
	}
	return out
}

// Ping sends an authenticated NNEP ping frame and returns the reported runtime string.
func Ping(ctx context.Context, keys DerivedKeys, opts HTTPTransportOptions) (string, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	tr, err := NewHTTPTransport(ctx, opts)
	if err != nil {
		return "", err
	}
	defer tr.Close()
	return PingWithTransport(ctx, keys, tr)
}

// PingWithTransport sends an authenticated NNEP ping frame over an existing HTTPTransport.
func PingWithTransport(ctx context.Context, keys DerivedKeys, tr *HTTPTransport) (string, error) {
	now := uint32(time.Now().Unix())
	wire, err := PackFrame(keys, false, map[string][]byte{"op": []byte("ping")}, now, nil)
	if err != nil {
		return "", err
	}
	respWire, err := tr.RoundTripContext(ctx, wire)
	if err != nil {
		return "", err
	}
	_, kv, err := UnpackFrame(keys, true, respWire, now)
	if err != nil {
		return "", &TransportError{Code: TransportErrUnauthenticated, Message: "invalid NNEP response frame", Cause: err}
	}
	if string(kv["status"]) != "ok" || string(kv["pong"]) != "1" {
		return "", &TransportError{Code: TransportErrUnauthenticated, Message: "unexpected ping response"}
	}
	return string(kv["runtime"]), nil
}

func classifyHTTPError(err error, proxyHost string) error {
	if errors.Is(err, errRedirectBlocked) {
		return &TransportError{Code: TransportErrRedirectBlocked, Message: "HTTP redirect blocked", Cause: err}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &TransportError{Code: TransportErrTimeout, Message: "request timed out", Cause: err}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &TransportError{Code: TransportErrTimeout, Message: "network timeout", Cause: err}
	}

	rawMsg := err.Error()
	lowerMsg := strings.ToLower(rawMsg)

	if isTLSTransportError(err, lowerMsg) {
		return &TransportError{Code: TransportErrTLSVerifyFailed, Message: rawMsg, Cause: err}
	}
	if isProxyTransportError(err, lowerMsg, proxyHost) {
		return &TransportError{Code: TransportErrProxyFailed, Message: rawMsg, Cause: err}
	}
	if isDNSTransportError(err, lowerMsg) {
		return &TransportError{Code: TransportErrDNSFailed, Message: rawMsg, Cause: err}
	}
	if isConnectionRefusedError(err, lowerMsg) {
		return &TransportError{Code: TransportErrConnectionRefused, Message: rawMsg, Cause: err}
	}

	return &TransportError{Code: TransportErrNetwork, Message: rawMsg, Cause: err}
}

func containsAnySubstr(s string, patterns ...string) bool {
	for _, p := range patterns {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func isTLSTransportError(err error, lowerMsg string) bool {
	var x509Unknown x509.UnknownAuthorityError
	var x509Host x509.HostnameError
	var x509Invalid x509.CertificateInvalidError
	var tlsRecord tls.RecordHeaderError
	if errors.As(err, &x509Unknown) || errors.As(err, &x509Host) || errors.As(err, &x509Invalid) || errors.As(err, &tlsRecord) {
		return true
	}
	return containsAnySubstr(lowerMsg, "x509:", "tls:", "certificate")
}

func isDNSTransportError(err error, lowerMsg string) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	return containsAnySubstr(lowerMsg, "no such host", "name or service not known", "temporary failure in name resolution")
}

func isConnectionRefusedError(err error, lowerMsg string) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	return containsAnySubstr(lowerMsg, "connection refused", "actively refused")
}

func isProxyTransportError(err error, lowerMsg, proxyHost string) bool {
	if containsAnySubstr(lowerMsg, "proxyconnect", "proxy authentication required", "bad proxy", "error connecting to proxy") {
		return true
	}

	proxyLower := strings.ToLower(strings.TrimSpace(proxyHost))
	if strings.Contains(lowerMsg, "socks connect") {
		if proxyLower != "" && strings.Contains(lowerMsg, "dial tcp "+proxyLower) {
			return true
		}
		return !strings.Contains(lowerMsg, "connection refused") || strings.Contains(lowerMsg, "dial tcp")
	}

	if proxyLower == "" {
		return false
	}

	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Addr != nil && strings.EqualFold(opErr.Addr.String(), proxyHost) {
		return true
	}
	if strings.Contains(lowerMsg, "dial tcp "+proxyLower) {
		return true
	}

	proxyName := proxyLower
	if hostOnly, _, splitErr := net.SplitHostPort(proxyLower); splitErr == nil {
		proxyName = hostOnly
	}
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && strings.EqualFold(dnsErr.Name, proxyName)
}
