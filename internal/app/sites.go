package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/netdial"
	"noone/internal/comm/relay"
	"noone/internal/comm/session"
	"noone/internal/comm/tlsfp"
	"noone/internal/comm/traffic"
	"noone/internal/store"
)

type CreateSiteInput struct {
	GroupID           string                  `json:"group_id,omitempty"`
	Name              string                  `json:"name"`
	Runtime           string                  `json:"runtime"`
	Endpoint          string                  `json:"endpoint"`
	ProxyMode         string                  `json:"proxy_mode,omitempty"`
	ProxyURL          string                  `json:"proxy_url"`
	ProxySiteID       string                  `json:"proxy_site_id,omitempty"`
	TLSVerify         bool                    `json:"tls_verify"`
	CACertPEM         string                  `json:"ca_cert_pem"`
	TLSFingerprint    string                  `json:"tls_fingerprint,omitempty"`
	TLSJA3            string                  `json:"tls_ja3,omitempty"`
	CustomHeaders     map[string]string       `json:"custom_headers,omitempty"`
	CustomQueryParams map[string]string       `json:"custom_query_params,omitempty"`
	TrafficProfile    *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	TrafficProfileID  string                  `json:"traffic_profile_id,omitempty"`
	RelayPipelineID   string                  `json:"relay_pipeline_id,omitempty"`
	RelayVars         map[string]string       `json:"relay_vars,omitempty"`
	DraftID           string                  `json:"draft_id,omitempty"`
	PSKHex            string                  `json:"psk_hex,omitempty"`
	ProbeToken        string                  `json:"probe_token,omitempty"`
}

func validateEndpointURL(raw string) (string, error) {
	ep := strings.TrimSpace(raw)
	if ep == "" {
		return "", nil
	}
	u, err := url.Parse(ep)
	if err != nil {
		return "", fmt.Errorf("%w: endpoint must be a valid http://, https://, ws://, wss://, or dubbo:// URL", ErrInvalidInput)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "ws", "wss", "dubbo":
	default:
		return "", fmt.Errorf("%w: endpoint must be a valid http://, https://, ws://, wss://, or dubbo:// URL", ErrInvalidInput)
	}
	if strings.TrimSpace(u.Host) == "" || strings.TrimSpace(u.Hostname()) == "" {
		return "", fmt.Errorf("%w: endpoint must be a valid http://, https://, ws://, wss://, or dubbo:// URL", ErrInvalidInput)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: endpoint URL must not embed credentials", ErrInvalidInput)
	}
	if u.RawQuery != "" {
		return "", fmt.Errorf("%w: endpoint URL must not include query parameters", ErrInvalidInput)
	}
	if scheme == "dubbo" {
		portText := strings.TrimSpace(u.Port())
		if portText == "" {
			return "", fmt.Errorf("%w: dubbo endpoint must include an explicit port", ErrInvalidInput)
		}
		port, parseErr := strconv.Atoi(portText)
		if parseErr != nil || port < 1 || port > 65535 {
			return "", fmt.Errorf("%w: dubbo endpoint port must be between 1 and 65535", ErrInvalidInput)
		}
		if u.ForceQuery || u.Fragment != "" {
			return "", fmt.Errorf("%w: dubbo endpoint must not include query parameters or a fragment", ErrInvalidInput)
		}
		if u.Path != "" && u.Path != "/" {
			return "", fmt.Errorf("%w: dubbo endpoint must not include a path", ErrInvalidInput)
		}
		u.Path = ""
	}
	u.Scheme = scheme
	return u.String(), nil
}

func defaultTrafficProfileIDForEndpoint(endpoint string) string {
	if carrier.IsDubboEndpoint(endpoint) {
		return "nnep-dubbo-tcp-v1"
	}
	if carrier.IsWebSocketEndpoint(endpoint) {
		return "nnep-ws-channel-v1"
	}
	return "nnep-http-raw-v1"
}

func validateSiteEndpointProtocolContract(
	runtime, endpoint string,
	queryParams map[string]string,
	profile *traffic.TrafficProfile,
) error {
	ep := strings.TrimSpace(endpoint)
	if carrier.IsDubboEndpoint(ep) {
		if !strings.EqualFold(strings.TrimSpace(runtime), "java") {
			return fmt.Errorf("%w: dubbo:// endpoints are only supported for java runtime", ErrInvalidInput)
		}
		if len(queryParams) > 0 {
			return fmt.Errorf("%w: dubbo:// endpoints do not support custom query parameters", ErrInvalidInput)
		}
		if profile != nil {
			if strings.TrimSpace(profile.Protocol) != "" && profile.EffectiveProtocol() != traffic.ProtocolDubbo {
				return fmt.Errorf("%w: dubbo:// endpoint requires a dubbo traffic profile", ErrInvalidInput)
			}
			check := profile.Normalized()
			check.Protocol = traffic.ProtocolDubbo
			check.Hash = ""
			if err := check.Validate(); err != nil {
				return fmt.Errorf("%w: %w", ErrInvalidInput, err)
			}
		}
		return nil
	}
	if profile != nil && profile.EffectiveProtocol() == traffic.ProtocolDubbo {
		if !strings.EqualFold(strings.TrimSpace(runtime), "java") {
			return fmt.Errorf("%w: dubbo traffic profile is only supported for java runtime", ErrInvalidInput)
		}
		if ep != "" {
			return fmt.Errorf("%w: dubbo traffic profile requires a dubbo:// endpoint", ErrInvalidInput)
		}
		return nil
	}
	if ep != "" && profile != nil {
		if carrier.IsWebSocketEndpoint(ep) {
			if profile.EffectiveProtocol() != traffic.ProtocolWS {
				return fmt.Errorf("%w: ws:// or wss:// endpoint requires a ws traffic profile", ErrInvalidInput)
			}
		} else if profile.EffectiveProtocol() == traffic.ProtocolWS {
			return fmt.Errorf("%w: ws traffic profile requires a ws:// or wss:// endpoint", ErrInvalidInput)
		}
	}
	return nil
}

func (s *Service) CreateSite(ctx context.Context, in CreateSiteInput) (*store.Site, error) {
	return s.CreateSiteAs(ctx, AdminActor(), in)
}

