package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"noone/internal/comm/tunnel"
	"noone/internal/javagen"
	"noone/internal/store"
	"noone/internal/tunnelproxy"
)

type IssuedMCPKey struct {
	Key   store.MCPConfig `json:"key"`
	Token string          `json:"token"`
}

type MCPSitePermissionInput struct {
	Scopes         []string `json:"scopes"`
	AllowedRoots   []string `json:"allowed_roots"`
	ExpiresAt      *string  `json:"expires_at,omitempty"`
	ClearExpiresAt bool     `json:"clear_expires_at,omitempty"`
}

func normalizeExpiresAt(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	s := strings.TrimSpace(*raw)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, fmt.Errorf("%w: expires_at must be valid RFC3339 timestamp", ErrInvalidInput)
	}
	norm := t.UTC().Format(time.RFC3339)
	return &norm, nil
}

func (s *Service) GetMCPConfig(ctx context.Context) (*store.MCPConfig, error) {
	return s.store.GetMCPConfig(ctx)
}

// RotateMCPKey generates the single platform MCP Bearer token (or rotates it if already configured).
// Both the plaintext token (per the local full-visibility policy) and its SHA-256 hash are persisted in SQLite.
func (s *Service) RotateMCPKey(ctx context.Context) (*IssuedMCPKey, error) {
	cur, err := s.store.GetMCPConfig(ctx)
	if err != nil {
		return nil, err
	}
	token := "noone_" + randomHex(32)
	now := nowRFC3339()
	action := "mcp_key.generate"
	cfg := store.MCPConfig{
		Configured: true,
		Token:      token,
		TokenHash:  sha256Hex(token),
		Status:     "active",
		CreatedAt:  now,
	}
	if cur.Configured {
		action = "mcp_key.rotate"
		cfg.CreatedAt = cur.CreatedAt
		cfg.RotatedAt = &now
		cfg.LastUsedAt = cur.LastUsedAt
	}
	if err := s.store.UpsertMCPConfig(ctx, cfg); err != nil {
		return nil, err
	}
	updated, err := s.store.GetMCPConfig(ctx)
	if err != nil {
		return nil, err
	}
	hashPrefix := cfg.TokenHash
	if len(hashPrefix) > 12 {
		hashPrefix = hashPrefix[:12]
	}
	s.logActivityWithDetails(ctx, AdminActor(), action, "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Issued platform MCP Bearer token",
		Params: map[string]any{
			"previous_configured": cur.Configured,
			"status":              cfg.Status,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_key",
		},
		Result: map[string]any{
			"token_hash_prefix": hashPrefix,
			"status":            updated.Status,
		},
		HighRisk: true,
	})
	return &IssuedMCPKey{Key: *updated, Token: token}, nil
}

func (s *Service) SetMCPKeyStatus(ctx context.Context, status string) (*store.MCPConfig, error) {
	if status != "active" && status != "disabled" {
		return nil, fmt.Errorf("%w: invalid mcp key status %q", ErrInvalidInput, status)
	}
	if err := s.store.SetMCPConfigStatus(ctx, status); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrMCPKeyNotConfigured
		}
		return nil, err
	}
	cfg, err := s.store.GetMCPConfig(ctx)
	if err != nil {
		return nil, err
	}
	action := "mcp_key.enable"
	if status == "disabled" {
		action = "mcp_key.disable"
		s.cleanupTokenAndChildren(ctx, PlatformMCPClientID)
	}
	s.logActivityWithDetails(ctx, AdminActor(), action, "", "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated platform MCP key status",
		Params: map[string]any{
			"target_status": status,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_key",
		},
		Result: map[string]any{
			"status": cfg.Status,
		},
		HighRisk: true,
	})
	return cfg, nil
}

func (s *Service) AuthenticateMCPToken(ctx context.Context, token string) (*store.MCPConfig, error) {
	principal, err := s.AuthenticateMCPPrincipal(ctx, token)
	if err != nil {
		return nil, err
	}
	if principal.IsPrimary {
		if cfg, cfgErr := s.store.GetMCPConfig(ctx); cfgErr == nil && cfg != nil && cfg.Configured {
			return cfg, nil
		}
	}
	return &store.MCPConfig{
		Configured: true,
		Token:      strings.TrimSpace(token),
		Status:     store.MCPTokenStatusActive,
	}, nil
}

func (s *Service) ListMCPSitePermissions(ctx context.Context) ([]store.MCPSitePermission, error) {
	return s.store.ListMCPSitePermissions(ctx)
}

