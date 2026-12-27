package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/diag"
	"noone/internal/privilege"
	"noone/internal/store"
)

type privAllowedRootsCtxKey struct{}

func withPrivAllowedRoots(ctx context.Context, roots []string) context.Context {
	if len(roots) == 0 {
		return ctx
	}
	return context.WithValue(ctx, privAllowedRootsCtxKey{}, append([]string(nil), roots...))
}

func privAllowedRootsFromContext(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	roots, _ := ctx.Value(privAllowedRootsCtxKey{}).([]string)
	return roots
}

type privilegeBackend struct {
	svc *Service
}

func (b *privilegeBackend) InvokePrivCore(ctx context.Context, siteID string, args map[string]any, timeoutMS uint32) (*privilege.CoreInvocation, error) {
	if timeoutMS == 0 {
		return nil, privilege.NewError("invalid_input", "priv.core timeout_ms must be positive", false, nil)
	}
	if timeoutMS > session.MaxTimeoutMS {
		timeoutMS = session.MaxTimeoutMS
	}
	timeout := max(b.svc.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+6*time.Second)
	call, err := b.svc.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		return nil, err
	}
	defer call.cancel()

	payload, entry, pluginVer, _, err := b.svc.resolveBuiltinPluginArtifact(call.ctx, call.site, call.keys, call.sess, privilege.PluginID)
	if err != nil {
		return nil, err
	}
	effectiveArgs := make(map[string]any, len(args)+4)
	maps.Copy(effectiveArgs, args)
	if strings.EqualFold(strings.TrimSpace(call.site.Runtime), "java") &&
		strings.EqualFold(strings.TrimSpace(ntlv.ScalarString(effectiveArgs["action"])), "elevate") {
		var osArch, peArch, stagingDir string
		if snapshot, snapErr := loadLatestSysInfoSnapshot(call.ctx, b.svc.store, call.site.ID); snapErr == nil && snapshot != nil {
			if snapshot.Host.OSArch != nil {
				osArch = strings.TrimSpace(*snapshot.Host.OSArch)
			}
			if osArch == "" {
				osArch = strings.TrimSpace(snapshot.Host.Arch)
			}
			if snapshot.Host.PEArch != nil {
				peArch = strings.TrimSpace(*snapshot.Host.PEArch)
			}
			if snapshot.Filesystem != nil && snapshot.Filesystem.TempDir != nil {
				stagingDir = strings.TrimSpace(*snapshot.Filesystem.TempDir)
			}
		}
		if osArch == "" && call.site.Capabilities != nil {
			osArch = strings.TrimSpace(call.site.Capabilities.Runtime.Arch)
		}
		if osArch == "" {
			osArch = "amd64"
		}
		helperBin, _, helperSHA, herr := assets.ResolveNativeHelperBinary("windows", osArch, peArch)
		if herr != nil {
			return nil, privilege.NewError("helper_not_available", herr.Error(), false, nil)
		}
		if _, exists := effectiveArgs["helper_payload_b64"]; !exists {
			effectiveArgs["helper_payload_b64"] = []byte(base64.StdEncoding.EncodeToString(helperBin))
		}
		if _, exists := effectiveArgs["helper_sha256"]; !exists {
			effectiveArgs["helper_sha256"] = []byte(helperSHA)
		}
		if stagingDir != "" {
			if _, exists := effectiveArgs["staging_dir"]; !exists {
				effectiveArgs["staging_dir"] = []byte(stagingDir)
			}
		}
		if roots := privAllowedRootsFromContext(ctx); len(roots) > 0 {
			if _, exists := effectiveArgs["allowed_roots"]; !exists {
				effectiveArgs["allowed_roots"] = []byte(strings.Join(roots, "\n"))
			}
		}
	}
	started := time.Now()
	resp, err := call.sess.InvokePlugin(call.ctx, session.PluginExecRequest{
		PluginID:  privilege.PluginID,
		PluginVer: pluginVer,
		Payload:   payload,
		Entry:     entry,
		Args:      effectiveArgs,
		TimeoutMS: timeoutMS,
		Internal:  true,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		code := strings.TrimSpace(resp.ErrorCode)
		if code == "" {
			code = "plugin_exec_failed"
		}
		return nil, privilege.NewError(code, resp.ErrorMessage, false, map[string]any{
			"plugin_id": privilege.PluginID,
		})
	}
	durationMS := resp.DurationMS
	if durationMS == 0 {
		durationMS = time.Since(started).Milliseconds()
	}
	data := make(map[string]any, len(resp.Data))
	maps.Copy(data, resp.Data)
	return &privilege.CoreInvocation{
		Data:           data,
		BootInstanceID: resp.BootInstanceID,
		DurationMS:     durationMS,
	}, nil
}

