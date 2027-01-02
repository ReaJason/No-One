package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/buildinfo"
	"noone/internal/comm/handshake"
	"noone/internal/httpdownload"
	"noone/internal/store"
)

type ctxKeyReqID struct{}
type ctxKeyHTTPReqCtx struct{}

type Status struct {
	Running         bool                     `json:"running"`
	Address         string                   `json:"address"`
	URL             string                   `json:"url"`
	ConfiguredAddr  string                   `json:"configured_addr"`
	NetworkSettings store.MCPNetworkSettings `json:"network_settings"`
}

type Server struct {
	app *app.Service

	mu             sync.Mutex
	srv            *http.Server
	ln             net.Listener
	done           chan struct{}
	addr           string
	configuredAddr string
	netCfg         store.MCPNetworkSettings
	running        bool
	stopping       bool
}

func cloneNetworkSettings(cfg store.MCPNetworkSettings) store.MCPNetworkSettings {
	out := cfg
	if strings.TrimSpace(out.ListenAddr) == "" {
		out.ListenAddr = "127.0.0.1:18765"
	}
	if out.AllowedHosts == nil {
		out.AllowedHosts = []string{}
	} else {
		out.AllowedHosts = append([]string(nil), out.AllowedHosts...)
	}
	if out.AllowedOrigins == nil {
		out.AllowedOrigins = []string{}
	} else {
		out.AllowedOrigins = append([]string(nil), out.AllowedOrigins...)
	}
	return out
}

func New(appSvc *app.Service) *Server {
	netCfg := store.DefaultMCPNetworkSettings()
	if appSvc != nil {
		if loaded, err := appSvc.GetMCPNetworkSettings(context.Background()); err == nil {
			netCfg = cloneNetworkSettings(loaded)
		}
	}
	return &Server{
		app:    appSvc,
		netCfg: netCfg,
	}
}

func (s *Server) SetNetworkSettings(cfg store.MCPNetworkSettings) {
	s.mu.Lock()
	s.netCfg = cloneNetworkSettings(cfg)
	s.mu.Unlock()
}

func (s *Server) NetworkSettings() store.MCPNetworkSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneNetworkSettings(s.netCfg)
}

func (s *Server) effectiveConfiguredAddrLocked() string {
	if strings.TrimSpace(s.configuredAddr) != "" {
		return s.configuredAddr
	}
	if strings.TrimSpace(s.netCfg.ListenAddr) != "" {
		return s.netCfg.ListenAddr
	}
	return "127.0.0.1:18765"
}

func (s *Server) SetConfiguredAddr(addr string) {
	if strings.TrimSpace(addr) == "" {
		return
	}
	s.mu.Lock()
	s.configuredAddr = addr
	s.mu.Unlock()
}

func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfgAddr := s.effectiveConfiguredAddrLocked()
	netCfg := cloneNetworkSettings(s.netCfg)
	if !s.running || s.stopping {
		return Status{
			Running:         false,
			Address:         s.addr,
			ConfiguredAddr:  cfgAddr,
			NetworkSettings: netCfg,
		}
	}
	return Status{
		Running:         true,
		Address:         s.addr,
		URL:             fmt.Sprintf("http://%s/mcp", s.addr),
		ConfiguredAddr:  cfgAddr,
		NetworkSettings: netCfg,
	}
}

func (s *Server) Start(addr string) (Status, error) {
	for {
		s.mu.Lock()
		if s.stopping {
			done := s.done
			s.mu.Unlock()
			if done != nil {
				<-done
			}
			continue
		}
		break
	}
	defer s.mu.Unlock()
	if s.running {
		return Status{
			Running:         true,
			Address:         s.addr,
			URL:             fmt.Sprintf("http://%s/mcp", s.addr),
			ConfiguredAddr:  s.effectiveConfiguredAddrLocked(),
			NetworkSettings: cloneNetworkSettings(s.netCfg),
		}, nil
	}
	if s.app != nil {
		if loaded, found, err := s.app.LookupMCPNetworkSettings(context.Background()); err == nil && found {
			s.netCfg = cloneNetworkSettings(loaded)
		}
	}
	netCfg := cloneNetworkSettings(s.netCfg)
	if strings.TrimSpace(addr) == "" {
		switch {
		case strings.TrimSpace(s.configuredAddr) != "":
			addr = s.configuredAddr
		case strings.TrimSpace(netCfg.ListenAddr) != "":
			addr = netCfg.ListenAddr
		default:
			addr = "127.0.0.1:18765"
		}
	}
	s.configuredAddr = addr
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return Status{}, fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if !isLoopbackHostname(host) {
		if !netCfg.AllowNonLoopbackBind {
			return Status{}, fmt.Errorf("refusing to bind MCP server to non-loopback host %q", host)
		}
		if isUnspecifiedBindHost(host) && !netCfg.AllowContainerHosts && len(netCfg.AllowedHosts) == 0 {
			return Status{}, fmt.Errorf("refusing to bind MCP server to wildcard non-loopback host %q without allowed_hosts or allow_container_hosts", host)
		}
		if s.app == nil {
			return Status{}, fmt.Errorf("refusing to bind MCP server to non-loopback host %q without an active MCP token", host)
		}
		hasToken, tokErr := s.app.HasActiveMCPToken(context.Background())
		if tokErr != nil || !hasToken {
			return Status{}, fmt.Errorf("refusing to bind MCP server to non-loopback host %q without an active MCP token", host)
		}
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return Status{}, err
	}
	mux := http.NewServeMux()
	mux.Handle("/mcp", s.Handler())

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	done := make(chan struct{})
	s.ln = ln
	s.srv = httpSrv
	s.done = done
	s.addr = ln.Addr().String()
	s.running = true
	s.stopping = false

	go func() {
		defer close(done)
		_ = httpSrv.Serve(ln)
		s.mu.Lock()
		if s.srv == httpSrv && !s.stopping {
			s.running = false
			s.srv = nil
			s.ln = nil
			s.done = nil
		}
		s.mu.Unlock()
	}()

	return Status{
		Running:         true,
		Address:         s.addr,
		URL:             fmt.Sprintf("http://%s/mcp", s.addr),
		ConfiguredAddr:  s.configuredAddr,
		NetworkSettings: netCfg,
	}, nil
}

