package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/comm/tunnel"
	"noone/internal/store"
	"noone/internal/tunnelproxy"
)

type TunnelHopUpgradeRequiredError struct {
	SiteIDs   []string `json:"upgrade_required_site_ids"`
	SiteNames []string `json:"upgrade_required_site_names"`
}

func (e *TunnelHopUpgradeRequiredError) Error() string {
	if len(e.SiteNames) > 0 {
		return fmt.Sprintf("tunnel_hop_upgrade_required: upstream proxy hop(s) must be upgraded first: %s", strings.Join(e.SiteNames, ", "))
	}
	return fmt.Sprintf("tunnel_hop_upgrade_required: upstream proxy hop(s) must be upgraded first: %s", strings.Join(e.SiteIDs, ", "))
}

func (e *TunnelHopUpgradeRequiredError) ErrorCode() string {
	return "tunnel_hop_upgrade_required"
}

type SiteProxyTopologyMeta struct {
	ProxyMode       string   `json:"proxy_mode"`
	ProxyChainDepth int      `json:"proxy_chain_depth"`
	ProxyChainIDs   []string `json:"proxy_chain_ids"`
	RouteKey        string   `json:"route_key,omitempty"`
}

type SiteProxyTopologyNode struct {
	SiteID         string
	SiteName       string
	Runtime        string
	Endpoint       string
	ProxyURL       string
	ProxySiteID    string
	Available      bool
	CycleDetected  bool
	RouteKey       string
	RouteChain     []string // hop chain starting with this site: [this, this.ProxySiteID, ...]
	ProxyChainIDs  []string // upstream hops only: [this.ProxySiteID, ...]
	Depth          int
	CompiledPolicy *tunnel.CompiledPolicy
	PolicyEpoch    uint16
	MaxStreams     int
	RuntimeFlags   uint32
}

type TopologySnapshot struct {
	Generation  uint64
	MaxHopDepth int
	Nodes       map[string]*SiteProxyTopologyNode
	Reverse     map[string][]string
}

type TunnelPolicyRule struct {
	Action string `json:"action"`
	Target string `json:"target,omitempty"`
	Ports  string `json:"ports,omitempty"`
	Note   string `json:"note,omitempty"`
	// Legacy compatibility input fields ({action, type, value}).
	Type  string `json:"type,omitempty"`
	Value string `json:"value,omitempty"`
}

type SiteTunnelPolicy struct {
	SiteID               string             `json:"site_id"`
	PolicyMode           string             `json:"policy_mode"`
	Rules                []TunnelPolicyRule `json:"rules"`
	MaxConcurrentStreams int                `json:"max_concurrent_streams"`
	MaxStreamsPerClient  int                `json:"max_streams_per_client"`
	UpdatedAt            string             `json:"updated_at,omitempty"`
}

type SiteTunnelPolicyInput struct {
	PolicyMode           string             `json:"policy_mode"`
	Rules                []TunnelPolicyRule `json:"rules"`
	MaxConcurrentStreams int                `json:"max_concurrent_streams"`
	MaxStreamsPerClient  int                `json:"max_streams_per_client"`
}

type TunnelProxyInput struct {
	Name                 string `json:"name"`
	OutletSiteID         string `json:"outlet_site_id"`
	ListenHost           string `json:"listen_host"`
	ListenPort           int    `json:"listen_port"`
	AutoStart            bool   `json:"auto_start"`
	ConnectTimeoutMS     int    `json:"connect_timeout_ms"`
	IdleTimeoutMS        int    `json:"idle_timeout_ms"`
	MaxConcurrentStreams int    `json:"max_concurrent_streams"`
	ProxyUsername        string `json:"proxy_username,omitempty"`
	ProxyPassword        string `json:"proxy_password,omitempty"`
	GenerateAuth         bool   `json:"generate_auth,omitempty"`
	OwnerTokenID         string `json:"owner_token_id,omitempty"`
}

type TunnelProxyView struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	OutletSiteID         string `json:"outlet_site_id"`
	ListenHost           string `json:"listen_host"`
	ListenPort           int    `json:"listen_port"`
	BoundPort            int    `json:"bound_port,omitempty"`
	ListenAddr           string `json:"listen_addr"`
	SOCKS5URL            string `json:"socks5_url,omitempty"`
	HTTPProxyURL         string `json:"http_proxy_url,omitempty"`
	ProxyUsername        string `json:"proxy_username,omitempty"`
	ProxyPassword        string `json:"proxy_password,omitempty"`
	OwnerTokenID         string `json:"owner_token_id,omitempty"`
	AutoStart            bool   `json:"auto_start"`
	ConnectTimeoutMS     int    `json:"connect_timeout_ms"`
	IdleTimeoutMS        int    `json:"idle_timeout_ms"`
	MaxConcurrentStreams int    `json:"max_concurrent_streams"`
	Running              bool   `json:"running"`
	ActiveStreams        int64  `json:"active_streams,omitempty"`
	TotalDials           int64  `json:"total_dials,omitempty"`
	FailedDials          int64  `json:"failed_dials,omitempty"`
	BytesIn              int64  `json:"bytes_in,omitempty"`
	BytesOut             int64  `json:"bytes_out,omitempty"`
	LastError            string `json:"last_error,omitempty"`
	CreatedAt            string `json:"created_at,omitempty"`
	UpdatedAt            string `json:"updated_at,omitempty"`
}

type TunnelSiteMetric struct {
	SiteID         string  `json:"site_id"`
	SiteName       string  `json:"site_name,omitempty"`
	ActiveStreams  int64   `json:"active_streams"`
	TotalDials     int64   `json:"total_dials"`
	FailedDials    int64   `json:"failed_dials"`
	BytesIn        int64   `json:"bytes_in"`
	BytesOut       int64   `json:"bytes_out"`
	P50FirstByteMS float64 `json:"p50_first_byte_ms,omitempty"`
	P95FirstByteMS float64 `json:"p95_first_byte_ms,omitempty"`
	CipherSuite    uint8   `json:"cipher_suite,omitempty"`
	CarrierMode    string  `json:"carrier_mode,omitempty"`
}

type TunnelProxyMetric struct {
	ProxyID        string  `json:"proxy_id"`
	ProxyName      string  `json:"proxy_name,omitempty"`
	OutletSiteID   string  `json:"outlet_site_id,omitempty"`
	Running        bool    `json:"running"`
	ActiveStreams  int64   `json:"active_streams"`
	TotalDials     int64   `json:"total_dials"`
	FailedDials    int64   `json:"failed_dials"`
	BytesIn        int64   `json:"bytes_in"`
	BytesOut       int64   `json:"bytes_out"`
	P50FirstByteMS float64 `json:"p50_first_byte_ms,omitempty"`
	P95FirstByteMS float64 `json:"p95_first_byte_ms,omitempty"`
	CipherSuite    uint8   `json:"cipher_suite,omitempty"`
	CarrierMode    string  `json:"carrier_mode,omitempty"`
}

type TunnelMetricsSnapshot struct {
	CapturedAt string              `json:"captured_at"`
	BySite     []TunnelSiteMetric  `json:"by_site"`
	ByProxy    []TunnelProxyMetric `json:"by_proxy"`
}

type siteEvictSub struct {
	hopSiteID string
	routeKey  string
	sess      session.EndpointSession
	unsub     func()
}

func storeToTunnelSettings(cfg store.TunnelSettings) tunnel.TunnelSettings {
	return tunnel.TunnelSettings{
		DefaultConnectTimeoutMs: cfg.DefaultConnectTimeoutMS,
		DefaultIdleTimeoutMs:    cfg.DefaultIdleTimeoutMS,
		MaxHopDepth:             cfg.MaxHopDepth,
		GlobalMaxStreams:        cfg.GlobalMaxStreams,
		AutoUpgradeSiteProxy:    cfg.AutoUpgradeSiteProxy,
		DrainTimeoutMs:          cfg.DrainTimeoutMS,
	}
}

func isTunnelCapableRuntime(rt string) bool {
	switch strings.ToLower(strings.TrimSpace(rt)) {
	case "php", "asp":
		return false
	default:
		return true
	}
}

func siteIsAvailableForProxy(site store.Site) bool {
	if site.ArchivedAt != nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(site.LifecycleStatus), "revoked") {
		return false
	}
	if !site.CredentialBound {
		return false
	}
	ep := strings.TrimSpace(site.Endpoint)
	if ep == "" || carrier.IsDubboEndpoint(ep) {
		return false
	}
	return true
}

