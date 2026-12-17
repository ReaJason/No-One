package session

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
)

const (
	ErrCodeCapabilityUnsupported = "capability_unsupported"
	ErrCodePluginNotStaged       = "plugin_not_staged"
	ErrCodeSiteRevoked           = "site_revoked"
	ErrCodeStreamUnsupported     = "stream_unsupported"
	ErrCodeStreamNotUpgraded     = "stream_not_upgraded"
)

type SessionError struct {
	Code    string
	Message string
	Err     error
}

func (e *SessionError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("session %s", e.Code)
	}
	return fmt.Sprintf("session %s: %s", e.Code, e.Message)
}

func (e *SessionError) Unwrap() error {
	return e.Err
}

type PluginExecRequest struct {
	PluginID             string
	PluginVer            string
	Payload              []byte
	SHA256               []byte
	Entry                string
	Args                 map[string]any
	TimeoutMS            uint32
	RequiredCapabilities []string
	ForceInline          bool
	ForceUnary           bool
}

type PluginExecResponse struct {
	OK             bool
	Data           map[string]any
	Runtime        string
	PluginID       string
	PluginVer      string
	CacheHit       bool
	DurationMS     int64
	ErrorCode      string
	ErrorMessage   string
	BootInstanceID string
	EndpointID     [envelope.EndpointIDSize]byte
}

type PluginLoadRequest struct {
	PluginID  string
	PluginVer string
	Payload   []byte
	SHA256    []byte
	Entry     string
}

type PluginLoadResponse struct {
	Runtime       string
	PluginID      string
	PluginVer     string
	AlreadyLoaded bool
	Evicted       []string
}

type CachedPluginInfo struct {
	PluginID  string
	PluginVer string
	SizeBytes int64
	Hits      int64
	SHA256Hex string
}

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

type PluginUnloadResponse struct {
	Runtime  string
	Unloaded int
}

func (s *endpointSession) CallAPI(ctx context.Context, method string, args map[string]any) (map[string]any, error) {
	if s.isRevoked() {
		return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errors.New("session: api method is required")
	}
	reqMap := map[string]any{
		"op":     "api.call",
		"method": method,
		"args":   args,
	}
	respHdr, respMap, err := s.unaryRPC(ctx, reqMap)
	if err != nil {
		return nil, err
	}
	if bootID, ok := ntlv.GetString(respMap, "boot_instance_id"); ok {
		s.observeEndpoint(respHdr.EndpointID, bootID, s.mgr.nowFunc())
	}
	if status, _ := ntlv.GetString(respMap, "status"); status == "error" || (respHdr.Flags&envelope.FlagError) != 0 {
		code, _ := ntlv.GetString(respMap, "error_code")
		if code == "" {
			code = "api_error"
		}
		msg, _ := ntlv.GetString(respMap, "error")
		return nil, &SessionError{Code: code, Message: msg}
	}
	if data, ok := ntlv.GetMap(respMap, "data"); ok {
		return data, nil
	}
	return respMap, nil
}

