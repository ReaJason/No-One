package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/tunnel"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

type ctxKeyMCPPrincipal struct{}

type MCPPrincipal struct {
	ID                   string
	Name                 string
	ParentTokenID        *string
	IsPrimary            bool
	GrantMode            string
	SiteScope            string
	AllowedGroupIDs      []string
	AllowedSiteIDs       []string
	ControlScopes        []string
	PluginScopes         []string
	AllowedRoots         []string
	DefaultGroupID       string
	AutoBindCreatedSites bool
	ExpiresAt            *string

	mu sync.RWMutex
}

func (p *MCPPrincipal) HasControlScope(scope string) bool {
	if p == nil {
		return false
	}
	return slices.Contains(p.ControlScopes, scope)
}

func (p *MCPPrincipal) hasAllowedSiteID(siteID string) bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Contains(p.AllowedSiteIDs, siteID)
}

func (p *MCPPrincipal) addAllowedSiteID(siteID string) {
	if p == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Contains(p.AllowedSiteIDs, siteID) {
		p.AllowedSiteIDs = append(p.AllowedSiteIDs, siteID)
	}
}

func (p *MCPPrincipal) AllowedSiteIDsSnapshot() []string {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]string(nil), p.AllowedSiteIDs...)
}

func WithMCPPrincipal(ctx context.Context, p *MCPPrincipal) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, ctxKeyMCPPrincipal{}, p)
}

func MCPPrincipalFromContext(ctx context.Context) *MCPPrincipal {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(ctxKeyMCPPrincipal{}).(*MCPPrincipal)
	return p
}

func defaultPrimaryMCPPrincipal() *MCPPrincipal {
	return &MCPPrincipal{
		ID:            PlatformMCPClientID,
		Name:          store.PrimaryMCPTokenName,
		IsPrimary:     true,
		GrantMode:     store.MCPGrantModeSitePolicy,
		SiteScope:     store.MCPSiteScopeAll,
		ControlScopes: AllMCPControlScopes(),
	}
}

func effectiveMCPPrincipal(ctx context.Context) *MCPPrincipal {
	if p := MCPPrincipalFromContext(ctx); p != nil {
		return p
	}
	return defaultPrimaryMCPPrincipal()
}

func principalFromStoredToken(tok store.MCPToken) *MCPPrincipal {
	clientID := tok.ID
	if tok.IsPrimary || clientID == "" {
		clientID = PlatformMCPClientID
	}
	return &MCPPrincipal{
		ID:                   clientID,
		Name:                 tok.Name,
		ParentTokenID:        tok.ParentTokenID,
		IsPrimary:            tok.IsPrimary,
		GrantMode:            tok.GrantMode,
		SiteScope:            tok.SiteScope,
		AllowedGroupIDs:      append([]string(nil), tok.AllowedGroupIDs...),
		AllowedSiteIDs:       append([]string(nil), tok.AllowedSiteIDs...),
		ControlScopes:        append([]string(nil), tok.ControlScopes...),
		PluginScopes:         append([]string(nil), tok.PluginScopes...),
		AllowedRoots:         append([]string(nil), tok.AllowedRoots...),
		DefaultGroupID:       tok.DefaultGroupID,
		AutoBindCreatedSites: tok.AutoBindCreatedSites,
		ExpiresAt:            tok.ExpiresAt,
	}
}

func IsMCPTimestampExpired(expiresAt *string, now time.Time) bool {
	if expiresAt == nil || strings.TrimSpace(*expiresAt) == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, strings.TrimSpace(*expiresAt))
	if err != nil {
		return true
	}
	return now.UTC().After(exp)
}

func isStoredMCPTokenActive(tok store.MCPToken, byID map[string]store.MCPToken, now time.Time) bool {
	if strings.TrimSpace(tok.Token) == "" && strings.TrimSpace(tok.TokenHash) == "" {
		return false
	}
	if tok.Status != store.MCPTokenStatusActive || IsMCPTimestampExpired(tok.ExpiresAt, now) {
		return false
	}
	seen := map[string]bool{tok.ID: true}
	curParent := tok.ParentTokenID
	for curParent != nil && strings.TrimSpace(*curParent) != "" {
		pid := strings.TrimSpace(*curParent)
		if seen[pid] {
			return false
		}
		seen[pid] = true
		parent, ok := byID[pid]
		if !ok {
			return false
		}
		if parent.Status != store.MCPTokenStatusActive || IsMCPTimestampExpired(parent.ExpiresAt, now) {
			return false
		}
		curParent = parent.ParentTokenID
	}
	return true
}

func matchesMCPTokenSecret(presented string, tok store.MCPToken) bool {
	if tok.Token != "" {
		return subtle.ConstantTimeCompare([]byte(presented), []byte(tok.Token)) == 1
	}
	if tok.TokenHash != "" {
		gotHash := sha256Hex(presented)
		return subtle.ConstantTimeCompare([]byte(gotHash), []byte(tok.TokenHash)) == 1
	}
	return false
}