func runtimeFlagsFromSite(site store.Site) uint32 {
	if site.Capabilities == nil {
		return 0
	}
	var flags uint32
	rt := strings.ToLower(strings.TrimSpace(site.Runtime))
	ver := strings.TrimSpace(site.Capabilities.Runtime.Version)
	switch rt {
	case "java":
		major := parseLeadingMajorVersion(ver)
		if major >= 8 {
			flags |= envelope.RuntimeFlagJDK8Plus
		}
		if major >= 11 {
			flags |= envelope.RuntimeFlagJDK11Plus
		}
	case "dotnet":
		lower := strings.ToLower(ver)
		switch {
		case strings.HasPrefix(lower, "8.") || strings.HasPrefix(lower, "9.") || strings.Contains(lower, "net8"):
			flags |= envelope.DotNetFlagNet8
		case strings.HasPrefix(lower, "4.5") || strings.HasPrefix(lower, "4.6") || strings.HasPrefix(lower, "4.7") || strings.HasPrefix(lower, "4.8") || strings.Contains(lower, "net45"):
			flags |= envelope.DotNetFlagNet45
		}
	}
	return flags
}

func parseLeadingMajorVersion(ver string) int {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return 0
	}
	if strings.HasPrefix(ver, "1.") {
		rest := ver[2:]
		if dot := strings.IndexAny(rest, "._-+ "); dot >= 0 {
			rest = rest[:dot]
		}
		n, _ := strconv.Atoi(rest)
		return n
	}
	if dot := strings.IndexAny(ver, "._-+ "); dot >= 0 {
		ver = ver[:dot]
	}
	n, _ := strconv.Atoi(ver)
	return n
}

func normalizeProxyMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case "direct", "none":
		return store.SiteProxyModeDirect, nil
	case "external_proxy", "url":
		return store.SiteProxyModeExternalProxy, nil
	case "site_proxy", "site":
		return store.SiteProxyModeSiteProxy, nil
	default:
		return "", fmt.Errorf("%w: unsupported proxy_mode %q", ErrInvalidInput, raw)
	}
}

func resolveSiteProxyInputs(proxyMode, proxyURL, proxySiteID string) (string, string, error) {
	mode, err := normalizeProxyMode(proxyMode)
	if err != nil {
		return "", "", err
	}
	rawURL := strings.TrimSpace(proxyURL)
	rawSiteID := strings.TrimSpace(proxySiteID)

	if rawURL != "" && rawSiteID != "" {
		return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_url and proxy_site_id cannot both be set"}
	}

	switch mode {
	case store.SiteProxyModeDirect:
		if rawURL != "" || rawSiteID != "" {
			return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode direct requires proxy_url and proxy_site_id to be empty"}
		}
		return "", "", nil
	case store.SiteProxyModeExternalProxy:
		if rawSiteID != "" {
			return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode external_proxy conflicts with proxy_site_id"}
		}
		if rawURL == "" {
			return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode external_proxy requires proxy_url"}
		}
		norm, valErr := carrier.ValidateProxyURL(rawURL)
		if valErr != nil {
			return "", "", valErr
		}
		return norm, "", nil
	case store.SiteProxyModeSiteProxy:
		if rawURL != "" {
			return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode site_proxy conflicts with proxy_url"}
		}
		if rawSiteID == "" {
			return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode site_proxy requires proxy_site_id"}
		}
		return "", rawSiteID, nil
	default:
		if rawSiteID != "" {
			return "", rawSiteID, nil
		}
		if rawURL != "" {
			norm, valErr := carrier.ValidateProxyURL(rawURL)
			if valErr != nil {
				return "", "", valErr
			}
			return norm, "", nil
		}
		return "", "", nil
	}
}

func resolveSiteProxyUpdate(existing store.Site, proxyMode, proxyURL, proxySiteID *string) (string, string, error) {
	if proxyMode != nil {
		mode, err := normalizeProxyMode(*proxyMode)
		if err != nil {
			return "", "", err
		}
		if mode == "" {
			mode = store.SiteProxyModeDirect
		}
		var urlVal, siteIDVal string
		if proxyURL != nil {
			urlVal = strings.TrimSpace(*proxyURL)
		}
		if proxySiteID != nil {
			siteIDVal = strings.TrimSpace(*proxySiteID)
		}
		switch mode {
		case store.SiteProxyModeDirect:
			if urlVal != "" || siteIDVal != "" {
				return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode direct requires proxy_url and proxy_site_id to be empty"}
			}
			return "", "", nil
		case store.SiteProxyModeExternalProxy:
			if siteIDVal != "" {
				return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode external_proxy conflicts with proxy_site_id"}
			}
			if proxyURL == nil {
				urlVal = strings.TrimSpace(existing.ProxyURL)
			}
			if urlVal == "" {
				return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode external_proxy requires proxy_url"}
			}
			norm, valErr := carrier.ValidateProxyURL(urlVal)
			if valErr != nil {
				return "", "", valErr
			}
			return norm, "", nil
		case store.SiteProxyModeSiteProxy:
			if urlVal != "" {
				return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode site_proxy conflicts with proxy_url"}
			}
			if proxySiteID == nil {
				siteIDVal = strings.TrimSpace(existing.ProxySiteID)
			}
			if siteIDVal == "" {
				return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_mode site_proxy requires proxy_site_id"}
			}
			return "", siteIDVal, nil
		}
	}

	nextURL := strings.TrimSpace(existing.ProxyURL)
	nextSiteID := strings.TrimSpace(existing.ProxySiteID)
	if proxyURL != nil {
		norm, err := carrier.ValidateProxyURL(*proxyURL)
		if err != nil {
			return "", "", err
		}
		nextURL = norm
	}
	if proxySiteID != nil {
		nextSiteID = strings.TrimSpace(*proxySiteID)
	}
	if nextURL != "" && nextSiteID != "" {
		return "", "", &tunnel.Error{Code: tunnel.CodeProxyConflict, Message: "proxy_url and proxy_site_id cannot both be set"}
	}
	return nextURL, nextSiteID, nil
}

// ==================== TopologyProvider & Lock-Free Snapshot ====================

func (s *Service) ResolveHop(siteID string) (*tunnel.HopDescriptor, bool) {
	if s == nil {
		return nil, false
	}
	snap := s.topology.Load()
	if snap == nil {
		return nil, false
	}
	node, ok := snap.Nodes[strings.TrimSpace(siteID)]
	if !ok || node == nil {
		return nil, false
	}
	return &tunnel.HopDescriptor{
		SiteID:         node.SiteID,
		Runtime:        node.Runtime,
		Available:      node.Available,
		CycleDetected:  node.CycleDetected,
		Generation:     snap.Generation,
		RouteKey:       node.RouteKey,
		RouteChain:     slices.Clone(node.RouteChain),
		CompiledPolicy: node.CompiledPolicy,
		MaxStreams:     node.MaxStreams,
	}, true
}

func (s *Service) AcquireHopSession(ctx context.Context, hop *tunnel.HopDescriptor) (session.EndpointSession, error) {
	if hop == nil || strings.TrimSpace(hop.SiteID) == "" {
		return nil, &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: "proxy hop site_id is required"}
	}
	// Verify site still exists in current topology snapshot and matches expected route key.
	if curSnap := s.topology.Load(); curSnap != nil {
		curNode, ok := curSnap.Nodes[strings.TrimSpace(hop.SiteID)]
		if !ok || curNode == nil {
			return nil, &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", hop.SiteID)}
		}
		if curNode.CycleDetected {
			return nil, &tunnel.Error{Code: tunnel.CodeProxyChainCycle, Message: "proxy route chain contains a cycle"}
		}
		if !curNode.Available {
			return nil, &tunnel.Error{Code: tunnel.CodeProxySiteUnavailable, Message: fmt.Sprintf("proxy site %q is unavailable", hop.SiteID)}
		}
		if hop.RouteKey != "" && curNode.RouteKey != "" && curNode.RouteKey != hop.RouteKey {
			return nil, &tunnel.Error{Code: tunnel.CodeRouteInvalidated, Message: "hop route key changed"}
		}
	}
	resolved, err := s.resolveActiveSiteAndKeys(ctx, hop.SiteID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			return nil, &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", hop.SiteID), Err: err}
		case errors.Is(err, ErrSiteArchived), errors.Is(err, ErrSiteRevoked), errors.Is(err, ErrCredentialUnbound), errors.Is(err, ErrCredentialMissing):
			return nil, &tunnel.Error{Code: tunnel.CodeProxySiteUnavailable, Message: err.Error(), Err: err}
		default:
			return nil, err
		}
	}
	// Re-check under topologyWriteMu so a concurrent DeleteSite cannot be resurrected in session.Manager.
	s.topologyWriteMu.Lock()
	curSnap := s.topology.Load()
	if curSnap != nil {
		curNode, ok := curSnap.Nodes[resolved.Site.ID]
		if !ok || curNode == nil {
			s.topologyWriteMu.Unlock()
			return nil, &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", hop.SiteID)}
		}
		if !curNode.Available {
			s.topologyWriteMu.Unlock()
			return nil, &tunnel.Error{Code: tunnel.CodeProxySiteUnavailable, Message: fmt.Sprintf("proxy site %q is unavailable", hop.SiteID)}
		}
		if hop.RouteKey != "" && curNode.RouteKey != "" && curNode.RouteKey != hop.RouteKey {
			s.topologyWriteMu.Unlock()
			return nil, &tunnel.Error{Code: tunnel.CodeRouteInvalidated, Message: "hop route key changed"}
		}
	}
	sess, err := s.acquireSiteSession(resolved, s.fileTimeout)
	s.topologyWriteMu.Unlock()
	return sess, err
}

