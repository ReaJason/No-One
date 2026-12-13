package nnep

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// Plugin execution protocol operations.
const (
	OpPluginLoad   = "plugin_load"
	OpPluginExec   = "plugin_exec"
	OpPluginList   = "plugin_list"
	OpPluginUnload = "plugin_unload"
)

// Standardized connector error codes (status = "error").
const (
	ErrCodeUnknownOp             = "unknown_op"
	ErrCodeInvalidPluginID       = "invalid_plugin_id"
	ErrCodeInvalidPluginVer      = "invalid_plugin_ver"
	ErrCodeInvalidPayload        = "invalid_payload"
	ErrCodePayloadTooLarge       = "payload_too_large"
	ErrCodeDigestMismatch        = "digest_mismatch"
	ErrCodeSigRequired           = "sig_required"
	ErrCodeSigInvalid            = "sig_invalid"
	ErrCodePluginNotFound        = "plugin_not_found"
	ErrCodePluginVersionMismatch = "plugin_version_mismatch"
	ErrCodeLoadFailed            = "load_failed"
	ErrCodeABIMismatch           = "abi_mismatch"
	ErrCodeExecFailed            = "exec_failed"
	ErrCodeExecTimeout           = "exec_timeout"
	ErrCodeResultTooLarge        = "result_too_large"
	ErrCodeCacheUnsupported      = "cache_unsupported"
)

// Default connector guardrails.
const (
	DefaultMaxPayloadBytes = 262144
	DefaultMaxCachedPlugin = 16
	DefaultMaxCacheBytes   = 2097152
	DefaultMaxResultBytes  = 4194304
	DefaultTimeoutMS       = 5000
	MaxTimeoutMS           = 30000
)

// CacheMode values reported by plugin_list.
const (
	CacheModeCollectibleLoader = "collectible_loader"
	CacheModeCollectibleALC    = "collectible_alc"
	CacheModeAppDomainMem      = "appdomain_mem"
	CacheModeAPCu              = "apcu"
	CacheModeVMContext         = "vm_context"
	CacheModeProcessMem        = "process_mem"
	CacheModeEphemeral         = "ephemeral"
)

// PluginError represents an authenticated error response returned by a connector.
type PluginError struct {
	Code    string
	Detail  string
	Runtime string
}

func (e *PluginError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("nnep plugin error (%s): %s", e.Code, e.Detail)
	}
	return fmt.Sprintf("nnep plugin error (%s)", e.Code)
}

// PluginLoadRequest defines parameters for op=plugin_load.
type PluginLoadRequest struct {
	PluginID  string
	PluginVer string
	Payload   []byte
	SHA256    []byte // Optional; auto-computed if nil and Payload != nil.
	Entry     string
	Sig       []byte
	SigKID    string
}

// PluginLoadResponse represents a parsed op=plugin_load response.
type PluginLoadResponse struct {
	Runtime       string
	PluginID      string
	PluginVer     string
	AlreadyLoaded bool
	Evicted       []string
}

// PluginExecRequest defines parameters for op=plugin_exec.
type PluginExecRequest struct {
	PluginID  string
	PluginVer string
	Payload   []byte // Nil for cached Staging lookup; non-nil for Stageless or 1-RTT load+exec.
	Cache     bool   // Only meaningful when Payload is non-nil.
	SHA256    []byte // Optional; auto-computed if nil and Payload != nil.
	Entry     string
	Sig       []byte
	SigKID    string
	Args      map[string][]byte
	TimeoutMS uint32
}

// PluginExecResponse represents a parsed op=plugin_exec response.
type PluginExecResponse struct {
	Runtime    string
	PluginID   string
	PluginVer  string
	CacheHit   bool
	DurationMS int64
	Result     map[string][]byte
}

// CachedPluginInfo describes one entry returned in op=plugin_list.
type CachedPluginInfo struct {
	PluginID  string
	PluginVer string
	SizeBytes int64
	Hits      int64
	SHA256Hex string
}

// PluginListResponse represents a parsed op=plugin_list response.
type PluginListResponse struct {
	Runtime         string
	CacheMode       string
	CacheCount      int
	CacheCap        int
	CacheBytes      int64
	CacheMaxBytes   int64
	MaxPayloadBytes int64
	Plugins         []CachedPluginInfo
}

