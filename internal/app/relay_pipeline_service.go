package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"noone/internal/comm/carrier"
	"noone/internal/comm/netdial"
	"noone/internal/comm/relay"
	"noone/internal/comm/tlsfp"
	"noone/internal/store"
)

type TestRelayPipelineInput struct {
	Pipeline          *relay.PipelineSpec `json:"pipeline,omitempty"`
	PipelineID        string              `json:"pipeline_id,omitempty"`
	Endpoint          string              `json:"endpoint,omitempty"`
	SiteID            string              `json:"site_id,omitempty"`
	ProxyURL          string              `json:"proxy_url,omitempty"`
	ProxySiteID       string              `json:"proxy_site_id,omitempty"`
	TLSVerify         *bool               `json:"tls_verify,omitempty"`
	CACertPEM         string              `json:"ca_cert_pem,omitempty"`
	TLSFingerprint    string              `json:"tls_fingerprint,omitempty"`
	TLSJA3            string              `json:"tls_ja3,omitempty"`
	CustomHeaders     map[string]string   `json:"custom_headers,omitempty"`
	CustomQueryParams map[string]string   `json:"custom_query_params,omitempty"`
	RelayVars         map[string]string   `json:"relay_vars,omitempty"`
	SampleMethod      string              `json:"sample_method,omitempty"`
	SampleBody        string              `json:"sample_body,omitempty"`
}

func (s *Service) ListRelayPipelines(ctx context.Context) ([]relay.PipelineSpec, error) {
	return s.store.ListRelayPipelines(ctx)
}

func (s *Service) GetRelayPipeline(ctx context.Context, id string) (*relay.PipelineSpec, error) {
	return s.store.GetRelayPipeline(ctx, id)
}

func (s *Service) CreateRelayPipeline(ctx context.Context, spec relay.PipelineSpec) (*relay.PipelineSpec, error) {
	spec.IsBuiltin = false
	spec.SiteCount = 0
	if strings.TrimSpace(spec.ID) == "" {
		spec.ID = newID("relay")
	}
	spec = spec.WithHash()
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	created, err := s.store.CreateRelayPipeline(ctx, spec)
	if err != nil {
		return nil, err
	}
	s.logActivity(ctx, AdminActor(), "relay_pipeline.create", created.ID, "", "allow", "ok")
	return created, nil
}

func (s *Service) UpdateRelayPipeline(ctx context.Context, id string, spec relay.PipelineSpec) (*relay.PipelineSpec, error) {
	trimmedID := strings.TrimSpace(id)
	existing, err := s.store.GetRelayPipeline(ctx, trimmedID)
	if err != nil {
		return nil, err
	}
	if existing.IsBuiltin {
		return nil, fmt.Errorf("%w: cannot modify builtin relay pipeline", ErrAccessDenied)
	}

	spec.ID = existing.ID
	spec.IsBuiltin = false
	spec.SiteCount = 0
	spec.CreatedAt = existing.CreatedAt
	spec = spec.WithHash()
	if err := spec.Validate(); err != nil {
		return nil, err
	}

	s.topologyWriteMu.Lock()
	updated, err := s.store.UpdateRelayPipeline(ctx, spec)
	if err != nil {
		s.topologyWriteMu.Unlock()
		if errors.Is(err, store.ErrBuiltinRelayPipeline) {
			return nil, fmt.Errorf("%w: cannot modify builtin relay pipeline", ErrAccessDenied)
		}
		return nil, err
	}
	boundSiteIDs, _ := s.store.ListSiteIDsByRelayPipeline(ctx, updated.ID)
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	for _, siteID := range boundSiteIDs {
		s.invalidateSiteCache(siteID, true)
	}
	s.invalidateAffectedTopologyBranches(ctx, affected)
	for _, siteID := range boundSiteIDs {
		s.notifySiteChanged(siteID)
	}

	s.logActivity(ctx, AdminActor(), "relay_pipeline.update", updated.ID, "", "allow", "ok")
	return updated, nil
}