func (s *Service) AuthenticateMCPPrincipal(ctx context.Context, bearerToken string) (*MCPPrincipal, error) {
	bearerToken = strings.TrimSpace(bearerToken)
	if bearerToken == "" {
		return nil, errors.New("missing bearer token")
	}
	now := time.Now().UTC()
	gotHash := sha256Hex(bearerToken)

	var matchedTok *store.MCPToken
	if tok, err := s.store.GetMCPTokenByHash(ctx, gotHash); err == nil && tok != nil {
		if matchesMCPTokenSecret(bearerToken, *tok) {
			matchedTok = tok
		}
	}
	if matchedTok == nil {
		tokens, err := s.store.ListMCPTokens(ctx)
		if err != nil {
			return nil, errors.New("failed to verify bearer token")
		}
		for i := range tokens {
			if matchesMCPTokenSecret(bearerToken, tokens[i]) {
				candidate := tokens[i]
				matchedTok = &candidate
				break
			}
		}
	}

	if matchedTok != nil {
		if matchedTok.Status != store.MCPTokenStatusActive {
			return nil, errors.New("mcp token is disabled")
		}
		if IsMCPTimestampExpired(matchedTok.ExpiresAt, now) {
			cleanCtx := detachedContext(ctx)
			s.cleanupTokenAndChildren(cleanCtx, matchedTok.ID)
			_, _ = s.CleanupTunnelProxiesForOwnerToken(cleanCtx, matchedTok.ID)
			return nil, errors.New("mcp token has expired")
		}
		seen := map[string]bool{matchedTok.ID: true}
		curParent := matchedTok.ParentTokenID
		for curParent != nil && strings.TrimSpace(*curParent) != "" {
			pid := strings.TrimSpace(*curParent)
			if seen[pid] {
				return nil, errors.New("invalid parent token cycle")
			}
			seen[pid] = true
			parent, perr := s.store.GetMCPToken(ctx, pid)
			if perr != nil || parent == nil {
				return nil, errors.New("parent mcp token not found")
			}
			if parent.Status != store.MCPTokenStatusActive {
				return nil, errors.New("parent mcp token is disabled")
			}
			if IsMCPTimestampExpired(parent.ExpiresAt, now) {
				cleanCtx := detachedContext(ctx)
				s.cleanupTokenAndChildren(cleanCtx, parent.ID)
				_, _ = s.CleanupTunnelProxiesForOwnerToken(cleanCtx, matchedTok.ID)
				return nil, errors.New("parent mcp token has expired")
			}
			curParent = parent.ParentTokenID
		}
		_ = s.store.TouchMCPTokenLastUsed(ctx, matchedTok.ID)
		return principalFromStoredToken(*matchedTok), nil
	}

	// Fallback to legacy mcp_config if no row in mcp_tokens matched.
	cfg, err := s.store.GetMCPConfig(ctx)
	if err != nil {
		return nil, errors.New("failed to verify bearer token")
	}
	if !cfg.Configured || (cfg.Token == "" && cfg.TokenHash == "") {
		return nil, errors.New("platform mcp key not configured")
	}
	if cfg.Status != store.MCPTokenStatusActive {
		return nil, errors.New("platform mcp key is disabled")
	}
	var matchedLegacy bool
	if cfg.Token != "" {
		matchedLegacy = subtle.ConstantTimeCompare([]byte(bearerToken), []byte(cfg.Token)) == 1
	} else {
		matchedLegacy = subtle.ConstantTimeCompare([]byte(gotHash), []byte(cfg.TokenHash)) == 1
	}
	if !matchedLegacy {
		return nil, errors.New("invalid bearer token")
	}
	_ = s.store.TouchMCPConfigLastUsed(ctx)
	return defaultPrimaryMCPPrincipal(), nil
}

func (s *Service) HasMCPControlScope(ctx context.Context, scope string) bool {
	return effectiveMCPPrincipal(ctx).HasControlScope(scope)
}

func (s *Service) EffectiveMCPPrincipal(ctx context.Context) *MCPPrincipal {
	return effectiveMCPPrincipal(ctx)
}

func (s *Service) isGroupAllowedForPrincipal(ctx context.Context, p *MCPPrincipal, groupID string) bool {
	if p == nil || p.SiteScope == "" || p.SiteScope == store.MCPSiteScopeAll {
		return true
	}
	if p.SiteScope != store.MCPSiteScopeGroups || len(p.AllowedGroupIDs) == 0 {
		return false
	}
	gid := strings.TrimSpace(groupID)
	if gid == "" {
		gid = store.DefaultGroupID
	}
	if slices.Contains(p.AllowedGroupIDs, gid) {
		return true
	}
	groups, err := s.store.ListSiteGroups(ctx)
	if err != nil {
		return false
	}
	byID := make(map[string]store.SiteGroup, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}
	seen := make(map[string]bool, len(groups))
	cur := gid
	for cur != "" && !seen[cur] {
		seen[cur] = true
		if slices.Contains(p.AllowedGroupIDs, cur) {
			return true
		}
		g, ok := byID[cur]
		if !ok || g.ParentID == nil {
			break
		}
		cur = strings.TrimSpace(*g.ParentID)
	}
	return false
}

func (s *Service) canImportPreserveGroupPathForPrincipal(ctx context.Context, p *MCPPrincipal, groupPath []string, fallbackGroupID string) bool {
	if p == nil || p.SiteScope != store.MCPSiteScopeGroups {
		return true
	}
	if len(groupPath) == 0 {
		return s.isGroupAllowedForPrincipal(ctx, p, fallbackGroupID)
	}
	topSeg := strings.TrimSpace(groupPath[0])
	if topSeg == "" {
		return false
	}
	groups, err := s.store.ListSiteGroups(ctx)
	if err != nil {
		return false
	}
	for _, g := range groups {
		if !g.IsDefault && g.ParentID == nil && strings.EqualFold(g.Name, topSeg) {
			return s.isGroupAllowedForPrincipal(ctx, p, g.ID)
		}
	}
	return false
}

func (s *Service) IsSiteAccessibleToMCP(ctx context.Context, siteID string) (*store.Site, error) {
	trimmed := strings.TrimSpace(siteID)
	if trimmed == "" {
		return nil, ErrAccessDenied
	}
	site, err := s.store.GetSite(ctx, trimmed)
	if err != nil || site == nil {
		return nil, ErrAccessDenied
	}
	p := effectiveMCPPrincipal(ctx)
	switch p.SiteScope {
	case "", store.MCPSiteScopeAll:
		return site, nil
	case store.MCPSiteScopeSites:
		if p.hasAllowedSiteID(site.ID) {
			return site, nil
		}
		return nil, ErrAccessDenied
	case store.MCPSiteScopeGroups:
		if s.isGroupAllowedForPrincipal(ctx, p, site.GroupID) {
			return site, nil
		}
		return nil, ErrAccessDenied
	default:
		return nil, ErrAccessDenied
	}
}