func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.running && !s.stopping {
		s.mu.Unlock()
		return nil
	}
	if s.stopping {
		done := s.done
		s.mu.Unlock()
		if done == nil {
			return nil
		}
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	srv := s.srv
	done := s.done
	s.stopping = true
	s.mu.Unlock()

	var shutdownErr error
	if srv != nil {
		shutdownErr = srv.Shutdown(ctx)
		if shutdownErr != nil {
			_ = srv.Close()
		}
	}
	if done != nil {
		<-done
	}

	s.mu.Lock()
	if s.srv == srv {
		s.running = false
		s.stopping = false
		s.srv = nil
		s.ln = nil
		s.done = nil
	}
	s.mu.Unlock()
	return shutdownErr
}

func (s *Server) Handler() http.Handler {
	newStreamHandler := func(srv *mcp.Server, jsonResponse bool) http.Handler {
		return mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
			return srv
		}, &mcp.StreamableHTTPOptions{
			Stateless:                    true,
			JSONResponse:                 jsonResponse,
			PropagateRequestCancellation: true,
			// Host and Origin allowlists are enforced and audited in Server.Handler()
			// prior to SDK dispatch so authorized container bridge hosts (e.g. host.docker.internal
			// forwarded over 127.0.0.1) are not double-blocked by the SDK's hardcoded localhost filter.
			DisableLocalhostProtection: true,
		})
	}
	type fullHandlers struct {
		json http.Handler
		sse  http.Handler
	}
	var fullMu sync.Mutex
	fullByOpsec := map[bool]fullHandlers{}
	fullHandlersFor := func(opsecEnabled bool) fullHandlers {
		fullMu.Lock()
		defer fullMu.Unlock()
		if handlers, ok := fullByOpsec[opsecEnabled]; ok {
			return handlers
		}
		fullSrv := s.buildServer(s.toolsForOpsec(opsecEnabled), opsecEnabled)
		handlers := fullHandlers{
			json: newStreamHandler(fullSrv, true),
			sse:  newStreamHandler(fullSrv, false),
		}
		fullByOpsec[opsecEnabled] = handlers
		return handlers
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := fmt.Sprintf("mcp_%d", time.Now().UnixNano())
		opsecEnabled := true
		if s.app != nil {
			if enabled, opsecErr := s.app.OpsecEnabled(r.Context()); opsecErr == nil {
				opsecEnabled = enabled
			}
		}
		r = r.WithContext(context.WithValue(r.Context(), opsecEnabledContextKey{}, opsecEnabled))

		netCfg, boundHost := s.currentNetworkPolicy(r.Context())

		if !isAllowedMCPHost(r.Host, netCfg, boundHost) {
			if s.app != nil {
				s.app.LogMCPDenied(r.Context(), "", reqID, "mcp.host", "", "", "host_denied")
			}
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}

		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !isAllowedMCPOrigin(origin, netCfg) {
				if s.app != nil {
					s.app.LogMCPDenied(r.Context(), "", reqID, "mcp.origin", "", "", "origin_denied")
				}
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}

		authz := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(authz, "Bearer ") {
			if s.app != nil {
				s.app.LogMCPDenied(r.Context(), "", reqID, "mcp.auth", "", "", "unauthorized")
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="noone-mcp"`)
			http.Error(w, "missing bearer token", http.StatusUnauthorized)
			return
		}
		token := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
		if s.app == nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="noone-mcp"`)
			http.Error(w, "invalid or disabled platform mcp key", http.StatusUnauthorized)
			return
		}
		principal, err := s.app.AuthenticateMCPPrincipal(r.Context(), token)
		if err != nil {
			s.app.LogMCPDenied(r.Context(), "", reqID, "mcp.auth", "", "", "unauthorized")
			w.Header().Set("WWW-Authenticate", `Bearer realm="noone-mcp"`)
			http.Error(w, "invalid or disabled platform mcp key", http.StatusUnauthorized)
			return
		}

		useSSE := false
		isToolsList := false
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 4*1024*1024)
			bodyBytes, err := io.ReadAll(r.Body)
			if err != nil {
				if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
					http.Error(w, "request body exceeds 4 MiB limit", http.StatusRequestEntityTooLarge)
					return
				}
				http.Error(w, "failed to read request body", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))

			if err := validateHeaderConsistency(r.Header, bodyBytes); err != nil {
				s.app.LogMCPDenied(r.Context(), principal.ID, reqID, "mcp.header_check", "", "", "header_mismatch")
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			useSSE = wantsProgressStream(r.Header, bodyBytes)
			isToolsList = isToolsListRequest(bodyBytes)
		}

		httpReqCtx := r.Context()
		ctx := context.WithValue(httpReqCtx, ctxKeyReqID{}, reqID)
		ctx = context.WithValue(ctx, ctxKeyHTTPReqCtx{}, httpReqCtx)
		ctx = app.WithMCPPrincipal(ctx, principal)
		if isToolsList {
			scopedSiteID := strings.TrimSpace(r.URL.Query().Get("site_id"))
			if scopedSiteID == "" {
				scopedSiteID = strings.TrimSpace(r.Header.Get("X-NoOne-Site-ID"))
			}
			scopedSrv := s.buildServer(s.filterToolsForScope(ctx, scopedSiteID), opsecEnabled)
			newStreamHandler(scopedSrv, !useSSE).ServeHTTP(w, r.WithContext(ctx))
			return
		}
		handlers := fullHandlersFor(opsecEnabled)
		if useSSE {
			handlers.sse.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		handlers.json.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) currentNetworkPolicy(ctx context.Context) (store.MCPNetworkSettings, string) {
	if s.app != nil {
		if loaded, found, err := s.app.LookupMCPNetworkSettings(ctx); err == nil && found {
			s.mu.Lock()
			s.netCfg = cloneNetworkSettings(loaded)
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	cfg := cloneNetworkSettings(s.netCfg)
	addr := s.addr
	if addr == "" {
		addr = s.effectiveConfiguredAddrLocked()
	}
	s.mu.Unlock()

	boundHost := ""
	if h, _, err := net.SplitHostPort(strings.TrimSpace(addr)); err == nil {
		boundHost = strings.Trim(strings.TrimSpace(h), "[]")
	}
	return cfg, boundHost
}

func isLoopbackHostname(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isUnspecifiedBindHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "" || h == "0.0.0.0" || h == "::" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsUnspecified()
}

func isContainerBridgeHostname(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "host.docker.internal" || h == "host.containers.internal"
}

func parseHostHeaderHostname(hostHeader string) (string, bool) {
	h := strings.TrimSpace(hostHeader)
	if h == "" {
		return "", false
	}
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		cleaned := strings.ToLower(strings.TrimSpace(strings.Trim(parsedHost, "[]")))
		return cleaned, cleaned != ""
	}
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		inner := strings.TrimSpace(h[1 : len(h)-1])
		if ip := net.ParseIP(inner); ip != nil && ip.To4() == nil {
			return strings.ToLower(inner), true
		}
		return "", false
	}
	if strings.Contains(h, ":") {
		if ip := net.ParseIP(h); ip != nil {
			return strings.ToLower(h), true
		}
		return "", false
	}
	return strings.ToLower(h), true
}