func (s *Service) SetMCPSitePermission(ctx context.Context, siteID string, in MCPSitePermissionInput) (*store.MCPSitePermission, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	scopes := validatePluginScopes(in.Scopes)
	roots := normalizeAllowedRoots(in.AllowedRoots)

	var exp *string
	if !in.ClearExpiresAt {
		if in.ExpiresAt != nil {
			var err error
			exp, err = normalizeExpiresAt(in.ExpiresAt)
			if err != nil {
				return nil, err
			}
		} else if existing, err := s.store.GetMCPSitePermission(ctx, siteID); err == nil {
			exp = existing.ExpiresAt
		}
	}

	if len(scopes) == 0 && len(roots) == 0 && exp == nil {
		if err := s.store.DeleteMCPSitePermission(ctx, siteID); err != nil {
			return nil, err
		}
		s.logActivityWithDetails(ctx, AdminActor(), "mcp_site_perm.revoke", siteID, "", "allow", "ok", &store.ActivityDetails{
			Summary: "Cleared MCP plugin permissions for site",
			Params: map[string]any{
				"clear_expires_at": in.ClearExpiresAt,
			},
			AuthScope: &store.ActivityAuthScope{
				RequiredScope: "admin:mcp_perm",
				Scopes:        []string{},
				AllowedRoots:  []string{},
			},
			Result: map[string]any{
				"revoked": true,
			},
			HighRisk: true,
		})
		return &store.MCPSitePermission{
			SiteID:       siteID,
			Scopes:       []string{},
			AllowedRoots: []string{},
		}, nil
	}

	perm := store.MCPSitePermission{
		SiteID:       siteID,
		Scopes:       scopes,
		AllowedRoots: roots,
		ExpiresAt:    exp,
		UpdatedAt:    nowRFC3339(),
	}
	if err := s.store.UpsertMCPSitePermission(ctx, perm); err != nil {
		return nil, err
	}
	permScope := &store.ActivityAuthScope{
		RequiredScope: "admin:mcp_perm",
		Scopes:        scopes,
		AllowedRoots:  roots,
	}
	if exp != nil {
		permScope.ExpiresAt = *exp
	}
	s.logActivityWithDetails(ctx, AdminActor(), "mcp_site_perm.update", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated MCP site plugin authorization",
		Params: map[string]any{
			"scopes":           scopes,
			"allowed_roots":    roots,
			"clear_expires_at": in.ClearExpiresAt,
		},
		AuthScope: permScope,
		Result: map[string]any{
			"updated": true,
		},
		HighRisk: true,
	})
	return &perm, nil
}

func (s *Service) RevokeMCPSitePermission(ctx context.Context, siteID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return err
	}
	if err := s.store.DeleteMCPSitePermission(ctx, siteID); err != nil {
		return err
	}
	s.logActivityWithDetails(ctx, AdminActor(), "mcp_site_perm.revoke", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Revoked MCP site plugin authorization",
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:mcp_perm",
			Scopes:        []string{},
			AllowedRoots:  []string{},
		},
		Result: map[string]any{
			"revoked": true,
		},
		HighRisk: true,
	})
	return nil
}

// IsMCPSitePermissionExpired reports whether a site's plugin permission has expired (or has a malformed expiry).
func IsMCPSitePermissionExpired(perm *store.MCPSitePermission, now time.Time) bool {
	if perm == nil || perm.ExpiresAt == nil || strings.TrimSpace(*perm.ExpiresAt) == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, strings.TrimSpace(*perm.ExpiresAt))
	if err != nil {
		// Fail closed on malformed expiry timestamp
		return true
	}
	return now.UTC().After(exp)
}