func (s *Service) AuthorizeMCPControl(ctx context.Context, siteID, requiredControlScope string, allowArchived bool) (*store.Site, error) {
	p := effectiveMCPPrincipal(ctx)
	if !p.HasControlScope(requiredControlScope) {
		return nil, fmt.Errorf("%w: token %q lacks required control scope %q", ErrPluginNotAuthorized, p.ID, requiredControlScope)
	}
	if strings.TrimSpace(siteID) == "" {
		return nil, nil
	}
	site, err := s.IsSiteAccessibleToMCP(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if !allowArchived && site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	if site.LifecycleStatus == "revoked" {
		return nil, ErrSiteRevoked
	}
	return site, nil
}

// ConjoinAllowedRoots computes the effective filesystem root prefixes across token-level and site-level restrictions.
// Empty [] means unrestricted ONLY when at least one side is empty; when BOTH are non-empty and disjoint, it fails closed with ErrAccessDenied.
func ConjoinAllowedRoots(tokenRoots, siteRoots []string) ([]string, error) {
	tRoots := normalizeAllowedRoots(tokenRoots)
	sRoots := normalizeAllowedRoots(siteRoots)
	if len(tRoots) == 0 {
		return sRoots, nil
	}
	if len(sRoots) == 0 {
		return tRoots, nil
	}
	seen := make(map[string]bool)
	out := make([]string, 0, min(len(tRoots), len(sRoots)))
	add := func(r string) {
		if r != "" && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	for _, tr := range tRoots {
		for _, sr := range sRoots {
			if fsmanager.CheckAllowedRoots(tr, []string{sr}) == nil {
				add(tr)
			} else if fsmanager.CheckAllowedRoots(sr, []string{tr}) == nil {
				add(sr)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: token allowed_roots and site allowed_roots do not overlap", ErrAccessDenied)
	}
	return out, nil
}

// VerifyMCPProxyChainForPrincipal checks that every hop in proxySiteID's route chain is accessible to the current MCP principal,
// active (not archived/revoked), and holds active permission under the principal's GrantMode.
func (s *Service) VerifyMCPProxyChainForPrincipal(ctx context.Context, proxySiteID string) error {
	proxySiteID = strings.TrimSpace(proxySiteID)
	if proxySiteID == "" {
		return nil
	}
	hop, ok := s.ResolveHop(proxySiteID)
	if !ok || hop == nil {
		return &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: fmt.Sprintf("proxy site %q not found", proxySiteID)}
	}
	p := effectiveMCPPrincipal(ctx)
	now := time.Now().UTC()
	chain := hop.RouteChain
	if len(chain) == 0 {
		chain = []string{proxySiteID}
	}
	for _, hopID := range chain {
		hopSite, accessErr := s.IsSiteAccessibleToMCP(ctx, hopID)
		if accessErr != nil || hopSite == nil || hopSite.ArchivedAt != nil || hopSite.LifecycleStatus == "revoked" {
			return &tunnel.Error{
				Code:    tunnel.CodeMCPProxySiteUnauthorized,
				Message: fmt.Sprintf("mcp_proxy_site_unauthorized: active MCP permission is required for upstream proxy site %q", hopID),
			}
		}
		if p.GrantMode == store.MCPGrantModeTokenDirect {
			if len(p.PluginScopes) == 0 && !p.HasControlScope(ScopeTunnelManage) {
				return &tunnel.Error{
					Code:    tunnel.CodeMCPProxySiteUnauthorized,
					Message: fmt.Sprintf("mcp_proxy_site_unauthorized: active MCP permission is required for upstream proxy site %q", hopID),
				}
			}
			continue
		}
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

func (s *Service) autoBindMCPCreatedSite(ctx context.Context, siteID string) {
	p := MCPPrincipalFromContext(ctx)
	if p == nil || !p.AutoBindCreatedSites || strings.TrimSpace(siteID) == "" {
		return
	}
	if p.SiteScope == store.MCPSiteScopeSites && !p.IsPrimary {
		_ = s.store.AppendMCPTokenAllowedSite(ctx, p.ID, siteID)
		p.addAllowedSiteID(siteID)
	}
	if p.GrantMode == store.MCPGrantModeSitePolicy && len(p.PluginScopes) > 0 {
		if _, err := s.store.GetMCPSitePermission(ctx, siteID); errors.Is(err, store.ErrNotFound) {
			_ = s.store.UpsertMCPSitePermission(ctx, store.MCPSitePermission{
				SiteID:       siteID,
				Scopes:       validatePluginScopes(p.PluginScopes),
				AllowedRoots: normalizeAllowedRoots(p.AllowedRoots),
				ExpiresAt:    p.ExpiresAt,
				UpdatedAt:    nowRFC3339(),
			})
		}
	}
}

func (s *Service) cleanupTokenAndChildren(ctx context.Context, tokenID string) {
	trimmed := strings.TrimSpace(tokenID)
	if trimmed == "" {
		return
	}
	if subs, err := s.store.ListMCPSubTokens(ctx, trimmed); err == nil {
		for _, sub := range subs {
			s.runTokenCleanupHooks(ctx, sub.ID)
		}
	}
	s.runTokenCleanupHooks(ctx, trimmed)
}

// ==================== Desktop Multi-Token Management ====================

type CreateMCPTokenInput struct {
	Name                 string   `json:"name"`
	GrantMode            string   `json:"grant_mode,omitempty"`
	SiteScope            string   `json:"site_scope,omitempty"`
	AllowedGroupIDs      []string `json:"allowed_group_ids,omitempty"`
	AllowedSiteIDs       []string `json:"allowed_site_ids,omitempty"`
	ControlScopes        []string `json:"control_scopes,omitempty"`
	PluginScopes         []string `json:"plugin_scopes,omitempty"`
	AllowedRoots         []string `json:"allowed_roots,omitempty"`
	DefaultGroupID       string   `json:"default_group_id,omitempty"`
	AutoBindCreatedSites bool     `json:"auto_bind_created_sites,omitempty"`
	ExpiresAt            *string  `json:"expires_at,omitempty"`
}

type UpdateMCPTokenInput struct {
	Name                 *string   `json:"name,omitempty"`
	Status               *string   `json:"status,omitempty"`
	GrantMode            *string   `json:"grant_mode,omitempty"`
	SiteScope            *string   `json:"site_scope,omitempty"`
	AllowedGroupIDs      *[]string `json:"allowed_group_ids,omitempty"`
	AllowedSiteIDs       *[]string `json:"allowed_site_ids,omitempty"`
	ControlScopes        *[]string `json:"control_scopes,omitempty"`
	PluginScopes         *[]string `json:"plugin_scopes,omitempty"`
	AllowedRoots         *[]string `json:"allowed_roots,omitempty"`
	DefaultGroupID       *string   `json:"default_group_id,omitempty"`
	AutoBindCreatedSites *bool     `json:"auto_bind_created_sites,omitempty"`
	ExpiresAt            *string   `json:"expires_at,omitempty"`
	ClearExpiresAt       bool      `json:"clear_expires_at,omitempty"`
}

func validateControlScopesStrict(in []string) ([]string, error) {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		sc := strings.TrimSpace(raw)
		if sc == "" {
			continue
		}
		if !IsMCPControlScope(sc) {
			return nil, fmt.Errorf("%w: unknown control scope %q", ErrInvalidInput, sc)
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	return out, nil
}

func validatePluginScopesStrict(in []string) ([]string, error) {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		sc := strings.TrimSpace(raw)
		if sc == "" {
			continue
		}
		if !IsMCPPluginScope(sc) {
			return nil, fmt.Errorf("%w: unknown plugin scope %q", ErrInvalidInput, sc)
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	return out, nil
}

func normalizeIDSlice(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func validateMCPTokenName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("%w: token name is required", ErrInvalidInput)
	}
	if hasControlChars(name) {
		return "", fmt.Errorf("%w: token name must not contain control characters", ErrInvalidInput)
	}
	if len([]rune(name)) > 128 {
		return "", fmt.Errorf("%w: token name must be at most 128 characters", ErrInvalidInput)
	}
	return name, nil
}

func (s *Service) validateTokenGroupAndSiteRefs(ctx context.Context, groupIDs, siteIDs []string, defaultGroupID string) error {
	for _, gid := range groupIDs {
		if gid == store.DefaultGroupID {
			continue
		}
		if _, err := s.store.GetSiteGroup(ctx, gid); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("%w: unknown group_id %q", ErrInvalidInput, gid)
			}
			return err
		}
	}
	for _, sid := range siteIDs {
		if _, err := s.store.GetSite(ctx, sid); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("%w: unknown site_id %q", ErrInvalidInput, sid)
			}
			return err
		}
	}
	if dg := strings.TrimSpace(defaultGroupID); dg != "" && dg != store.DefaultGroupID {
		if _, err := s.store.GetSiteGroup(ctx, dg); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("%w: unknown default_group_id %q", ErrInvalidInput, dg)
			}
			return err
		}
	}
	return nil
}