func isAllowedMCPHost(hostHeader string, netCfg store.MCPNetworkSettings, boundHost string) bool {
	parsedHost, ok := parseHostHeaderHostname(hostHeader)
	if !ok {
		return false
	}
	if isLoopbackHostname(parsedHost) {
		return true
	}
	if netCfg.AllowContainerHosts && isContainerBridgeHostname(parsedHost) {
		return true
	}
	parsedIP := net.ParseIP(parsedHost)
	for _, allowed := range netCfg.AllowedHosts {
		cand := strings.ToLower(strings.Trim(strings.TrimSpace(allowed), "[]"))
		if cand == "" {
			continue
		}
		if strings.EqualFold(parsedHost, cand) {
			return true
		}
		if parsedIP != nil {
			if candIP := net.ParseIP(cand); candIP != nil && parsedIP.Equal(candIP) {
				return true
			}
		}
	}
	if netCfg.AllowNonLoopbackBind && boundHost != "" {
		bh := strings.Trim(strings.TrimSpace(boundHost), "[]")
		if bhIP := net.ParseIP(bh); bhIP != nil && !bhIP.IsUnspecified() {
			if parsedIP != nil && parsedIP.Equal(bhIP) {
				return true
			}
		}
	}
	return false
}

func normalizeOriginForMatch(origin string) (string, string, bool) {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" || strings.ContainsAny(trimmed, "?#*\\") {
		return "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", false
	}
	if u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", "", false
	}
	if u.Path != "" && u.Path != "/" {
		return "", "", false
	}
	hostname := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if u.Host == "" || hostname == "" {
		return "", "", false
	}
	port := u.Port()
	hostPart := hostname
	if ip := net.ParseIP(hostname); ip != nil && strings.Contains(hostname, ":") {
		hostPart = "[" + ip.String() + "]"
	}
	if port != "" {
		if ip := net.ParseIP(hostname); ip != nil && strings.Contains(hostname, ":") {
			hostPart = net.JoinHostPort(ip.String(), port)
		} else {
			hostPart = net.JoinHostPort(hostname, port)
		}
	}
	return scheme + "://" + hostPart, hostname, true
}

