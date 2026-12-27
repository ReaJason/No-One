package dotnet

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

func (s *Service) ManageDotNetCompiler(ctx context.Context, actor hostdeps.Actor, siteID string, in DotNetCompilerManageInput) (*DotNetExecEnvelope, error) {
	action, pluginAction, err := normalizeCompilerManageAction(in.Action)
	if err != nil {
		return nil, err
	}

	actName := "dotnet.code_exec.inspect"
	scope := hostdeps.ScopeCodeExecRead
	if action != "status" {
		actName = "dotnet.code_exec.compiler_install"
		scope = hostdeps.ScopeCodeExecManage
	}
	if actor.Type == "mcp" {
		actName = "mcp.manage_dotnet_compiler"
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, scope, nil)
	if _, err := s.EnsureSite(ctx, siteID); err != nil {
		s.LogDeny(ctx, actor, actName, siteID, action, authScope, ".NET compiler manage rejected", err)
		return nil, err
	}

	trace := hostdeps.NewPluginRunTrace()
	trace.Add("prepare", "info", "Preparing .NET compiler "+action, map[string]any{
		"action": action,
		"force":  in.Force,
	})

	call, err := s.host.NewRemotePluginClient(ctx, siteID, max(s.host.FileTimeout(), 60*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.Cancel()
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess

	caps, err := pc.Capabilities(reqCtx)
	if err != nil {
		return nil, err
	}
	s.ObserveSiteCaps(site.ID, caps)

	args := map[string]any{"action": pluginAction}
	packAvail, packPath, packSHA, err := stageCompilerManageArgs(reqCtx, pc, caps, trace, action, in, args)
	if err != nil {
		return nil, err
	}

	trace.Add("dispatch", "info", "Dispatching dotnet.snippet "+pluginAction, map[string]any{
		"plugin_id": dotnetexec.SnippetPluginID,
		"action":    pluginAction,
	})
	started := time.Now()
	resp, caps, err := s.InvokePlugin(reqCtx, site, keys, pc, dotnetexec.SnippetPluginID, args, 60000)
	if err != nil {
		return nil, err
	}
	return s.finalizeCompilerManage(ctx, reqCtx, actor, actName, site.ID, pc, caps, authScope, trace, action, pluginAction, in, packAvail, packPath, packSHA, resp, time.Since(started).Milliseconds()), nil
}

func normalizeCompilerManageAction(raw string) (action, pluginAction string, err error) {
	action = strings.ToLower(strings.TrimSpace(raw))
	if action == "" {
		action = "status"
	}
	switch action {
	case "status", "compiler_status":
		return "status", "compiler_status", nil
	case "install", "compiler_install":
		return "install", "compiler_install", nil
	case "uninstall", "compiler_uninstall":
		return "uninstall", "compiler_uninstall", nil
	default:
		return "", "", dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported compiler action %q: must be status, install, or uninstall", raw))
	}
}

func stageCompilerManageArgs(
	reqCtx context.Context,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	trace *hostdeps.PluginRunTrace,
	action string,
	in DotNetCompilerManageInput,
	args map[string]any,
) (packAvail bool, packPath, packSHA string, err error) {
	packAvail, packPath, packSHA, _, _ = inspectLocalRoslynPack(in.PackPath)
	if action == "install" {
		if !caps.Capabilities.BlobStage || !caps.Capabilities.HostCtx {
			return false, "", "", dotnetexec.NewError("connector_upgrade_required", "Roslyn compiler pack install requires blob_stage and host_ctx on connector")
		}
		var packBytes []byte
		if strings.TrimSpace(in.PackBase64) != "" {
			packBytes, err = dotnetexec.DecodePayload(in.PackBase64, "", dotnetexec.MaxRoslynPackBytes)
			if err != nil {
				return false, "", "", err
			}
			packAvail = true
			packSHA = dotnetexec.SHA256Hex(packBytes)
		} else {
			avail, p, sha, raw, ierr := inspectLocalRoslynPack(in.PackPath)
			if ierr != nil || !avail || len(raw) == 0 {
				if derr, ok := errors.AsType[*dotnetexec.Error](ierr); ok {
					return false, "", "", derr
				}
				return false, "", "", dotnetexec.NewError("not_found", fmt.Sprintf("Roslyn compiler pack not found (set %s or place roslyn-net8.zip under ~/.noone/assets/dotnet-code-exec/roslyn-net8/)", roslynPackEnvVar))
			}
			packAvail, packPath, packSHA, packBytes = avail, p, sha, raw
		}
		blobID, uerr := pc.UploadBlob(reqCtx, packBytes, session.ComputePluginSHA256(packBytes), 300000)
		if uerr != nil {
			trace.Add("error", "error", "Roslyn compiler pack blob staging failed", map[string]any{
				"size_bytes": len(packBytes),
				"error":      uerr.Error(),
			})
			return false, "", "", uerr
		}
		trace.Add("stage", "info", "Staged Roslyn compiler pack via blob_stage", map[string]any{
			"blob_id":    blobID,
			"size_bytes": len(packBytes),
			"chunks":     BlobChunkCount(len(packBytes)),
			"sha256":     packSHA,
		})
		args["blob_id"] = blobID
		args["sha256"] = packSHA
		if in.Force {
			args["force"] = true
		}
	} else if action == "uninstall" && in.Force {
		args["force"] = true
	}
	return packAvail, packPath, packSHA, nil
}

func (s *Service) finalizeCompilerManage(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	action, pluginAction string,
	in DotNetCompilerManageInput,
	packAvail bool,
	packPath, packSHA string,
	resp *session.PluginExecResponse,
	durationMS int64,
) *DotNetExecEnvelope {
	dataMap := resp.Data
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !NTLVAnyBool(dataMap["ok"]) {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, NTLVString(dataMap, "error_code"), "compiler_manage_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, NTLVString(dataMap, "error_message"))
	}

	installed := NTLVAnyBool(dataMap["installed"])
	engine := hostdeps.FirstNonEmpty(NTLVString(dataMap, "backend"), s.DefaultCompilerEngine(siteID, caps))
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.Add("response", respLevel, "Received dotnet.snippet "+pluginAction+" response", map[string]any{
		"status":      status,
		"engine":      engine,
		"installed":   installed,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	if status == "ok" {
		if engine == "roslyn" || action != "status" {
			s.mu.Lock()
			rt := s.getOrCreateRuntimeLocked(siteID)
			rt.roslynInstalled = installed
			s.mu.Unlock()
			if engine == "roslyn" {
				s.SetPluginPinned(reqCtx, siteID, pc, caps, dotnetexec.SnippetPluginID, installed)
			}
		}
		trace.Add("complete", "success", ".NET compiler "+action+" completed", map[string]any{
			"engine":      engine,
			"installed":   installed,
			"duration_ms": durationMS,
		})
	} else {
		trace.Add("error", "error", ".NET compiler "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	outData := map[string]any{
		"installed":        installed,
		"compiler_engine":  engine,
		"compiler_version": NTLVString(dataMap, "compiler_version"),
		"assembly_count":   NTLVAnyInt(dataMap["assembly_count"]),
		"loaded_bytes":     NTLVAnyInt64(dataMap["loaded_bytes"]),
		"pack_available":   packAvail,
		"pack_path":        packPath,
		"pack_sha256":      packSHA,
		"unloaded":         action == "uninstall" && status == "ok",
	}

	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelSnippet,
		Action:        "compiler_" + action,
		Source:        DotNetExecActorSource(actor, "manage_dotnet_compiler"),
		PluginID:      dotnetexec.SnippetPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.RunID,
		HostID:        NTLVString(dataMap, "host_id"),
		Status:        status,
		TargetSummary: engine + ":" + action,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          outData,
		Logs:          trace.Logs(),
	}
	s.PersistExecHistory(ctx, siteID, env, map[string]any{
		"action":    action,
		"pack_path": packPath,
		"force":     in.Force,
	})
	s.host.LogActivityWithDetails(ctx, actor, actName, siteID, env.TargetSummary, ActivityDecisionForExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   ".NET compiler " + action,
		Params:    map[string]any{"action": action},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "installed": installed, "error_code": errCode},
		HighRisk:  action != "status",
	})
	return env
}
