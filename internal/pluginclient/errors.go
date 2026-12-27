package pluginclient

import "strings"

// CodedError represents a standardized plugin error parameterized by a
// package-local tag type so each plugin package exposes a distinct *Error type
// for errors.AsType while sharing one implementation.
type CodedError[Tag any] struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
}

func (e *CodedError[Tag]) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

func (e *CodedError[Tag]) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}