func (s *Service) CreateSiteAs(ctx context.Context, actor Actor, in CreateSiteInput) (*store.Site, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	switch in.Runtime {
	case "java", "php", "dotnet", "nodejs", "asp":
	default:
		return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, in.Runtime)
	}
	ep, err := validateEndpointURL(in.Endpoint)
	if err != nil {
		return nil, err
	}
	requestedGroupID := in.GroupID
	mcpPrincipal := MCPPrincipalFromContext(ctx)
	if actor.Type == "mcp" && mcpPrincipal != nil && strings.TrimSpace(requestedGroupID) == "" && strings.TrimSpace(mcpPrincipal.DefaultGroupID) != "" {
		requestedGroupID = mcpPrincipal.DefaultGroupID
	}
	groupID, err := s.resolveSiteGroupID(ctx, requestedGroupID)
	if err != nil {
		return nil, err
	}
	if actor.Type == "mcp" && mcpPrincipal != nil && mcpPrincipal.SiteScope == store.MCPSiteScopeGroups {
		if !s.isGroupAllowedForPrincipal(ctx, mcpPrincipal, groupID) {
			s.logActivity(ctx, actor, "site.create", "", groupID, "deny", "access_denied")
			return nil, ErrAccessDenied
		}
	}
	proxyNormalized, proxySiteID, err := resolveSiteProxyInputs(in.ProxyMode, in.ProxyURL, in.ProxySiteID)
	if err != nil {
		return nil, err
	}
	proxyHasAuth := proxyURLHasAuth(proxyNormalized)
	validHeaders, err := carrier.ValidateCustomHeaders(in.CustomHeaders)
	if err != nil {
		return nil, err
	}
	validQueryParams, err := carrier.ValidateCustomQueryParams(in.CustomQueryParams)
	if err != nil {
		return nil, err
	}
	if in.TrafficProfile != nil {
		if strings.TrimSpace(in.TrafficProfile.Password) == "" && strings.TrimSpace(in.TrafficProfile.PSKHex) == "" && strings.TrimSpace(in.TrafficProfileID) != "" {
			if stored, loadErr := s.resolveTrafficProfile(ctx, in.TrafficProfileID); loadErr == nil && stored != nil {
				in.TrafficProfile.Password = stored.Password
				in.TrafficProfile.PSKHex = stored.PSKHex
			}
		}
		if err := in.TrafficProfile.Validate(); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		if strings.TrimSpace(in.TrafficProfile.ID) == "" {
			if pid := strings.TrimSpace(in.TrafficProfileID); pid != "" {
				in.TrafficProfile.ID = pid
			} else {
				in.TrafficProfile.ID = newID("traffic")
			}
		}
		profile, profileErr := in.TrafficProfile.WithHash()
		if profileErr != nil {
			return nil, fmt.Errorf("%w: invalid traffic profile: %w", ErrInvalidInput, profileErr)
		}
		in.TrafficProfile = &profile
	}
	if in.TrafficProfile == nil {
		profileID := strings.TrimSpace(in.TrafficProfileID)
		if profileID == "" {
			profileID = defaultTrafficProfileIDForEndpoint(ep)
		}
		profile, profileErr := s.resolveTrafficProfile(ctx, profileID)
		if profileErr != nil {
			return nil, profileErr
		}
		in.TrafficProfile = profile
	}
	if err := validateSiteEndpointProtocolContract(in.Runtime, ep, validQueryParams, in.TrafficProfile); err != nil {
		return nil, err
	}
	var (
		relayPipelineID string
		relayPipeline   *relay.PipelineSpec
		relaySpecHash   string
		relayVars       map[string]string
	)
	if pid := strings.TrimSpace(in.RelayPipelineID); pid != "" {
		rp, rpErr := s.store.GetRelayPipeline(ctx, pid)
		if rpErr != nil {
			return nil, rpErr
		}
		validatedVars, rvErr := relay.ValidateRelayVars(*rp, in.RelayVars)
		if rvErr != nil {
			return nil, rvErr
		}
		relayPipelineID = rp.ID
		relayPipeline = rp
		relaySpecHash = rp.SpecHash
		relayVars = validatedVars
	}
	headerNames := carrier.SortedHeaderNames(validHeaders)
	id := newID("site")
	credRef := "noone:site:" + id
	var psk []byte
	draftID := strings.TrimSpace(in.DraftID)
	switch {
	case strings.TrimSpace(in.PSKHex) != "":
		decoded, decodeErr := hex.DecodeString(strings.TrimSpace(in.PSKHex))
		if decodeErr != nil || len(decoded) != 32 {
			return nil, fmt.Errorf("%w: psk_hex must be 64 hexadecimal characters", ErrInvalidInput)
		}
		psk = decoded
	case draftID != "":
		resolved, resErr := s.resolveDraftPSK(draftID)
		if resErr != nil {
			return nil, resErr
		}
		psk = resolved
	case in.TrafficProfile != nil:
		if strings.TrimSpace(in.TrafficProfile.Password) != "" || strings.TrimSpace(in.TrafficProfile.PSKHex) != "" {
			resolved, _, resErr := in.TrafficProfile.ResolvePSK()
			if resErr != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidInput, resErr)
			}
			psk = resolved
		} else {
			var genErr error
			psk, genErr = generatePSK()
			if genErr != nil {
				return nil, genErr
			}
		}
	default:
		var genErr error
		psk, genErr = generatePSK()
		if genErr != nil {
			return nil, genErr
		}
	}
	normTLSFP, normTLSJA3, _, tlsErr := tlsfp.ValidateConfig(in.TLSFingerprint, in.TLSJA3)
	if tlsErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, tlsErr)
	}
	site := store.Site{
		ID:                    id,
		GroupID:               groupID,
		Name:                  name,
		Runtime:               in.Runtime,
		Endpoint:              ep,
		ProxyURL:              proxyNormalized,
		ProxyHasAuth:          proxyHasAuth,
		ProxySiteID:           proxySiteID,
		TLSVerify:             in.TLSVerify,
		CACertPEM:             strings.TrimSpace(in.CACertPEM),
		TLSFingerprint:        normTLSFP,
		TLSJA3:                normTLSJA3,
		CustomHeaders:         validHeaders,
		CustomHeaderNames:     headerNames,
		CustomQueryParams:     validQueryParams,
		CustomQueryParamNames: carrier.SortedQueryParamNames(validQueryParams),
		PSKHex:                hex.EncodeToString(psk),
		CredentialRef:         credRef,
		CredentialBound:       true,
		CreatedAt:             nowRFC3339(),
		TrafficProfileID:      defaultTrafficProfileIDForEndpoint(ep),
		RelayPipelineID:       relayPipelineID,
		RelayPipeline:         relayPipeline,
		RelayVars:             relayVars,
	}
	if in.TrafficProfile != nil {
		site.TrafficProfile = in.TrafficProfile
		site.TrafficProfileID = in.TrafficProfile.ID
		site.TrafficProfileHash = in.TrafficProfile.Hash
	}
	if strings.TrimSpace(in.ProbeToken) != "" {
		fp := computeDraftProbeFingerprint(
			site.Runtime,
			site.Endpoint,
			site.PSKHex,
			site.TrafficProfileHash,
			site.ProxyURL,
			site.ProxySiteID,
			site.TLSVerify,
			site.CACertPEM,
			site.TLSFingerprint,
			site.TLSJA3,
			site.CustomHeaders,
			site.CustomQueryParams,
			site.RelayPipelineID,
			relaySpecHash,
			site.RelayVars,
		)
		if entry, ok := s.consumeDraftProbe(in.ProbeToken, fp); ok {
			probedAt := entry.probedAt
			site.LastConnectedAt = &probedAt
			site.Capabilities = entry.capabilities
			site.DeployedTrafficHash = entry.deployedTrafficHash
		}
	}
	s.topologyWriteMu.Lock()
	if proxySiteID != "" {
		if err := s.validateProxySiteTarget(s.topology.Load(), "", proxySiteID); err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
	}
	if err := s.store.CreateSite(ctx, site); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	_ = s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()
	if site.Capabilities != nil && strings.EqualFold(site.Runtime, "dotnet") {
		s.observeDotNetSiteCaps(site.ID, site.Capabilities)
	}
	if draftID != "" {
		s.deleteDraftPSK(draftID)
	}
	if actor.Type == "mcp" {
		s.autoBindMCPCreatedSite(ctx, site.ID)
	}
	s.logActivity(ctx, actor, "site.create", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return &site, nil
}