// AuthorizeMCPPlugin checks whether the current MCP principal and target site allow requiredScope
// and returns the effective conjoined allowed_roots.
func (s *Service) AuthorizeMCPPlugin(ctx context.Context, siteID, requiredScope string) ([]string, error) {
	p := effectiveMCPPrincipal(ctx)
	site, err := s.IsSiteAccessibleToMCP(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	if site.LifecycleStatus == "revoked" {
		return nil, ErrSiteRevoked
	}

	var effectiveRoots []string
	switch p.GrantMode {
	case store.MCPGrantModeTokenDirect:
		if !slices.Contains(p.PluginScopes, requiredScope) {
			return nil, ErrPluginNotAuthorized
		}
		effectiveRoots = normalizeAllowedRoots(p.AllowedRoots)
	default:
		if len(p.PluginScopes) > 0 && !slices.Contains(p.PluginScopes, requiredScope) {
			return nil, ErrPluginNotAuthorized
		}
		perm, permErr := s.store.GetMCPSitePermission(ctx, siteID)
		if permErr != nil {
			if errors.Is(permErr, store.ErrNotFound) {
				return nil, ErrPluginNotAuthorized
			}
			return nil, permErr
		}
		if IsMCPSitePermissionExpired(perm, time.Now().UTC()) {
			return nil, ErrPluginAuthExpired
		}
		if !slices.Contains(perm.Scopes, requiredScope) {
			return nil, ErrPluginNotAuthorized
		}
		effectiveRoots, err = ConjoinAllowedRoots(p.AllowedRoots, perm.AllowedRoots)
		if err != nil {
			return nil, err
		}
	}

	if proxySiteID := strings.TrimSpace(site.ProxySiteID); proxySiteID != "" {
		if chainErr := s.VerifyMCPProxyChainForPrincipal(ctx, proxySiteID); chainErr != nil {
			return nil, chainErr
		}
	}
	return effectiveRoots, nil
}

// EffectiveSitePluginPermission returns active scopes & roots for a site under the current MCP principal.
func (s *Service) EffectiveSitePluginPermission(ctx context.Context, siteID string) (scopes, roots []string, expiresAt *string, expired bool) {
	p := effectiveMCPPrincipal(ctx)
	now := time.Now().UTC()
	if p.GrantMode == store.MCPGrantModeTokenDirect {
		if IsMCPTimestampExpired(p.ExpiresAt, now) {
			return []string{}, []string{}, p.ExpiresAt, true
		}
		return nonNilPluginScopes(p.PluginScopes), normalizeAllowedRoots(p.AllowedRoots), p.ExpiresAt, false
	}

	perm, err := s.store.GetMCPSitePermission(ctx, siteID)
	if err != nil || perm == nil {
		return []string{}, []string{}, nil, false
	}
	if IsMCPSitePermissionExpired(perm, now) {
		return []string{}, []string{}, perm.ExpiresAt, true
	}
	effScopes := perm.Scopes
	if len(p.PluginScopes) > 0 {
		filtered := make([]string, 0, len(perm.Scopes))
		for _, sc := range perm.Scopes {
			if slices.Contains(p.PluginScopes, sc) {
				filtered = append(filtered, sc)
			}
		}
		effScopes = filtered
	}
	effRoots := perm.AllowedRoots
	if len(p.AllowedRoots) > 0 {
		conjoined, cerr := ConjoinAllowedRoots(p.AllowedRoots, perm.AllowedRoots)
		if cerr != nil {
			// Disjoint roots cannot grant any file access; filter out file scopes rather than returning unrestricted [].
			noFileScopes := make([]string, 0, len(effScopes))
			for _, sc := range effScopes {
				if sc != ScopeFileRead && sc != ScopeFileWrite {
					noFileScopes = append(noFileScopes, sc)
				}
			}
			effScopes = noFileScopes
			effRoots = normalizeAllowedRoots(p.AllowedRoots)
		} else {
			effRoots = conjoined
		}
	}
	return nonNilPluginScopes(effScopes), nonNilPluginScopes(effRoots), perm.ExpiresAt, false
}

func nonNilPluginScopes(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return append([]string(nil), in...)
}

// ==================== Local Data & Activity ====================

func (s *Service) ExportDatabase(ctx context.Context, destPath string) (string, error) {
	if strings.TrimSpace(destPath) == "" {
		destPath = filepath.Join(s.workspaceDir, "exports", fmt.Sprintf("noone-export-%s.db", time.Now().UTC().Format("20060102-150405")))
	}
	cleanDest := sanitizePath(destPath)
	if err := s.store.VacuumInto(ctx, destPath); err != nil {
		s.logActivityWithDetails(ctx, AdminActor(), "workspace.export_db", "", cleanDest, "allow", "error", &store.ActivityDetails{
			Summary:    "Failed to export SQLite workspace snapshot",
			Params:     map[string]any{"dest_path": cleanDest},
			TargetPath: cleanDest,
			Result:     errorResultDetails(err),
		})
		return "", err
	}
	res := map[string]any{"path": cleanDest}
	if st, err := os.Stat(destPath); err == nil {
		res["size_bytes"] = st.Size()
	}
	s.logActivityWithDetails(ctx, AdminActor(), "workspace.export_db", "", cleanDest, "allow", "ok", &store.ActivityDetails{
		Summary:    "Exported SQLite workspace snapshot via VACUUM INTO",
		Params:     map[string]any{"dest_path": cleanDest},
		TargetPath: cleanDest,
		Result:     res,
	})
	return destPath, nil
}

func (s *Service) ListActivityFiltered(ctx context.Context, f store.ActivityFilter) ([]store.ActivityEntry, error) {
	return s.store.ListActivityFiltered(ctx, f)
}

func (s *Service) CountActivityFiltered(ctx context.Context, f store.ActivityFilter) (int, error) {
	return s.store.CountActivityFiltered(ctx, f)
}

func (s *Service) GetSiteSnapshotStat(ctx context.Context, siteID string) (store.SiteSnapshotStat, error) {
	return s.store.GetSiteSnapshotStat(ctx, siteID)
}

func (s *Service) LogMCPDenied(ctx context.Context, clientID, reqID, action, siteID, path, code string) {
	s.logActivity(ctx, Actor{Type: "mcp", ClientID: clientID, RequestID: ensureReqID(reqID)}, action, siteID, sanitizePath(path), "deny", code)
}

func (s *Service) LogActivity(ctx context.Context, actor Actor, action, siteID, resultCode string) {
	s.logActivity(ctx, actor, action, siteID, "", "allow", resultCode)
}

func detachedContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}