func (s *Service) ListMCPTokens(ctx context.Context) ([]store.MCPToken, error) {
	return s.store.ListMCPTokens(ctx)
}

func (s *Service) CreateMCPToken(ctx context.Context, in CreateMCPTokenInput) (*store.MCPToken, error) {
	name, err := validateMCPTokenName(in.Name)
	if err != nil {
		return nil, err
	}
	grantMode := strings.TrimSpace(in.GrantMode)
	if grantMode == "" {
		grantMode = store.MCPGrantModeSitePolicy
	}
	if grantMode != store.MCPGrantModeSitePolicy && grantMode != store.MCPGrantModeTokenDirect {
		return nil, fmt.Errorf("%w: grant_mode must be site_policy or token_direct", ErrInvalidInput)
	}
	siteScope := strings.TrimSpace(in.SiteScope)
	if siteScope == "" {
		siteScope = store.MCPSiteScopeAll
	}
	if siteScope != store.MCPSiteScopeAll && siteScope != store.MCPSiteScopeGroups && siteScope != store.MCPSiteScopeSites {
		return nil, fmt.Errorf("%w: site_scope must be all, groups, or sites", ErrInvalidInput)
	}

	controlScopes, err := validateControlScopesStrict(in.ControlScopes)
	if err != nil {
		return nil, err
	}
	pluginScopes, err := validatePluginScopesStrict(in.PluginScopes)
	if err != nil {
		return nil, err
	}
	groupIDs := normalizeIDSlice(in.AllowedGroupIDs)
	siteIDs := normalizeIDSlice(in.AllowedSiteIDs)
	defaultGroupID := strings.TrimSpace(in.DefaultGroupID)
	if err := s.validateTokenGroupAndSiteRefs(ctx, groupIDs, siteIDs, defaultGroupID); err != nil {
		return nil, err
	}
	exp, err := normalizeExpiresAt(in.ExpiresAt)
	if err != nil {
		return nil, err
	}
	roots := normalizeAllowedRoots(in.AllowedRoots)

	secret := "noone_" + randomHex(32)
	hash := sha256Hex(secret)
	now := nowRFC3339()
	tok := store.MCPToken{
		ID:                   newID("mcptok"),
		Name:                 name,
		IsPrimary:            false,
		Token:                secret,
		TokenHash:            hash,
		Status:               store.MCPTokenStatusActive,
		GrantMode:            grantMode,
		SiteScope:            siteScope,
		AllowedGroupIDs:      groupIDs,
		AllowedSiteIDs:       siteIDs,
		ControlScopes:        controlScopes,
		PluginScopes:         pluginScopes,
		AllowedRoots:         roots,
		DefaultGroupID:       defaultGroupID,
		AutoBindCreatedSites: in.AutoBindCreatedSites,
		ExpiresAt:            exp,
		CreatedAt:            now,
	}
	if err := s.store.CreateMCPToken(ctx, tok); err != nil {
		return nil, err
	}
	created, err := s.store.GetMCPToken(ctx, tok.ID)
	if err != nil {
		return nil, err
	}
	hashPrefix := hash
	if len(hashPrefix) > 12 {
		hashPrefix = hashPrefix[:12]
	}
	s.logActivityWithDetails(ctx, AdminActor(), "mcp_token.create", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Created named MCP client token",
		Params: map[string]any{
			"token_id":                created.ID,
			"name":                    created.Name,
			"grant_mode":              created.GrantMode,
			"site_scope":              created.SiteScope,
			"control_scopes":          created.ControlScopes,
			"plugin_scopes":           created.PluginScopes,
			"allowed_roots":           created.AllowedRoots,
			"auto_bind_created_sites": created.AutoBindCreatedSites,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_token",
			Scopes:        created.PluginScopes,
			AllowedRoots:  created.AllowedRoots,
		},
		Result: map[string]any{
			"token_id":          created.ID,
			"token_hash_prefix": hashPrefix,
			"status":            created.Status,
		},
		HighRisk: true,
	})
	return created, nil
}

