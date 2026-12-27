package dotnet

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

func (s *Service) HasActiveMCPScope(ctx context.Context, siteID, scope string) bool {
	scopes, _, _, expired := s.host.EffectiveSitePluginPermission(ctx, siteID)
	return !expired && slices.Contains(scopes, scope)
}

func (s *Service) LogDeny(ctx context.Context, actor hostdeps.Actor, actName, siteID, target string, authScope *store.ActivityAuthScope, summary string, err error) {
	s.host.LogActivityWithDetails(ctx, actor, actName, siteID, target, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
		Summary:   summary,
		AuthScope: authScope,
		Result:    s.host.ErrorResultDetails(err),
	})
}

func (s *Service) EnsureSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.host.Store().GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(site.Runtime, "dotnet") {
		return nil, dotnetexec.NewError("unsupported_runtime", fmt.Sprintf("dotnet_exec is only available for dotnet sites (got %q)", site.Runtime))
	}
	return site, nil
}

func (s *Service) InvokePlugin(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginID string,
	args map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, *handshake.EndpointCapabilities, error) {
	caps, err := pc.Capabilities(ctx)
	if err != nil {
		return nil, nil, err
	}
	s.ObserveSiteCaps(site.ID, caps)

	payload, entry, pluginVer, _, err := s.host.ResolveBuiltinPluginArtifact(ctx, site, keys, pc, pluginID)
	if err != nil {
		return nil, caps, err
	}
	if timeoutMS == 0 {
		timeoutMS = dotnetexec.DefaultExecTimeoutMS
	}
	s.mu.Lock()
	pinned := false
	if rt := s.runtimes[site.ID]; rt != nil {
		pinned = rt.pinnedPlugins[pluginID]
	}
	s.mu.Unlock()

	resp, err := pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  pluginID,
		PluginVer: pluginVer,
		Payload:   payload,
		Entry:     entry,
		Args:      args,
		TimeoutMS: timeoutMS,
		Pinned:    pinned,
	})
	if err != nil {
		return nil, caps, err
	}
	s.ResetSiteRuntimeOnHostOrBootChange(site.ID, NTLVString(resp.Data, "host_id"), resp.BootInstanceID)
	return resp, caps, nil
}

func (s *Service) StageOptionalNativeBlob(
	ctx context.Context,
	pc session.EndpointSession,
	trace *hostdeps.PluginRunTrace,
	args map[string]any,
	inlineKey, blobIDKey string,
	data []byte,
) error {
	if len(data) <= dotnetexec.MaxInlineAssemblyBytes {
		args[inlineKey] = data
		return nil
	}
	caps, err := pc.Capabilities(ctx)
	if err == nil && caps != nil && caps.Capabilities.BlobStage && caps.Capabilities.HostCtx {
		blobID, uerr := pc.UploadBlob(ctx, data, session.ComputePluginSHA256(data), 300000)
		if uerr != nil {
			if trace != nil {
				trace.Add("error", "error", "Native blob staging failed", map[string]any{
					"key":        blobIDKey,
					"size_bytes": len(data),
					"error":      uerr.Error(),
				})
			}
			return uerr
		}
		if trace != nil {
			trace.Add("stage", "info", "Staged native payload via blob_stage", map[string]any{
				"key":        blobIDKey,
				"blob_id":    blobID,
				"size_bytes": len(data),
				"chunks":     BlobChunkCount(len(data)),
			})
		}
		args[blobIDKey] = []byte(blobID)
		return nil
	}
	return dotnetexec.NewError("connector_upgrade_required", fmt.Sprintf("native payload (%d bytes > %d bytes inline limit) requires blob_stage and host_ctx on connector", len(data), dotnetexec.MaxInlineAssemblyBytes))
}

func (s *Service) PersistExecHistory(ctx context.Context, siteID string, env *DotNetExecEnvelope, reqSummary any) {
	if env == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	entryID := randomDotNetToken("dne_")
	env.EntryID = entryID
	var reqRaw, respRaw json.RawMessage
	if reqSummary != nil {
		if b, err := json.Marshal(reqSummary); err == nil {
			reqRaw = b
		}
	}
	if b, err := json.Marshal(env); err == nil {
		respRaw = b
	}
	_, _ = s.host.Store().AppendDotNetExecHistory(ctx, store.DotNetExecHistoryEntry{
		ID:            entryID,
		SiteID:        siteID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Panel:         env.Panel,
		Action:        env.Action,
		Source:        hostdeps.FirstNonEmpty(env.Source, "dotnet_exec"),
		PluginID:      env.PluginID,
		LayerID:       env.LayerID,
		PluginVer:     env.PluginVer,
		RunID:         env.RunID,
		HostID:        env.HostID,
		Status:        env.Status,
		TargetSummary: env.TargetSummary,
		CacheHit:      env.CacheHit,
		DurationMS:    env.DurationMS,
		Truncated:     env.Truncated,
		ErrorCode:     env.ErrorCode,
		ErrorMessage:  env.ErrorMessage,
		Request:       reqRaw,
		Response:      respRaw,
	}, store.DefaultDotNetExecHistoryLimit)
}

func defaultRoslynPackPath() string {
	if envPath := strings.TrimSpace(os.Getenv(roslynPackEnvVar)); envPath != "" {
		return envPath
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".noone", "assets", "dotnet-code-exec", "roslyn-net8", "roslyn-net8.zip")
}

func inspectLocalRoslynPack(packPath string) (available bool, resolvedPath, sha256Hex string, data []byte, err error) {
	candidate := strings.TrimSpace(packPath)
	if candidate == "" {
		candidate = defaultRoslynPackPath()
	}
	if candidate == "" {
		return false, "", "", nil, nil
	}
	info, statErr := os.Stat(candidate)
	if statErr != nil || info.IsDir() {
		return false, candidate, "", nil, statErr
	}
	if info.Size() <= 0 || info.Size() > dotnetexec.MaxRoslynPackBytes {
		return false, candidate, "", nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("Roslyn compiler pack size %d bytes is out of range", info.Size()))
	}
	raw, readErr := os.ReadFile(candidate)
	if readErr != nil {
		return false, candidate, "", nil, readErr
	}
	return true, candidate, dotnetexec.SHA256Hex(raw), raw, nil
}