func isAllowedMCPOrigin(origin string, netCfg store.MCPNetworkSettings) bool {
	normOrigin, hostname, ok := normalizeOriginForMatch(origin)
	if !ok {
		return false
	}
	if isLoopbackHostname(hostname) {
		return true
	}
	if netCfg.AllowContainerHosts && isContainerBridgeHostname(hostname) {
		return true
	}
	for _, allowed := range netCfg.AllowedOrigins {
		if normAllowed, _, okAllowed := normalizeOriginForMatch(allowed); okAllowed && normAllowed == normOrigin {
			return true
		}
	}
	return false
}

type jsonRPCEnvelope struct {
	Method string `json:"method"`
	Params struct {
		Name string `json:"name"`
		Meta struct {
			ProgressToken any `json:"progressToken"`
		} `json:"_meta"`
	} `json:"params"`
}

func isToolsListRequest(body []byte) bool {
	var env jsonRPCEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return false
	}
	return env.Method == "tools/list"
}

func wantsProgressStream(h http.Header, body []byte) bool {
	accept := strings.ToLower(h.Get("Accept"))
	if !strings.Contains(accept, "text/event-stream") {
		return false
	}
	var env jsonRPCEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return false
	}
	return env.Params.Meta.ProgressToken != nil
}

// Tie tool execution to the originating HTTP request across all MCP protocol versions
// and emit monotonic progress notifications when _meta.progressToken is supplied.
func withToolContext(ctx context.Context, req *mcp.CallToolRequest) (context.Context, func()) {
	workCtx, cancel := context.WithCancel(ctx)
	var stopAfter func() bool
	if httpCtx, ok := ctx.Value(ctxKeyHTTPReqCtx{}).(context.Context); ok && httpCtx != nil && httpCtx != ctx {
		stopAfter = context.AfterFunc(httpCtx, cancel)
	}
	if req != nil && req.Session != nil && req.Params != nil {
		if token := req.Params.GetProgressToken(); token != nil {
			var mu sync.Mutex
			var lastProgress float64 = -1
			workCtx = app.WithProgress(workCtx, func(progress, total float64, message string) {
				if workCtx.Err() != nil {
					return
				}
				mu.Lock()
				if progress <= lastProgress {
					mu.Unlock()
					return
				}
				lastProgress = progress
				mu.Unlock()
				_ = req.Session.NotifyProgress(workCtx, &mcp.ProgressNotificationParams{
					ProgressToken: token,
					Progress:      progress,
					Total:         total,
					Message:       message,
				})
			})
		}
	}
	return workCtx, func() {
		if stopAfter != nil {
			stopAfter()
		}
		cancel()
	}
}

func validateHeaderConsistency(h http.Header, body []byte) error {
	hdrMethod := strings.TrimSpace(h.Get("Mcp-Method"))
	hdrName := strings.TrimSpace(h.Get("Mcp-Name"))
	if hdrMethod == "" && hdrName == "" {
		return nil
	}
	var env jsonRPCEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return errors.New("malformed JSON-RPC body")
	}
	if hdrMethod != "" && hdrMethod != env.Method {
		return fmt.Errorf("Mcp-Method header %q does not match JSON-RPC method %q", hdrMethod, env.Method)
	}
	if hdrName != "" {
		if env.Method != "tools/call" && env.Method != "prompts/get" {
			return fmt.Errorf("Mcp-Name header %q is not valid for JSON-RPC method %q", hdrName, env.Method)
		}
		if env.Params.Name == "" || hdrName != env.Params.Name {
			return fmt.Errorf("Mcp-Name header %q does not match JSON-RPC params.name %q", hdrName, env.Params.Name)
		}
	}
	return nil
}