// PluginUnloadResponse represents a parsed op=plugin_unload response.
type PluginUnloadResponse struct {
	Runtime  string
	Unloaded int
}

// ComputePluginSHA256 returns the 32-byte SHA-256 digest of a plugin payload.
func ComputePluginSHA256(payload []byte) []byte {
	sum := sha256.Sum256(payload)
	return sum[:]
}

// CanonicalPluginSignMessage builds the P1 canonical signing message for a plugin artifact.
func CanonicalPluginSignMessage(runtimeFamily, pluginID, pluginVer string, payload []byte) []byte {
	digest := sha256.Sum256(payload)
	buf := make([]byte, 0, 16+len(runtimeFamily)+len(pluginID)+len(pluginVer)+len(digest)+4)
	buf = append(buf, "NNEP-PLUGIN-V1"...)
	buf = append(buf, 0)
	buf = append(buf, runtimeFamily...)
	buf = append(buf, 0)
	buf = append(buf, pluginID...)
	buf = append(buf, 0)
	buf = append(buf, pluginVer...)
	buf = append(buf, 0)
	buf = append(buf, digest[:]...)
	return buf
}

// EncodePluginLoadKV builds the NNEP KV map for op=plugin_load.
func EncodePluginLoadKV(req PluginLoadRequest) map[string][]byte {
	kv := map[string][]byte{
		"op":         []byte(OpPluginLoad),
		"plugin_id":  []byte(req.PluginID),
		"plugin_ver": []byte(req.PluginVer),
		"payload":    req.Payload,
	}
	if len(req.SHA256) > 0 {
		kv["sha256"] = req.SHA256
	} else if len(req.Payload) > 0 {
		kv["sha256"] = ComputePluginSHA256(req.Payload)
	}
	if req.Entry != "" {
		kv["entry"] = []byte(req.Entry)
	}
	if len(req.Sig) > 0 {
		kv["sig"] = req.Sig
	}
	if req.SigKID != "" {
		kv["sig_kid"] = []byte(req.SigKID)
	}
	return kv
}

// EncodePluginExecKV builds the NNEP KV map for op=plugin_exec.
func EncodePluginExecKV(req PluginExecRequest) (map[string][]byte, error) {
	kv := map[string][]byte{
		"op": []byte(OpPluginExec),
	}
	if req.PluginID != "" {
		kv["plugin_id"] = []byte(req.PluginID)
	}
	if req.PluginVer != "" {
		kv["plugin_ver"] = []byte(req.PluginVer)
	}
	if len(req.Payload) > 0 {
		kv["payload"] = req.Payload
		if req.Cache {
			kv["cache"] = []byte("1")
		} else {
			kv["cache"] = []byte("0")
		}
		if len(req.SHA256) > 0 {
			kv["sha256"] = req.SHA256
		} else {
			kv["sha256"] = ComputePluginSHA256(req.Payload)
		}
	}
	if req.Entry != "" {
		kv["entry"] = []byte(req.Entry)
	}
	if len(req.Sig) > 0 {
		kv["sig"] = req.Sig
	}
	if req.SigKID != "" {
		kv["sig_kid"] = []byte(req.SigKID)
	}
	if len(req.Args) > 0 {
		encodedArgs, err := EncodeKV(req.Args)
		if err != nil {
			return nil, err
		}
		kv["args"] = encodedArgs
	}
	if req.TimeoutMS > 0 {
		kv["timeout_ms"] = []byte(strconv.FormatUint(uint64(req.TimeoutMS), 10))
	}
	return kv, nil
}

// EncodePluginListKV builds the NNEP KV map for op=plugin_list.
func EncodePluginListKV() map[string][]byte {
	return map[string][]byte{
		"op": []byte(OpPluginList),
	}
}

// EncodePluginUnloadKV builds the NNEP KV map for op=plugin_unload.
func EncodePluginUnloadKV(pluginID string) map[string][]byte {
	return map[string][]byte{
		"op":        []byte(OpPluginUnload),
		"plugin_id": []byte(pluginID),
	}
}

func checkPluginStatus(kv map[string][]byte) error {
	status := string(kv["status"])
	if status == "ok" {
		return nil
	}
	code := string(kv["error"])
	if code == "" {
		code = "unknown_error"
	}
	return &PluginError{
		Code:    code,
		Detail:  string(kv["error_detail"]),
		Runtime: string(kv["runtime"]),
	}
}