func (s *Service) UpdateMCPToken(ctx context.Context, id string, in UpdateMCPTokenInput) (*store.MCPToken, error) {
	existing, err := s.store.GetMCPToken(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}

	statusOnlyToggle := in.Status != nil &&
		in.Name == nil &&
		in.GrantMode == nil &&
		in.SiteScope == nil &&
		in.AllowedGroupIDs == nil &&
		in.AllowedSiteIDs == nil &&
		in.ControlScopes == nil &&
		in.PluginScopes == nil &&
		in.AllowedRoots == nil &&
		in.DefaultGroupID == nil &&
		in.AutoBindCreatedSites == nil &&
		in.ExpiresAt == nil &&
		!in.ClearExpiresAt

	updated := *existing
	if in.Name != nil {
		name, nameErr := validateMCPTokenName(*in.Name)
		if nameErr != nil {
			return nil, nameErr
		}
		updated.Name = name
	}
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if st != store.MCPTokenStatusActive && st != store.MCPTokenStatusDisabled {
			return nil, fmt.Errorf("%w: status must be active or disabled", ErrInvalidInput)
		}
		updated.Status = st
	}

	if existing.IsPrimary {
		if in.GrantMode != nil || in.SiteScope != nil || in.AllowedGroupIDs != nil || in.AllowedSiteIDs != nil ||
			in.ControlScopes != nil || in.PluginScopes != nil || in.AllowedRoots != nil || in.ExpiresAt != nil {
			return nil, fmt.Errorf("%w: primary desktop key scopes cannot be restricted; create a named client token instead", ErrInvalidInput)
		}
	} else {
		if in.GrantMode != nil {
			gm := strings.TrimSpace(*in.GrantMode)
			if gm != store.MCPGrantModeSitePolicy && gm != store.MCPGrantModeTokenDirect {
				return nil, fmt.Errorf("%w: grant_mode must be site_policy or token_direct", ErrInvalidInput)
			}
			updated.GrantMode = gm
		}
		if in.SiteScope != nil {
			ss := strings.TrimSpace(*in.SiteScope)
			if ss != store.MCPSiteScopeAll && ss != store.MCPSiteScopeGroups && ss != store.MCPSiteScopeSites {
				return nil, fmt.Errorf("%w: site_scope must be all, groups, or sites", ErrInvalidInput)
			}
			updated.SiteScope = ss
		}
		if in.AllowedGroupIDs != nil {
			updated.AllowedGroupIDs = normalizeIDSlice(*in.AllowedGroupIDs)
		}
		if in.AllowedSiteIDs != nil {
			updated.AllowedSiteIDs = normalizeIDSlice(*in.AllowedSiteIDs)
		}
		if in.ControlScopes != nil {
			cs, csErr := validateControlScopesStrict(*in.ControlScopes)
			if csErr != nil {
				return nil, csErr
			}
			updated.ControlScopes = cs
		}
		if in.PluginScopes != nil {
			ps, psErr := validatePluginScopesStrict(*in.PluginScopes)
			if psErr != nil {
				return nil, psErr
			}
			updated.PluginScopes = ps
		}
		if in.AllowedRoots != nil {
			updated.AllowedRoots = normalizeAllowedRoots(*in.AllowedRoots)
		}
		if in.DefaultGroupID != nil {
			updated.DefaultGroupID = strings.TrimSpace(*in.DefaultGroupID)
		}
		if in.AutoBindCreatedSites != nil {
			updated.AutoBindCreatedSites = *in.AutoBindCreatedSites
		}
		if in.ClearExpiresAt {
			updated.ExpiresAt = nil
		} else if in.ExpiresAt != nil {
			exp, expErr := normalizeExpiresAt(in.ExpiresAt)
			if expErr != nil {
				return nil, expErr
			}
			updated.ExpiresAt = exp
		}
		if err := s.validateTokenGroupAndSiteRefs(ctx, updated.AllowedGroupIDs, updated.AllowedSiteIDs, updated.DefaultGroupID); err != nil {
			return nil, err
		}
		if updated.ParentTokenID != nil && strings.TrimSpace(*updated.ParentTokenID) != "" {
			if err := s.validateSubTokenAgainstParent(ctx, strings.TrimSpace(*updated.ParentTokenID), updated); err != nil {
				return nil, err
			}
		}
	}

	if err := s.store.UpdateMCPToken(ctx, updated); err != nil {
		return nil, err
	}
	reloaded, err := s.store.GetMCPToken(ctx, updated.ID)
	if err != nil {
		return nil, err
	}
	if reloaded.Status == store.MCPTokenStatusDisabled && existing.Status != store.MCPTokenStatusDisabled {
		s.cleanupTokenAndChildren(ctx, reloaded.ID)
	}

	action := "mcp_token.update"
	if statusOnlyToggle {
		if reloaded.Status == store.MCPTokenStatusDisabled {
			action = "mcp_token.disable"
		} else {
			action = "mcp_token.enable"
		}
	}
	s.logActivityWithDetails(ctx, AdminActor(), action, "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated MCP client token",
		Params: map[string]any{
			"token_id":       reloaded.ID,
			"name":           reloaded.Name,
			"status":         reloaded.Status,
			"grant_mode":     reloaded.GrantMode,
			"site_scope":     reloaded.SiteScope,
			"control_scopes": reloaded.ControlScopes,
			"plugin_scopes":  reloaded.PluginScopes,
			"allowed_roots":  reloaded.AllowedRoots,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_token",
			Scopes:        reloaded.PluginScopes,
			AllowedRoots:  reloaded.AllowedRoots,
		},
		Result: map[string]any{
			"token_id": reloaded.ID,
			"status":   reloaded.Status,
		},
		HighRisk: true,
	})
	return reloaded, nil
}

