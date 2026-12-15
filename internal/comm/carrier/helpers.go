package carrier

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
)

// Normalized transport error codes surfaced to WebAPI, MCP, and audit logs.
const (
	TransportErrRedirectBlocked            = "redirect_blocked"
	TransportErrTLSVerifyFailed            = "tls_verify_failed"
	TransportErrTimeout                    = "timeout"
	TransportErrUnauthenticated            = "unauthenticated_response"
	TransportErrScriptNotDeployed          = "script_not_deployed"
	TransportErrConnectionRefused          = "connection_refused"
	TransportErrDNSFailed                  = "dns_failed"
	TransportErrProxyFailed                = "proxy_failed"
	TransportErrNetwork                    = "network_error"
	TransportErrInvalidCACert              = "invalid_ca_cert"
	TransportErrInvalidEndpoint            = "invalid_endpoint"
	TransportErrInvalidProxy               = "invalid_proxy"
	TransportErrInvalidHeaders             = "invalid_headers"
	TransportErrPayloadExceedsCarrierLimit = "payload_exceeds_carrier_limit"
)

// SortedHeaderNames returns sorted header names without values for non-secret persistence.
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
func ValidateProxyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", &TransportError{Code: TransportErrInvalidProxy, Message: "invalid proxy URL", Err: err}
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

// RedactProxyURL returns a display-safe proxy URL without embedded credentials.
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
		return "", "", "", false, &TransportError{Code: TransportErrInvalidProxy, Message: "invalid proxy URL", Err: err}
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

// NormalizeErrorCode maps internal carrier errors to canonical control-plane transport codes.
func NormalizeErrorCode(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	if te, ok := errors.AsType[*TransportError](err); ok {
		code := te.Code
		switch code {
		case ErrCodeInvalidTLSCA:
			code = TransportErrInvalidCACert
		case ErrCodeInvalidQuery:
			code = TransportErrInvalidHeaders
		case ErrCodeResponseTooLarge:
			code = TransportErrPayloadExceedsCarrierLimit
		case ErrCodeTLSError:
			code = TransportErrTLSVerifyFailed
		case ErrCodeUpgradeRejected:
			code = TransportErrProxyFailed
		case ErrCodeHTTPStatus:
			if te.HTTPStatus == 404 {
				code = TransportErrScriptNotDeployed
			} else {
				code = TransportErrUnauthenticated
			}
		case ErrCodeProtocolError:
			code = TransportErrUnauthenticated
		case ErrCodeNetworkError:
			code = classifyNetworkErrorCode(te.Err)
		}
		return code, te.Message
	}
	return TransportErrNetwork, fmt.Sprint(err)
}

func classifyNetworkErrorCode(err error) string {
	if err == nil {
		return TransportErrNetwork
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return TransportErrDNSFailed
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return TransportErrConnectionRefused
	}
	return TransportErrNetwork
}
