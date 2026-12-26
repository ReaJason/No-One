package httpdownload

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	PluginID             = "net.http_download"
	PluginVer            = "1.0.0"
	DefaultTimeoutMS     = 30000
	MinTimeoutMS         = 500
	MaxTimeoutMS         = 30000
	DefaultConnectMS     = 10000
	DefaultReadMS        = 30000
	DefaultMaxRedirects  = 5
	MaxRedirects         = 10
	DefaultSliceBytes    = 4 * 1024 * 1024
	DefaultSliceMS       = 15000
	MaxURLBytes          = 8192
	MaxPathBytes         = 4096
	MaxHeaderLines       = 128
	MaxHeaderBytes       = 64 * 1024
	MaxResponseLineBytes = 16 * 1024
	MaxResponseHeaders   = 128 * 1024
	MaxSafeInteger       = int64(9007199254740991)
	MaxActiveTasks       = 8
	MaxTerminalSummaries = 100
)

const (
	ActionStart  = "start"
	ActionProbe  = "probe"
	ActionStatus = "status"
	ActionCancel = "cancel"
	ActionList   = "list"
)

const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusCanceling = "canceling"
	StatusCanceled  = "canceled"
)

const (
	CodeUnsupportedRuntime   = "unsupported_runtime"
	CodeInvalidArgument      = "invalid_argument"
	CodeUnsupportedFeature   = "unsupported_feature"
	CodeInvalidPath          = "invalid_path"
	CodePermissionDenied     = "permission_denied"
	CodePathNotFound         = "path_not_found"
	CodeAlreadyExists        = "already_exists"
	CodeIOError              = "io_error"
	CodeNetworkError         = "network_error"
	CodeTimeout              = "timeout"
	CodeTLSFailed            = "tls_failed"
	CodeProxyConnectFailed   = "proxy_connect_failed"
	CodeHTTPStatusError      = "http_status_error"
	CodeRedirectLimit        = "redirect_limit_exceeded"
	CodeResumeInvalidated    = "resume_invalidated"
	CodeMaxBytesExceeded     = "max_bytes_exceeded"
	CodeChecksumMismatch     = "checksum_mismatch"
	CodeTaskInProgress       = "task_in_progress"
	CodeTooManyTasks         = "too_many_tasks"
	CodeTaskNotFound         = "task_not_found"
	CodeCanceled             = "canceled"
	CodeInterrupted          = "interrupted"
	CodePathOutsideRoots     = "path_outside_allowed_roots"
	CodeAllowedRootsRequired = "allowed_roots_required"
)

type Error struct {
	Code       string        `json:"error_code"`
	Message    string        `json:"error_message"`
	HTTPStatus int           `json:"http_status,omitempty"`
	Location   string        `json:"location,omitempty"`
	Headers    []HeaderEntry `json:"headers,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

func NewError(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Code
	}
	return ""
}

func IsCode(err error, code string) bool {
	return ErrorCode(err) == code
}

func GenerateTaskID() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "httpdl_" + hex.EncodeToString(raw), nil
}

func ValidTaskID(value string) bool {
	if len(value) < 1 || len(value) > 64 {
		return false
	}
	for _, ch := range value {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			continue
		}
		return false
	}
	return true
}

func IsTerminalStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case StatusCompleted, StatusFailed, StatusCanceled:
		return true
	default:
		return false
	}
}

func IsActiveStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case StatusQueued, StatusRunning, StatusCanceling:
		return true
	default:
		return false
	}
}

func RuntimeSupported(runtimeName string) bool {
	switch strings.ToLower(strings.TrimSpace(runtimeName)) {
	case "java", "php", "dotnet", "nodejs":
		return true
	default:
		return false
	}
}