func (s *Service) RotateMCPToken(ctx context.Context, id string) (*store.MCPToken, error) {
	existing, err := s.store.GetMCPToken(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	prefix := "noone_"
	if existing.ParentTokenID != nil && strings.TrimSpace(*existing.ParentTokenID) != "" {
		prefix = "noone_sub_"
	}
	secret := prefix + randomHex(32)
	hash := sha256Hex(secret)
	rotated, err := s.store.RotateMCPTokenSecret(ctx, existing.ID, secret, hash, nowRFC3339())
	if err != nil {
		return nil, err
	}
	hashPrefix := hash
	if len(hashPrefix) > 12 {
		hashPrefix = hashPrefix[:12]
	}
	s.logActivityWithDetails(ctx, AdminActor(), "mcp_token.rotate", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Rotated MCP client token secret",
		Params: map[string]any{
			"token_id": rotated.ID,
			"name":     rotated.Name,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_token",
		},
		Result: map[string]any{
			"token_id":          rotated.ID,
			"token_hash_prefix": hashPrefix,
			"status":            rotated.Status,
		},
		HighRisk: true,
	})
	return rotated, nil
}

func (s *Service) RevokeMCPToken(ctx context.Context, id string) error {
	existing, err := s.store.GetMCPToken(ctx, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if existing.IsPrimary || existing.ID == store.PrimaryMCPTokenID {
		return fmt.Errorf("%w: primary desktop key cannot be deleted; disable or rotate it instead", ErrInvalidInput)
	}
	subs, _ := s.store.ListMCPSubTokens(ctx, existing.ID)
	if err := s.store.DeleteMCPToken(ctx, existing.ID); err != nil {
		return err
	}
	for _, sub := range subs {
		s.runTokenCleanupHooks(ctx, sub.ID)
	}
	s.runTokenCleanupHooks(ctx, existing.ID)

	s.logActivityWithDetails(ctx, AdminActor(), "mcp_token.revoke", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Revoked MCP client token",
		Params: map[string]any{
			"token_id":        existing.ID,
			"name":            existing.Name,
			"subtoken_count":  len(subs),
			"parent_token_id": existing.ParentTokenID,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_token",
		},
		Result: map[string]any{
			"revoked": true,
		},
		HighRisk: true,
	})
	return nil
}

// ==================== /mcp Attenuated Sub-Token Delegation ====================

type IssueMCPSubTokenInput struct {
	Name                 string   `json:"name"`
	AllowedSiteIDs       []string `json:"allowed_site_ids"`
	ControlScopes        []string `json:"control_scopes,omitempty"`
	PluginScopes         []string `json:"plugin_scopes,omitempty"`
	AllowedRoots         []string `json:"allowed_roots,omitempty"`
	TTLSeconds           int      `json:"ttl_seconds,omitempty"`
	AutoBindCreatedSites bool     `json:"auto_bind_created_sites,omitempty"`
}

func (s *Service) validateSubTokenAgainstParent(ctx context.Context, parentID string, child store.MCPToken) error {
	parent, err := s.store.GetMCPToken(ctx, parentID)
	if err != nil {
		return fmt.Errorf("%w: parent token not found", ErrAccessDenied)
	}
	if parent.ParentTokenID != nil && strings.TrimSpace(*parent.ParentTokenID) != "" {
		return fmt.Errorf("%w: sub-tokens cannot own child sub-tokens", ErrAccessDenied)
	}
	if child.GrantMode != parent.GrantMode {
		return fmt.Errorf("%w: sub-token grant_mode must match parent grant_mode %q", ErrAccessDenied, parent.GrantMode)
	}
	if child.SiteScope != store.MCPSiteScopeSites || len(child.AllowedSiteIDs) == 0 {
		return fmt.Errorf("%w: sub-tokens must use site_scope=\"sites\" with non-empty allowed_site_ids", ErrInvalidInput)
	}
	parentCtx := WithMCPPrincipal(ctx, principalFromStoredToken(*parent))
	for _, sid := range child.AllowedSiteIDs {
		if _, accessErr := s.IsSiteAccessibleToMCP(parentCtx, sid); accessErr != nil {
			return fmt.Errorf("%w: site %q is not accessible to parent token", ErrAccessDenied, sid)
		}
	}
	for _, cs := range child.ControlScopes {
		if cs == ScopeMCPTokenIssue {
			return fmt.Errorf("%w: sub-tokens cannot be granted %s", ErrAccessDenied, ScopeMCPTokenIssue)
		}
		if !slices.Contains(parent.ControlScopes, cs) {
			return fmt.Errorf("%w: control scope %q exceeds parent token scopes", ErrAccessDenied, cs)
		}
	}
	if parent.GrantMode == store.MCPGrantModeTokenDirect || len(parent.PluginScopes) > 0 {
		for _, ps := range child.PluginScopes {
			if !slices.Contains(parent.PluginScopes, ps) {
				return fmt.Errorf("%w: plugin scope %q exceeds parent token plugin scopes", ErrAccessDenied, ps)
			}
		}
	}
	parentRoots := normalizeAllowedRoots(parent.AllowedRoots)
	childRoots := normalizeAllowedRoots(child.AllowedRoots)
	if len(parentRoots) > 0 {
		if len(childRoots) == 0 {
			return fmt.Errorf("%w: allowed_roots must be non-empty when parent token restricts allowed_roots", ErrAccessDenied)
		}
		for _, r := range childRoots {
			if rootErr := fsmanager.CheckAllowedRoots(r, parentRoots); rootErr != nil {
				return fmt.Errorf("%w: child allowed_root %q escapes parent allowed_roots", ErrAccessDenied, r)
			}
		}
	}
	if parent.ExpiresAt != nil && strings.TrimSpace(*parent.ExpiresAt) != "" {
		parentExp, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(*parent.ExpiresAt))
		if parseErr != nil {
			return fmt.Errorf("%w: parent token has malformed expiry", ErrAccessDenied)
		}
		if child.ExpiresAt == nil || strings.TrimSpace(*child.ExpiresAt) == "" {
			return fmt.Errorf("%w: sub-token expires_at cannot outlive expiring parent token", ErrAccessDenied)
		}
		childExp, cErr := time.Parse(time.RFC3339, strings.TrimSpace(*child.ExpiresAt))
		if cErr != nil || childExp.After(parentExp) {
			return fmt.Errorf("%w: sub-token expires_at cannot exceed parent expires_at", ErrAccessDenied)
		}
	}
	return nil
}

