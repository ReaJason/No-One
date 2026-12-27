package dotnetcontainer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/pluginclient"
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
	rawBytes, err := pluginclient.UnpackEnvelope(data, pluginclient.UnpackOptions{
		DefaultErrorCode: "container_error",
	})
	if err != nil {
		if ee, ok := errors.AsType[*pluginclient.EnvelopeError](err); ok {
			return nil, &Error{
				Code:          ee.Code,
				Message:       ee.Message,
				RollbackGuide: ee.RollbackGuide,
			}
		}
		return nil, err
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
	invoker pluginclient.Invoker
	isLayer bool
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
		invoker: pluginclient.NewInvoker(pc, pid, PluginVer, payload, entry),
		isLayer: isLayer,
	}
}

func (c *Client) Probe(ctx context.Context) (*ProbeResult, error) {
	resp, err := c.invoke(ctx, map[string]any{"a": "probe", "probe_only": "1"}, pluginclient.InvokeOptions{
		Internal: true,
		Cache:    new(false),
	})
	if err != nil {
		return nil, err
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

func (c *Client) invoke(ctx context.Context, args map[string]any, extraOpts ...pluginclient.InvokeOptions) (*session.PluginExecResponse, error) {
	opts := append([]pluginclient.InvokeOptions{{Internal: true}}, extraOpts...)
	resp, err := c.invoker.Invoke(ctx, args, DefaultTimeoutMS, opts...)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}
	return resp, nil
}