func (s *Service) DeleteRelayPipeline(ctx context.Context, id string) error {
	trimmedID := strings.TrimSpace(id)
	existing, err := s.store.GetRelayPipeline(ctx, trimmedID)
	if err != nil {
		return err
	}
	if existing.IsBuiltin {
		return fmt.Errorf("%w: cannot delete builtin relay pipeline", ErrAccessDenied)
	}
	if err := s.store.DeleteRelayPipeline(ctx, trimmedID); err != nil {
		if errors.Is(err, store.ErrBuiltinRelayPipeline) {
			return fmt.Errorf("%w: cannot delete builtin relay pipeline", ErrAccessDenied)
		}
		if errors.Is(err, store.ErrRelayPipelineInUse) {
			s.logActivity(ctx, AdminActor(), "relay_pipeline.delete", trimmedID, "", "deny", "relay_pipeline_in_use")
		}
		return err
	}
	s.logActivity(ctx, AdminActor(), "relay_pipeline.delete", trimmedID, "", "allow", "ok")
	return nil
}

func (s *Service) ImportRelayPipeline(ctx context.Context, spec relay.PipelineSpec) (*relay.PipelineSpec, error) {
	spec.IsBuiltin = false
	spec.SiteCount = 0
	trimmedID := strings.TrimSpace(spec.ID)
	if trimmedID == "" {
		spec.ID = newID("relay")
	} else if _, err := s.store.GetRelayPipeline(ctx, trimmedID); err == nil {
		spec.ID = newID("relay")
	}
	spec = spec.WithHash()
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	created, err := s.store.CreateRelayPipeline(ctx, spec)
	if err != nil {
		return nil, err
	}
	s.logActivity(ctx, AdminActor(), "relay_pipeline.import", created.ID, "", "allow", "ok")
	return created, nil
}

type stickyCookieJarAdapter struct {
	store *netdial.StickyCookieStore
}

func (a stickyCookieJarAdapter) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if a.store != nil {
		a.store.SetCookies(u, cookies)
	}
}

func (a stickyCookieJarAdapter) Cookies(u *url.URL) []*http.Cookie {
	if a.store == nil {
		return nil
	}
	m := a.store.CookiesForRequest(u)
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]*http.Cookie, 0, len(keys))
	for _, k := range keys {
		out = append(out, &http.Cookie{Name: k, Value: m[k]})
	}
	return out
}

