package privilege

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"strings"

	"noone/internal/comm/ntlv"
)

type coreClient struct {
	backend Backend
}

type coreResult struct {
	OK             bool
	ErrorCode      string
	ErrorMessage   string
	Fields         map[string]any
	BootInstanceID string
	DurationMS     int64
}

func (c *coreClient) invoke(ctx context.Context, siteID, action string, args map[string]any, timeoutMS uint32) (*coreResult, error) {
	request := make(map[string]any, len(args)+2)
	maps.Copy(request, args)
	request["action"] = []byte(action)
	if timeoutMS > 0 {
		if _, exists := request["timeout_ms"]; !exists {
			request["timeout_ms"] = []byte(strconv.FormatUint(uint64(timeoutMS), 10))
		}
	}
	invocation, err := c.backend.InvokePrivCore(ctx, siteID, request, timeoutMS)
	if err != nil {
		return nil, normalizeTransportError(action, err)
	}
	if invocation == nil {
		return nil, NewError("plugin_exec_failed", "priv.core returned no response", true, nil)
	}
	data := invocation.Data
	result := &coreResult{
		OK:             scalarBool(data["ok"]),
		ErrorCode:      strings.TrimSpace(ntlv.ScalarString(data["error_code"])),
		ErrorMessage:   strings.TrimSpace(ntlv.ScalarString(data["error_message"])),
		Fields:         data,
		BootInstanceID: invocation.BootInstanceID,
		DurationMS:     invocation.DurationMS,
	}
	if !result.OK && result.ErrorCode == "" {
		result.ErrorCode = "plugin_exec_failed"
	}
	return result, nil
}

func (c *coreClient) elevate(ctx context.Context, siteID, chainID string, payload []byte, timeoutMS uint32) (*coreResult, error) {
	return c.invoke(ctx, siteID, "elevate", map[string]any{
		"chain_id":      []byte(chainID),
		"chain_payload": payload,
		"timeout_ms":    []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}, timeoutMS+2000)
}

func (c *coreClient) status(ctx context.Context, siteID, capabilityID string) (*coreResult, error) {
	return c.invoke(ctx, siteID, "status", map[string]any{
		"capability_id": []byte(capabilityID),
	}, StatusTimeout+1000)
}

func (c *coreClient) exec(ctx context.Context, siteID, capabilityID string, args map[string]any, timeoutMS uint32) (*coreResult, error) {
	request := make(map[string]any, len(args)+1)
	maps.Copy(request, args)
	request["capability_id"] = []byte(capabilityID)
	return c.invoke(ctx, siteID, "exec", request, timeoutMS)
}

func (c *coreClient) unelevate(ctx context.Context, siteID string) (*coreResult, error) {
	return c.invoke(ctx, siteID, "unelevate", map[string]any{}, UnelevateTimeout+1000)
}

func normalizeTransportError(action string, err error) error {
	if err == nil {
		return nil
	}
	if pe, ok := errors.AsType[*Error](err); ok {
		return pe
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		if action == "elevate" {
			return &Error{Code: CodeElevationTimeout, Message: "privilege action exceeded its timeout", Retryable: true, Err: err}
		}
		return &Error{Code: "timeout", Message: "privilege action exceeded its timeout", Retryable: true, Err: err}
	}
	return err
}

func scalarBool(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case int:
		return typed != 0
	case int32:
		return typed != 0
	case int64:
		return typed != 0
	}
	text := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(value)))
	return text == "1" || text == "true"
}

func scalarInt64(value any) int64 {
	if value == nil {
		return 0
	}
	switch typed := value.(type) {
	case int:
		return int64(typed)
	case int32:
		return int64(typed)
	case int64:
		return typed
	}
	parsed, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(value)), 10, 64)
	return parsed
}