func (s *endpointSession) InvokePlugin(ctx context.Context, req PluginExecRequest) (*PluginExecResponse, error) {
	if s.isRevoked() {
		return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	if strings.TrimSpace(req.PluginID) == "" || strings.TrimSpace(req.PluginVer) == "" {
		return nil, errors.New("session: plugin_id and plugin_ver are required")
	}

	caps, err := s.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	for _, needed := range req.RequiredCapabilities {
		if !caps.HasCapability(needed) {
			return nil, &SessionError{
				Code:    ErrCodeCapabilityUnsupported,
				Message: fmt.Sprintf("endpoint does not support required capability %q", needed),
			}
		}
	}

	canCache := !req.ForceInline && (caps.Capabilities.MemoryResident ||
		caps.Capabilities.LocalCacheStore == handshake.CacheAPCu ||
		caps.Capabilities.LocalCacheStore == handshake.CacheAPC)

	lastEP := s.EndpointID()
	useCached := canCache && s.instances.IsPluginStaged(lastEP, req.PluginID, req.PluginVer)

	// Attempt 1: send without payload if believed staged; otherwise 1-RTT Stage+Exec or Inline.
	resp, err := s.execPluginOnce(ctx, req, canCache, useCached)
	if err != nil {
		return nil, err
	}
	if !resp.OK && useCached && len(req.Payload) > 0 &&
		(resp.ErrorCode == ErrCodePluginNotStaged || resp.ErrorCode == "plugin_not_found" || resp.ErrorCode == "plugin_version_mismatch") {
		// Another worker behind a load balancer or an evicted cache missed the plugin; stage+exec in 1 RTT.
		s.instances.ClearPlugin(resp.EndpointID, req.PluginID)
		return s.execPluginOnce(ctx, req, canCache, false)
	}
	return resp, nil
}

func (s *endpointSession) execPluginOnce(ctx context.Context, req PluginExecRequest, canCache, omitPayload bool) (*PluginExecResponse, error) {
	var flags uint8
	reqMap := map[string]any{
		"op":         "plugin_exec",
		"plugin_id":  req.PluginID,
		"plugin_ver": req.PluginVer,
		"args":       req.Args,
	}
	if !canCache {
		flags |= envelope.FlagInlinePayload
		reqMap["cache"] = false
	} else if !omitPayload {
		reqMap["cache"] = true
	}
	if !omitPayload && len(req.Payload) > 0 {
		reqMap["payload"] = req.Payload
	}
	if len(req.SHA256) > 0 {
		reqMap["sha256"] = req.SHA256
	}
	if req.Entry != "" {
		reqMap["entry"] = req.Entry
	}
	if req.TimeoutMS > 0 {
		reqMap["timeout_ms"] = int64(req.TimeoutMS)
	}

	respHdr, respMap, err := s.unaryRPCWithCarrier(ctx, envelope.ModeUnaryRPC, flags, reqMap, req.ForceUnary && s.unary != nil)
	if err != nil {
		return nil, err
	}

	bootID, _ := ntlv.GetString(respMap, "boot_instance_id")
	now := s.mgr.nowFunc()
	s.observeEndpoint(respHdr.EndpointID, bootID, now)

	status, _ := ntlv.GetString(respMap, "status")
	isErr := status == "error" || (respHdr.Flags&envelope.FlagError) != 0
	if isErr {
		code, _ := ntlv.GetString(respMap, "error_code")
		msg, _ := ntlv.GetString(respMap, "error_detail")
		if msg == "" {
			msg, _ = ntlv.GetString(respMap, "error")
		}
		return &PluginExecResponse{
			OK:             false,
			Runtime:        stringField(respMap, "runtime"),
			PluginID:       req.PluginID,
			PluginVer:      req.PluginVer,
			ErrorCode:      code,
			ErrorMessage:   msg,
			BootInstanceID: bootID,
			EndpointID:     respHdr.EndpointID,
		}, nil
	}

	if canCache {
		s.instances.MarkPluginStaged(respHdr.EndpointID, req.PluginID, req.PluginVer, now)
	}

	data, ok := ntlv.GetMap(respMap, "data")
	if !ok {
		data = respMap
	}
	return &PluginExecResponse{
		OK:             true,
		Data:           data,
		Runtime:        stringField(respMap, "runtime"),
		PluginID:       stringField(respMap, "plugin_id"),
		PluginVer:      stringField(respMap, "plugin_ver"),
		CacheHit:       omitPayload && boolField(respMap, "cache_hit"),
		DurationMS:     intField(respMap, "duration_ms"),
		BootInstanceID: bootID,
		EndpointID:     respHdr.EndpointID,
	}, nil
}

func (s *endpointSession) PluginLoad(ctx context.Context, req PluginLoadRequest) (*PluginLoadResponse, error) {
	if s.isRevoked() {
		return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	if !caps.Capabilities.MemoryResident && caps.Capabilities.LocalCacheStore != handshake.CacheAPCu && caps.Capabilities.LocalCacheStore != handshake.CacheAPC {
		return nil, &SessionError{Code: "cache_unsupported", Message: "endpoint does not support persistent plugin staging"}
	}
	reqMap := map[string]any{
		"op":         "plugin_load",
		"plugin_id":  req.PluginID,
		"plugin_ver": req.PluginVer,
		"payload":    req.Payload,
	}
	if len(req.SHA256) > 0 {
		reqMap["sha256"] = req.SHA256
	}
	if req.Entry != "" {
		reqMap["entry"] = req.Entry
	}
	respHdr, respMap, err := s.unaryRPC(ctx, reqMap)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(respHdr, respMap); err != nil {
		return nil, err
	}
	now := s.mgr.nowFunc()
	s.observeEndpoint(respHdr.EndpointID, stringField(respMap, "boot_instance_id"), now)
	s.instances.MarkPluginStaged(respHdr.EndpointID, req.PluginID, req.PluginVer, now)
	return &PluginLoadResponse{
		Runtime:       stringField(respMap, "runtime"),
		PluginID:      stringField(respMap, "plugin_id"),
		PluginVer:     stringField(respMap, "plugin_ver"),
		AlreadyLoaded: boolField(respMap, "already_loaded"),
		Evicted:       stringSliceField(respMap, "evicted"),
	}, nil
}

func (s *endpointSession) PluginList(ctx context.Context) (*PluginListResponse, error) {
	if s.isRevoked() {
		return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	respHdr, respMap, err := s.unaryRPC(ctx, map[string]any{"op": "plugin_list"})
	if err != nil {
		return nil, err
	}
	if err := checkResponse(respHdr, respMap); err != nil {
		return nil, err
	}
	rawPlugins := respMap["plugins"]
	if details, ok := respMap["plugin_details"]; ok && details != nil {
		rawPlugins = details
	}
	plugins, err := decodeCachedPlugins(rawPlugins)
	if err != nil {
		return nil, err
	}
	s.observeEndpoint(respHdr.EndpointID, stringField(respMap, "boot_instance_id"), s.mgr.nowFunc())
	cacheCount := int(intField(respMap, "cache_count"))
	if _, ok := respMap["cache_count"]; !ok {
		cacheCount = len(plugins)
	}
	cacheCap := int(intField(respMap, "cache_cap"))
	cacheMaxBytes := intField(respMap, "cache_max_bytes")
	maxPayloadBytes := intField(respMap, "max_payload_bytes")
	s.mu.Lock()
	caps := s.caps.Clone()
	s.mu.Unlock()
	if caps != nil {
		if cacheCap == 0 && caps.Limits.MaxCachedPlugins > 0 {
			cacheCap = caps.Limits.MaxCachedPlugins
		}
		if cacheMaxBytes == 0 && caps.Limits.MaxCacheBytes > 0 {
			cacheMaxBytes = int64(caps.Limits.MaxCacheBytes)
		}
		if maxPayloadBytes == 0 && caps.Limits.MaxPayloadBytes > 0 {
			maxPayloadBytes = int64(caps.Limits.MaxPayloadBytes)
		}
	}
	return &PluginListResponse{
		Runtime:         stringField(respMap, "runtime"),
		CacheMode:       stringField(respMap, "cache_mode"),
		CacheCount:      cacheCount,
		CacheCap:        cacheCap,
		CacheBytes:      intField(respMap, "cache_bytes"),
		CacheMaxBytes:   cacheMaxBytes,
		MaxPayloadBytes: maxPayloadBytes,
		Plugins:         plugins,
	}, nil
}

func (s *endpointSession) PluginUnload(ctx context.Context, pluginID string) (*PluginUnloadResponse, error) {
	if s.isRevoked() {
		return nil, &SessionError{Code: ErrCodeSiteRevoked, Message: "site has been revoked"}
	}
	respHdr, respMap, err := s.unaryRPC(ctx, map[string]any{
		"op":        "plugin_unload",
		"plugin_id": pluginID,
	})
	if err != nil {
		return nil, err
	}
	if err := checkResponse(respHdr, respMap); err != nil {
		return nil, err
	}
	s.instances.ClearPlugin(respHdr.EndpointID, pluginID)
	return &PluginUnloadResponse{Runtime: stringField(respMap, "runtime"), Unloaded: int(intField(respMap, "unloaded"))}, nil
}

func checkResponse(hdr envelope.Header, resp map[string]any) error {
	status, _ := ntlv.GetString(resp, "status")
	if status != "error" && hdr.Flags&envelope.FlagError == 0 {
		return nil
	}
	code, _ := ntlv.GetString(resp, "error_code")
	if code == "" {
		code = "plugin_error"
	}
	message, _ := ntlv.GetString(resp, "error_detail")
	if message == "" {
		message, _ = ntlv.GetString(resp, "error")
	}
	return &SessionError{Code: code, Message: message}
}

func stringField(m map[string]any, key string) string {
	value, _ := ntlv.GetString(m, key)
	return value
}

func boolField(m map[string]any, key string) bool {
	value, ok := ntlv.GetBool(m, key)
	if ok {
		return value
	}
	text := stringField(m, key)
	return text == "1" || text == "true"
}

func intField(m map[string]any, key string) int64 {
	value, ok := ntlv.GetInt64(m, key)
	if ok {
		return value
	}
	value, _ = strconv.ParseInt(stringField(m, key), 10, 64)
	return value
}

func stringSliceField(m map[string]any, key string) []string {
	if list, ok := ntlv.GetStringSlice(m, key); ok {
		return list
	}
	text := strings.TrimSpace(stringField(m, key))
	if text == "" {
		return nil
	}
	return strings.Split(text, ",")
}

func decodeCachedPlugins(value any) ([]CachedPluginInfo, error) {
	switch items := value.(type) {
	case []any:
		out := make([]CachedPluginInfo, 0, len(items))
		for _, item := range items {
			entry, ok := item.(map[string]any)
			if !ok {
				if idVer, ok := item.(string); ok {
					id, ver, found := strings.Cut(idVer, "@")
					if !found {
						return nil, errors.New("session: malformed plugin list entry")
					}
					out = append(out, CachedPluginInfo{PluginID: id, PluginVer: ver})
					continue
				}
				return nil, errors.New("session: malformed plugin list entry")
			}
			sizeBytes := intField(entry, "size_bytes")
			if sizeBytes == 0 {
				sizeBytes = intField(entry, "size")
			}
			out = append(out, CachedPluginInfo{
				PluginID:  stringField(entry, "plugin_id"),
				PluginVer: stringField(entry, "plugin_ver"),
				SizeBytes: sizeBytes,
				Hits:      intField(entry, "hits"),
				SHA256Hex: stringField(entry, "sha256"),
			})
		}
		return out, nil
	case []byte:
		return decodeLegacyPluginList(string(items))
	case string:
		return decodeLegacyPluginList(items)
	default:
		return nil, errors.New("session: malformed plugin list")
	}
}

func decodeLegacyPluginList(raw string) ([]CachedPluginInfo, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []CachedPluginInfo
	for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) != 5 {
			return nil, errors.New("session: malformed legacy plugin list")
		}
		size, sizeErr := strconv.ParseInt(parts[2], 10, 64)
		hits, hitsErr := strconv.ParseInt(parts[3], 10, 64)
		if sizeErr != nil || hitsErr != nil {
			return nil, errors.New("session: malformed legacy plugin counters")
		}
		out = append(out, CachedPluginInfo{PluginID: parts[0], PluginVer: parts[1], SizeBytes: size, Hits: hits, SHA256Hex: parts[4]})
	}
	return out, nil
}