func (s *Service) SiteProxyTopologyMeta(siteID string) SiteProxyTopologyMeta {
	meta := SiteProxyTopologyMeta{
		ProxyMode:     store.SiteProxyModeDirect,
		ProxyChainIDs: []string{},
	}
	if s == nil {
		return meta
	}
	snap := s.topology.Load()
	if snap == nil {
		return meta
	}
	node, ok := snap.Nodes[strings.TrimSpace(siteID)]
	if !ok || node == nil {
		return meta
	}
	switch {
	case node.ProxySiteID != "":
		meta.ProxyMode = store.SiteProxyModeSiteProxy
	case node.ProxyURL != "":
		meta.ProxyMode = store.SiteProxyModeExternalProxy
	default:
		meta.ProxyMode = store.SiteProxyModeDirect
	}
	meta.ProxyChainDepth = node.Depth
	if len(node.ProxyChainIDs) > 0 {
		meta.ProxyChainIDs = slices.Clone(node.ProxyChainIDs)
	}
	meta.RouteKey = node.RouteKey
	return meta
}

func (s *Service) nextPolicyEpoch() uint16 {
	seq := s.policyEpochSeq.Add(1)
	epoch := uint16(seq & 0xffff)
	if epoch == 0 {
		seq = s.policyEpochSeq.Add(1)
		epoch = uint16(seq & 0xffff)
	}
	return epoch
}

func (s *Service) rebuildTopologySnapshotLocked(ctx context.Context, policyEpochOverrides map[string]uint16) []string {
	if s == nil || s.store == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer dbCancel()
	oldSnap := s.topology.Load()

	sites, err := s.store.ListSites(dbCtx, true)
	if err != nil {
		return nil
	}
	policies, err := s.store.ListSiteTunnelPolicies(dbCtx)
	if err != nil {
		// Fail closed: keep the previous topology snapshot instead of publishing an allow-all fallback.
		return nil
	}
	settings, err := s.store.GetTunnelSettings(dbCtx)
	if err != nil || settings == nil {
		def := store.DefaultTunnelSettings()
		settings = &def
	}

	policyBySite := make(map[string]store.SiteTunnelPolicy, len(policies))
	for _, p := range policies {
		policyBySite[p.SiteID] = p
	}

	connPrefsByID, err := s.store.ListAllSiteConnectionPreferences(dbCtx)
	if err != nil || connPrefsByID == nil {
		connPrefsByID = map[string]store.SiteConnectionPreferences{}
	}

	siteByID := make(map[string]store.Site, len(sites))
	for _, st := range sites {
		siteByID[st.ID] = st
	}

	var prevGen uint64
	if oldSnap != nil {
		prevGen = oldSnap.Generation
	}
	newSnap := &TopologySnapshot{
		Generation:  prevGen + 1,
		MaxHopDepth: settings.MaxHopDepth,
		Nodes:       make(map[string]*SiteProxyTopologyNode, len(sites)),
		Reverse:     make(map[string][]string),
	}

	for _, st := range sites {
		var epoch uint16
		if override, ok := policyEpochOverrides[st.ID]; ok {
			epoch = override
		} else if oldSnap != nil {
			if oldNode := oldSnap.Nodes[st.ID]; oldNode != nil {
				epoch = oldNode.PolicyEpoch
			}
		}

		var compiled *tunnel.CompiledPolicy
		maxStreams := store.DefaultSiteTunnelMaxConcurrentStreams
		if storedPol, ok := policyBySite[st.ID]; ok {
			maxStreams = storedPol.MaxConcurrentStreams
			if uiRules, parseErr := parseStoredPolicyRules(storedPol.RulesJSON); parseErr == nil {
				if _, cp, compErr := normalizeAndCompilePolicyRules(st.ID, storedPol.PolicyMode, epoch, uiRules, storedPol.MaxConcurrentStreams, storedPol.MaxStreamsPerClient); compErr == nil {
					compiled = cp
				}
			}
			if compiled == nil {
				// Fail closed on corrupt stored policy: prefer prior compiled policy, otherwise deny all.
				if oldSnap != nil && oldSnap.Nodes[st.ID] != nil && oldSnap.Nodes[st.ID].CompiledPolicy != nil {
					compiled = oldSnap.Nodes[st.ID].CompiledPolicy
				} else {
					compiled, _ = tunnel.CompilePolicy(tunnel.SitePolicy{
						SiteID:      st.ID,
						PolicyEpoch: epoch,
						Mode:        tunnel.PolicyModeAllowlist,
					})
				}
			}
		}
		if compiled == nil {
			compiled = tunnel.DefaultAllowAllPolicy(epoch)
		}

		node := &SiteProxyTopologyNode{
			SiteID:         st.ID,
			SiteName:       st.Name,
			Runtime:        st.Runtime,
			Endpoint:       strings.TrimSpace(st.Endpoint),
			ProxyURL:       strings.TrimSpace(st.ProxyURL),
			ProxySiteID:    strings.TrimSpace(st.ProxySiteID),
			Available:      siteIsAvailableForProxy(st),
			CompiledPolicy: compiled,
			PolicyEpoch:    epoch,
			MaxStreams:     maxStreams,
			RuntimeFlags:   runtimeFlagsFromSite(st),
		}
		newSnap.Nodes[st.ID] = node
		if node.ProxySiteID != "" {
			newSnap.Reverse[node.ProxySiteID] = append(newSnap.Reverse[node.ProxySiteID], st.ID)
		}
	}
	for hopID := range newSnap.Reverse {
		slices.Sort(newSnap.Reverse[hopID])
	}

	// Compute recursive RouteKey, ProxyChainIDs, RouteChain, and Depth for every node.
	var resolveNode func(id string, visiting map[string]bool) string
	resolveNode = func(id string, visiting map[string]bool) string {
		node := newSnap.Nodes[id]
		if node == nil {
			return ""
		}
		if node.RouteKey != "" {
			return node.RouteKey
		}
		if visiting[id] {
			return "cycle:" + id
		}
		visiting[id] = true
		defer delete(visiting, id)

		var upstreamRouteKey string
		if node.ProxySiteID != "" {
			if hopNode, exists := newSnap.Nodes[node.ProxySiteID]; exists && hopNode != nil {
				upstreamRouteKey = resolveNode(node.ProxySiteID, visiting)
			}
		}

		// Build upstream chain [ProxySiteID, next, ...] detecting any cycle explicitly.
		seen := map[string]bool{id: true}
		var upstreamIDs []string
		cursor := node.ProxySiteID
		for cursor != "" {
			if seen[cursor] {
				node.CycleDetected = true
				break
			}
			seen[cursor] = true
			hopNode := newSnap.Nodes[cursor]
			if hopNode == nil {
				break
			}
			upstreamIDs = append(upstreamIDs, cursor)
			cursor = hopNode.ProxySiteID
		}
		node.ProxyChainIDs = upstreamIDs
		node.Depth = len(upstreamIDs)
		node.RouteChain = make([]string, 0, 1+len(upstreamIDs))
		node.RouteChain = append(node.RouteChain, id)
		node.RouteChain = append(node.RouteChain, upstreamIDs...)

		st := siteByID[id]
		prefs := connPrefsByID[id]
		node.RouteKey = computeSiteRouteKey(st, prefs, upstreamRouteKey)
		return node.RouteKey
	}

	for _, st := range sites {
		resolveNode(st.ID, map[string]bool{})
	}

	s.topology.Store(newSnap)

	if oldSnap == nil {
		return nil
	}
	affected := make([]string, 0)
	for id, oldNode := range oldSnap.Nodes {
		newNode, ok := newSnap.Nodes[id]
		if !ok || newNode == nil || newNode.RouteKey != oldNode.RouteKey || newNode.Available != oldNode.Available {
			affected = append(affected, id)
		}
	}
	slices.Sort(affected)
	return affected
}