func (s *Service) ListMCPSubTokensForPrincipal(ctx context.Context) ([]store.MCPToken, error) {
	p := effectiveMCPPrincipal(ctx)
	if p.ParentTokenID != nil && strings.TrimSpace(*p.ParentTokenID) != "" {
		return nil, fmt.Errorf("%w: sub-tokens cannot manage child sub-tokens", ErrAccessDenied)
	}
	return s.store.ListMCPSubTokens(ctx, p.ID)
}

func (s *Service) IssueMCPSubToken(ctx context.Context, actor Actor, in IssueMCPSubTokenInput) (*store.MCPToken, error) {
	p := effectiveMCPPrincipal(ctx)
	logDeny := func(err error) (*store.MCPToken, error) {
		s.logActivityWithDetails(ctx, actor, "mcp_subtoken.create", "", "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Denied MCP sub-token issuance",
			Params: map[string]any{
				"name":             strings.TrimSpace(in.Name),
				"allowed_site_ids": in.AllowedSiteIDs,
				"control_scopes":   in.ControlScopes,
				"plugin_scopes":    in.PluginScopes,
				"allowed_roots":    in.AllowedRoots,
				"ttl_seconds":      in.TTLSeconds,
			},
			AuthScope: &store.ActivityAuthScope{
				RequiredScope: ScopeMCPTokenIssue,
			},
			Result:   errorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}

	if !p.HasControlScope(ScopeMCPTokenIssue) {
		return logDeny(fmt.Errorf("%w: token lacks %s", ErrPluginNotAuthorized, ScopeMCPTokenIssue))
	}
	if p.ParentTokenID != nil && strings.TrimSpace(*p.ParentTokenID) != "" {
		return logDeny(fmt.Errorf("%w: sub-tokens cannot issue child sub-tokens (max delegation depth is 1)", ErrAccessDenied))
	}

	parentTok, err := s.store.GetMCPToken(ctx, p.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) && p.IsPrimary {
			return logDeny(ErrMCPKeyNotConfigured)
		}
		return logDeny(ErrAccessDenied)
	}
	now := time.Now().UTC()
	if parentTok.Status != store.MCPTokenStatusActive || IsMCPTimestampExpired(parentTok.ExpiresAt, now) {
		return logDeny(fmt.Errorf("%w: parent token is inactive or expired", ErrAccessDenied))
	}

	name, err := validateMCPTokenName(in.Name)
	if err != nil {
		return logDeny(err)
	}
	siteIDs := normalizeIDSlice(in.AllowedSiteIDs)
	if len(siteIDs) == 0 {
		return logDeny(fmt.Errorf("%w: allowed_site_ids is required and must be non-empty", ErrInvalidInput))
	}
	parentCtx := WithMCPPrincipal(ctx, p)
	for _, sid := range siteIDs {
		if _, accessErr := s.IsSiteAccessibleToMCP(parentCtx, sid); accessErr != nil {
			return logDeny(fmt.Errorf("%w: site %q is not accessible to parent token", ErrAccessDenied, sid))
		}
	}

	ttl := in.TTLSeconds
	if ttl == 0 {
		ttl = 1800
	}
	if ttl < 60 || ttl > 86400 {
		return logDeny(fmt.Errorf("%w: ttl_seconds must be between 60 and 86400", ErrInvalidInput))
	}
	childExp := now.Add(time.Duration(ttl) * time.Second)
	if parentTok.ExpiresAt != nil && strings.TrimSpace(*parentTok.ExpiresAt) != "" {
		parentExp, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(*parentTok.ExpiresAt))
		if parseErr != nil || !parentExp.After(now) {
			return logDeny(fmt.Errorf("%w: parent token has expired", ErrAccessDenied))
		}
		if childExp.After(parentExp) {
			childExp = parentExp
		}
	}
	expiresAtStr := childExp.UTC().Format(time.RFC3339)

	controlScopes, err := validateControlScopesStrict(in.ControlScopes)
	if err != nil {
		return logDeny(err)
	}
	for _, cs := range controlScopes {
		if cs == ScopeMCPTokenIssue {
			return logDeny(fmt.Errorf("%w: sub-tokens cannot be granted %s", ErrAccessDenied, ScopeMCPTokenIssue))
		}
		if !slices.Contains(p.ControlScopes, cs) {
			return logDeny(fmt.Errorf("%w: requested control scope %q exceeds parent token scopes", ErrAccessDenied, cs))
		}
	}

	pluginScopes, err := validatePluginScopesStrict(in.PluginScopes)
	if err != nil {
		return logDeny(err)
	}
	if p.GrantMode == store.MCPGrantModeTokenDirect || len(p.PluginScopes) > 0 {
		for _, ps := range pluginScopes {
			if !slices.Contains(p.PluginScopes, ps) {
				return logDeny(fmt.Errorf("%w: requested plugin scope %q exceeds parent token plugin scopes", ErrAccessDenied, ps))
			}
		}
	}

	parentRoots := normalizeAllowedRoots(p.AllowedRoots)
	childRoots := normalizeAllowedRoots(in.AllowedRoots)
	if len(parentRoots) > 0 {
		if len(childRoots) == 0 {
			return logDeny(fmt.Errorf("%w: allowed_roots must be non-empty because parent token restricts allowed_roots", ErrAccessDenied))
		}
		for _, r := range childRoots {
			if rootErr := fsmanager.CheckAllowedRoots(r, parentRoots); rootErr != nil {
				return logDeny(fmt.Errorf("%w: child allowed_root %q escapes parent allowed_roots", ErrAccessDenied, r))
			}
		}
	}

	parentID := parentTok.ID
	secret := "noone_sub_" + randomHex(32)
	hash := sha256Hex(secret)
	sub := store.MCPToken{
		ID:                   newID("mcptok"),
		Name:                 name,
		ParentTokenID:        &parentID,
		IsPrimary:            false,
		Token:                secret,
		TokenHash:            hash,
		Status:               store.MCPTokenStatusActive,
		GrantMode:            p.GrantMode,
		SiteScope:            store.MCPSiteScopeSites,
		AllowedGroupIDs:      []string{},
		AllowedSiteIDs:       siteIDs,
		ControlScopes:        controlScopes,
		PluginScopes:         pluginScopes,
		AllowedRoots:         childRoots,
		DefaultGroupID:       p.DefaultGroupID,
		AutoBindCreatedSites: in.AutoBindCreatedSites,
		ExpiresAt:            &expiresAtStr,
		CreatedAt:            nowRFC3339(),
	}
	if err := s.store.CreateMCPToken(ctx, sub); err != nil {
		return logDeny(err)
	}
	created, err := s.store.GetMCPToken(ctx, sub.ID)
	if err != nil {
		return logDeny(err)
	}
	hashPrefix := hash
	if len(hashPrefix) > 12 {
		hashPrefix = hashPrefix[:12]
	}
	s.logActivityWithDetails(ctx, actor, "mcp_subtoken.create", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Issued attenuated MCP worker sub-token",
		Params: map[string]any{
			"token_id":                created.ID,
			"parent_token_id":         parentID,
			"name":                    created.Name,
			"grant_mode":              created.GrantMode,
			"allowed_site_ids":        created.AllowedSiteIDs,
			"control_scopes":          created.ControlScopes,
			"plugin_scopes":           created.PluginScopes,
			"allowed_roots":           created.AllowedRoots,
			"expires_at":              expiresAtStr,
			"auto_bind_created_sites": created.AutoBindCreatedSites,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: ScopeMCPTokenIssue,
			Scopes:        created.PluginScopes,
			AllowedRoots:  created.AllowedRoots,
			ExpiresAt:     expiresAtStr,
		},
		Result: map[string]any{
			"token_id":          created.ID,
			"token_hash_prefix": hashPrefix,
			"expires_at":        expiresAtStr,
		},
		HighRisk: true,
	})
	return created, nil
}