func actorFromCtx(ctx context.Context) app.Actor {
	reqID, _ := ctx.Value(ctxKeyReqID{}).(string)
	clientID := app.PlatformMCPClientID
	if p := app.MCPPrincipalFromContext(ctx); p != nil && strings.TrimSpace(p.ID) != "" {
		clientID = p.ID
	}
	return app.Actor{
		Type:      "mcp",
		ClientID:  clientID,
		RequestID: reqID,
	}
}

func (s *Server) buildServer(specs []ToolSpec, opsecEnabled bool) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "noone-mcp",
		Version: buildinfo.EffectiveVersion(),
	}, nil)

	for _, spec := range specs {
		spec.Register(srv, opsecEnabled)
	}

	return srv
}

func isNativeWebSocketSite(st store.Site) bool {
	ep := strings.ToLower(strings.TrimSpace(st.Endpoint))
	if strings.HasPrefix(ep, "ws://") || strings.HasPrefix(ep, "wss://") {
		return true
	}
	return st.Capabilities != nil && st.Capabilities.Capabilities.HostTrack == "java_raw_ws"
}

func siteSupportsTransportControl(st store.Site, activeTransport string) bool {
	if isNativeWebSocketSite(st) {
		return false
	}
	if activeTransport != "" && activeTransport != string(handshake.TransportUnaryHTTP) {
		return true
	}
	return st.Capabilities != nil &&
		st.Capabilities.Capabilities.MemoryResident &&
		len(app.CandidateTransportsForSite(&st)) > 0
}

func siteSupportsWindowsPrivilegeProjection(st store.Site) bool {
	rt := strings.ToLower(strings.TrimSpace(st.Runtime))
	if rt != "dotnet" && rt != "java" {
		return false
	}
	if st.Capabilities == nil {
		return true
	}
	lowerOS := strings.ToLower(strings.TrimSpace(st.Capabilities.Runtime.OS))
	if lowerOS == "" {
		return true
	}
	if strings.Contains(lowerOS, "darwin") {
		return false
	}
	return strings.Contains(lowerOS, "win")
}

func siteSupportsLinuxAuditProjection(st store.Site) bool {
	if !strings.EqualFold(strings.TrimSpace(st.Runtime), "java") {
		return false
	}
	if st.Capabilities == nil {
		return true
	}
	lowerOS := strings.ToLower(strings.TrimSpace(st.Capabilities.Runtime.OS))
	if lowerOS == "" {
		return true
	}
	return strings.Contains(lowerOS, "linux")
}

// IsWorkspaceControlPlaneToolCategory reports whether a tool category manages workspace
// configuration rather than a single site's projected runtime capabilities.
func IsWorkspaceControlPlaneToolCategory(category string) bool {
	return category == "site_onboarding" || category == "traffic_profile" || category == "tunnel" || category == "mcp_admin"
}

func (s *Server) filterSpecsByPrincipalScope(ctx context.Context, specs []ToolSpec) []ToolSpec {
	if s.app == nil {
		return specs
	}
	p := s.app.EffectiveMCPPrincipal(ctx)
	filtered := make([]ToolSpec, 0, len(specs))
	for _, spec := range specs {
		switch {
		case app.IsMCPControlScope(spec.RequiredScope):
			if !p.HasControlScope(spec.RequiredScope) {
				continue
			}
		case app.IsMCPPluginScope(spec.RequiredScope):
			if p.GrantMode == store.MCPGrantModeTokenDirect {
				if !slices.Contains(p.PluginScopes, spec.RequiredScope) {
					continue
				}
			} else if len(p.PluginScopes) > 0 && !slices.Contains(p.PluginScopes, spec.RequiredScope) {
				continue
			}
		}
		filtered = append(filtered, spec)
	}
	return filtered
}