func (b *privilegeBackend) PrivTargetContext(ctx context.Context, siteID string) (privilege.TargetContext, error) {
	site, err := b.svc.store.GetSite(ctx, siteID)
	if err != nil {
		return privilege.TargetContext{}, err
	}
	profile, err := b.svc.resolveSiteTargetProfile(ctx, site, nil)
	if err != nil {
		return privilege.TargetContext{}, err
	}
	snapshot, err := loadLatestSysInfoSnapshot(ctx, b.svc.store, site.ID)
	if err != nil {
		return privilege.TargetContext{}, err
	}
	target := privilege.TargetContext{
		SiteRuntime: site.Runtime,
		Profile:     profile,
	}
	if snapshot == nil {
		return target, nil
	}
	target.WindowsBuild = windowsBuildFromSnapshot(snapshot)
	if snapshot.Host.OSBuild != nil && *snapshot.Host.OSBuild > 0 {
		target.WindowsBuild = *snapshot.Host.OSBuild
	}
	if snapshot.Host.OSArch != nil {
		target.OSArch = strings.TrimSpace(*snapshot.Host.OSArch)
	}
	if target.OSArch == "" {
		target.OSArch = strings.TrimSpace(snapshot.Host.Arch)
	}
	if snapshot.Host.PEArch != nil {
		target.PEArch = strings.TrimSpace(*snapshot.Host.PEArch)
	}
	if snapshot.Host.OSVersion != nil {
		target.OSVersion = strings.TrimSpace(*snapshot.Host.OSVersion)
	}
	if snapshot.SecurityContext != nil {
		target.TokenPrivilegesKnown = snapshot.SecurityContext.TokenPrivilegesKnown
		for _, privilegeName := range snapshot.SecurityContext.TokenPrivileges {
			if trimmed := strings.TrimSpace(privilegeName); trimmed != "" {
				target.TokenPrivileges = append(target.TokenPrivileges, trimmed)
			}
		}
	}
	target.IdentityLabel, target.ExistingRoot = snapshotPrivilegeIdentity(snapshot, profile.OSFamily)
	return target, nil
}

func (b *privilegeBackend) PrivConnectionIdentity(ctx context.Context, siteID string) (endpointHost, bootInstanceID string, err error) {
	resolved, err := b.svc.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		return "", "", err
	}
	parsed, err := url.Parse(strings.TrimSpace(resolved.Site.Endpoint))
	if err != nil {
		return "", "", err
	}
	endpointHost = strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	sess, err := b.svc.acquireSiteSession(resolved, b.svc.pingTimeout)
	if err != nil {
		return "", "", err
	}
	caps, err := sess.Capabilities(ctx)
	if err != nil {
		return "", "", err
	}
	if caps != nil {
		bootInstanceID = strings.TrimSpace(caps.BootInstanceID)
	}
	return endpointHost, bootInstanceID, nil
}