func (s *Service) RevokeMCPSubTokenForPrincipal(ctx context.Context, actor Actor, tokenID string) error {
	p := effectiveMCPPrincipal(ctx)
	trimmed := strings.TrimSpace(tokenID)
	logDeny := func(err error) error {
		s.logActivityWithDetails(ctx, actor, "mcp_subtoken.revoke", "", "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Denied MCP sub-token revocation",
			Params: map[string]any{
				"token_id": trimmed,
			},
			AuthScope: &store.ActivityAuthScope{
				RequiredScope: ScopeMCPTokenIssue,
			},
			Result:   errorResultDetails(err),
			HighRisk: true,
		})
		return err
	}
	if !p.HasControlScope(ScopeMCPTokenIssue) {
		return logDeny(fmt.Errorf("%w: token lacks %s", ErrPluginNotAuthorized, ScopeMCPTokenIssue))
	}
	if p.ParentTokenID != nil && strings.TrimSpace(*p.ParentTokenID) != "" {
		return logDeny(fmt.Errorf("%w: sub-tokens cannot revoke sub-tokens", ErrAccessDenied))
	}
	if trimmed == "" {
		return logDeny(fmt.Errorf("%w: token_id is required", ErrInvalidInput))
	}
	target, err := s.store.GetMCPToken(ctx, trimmed)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return logDeny(ErrAccessDenied)
		}
		return logDeny(err)
	}
	parentID := p.ID
	if target.ParentTokenID == nil || strings.TrimSpace(*target.ParentTokenID) != parentID {
		return logDeny(ErrAccessDenied)
	}
	if err := s.store.DeleteMCPToken(ctx, target.ID); err != nil {
		return logDeny(err)
	}
	s.runTokenCleanupHooks(ctx, target.ID)
	s.logActivityWithDetails(ctx, actor, "mcp_subtoken.revoke", "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Revoked MCP worker sub-token",
		Params: map[string]any{
			"token_id":        target.ID,
			"parent_token_id": parentID,
			"name":            target.Name,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: ScopeMCPTokenIssue,
		},
		Result: map[string]any{
			"revoked":  true,
			"token_id": target.ID,
		},
		HighRisk: true,
	})
	return nil
}