func (s *Server) filterToolsForScope(ctx context.Context, siteID string) []ToolSpec {
	allSpecs := s.filterSpecsByPrincipalScope(ctx, s.toolsForOpsec(s.opsecEnabled(ctx)))
	allowFiles := false
	allowHTTPDownload := false
	allowTransport := false
	allowPrivilege := false
	allowLinuxAudit := false
	allowJava := false
	allowDotNet := false
	allowDesktopScreenshot := false

	if siteID != "" {
		site, err := s.app.IsSiteAccessibleToMCP(ctx, siteID)
		if err != nil || site == nil {
			controlOnly := make([]ToolSpec, 0, len(allSpecs))
			for _, spec := range allSpecs {
				if IsWorkspaceControlPlaneToolCategory(spec.Category) {
					controlOnly = append(controlOnly, spec)
				}
			}
			return controlOnly
		}
		if site.ArchivedAt == nil {
			allowFiles = site.Runtime != "asp"
			allowHTTPDownload = httpdownload.RuntimeSupported(site.Runtime)
			allowTransport = siteSupportsTransportControl(*site, s.app.ActiveTransportForSite(site.ID))
			allowPrivilege = siteSupportsWindowsPrivilegeProjection(*site)
			allowLinuxAudit = siteSupportsLinuxAuditProjection(*site)
			allowJava = site.Runtime == "java"
			allowDotNet = site.Runtime == "dotnet"
			allowDesktopScreenshot = site.Runtime == "java" || site.Runtime == "dotnet"
		}
	} else {
		sites, err := s.app.ListSites(ctx, false)
		if err != nil || len(sites) == 0 {
			return allSpecs
		}
		accessibleSites := make([]store.Site, 0, len(sites))
		for _, st := range sites {
			if _, accessErr := s.app.IsSiteAccessibleToMCP(ctx, st.ID); accessErr == nil {
				accessibleSites = append(accessibleSites, st)
			}
		}
		if len(accessibleSites) == 0 {
			return allSpecs
		}
		for _, st := range accessibleSites {
			if st.Runtime != "asp" {
				allowFiles = true
			}
			if httpdownload.RuntimeSupported(st.Runtime) {
				allowHTTPDownload = true
			}
			if siteSupportsTransportControl(st, s.app.ActiveTransportForSite(st.ID)) {
				allowTransport = true
			}
			if siteSupportsWindowsPrivilegeProjection(st) {
				allowPrivilege = true
			}
			if siteSupportsLinuxAuditProjection(st) {
				allowLinuxAudit = true
			}
			if st.Runtime == "java" {
				allowJava = true
			}
			if st.Runtime == "dotnet" {
				allowDotNet = true
			}
			if st.Runtime == "java" || st.Runtime == "dotnet" {
				allowDesktopScreenshot = true
			}
		}
	}

	filtered := make([]ToolSpec, 0, len(allSpecs))
	for _, spec := range allSpecs {
		if (spec.Category == "file_read" || spec.Category == "file_write" || spec.Category == "cmd_exec") && !allowFiles {
			continue
		}
		if spec.Category == "http_download" && !allowHTTPDownload {
			continue
		}
		if (spec.Name == "upgrade_site_transport" || spec.Name == "downgrade_site_transport") && !allowTransport {
			continue
		}
		if spec.Category == "privilege" && !allowPrivilege {
			continue
		}
		if spec.Name == "linux_priv_audit" && !allowLinuxAudit {
			continue
		}
		if (spec.Category == "target_toolkit" || spec.Category == "java_container" || spec.Category == "java_code_exec" || spec.Category == "java_inspector") && !allowJava {
			continue
		}
		if (spec.Category == "dotnet_container" || spec.Category == "dotnet_config_audit" || spec.Category == "dotnet_native" || spec.Category == "dotnet_code_exec") && !allowDotNet {
			continue
		}
		if spec.Name == "capture_desktop" && !allowDesktopScreenshot {
			continue
		}
		filtered = append(filtered, spec)
	}
	return filtered
}

func (s *Server) authorizeControlTool(ctx context.Context, actor app.Actor, toolName, siteID, requiredScope string, allowArchived bool) (*store.Site, *mcp.CallToolResult) {
	site, err := s.app.AuthorizeMCPControl(ctx, siteID, requiredScope, allowArchived)
	if err == nil {
		return site, nil
	}
	code := "access_denied"
	msg := err.Error()
	switch {
	case errors.Is(err, app.ErrPluginNotAuthorized):
		code = "authorization_required"
		msg = fmt.Sprintf(
			"authorization_required: current MCP token is not authorized for control scope %q.",
			requiredScope,
		)
	case errors.Is(err, app.ErrSiteArchived):
		code = "site_archived"
		msg = fmt.Sprintf("site_archived: site %q is archived; operation is disabled.", siteID)
	case errors.Is(err, app.ErrSiteRevoked):
		code = "site_revoked"
		msg = fmt.Sprintf("site_revoked: site %q is revoked; operation is disabled.", siteID)
	case errors.Is(err, app.ErrAccessDenied):
		code = "access_denied"
		msg = app.ErrAccessDenied.Error()
	}
	p := s.app.EffectiveMCPPrincipal(ctx)
	authScope := &store.ActivityAuthScope{
		RequiredScope: requiredScope,
		Scopes:        append([]string(nil), p.ControlScopes...),
		AllowedRoots:  append([]string(nil), p.AllowedRoots...),
	}
	if p.ExpiresAt != nil {
		authScope.ExpiresAt = *p.ExpiresAt
	}
	s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp."+toolName, strings.TrimSpace(siteID), "", code, &store.ActivityDetails{
		Summary: "MCP control tool authorization denied",
		Params: map[string]any{
			"tool":           toolName,
			"required_scope": requiredScope,
		},
		AuthScope: authScope,
		Result: map[string]any{
			"error_code":    code,
			"error_message": msg,
		},
		HighRisk: app.IsHighRiskMCPControlScope(requiredScope),
	})
	return nil, &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}