func (s *Service) TestRelayPipeline(ctx context.Context, req TestRelayPipelineInput) (*relay.TestRunResult, error) {
	var site *store.Site
	if siteID := strings.TrimSpace(req.SiteID); siteID != "" {
		loaded, err := s.store.GetSite(ctx, siteID)
		if err != nil {
			return nil, err
		}
		site = loaded
	}

	var spec relay.PipelineSpec
	switch {
	case req.Pipeline != nil:
		spec = *req.Pipeline
		if strings.TrimSpace(spec.ID) == "" {
			spec.ID = "relay-draft-test"
		}
	case strings.TrimSpace(req.PipelineID) != "":
		loaded, err := s.store.GetRelayPipeline(ctx, req.PipelineID)
		if err != nil {
			return nil, err
		}
		spec = *loaded
	case site != nil && site.RelayPipeline != nil:
		spec = *site.RelayPipeline
	default:
		return nil, fmt.Errorf("%w: pipeline or pipeline_id is required", ErrInvalidInput)
	}
	spec = spec.WithHash()
	if err := spec.Validate(); err != nil {
		return nil, err
	}

	endpoint := strings.TrimSpace(req.Endpoint)
	if endpoint == "" && site != nil {
		endpoint = strings.TrimSpace(site.Endpoint)
	}
	ep, err := validateEndpointURL(endpoint)
	if err != nil {
		return nil, err
	}
	if ep == "" {
		return nil, fmt.Errorf("%w: endpoint is required", ErrInvalidInput)
	}
	if carrier.IsDubboEndpoint(ep) {
		return nil, fmt.Errorf("%w: relay pipelines require an http, https, ws, or wss endpoint", ErrInvalidInput)
	}

	proxyURL := strings.TrimSpace(req.ProxyURL)
	proxySiteID := strings.TrimSpace(req.ProxySiteID)
	if proxyURL == "" && proxySiteID == "" && site != nil {
		proxyURL = strings.TrimSpace(site.ProxyURL)
		proxySiteID = strings.TrimSpace(site.ProxySiteID)
	}
	fullProxy, resolvedProxySiteID, err := resolveSiteProxyInputs("", proxyURL, proxySiteID)
	if err != nil {
		return nil, err
	}

	tlsVerify := false
	if site != nil {
		tlsVerify = site.TLSVerify
	}
	if req.TLSVerify != nil {
		tlsVerify = *req.TLSVerify
	}

	caCertPEM := strings.TrimSpace(req.CACertPEM)
	if caCertPEM == "" && site != nil {
		caCertPEM = strings.TrimSpace(site.CACertPEM)
	}

	tlsFP := strings.TrimSpace(req.TLSFingerprint)
	tlsJA3 := strings.TrimSpace(req.TLSJA3)
	if tlsFP == "" && tlsJA3 == "" && site != nil {
		tlsFP = site.TLSFingerprint
		tlsJA3 = site.TLSJA3
	}
	normTLSFP, normTLSJA3, _, tlsErr := tlsfp.ValidateConfig(tlsFP, tlsJA3)
	if tlsErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, tlsErr)
	}

	headers := req.CustomHeaders
	if headers == nil && site != nil {
		headers = site.CustomHeaders
	}
	validHeaders, err := carrier.ValidateCustomHeaders(headers)
	if err != nil {
		return nil, err
	}

	queryParams := req.CustomQueryParams
	if queryParams == nil && site != nil {
		queryParams = site.CustomQueryParams
	}
	validQueryParams, err := carrier.ValidateCustomQueryParams(queryParams)
	if err != nil {
		return nil, err
	}

	mergedVars := make(map[string]string)
	if site != nil && len(site.RelayVars) > 0 {
		maps.Copy(mergedVars, site.RelayVars)
	}
	if len(req.RelayVars) > 0 {
		maps.Copy(mergedVars, req.RelayVars)
	}
	validatedVars, err := relay.ValidateRelayVars(spec, mergedVars)
	if err != nil {
		return nil, err
	}

	var (
		dialContext netdial.DialFunc
		poolOpts    = netdial.DirectPoolOptions()
		routeKey    = "relay-test"
	)
	if resolvedProxySiteID != "" {
		snap := s.topology.Load()
		if err := s.validateProxySiteTarget(snap, "", resolvedProxySiteID); err != nil {
			return nil, err
		}
		var expectedHopRouteKey string
		if snap != nil {
			if hopNode := snap.Nodes[resolvedProxySiteID]; hopNode != nil {
				expectedHopRouteKey = hopNode.RouteKey
			}
		}
		if s.tunnels != nil {
			dialContext = s.tunnels.SiteNetDialer(resolvedProxySiteID, expectedHopRouteKey, nil, false)
		}
		poolOpts = netdial.SiteProxyPoolOptions()
		routeKey = "relay-test:" + expectedHopRouteKey
		fullProxy = ""
	}

	stack, err := netdial.NewEndpointStack(netdial.StackConfig{
		RouteKey:       routeKey,
		ProxyURL:       fullProxy,
		DialContext:    dialContext,
		TLSVerify:      tlsVerify,
		CACertPEM:      caCertPEM,
		TLSFingerprint: normTLSFP,
		TLSJA3:         normTLSJA3,
		Pool:           poolOpts,
	})
	if err != nil {
		return nil, err
	}
	defer stack.Close()

	sampleMethod := strings.ToUpper(strings.TrimSpace(req.SampleMethod))
	if sampleMethod == "" {
		sampleMethod = http.MethodPost
	}

	res := relay.TestRun(ctx, relay.TestRunRequest{
		Spec:         spec,
		Endpoint:     ep,
		RelayVars:    validatedVars,
		SiteHeaders:  validHeaders,
		SiteQuery:    validQueryParams,
		SampleMethod: sampleMethod,
		SampleBody:   []byte(req.SampleBody),
		Client:       stack.HTTPClient(true),
		CookieJar:    stickyCookieJarAdapter{store: stack.StickyCookies()},
		Timeout:      s.pingTimeout,
	})
	return &res, nil
}