func computeSiteRouteKey(st store.Site, prefs store.SiteConnectionPreferences, upstreamRouteKey string) string {
	h := sha256.New()
	writePart := func(k, v string) {
		_, _ = h.Write([]byte(k))
		_, _ = h.Write([]byte{'='})
		_, _ = h.Write([]byte(v))
		_, _ = h.Write([]byte{0})
	}
	writePart("id", st.ID)
	writePart("runtime", st.Runtime)
	writePart("endpoint", strings.TrimSpace(st.Endpoint))
	writePart("proxy_url", strings.TrimSpace(st.ProxyURL))
	writePart("proxy_site_id", strings.TrimSpace(st.ProxySiteID))
	writePart("tls_verify", strconv.FormatBool(st.TLSVerify))
	writePart("ca_cert_pem", strings.TrimSpace(st.CACertPEM))
	writePart("tls_fingerprint", st.TLSFingerprint)
	writePart("tls_ja3", st.TLSJA3)
	writePart("psk_hex", strings.ToLower(strings.TrimSpace(st.PSKHex)))
	writePart("site_base_id_hex", strings.ToLower(strings.TrimSpace(st.SiteBaseIDHex)))
	writePart("traffic_profile_id", st.TrafficProfileID)
	writePart("traffic_profile_hash", st.TrafficProfileHash)
	writePart("relay_pipeline_id", strings.TrimSpace(st.RelayPipelineID))
	if st.RelayPipeline != nil {
		writePart("relay_pipeline_hash", strings.TrimSpace(st.RelayPipeline.SpecHash))
	}
	if len(st.RelayVars) > 0 {
		keys := make([]string, 0, len(st.RelayVars))
		for k := range st.RelayVars {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			writePart("relay_var:"+k, st.RelayVars[k])
		}
	}
	writePart("available", strconv.FormatBool(siteIsAvailableForProxy(st)))
	writePart("op_urls", strings.Join(prefs.OperationURLs, ","))
	writePart("upload_urls", strings.Join(prefs.UploadURLs, ","))
	writePart("route_strategy", prefs.Strategy)
	if len(st.CustomHeaders) > 0 {
		keys := make([]string, 0, len(st.CustomHeaders))
		for k := range st.CustomHeaders {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			writePart("hdr:"+k, st.CustomHeaders[k])
		}
	}
	if len(st.CustomQueryParams) > 0 {
		keys := make([]string, 0, len(st.CustomQueryParams))
		for k := range st.CustomQueryParams {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			writePart("qry:"+k, st.CustomQueryParams[k])
		}
	}
	writePart("upstream", upstreamRouteKey)
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func (s *Service) invalidateAffectedTopologyBranches(ctx context.Context, affectedSiteIDs []string) {
	if len(affectedSiteIDs) == 0 {
		return
	}
	for _, id := range affectedSiteIDs {
		s.unregisterSiteEvictIdle(id)
		if s.sessions != nil {
			s.sessions.RevokeSite(id)
		}
		if s.tunnels != nil {
			s.tunnels.InvalidateHop(id)
		}
		if s.tunnelProxies != nil {
			s.tunnelProxies.InvalidateOutlet(id)
		}
		if s.reverseTunnels != nil {
			s.reverseTunnels.InvalidateSite(id)
		}
		if s.transfers != nil {
			s.transfers.CancelSite(id, "transfer canceled because site proxy topology changed")
		}
		s.cleanupSiteDatabase(ctx, id)
	}
}

func (s *Service) registerSiteEvictIdle(siteID, hopSiteID, routeKey string, sess session.EndpointSession) {
	if s == nil || s.tunnels == nil {
		return
	}
	if strings.TrimSpace(hopSiteID) == "" || sess == nil {
		s.unregisterSiteEvictIdle(siteID)
		return
	}
	s.mu.Lock()
	if s.evictUnsubs == nil {
		s.evictUnsubs = make(map[string]siteEvictSub)
	}
	if cur, ok := s.evictUnsubs[siteID]; ok && cur.hopSiteID == hopSiteID && cur.routeKey == routeKey && cur.sess == sess {
		s.mu.Unlock()
		return
	}
	old, hadOld := s.evictUnsubs[siteID]
	delete(s.evictUnsubs, siteID)
	s.mu.Unlock()

	if hadOld && old.unsub != nil {
		old.unsub()
	}

	unsub := s.tunnels.RegisterEvictIdle(hopSiteID, sess.CloseIdleConnections)
	s.mu.Lock()
	if s.evictUnsubs == nil {
		s.evictUnsubs = make(map[string]siteEvictSub)
	}
	if prev, exists := s.evictUnsubs[siteID]; exists && prev.unsub != nil {
		prev.unsub()
	}
	s.evictUnsubs[siteID] = siteEvictSub{
		hopSiteID: hopSiteID,
		routeKey:  routeKey,
		sess:      sess,
		unsub:     unsub,
	}
	s.mu.Unlock()
}

func (s *Service) unregisterSiteEvictIdle(siteID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	old, ok := s.evictUnsubs[siteID]
	if ok {
		delete(s.evictUnsubs, siteID)
	}
	s.mu.Unlock()
	if ok && old.unsub != nil {
		old.unsub()
	}
}

func (s *Service) clearAllEvictIdle() {
	if s == nil {
		return
	}
	s.mu.Lock()
	all := make([]func(), 0, len(s.evictUnsubs))
	for _, sub := range s.evictUnsubs {
		if sub.unsub != nil {
			all = append(all, sub.unsub)
		}
	}
	clear(s.evictUnsubs)
	s.mu.Unlock()
	for _, fn := range all {
		fn()
	}
}

// ==================== Graph Validation ====================

func (s *Service) validateProxySiteTarget(snap *TopologySnapshot, selfSiteID, proxySiteID string) error {
	proxySiteID = strings.TrimSpace(proxySiteID)
	if proxySiteID == "" {
		return nil
	}
	if selfSiteID != "" && proxySiteID == selfSiteID {
		return &tunnel.Error{Code: tunnel.CodeProxyChainCycle, Message: "site cannot reference itself as proxy"}
	}
	if snap == nil {
		return &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", proxySiteID)}
	}
	hopNode := snap.Nodes[proxySiteID]
	if hopNode == nil {
		return &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", proxySiteID)}
	}
	if !isTunnelCapableRuntime(hopNode.Runtime) {
		return &tunnel.Error{Code: tunnel.CodeProxySiteUnsupported, Message: fmt.Sprintf("runtime %q cannot act as a tunnel proxy hop", hopNode.Runtime)}
	}
	if carrier.IsDubboEndpoint(hopNode.Endpoint) {
		return &tunnel.Error{Code: tunnel.CodeProxySiteUnsupported, Message: "dubbo:// endpoints support unary requests only and cannot act as a tunnel proxy hop"}
	}
	if !hopNode.Available {
		return &tunnel.Error{Code: tunnel.CodeProxySiteUnavailable, Message: fmt.Sprintf("proxy site %q is unavailable", proxySiteID)}
	}

	maxDepth := snap.MaxHopDepth
	if maxDepth <= 0 {
		maxDepth = store.DefaultTunnelMaxHopDepth
	}

	// Walk upstream from proxySiteID to check cycles and depth.
	seen := map[string]bool{}
	if selfSiteID != "" {
		seen[selfSiteID] = true
	}
	upstreamDepth := 0
	cursor := proxySiteID
	for cursor != "" {
		if seen[cursor] {
			return &tunnel.Error{Code: tunnel.CodeProxyChainCycle, Message: "proxy chain contains a cycle"}
		}
		seen[cursor] = true
		node := snap.Nodes[cursor]
		if node == nil {
			return &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: fmt.Sprintf("upstream proxy site %q not found", cursor)}
		}
		if cursor != proxySiteID {
			if !isTunnelCapableRuntime(node.Runtime) {
				return &tunnel.Error{Code: tunnel.CodeProxySiteUnsupported, Message: fmt.Sprintf("upstream proxy runtime %q cannot act as a tunnel proxy hop", node.Runtime)}
			}
			if carrier.IsDubboEndpoint(node.Endpoint) {
				return &tunnel.Error{Code: tunnel.CodeProxySiteUnsupported, Message: "dubbo:// endpoints support unary requests only and cannot act as a tunnel proxy hop"}
			}
			if !node.Available {
				return &tunnel.Error{Code: tunnel.CodeProxySiteUnavailable, Message: fmt.Sprintf("upstream proxy site %q is unavailable", cursor)}
			}
		}
		upstreamDepth++
		if upstreamDepth > maxDepth {
			return &tunnel.Error{Code: tunnel.CodeProxyChainTooDeep, Message: fmt.Sprintf("proxy chain depth %d exceeds max_hop_depth %d", upstreamDepth, maxDepth)}
		}
		cursor = node.ProxySiteID
	}

	// If selfSiteID has downstream dependents, ensure none of them would exceed maxDepth.
	if selfSiteID != "" {
		maxDescendantDepth := maxDownstreamDepth(snap, selfSiteID, map[string]bool{})
		if maxDescendantDepth+upstreamDepth > maxDepth {
			return &tunnel.Error{
				Code:    tunnel.CodeProxyChainTooDeep,
				Message: fmt.Sprintf("updating proxy_site_id would make downstream chain depth %d exceed max_hop_depth %d", maxDescendantDepth+upstreamDepth, maxDepth),
			}
		}
	}
	return nil
}