// DecodePluginLoadKV parses a connector response to op=plugin_load.
func DecodePluginLoadKV(kv map[string][]byte) (*PluginLoadResponse, error) {
	if err := checkPluginStatus(kv); err != nil {
		return nil, err
	}
	resp := &PluginLoadResponse{
		Runtime:       string(kv["runtime"]),
		PluginID:      string(kv["plugin_id"]),
		PluginVer:     string(kv["plugin_ver"]),
		AlreadyLoaded: string(kv["already_loaded"]) == "1",
	}
	if evicted := strings.TrimSpace(string(kv["evicted"])); evicted != "" {
		resp.Evicted = strings.Split(evicted, ",")
	}
	return resp, nil
}

// DecodePluginExecKV parses a connector response to op=plugin_exec.
func DecodePluginExecKV(kv map[string][]byte) (*PluginExecResponse, error) {
	if err := checkPluginStatus(kv); err != nil {
		return nil, err
	}
	dur, _ := strconv.ParseInt(string(kv["duration_ms"]), 10, 64)
	resultMap := map[string][]byte{}
	if rawRes := kv["result"]; len(rawRes) > 0 {
		var err error
		resultMap, err = DecodeKV(rawRes)
		if err != nil {
			return nil, fmt.Errorf("nnep: decode plugin result kv: %w", err)
		}
	}
	return &PluginExecResponse{
		Runtime:    string(kv["runtime"]),
		PluginID:   string(kv["plugin_id"]),
		PluginVer:  string(kv["plugin_ver"]),
		CacheHit:   string(kv["cache_hit"]) == "1",
		DurationMS: dur,
		Result:     resultMap,
	}, nil
}

// DecodePluginListKV parses a connector response to op=plugin_list.
func DecodePluginListKV(kv map[string][]byte) (*PluginListResponse, error) {
	if err := checkPluginStatus(kv); err != nil {
		return nil, err
	}
	count, _ := strconv.Atoi(string(kv["cache_count"]))
	capVal, _ := strconv.Atoi(string(kv["cache_cap"]))
	bytesUsed, _ := strconv.ParseInt(string(kv["cache_bytes"]), 10, 64)
	maxBytes, _ := strconv.ParseInt(string(kv["cache_max_bytes"]), 10, 64)
	maxPayload, _ := strconv.ParseInt(string(kv["max_payload_bytes"]), 10, 64)

	var plugins []CachedPluginInfo
	rawLines := strings.TrimSpace(string(kv["plugins"]))
	if rawLines != "" {
		for _, line := range strings.Split(rawLines, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			parts := strings.Split(line, "\t")
			if len(parts) < 5 {
				return nil, fmt.Errorf("nnep: malformed plugin_list TSV row: %q", line)
			}
			sz, _ := strconv.ParseInt(parts[2], 10, 64)
			hits, _ := strconv.ParseInt(parts[3], 10, 64)
			if _, err := hex.DecodeString(parts[4]); err != nil {
				return nil, fmt.Errorf("nnep: invalid plugin_list sha256 hex %q: %w", parts[4], err)
			}
			plugins = append(plugins, CachedPluginInfo{
				PluginID:  parts[0],
				PluginVer: parts[1],
				SizeBytes: sz,
				Hits:      hits,
				SHA256Hex: parts[4],
			})
		}
	}
	return &PluginListResponse{
		Runtime:         string(kv["runtime"]),
		CacheMode:       string(kv["cache_mode"]),
		CacheCount:      count,
		CacheCap:        capVal,
		CacheBytes:      bytesUsed,
		CacheMaxBytes:   maxBytes,
		MaxPayloadBytes: maxPayload,
		Plugins:         plugins,
	}, nil
}

// DecodePluginUnloadKV parses a connector response to op=plugin_unload.
func DecodePluginUnloadKV(kv map[string][]byte) (*PluginUnloadResponse, error) {
	if err := checkPluginStatus(kv); err != nil {
		return nil, err
	}
	unloaded, _ := strconv.Atoi(string(kv["unloaded"]))
	return &PluginUnloadResponse{
		Runtime:  string(kv["runtime"]),
		Unloaded: unloaded,
	}, nil
}

// FrameTransport exchanges a single request NNEP wire frame for a response wire frame.
type FrameTransport interface {
	RoundTrip(reqWire []byte) ([]byte, error)
}