func (s *Service) GetSitePrivilege(ctx context.Context, actor Actor, siteID string) (*privilege.PrivilegeView, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	view, err := s.privileges.Status(ctx, site.ID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "privilege.status", site.ID, "", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Privilege status query failed",
			Params:   map[string]any{},
			Result:   errorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	resultCode := strings.TrimSpace(view.Status)
	if resultCode == "" {
		resultCode = "ok"
	}
	s.logActivityWithDetails(ctx, actor, "privilege.status", site.ID, "", "allow", resultCode, &store.ActivityDetails{
		Summary:  "Collected site privilege status",
		Params:   map[string]any{},
		Result:   privilegeViewActivityResult(view),
		HighRisk: true,
	})
	return view, nil
}

func (s *Service) ElevateSite(ctx context.Context, actor Actor, siteID string, req privilege.ElevateRequest) (*privilege.ElevateResponse, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	params := map[string]any{
		"allow_file_drop": req.AllowFileDrop,
		"chains":          append([]string(nil), req.Chains...),
	}
	elevCtx := ctx
	if actor.Type == "mcp" {
		if authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopePrivManage, nil); authScope != nil && len(authScope.AllowedRoots) > 0 {
			elevCtx = withPrivAllowedRoots(ctx, authScope.AllowedRoots)
		}
	}
	resp, err := s.privileges.Elevate(elevCtx, site.ID, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "privilege.elevate", site.ID, "", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Privilege elevation failed",
			Params:   params,
			Result:   errorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	resultCode := resp.Status
	if resp.ErrorCode != "" {
		resultCode = resp.ErrorCode
	}
	s.logActivityWithDetails(ctx, actor, "privilege.elevate", site.ID, "", "allow", resultCode, &store.ActivityDetails{
		Summary: "Executed privilege elevation workflow",
		Params:  params,
		Result: map[string]any{
			"status":           resp.Status,
			"identity":         resp.Identity,
			"scope":            resp.Scope,
			"technique":        resp.Technique,
			"executor_kind":    resp.ExecutorKind,
			"capability_id":    resp.CapabilityID,
			"windows_build":    resp.DiagnosticBuild,
			"error_code":       resp.ErrorCode,
			"last_error_code":  resp.LastErrorCode,
			"last_error_text":  resp.LastErrorMessage,
			"chain_attempts":   resp.Attempts,
			"candidate_chains": resp.Candidates,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) UpdateSitePrivilegePreferences(ctx context.Context, actor Actor, siteID string, req privilege.PrivilegePreferencesUpdate) (*privilege.PrivilegePreferences, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	params := map[string]any{}
	if req.CommandIdentity != nil {
		params["command_identity"] = *req.CommandIdentity
	}
	if req.SelectedChains != nil {
		params["selected_chains"] = append([]string(nil), (*req.SelectedChains)...)
	}
	if req.AllowFileDrop != nil {
		params["allow_file_drop"] = *req.AllowFileDrop
	}
	preferences, err := s.privileges.UpdatePreferences(ctx, site.ID, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "privilege.preferences", site.ID, "", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Privilege preferences update failed",
			Params:   params,
			Result:   errorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "privilege.preferences", site.ID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Updated site privilege preferences",
		Params:  params,
		Result: map[string]any{
			"command_identity": preferences.CommandIdentity,
			"selected_chains":  preferences.SelectedChains,
			"allow_file_drop":  preferences.AllowFileDrop,
		},
		HighRisk: true,
	})
	return preferences, nil
}

func (s *Service) UnelevateSite(ctx context.Context, actor Actor, siteID string) (*privilege.PrivilegeView, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	view, err := s.privileges.Unelevate(ctx, site.ID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "privilege.unelevate", site.ID, "", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Privilege unelevate failed",
			Params:   map[string]any{},
			Result:   errorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "privilege.unelevate", site.ID, "", "allow", "ok", &store.ActivityDetails{
		Summary:  "Cleared elevated capability",
		Params:   map[string]any{},
		Result:   privilegeViewActivityResult(view),
		HighRisk: true,
	})
	return view, nil
}

func (s *Service) cleanupSitePrivilege(ctx context.Context, siteID, reason string) {
	if s.privileges == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), privilege.UnelevateTimeout*time.Millisecond+time.Second)
	defer cancel()
	if err := s.privileges.CleanupSite(cleanupCtx, siteID, reason); err != nil {
		log.Printf("cleanup privilege capability for site %s (%s): %v", siteID, reason, err)
	}
}

func loadLatestSysInfoSnapshot(ctx context.Context, st *store.Store, siteID string) (*diag.SysInfoSnapshot, error) {
	record, err := st.GetLatestSnapshot(ctx, siteID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if record == nil || strings.TrimSpace(record.BodyJSON) == "" {
		return nil, nil
	}
	var snapshot diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(record.BodyJSON), &snapshot); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func windowsBuildFromSnapshot(snapshot *diag.SysInfoSnapshot) int {
	if snapshot == nil {
		return 0
	}
	if snapshot.Host.KernelVersion != nil {
		if build := parseWindowsBuild(*snapshot.Host.KernelVersion); build > 0 {
			return build
		}
	}
	if snapshot.Host.OSVersion != nil {
		return parseWindowsBuild(*snapshot.Host.OSVersion)
	}
	return 0
}

func parseWindowsBuild(raw string) int {
	parts := strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool {
		return r < '0' || r > '9'
	})
	numbers := make([]int, 0, len(parts))
	for _, part := range parts {
		value, err := strconv.Atoi(part)
		if err == nil {
			numbers = append(numbers, value)
		}
	}
	if len(numbers) == 0 {
		return 0
	}
	if len(numbers) == 1 {
		return numbers[0]
	}
	if len(numbers) >= 3 {
		return numbers[2]
	}
	return 0
}

func snapshotPrivilegeIdentity(snapshot *diag.SysInfoSnapshot, osFamily string) (string, bool) {
	if snapshot == nil || snapshot.Process == nil {
		return "", false
	}
	user := ""
	if snapshot.Process.User != nil {
		user = strings.TrimSpace(*snapshot.Process.User)
	}
	if osFamily == assets.OSWindows {
		lower := strings.ToLower(user)
		if lower == "system" || strings.Contains(lower, "nt authority\\system") || lower == "s-1-5-18" {
			return "NT AUTHORITY\\SYSTEM", true
		}
		return user, false
	}
	if snapshot.Process.UID != nil && *snapshot.Process.UID == 0 {
		if user == "" {
			user = "root"
		}
		return user, true
	}
	if snapshot.Process.IsPrivileged != nil && *snapshot.Process.IsPrivileged {
		if user == "" {
			user = "root"
		}
		return user, true
	}
	return user, false
}

func privilegeViewActivityResult(view *privilege.PrivilegeView) map[string]any {
	if view == nil {
		return nil
	}
	return map[string]any{
		"status":             view.Status,
		"identity":           view.Identity,
		"scope":              view.Scope,
		"technique":          view.Technique,
		"executor_kind":      view.ExecutorKind,
		"capability_id":      view.CapabilityID,
		"boot_instance_id":   view.BootInstanceID,
		"windows_build":      view.DiagnosticBuild,
		"last_error_code":    view.LastErrorCode,
		"last_error_message": view.LastErrorMessage,
		"candidate_chains":   view.Candidates,
	}
}

func internalPrivilegePluginError() *privilege.Error {
	return privilege.NewError(privilege.CodeInternalPlugin, "priv.core is an internal plugin and cannot be accessed through generic plugin APIs", false, nil)
}