func (s *Server) authorizePluginTool(ctx context.Context, actor app.Actor, toolName, siteID, path, requiredScope string) ([]string, *mcp.CallToolResult) {
	roots, err := s.app.AuthorizeMCPPlugin(ctx, siteID, requiredScope)
	if err == nil {
		return roots, nil
	}
	code := "access_denied"
	msg := err.Error()
	switch {
	case errors.Is(err, app.ErrPluginNotAuthorized):
		code = "authorization_required"
		msg = fmt.Sprintf(
			"authorization_required: site %q is not authorized for %q. Grant this plugin permission for the site in NoOne Desktop -> MCP Access -> Site Plugin Authorizations.",
			siteID, requiredScope,
		)
	case errors.Is(err, app.ErrPluginAuthExpired):
		code = "authorization_expired"
		msg = fmt.Sprintf(
			"authorization_expired: plugin authorization for site %q has expired. Renew it in NoOne Desktop -> MCP Access -> Site Plugin Authorizations.",
			siteID,
		)
	case errors.Is(err, app.ErrSiteArchived):
		code = "site_archived"
		msg = fmt.Sprintf("site_archived: site %q is archived; remote plugin operations are disabled.", siteID)
	}
	scopes, effectiveRoots, expiresAt, expired := s.app.EffectiveSitePluginPermission(ctx, siteID)
	authScope := &store.ActivityAuthScope{
		RequiredScope: requiredScope,
		Scopes:        scopes,
		AllowedRoots:  effectiveRoots,
		Expired:       expired,
	}
	if expiresAt != nil {
		authScope.ExpiresAt = *expiresAt
	}
	s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp."+toolName, siteID, path, code, &store.ActivityDetails{
		Summary: "MCP tool authorization denied",
		Params: map[string]any{
			"tool":           toolName,
			"requested_path": path,
		},
		TargetPath: path,
		AuthScope:  authScope,
		Result: map[string]any{
			"error_code":    code,
			"error_message": msg,
		},
		HighRisk: app.IsHighRiskMCPScope(requiredScope),
	})
	return nil, &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}

func errToolResult(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}},
	}
}

func mapToolError(err error) *mcp.CallToolResult {
	if errors.Is(err, store.ErrNotFound) {
		return errToolResult(app.ErrAccessDenied)
	}
	return errToolResult(err)
}

func toolResultOrErr(v any, err error) (*mcp.CallToolResult, map[string]any, error) {
	if err != nil {
		return mapToolError(err), nil, nil
	}
	return okToolResult(v)
}

func (s *Server) enrichMCPSite(ctx context.Context, st store.Site) map[string]any {
	scopes, roots, expiresAt, expired := s.app.EffectiveSitePluginPermission(ctx, st.ID)
	permInfo := map[string]any{
		"scopes":        scopes,
		"allowed_roots": roots,
	}
	if expiresAt != nil {
		permInfo["expires_at"] = *expiresAt
		permInfo["expired"] = expired
	}
	return s.formatMCPSite(st, permInfo)
}

func (s *Server) formatMCPSite(st store.Site, permInfo map[string]any) map[string]any {
	topoMeta := s.app.SiteProxyTopologyMeta(st.ID)
	proxyMode := topoMeta.ProxyMode
	if proxyMode == "" {
		proxyMode = st.ProxyMode()
	}
	out := map[string]any{
		"id":                       st.ID,
		"group_id":                 st.GroupID,
		"name":                     st.Name,
		"runtime":                  st.Runtime,
		"endpoint":                 st.Endpoint,
		"proxy_mode":               proxyMode,
		"proxy_url":                st.ProxyURL,
		"proxy_site_id":            st.ProxySiteID,
		"proxy_chain_depth":        topoMeta.ProxyChainDepth,
		"proxy_chain_ids":          topoMeta.ProxyChainIDs,
		"proxy_has_auth":           st.ProxyHasAuth,
		"tls_verify":               st.TLSVerify,
		"has_custom_ca":            st.CACertPEM != "",
		"ca_cert_pem":              st.CACertPEM,
		"tls_fingerprint":          st.TLSFingerprint,
		"tls_ja3":                  st.TLSJA3,
		"psk_hex":                  st.PSKHex,
		"custom_headers":           st.CustomHeaders,
		"custom_header_names":      st.CustomHeaderNames,
		"custom_query_params":      st.CustomQueryParams,
		"custom_query_param_names": st.CustomQueryParamNames,
		"traffic_profile_id":       st.TrafficProfileID,
		"traffic_profile_hash":     st.TrafficProfileHash,
		"pending_hash":             st.PendingTrafficHash,
		"deployed_traffic_hash":    st.DeployedTrafficHash,
		"relay_pipeline_id":        st.RelayPipelineID,
		"relay_vars":               st.RelayVars,
		"credential_bound":         st.CredentialBound,
		"last_connected_at":        st.LastConnectedAt,
		"last_error":               st.LastError,
		"created_at":               st.CreatedAt,
		"plugin_permissions":       permInfo,
		"active_transport":         s.app.ActiveTransportForSite(st.ID),
		"candidate_transports":     app.CandidateTransportsForSite(&st),
		"preferred_stream_mode":    st.PreferredStreamMode,
		"supported_tools":          projectedToolsForSite(st, s.app.ActiveTransportForSite(st.ID)),
	}
	if st.RelayPipeline != nil {
		out["relay_pipeline"] = st.RelayPipeline
	}
	if st.Capabilities != nil {
		out["capabilities"] = st.Capabilities
		out["runtime_context"] = map[string]any{
			"os":           st.Capabilities.Runtime.OS,
			"arch":         st.Capabilities.Runtime.Arch,
			"work_dir":     st.Capabilities.Runtime.WorkDir,
			"path_sep":     st.Capabilities.Runtime.PathSep,
			"container":    st.Capabilities.Runtime.Container,
			"worker_model": st.Capabilities.Runtime.WorkerModel,
			"reactive":     st.Capabilities.Runtime.Reactive,
		}
	}
	return out
}