func maxDownstreamDepth(snap *TopologySnapshot, siteID string, visiting map[string]bool) int {
	if snap == nil || visiting[siteID] {
		return 0
	}
	visiting[siteID] = true
	defer delete(visiting, siteID)
	best := 0
	for _, child := range snap.Reverse[siteID] {
		d := 1 + maxDownstreamDepth(snap, child, visiting)
		if d > best {
			best = d
		}
	}
	return best
}

func (s *Service) checkSiteInUseAsProxyLocked(ctx context.Context, siteID string) error {
	siteID = strings.TrimSpace(siteID)
	if siteID == "" {
		return nil
	}
	sites, err := s.store.ListSites(ctx, true)
	if err != nil {
		return err
	}
	refSites := []store.SiteRef{}
	for _, st := range sites {
		if strings.TrimSpace(st.ProxySiteID) == siteID {
			refSites = append(refSites, store.SiteRef{ID: st.ID, Name: st.Name})
		}
	}
	proxies, err := s.store.ListTunnelProxies(ctx)
	if err != nil {
		return err
	}
	refProxies := []store.ProxyRef{}
	for _, p := range proxies {
		if strings.TrimSpace(p.OutletSiteID) == siteID {
			refProxies = append(refProxies, store.ProxyRef{ID: p.ID, Name: p.Name})
		}
	}
	if len(refSites) > 0 || len(refProxies) > 0 {
		return &store.SiteInUseAsProxyError{
			SiteID:             siteID,
			ReferencingSites:   refSites,
			ReferencingProxies: refProxies,
		}
	}
	return nil
}

// ==================== Policy Rule Normalization & Compilation ====================

func parseStoredPolicyRules(rawJSON string) ([]TunnelPolicyRule, error) {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" || trimmed == "[]" {
		return []TunnelPolicyRule{}, nil
	}
	var rules []TunnelPolicyRule
	if err := json.Unmarshal([]byte(trimmed), &rules); err != nil {
		return nil, err
	}
	if rules == nil {
		rules = []TunnelPolicyRule{}
	}
	return rules, nil
}

func normalizeAndCompilePolicyRules(
	siteID, mode string,
	epoch uint16,
	rawRules []TunnelPolicyRule,
	maxConcurrent, maxPerClient int,
) ([]TunnelPolicyRule, *tunnel.CompiledPolicy, error) {
	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode == "" {
		normMode = store.TunnelPolicyModeAllowAll
	}
	switch normMode {
	case store.TunnelPolicyModeAllowAll, store.TunnelPolicyModeAllowlist, store.TunnelPolicyModeDenylist:
	default:
		return nil, nil, &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: fmt.Sprintf("unsupported policy_mode %q", mode)}
	}

	normalized := make([]TunnelPolicyRule, 0, len(rawRules))
	wireRules := make([]tunnel.PolicyRule, 0, len(rawRules))

	for _, r := range rawRules {
		action := strings.ToLower(strings.TrimSpace(r.Action))
		if action == "" {
			if normMode == store.TunnelPolicyModeAllowlist {
				action = "allow"
			} else {
				action = "deny"
			}
		}
		if action != "allow" && action != "deny" {
			return nil, nil, &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: fmt.Sprintf("invalid policy rule action %q", r.Action)}
		}
		note := strings.TrimSpace(r.Note)

		// Support legacy {action, type, value} input as well as UI {action, target, ports?, note?}.
		if strings.TrimSpace(r.Type) != "" {
			ruleType := strings.ToLower(strings.TrimSpace(r.Type))
			val := strings.TrimSpace(r.Value)
			if val == "" {
				return nil, nil, &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: "policy rule value cannot be empty"}
			}
			wireRules = append(wireRules, tunnel.PolicyRule{
				Action: action,
				Type:   ruleType,
				Value:  val,
				Ports:  strings.TrimSpace(r.Ports),
			})
			if ruleType == "port" {
				normalized = append(normalized, TunnelPolicyRule{
					Action: action,
					Target: "",
					Ports:  val,
					Note:   note,
				})
			} else {
				normalized = append(normalized, TunnelPolicyRule{
					Action: action,
					Target: val,
					Ports:  strings.TrimSpace(r.Ports),
					Note:   note,
				})
			}
			continue
		}

		target := strings.TrimSpace(r.Target)
		ports := strings.TrimSpace(r.Ports)
		if target == "" && ports == "" {
			return nil, nil, &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: "policy rule requires target or ports"}
		}

		if target != "" && target != "*" {
			ruleType := "domain"
			if strings.Contains(target, "/") {
				ruleType = "cidr"
			} else if _, err := netip.ParseAddr(target); err == nil {
				ruleType = "ip"
			}
			wireRules = append(wireRules, tunnel.PolicyRule{
				Action: action,
				Type:   ruleType,
				Value:  target,
				Ports:  ports,
			})
		} else if ports != "" {
			parts := strings.Split(ports, ",")
			addedPort := false
			for _, part := range parts {
				tok := strings.TrimSpace(part)
				if tok == "" {
					continue
				}
				wireRules = append(wireRules, tunnel.PolicyRule{
					Action: action,
					Type:   "port",
					Value:  tok,
				})
				addedPort = true
			}
			if !addedPort {
				return nil, nil, &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: fmt.Sprintf("invalid ports specification %q", ports)}
			}
		}

		normalized = append(normalized, TunnelPolicyRule{
			Action: action,
			Target: target,
			Ports:  ports,
			Note:   note,
		})
	}

	compiled, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:               siteID,
		PolicyEpoch:          epoch,
		Mode:                 normMode,
		Rules:                wireRules,
		MaxConcurrentStreams: maxConcurrent,
		MaxStreamsPerClient:  maxPerClient,
	})
	if err != nil {
		return nil, nil, err
	}
	return normalized, compiled, nil
}

// ==================== Tunnel Settings Service Methods ====================

func (s *Service) GetTunnelSettings(ctx context.Context) (*store.TunnelSettings, error) {
	return s.store.GetTunnelSettings(ctx)
}

func (s *Service) UpdateTunnelSettings(ctx context.Context, actor Actor, settings store.TunnelSettings) (*store.TunnelSettings, error) {
	normAllowedHosts, err := store.NormalizeTunnelAllowedListenHosts(settings.AllowedListenHosts)
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrInvalidInput, err)
		s.logActivity(ctx, actor, "tunnel.settings.update", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	settings.AllowedListenHosts = normAllowedHosts

	if err := tunnel.ValidateTunnelSettings(storeToTunnelSettings(settings)); err != nil {
		s.logActivity(ctx, actor, "tunnel.settings.update", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	if err := store.ValidateTunnelSettings(settings); err != nil {
		err = fmt.Errorf("%w: %w", ErrInvalidInput, err)
		s.logActivity(ctx, actor, "tunnel.settings.update", "", "", "deny", errorCodeOf(err))
		return nil, err
	}

	s.topologyWriteMu.Lock()
	saved, err := s.store.UpsertTunnelSettings(ctx, settings)
	if err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "tunnel.settings.update", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	if s.tunnelProxies != nil {
		s.tunnelProxies.SetAllowedListenHosts(saved.AllowedListenHosts)
	}
	if s.tunnels != nil {
		_ = s.tunnels.UpdateSettings(storeToTunnelSettings(*saved))
	}
	_ = s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.logActivityWithDetails(ctx, actor, "tunnel.settings.update", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated workspace tunnel settings",
		Params: map[string]any{
			"default_connect_timeout_ms": saved.DefaultConnectTimeoutMS,
			"default_idle_timeout_ms":    saved.DefaultIdleTimeoutMS,
			"max_hop_depth":              saved.MaxHopDepth,
			"global_max_streams":         saved.GlobalMaxStreams,
			"auto_upgrade_site_proxy":    saved.AutoUpgradeSiteProxy,
			"drain_timeout_ms":           saved.DrainTimeoutMS,
			"allowed_listen_hosts":       saved.AllowedListenHosts,
		},
	})
	return saved, nil
}

func (s *Service) syncTunnelProxyAllowedHosts(ctx context.Context) []string {
	if s == nil || s.store == nil {
		return []string{}
	}
	settings, err := s.store.GetTunnelSettings(ctx)
	if err != nil || settings == nil {
		def := store.DefaultTunnelSettings()
		settings = &def
	}
	hosts := settings.AllowedListenHosts
	if hosts == nil {
		hosts = []string{}
	}
	if s.tunnelProxies != nil {
		s.tunnelProxies.SetAllowedListenHosts(hosts)
	}
	return hosts
}

// ==================== Site Tunnel Policy Service Methods ====================

func (s *Service) GetSiteTunnelPolicy(ctx context.Context, siteID string) (*SiteTunnelPolicy, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	stored, err := s.store.GetSiteTunnelPolicy(ctx, siteID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			def := store.DefaultSiteTunnelPolicy(siteID)
			return &SiteTunnelPolicy{
				SiteID:               def.SiteID,
				PolicyMode:           def.PolicyMode,
				Rules:                []TunnelPolicyRule{},
				MaxConcurrentStreams: def.MaxConcurrentStreams,
				MaxStreamsPerClient:  def.MaxStreamsPerClient,
			}, nil
		}
		return nil, err
	}
	rules, err := parseStoredPolicyRules(stored.RulesJSON)
	if err != nil {
		return nil, err
	}
	// Normalize legacy {type,value} if any were stored directly in DB.
	normalized, _, compErr := normalizeAndCompilePolicyRules(stored.SiteID, stored.PolicyMode, 0, rules, stored.MaxConcurrentStreams, stored.MaxStreamsPerClient)
	if compErr == nil {
		rules = normalized
	}
	return &SiteTunnelPolicy{
		SiteID:               stored.SiteID,
		PolicyMode:           stored.PolicyMode,
		Rules:                rules,
		MaxConcurrentStreams: stored.MaxConcurrentStreams,
		MaxStreamsPerClient:  stored.MaxStreamsPerClient,
		UpdatedAt:            stored.UpdatedAt,
	}, nil
}