func (s *Service) logActivity(ctx context.Context, actor Actor, action, siteID, targetPath, decision, resultCode string) {
	actType := actor.Type
	if actType != "mcp" {
		actType = "admin"
	}
	_ = s.store.AppendActivity(detachedContext(ctx), store.ActivityEntry{
		ID:           newID("act"),
		CreatedAt:    nowRFC3339(),
		ActorType:    actType,
		ClientID:     actor.ClientID,
		RequestID:    ensureReqID(actor.RequestID),
		Action:       action,
		TargetSiteID: siteID,
		TargetPath:   targetPath,
		Decision:     decision,
		ResultCode:   resultCode,
	})
}

// ==================== Helpers ====================

func validatePluginScopes(in []string) []string {
	valid := make(map[string]bool, len(AllMCPPluginScopes()))
	for _, s := range AllMCPPluginScopes() {
		valid[s] = true
	}
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if valid[s] && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func normalizeAllowedRoots(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, r := range in {
		r = strings.TrimSpace(r)
		if r != "" && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

func errorCodeOf(err error) string {
	if err == nil {
		return "ok"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if coded, ok := errors.AsType[interface {
		error
		ErrorCode() string
	}](err); ok {
		if code := strings.TrimSpace(coded.ErrorCode()); code != "" {
			return code
		}
		return "error"
	}
	switch {
	case errors.Is(err, store.ErrProxyConflict):
		return tunnel.CodeProxyConflict
	case errors.Is(err, tunnelproxy.ErrListenConflict):
		return "tunnel_proxy_listen_conflict"
	case errors.Is(err, tunnelproxy.ErrInvalidListenHost), errors.Is(err, tunnelproxy.ErrInvalidConfig):
		return "invalid_input"
	case errors.Is(err, ErrSiteArchived):
		return "site_archived"
	case errors.Is(err, ErrSiteRevoked):
		return "site_revoked"
	case errors.Is(err, ErrCredentialMissing):
		return "credential_missing"
	case errors.Is(err, ErrCredentialUnbound):
		return "credential_unbound"
	case errors.Is(err, ErrAccessDenied):
		return "access_denied"
	case errors.Is(err, ErrPluginNotAuthorized):
		return "authorization_required"
	case errors.Is(err, ErrPluginAuthExpired):
		return "authorization_expired"
	case errors.Is(err, ErrMCPKeyNotConfigured):
		return "mcp_key_not_configured"
	case errors.Is(err, ErrInvalidInput):
		return "invalid_input"
	case errors.Is(err, javagen.ErrUnavailable):
		return "javagen_unavailable"
	case errors.Is(err, javagen.ErrTimeout):
		return "javagen_timeout"
	case errors.Is(err, javagen.ErrIntegrity):
		return "javagen_integrity_error"
	case errors.Is(err, store.ErrAlreadyRunning):
		return "already_running"
	case errors.Is(err, store.ErrIdempotencyClash):
		return "idempotency_conflict"
	case errors.Is(err, store.ErrNotFound):
		return "not_found"
	case errors.Is(err, store.ErrTrafficProfileInUse):
		return "traffic_profile_in_use"
	case errors.Is(err, store.ErrRelayPipelineInUse):
		return "relay_pipeline_in_use"
	case errors.Is(err, store.ErrBuiltinRelayPipeline):
		return "access_denied"
	case errors.Is(err, store.ErrConflict):
		return "conflict"
	default:
		return "error"
	}
}
