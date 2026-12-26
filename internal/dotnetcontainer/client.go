package dotnetcontainer

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

type rawPayload struct {
	ContainerType string           `json:"container_type"`
	ServerInfo    string           `json:"server_info"`
	Removed       bool             `json:"removed,omitempty"`
	Probe         bool             `json:"probe,omitempty"`
	Layers        []string         `json:"layers,omitempty"`
	Contexts      []ContextInfo    `json:"contexts"`
	Components    []ComponentEntry `json:"components"`
}

func decodeRawPayload(data map[string]any) (*rawPayload, error) {
	if ntlv.ScalarString(data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		if code == "" {
			code = "container_error"
		}
		message := strings.TrimSpace(ntlv.ScalarString(data["error_message"]))
		if message == "" {
			message = strings.TrimSpace(ntlv.ScalarString(data["error"]))
		}
		return nil, &Error{
			Code:          code,
			Message:       message,
			RollbackGuide: strings.TrimSpace(ntlv.ScalarString(data["rollback_guide"])),
		}
	}
	rawField := data["d"]
	if rawField == nil {
		rawField = data["data"]
	}
	var rawBytes []byte
	switch value := rawField.(type) {
	case []byte:
		rawBytes = value
	case string:
		rawBytes = []byte(value)
	default:
		return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("invalid payload field 'd' type %T", rawField)}
	}
	switch compression := strings.TrimSpace(ntlv.ScalarString(data["z"])); compression {
	case "", "0":
	case "g":
		reader, err := gzip.NewReader(bytes.NewReader(rawBytes))
		if err != nil {
			return nil, &Error{Code: "decode_failed", Message: "invalid gzip stream: " + err.Error()}
		}
		unpacked, readErr := io.ReadAll(io.LimitReader(reader, 32*1024*1024))
		_ = reader.Close()
		if readErr != nil {
			return nil, &Error{Code: "decode_failed", Message: "gzip read failed: " + readErr.Error()}
		}
		rawBytes = unpacked
	default:
		return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("unsupported compression flag %q", compression)}
	}
	var parsed rawPayload
	if err := json.Unmarshal(rawBytes, &parsed); err != nil {
		return nil, &Error{Code: "decode_failed", Message: "invalid container JSON: " + err.Error()}
	}
	return &parsed, nil
}

func DecodeResponseData(data map[string]any, fallbackDurationMS int64) (*SnapshotResponse, error) {
	parsed, err := decodeRawPayload(data)
	if err != nil {
		return nil, err
	}
	resp := &SnapshotResponse{
		ContainerType: parsed.ContainerType,
		ServerInfo:    parsed.ServerInfo,
		DurationMS:    fallbackDurationMS,
		Removed:       parsed.Removed || ntlv.ScalarString(data["removed"]) == "1",
		Contexts:      parsed.Contexts,
		Components:    parsed.Components,
	}
	if resp.ContainerType == "" {
		resp.ContainerType = ntlv.ScalarString(data["ct"])
	}
	if resp.ServerInfo == "" {
		resp.ServerInfo = ntlv.ScalarString(data["si"])
	}
	return AnalyzeAndSummarize(resp), nil
}

type Client struct {
	session  session.EndpointSession
	pluginID string
	payload  []byte
	sha256   []byte
	entry    string
	isLayer  bool
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return NewLayerClient(pc, PluginID, payload, entry, false)
}

func NewLayerClient(pc session.EndpointSession, pluginID string, payload []byte, entry string, isLayer bool) *Client {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		pid = PluginID
	}
	return &Client{
		session:  pc,
		pluginID: pid,
		payload:  payload,
		sha256:   session.ComputePluginSHA256(payload),
		entry:    entry,
		isLayer:  isLayer,
	}
}

func (c *Client) Probe(ctx context.Context) (*ProbeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := c.session.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  c.pluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Cache:     new(false),
		Internal:  true,
		Args:      map[string]any{"a": "probe", "probe_only": "1"},
		TimeoutMS: DefaultTimeoutMS,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	parsed, err := decodeRawPayload(resp.Data)
	if err != nil {
		return nil, err
	}
	return &ProbeResult{
		ContainerType: strings.TrimSpace(parsed.ContainerType),
		Layers:        parsed.Layers,
	}, nil
}

func (c *Client) Inspect(ctx context.Context, req InspectRequest) (*SnapshotResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm, err := NormalizeInspectRequest(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{"a": "list", "ap": norm.ApplicationPath}
	if norm.ContainerType != "" {
		args["ct"] = norm.ContainerType
	}
	if c.isLayer {
		args["layer"] = "1"
	}
	resp, err := c.invoke(ctx, args)
	if err != nil {
		return nil, err
	}
	return DecodeResponseData(resp.Data, resp.DurationMS)
}

func (c *Client) Remove(ctx context.Context, req RemoveRequest) (*SnapshotResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm, err := ValidateRemoveRequest(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"a":  "remove",
		"t":  norm.Type,
		"ap": norm.ApplicationPath,
	}
	if norm.Scope != "" {
		args["sc"] = norm.Scope
	}
	if norm.Name != "" {
		args["n"] = norm.Name
	}
	if norm.ClassName != "" {
		args["cls"] = norm.ClassName
	}
	if norm.URLPattern != "" {
		args["up"] = norm.URLPattern
	}
	if norm.RoutePattern != "" {
		args["rp"] = norm.RoutePattern
	}
	if norm.Force {
		args["force"] = "1"
	}
	if c.isLayer {
		args["layer"] = "1"
	}
	resp, err := c.invoke(ctx, args)
	if err != nil {
		return nil, err
	}
	return DecodeResponseData(resp.Data, resp.DurationMS)
}

func (c *Client) invoke(ctx context.Context, args map[string]any) (*session.PluginExecResponse, error) {
	resp, err := c.session.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  c.pluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Internal:  true,
		Args:      args,
		TimeoutMS: DefaultTimeoutMS,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	return resp, nil
}