func (s *Service) UpsertSiteTunnelPolicy(ctx context.Context, actor Actor, siteID string, in SiteTunnelPolicyInput) (*SiteTunnelPolicy, error) {
	siteID = strings.TrimSpace(siteID)
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "site.tunnel_policy.update", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}

	mode := strings.ToLower(strings.TrimSpace(in.PolicyMode))
	if mode == "" {
		mode = store.TunnelPolicyModeAllowAll
	}
	maxConcurrent := in.MaxConcurrentStreams
	if maxConcurrent == 0 {
		maxConcurrent = store.DefaultSiteTunnelMaxConcurrentStreams
	}
	maxPerClient := in.MaxStreamsPerClient
	if maxPerClient == 0 {
		maxPerClient = min(store.DefaultSiteTunnelMaxStreamsPerClient, maxConcurrent)
	}

	// Pre-validate rules before acquiring topologyWriteMu.
	normalizedRules, _, err := normalizeAndCompilePolicyRules(siteID, mode, 1, in.Rules, maxConcurrent, maxPerClient)
	if err != nil {
		s.logActivity(ctx, actor, "site.tunnel_policy.update", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	rulesBytes, err := json.Marshal(normalizedRules)
	if err != nil {
		return nil, err
	}
	record := store.SiteTunnelPolicy{
		SiteID:               siteID,
		PolicyMode:           mode,
		RulesJSON:            string(rulesBytes),
		MaxConcurrentStreams: maxConcurrent,
		MaxStreamsPerClient:  maxPerClient,
	}
	if err := store.ValidateSiteTunnelPolicy(record); err != nil {
		err = &tunnel.Error{Code: tunnel.CodeInvalidArgument, Message: err.Error(), Err: err}
		s.logActivity(ctx, actor, "site.tunnel_policy.update", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}

	s.topologyWriteMu.Lock()
	epoch := s.nextPolicyEpoch()
	saved, err := s.store.UpsertSiteTunnelPolicy(ctx, record)
	if err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "site.tunnel_policy.update", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	_ = s.rebuildTopologySnapshotLocked(ctx, map[string]uint16{siteID: epoch})
	s.topologyWriteMu.Unlock()

	// Push latest snapshot POLICY_SYNC to active mux session serialized per site without dropping valid streams.
	s.syncActiveMuxPolicy(ctx, siteID)
	s.notifySiteChanged(siteID)
	for _, downstreamID := range s.downstreamSiteIDs(siteID) {
		s.notifySiteChanged(downstreamID)
	}

	s.logActivityWithDetails(ctx, actor, "site.tunnel_policy.update", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated site tunnel egress policy",
		Params: map[string]any{
			"policy_mode":            saved.PolicyMode,
			"rules_count":            len(normalizedRules),
			"max_concurrent_streams": saved.MaxConcurrentStreams,
			"max_streams_per_client": saved.MaxStreamsPerClient,
			"policy_epoch":           epoch,
		},
	})
	return &SiteTunnelPolicy{
		SiteID:               saved.SiteID,
		PolicyMode:           saved.PolicyMode,
		Rules:                normalizedRules,
		MaxConcurrentStreams: saved.MaxConcurrentStreams,
		MaxStreamsPerClient:  saved.MaxStreamsPerClient,
		UpdatedAt:            saved.UpdatedAt,
	}, nil
}

func (s *Service) DeleteSiteTunnelPolicy(ctx context.Context, actor Actor, siteID string) (*SiteTunnelPolicy, error) {
	siteID = strings.TrimSpace(siteID)
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "site.tunnel_policy.delete", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}

	s.topologyWriteMu.Lock()
	epoch := s.nextPolicyEpoch()
	if err := s.store.DeleteSiteTunnelPolicy(ctx, siteID); err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "site.tunnel_policy.delete", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	_ = s.rebuildTopologySnapshotLocked(ctx, map[string]uint16{siteID: epoch})
	s.topologyWriteMu.Unlock()

	s.syncActiveMuxPolicy(ctx, siteID)
	s.notifySiteChanged(siteID)
	for _, downstreamID := range s.downstreamSiteIDs(siteID) {
		s.notifySiteChanged(downstreamID)
	}

	s.logActivityWithDetails(ctx, actor, "site.tunnel_policy.delete", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Reset site tunnel policy to allow_all",
		Params:  map[string]any{"policy_epoch": epoch},
	})
	def := store.DefaultSiteTunnelPolicy(siteID)
	return &SiteTunnelPolicy{
		SiteID:               def.SiteID,
		PolicyMode:           def.PolicyMode,
		Rules:                []TunnelPolicyRule{},
		MaxConcurrentStreams: def.MaxConcurrentStreams,
		MaxStreamsPerClient:  def.MaxStreamsPerClient,
	}, nil
}

func (s *Service) downstreamSiteIDs(hopID string) []string {
	snap := s.topology.Load()
	if snap == nil {
		return nil
	}
	var out []string
	visited := map[string]bool{hopID: true}
	queue := append([]string(nil), snap.Reverse[hopID]...)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		out = append(out, cur)
		queue = append(queue, snap.Reverse[cur]...)
	}
	return out
}

func (s *Service) syncActiveMuxPolicy(ctx context.Context, siteID string) {
	if s == nil || s.sessions == nil {
		return
	}
	s.policySyncMu.Lock()
	defer s.policySyncMu.Unlock()

	hop, ok := s.ResolveHop(siteID)
	if !ok || hop == nil || hop.CompiledPolicy == nil || len(hop.CompiledPolicy.BinaryPayload) == 0 {
		return
	}
	sess, ok := s.sessions.GetSession(siteID)
	if !ok || sess == nil {
		return
	}
	ms := sess.MuxSession()
	if ms == nil || ms.IsClosed() {
		return
	}
	syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := ms.SendPolicySync(syncCtx, hop.CompiledPolicy.BinaryPayload); err != nil {
		s.logActivityWithDetails(context.Background(), AdminActor(), "site.tunnel_policy.sync", siteID, "", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "POLICY_SYNC failed on active mux session",
			Params: map[string]any{
				"policy_epoch": hop.CompiledPolicy.Epoch,
			},
			Result: errorResultDetails(err),
		})
	}
}

// ==================== Tunnel Proxy Listener CRUD & Lifecycle ====================

func buildTunnelProxyEndpointURL(scheme, listenAddr, username, password string) string {
	u := &url.URL{
		Scheme: scheme,
		Host:   listenAddr,
	}
	if username != "" || password != "" {
		u.User = url.UserPassword(username, password)
	}
	return u.String()
}

func (s *Service) mergeTunnelProxyView(cfg store.TunnelProxy) TunnelProxyView {
	v := TunnelProxyView{
		ID:                   cfg.ID,
		Name:                 cfg.Name,
		OutletSiteID:         cfg.OutletSiteID,
		ListenHost:           cfg.ListenHost,
		ListenPort:           cfg.ListenPort,
		ProxyUsername:        cfg.ProxyUsername,
		ProxyPassword:        cfg.ProxyPassword,
		OwnerTokenID:         cfg.OwnerTokenID,
		AutoStart:            cfg.AutoStart,
		ConnectTimeoutMS:     cfg.ConnectTimeoutMS,
		IdleTimeoutMS:        cfg.IdleTimeoutMS,
		MaxConcurrentStreams: cfg.MaxConcurrentStreams,
		CreatedAt:            cfg.CreatedAt,
		UpdatedAt:            cfg.UpdatedAt,
	}
	if s.tunnelProxies != nil {
		if st, ok := s.tunnelProxies.Status(cfg.ID); ok {
			v.Running = st.Running
			v.BoundPort = st.BoundPort
			v.ActiveStreams = st.ActiveStreams
			v.TotalDials = st.TotalDials
			v.FailedDials = st.FailedDials
			v.BytesIn = st.BytesIn
			v.BytesOut = st.BytesOut
			v.LastError = st.LastError
		}
	}
	effectivePort := cfg.ListenPort
	if v.Running && v.BoundPort > 0 {
		effectivePort = v.BoundPort
	}
	v.ListenAddr = net.JoinHostPort(cfg.ListenHost, strconv.Itoa(effectivePort))
	if effectivePort > 0 {
		v.SOCKS5URL = buildTunnelProxyEndpointURL("socks5h", v.ListenAddr, cfg.ProxyUsername, cfg.ProxyPassword)
		v.HTTPProxyURL = buildTunnelProxyEndpointURL("http", v.ListenAddr, cfg.ProxyUsername, cfg.ProxyPassword)
	}
	return v
}