// ContextFrameTransport extends FrameTransport with per-call cancellation and deadline propagation.
type ContextFrameTransport interface {
	FrameTransport
	RoundTripContext(ctx context.Context, reqWire []byte) ([]byte, error)
}

// FrameTransportFunc adapts a function to FrameTransport.
type FrameTransportFunc func(reqWire []byte) ([]byte, error)

func (f FrameTransportFunc) RoundTrip(reqWire []byte) ([]byte, error) { return f(reqWire) }

// ContextFrameTransportFunc adapts a context-aware function to ContextFrameTransport.
type ContextFrameTransportFunc func(ctx context.Context, reqWire []byte) ([]byte, error)

func (f ContextFrameTransportFunc) RoundTrip(reqWire []byte) ([]byte, error) {
	return f(context.Background(), reqWire)
}

func (f ContextFrameTransportFunc) RoundTripContext(ctx context.Context, reqWire []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return f(ctx, reqWire)
}

func roundTripWithContext(ctx context.Context, tr FrameTransport, reqWire []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ctr, ok := tr.(ContextFrameTransport); ok {
		return ctr.RoundTripContext(ctx, reqWire)
	}
	return tr.RoundTrip(reqWire)
}

// PluginStateDelta describes cache-state mutations learned by a PluginClient during its lifetime.
type PluginStateDelta struct {
	ModeUpdated bool
	CacheMode   string
	ReplacedAll bool
	StagedSet   map[string]string
	StagedDel   map[string]struct{}
}

func (d PluginStateDelta) HasChanges() bool {
	return d.ModeUpdated || d.ReplacedAll || len(d.StagedSet) > 0 || len(d.StagedDel) > 0
}

// PluginClient orchestrates adaptive Staging / Stageless plugin invocations over NNEP/1.0.
type PluginClient struct {
	keys      DerivedKeys
	transport FrameTransport
	mu        sync.Mutex
	cacheMode string
	staged    map[string]string // plugin_id -> plugin_ver
	delta     PluginStateDelta
}

// NewPluginClient creates a control-plane plugin client for a single endpoint.
func NewPluginClient(keys DerivedKeys, transport FrameTransport) *PluginClient {
	return &PluginClient{
		keys:      keys,
		transport: transport,
		staged:    make(map[string]string),
	}
}

func (c *PluginClient) recordSetModeLocked(mode string) {
	c.cacheMode = mode
	c.delta.ModeUpdated = true
	c.delta.CacheMode = mode
}

func (c *PluginClient) recordSetStagedLocked(pluginID, pluginVer string) {
	c.staged[pluginID] = pluginVer
	if c.delta.StagedSet == nil {
		c.delta.StagedSet = make(map[string]string)
	}
	c.delta.StagedSet[pluginID] = pluginVer
	delete(c.delta.StagedDel, pluginID)
}

func (c *PluginClient) recordDeleteStagedLocked(pluginID string) {
	delete(c.staged, pluginID)
	delete(c.delta.StagedSet, pluginID)
	if !c.delta.ReplacedAll {
		if c.delta.StagedDel == nil {
			c.delta.StagedDel = make(map[string]struct{})
		}
		c.delta.StagedDel[pluginID] = struct{}{}
	}
}

func (c *PluginClient) recordReplaceStagedLocked(next map[string]string) {
	c.staged = next
	c.delta.ReplacedAll = true
	c.delta.StagedDel = nil
	c.delta.StagedSet = make(map[string]string, len(next))
	for k, v := range next {
		c.delta.StagedSet[k] = v
	}
}

// ExportDelta returns a copy of state mutations learned after RestoreState so callers can merge concurrently.
func (c *PluginClient) ExportDelta() PluginStateDelta {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := PluginStateDelta{
		ModeUpdated: c.delta.ModeUpdated,
		CacheMode:   c.delta.CacheMode,
		ReplacedAll: c.delta.ReplacedAll,
	}
	if len(c.delta.StagedSet) > 0 {
		out.StagedSet = make(map[string]string, len(c.delta.StagedSet))
		for k, v := range c.delta.StagedSet {
			out.StagedSet[k] = v
		}
	}
	if len(c.delta.StagedDel) > 0 {
		out.StagedDel = make(map[string]struct{}, len(c.delta.StagedDel))
		for k := range c.delta.StagedDel {
			out.StagedDel[k] = struct{}{}
		}
	}
	return out
}

