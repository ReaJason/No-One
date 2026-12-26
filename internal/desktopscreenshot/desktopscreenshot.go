package desktopscreenshot

import (
	"errors"
	"fmt"
	"strings"

	"noone/internal/fsmanager"
)

const (
	PluginVer                         = "1.0.0"
	CodeUnsupportedRuntime            = "unsupported_runtime"
	CodeUnsupportedPlatform           = "unsupported_platform"
	CodePermissionDenied              = "permission_denied"
	ReasonTargetOSUnknown             = "target_os_unknown"
	ReasonPathRequiredForAllowedRoots = "path_required_for_allowed_roots"
	ReasonPathOutsideAllowedRoots     = "path_outside_allowed_roots"
)

type Error struct {
	Code       string `json:"error_code"`
	ReasonCode string `json:"reason_code,omitempty"`
	Message    string `json:"error_message"`
}

func (e *Error) Error() string {
	prefix := e.Code
	if e.ReasonCode != "" {
		prefix += ": " + e.ReasonCode
	}
	if e.Message != "" {
		return prefix + ": " + e.Message
	}
	return prefix
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

func NewUnsupportedRuntime(runtime string) error {
	return &Error{
		Code:    CodeUnsupportedRuntime,
		Message: fmt.Sprintf("desktop.screenshot is not supported for runtime %s", strings.TrimSpace(runtime)),
	}
}

func NewUnsupportedPlatform(runtime, osFamily string) error {
	osValue := strings.TrimSpace(osFamily)
	if osValue == "" {
		osValue = "unknown"
	}
	return &Error{
		Code:    CodeUnsupportedPlatform,
		Message: fmt.Sprintf("desktop.screenshot is not supported for %s target OS %s", strings.TrimSpace(runtime), osValue),
	}
}

func NewPermissionDenied(reasonCode, message string) error {
	return &Error{
		Code:       CodePermissionDenied,
		ReasonCode: reasonCode,
		Message:    message,
	}
}

func ReasonCodeOf(err error) string {
	de, ok := errors.AsType[*Error](err)
	if !ok {
		return ""
	}
	return de.ReasonCode
}

func ParseAllowedRoots(raw string) []string {
	roots := []string{}
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			roots = append(roots, trimmed)
		}
	}
	return roots
}

func ValidateCaptureAllowedRoots(action, outputPath string, roots []string) error {
	if len(roots) == 0 || !strings.EqualFold(strings.TrimSpace(action), "capture") {
		return nil
	}
	target := strings.TrimSpace(outputPath)
	if target == "" {
		return NewPermissionDenied(ReasonPathRequiredForAllowedRoots, "output_path is required when allowed_roots is configured")
	}
	if err := fsmanager.CheckAllowedRoots(target, roots); err != nil {
		message := err.Error()
		if fe, ok := errors.AsType[*fsmanager.Error](err); ok && fe.Message != "" {
			message = fe.Message
		}
		return NewPermissionDenied(ReasonPathOutsideAllowedRoots, message)
	}
	return nil
}