func (s *Service) prepareTunnelProxyConfig(ctx context.Context, id string, in TunnelProxyInput) (store.TunnelProxy, error) {
	allowedHosts := s.syncTunnelProxyAllowedHosts(ctx)
	connectTimeout := in.ConnectTimeoutMS
	idleTimeout := in.IdleTimeoutMS
	if connectTimeout == 0 || idleTimeout == 0 {
		settings, err := s.store.GetTunnelSettings(ctx)
		if err != nil || settings == nil {
			def := store.DefaultTunnelSettings()
			settings = &def
		}
		if connectTimeout == 0 {
			connectTimeout = settings.DefaultConnectTimeoutMS
		}
		if idleTimeout == 0 {
			idleTimeout = settings.DefaultIdleTimeoutMS
		}
	}
	maxStreams := in.MaxConcurrentStreams
	if maxStreams == 0 {
		maxStreams = store.DefaultSiteTunnelMaxConcurrentStreams
	}
	listenHost := strings.TrimSpace(in.ListenHost)
	if listenHost == "" {
		listenHost = "127.0.0.1"
	}
	proxyUsername := strings.TrimSpace(in.ProxyUsername)
	proxyPassword := in.ProxyPassword
	if (!store.IsLoopbackTunnelListenHost(listenHost) || in.GenerateAuth) && proxyUsername == "" && proxyPassword == "" {
		proxyUsername = "noone_" + randomHex(6)
		proxyPassword = randomHex(16)
	}
	cfg := store.TunnelProxy{
		ID:                   strings.TrimSpace(id),
		Name:                 strings.TrimSpace(in.Name),
		OutletSiteID:         strings.TrimSpace(in.OutletSiteID),
		ListenHost:           listenHost,
		ListenPort:           in.ListenPort,
		AutoStart:            in.AutoStart,
		ConnectTimeoutMS:     connectTimeout,
		IdleTimeoutMS:        idleTimeout,
		MaxConcurrentStreams: maxStreams,
		ProxyUsername:        proxyUsername,
		ProxyPassword:        proxyPassword,
		OwnerTokenID:         strings.TrimSpace(in.OwnerTokenID),
	}
	if err := tunnelproxy.ValidateConfigWithAllowlist(cfg, allowedHosts); err != nil {
		return store.TunnelProxy{}, err
	}
	if err := store.ValidateTunnelProxyWithAllowedHosts(cfg, allowedHosts); err != nil {
		return store.TunnelProxy{}, fmt.Errorf("%w: %w", tunnelproxy.ErrInvalidConfig, err)
	}
	if !store.IsLoopbackTunnelListenHost(cfg.ListenHost) {
		if addr, parseErr := netip.ParseAddr(cfg.ListenHost); parseErr == nil {
			cfg.ListenHost = addr.String()
		}
	}
	return cfg, nil
}

func (s *Service) GetTunnelProxy(ctx context.Context, id string) (*TunnelProxyView, error) {
	cfg, err := s.store.GetTunnelProxy(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, store.ErrNotFound
	}
	view := s.mergeTunnelProxyView(*cfg)
	return &view, nil
}

func (s *Service) ListTunnelProxies(ctx context.Context) ([]TunnelProxyView, error) {
	items, err := s.store.ListTunnelProxies(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TunnelProxyView, 0, len(items))
	for _, cfg := range items {
		out = append(out, s.mergeTunnelProxyView(cfg))
	}
	return out, nil
}

func (s *Service) CreateTunnelProxy(ctx context.Context, actor Actor, in TunnelProxyInput) (*TunnelProxyView, error) {
	id := newID("tproxy")
	cfg, err := s.prepareTunnelProxyConfig(ctx, id, in)
	if err != nil {
		s.logActivity(ctx, actor, "tunnel_proxy.create", "", "", "deny", errorCodeOf(err))
		return nil, err
	}

	s.topologyWriteMu.Lock()
	snap := s.topology.Load()
	if err := s.validateProxySiteTarget(snap, "", cfg.OutletSiteID); err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "tunnel_proxy.create", cfg.OutletSiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	created, err := s.store.CreateTunnelProxy(ctx, cfg)
	s.topologyWriteMu.Unlock()
	if err != nil {
		s.logActivity(ctx, actor, "tunnel_proxy.create", cfg.OutletSiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}

	if created.AutoStart && s.tunnelProxies != nil {
		if _, startErr := s.tunnelProxies.Start(ctx, *created); startErr != nil {
			_ = s.store.DeleteTunnelProxy(ctx, created.ID)
			s.logActivity(ctx, actor, "tunnel_proxy.create", created.OutletSiteID, "", "deny", errorCodeOf(startErr))
			return nil, startErr
		}
	}

	view := s.mergeTunnelProxyView(*created)
	s.logActivityWithDetails(ctx, actor, "tunnel_proxy.create", created.OutletSiteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Created local tunnel proxy listener",
		Params: map[string]any{
			"proxy_id":       created.ID,
			"name":           created.Name,
			"outlet_site_id": created.OutletSiteID,
			"listen_host":    created.ListenHost,
			"listen_port":    created.ListenPort,
			"auto_start":     created.AutoStart,
		},
		Result: map[string]any{
			"running":    view.Running,
			"bound_port": view.BoundPort,
		},
	})
	return &view, nil
}

func (s *Service) UpdateTunnelProxy(ctx context.Context, actor Actor, id string, in TunnelProxyInput) (*TunnelProxyView, error) {
	id = strings.TrimSpace(id)
	s.topologyWriteMu.Lock()
	existing, err := s.store.GetTunnelProxy(ctx, id)
	if err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "tunnel_proxy.update", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	if strings.TrimSpace(in.OwnerTokenID) == "" {
		in.OwnerTokenID = existing.OwnerTokenID
	}
	targetHost := strings.TrimSpace(in.ListenHost)
	if targetHost == "" {
		targetHost = "127.0.0.1"
	}
	if !store.IsLoopbackTunnelListenHost(targetHost) &&
		strings.TrimSpace(in.ProxyUsername) == "" &&
		in.ProxyPassword == "" &&
		!in.GenerateAuth &&
		existing.ProxyUsername != "" &&
		existing.ProxyPassword != "" {
		in.ProxyUsername = existing.ProxyUsername
		in.ProxyPassword = existing.ProxyPassword
	}
	cfg, err := s.prepareTunnelProxyConfig(ctx, id, in)
	if err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "tunnel_proxy.update", existing.OutletSiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}

	snap := s.topology.Load()
	if err := s.validateProxySiteTarget(snap, "", cfg.OutletSiteID); err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "tunnel_proxy.update", cfg.OutletSiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	updated, err := s.store.UpdateTunnelProxy(ctx, cfg)
	if err != nil {
		s.topologyWriteMu.Unlock()
		s.logActivity(ctx, actor, "tunnel_proxy.update", cfg.OutletSiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}

	if s.tunnelProxies != nil {
		if _, running := s.tunnelProxies.Status(updated.ID); running {
			if _, updErr := s.tunnelProxies.Update(ctx, *updated); updErr != nil {
				// Restore previous DB config inside the same topologyWriteMu critical section.
				_, _ = s.store.UpdateTunnelProxy(context.Background(), *existing)
				s.topologyWriteMu.Unlock()
				s.logActivity(ctx, actor, "tunnel_proxy.update", updated.OutletSiteID, "", "deny", errorCodeOf(updErr))
				return nil, updErr
			}
		}
	}
	s.topologyWriteMu.Unlock()

	view := s.mergeTunnelProxyView(*updated)
	s.logActivityWithDetails(ctx, actor, "tunnel_proxy.update", updated.OutletSiteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated local tunnel proxy listener",
		Params: map[string]any{
			"proxy_id":       updated.ID,
			"name":           updated.Name,
			"outlet_site_id": updated.OutletSiteID,
			"listen_host":    updated.ListenHost,
			"listen_port":    updated.ListenPort,
			"auto_start":     updated.AutoStart,
		},
		Result: map[string]any{
			"running":    view.Running,
			"bound_port": view.BoundPort,
		},
	})
	return &view, nil
}