type UpdateSiteInput struct {
	GroupID           *string                 `json:"group_id,omitempty"`
	Name              *string                 `json:"name,omitempty"`
	Runtime           *string                 `json:"runtime,omitempty"`
	Endpoint          *string                 `json:"endpoint,omitempty"`
	ProxyMode         *string                 `json:"proxy_mode,omitempty"`
	ProxyURL          *string                 `json:"proxy_url,omitempty"`
	ProxySiteID       *string                 `json:"proxy_site_id,omitempty"`
	TLSVerify         *bool                   `json:"tls_verify,omitempty"`
	CACertPEM         *string                 `json:"ca_cert_pem,omitempty"`
	TLSFingerprint    *string                 `json:"tls_fingerprint,omitempty"`
	TLSJA3            *string                 `json:"tls_ja3,omitempty"`
	CustomHeaders     *map[string]string      `json:"custom_headers,omitempty"`
	CustomQueryParams *map[string]string      `json:"custom_query_params,omitempty"`
	TrafficProfile    *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	TrafficProfileID  *string                 `json:"traffic_profile_id,omitempty"`
	RelayPipelineID   *string                 `json:"relay_pipeline_id,omitempty"`
	RelayVars         *map[string]string      `json:"relay_vars,omitempty"`
}

func (s *Service) UpdateSite(ctx context.Context, id string, in UpdateSiteInput) (*store.Site, error) {
	return s.UpdateSiteAs(ctx, AdminActor(), id, in)
}