// CacheMode returns the last observed connector cache_mode (empty if unknown).
func (c *PluginClient) CacheMode() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cacheMode
}

// ExportState returns a snapshot copy of learned cacheMode and staged plugins for cross-request reuse.
func (c *PluginClient) ExportState() (string, map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make(map[string]string, len(c.staged))
	for k, v := range c.staged {
		cp[k] = v
	}
	return c.cacheMode, cp
}

// RestoreState initializes cacheMode and staged plugins from a previous session.
func (c *PluginClient) RestoreState(cacheMode string, staged map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cacheMode = cacheMode
	c.staged = make(map[string]string, len(staged))
	for k, v := range staged {
		c.staged[k] = v
	}
	c.delta = PluginStateDelta{}
}

func (c *PluginClient) call(ctx context.Context, kv map[string][]byte, nowUnix uint32) (map[string][]byte, error) {
	wire, err := PackFrame(c.keys, false, kv, nowUnix, nil)
	if err != nil {
		return nil, err
	}
	respWire, err := roundTripWithContext(ctx, c.transport, wire)
	if err != nil {
		return nil, err
	}
	if len(respWire) == 0 {
		return nil, errors.New("nnep: endpoint silently rejected frame (pass-through)")
	}
	_, respKV, err := UnpackFrame(c.keys, true, respWire, nowUnix)
	if err != nil {
		return nil, err
	}
	return respKV, nil
}

// ListPlugins queries plugin_list and synchronizes local cache state.
func (c *PluginClient) ListPlugins(nowUnix uint32) (*PluginListResponse, error) {
	return c.ListPluginsContext(context.Background(), nowUnix)
}

// ListPluginsContext queries plugin_list with per-call context cancellation and synchronizes local cache state.
func (c *PluginClient) ListPluginsContext(ctx context.Context, nowUnix uint32) (*PluginListResponse, error) {
	kv, err := c.call(ctx, EncodePluginListKV(), nowUnix)
	if err != nil {
		return nil, err
	}
	resp, err := DecodePluginListKV(kv)
	if err != nil {
		return nil, err
	}
	nextStaged := make(map[string]string, len(resp.Plugins))
	for _, p := range resp.Plugins {
		nextStaged[p.PluginID] = p.PluginVer
	}
	c.mu.Lock()
	c.recordSetModeLocked(resp.CacheMode)
	c.recordReplaceStagedLocked(nextStaged)
	c.mu.Unlock()
	return resp, nil
}

// LoadPlugin explicitly stages a plugin on the endpoint.
func (c *PluginClient) LoadPlugin(req PluginLoadRequest, nowUnix uint32) (*PluginLoadResponse, error) {
	return c.LoadPluginContext(context.Background(), req, nowUnix)
}

// LoadPluginContext explicitly stages a plugin on the endpoint with per-call context cancellation.
func (c *PluginClient) LoadPluginContext(ctx context.Context, req PluginLoadRequest, nowUnix uint32) (*PluginLoadResponse, error) {
	kv, err := c.call(ctx, EncodePluginLoadKV(req), nowUnix)
	if err != nil {
		return nil, err
	}
	resp, err := DecodePluginLoadKV(kv)
	if err != nil {
		var pe *PluginError
		if errors.As(err, &pe) && pe.Code == ErrCodeCacheUnsupported {
			c.mu.Lock()
			c.recordSetModeLocked(CacheModeEphemeral)
			c.mu.Unlock()
		}
		return nil, err
	}
	c.mu.Lock()
	c.recordSetStagedLocked(req.PluginID, req.PluginVer)
	for _, ev := range resp.Evicted {
		c.recordDeleteStagedLocked(ev)
	}
	c.mu.Unlock()
	return resp, nil
}

// UnloadPlugin evicts pluginID (or "*") from the endpoint.
func (c *PluginClient) UnloadPlugin(pluginID string, nowUnix uint32) (*PluginUnloadResponse, error) {
	return c.UnloadPluginContext(context.Background(), pluginID, nowUnix)
}

// UnloadPluginContext evicts pluginID (or "*") from the endpoint with per-call context cancellation.
func (c *PluginClient) UnloadPluginContext(ctx context.Context, pluginID string, nowUnix uint32) (*PluginUnloadResponse, error) {
	kv, err := c.call(ctx, EncodePluginUnloadKV(pluginID), nowUnix)
	if err != nil {
		return nil, err
	}
	resp, err := DecodePluginUnloadKV(kv)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if pluginID == "*" {
		c.recordReplaceStagedLocked(make(map[string]string))
	} else {
		c.recordDeleteStagedLocked(pluginID)
	}
	c.mu.Unlock()
	return resp, nil
}

