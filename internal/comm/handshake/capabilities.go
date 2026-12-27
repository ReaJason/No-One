package handshake

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

type TransportMode string

const (
	TransportWebSocket  TransportMode = "websocket"
	TransportGRPC       TransportMode = "grpc_stream"
	TransportHTTPDuplex TransportMode = "http_duplex"
	TransportUnaryHTTP  TransportMode = "unary_http"
)

const (
	CacheCollectibleLoader = "collectible_loader"
	CacheCollectibleALC    = "collectible_alc"
	CacheAppDomainMem      = "appdomain_mem"
	CacheVMContext         = "vm_context"
	CacheProcessMem        = "process_mem"
	CacheAPCu              = "apcu"
	CacheAPC               = "apc"
	CacheNone              = "none"
)

const (
	RuntimeTierController uint8 = 0
	RuntimeTierJava5      uint8 = 1
	RuntimeTierJava8      uint8 = 2
	RuntimeTierJava11Plus uint8 = 3
	RuntimeTierNet35      uint8 = 4
	RuntimeTierNet45      uint8 = 5
	RuntimeTierNet8       uint8 = 6
	RuntimeTierNode16     uint8 = 7
)

type RuntimeInfo struct {
	Language    string `json:"language"`
	Version     string `json:"version"`
	Container   string `json:"container"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	WorkDir     string `json:"work_dir"`
	PathSep     string `json:"path_sep"`
	WorkerModel string `json:"worker_model"`
	Reactive    bool   `json:"reactive"`
}

type Capabilities struct {
	MemoryResident   bool    `json:"memory_resident"`
	LocalCacheStore  string  `json:"local_cache_store"`
	WebSocketUpgrade bool    `json:"websocket_upgrade"`
	HTTP2Trailers    bool    `json:"http2_trailers"`
	ChunkedStreaming bool    `json:"chunked_streaming"`
	ReverseOutbound  bool    `json:"reverse_outbound"`
	StreamStaged     bool    `json:"stream_staged"`
	HostTrack        string  `json:"host_track"`
	RuntimeTier      uint8   `json:"runtime_tier,omitempty"`
	RuntimeFlags     uint32  `json:"runtime_flags,omitempty"`
	TunnelSupported  bool    `json:"tunnel_supported,omitempty"`
	GzipSupported    bool    `json:"gzip_supported,omitempty"`
	CipherSuites     []uint8 `json:"cipher_suites,omitempty"`
	HostCtx          bool    `json:"host_ctx,omitempty"`
	BlobStage        bool    `json:"blob_stage,omitempty"`
	PluginPin        bool    `json:"plugin_pin,omitempty"`
	HostID           string  `json:"host_id,omitempty"`
}

type Limits struct {
	MaxPayloadBytes  int `json:"max_payload_bytes"`
	MaxCacheBytes    int `json:"max_cache_bytes"`
	MaxCachedPlugins int `json:"max_cached_plugins"`
}

type EndpointCapabilities struct {
	Status         string       `json:"status"`
	BootInstanceID string       `json:"boot_instance_id"`
	Runtime        RuntimeInfo  `json:"runtime"`
	Capabilities   Capabilities `json:"capabilities"`
	Limits         Limits       `json:"limits"`
	CachedPlugins  []string     `json:"cached_plugins"`
	BuiltinAPIs    []string     `json:"builtin_apis"`
}

func (ec *EndpointCapabilities) Clone() *EndpointCapabilities {
	if ec == nil {
		return nil
	}
	cp := *ec
	if ec.Capabilities.CipherSuites != nil {
		cp.Capabilities.CipherSuites = append([]uint8(nil), ec.Capabilities.CipherSuites...)
	}
	if ec.CachedPlugins != nil {
		cp.CachedPlugins = append([]string(nil), ec.CachedPlugins...)
	}
	if ec.BuiltinAPIs != nil {
		cp.BuiltinAPIs = append([]string(nil), ec.BuiltinAPIs...)
	}
	return &cp
}

func EncodeRequest() ([]byte, error) {
	return ntlv.EncodeMap(map[string]any{
		"ver": int32(envelope.ProtocolVer),
	})
}

func DecodeRequest(raw []byte) (int32, error) {
	m, err := ntlv.DecodeMap(raw)
	if err != nil {
		return 0, err
	}
	ver, ok := ntlv.GetInt32(m, "ver")
	if !ok {
		return 0, errors.New("handshake: missing protocol version")
	}
	return ver, nil
}

func EncodeResponseMap(ec *EndpointCapabilities) (map[string]any, error) {
	if ec == nil {
		return nil, errors.New("handshake: nil capabilities")
	}
	status := ec.Status
	if status == "" {
		status = "ok"
	}
	capsMap := map[string]any{
		"memory_resident":   ec.Capabilities.MemoryResident,
		"local_cache_store": ec.Capabilities.LocalCacheStore,
		"websocket_upgrade": ec.Capabilities.WebSocketUpgrade,
		"http2_trailers":    ec.Capabilities.HTTP2Trailers,
		"chunked_streaming": ec.Capabilities.ChunkedStreaming,
		"reverse_outbound":  ec.Capabilities.ReverseOutbound,
		"stream_staged":     ec.Capabilities.StreamStaged,
		"host_track":        ec.Capabilities.HostTrack,
	}
	if ec.Capabilities.RuntimeTier != 0 {
		capsMap["runtime_tier"] = int32(ec.Capabilities.RuntimeTier)
	}
	if ec.Capabilities.RuntimeFlags != 0 {
		capsMap["runtime_flags"] = int64(ec.Capabilities.RuntimeFlags)
	}
	if ec.Capabilities.TunnelSupported {
		capsMap["tunnel_supported"] = true
	}
	if ec.Capabilities.GzipSupported {
		capsMap["gzip_supported"] = true
	}
	if len(ec.Capabilities.CipherSuites) > 0 {
		capsMap["cipher_suites"] = ec.Capabilities.CipherSuites
	}
	if ec.Capabilities.HostCtx {
		capsMap["host_ctx"] = true
	}
	if ec.Capabilities.BlobStage {
		capsMap["blob_stage"] = true
	}
	if ec.Capabilities.PluginPin {
		capsMap["plugin_pin"] = true
	}
	if ec.Capabilities.HostID != "" {
		capsMap["host_id"] = ec.Capabilities.HostID
	}
	return map[string]any{
		"status":           status,
		"boot_instance_id": ec.BootInstanceID,
		"runtime": map[string]any{
			"language":     ec.Runtime.Language,
			"version":      ec.Runtime.Version,
			"container":    ec.Runtime.Container,
			"os":           ec.Runtime.OS,
			"arch":         ec.Runtime.Arch,
			"work_dir":     ec.Runtime.WorkDir,
			"path_sep":     ec.Runtime.PathSep,
			"worker_model": ec.Runtime.WorkerModel,
			"reactive":     ec.Runtime.Reactive,
		},
		"capabilities": capsMap,
		"limits": map[string]any{
			"max_payload_bytes":  int32(ec.Limits.MaxPayloadBytes),
			"max_cache_bytes":    int32(ec.Limits.MaxCacheBytes),
			"max_cached_plugins": int32(ec.Limits.MaxCachedPlugins),
		},
		"cached_plugins": ec.CachedPlugins,
		"builtin_apis":   ec.BuiltinAPIs,
	}, nil
}

func EncodeResponse(ec *EndpointCapabilities) ([]byte, error) {
	m, err := EncodeResponseMap(ec)
	if err != nil {
		return nil, err
	}
	return ntlv.EncodeMap(m)
}

func DecodeResponse(raw []byte) (*EndpointCapabilities, error) {
	m, err := ntlv.DecodeMap(raw)
	if err != nil {
		return nil, err
	}
	status, _ := ntlv.GetString(m, "status")
	if status != "ok" {
		errMsg, _ := ntlv.GetString(m, "error")
		return nil, fmt.Errorf("handshake failed (status=%q): %s", status, errMsg)
	}

	ec := &EndpointCapabilities{Status: status}
	ec.BootInstanceID, _ = ntlv.GetString(m, "boot_instance_id")

	if rt, ok := ntlv.GetMap(m, "runtime"); ok {
		ec.Runtime.Language, _ = ntlv.GetString(rt, "language")
		ec.Runtime.Version, _ = ntlv.GetString(rt, "version")
		ec.Runtime.Container, _ = ntlv.GetString(rt, "container")
		ec.Runtime.OS, _ = ntlv.GetString(rt, "os")
		ec.Runtime.Arch, _ = ntlv.GetString(rt, "arch")
		ec.Runtime.WorkDir, _ = ntlv.GetString(rt, "work_dir")
		ec.Runtime.PathSep, _ = ntlv.GetString(rt, "path_sep")
		ec.Runtime.WorkerModel, _ = ntlv.GetString(rt, "worker_model")
		ec.Runtime.Reactive, _ = ntlv.GetBool(rt, "reactive")
	}

	if caps, ok := ntlv.GetMap(m, "capabilities"); ok {
		ec.Capabilities.MemoryResident, _ = ntlv.GetBool(caps, "memory_resident")
		ec.Capabilities.LocalCacheStore, _ = ntlv.GetString(caps, "local_cache_store")
		ec.Capabilities.WebSocketUpgrade, _ = ntlv.GetBool(caps, "websocket_upgrade")
		ec.Capabilities.HTTP2Trailers, _ = ntlv.GetBool(caps, "http2_trailers")
		ec.Capabilities.ChunkedStreaming, _ = ntlv.GetBool(caps, "chunked_streaming")
		ec.Capabilities.ReverseOutbound, _ = ntlv.GetBool(caps, "reverse_outbound")
		ec.Capabilities.StreamStaged, _ = ntlv.GetBool(caps, "stream_staged")
		ec.Capabilities.HostTrack, _ = ntlv.GetString(caps, "host_track")
		ec.Capabilities.RuntimeTier = decodeRuntimeTier(caps)
		if v, ok := ntlv.GetInt64(caps, "runtime_flags"); ok && v >= 0 {
			ec.Capabilities.RuntimeFlags = uint32(v)
		}
		ec.Capabilities.TunnelSupported, _ = ntlv.GetBool(caps, "tunnel_supported")
		ec.Capabilities.GzipSupported, _ = ntlv.GetBool(caps, "gzip_supported")
		ec.Capabilities.CipherSuites = decodeCipherSuites(caps)
		ec.Capabilities.HostCtx, _ = ntlv.GetBool(caps, "host_ctx")
		ec.Capabilities.BlobStage, _ = ntlv.GetBool(caps, "blob_stage")
		ec.Capabilities.PluginPin, _ = ntlv.GetBool(caps, "plugin_pin")
		ec.Capabilities.HostID, _ = ntlv.GetString(caps, "host_id")
	}
	if ec.Capabilities.LocalCacheStore == "" {
		ec.Capabilities.LocalCacheStore = CacheNone
	}

	if lim, ok := ntlv.GetMap(m, "limits"); ok {
		if v, ok := ntlv.GetInt64(lim, "max_payload_bytes"); ok {
			ec.Limits.MaxPayloadBytes = int(v)
		}
		if v, ok := ntlv.GetInt64(lim, "max_cache_bytes"); ok {
			ec.Limits.MaxCacheBytes = int(v)
		}
		if v, ok := ntlv.GetInt64(lim, "max_cached_plugins"); ok {
			ec.Limits.MaxCachedPlugins = int(v)
		}
	}

	if cp, ok := ntlv.GetStringSlice(m, "cached_plugins"); ok {
		ec.CachedPlugins = cp
	}
	if apis, ok := ntlv.GetStringSlice(m, "builtin_apis"); ok {
		ec.BuiltinAPIs = apis
	}
	return ec, nil
}

func decodeRuntimeTier(caps map[string]any) uint8 {
	if v, ok := ntlv.GetInt64(caps, "runtime_tier"); ok && v >= 0 && v <= 255 {
		return uint8(v)
	}
	raw, ok := ntlv.GetString(caps, "runtime_tier")
	if !ok {
		return 0
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "java5":
		return RuntimeTierJava5
	case "java8":
		return RuntimeTierJava8
	case "java11", "java11+":
		return RuntimeTierJava11Plus
	case "net35":
		return RuntimeTierNet35
	case "net45":
		return RuntimeTierNet45
	case "net8":
		return RuntimeTierNet8
	case "node16", "node16+":
		return RuntimeTierNode16
	default:
		return 0
	}
}

func decodeCipherSuites(caps map[string]any) []uint8 {
	if suites, ok := ntlv.GetBytes(caps, "cipher_suites"); ok && len(suites) > 0 {
		return append([]uint8(nil), suites...)
	}
	raw, ok := caps["cipher_suites"].([]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make([]uint8, 0, len(raw))
	for _, item := range raw {
		var value int64
		switch v := item.(type) {
		case int32:
			value = int64(v)
		case int64:
			value = v
		case int:
			value = int64(v)
		default:
			return nil
		}
		if value <= 0 || value > 255 {
			return nil
		}
		out = append(out, uint8(value))
	}
	return out
}

// SessionOpenRequest is the initial NNEP/4.0 stateless frame payload for WS/gRPC session setup.
type SessionOpenRequest struct {
	Suites        []envelope.CipherSuite
	ClientSalt    [envelope.SessionSaltSize]byte
	MuxHello      []byte
	PolicyPayload []byte
}

// SessionOpenResponse is the server reply confirming the negotiated suite, server salt, and optional inline MuxHello/PolicyEpoch.
type SessionOpenResponse struct {
	Suite          envelope.CipherSuite
	ServerSalt     [envelope.SessionSaltSize]byte
	MuxHello       []byte
	PolicyEpoch    uint16
	HasPolicyEpoch bool
}

func EncodeSessionOpenRequest(req SessionOpenRequest) ([]byte, error) {
	suites := make([]byte, len(req.Suites))
	for i, s := range req.Suites {
		suites[i] = byte(s)
	}
	m := map[string]any{
		"op":          "session_open",
		"suites":      suites,
		"client_salt": req.ClientSalt[:],
	}
	if len(req.MuxHello) > 0 {
		m["mux_hello"] = append([]byte(nil), req.MuxHello...)
	}
	if len(req.PolicyPayload) > 0 {
		m["policy"] = append([]byte(nil), req.PolicyPayload...)
	}
	return ntlv.EncodeMap(m)
}

func DecodeSessionOpenRequest(raw []byte) (SessionOpenRequest, error) {
	m, err := ntlv.DecodeMap(raw)
	if err != nil {
		return SessionOpenRequest{}, err
	}
	op, _ := ntlv.GetString(m, "op")
	if op != "session_open" {
		return SessionOpenRequest{}, fmt.Errorf("handshake: expected op=session_open, got %q", op)
	}
	rawSuites, ok := ntlv.GetBytes(m, "suites")
	if !ok || len(rawSuites) == 0 {
		return SessionOpenRequest{}, errors.New("handshake: missing suites in session_open")
	}
	saltBytes, ok := ntlv.GetBytes(m, "client_salt")
	if !ok || len(saltBytes) != envelope.SessionSaltSize {
		return SessionOpenRequest{}, errors.New("handshake: invalid client_salt in session_open")
	}
	out := SessionOpenRequest{Suites: make([]envelope.CipherSuite, len(rawSuites))}
	for i, b := range rawSuites {
		out.Suites[i] = envelope.CipherSuite(b)
	}
	copy(out.ClientSalt[:], saltBytes)
	if mh, ok := ntlv.GetBytes(m, "mux_hello"); ok && len(mh) > 0 {
		out.MuxHello = append([]byte(nil), mh...)
	}
	if pol, ok := ntlv.GetBytes(m, "policy"); ok && len(pol) > 0 {
		out.PolicyPayload = append([]byte(nil), pol...)
	}
	return out, nil
}

func EncodeSessionOpenResponse(resp SessionOpenResponse) ([]byte, error) {
	if !envelope.ValidCipherSuite(resp.Suite) {
		return nil, fmt.Errorf("handshake: invalid negotiated suite 0x%02x", uint8(resp.Suite))
	}
	m := map[string]any{
		"status":      "ok",
		"suite":       int32(resp.Suite),
		"server_salt": resp.ServerSalt[:],
	}
	if len(resp.MuxHello) > 0 {
		m["mux_hello"] = append([]byte(nil), resp.MuxHello...)
	}
	if resp.HasPolicyEpoch {
		m["policy_epoch"] = int32(resp.PolicyEpoch)
	}
	return ntlv.EncodeMap(m)
}

func DecodeSessionOpenResponse(raw []byte) (SessionOpenResponse, error) {
	m, err := ntlv.DecodeMap(raw)
	if err != nil {
		return SessionOpenResponse{}, err
	}
	status, _ := ntlv.GetString(m, "status")
	if status != "ok" {
		errMsg, _ := ntlv.GetString(m, "error")
		return SessionOpenResponse{}, fmt.Errorf("handshake: session_open failed (status=%q): %s", status, errMsg)
	}
	suiteVal, ok := ntlv.GetInt64(m, "suite")
	if !ok || suiteVal <= 0 || suiteVal > 255 {
		return SessionOpenResponse{}, errors.New("handshake: missing suite in session_open response")
	}
	suite := envelope.CipherSuite(suiteVal)
	if !envelope.ValidCipherSuite(suite) {
		return SessionOpenResponse{}, fmt.Errorf("handshake: unsupported suite 0x%02x in session_open response", uint8(suite))
	}
	saltBytes, ok := ntlv.GetBytes(m, "server_salt")
	if !ok || len(saltBytes) != envelope.SessionSaltSize {
		return SessionOpenResponse{}, errors.New("handshake: invalid server_salt in session_open response")
	}
	var out SessionOpenResponse
	out.Suite = suite
	copy(out.ServerSalt[:], saltBytes)
	if mh, ok := ntlv.GetBytes(m, "mux_hello"); ok && len(mh) > 0 {
		out.MuxHello = append([]byte(nil), mh...)
	}
	if ep, ok := ntlv.GetInt64(m, "policy_epoch"); ok && ep >= 0 && ep <= 65535 {
		out.PolicyEpoch = uint16(ep)
		out.HasPolicyEpoch = true
	}
	return out, nil
}

func NegotiateCipherSuite(clientSuites, serverSuites []envelope.CipherSuite) (envelope.CipherSuite, bool) {
	for _, cs := range clientSuites {
		if !envelope.ValidCipherSuite(cs) {
			continue
		}
		if slices.Contains(serverSuites, cs) {
			return cs, true
		}
	}
	return 0, false
}

// LinkCooldowns stores per-transport proxy failure cooldown deadlines.
type LinkCooldowns struct {
	BlockedUntil map[TransportMode]time.Time
}

func (c *LinkCooldowns) IsBlocked(mode TransportMode, now time.Time) bool {
	if c == nil || c.BlockedUntil == nil {
		return false
	}
	until, ok := c.BlockedUntil[mode]
	return ok && now.Before(until)
}

func (c *LinkCooldowns) Block(mode TransportMode, until time.Time) {
	if c.BlockedUntil == nil {
		c.BlockedUntil = make(map[TransportMode]time.Time)
	}
	c.BlockedUntil[mode] = until
}

func (c *LinkCooldowns) Clear() {
	if c != nil {
		c.BlockedUntil = nil
	}
}

// EffectiveStreamTransports computes the intersection of endpoint capabilities and
// non-cooled proxy link states in strict priority order.
func EffectiveStreamTransports(caps Capabilities, cooldowns *LinkCooldowns, now time.Time) []TransportMode {
	if !caps.MemoryResident {
		return nil
	}
	order := make([]TransportMode, 0, 3)
	if caps.WebSocketUpgrade && !cooldowns.IsBlocked(TransportWebSocket, now) {
		order = append(order, TransportWebSocket)
	}
	if caps.HTTP2Trailers && !cooldowns.IsBlocked(TransportGRPC, now) {
		order = append(order, TransportGRPC)
	}
	if caps.ChunkedStreaming && !cooldowns.IsBlocked(TransportHTTPDuplex, now) {
		order = append(order, TransportHTTPDuplex)
	}
	return order
}

// HasCapability checks whether an endpoint satisfies a named capability requirement.
func (ec *EndpointCapabilities) HasCapability(req string) bool {
	if ec == nil {
		return false
	}
	switch req {
	case "memory_resident":
		return ec.Capabilities.MemoryResident
	case "websocket_upgrade":
		return ec.Capabilities.WebSocketUpgrade
	case "http2_trailers":
		return ec.Capabilities.HTTP2Trailers
	case "chunked_streaming":
		return ec.Capabilities.ChunkedStreaming
	case "reverse_outbound":
		return ec.Capabilities.ReverseOutbound
	case "reactive":
		return ec.Runtime.Reactive
	case "local_cache":
		return ec.Capabilities.LocalCacheStore != "" && ec.Capabilities.LocalCacheStore != CacheNone
	case "tunnel_proxy":
		return ec.Capabilities.TunnelSupported
	case "host_ctx":
		return ec.Capabilities.HostCtx
	case "blob_stage":
		return ec.Capabilities.BlobStage
	case "plugin_pin":
		return ec.Capabilities.PluginPin
	default:
		return false
	}
}