func (s *Service) UpdateSiteAs(ctx context.Context, actor Actor, id string, in UpdateSiteInput) (*store.Site, error) {
	s.topologyWriteMu.Lock()
	site, err := s.store.GetSite(ctx, id)
	if err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	originalSite := *site
	mcpPrincipal := MCPPrincipalFromContext(ctx)
	if actor.Type == "mcp" {
		if _, accessErr := s.IsSiteAccessibleToMCP(ctx, site.ID); accessErr != nil {
			s.topologyWriteMu.Unlock()
			s.logActivity(ctx, actor, "site.update", site.ID, "", "deny", "access_denied")
			return nil, ErrAccessDenied
		}
		if site.ArchivedAt != nil {
			s.topologyWriteMu.Unlock()
			s.logActivity(ctx, actor, "site.update", site.ID, "", "deny", "site_archived")
			return nil, ErrSiteArchived
		}
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		site.Name = strings.TrimSpace(*in.Name)
	}
	if in.GroupID != nil {
		gid, err := s.resolveSiteGroupID(ctx, *in.GroupID)
		if err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		if actor.Type == "mcp" && mcpPrincipal != nil && mcpPrincipal.SiteScope == store.MCPSiteScopeGroups {
			if !s.isGroupAllowedForPrincipal(ctx, mcpPrincipal, gid) {
				s.topologyWriteMu.Unlock()
				s.logActivity(ctx, actor, "site.update", site.ID, gid, "deny", "access_denied")
				return nil, ErrAccessDenied
			}
		}
		site.GroupID = gid
	}
	if in.Runtime != nil {
		rt := strings.TrimSpace(*in.Runtime)
		switch rt {
		case "java", "php", "dotnet", "nodejs", "asp":
			site.Runtime = rt
		default:
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, rt)
		}
		if site.Runtime != originalSite.Runtime && !isTunnelCapableRuntime(site.Runtime) {
			if refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID); refErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, refErr
			}
		}
	}
	if in.Endpoint != nil {
		newEP, err := validateEndpointURL(*in.Endpoint)
		if err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		if carrier.IsDubboEndpoint(newEP) && !carrier.IsDubboEndpoint(originalSite.Endpoint) {
			if refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID); refErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, refErr
			}
			rtuns, rtErr := s.store.ListReverseTunnels(ctx)
			if rtErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, rtErr
			}
			for _, rt := range rtuns {
				if strings.TrimSpace(rt.SiteID) == site.ID {
					s.topologyWriteMu.Unlock()
					return nil, fmt.Errorf("%w: site %q has reverse tunnels and cannot switch to a dubbo:// endpoint", ErrInvalidInput, site.ID)
				}
			}
		}
		if site.Endpoint != "" && newEP != site.Endpoint {
			// Endpoint changed: require explicit credential rebinding before sending PSK to new address!
			site.CredentialBound = false
		}
		site.Endpoint = newEP
	}
	if in.ProxyMode != nil || in.ProxyURL != nil || in.ProxySiteID != nil {
		nextURL, nextSiteID, proxyErr := resolveSiteProxyUpdate(originalSite, in.ProxyMode, in.ProxyURL, in.ProxySiteID)
		if proxyErr != nil {
			s.topologyWriteMu.Unlock()
			return nil, proxyErr
		}
		if nextSiteID != "" {
			if valErr := s.validateProxySiteTarget(s.topology.Load(), site.ID, nextSiteID); valErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, valErr
			}
		}
		site.ProxyURL = nextURL
		site.ProxyHasAuth = proxyURLHasAuth(nextURL)
		site.ProxySiteID = nextSiteID
	}
	if in.TLSVerify != nil {
		site.TLSVerify = *in.TLSVerify
	}
	if in.CACertPEM != nil {
		site.CACertPEM = strings.TrimSpace(*in.CACertPEM)
	}
	if in.TLSFingerprint != nil || in.TLSJA3 != nil {
		nextFP := site.TLSFingerprint
		nextJA3 := site.TLSJA3
		if in.TLSFingerprint != nil {
			nextFP = *in.TLSFingerprint
		}
		if in.TLSJA3 != nil {
			nextJA3 = *in.TLSJA3
		}
		normFP, normJA3, _, tlsErr := tlsfp.ValidateConfig(nextFP, nextJA3)
		if tlsErr != nil {
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, tlsErr)
		}
		site.TLSFingerprint = normFP
		site.TLSJA3 = normJA3
	}
	if in.CustomHeaders != nil {
		validHeaders, err := carrier.ValidateCustomHeaders(*in.CustomHeaders)
		if err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		site.CustomHeaders = validHeaders
		site.CustomHeaderNames = carrier.SortedHeaderNames(validHeaders)
	}
	if in.CustomQueryParams != nil {
		validQueryParams, err := carrier.ValidateCustomQueryParams(*in.CustomQueryParams)
		if err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		site.CustomQueryParams = validQueryParams
		site.CustomQueryParamNames = carrier.SortedQueryParamNames(validQueryParams)
	}
	var nextSitePSKHex string
	if in.TrafficProfile != nil {
		targetProfileID := strings.TrimSpace(originalSite.TrafficProfileID)
		if in.TrafficProfileID != nil && strings.TrimSpace(*in.TrafficProfileID) != "" {
			targetProfileID = strings.TrimSpace(*in.TrafficProfileID)
		} else if strings.TrimSpace(in.TrafficProfile.ID) != "" {
			targetProfileID = strings.TrimSpace(in.TrafficProfile.ID)
		}
		switchingProfile := targetProfileID != "" && targetProfileID != strings.TrimSpace(originalSite.TrafficProfileID)
		if strings.TrimSpace(in.TrafficProfile.Password) == "" && strings.TrimSpace(in.TrafficProfile.PSKHex) == "" {
			if switchingProfile {
				if stored, loadErr := s.resolveTrafficProfile(ctx, targetProfileID); loadErr == nil && stored != nil {
					in.TrafficProfile.Password = stored.Password
					in.TrafficProfile.PSKHex = stored.PSKHex
				}
			} else if strings.TrimSpace(originalSite.PSKHex) != "" {
				// Preserve legacy or site-rotated PSK when editing inline traffic settings without changing profile binding.
				origPSK := strings.ToLower(strings.TrimSpace(originalSite.PSKHex))
				if stored, loadErr := s.resolveTrafficProfile(ctx, targetProfileID); loadErr == nil && stored != nil && strings.EqualFold(stored.PSKHex, origPSK) {
					in.TrafficProfile.Password = stored.Password
					in.TrafficProfile.PSKHex = stored.PSKHex
				} else {
					in.TrafficProfile.Password = origPSK
					in.TrafficProfile.PSKHex = origPSK
				}
			}
		}
		if err := in.TrafficProfile.Validate(); err != nil {
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		if strings.TrimSpace(in.TrafficProfile.ID) == "" {
			if targetProfileID != "" {
				in.TrafficProfile.ID = targetProfileID
			} else {
				in.TrafficProfile.ID = site.ID + "-traffic"
			}
		}
		profile, profileErr := in.TrafficProfile.WithHash()
		if profileErr != nil {
			s.topologyWriteMu.Unlock()
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, profileErr)
		}
		site.TrafficProfile = &profile
		site.TrafficProfileID = profile.ID
		site.TrafficProfileHash = profile.Hash
		if strings.TrimSpace(profile.Password) != "" || strings.TrimSpace(profile.PSKHex) != "" {
			_, hexKey, pskErr := profile.ResolvePSK()
			if pskErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, fmt.Errorf("%w: %w", ErrInvalidInput, pskErr)
			}
			nextSitePSKHex = hexKey
		}
	}
	if in.TrafficProfile == nil && in.TrafficProfileID != nil {
		profile, profileErr := s.resolveTrafficProfile(ctx, *in.TrafficProfileID)
		if profileErr != nil {
			s.topologyWriteMu.Unlock()
			return nil, profileErr
		}
		site.TrafficProfile = profile
		site.TrafficProfileID = profile.ID
		site.TrafficProfileHash = profile.Hash
		if _, hexKey, pskErr := profile.ResolvePSK(); pskErr == nil {
			nextSitePSKHex = hexKey
		}
	}
	effectiveProfile := site.TrafficProfile
	if effectiveProfile == nil && strings.TrimSpace(site.TrafficProfileID) != "" {
		if loaded, loadErr := s.resolveTrafficProfile(ctx, site.TrafficProfileID); loadErr == nil {
			effectiveProfile = loaded
		}
	}
	if err := validateSiteEndpointProtocolContract(site.Runtime, site.Endpoint, site.CustomQueryParams, effectiveProfile); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	if in.RelayPipelineID != nil {
		nextRelayID := strings.TrimSpace(*in.RelayPipelineID)
		if nextRelayID == "" {
			site.RelayPipelineID = ""
			site.RelayPipeline = nil
			site.RelayVars = nil
		} else {
			rp, rpErr := s.store.GetRelayPipeline(ctx, nextRelayID)
			if rpErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, rpErr
			}
			var candidateVars map[string]string
			switch {
			case in.RelayVars != nil:
				candidateVars = *in.RelayVars
			case nextRelayID == strings.TrimSpace(originalSite.RelayPipelineID):
				candidateVars = site.RelayVars
			}
			validatedVars, rvErr := relay.ValidateRelayVars(*rp, candidateVars)
			if rvErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, rvErr
			}
			site.RelayPipelineID = rp.ID
			site.RelayPipeline = rp
			site.RelayVars = validatedVars
		}
	} else if in.RelayVars != nil {
		if strings.TrimSpace(site.RelayPipelineID) != "" {
			rp := site.RelayPipeline
			if rp == nil {
				loaded, rpErr := s.store.GetRelayPipeline(ctx, site.RelayPipelineID)
				if rpErr != nil {
					s.topologyWriteMu.Unlock()
					return nil, rpErr
				}
				rp = loaded
			}
			validatedVars, rvErr := relay.ValidateRelayVars(*rp, *in.RelayVars)
			if rvErr != nil {
				s.topologyWriteMu.Unlock()
				return nil, rvErr
			}
			site.RelayPipeline = rp
			site.RelayVars = validatedVars
		} else {
			site.RelayVars = nil
		}
	}
	if err := s.store.UpdateSiteConfig(ctx, *site); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	if nextSitePSKHex != "" && nextSitePSKHex != strings.ToLower(strings.TrimSpace(site.PSKHex)) {
		if err := s.store.UpdateSitePSKHex(ctx, site.ID, nextSitePSKHex); err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		s.mu.Lock()
		delete(s.pluginClients, site.ID)
		s.mu.Unlock()
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	if sitePrivilegeConfigChanged(originalSite, *site) {
		s.cleanupSitePrivilege(ctx, site.ID, "site_config_changed")
	}
	if site.Endpoint != originalSite.Endpoint || site.Runtime != originalSite.Runtime || nextSitePSKHex != "" {
		s.cleanupSiteDotNetExecState(site.ID)
	}
	s.invalidateSiteCache(site.ID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivity(ctx, actor, "site.update", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return s.store.GetSite(ctx, site.ID)
}

func (s *Service) ConfirmCredentialBinding(ctx context.Context, siteID string) (*store.Site, error) {
	s.topologyWriteMu.Lock()
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	if _, err := decodeSitePSK(site); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, ErrCredentialMissing
	}
	if err := s.store.SetSiteCredentialBound(ctx, site.ID, true); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateSiteCache(site.ID, false)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivity(ctx, AdminActor(), "site.bind_credential", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return s.store.GetSite(ctx, site.ID)
}

func (s *Service) DeleteSiteCredential(ctx context.Context, siteID string) error {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_credential_deleted")

	s.topologyWriteMu.Lock()
	if err := s.store.UpdateSitePSKHex(ctx, site.ID, ""); err != nil {
		s.topologyWriteMu.Unlock()
		return err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateSiteCache(site.ID, false)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	return nil
}

func (s *Service) SetSitePSKHex(ctx context.Context, siteID, pskHex string) error {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	psk, err := hex.DecodeString(strings.TrimSpace(pskHex))
	if err != nil || len(psk) != 32 {
		return fmt.Errorf("%w: psk_hex must be 64 hexadecimal characters", ErrInvalidInput)
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_key_changed")

	s.topologyWriteMu.Lock()
	if err := s.store.UpdateSitePSKHex(ctx, siteID, hex.EncodeToString(psk)); err != nil {
		s.topologyWriteMu.Unlock()
		return err
	}
	if err := s.store.SetSiteCredentialBound(ctx, siteID, true); err != nil {
		s.topologyWriteMu.Unlock()
		return err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.mu.Lock()
	delete(s.pluginClients, siteID)
	s.mu.Unlock()
	s.cleanupSiteDotNetExecState(siteID)
	s.invalidateSiteCache(siteID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	return nil
}

func (s *Service) ArchiveSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_archived")
	s.cleanupSiteDatabase(ctx, site.ID)
	now := nowRFC3339()

	s.topologyWriteMu.Lock()
	if err := s.store.SetSiteArchivedAt(ctx, site.ID, &now); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateSiteCache(site.ID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	if s.transfers != nil {
		s.transfers.CancelSite(site.ID, "transfer canceled because site was archived")
	}
	s.logActivity(ctx, AdminActor(), "site.archive", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return s.store.GetSite(ctx, site.ID)
}

func (s *Service) UnarchiveSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	s.topologyWriteMu.Lock()
	if err := s.store.SetSiteArchivedAt(ctx, site.ID, nil); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivity(ctx, AdminActor(), "site.unarchive", site.ID, "", "allow", "ok")
	s.notifySiteChanged(site.ID)
	return s.store.GetSite(ctx, site.ID)
}

// DeleteSite permanently removes a site, its cascaded SQLite history/permissions,
// its stored PSK & proxy credentials, cached plugin state/transports, and downloaded script staging files.
func (s *Service) DeleteSite(ctx context.Context, siteID string) error {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	s.topologyWriteMu.Lock()
	if refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID); refErr != nil {
		s.topologyWriteMu.Unlock()
		return refErr
	}
	s.topologyWriteMu.Unlock()

	s.closeSitePTYSessions(site.ID)
	if s.reverseTunnels != nil {
		s.reverseTunnels.InvalidateSite(site.ID)
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_deleted")

	s.topologyWriteMu.Lock()
	if refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID); refErr != nil {
		s.topologyWriteMu.Unlock()
		return refErr
	}
	if err := s.store.DeleteSite(ctx, site.ID); err != nil {
		s.topologyWriteMu.Unlock()
		return err
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.cleanupSiteDatabase(ctx, site.ID)
	s.cleanupSiteJavaExecArtifacts(site.ID)
	s.cleanupSiteDotNetExecState(site.ID)

	if site.ID != "" {
		_ = os.RemoveAll(filepath.Join(s.workspaceDir, "exports", "database", site.ID))
	}

	s.unregisterSiteEvictIdle(site.ID)
	s.mu.Lock()
	delete(s.pluginClients, site.ID)
	s.mu.Unlock()
	if s.reverseTunnels != nil {
		s.reverseTunnels.InvalidateSite(site.ID)
	}
	s.closeSitePTYSessions(site.ID)
	s.sessions.RemoveSite(site.ID)
	if s.tunnels != nil {
		s.tunnels.RemoveHop(site.ID)
	}
	s.invalidateAffectedTopologyBranches(ctx, affected)

	if s.transfers != nil {
		s.transfers.PruneSite(site.ID)
	}
	if site.ID != "" {
		_ = os.RemoveAll(filepath.Join(s.downloadsDir, "scripts", site.ID))
	}

	s.logActivityWithDetails(ctx, AdminActor(), "site.delete", site.ID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Permanently deleted site and associated credentials",
		Params: map[string]any{
			"site_name": site.Name,
			"runtime":   site.Runtime,
		},
		Result: map[string]any{
			"deleted": true,
		},
		HighRisk: true,
	})
	s.notifySiteChanged(site.ID)
	return nil
}

func (s *Service) GetSite(ctx context.Context, siteID string) (*store.Site, error) {
	return s.store.GetSite(ctx, siteID)
}

func (s *Service) ListSites(ctx context.Context, includeArchived bool) ([]store.Site, error) {
	return s.store.ListSites(ctx, includeArchived)
}

func (s *Service) ListSitesFiltered(ctx context.Context, filter store.SiteListFilter) ([]store.Site, error) {
	return s.store.ListSitesFiltered(ctx, filter)
}

type DraftConnectionInput struct {
	Runtime           string                  `json:"runtime"`
	Endpoint          string                  `json:"endpoint"`
	ProxyMode         string                  `json:"proxy_mode,omitempty"`
	ProxyURL          string                  `json:"proxy_url"`
	ProxySiteID       string                  `json:"proxy_site_id,omitempty"`
	AllowHopUpgrade   bool                    `json:"allow_hop_upgrade,omitempty"`
	TLSVerify         bool                    `json:"tls_verify"`
	CACertPEM         string                  `json:"ca_cert_pem"`
	TLSFingerprint    string                  `json:"tls_fingerprint,omitempty"`
	TLSJA3            string                  `json:"tls_ja3,omitempty"`
	CustomHeaders     map[string]string       `json:"custom_headers,omitempty"`
	CustomQueryParams map[string]string       `json:"custom_query_params,omitempty"`
	TrafficProfile    *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	TrafficProfileID  string                  `json:"traffic_profile_id,omitempty"`
	RelayPipelineID   string                  `json:"relay_pipeline_id,omitempty"`
	RelayPipeline     *relay.PipelineSpec     `json:"relay_pipeline,omitempty"`
	RelayVars         map[string]string       `json:"relay_vars,omitempty"`
	DraftID           string                  `json:"draft_id"`
	PSKHex            string                  `json:"psk_hex,omitempty"`
}

type DraftConnectionResult struct {
	OK              bool   `json:"ok"`
	RuntimeReported string `json:"runtime_reported"`
	RTTMS           int64  `json:"rtt_ms"`
	RuntimeMatch    bool   `json:"runtime_match"`
	ProbeToken      string `json:"probe_token,omitempty"`
}

func isBareVersionString(s string) bool {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '.' || c == '_' || c == '-' || c == '+' {
			continue
		}
		return false
	}
	return true
}

func runtimesMatch(expected, reported string) bool {
	norm := func(v string) string {
		s := strings.ToLower(strings.TrimSpace(v))
		switch {
		case strings.HasPrefix(s, "node"):
			return "nodejs"
		case strings.HasPrefix(s, "dotnet") || strings.HasPrefix(s, ".net") || strings.HasPrefix(s, "csharp"):
			return "dotnet"
		case strings.HasPrefix(s, "php"):
			return "php"
		case strings.HasPrefix(s, "java") || strings.HasPrefix(s, "jsp"):
			return "java"
		case strings.HasPrefix(s, "asp") || strings.Contains(s, "jscript"):
			return "asp"
		default:
			return s
		}
	}
	e := norm(expected)
	r := norm(reported)
	if e == "" || r == "" || e == r {
		return true
	}
	// Legacy Java and PHP connectors reported bare version strings without a runtime prefix.
	return (e == "java" || e == "php") && isBareVersionString(r)
}

// TestDraftConnection probes a not-yet-saved site configuration using an ephemeral transport and PSK.
func (s *Service) TestDraftConnection(ctx context.Context, in DraftConnectionInput) (*DraftConnectionResult, error) {
	if in.TrafficProfile != nil && strings.TrimSpace(in.TrafficProfile.Password) == "" && strings.TrimSpace(in.TrafficProfile.PSKHex) == "" && strings.TrimSpace(in.TrafficProfileID) != "" {
		if stored, loadErr := s.resolveTrafficProfile(ctx, in.TrafficProfileID); loadErr == nil && stored != nil {
			in.TrafficProfile.Password = stored.Password
			in.TrafficProfile.PSKHex = stored.PSKHex
		}
	}
	if in.TrafficProfile == nil && strings.TrimSpace(in.TrafficProfileID) != "" {
		profile, err := s.resolveTrafficProfile(ctx, in.TrafficProfileID)
		if err != nil {
			return nil, err
		}
		in.TrafficProfile = profile
	}
	ep, err := validateEndpointURL(in.Endpoint)
	if err != nil {
		return nil, err
	}
	if ep == "" {
		return nil, &carrier.TransportError{Code: carrier.TransportErrInvalidEndpoint, Message: "endpoint URL is required"}
	}
	var pskRaw []byte
	switch {
	case strings.TrimSpace(in.PSKHex) != "":
		pskRaw, err = hex.DecodeString(strings.TrimSpace(in.PSKHex))
		if err != nil || len(pskRaw) != 32 {
			return nil, fmt.Errorf("%w: psk_hex must be 64 hexadecimal characters", ErrInvalidInput)
		}
	case strings.TrimSpace(in.DraftID) != "":
		pskRaw, err = s.resolveDraftPSK(in.DraftID)
		if err != nil {
			return nil, err
		}
	case in.TrafficProfile != nil:
		pskRaw, _, err = in.TrafficProfile.ResolvePSK()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
	default:
		return nil, fmt.Errorf("%w: traffic_profile_id or draft_id is required", ErrInvalidInput)
	}
	fullProxy, proxySiteID, err := resolveSiteProxyInputs(in.ProxyMode, in.ProxyURL, in.ProxySiteID)
	if err != nil {
		return nil, err
	}
	proxyNormalized := fullProxy
	validHeaders, err := carrier.ValidateCustomHeaders(in.CustomHeaders)
	if err != nil {
		return nil, err
	}
	validQueryParams, err := carrier.ValidateCustomQueryParams(in.CustomQueryParams)
	if err != nil {
		return nil, err
	}
	trafficProfileHash := ""
	if in.TrafficProfile != nil {
		if h, hashErr := in.TrafficProfile.ContractHash(); hashErr == nil {
			trafficProfileHash = h
		} else if strings.TrimSpace(in.TrafficProfile.Hash) != "" {
			trafficProfileHash = strings.ToLower(strings.TrimSpace(in.TrafficProfile.Hash))
		}
	} else {
		if defaultProf, profErr := s.resolveTrafficProfile(ctx, defaultTrafficProfileIDForEndpoint(ep)); profErr == nil && defaultProf != nil {
			in.TrafficProfile = defaultProf
			trafficProfileHash = defaultProf.Hash
		}
	}
	if err := validateSiteEndpointProtocolContract(in.Runtime, ep, validQueryParams, in.TrafficProfile); err != nil {
		return nil, err
	}
	var (
		relayPipelineID string
		relayPipeline   *relay.PipelineSpec
		relaySpecHash   string
		relayVars       map[string]string
	)
	switch {
	case in.RelayPipeline != nil:
		p := in.RelayPipeline.WithHash()
		if strings.TrimSpace(p.ID) == "" {
			p.ID = "relay-draft-probe"
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		relayPipeline = &p
		relayPipelineID = p.ID
		relaySpecHash = p.SpecHash
	case strings.TrimSpace(in.RelayPipelineID) != "":
		loaded, rpErr := s.store.GetRelayPipeline(ctx, in.RelayPipelineID)
		if rpErr != nil {
			return nil, rpErr
		}
		relayPipeline = loaded
		relayPipelineID = loaded.ID
		relaySpecHash = loaded.SpecHash
	}
	if relayPipeline != nil {
		validatedVars, rvErr := relay.ValidateRelayVars(*relayPipeline, in.RelayVars)
		if rvErr != nil {
			return nil, rvErr
		}
		relayVars = validatedVars
	}

	var (
		dialContext     netdial.DialFunc
		poolOpts        = netdial.DirectPoolOptions()
		routeKey        string
		upgradedHopIDs  []string
		hopChainForWait []string
	)
	if proxySiteID != "" {
		snap := s.topology.Load()
		if err := s.validateProxySiteTarget(snap, "", proxySiteID); err != nil {
			return nil, err
		}
		hopNode := snap.Nodes[proxySiteID]
		hopChainForWait = slices.Clone(hopNode.RouteChain)
		var missingIDs []string
		var missingNames []string
		for _, hopID := range hopChainForWait {
			sess, ok := s.sessions.GetSession(hopID)
			if !ok || sess == nil || sess.MuxSession() == nil || sess.MuxSession().IsClosed() {
				missingIDs = append(missingIDs, hopID)
				name := hopID
				if n := snap.Nodes[hopID]; n != nil && strings.TrimSpace(n.SiteName) != "" {
					name = n.SiteName
				}
				missingNames = append(missingNames, name)
			}
		}
		if len(missingIDs) > 0 && !in.AllowHopUpgrade {
			return nil, &TunnelHopUpgradeRequiredError{
				SiteIDs:   missingIDs,
				SiteNames: missingNames,
			}
		}
		upgradedHopIDs = missingIDs
		allowAutoStage := in.AllowHopUpgrade
		if s.tunnels != nil {
			dialContext = s.tunnels.SiteNetDialer(proxySiteID, hopNode.RouteKey, &allowAutoStage, false)
		}
		poolOpts = netdial.SiteProxyPoolOptions()
		routeKey = "draft:" + hopNode.RouteKey
		fullProxy = ""
	}

	pctx, cancel := context.WithTimeout(ctx, s.pingTimeout)
	defer cancel()

	siteBaseID, err := envelope.DefaultSiteBaseID(pskRaw)
	if err != nil {
		return nil, err
	}
	mgr := session.NewManager()
	defer mgr.Close()
	normDraftFP, normDraftJA3, _, tlsErr := tlsfp.ValidateConfig(in.TLSFingerprint, in.TLSJA3)
	if tlsErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, tlsErr)
	}
	sess, err := mgr.RegisterSite(session.SiteSpec{
		SiteID:            "draft",
		SiteBaseID:        siteBaseID,
		PSK:               pskRaw,
		Endpoint:          ep,
		RouteKey:          routeKey,
		ProxyURL:          fullProxy,
		DialContext:       dialContext,
		PoolOptions:       poolOpts,
		TLSVerify:         in.TLSVerify,
		CACertPEM:         strings.TrimSpace(in.CACertPEM),
		TLSFingerprint:    normDraftFP,
		TLSJA3:            normDraftJA3,
		CustomHeaders:     validHeaders,
		CustomQueryParams: validQueryParams,
		TrafficProfile:    in.TrafficProfile,
		RelayPipeline:     relayPipeline,
		RelayVars:         relayVars,
		Timeout:           s.pingTimeout,
		Runtime:           in.Runtime,
	})
	if err != nil {
		return nil, err
	}

	start := time.Now()
	capabilities, err := sess.Capabilities(pctx)
	if in.AllowHopUpgrade && len(upgradedHopIDs) > 0 {
		for _, hopID := range upgradedHopIDs {
			if hopSess, ok := s.sessions.GetSession(hopID); ok && hopSess != nil && hopSess.MuxSession() != nil {
				s.logActivityWithDetails(ctx, AdminActor(), "site.transport.upgrade", hopID, "", "allow", "ok", &store.ActivityDetails{
					Summary: "Auto-upgraded proxy hop transport during draft connection test",
					Params:  map[string]any{"source": "test_draft", "transport": string(hopSess.ActiveTransport())},
				})
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if isNativeWebSocketSite(ep, capabilities) &&
		capabilities != nil &&
		capabilities.Capabilities.MemoryResident &&
		capabilities.Capabilities.WebSocketUpgrade {
		if _, _, err := sess.EnsureStreamSession(pctx, session.EnsureStreamOptions{
			PreferredMode:  handshake.TransportWebSocket,
			AllowAutoStage: true,
			RecordCooldown: false,
		}); err != nil {
			return nil, err
		}
	}
	rtt := time.Since(start).Milliseconds()
	fp := computeDraftProbeFingerprint(
		in.Runtime,
		ep,
		hex.EncodeToString(pskRaw),
		trafficProfileHash,
		proxyNormalized,
		proxySiteID,
		in.TLSVerify,
		strings.TrimSpace(in.CACertPEM),
		normDraftFP,
		normDraftJA3,
		validHeaders,
		validQueryParams,
		relayPipelineID,
		relaySpecHash,
		relayVars,
	)
	probeToken := s.storeDraftProbe(fp, capabilities, nowRFC3339(), trafficProfileHash)
	return &DraftConnectionResult{
		OK:              true,
		RuntimeReported: runtimeLabel(capabilities),
		RTTMS:           rtt,
		RuntimeMatch:    runtimesMatch(in.Runtime, capabilities.Runtime.Language),
		ProbeToken:      probeToken,
	}, nil
}

type ConnectResult struct {
	Site            *store.Site     `json:"site"`
	RuntimeReported string          `json:"runtime_reported"`
	RTTMS           int64           `json:"rtt_ms"`
	AutoCollected   bool            `json:"auto_collected"`
	InitialSnapshot *store.Snapshot `json:"initial_snapshot,omitempty"`
	AutoCollectErr  string          `json:"auto_collect_error,omitempty"`
}

func (s *Service) recordPrecheckConnectionError(siteID string, err error) {
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, ErrSiteArchived) || errors.Is(err, ErrCredentialUnbound) {
		return
	}
	site, gerr := s.store.GetSite(context.Background(), siteID)
	if gerr != nil || site == nil || site.ArchivedAt != nil {
		return
	}
	// Preserve pending_deploy for never-connected sites that still have no endpoint configured.
	if strings.TrimSpace(site.Endpoint) == "" && site.LastConnectedAt == nil {
		return
	}
	code := errorCodeOf(err)
	if rerr := s.store.RecordSiteConnectionResult(context.Background(), site.ID, site.Endpoint, nil, code); rerr == nil {
		s.notifySiteChanged(site.ID)
	}
}

func (s *Service) CheckConnection(ctx context.Context, actor Actor, siteID string) (string, error) {
	return s.CheckConnectionWithOptions(ctx, actor, siteID, false)
}

func (s *Service) CheckConnectionWithOptions(ctx context.Context, actor Actor, siteID string, allowHopUpgrade bool) (string, error) {
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		s.recordPrecheckConnectionError(siteID, err)
		s.logActivity(ctx, actor, "site.check_connection", siteID, "", "deny", errorCodeOf(err))
		return "", err
	}
	if proxySiteID := strings.TrimSpace(resolved.Site.ProxySiteID); proxySiteID != "" {
		snap := s.topology.Load()
		var autoUpgrade bool
		if s.tunnels != nil {
			autoUpgrade = s.tunnels.Settings().AutoUpgradeSiteProxy
		}
		if snap != nil {
			if hopNode := snap.Nodes[proxySiteID]; hopNode != nil {
				var missingIDs []string
				var missingNames []string
				for _, hopID := range hopNode.RouteChain {
					hopSess, ok := s.sessions.GetSession(hopID)
					if !ok || hopSess == nil || hopSess.MuxSession() == nil || hopSess.MuxSession().IsClosed() {
						missingIDs = append(missingIDs, hopID)
						name := hopID
						if n := snap.Nodes[hopID]; n != nil && strings.TrimSpace(n.SiteName) != "" {
							name = n.SiteName
						}
						missingNames = append(missingNames, name)
					}
				}
				if len(missingIDs) > 0 && !autoUpgrade {
					if !allowHopUpgrade {
						upgradeErr := &TunnelHopUpgradeRequiredError{
							SiteIDs:   missingIDs,
							SiteNames: missingNames,
						}
						s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "deny", errorCodeOf(upgradeErr))
						return "", upgradeErr
					}
					// Upgrade missing hops from outermost upstream inward before checking the target site.
					for _, hopID := range slices.Backward(missingIDs) {
						if _, upErr := s.UpgradeSiteTransport(ctx, actor, hopID, "auto"); upErr != nil {
							s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", errorCodeOf(upErr))
							return "", upErr
						}
					}
				}
			}
		}
	}
	pctx, cancel := context.WithTimeout(ctx, s.pingTimeout)
	defer cancel()
	sess, err := s.acquireSiteSession(resolved, s.pingTimeout)
	if err != nil {
		code := errorCodeOf(err)
		_ = s.store.RecordSiteConnectionResult(context.Background(), resolved.Site.ID, resolved.Site.Endpoint, nil, code)
		s.notifySiteChanged(resolved.Site.ID)
		s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", code)
		return "", err
	}
	capabilities, err := sess.Handshake(pctx)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", ctx.Err()
		}
		code := errorCodeOf(err)
		_ = s.store.RecordSiteConnectionResult(context.Background(), resolved.Site.ID, resolved.Site.Endpoint, nil, code)
		s.notifySiteChanged(resolved.Site.ID)
		s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", code)
		return "", err
	}
	if isNativeWebSocketSite(resolved.Site.Endpoint, capabilities) {
		if capabilities != nil &&
			capabilities.Capabilities.MemoryResident &&
			capabilities.Capabilities.WebSocketUpgrade &&
			sess.ActiveTransport() != handshake.TransportWebSocket {
			if _, err := sess.UpgradeTransport(pctx, handshake.TransportWebSocket); err != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					return "", ctx.Err()
				}
				code := errorCodeOf(err)
				_ = s.store.RecordSiteConnectionResult(context.Background(), resolved.Site.ID, resolved.Site.Endpoint, nil, code)
				s.notifySiteChanged(resolved.Site.ID)
				s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", code)
				return "", err
			}
			if refreshed, capsErr := sess.Capabilities(pctx); capsErr == nil && refreshed != nil {
				capabilities = refreshed
			}
		}
	} else if preferred := strings.TrimSpace(resolved.Site.PreferredStreamMode); preferred != "" &&
		!carrier.IsDubboEndpoint(resolved.Site.Endpoint) &&
		capabilities != nil &&
		capabilities.Capabilities.MemoryResident &&
		len(handshake.EffectiveStreamTransports(capabilities.Capabilities, nil, time.Now())) > 0 {
		if _, upErr := sess.UpgradeTransport(pctx, handshake.TransportMode(preferred)); upErr != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return "", ctx.Err()
			}
			// Fall back to unary HTTP on stream dial failure so the online site stays reachable.
		} else if refreshed, capsErr := sess.Capabilities(pctx); capsErr == nil && refreshed != nil {
			capabilities = refreshed
		}
	}
	now := nowRFC3339()
	_ = s.store.RecordSiteConnectionResult(context.Background(), resolved.Site.ID, resolved.Site.Endpoint, &now, "")
	activeHash := strings.TrimSpace(resolved.Site.TrafficProfileHash)
	if activeHash == "" && resolved.TrafficProfile != nil {
		if h, hashErr := resolved.TrafficProfile.ContractHash(); hashErr == nil {
			activeHash = h
		}
	}
	if activeHash != "" {
		_ = s.store.ConfirmSiteHandshakeDeployment(context.Background(), resolved.Site.ID, activeHash)
	}
	if capabilities != nil {
		_ = s.store.UpdateSiteCapabilities(context.Background(), resolved.Site.ID, capabilities)
		if strings.EqualFold(resolved.Site.Runtime, "dotnet") {
			s.observeDotNetSiteCaps(resolved.Site.ID, capabilities)
		}
	}
	s.notifySiteChanged(resolved.Site.ID)
	s.logActivity(ctx, actor, "site.check_connection", resolved.Site.ID, "", "allow", "ok")
	return runtimeLabel(capabilities), nil
}

