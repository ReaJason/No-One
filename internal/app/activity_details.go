package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"noone/internal/desktopscreenshot"
	"noone/internal/dotnetcontainer"
	"noone/internal/store"
)

var highRiskActions = map[string]bool{
	"file.write":                          true,
	"file.upload":                         true,
	"file.delete":                         true,
	"file.rename":                         true,
	"file.copy":                           true,
	"file.mkdir":                          true,
	"file.setattr":                        true,
	"file.archive":                        true,
	"file.archive.extract":                true,
	"mcp.file_write":                      true,
	"mcp.file_upload":                     true,
	"mcp.file_delete":                     true,
	"mcp.file_copy":                       true,
	"mcp.file_archive":                    true,
	"mcp.file_archive_extract":            true,
	"mcp.exec_command":                    true,
	"mcp.send_http_request":               true,
	"mcp.load_plugin":                     true,
	"mcp.unload_plugin":                   true,
	"mcp.exec_plugin":                     true,
	"cmd.exec":                            true,
	"cmd.pty":                             true,
	"site.rotate_key":                     true,
	"site.share":                          true,
	"site.delete":                         true,
	"mcp_key.generate":                    true,
	"mcp_key.rotate":                      true,
	"mcp_key.enable":                      true,
	"mcp_key.disable":                     true,
	"mcp_token.create":                    true,
	"mcp_token.update":                    true,
	"mcp_token.enable":                    true,
	"mcp_token.disable":                   true,
	"mcp_token.rotate":                    true,
	"mcp_token.revoke":                    true,
	"mcp_subtoken.create":                 true,
	"mcp_subtoken.revoke":                 true,
	"mcp.mcp_subtoken_manage":             true,
	"mcp_site_perm.update":                true,
	"mcp_site_perm.revoke":                true,
	"plugin.load":                         true,
	"plugin.unload":                       true,
	"plugin.exec":                         true,
	"dotnet.container.remove":             true,
	"mcp.remove_dotnet_component":         true,
	"dotnet.native.payload":               true,
	"mcp.execute_dotnet_native_shellcode": true,
	"mcp.execute_dotnet_native_pe":        true,
	"java.code_exec.bytecode":             true,
	"java.code_exec.snippet.run":          true,
	"java.code_exec.script_plugin.run":    true,
	"java.code_exec.jna_runtime":          true,
	"java.code_exec.native_library":       true,
	"java.code_exec.jar_load":             true,
	"java.code_exec.jar_invoke":           true,
	"java.code_exec.jar_unload":           true,
	"java.code_exec.native_payload":       true,
	"java.code_exec.native_bof":           true,
	"mcp.java_exec_native_bof":            true,
	"tunnel_proxy.create":                 true,
	"tunnel_proxy.update":                 true,
	"tunnel_proxy.delete":                 true,
	"tunnel_proxy.start":                  true,
	"tunnel_proxy.stop":                   true,
	"mcp.tunnel_proxy_manage":             true,
	"reverse_tunnel.create":               true,
	"reverse_tunnel.delete":               true,
	"reverse_tunnel.start":                true,
	"reverse_tunnel.stop":                 true,
	"mcp.reverse_tunnel_manage":           true,
	"mcp.run_java_bytecode":               true,
	"mcp.run_java_snippet":                true,
	"mcp.run_java_script_plugin":          true,
	"mcp.manage_java_jna_tool":            true,
	"mcp.invoke_java_native":              true,
	"mcp.load_java_jar":                   true,
	"mcp.invoke_java_jar":                 true,
	"mcp.unload_java_jar":                 true,
	"mcp.execute_native_shellcode":        true,
	"mcp.execute_native_pe":               true,
	"java.inspector.thread_interrupt":     true,
	"java.inspector.heap_histogram":       true,
	"java.inspector.heap_dump":            true,
	"mcp.interrupt_java_thread":           true,
	"mcp.histogram_java_heap":             true,
	"mcp.dump_java_heap":                  true,
}

func IsHighRiskAction(action string) bool {
	return highRiskActions[action]
}

