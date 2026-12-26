package tunnel

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"noone/internal/comm/carrier"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
)

// Wire RESET error codes (0x0001..0x0017).
const (
	CodeProtocolError       = "tunnel_protocol_error"
	CodeInvalidArgument     = "tunnel_invalid_argument"
	CodeUnsupported         = "tunnel_unsupported"
	CodeDenied              = "tunnel_denied"
	CodeDNSFailed           = "tunnel_dns_failed"
	CodeConnectTimeout      = "tunnel_connect_timeout"
	CodeConnectRefused      = "tunnel_connect_refused"
	CodeNetworkUnreachable  = "tunnel_network_unreachable"
	CodeHostUnreachable     = "tunnel_host_unreachable"
	CodeConnectFailed       = "tunnel_connect_failed"
	CodeConnectionReset     = "tunnel_connection_reset"
	CodeIOFailed            = "tunnel_io_failed"
	CodeIdleTimeout         = "tunnel_idle_timeout"
	CodeStreamLimit         = "tunnel_stream_limit"
	CodeBusy                = "tunnel_busy"
	CodeResourceExhausted   = "tunnel_resource_exhausted"
	CodeCancelled           = "tunnel_cancelled"
	CodeDeadlineExceeded    = "tunnel_deadline_exceeded"
	CodeClosed              = "tunnel_closed"
	CodeSessionClosed       = "tunnel_session_closed"
	CodeRouteInvalidated    = "tunnel_route_invalidated"
	CodePolicyEpochMismatch = "tunnel_policy_epoch_mismatch"
	CodeWindowViolation     = "tunnel_window_violation"
)

// Control-plane error codes.
const (
	CodeProxyConflict               = "proxy_conflict"
	CodeProxySiteNotFound           = "proxy_site_not_found"
	CodeProxySiteUnavailable        = "proxy_site_unavailable"
	CodeProxySiteUnsupported        = "proxy_site_unsupported"
	CodeProxyChainCycle             = "proxy_chain_cycle"
	CodeProxyChainTooDeep           = "proxy_chain_too_deep"
	CodeSiteInUseAsProxy            = "site_in_use_as_proxy"
	CodeProxyHopNotStaged           = "proxy_hop_not_staged"
	CodeCarrierCapacityInsufficient = "proxy_carrier_capacity_insufficient"
	CodeMCPProxySiteUnauthorized    = "mcp_proxy_site_unauthorized"
	CodeHopUnreachable              = "tunnel_hop_unreachable"
	CodeRouteBlocked                = "tunnel_route_blocked"
	CodeQueueTimeout                = "tunnel_queue_timeout"
)

type Error struct {
	Code     string
	WireCode uint16
	Message  string
	Err      error
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("tunnel %s", e.Code)
	}
	return fmt.Sprintf("tunnel %s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error {
	return e.Err
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	if code := strings.TrimSpace(e.Code); code != "" {
		return code
	}
	return "tunnel_error"
}

func ErrorFromMuxReset(err error) *Error {
	if err == nil {
		return nil
	}
	if te, ok := errors.AsType[*Error](err); ok {
		return te
	}
	if re, ok := errors.AsType[*mux.StreamResetError](err); ok {
		code := re.Code
		if code == "" && re.CodeUint16 != 0 {
			code = mux.ResetCodeName(re.CodeUint16)
		}
		return &Error{
			Code:     code,
			WireCode: re.CodeUint16,
			Message:  re.Message,
			Err:      err,
		}
	}
	if se, ok := errors.AsType[*session.SessionError](err); ok {
		switch se.Code {
		case session.ErrCodeProxyHopNotStaged:
			return &Error{Code: CodeProxyHopNotStaged, Message: se.Message, Err: err}
		case carrier.ErrCodeCarrierCapacityTooSmall:
			return &Error{Code: CodeCarrierCapacityInsufficient, Message: se.Message, Err: err}
		case session.ErrCodeTunnelUnsupported:
			return &Error{Code: CodeUnsupported, WireCode: mux.ResetCodeUnsupported, Message: se.Message, Err: err}
		case session.ErrCodeSiteRevoked:
			return &Error{Code: CodeSessionClosed, WireCode: mux.ResetCodeSessionClosed, Message: se.Message, Err: err}
		default:
			return &Error{Code: CodeHopUnreachable, Message: se.Message, Err: err}
		}
	}
	switch {
	case errors.Is(err, mux.ErrMaxStreams):
		return &Error{Code: CodeStreamLimit, WireCode: mux.ResetCodeStreamLimit, Message: err.Error(), Err: err}
	case errors.Is(err, mux.ErrBusy):
		return &Error{Code: CodeBusy, WireCode: mux.ResetCodeBusy, Message: err.Error(), Err: err}
	case errors.Is(err, mux.ErrSessionClosed), errors.Is(err, mux.ErrSessionRevoked):
		return &Error{Code: CodeSessionClosed, WireCode: mux.ResetCodeSessionClosed, Message: err.Error(), Err: err}
	case errors.Is(err, mux.ErrDeadlineExceeded):
		return &Error{Code: CodeDeadlineExceeded, WireCode: mux.ResetCodeDeadlineExceeded, Message: err.Error(), Err: err}
	default:
		return &Error{Code: CodeIOFailed, WireCode: mux.ResetCodeIOFailed, Message: err.Error(), Err: err}
	}
}

func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if te, ok := errors.AsType[*Error](err); ok {
		return te.Code
	}
	return ErrorFromMuxReset(err).Code
}

// SOCKS5ReplyCode maps a tunnel error code to an RFC 1928 REP byte per Table 7-1.
func SOCKS5ReplyCode(err error) byte {
	switch ErrorCode(err) {
	case CodeDenied, CodeProxySiteUnsupported, CodeRouteBlocked, CodeMCPProxySiteUnauthorized:
		return 0x02
	case CodeNetworkUnreachable:
		return 0x03
	case CodeHostUnreachable, CodeDNSFailed:
		return 0x04
	case CodeConnectRefused, CodeConnectFailed, CodeHopUnreachable:
		return 0x05
	case CodeConnectTimeout, CodeDeadlineExceeded, CodeIdleTimeout:
		return 0x06
	case CodeInvalidArgument:
		return 0x08
	default:
		return 0x01
	}
}

// HTTPStatusCode maps a tunnel error code to an HTTP status code per Table 7-1.
func HTTPStatusCode(err error) int {
	switch ErrorCode(err) {
	case CodeDenied, CodeProxySiteUnsupported, CodeRouteBlocked, CodeMCPProxySiteUnauthorized:
		return http.StatusForbidden
	case CodeConnectTimeout, CodeDeadlineExceeded, CodeIdleTimeout:
		return http.StatusGatewayTimeout
	case CodeStreamLimit, CodeBusy, CodeResourceExhausted, CodeQueueTimeout:
		return http.StatusServiceUnavailable
	case CodeInvalidArgument:
		return http.StatusBadRequest
	default:
		return http.StatusBadGateway
	}
}