// ConnectSite performs ping and, on first successful connection (no prior snapshot), automatically runs diag.sys_info.
func (s *Service) ConnectSite(ctx context.Context, actor Actor, siteID string) (*ConnectResult, error) {
	ReportProgress(ctx, 0, 2, "checking site connectivity")
	start := time.Now()
	rt, err := s.CheckConnection(ctx, actor, siteID)
	if err != nil {
		return nil, err
	}
	rtt := time.Since(start).Milliseconds()
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	res := &ConnectResult{
		Site:            site,
		RuntimeReported: rt,
		RTTMS:           rtt,
	}
	// Check if site already has a snapshot; if not, auto-collect initial diagnostic snapshot!
	if _, err := s.store.GetLatestSnapshot(ctx, siteID); errors.Is(err, store.ErrNotFound) {
		if actor.Type == "mcp" {
			if _, authErr := s.AuthorizeMCPPlugin(ctx, siteID, ScopeDiagRead); authErr != nil {
				code := errorCodeOf(authErr)
				s.LogMCPDenied(ctx, actor.ClientID, actor.RequestID, "diag.collect", siteID, "", code)
				res.AutoCollectErr = code
				ReportProgress(ctx, 2, 2, "connected")
				return res, nil
			}
		}
		ReportProgress(ctx, 1, 2, "connected; collecting initial diagnostic snapshot")
		collectCtx := WithProgress(ctx, func(p, total float64, msg string) {
			if total > 0 {
				ReportProgress(ctx, 1+(p/total), 2, msg)
			}
		})
		snap, _, cerr := s.CollectSnapshot(collectCtx, actor, siteID, "")
		if cerr != nil {
			res.AutoCollectErr = errorCodeOf(cerr)
		} else {
			res.AutoCollected = true
			res.InitialSnapshot = snap
		}
	} else {
		ReportProgress(ctx, 2, 2, "connected")
	}
	return res, nil
}