func summarizeText(raw string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if maxRunes <= 0 || len([]rune(cleaned)) <= maxRunes {
		return cleaned
	}
	runes := []rune(cleaned)
	return string(runes[:maxRunes]) + "..."
}

func sha256Prefix(data []byte, hexLen int) string {
	sum := sha256.Sum256(data)
	encoded := hex.EncodeToString(sum[:])
	if hexLen > 0 && hexLen < len(encoded) {
		return encoded[:hexLen]
	}
	return encoded
}

func sortedMapKeys(m map[string]string) []string {
	if len(m) == 0 {
		return []string{}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			keys = append(keys, trimmed)
		}
	}
	slices.Sort(keys)
	return keys
}

func errorResultDetails(err error) map[string]any {
	if err == nil {
		return nil
	}
	out := map[string]any{
		"error_code":    errorCodeOf(err),
		"error_message": summarizeText(err.Error(), 240),
	}
	if dce, ok := errors.AsType[*dotnetcontainer.Error](err); ok && strings.TrimSpace(dce.RollbackGuide) != "" {
		out["rollback_guide"] = dce.RollbackGuide
	}
	if reasonCode := desktopscreenshot.ReasonCodeOf(err); reasonCode != "" {
		out["reason_code"] = reasonCode
	}
	return out
}

func (s *Service) buildActivityAuthScope(ctx context.Context, actor Actor, siteID, requiredScope string, effectiveRoots []string) *store.ActivityAuthScope {
	if actor.Type == "mcp" {
		scopes, roots, expiresAt, expired := s.EffectiveSitePluginPermission(ctx, siteID)
		scopeInfo := &store.ActivityAuthScope{
			RequiredScope: requiredScope,
			Scopes:        scopes,
			AllowedRoots:  roots,
			Expired:       expired,
		}
		if len(effectiveRoots) > 0 {
			scopeInfo.AllowedRoots = effectiveRoots
		}
		if expiresAt != nil {
			scopeInfo.ExpiresAt = *expiresAt
		}
		return scopeInfo
	}
	if requiredScope != "" {
		return &store.ActivityAuthScope{
			RequiredScope: requiredScope,
		}
	}
	return nil
}

func (s *Service) buildActivityEntry(actor Actor, action, siteID, targetPath, decision, resultCode string, details *store.ActivityDetails) store.ActivityEntry {
	actType := actor.Type
	if actType != "mcp" {
		actType = "admin"
	}
	if details != nil {
		if targetPath != "" && details.TargetPath == "" {
			details.TargetPath = targetPath
		}
		if IsHighRiskAction(action) {
			details.HighRisk = true
		}
	}
	return store.ActivityEntry{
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
		Details:      details,
	}
}

func (s *Service) logActivityWithDetails(ctx context.Context, actor Actor, action, siteID, targetPath, decision, resultCode string, details *store.ActivityDetails) {
	_ = s.store.AppendActivity(detachedContext(ctx), s.buildActivityEntry(actor, action, siteID, targetPath, decision, resultCode, details))
}

func (s *Service) LogMCPDeniedWithDetails(ctx context.Context, clientID, reqID, action, siteID, path, code string, details *store.ActivityDetails) {
	s.logActivityWithDetails(ctx, Actor{Type: "mcp", ClientID: clientID, RequestID: ensureReqID(reqID)}, action, siteID, sanitizePath(path), "deny", code, details)
}

func (s *Service) LogActivityWithDetails(ctx context.Context, actor Actor, action, siteID, targetPath, decision, resultCode string, details *store.ActivityDetails) {
	s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(targetPath), decision, resultCode, details)
}

func (s *Service) ListActivityActions(ctx context.Context) ([]string, error) {
	return s.store.ListActivityActions(ctx)
}

func (s *Service) ListActivityExport(ctx context.Context, f store.ActivityFilter, maxRows int) ([]store.ActivityEntry, bool, error) {
	return s.store.ListActivityExport(ctx, f, maxRows)
}