func projectedToolsForSite(st store.Site, activeTransport string) []string {
	tools := []string{
		"connect_site",
		"check_connection",
		"collect_snapshot",
		"scan_risk_ports",
		"dns_bulk",
		"dns_query",
		"tcp_probe",
		"icmp_probe",
		"udp_probe",
		"smb_probe",
		"netbios_probe",
		"oxid_probe",
		"ms17_probe",
		"inspect_process_ports",
		"send_http_request",
		"list_snapshots",
		"get_snapshot",
		"list_plugins",
		"load_plugin",
		"exec_plugin",
		"unload_plugin",
		"db_list_connections",
		"db_inspect",
		"db_query",
		"db_execute",
	}
	if st.Runtime != "asp" {
		tools = append(tools, "file_list", "file_read", "file_download", "file_archive_list", "file_write", "file_upload", "file_delete", "file_copy", "file_archive", "file_archive_extract", "exec_command")
	}
	if httpdownload.RuntimeSupported(st.Runtime) {
		tools = append(tools, "start_http_download", "probe_http_download", "manage_http_download")
	}
	if st.Runtime == "java" {
		tools = append(tools,
			"list_java_components", "remove_java_component", "run_target_toolkit",
			"inspect_java_code_exec", "run_java_bytecode", "run_java_snippet",
			"list_java_script_plugins", "run_java_script_plugin",
			"manage_java_jna_tool", "invoke_java_native",
			"load_java_jar", "invoke_java_jar", "unload_java_jar",
			"execute_native_shellcode", "execute_native_pe", "java_exec_native_bof",
			"inspect_java_instrumentation", "manage_java_instrumentation",
			"harvest_java_secrets", "inspect_java_redis", "exec_java_redis",
			"inspect_java_runtime", "inspect_java_threads", "interrupt_java_thread",
			"search_java_objects", "search_java_classes", "inspect_java_classloaders",
			"inspect_java_heap", "histogram_java_heap", "dump_java_heap",
		)
	}
	if st.Runtime == "java" || st.Runtime == "dotnet" {
		tools = append(tools, "capture_desktop")
	}
	if st.Runtime == "dotnet" {
		tools = append(tools,
			"list_dotnet_components", "remove_dotnet_component",
			"audit_dotnet_config",
			"inspect_dotnet_native", "execute_dotnet_native_shellcode", "execute_dotnet_native_pe",
			"inspect_dotnet_code_exec", "inspect_dotnet_assembly", "run_dotnet_assembly",
			"run_dotnet_snippet", "manage_dotnet_compiler", "manage_dotnet_interop_tool",
			"invoke_dotnet_native", "load_dotnet_bundle", "inspect_dotnet_bundle",
			"invoke_dotnet_bundle", "unload_dotnet_bundle",
		)
	}
	if siteSupportsWindowsPrivilegeProjection(st) {
		tools = append(tools, "get_site_privilege_status", "elevate_site", "unelevate_site")
	}
	if siteSupportsLinuxAuditProjection(st) {
		tools = append(tools, "linux_priv_audit")
	}
	if siteSupportsTransportControl(st, activeTransport) {
		tools = append(tools, "upgrade_site_transport", "downgrade_site_transport")
	}
	if st.Capabilities != nil {
		for _, api := range st.Capabilities.BuiltinAPIs {
			tools = append(tools, "api:"+api)
		}
	}
	return tools
}

func toMapChecked(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func okToolResult(v any) (*mcp.CallToolResult, map[string]any, error) {
	m, err := toMapChecked(v)
	if err != nil {
		return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
	}
	return nil, m, nil
}