func (s *Service) DeleteTunnelProxy(ctx context.Context, actor Actor, id string) error {
	id = strings.TrimSpace(id)
	existing, err := s.store.GetTunnelProxy(ctx, id)
	if err != nil {
		s.logActivity(ctx, actor, "tunnel_proxy.delete", "", "", "deny", errorCodeOf(err))
		return err
	}
	if s.tunnelProxies != nil {
		_ = s.tunnelProxies.Delete(id)
	}
	if err := s.store.DeleteTunnelProxy(ctx, id); err != nil {
		s.logActivity(ctx, actor, "tunnel_proxy.delete", existing.OutletSiteID, "", "deny", errorCodeOf(err))
		return err
	}
	s.logActivityWithDetails(ctx, actor, "tunnel_proxy.delete", existing.OutletSiteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted local tunnel proxy listener",
		Params: map[string]any{
			"proxy_id":       existing.ID,
			"name":           existing.Name,
			"outlet_site_id": existing.OutletSiteID,
		},
	})
	return nil
}

func (s *Service) CleanupTunnelProxiesForOwnerToken(ctx context.Context, ownerTokenID string) (int, error) {
	if s == nil || s.store == nil {
		return 0, nil
	}
	ownerTokenID = strings.TrimSpace(ownerTokenID)
	if ownerTokenID == "" {
		return 0, nil
	}
	items, err := s.store.ListTunnelProxiesByOwnerToken(ctx, ownerTokenID)
	if err != nil {
		return 0, err
	}
	cleaned := 0
	for _, item := range items {
		if s.tunnelProxies != nil {
			_ = s.tunnelProxies.Delete(item.ID)
		}
		if err := s.store.DeleteTunnelProxy(ctx, item.ID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return cleaned, err
		}
		cleaned++
		s.logActivityWithDetails(ctx, AdminActor(), "tunnel_proxy.delete", item.OutletSiteID, "", "allow", "ok", &store.ActivityDetails{
			Summary: "Cleaned up tunnel proxy owned by revoked or expired MCP token",
			Params: map[string]any{
				"proxy_id":       item.ID,
				"owner_token_id": ownerTokenID,
			},
		})
	}
	return cleaned, nil
}

func (s *Service) StartTunnelProxy(ctx context.Context, actor Actor, id string) (*TunnelProxyView, error) {
	id = strings.TrimSpace(id)
	cfg, err := s.store.GetTunnelProxy(ctx, id)
	if err != nil {
		s.logActivity(ctx, actor, "tunnel_proxy.start", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	if err := s.validateProxySiteTarget(s.topology.Load(), "", cfg.OutletSiteID); err != nil {
		s.logActivity(ctx, actor, "tunnel_proxy.start", cfg.OutletSiteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	if s.tunnelProxies == nil {
		return nil, fmt.Errorf("%w: tunnel proxy manager not initialized", ErrInvalidInput)
	}
	s.syncTunnelProxyAllowedHosts(ctx)
	if _, err := s.tunnelProxies.Start(ctx, *cfg); err != nil {
		s.logActivity(ctx, actor, "tunnel_proxy.start", cfg.OutletSiteID, "", "allow", errorCodeOf(err))
		return nil, err
	}
	view := s.mergeTunnelProxyView(*cfg)
	s.logActivityWithDetails(ctx, actor, "tunnel_proxy.start", cfg.OutletSiteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Started local tunnel proxy listener",
		Params: map[string]any{
			"proxy_id":       cfg.ID,
			"outlet_site_id": cfg.OutletSiteID,
			"listen_host":    cfg.ListenHost,
			"listen_port":    cfg.ListenPort,
		},
		Result: map[string]any{
			"bound_port": view.BoundPort,
			"running":    view.Running,
		},
	})
	return &view, nil
}

func (s *Service) StopTunnelProxy(ctx context.Context, actor Actor, id string) (*TunnelProxyView, error) {
	id = strings.TrimSpace(id)
	cfg, err := s.store.GetTunnelProxy(ctx, id)
	if err != nil {
		s.logActivity(ctx, actor, "tunnel_proxy.stop", "", "", "deny", errorCodeOf(err))
		return nil, err
	}
	if s.tunnelProxies != nil {
		_ = s.tunnelProxies.Stop(id)
	}
	view := s.mergeTunnelProxyView(*cfg)
	s.logActivityWithDetails(ctx, actor, "tunnel_proxy.stop", cfg.OutletSiteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Stopped local tunnel proxy listener",
		Params: map[string]any{
			"proxy_id":       cfg.ID,
			"outlet_site_id": cfg.OutletSiteID,
		},
	})
	return &view, nil
}

func (s *Service) autoStartTunnelProxies(ctx context.Context) {
	if s == nil || s.store == nil || s.tunnelProxies == nil {
		return
	}
	s.syncTunnelProxyAllowedHosts(ctx)
	proxies, err := s.store.ListTunnelProxies(ctx)
	if err != nil {
		return
	}
	for _, cfg := range proxies {
		if !cfg.AutoStart {
			continue
		}
		if err := s.validateProxySiteTarget(s.topology.Load(), "", cfg.OutletSiteID); err != nil {
			log.Printf("tunnel proxy auto-start skipped for %s (%s): %v", cfg.ID, cfg.Name, err)
			continue
		}
		if _, err := s.tunnelProxies.Start(ctx, cfg); err != nil {
			log.Printf("tunnel proxy auto-start failed for %s (%s): %v", cfg.ID, cfg.Name, err)
		}
	}
}

// ==================== Tunnel Metrics ====================

func (s *Service) TunnelMetrics(ctx context.Context) TunnelMetricsSnapshot {
	snap := TunnelMetricsSnapshot{
		CapturedAt: nowRFC3339(),
		BySite:     []TunnelSiteMetric{},
		ByProxy:    []TunnelProxyMetric{},
	}
	if s == nil {
		return snap
	}

	topo := s.topology.Load()
	siteNameByID := map[string]string{}
	if topo != nil {
		for id, node := range topo.Nodes {
			siteNameByID[id] = node.SiteName
		}
	}

	siteMetricByID := map[string]TunnelSiteMetric{}
	if s.tunnels != nil {
		tm := s.tunnels.MetricsSnapshot()
		for _, sm := range tm.Sites {
			m := TunnelSiteMetric{
				SiteID:         sm.SiteID,
				SiteName:       siteNameByID[sm.SiteID],
				ActiveStreams:  sm.ActiveStreams,
				TotalDials:     sm.TotalDials,
				FailedDials:    sm.FailedDials,
				BytesIn:        sm.BytesIn,
				BytesOut:       sm.BytesOut,
				P50FirstByteMS: sm.FirstByteLatencyP50,
				P95FirstByteMS: sm.FirstByteLatencyP95,
				CipherSuite:    uint8(sm.CipherSuite),
				CarrierMode:    string(sm.CarrierMode),
			}
			siteMetricByID[sm.SiteID] = m
			snap.BySite = append(snap.BySite, m)
		}
	}

	if s.tunnelProxies != nil {
		pm := s.tunnelProxies.MetricsSnapshot()
		for _, p := range pm.Proxies {
			outletMetric := siteMetricByID[p.OutletSiteID]
			snap.ByProxy = append(snap.ByProxy, TunnelProxyMetric{
				ProxyID:        p.ID,
				ProxyName:      p.Name,
				OutletSiteID:   p.OutletSiteID,
				Running:        p.Running,
				ActiveStreams:  p.ActiveStreams,
				TotalDials:     p.TotalDials,
				FailedDials:    p.FailedDials,
				BytesIn:        p.BytesIn,
				BytesOut:       p.BytesOut,
				P50FirstByteMS: p.FirstByteLatencyP50,
				P95FirstByteMS: p.FirstByteLatencyP95,
				CipherSuite:    outletMetric.CipherSuite,
				CarrierMode:    outletMetric.CarrierMode,
			})
		}
	}
	return snap
}

// ==================== MCP Multi-Hop Proxy Chain Permission ====================

func (s *Service) VerifyMCPProxyChainPermission(ctx context.Context, proxySiteID string) error {
	proxySiteID = strings.TrimSpace(proxySiteID)
	if proxySiteID == "" {
		return nil
	}
	hop, ok := s.ResolveHop(proxySiteID)
	if !ok || hop == nil {
		return &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", proxySiteID)}
	}
	now := time.Now().UTC()
	chain := hop.RouteChain
	if len(chain) == 0 {
		chain = []string{proxySiteID}
	}
	for _, hopID := range chain {
		perm, err := s.store.GetMCPSitePermission(ctx, hopID)
		if err != nil || perm == nil || len(perm.Scopes) == 0 || IsMCPSitePermissionExpired(perm, now) {
			return &tunnel.Error{
				Code:    tunnel.CodeMCPProxySiteUnauthorized,
				Message: fmt.Sprintf("mcp_proxy_site_unauthorized: active MCP permission is required for upstream proxy site %q", hopID),
			}
		}
	}
	return nil
}