// InvokePlugin executes a plugin using adaptive Staging/Stageless selection:
//  1. On ephemeral endpoints, executes Stageless in 1 RTT.
//  2. If (pluginID, pluginVer) is believed staged, executes by ID without re-uploading payload;
//     on plugin_not_found / plugin_version_mismatch (restart, eviction, cold LB node),
//     transparently falls back to 1-RTT load-and-exec.
//  3. On cold cache, executes 1-RTT load-and-exec (cache=1); if cache_unsupported is returned,
//     records cacheMode=ephemeral and falls back to Stageless.
func (c *PluginClient) InvokePlugin(req PluginExecRequest, nowUnix uint32) (*PluginExecResponse, error) {
	return c.InvokePluginContext(context.Background(), req, nowUnix)
}

// InvokePluginContext executes a plugin with per-call context cancellation using adaptive Staging/Stageless selection.
func (c *PluginClient) InvokePluginContext(ctx context.Context, req PluginExecRequest, nowUnix uint32) (*PluginExecResponse, error) {
	c.mu.Lock()
	isEphemeral := c.cacheMode == CacheModeEphemeral
	believedStaged := req.PluginID != "" && req.PluginVer != "" && c.staged[req.PluginID] == req.PluginVer
	c.mu.Unlock()

	// 1. Ephemeral mode -> direct Stageless
	if isEphemeral {
		stageless := req
		stageless.Cache = false
		kv, err := EncodePluginExecKV(stageless)
		if err != nil {
			return nil, err
		}
		respKV, err := c.call(ctx, kv, nowUnix)
		if err != nil {
			return nil, err
		}
		return DecodePluginExecKV(respKV)
	}

	// 2. Believed staged -> zero-payload Staging exec
	if believedStaged {
		cachedReq := req
		cachedReq.Payload = nil
		cachedReq.SHA256 = nil
		cachedReq.Cache = false
		kv, err := EncodePluginExecKV(cachedReq)
		if err != nil {
			return nil, err
		}
		respKV, err := c.call(ctx, kv, nowUnix)
		if err != nil {
			return nil, err
		}
		resp, err := DecodePluginExecKV(respKV)
		if err == nil {
			return resp, nil
		}
		var pe *PluginError
		if !errors.As(err, &pe) || (pe.Code != ErrCodePluginNotFound && pe.Code != ErrCodePluginVersionMismatch) || len(req.Payload) == 0 {
			return nil, err
		}
		c.mu.Lock()
		c.recordDeleteStagedLocked(req.PluginID)
		c.mu.Unlock()
		// Fall through to 1-RTT load-and-exec
	}

	// 3. Cold cache with payload -> 1-RTT load-and-exec (or Stageless if no pluginID/ver)
	execReq := req
	if len(req.Payload) > 0 && req.PluginID != "" && req.PluginVer != "" {
		execReq.Cache = true
	}
	kv, err := EncodePluginExecKV(execReq)
	if err != nil {
		return nil, err
	}
	respKV, err := c.call(ctx, kv, nowUnix)
	if err != nil {
		return nil, err
	}
	resp, err := DecodePluginExecKV(respKV)
	if err == nil {
		if execReq.Cache && req.PluginID != "" && req.PluginVer != "" {
			c.mu.Lock()
			c.recordSetStagedLocked(req.PluginID, req.PluginVer)
			c.mu.Unlock()
		}
		return resp, nil
	}
	var pe *PluginError
	if errors.As(err, &pe) && pe.Code == ErrCodeCacheUnsupported && len(req.Payload) > 0 {
		c.mu.Lock()
		c.recordSetModeLocked(CacheModeEphemeral)
		c.recordDeleteStagedLocked(req.PluginID)
		c.mu.Unlock()
		stageless := req
		stageless.Cache = false
		skv, err := EncodePluginExecKV(stageless)
		if err != nil {
			return nil, err
		}
		sRespKV, err := c.call(ctx, skv, nowUnix)
		if err != nil {
			return nil, err
		}
		return DecodePluginExecKV(sRespKV)
	}
	return nil, err
}
