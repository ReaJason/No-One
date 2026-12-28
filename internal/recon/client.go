package recon

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/pluginclient"
)

type Client struct {
	invoker pluginclient.Invoker
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return &Client{
		invoker: pluginclient.NewInvoker(pc, PluginID, PluginVer, payload, entry),
	}
}

type execMeta struct {
	backend    string
	durationMS int64
}

func pluginTimeoutMS(timeoutMS int) uint32 {
	return uint32(min(max(timeoutMS+2000, 3000), 30000))
}

func boolArg(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func (c *Client) invoke(ctx context.Context, action string, args map[string]any, timeoutMS int, out any) (execMeta, error) {
	resp, err := pluginclient.InvokeCoded[errorTag](ctx, c.invoker, args, pluginTimeoutMS(timeoutMS))
	if err != nil {
		return execMeta{}, err
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := ntlv.ScalarString(resp.Data["error_code"])
		if code == "" {
			code = action + "_failed"
		}
		return execMeta{}, &Error{Code: code, Message: ntlv.ScalarString(resp.Data["error_message"])}
	}
	resultRaw := strings.TrimSpace(ntlv.ScalarString(resp.Data["result"]))
	if resultRaw == "" {
		return execMeta{}, &Error{Code: "decode_failed", Message: "recon plugin returned an empty result payload"}
	}
	if !json.Valid([]byte(resultRaw)) {
		return execMeta{}, &Error{Code: "decode_failed", Message: "recon plugin result is not valid JSON"}
	}
	if err := json.Unmarshal([]byte(resultRaw), out); err != nil {
		return execMeta{}, &Error{Code: "decode_failed", Message: "recon plugin result decode failed: " + err.Error()}
	}
	meta := execMeta{
		backend:    ntlv.ScalarString(resp.Data["b"]),
		durationMS: resp.DurationMS,
	}
	if durRaw := strings.TrimSpace(ntlv.ScalarString(resp.Data["ms"])); durRaw != "" {
		if parsed, parseErr := strconv.ParseInt(durRaw, 10, 64); parseErr == nil && parsed >= 0 {
			meta.durationMS = parsed
		}
	}
	return meta, nil
}

func (c *Client) DNSQuery(ctx context.Context, req DNSQueryRequest) (*DNSQueryResult, error) {
	norm, err := NormalizeDNSQuery(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"a":  ActionDNSQuery,
		"n":  norm.Name,
		"rt": norm.RecordType,
		"rm": norm.ResolverMode,
		"s":  norm.Server,
		"sp": int32(norm.ServerPort),
		"t":  int32(norm.TimeoutMS),
	}
	var result DNSQueryResult
	meta, err := c.invoke(ctx, ActionDNSQuery, args, norm.TimeoutMS, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionDNSQuery
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	result.ResolverMode = norm.ResolverMode
	if norm.ResolverMode == ResolverModeSystem && result.Method == "" {
		result.Method = "system_resolver"
	}
	if result.Answers == nil {
		result.Answers = []DNSRecord{}
	}
	if result.Authorities == nil {
		result.Authorities = []DNSRecord{}
	}
	if result.Additionals == nil {
		result.Additionals = []DNSRecord{}
	}
	if result.Addresses == nil && norm.ResolverMode == ResolverModeSystem {
		result.Addresses = []string{}
	}
	if result.AddressCount == 0 && len(result.Addresses) > 0 {
		result.AddressCount = len(result.Addresses)
	}
	return &result, nil
}

func (c *Client) DNSBulk(ctx context.Context, req DNSBulkRequest) (*DNSBulkResult, error) {
	norm, err := NormalizeDNSBulk(req)
	if err != nil {
		return nil, err
	}
	namesRaw, err := json.Marshal(norm.Names)
	if err != nil {
		return nil, fmt.Errorf("encode bulk names: %w", err)
	}
	args := map[string]any{
		"a":  ActionDNSBulk,
		"ns": string(namesRaw),
		"rt": norm.RecordType,
		"rm": norm.ResolverMode,
		"s":  norm.Server,
		"sp": int32(norm.ServerPort),
		"t":  int32(norm.TimeoutMS),
		"c":  int32(norm.Concurrency),
	}
	var result DNSBulkResult
	budget := min(norm.TimeoutMS*((len(norm.Names)+norm.Concurrency-1)/norm.Concurrency)+3000, 30000)
	meta, err := c.invoke(ctx, ActionDNSBulk, args, budget, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionDNSBulk
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	result.ResolverMode = norm.ResolverMode
	if norm.ResolverMode == ResolverModeSystem {
		result.Method = "system_resolver"
		result.Server = ""
		result.ServerPort = 0
	}
	if result.Results == nil {
		result.Results = []DNSBulkItem{}
	}
	return &result, nil
}

func (c *Client) UDPProbe(ctx context.Context, req UDPProbeRequest) (*UDPProbeResult, error) {
	norm, err := NormalizeUDPProbe(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"a":  ActionUDPProbe,
		"h":  norm.Host,
		"p":  int32(norm.Port),
		"ph": norm.PayloadHex,
		"er": boolArg(norm.ExpectResponse),
		"t":  int32(norm.TimeoutMS),
		"m":  int32(norm.MaxBytes),
	}
	var result UDPProbeResult
	meta, err := c.invoke(ctx, ActionUDPProbe, args, norm.TimeoutMS, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionUDPProbe
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	if result.Host == "" {
		result.Host = norm.Host
	}
	if result.Port == 0 {
		result.Port = norm.Port
	}
	result.ExpectResponse = norm.ExpectResponse
	switch result.Status {
	case "sent":
		result.ResponseReceived = false
	case "responded":
		result.ResponseReceived = true
	}
	return &result, nil
}

func (c *Client) TCPProbe(ctx context.Context, req TCPProbeRequest) (*TCPProbeResult, error) {
	norm, err := NormalizeTCPProbe(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"a":  ActionTCPProbe,
		"h":  norm.Host,
		"p":  int32(norm.Port),
		"ph": norm.PayloadHex,
		"rr": boolArg(norm.ReadResponse),
		"t":  int32(norm.TimeoutMS),
		"m":  int32(norm.MaxBytes),
	}
	var result TCPProbeResult
	meta, err := c.invoke(ctx, ActionTCPProbe, args, norm.TimeoutMS+500, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionTCPProbe
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	if result.Host == "" {
		result.Host = norm.Host
	}
	if result.Port == 0 {
		result.Port = norm.Port
	}
	result.ReadResponse = norm.ReadResponse
	return &result, nil
}

func (c *Client) ICMPProbe(ctx context.Context, req ICMPProbeRequest) (*ICMPProbeResult, error) {
	norm, err := NormalizeICMPProbe(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"a": ActionICMPProbe,
		"h": norm.Host,
		"t": int32(norm.TimeoutMS),
	}
	var result ICMPProbeResult
	meta, err := c.invoke(ctx, ActionICMPProbe, args, norm.TimeoutMS+1500, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionICMPProbe
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	if result.Host == "" {
		result.Host = norm.Host
	}
	return &result, nil
}

func (c *Client) SMBProbe(ctx context.Context, req HostPortRequest) (*SMBProbeResult, error) {
	norm, err := NormalizeSMBProbe(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{"a": ActionSMBProbe, "h": norm.Host, "p": int32(norm.Port), "t": int32(norm.TimeoutMS)}
	var result SMBProbeResult
	meta, err := c.invoke(ctx, ActionSMBProbe, args, norm.TimeoutMS+500, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionSMBProbe
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	result.Host = norm.Host
	result.Port = norm.Port
	return &result, nil
}

func (c *Client) NetBIOSProbe(ctx context.Context, req HostPortRequest) (*NetBIOSProbeResult, error) {
	norm, err := NormalizeNetBIOSProbe(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{"a": ActionNetBIOS, "h": norm.Host, "p": int32(norm.Port), "t": int32(norm.TimeoutMS)}
	var result NetBIOSProbeResult
	meta, err := c.invoke(ctx, ActionNetBIOS, args, norm.TimeoutMS+300, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionNetBIOS
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	result.Host = norm.Host
	result.Port = norm.Port
	return &result, nil
}

func (c *Client) OXIDProbe(ctx context.Context, req HostPortRequest) (*OXIDProbeResult, error) {
	norm, err := NormalizeOXIDProbe(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{"a": ActionOXIDProbe, "h": norm.Host, "p": int32(norm.Port), "t": int32(norm.TimeoutMS)}
	var result OXIDProbeResult
	meta, err := c.invoke(ctx, ActionOXIDProbe, args, norm.TimeoutMS+500, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionOXIDProbe
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	result.Host = norm.Host
	result.Port = norm.Port
	return &result, nil
}

func (c *Client) MS17Probe(ctx context.Context, req HostPortRequest) (*MS17ProbeResult, error) {
	norm, err := NormalizeMS17Probe(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{"a": ActionMS17Probe, "h": norm.Host, "p": int32(norm.Port), "t": int32(norm.TimeoutMS)}
	var result MS17ProbeResult
	meta, err := c.invoke(ctx, ActionMS17Probe, args, norm.TimeoutMS+1000, &result)
	if err != nil {
		return nil, err
	}
	result.Action = ActionMS17Probe
	if result.Backend == "" {
		result.Backend = meta.backend
	}
	result.Host = norm.Host
	result.Port = norm.Port
	normalizeMS17Result(&result)
	return &result, nil
}

func normalizeMS17Result(result *MS17ProbeResult) {
	status := strings.ToLower(strings.TrimSpace(result.Status))
	switch status {
	case "vulnerable":
		v := true
		result.Vulnerable = &v
	case "patched", "smb1_disabled":
		v := false
		result.Vulnerable = &v
	default:
		result.Vulnerable = nil
	}

	isTransportFailure := status == "refused" || status == "timeout" || status == "error" || status == "dns_error" || status == "unreachable"
	hasSMBExchange := len(result.Frames) > 0 || result.Smb1Negotiated || result.SessionSetup || result.TreeConnect || result.PipeProbeSent
	if (isTransportFailure && (len(result.Frames) == 0 || (result.NTStatus != nil && *result.NTStatus == 0))) ||
		(!hasSMBExchange && result.NTStatus != nil && *result.NTStatus == 0) {
		result.NTStatus = nil
		result.NTStatusHex = ""
		result.NTStatusName = ""
		return
	}

	hasNTStatusEvidence := len(result.Frames) > 0 || strings.TrimSpace(result.NTStatusHex) != "" || strings.TrimSpace(result.NTStatusName) != ""
	if result.NTStatus == nil || !hasNTStatusEvidence {
		result.NTStatus = nil
		if !hasNTStatusEvidence {
			result.NTStatusHex = ""
			result.NTStatusName = ""
		}
	}
}
