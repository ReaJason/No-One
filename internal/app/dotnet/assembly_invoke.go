package dotnet

import (
	"context"
	"fmt"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

func (s *Service) InvokeDotNetAssembly(ctx context.Context, actor hostdeps.Actor, siteID string, in DotNetAssemblyInvokeInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "invoke"
	}
	switch action {
	case "invoke", "run_main", "unload":
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported assembly invoke action %q: must be invoke, run_main, or unload", action))
	}

	actName := "dotnet.code_exec.assembly"
	if actor.Type == "mcp" {
		actName = "mcp.run_dotnet_assembly"
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	if _, err := s.EnsureSite(ctx, siteID); err != nil {
		s.LogDeny(ctx, actor, actName, siteID, hostdeps.FirstNonEmpty(in.TypeName, in.AsmID), authScope, ".NET assembly invoke rejected", err)
		return nil, err
	}

	parent, err := dotnetexec.NormalizeParentSpec(in.Parent, in.ParentKind, in.ParentBundleID, in.ParentBundleIDs)
	if err != nil {
		s.LogDeny(ctx, actor, actName, siteID, hostdeps.FirstNonEmpty(in.TypeName, in.AsmID), authScope, ".NET assembly invoke invalid parent", err)
		return nil, err
	}
	timeoutMS := dotnetexec.ClampExecTimeoutMS(in.TimeoutMS)

	trace := hostdeps.NewPluginRunTrace()
	trace.Add("prepare", "info", "Preparing .NET assembly "+action, map[string]any{
		"action":      action,
		"asm_id":      strings.TrimSpace(in.AsmID),
		"type_name":   strings.TrimSpace(in.TypeName),
		"method":      strings.TrimSpace(in.Method),
		"parent_kind": parent.Kind,
		"timeout_ms":  timeoutMS,
	})

	call, err := s.host.NewRemotePluginClient(ctx, siteID, max(s.host.PingTimeout(), time.Duration(timeoutMS)*time.Millisecond+15*time.Second))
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

	if action != "unload" && parent.Kind == dotnetexec.ParentBundle && !caps.Capabilities.HostCtx {
		return nil, dotnetexec.NewError("connector_upgrade_required", "parent.kind='bundle' requires host_ctx support on connector")
	}

	args, summary, err := s.prepareAssemblyInvokeArgs(reqCtx, site.ID, pc, caps, authScope, trace, action, in, parent, timeoutMS)
	if err != nil {
		return nil, err
	}

	trace.Add("dispatch", "info", "Dispatching dotnet.assembly plugin", map[string]any{
		"plugin_id":  dotnetexec.AssemblyPluginID,
		"action":     action,
		"timeout_ms": timeoutMS,
	})
	started := time.Now()
	resp, _, err := s.InvokePlugin(reqCtx, site, keys, pc, dotnetexec.AssemblyPluginID, args, timeoutMS+5000)
	if err != nil {
		return nil, err
	}
	return s.finalizeAssemblyInvoke(ctx, reqCtx, actor, actName, site.ID, pc, caps, authScope, trace, action, summary, in, parent, resp, time.Since(started).Milliseconds()), nil
}

func (s *Service) prepareAssemblyInvokeArgs(
	reqCtx context.Context,
	siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	action string,
	in DotNetAssemblyInvokeInput,
	parent dotnetexec.ParentSpec,
	timeoutMS uint32,
) (map[string]any, string, error) {
	args := map[string]any{"action": action}
	ApplyDotNetAllowedRootsArg(args, hostdeps.AllowedRootsFromScope(authScope))

	if action == "unload" {
		summary := hostdeps.FirstNonEmpty(strings.TrimSpace(in.AsmID), "*")
		if strings.TrimSpace(in.AsmID) != "" {
			args["asm_id"] = strings.TrimSpace(in.AsmID)
		}
		if in.Force {
			args["force"] = true
		}
		return args, summary, nil
	}

	args["parent"] = parent.ToWireMap()
	args["timeout_ms"] = int(timeoutMS)
	summary, err := s.resolveDotNetAssemblyBytes(reqCtx, siteID, pc, caps, trace, true, in.AsmID, in.ArtifactID, in.PayloadBase64, in.PayloadHex, args)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(in.TypeName) != "" {
		args["type_name"] = strings.TrimSpace(in.TypeName)
	}
	if strings.TrimSpace(in.Method) != "" {
		args["method"] = strings.TrimSpace(in.Method)
	}
	if len(in.Args) > 0 {
		args["args"] = in.Args
	}
	if in.CaptureConsole != nil {
		args["capture_console"] = *in.CaptureConsole
	} else {
		args["capture_console"] = true
	}
	return args, summary, nil
}

func (s *Service) finalizeAssemblyInvoke(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	action, summary string,
	in DotNetAssemblyInvokeInput,
	parent dotnetexec.ParentSpec,
	resp *session.PluginExecResponse,
	durationMS int64,
) *DotNetExecEnvelope {
	data := normalizeDotNetAssemblyData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || (resp.Data != nil && !NTLVAnyBool(resp.Data["ok"])) {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, NTLVString(resp.Data, "error_code"), "invocation_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, NTLVString(resp.Data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.Add("response", respLevel, "Received dotnet.assembly response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})

	if action == "unload" {
		if status == "ok" {
			s.updateDotNetAssemblyStateOnUnload(reqCtx, siteID, pc, caps, in.AsmID, data)
		}
	} else if NTLVString(data, "asm_id") != "" {
		s.mu.Lock()
		rt := s.getOrCreateRuntimeLocked(siteID)
		if rt.activeAssemblies == 0 {
			rt.activeAssemblies = 1
		}
		s.mu.Unlock()
		s.SetPluginPinned(reqCtx, siteID, pc, caps, dotnetexec.AssemblyPluginID, true)
	}

	targetSummary := hostdeps.FirstNonEmpty(in.TypeName, summary)
	if action != "unload" && in.Method != "" && in.TypeName != "" {
		targetSummary = in.TypeName + "." + in.Method
	}
	if status == "ok" {
		trace.Add("complete", "success", ".NET assembly "+action+" completed", map[string]any{
			"target":      targetSummary,
			"duration_ms": durationMS,
		})
	} else {
		trace.Add("error", "error", ".NET assembly "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelAssembly,
		Action:        action,
		Source:        DotNetExecActorSource(actor, "run_dotnet_assembly"),
		PluginID:      dotnetexec.AssemblyPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.RunID,
		HostID:        NTLVString(data, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     NTLVAnyBool(data["truncated"]),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.Logs(),
	}
	s.PersistExecHistory(ctx, siteID, env, map[string]any{
		"action":      action,
		"asm_id":      in.AsmID,
		"artifact_id": in.ArtifactID,
		"type_name":   in.TypeName,
		"method":      in.Method,
		"args":        in.Args,
		"parent":      parent,
		"force":       in.Force,
	})
	s.host.LogActivityWithDetails(ctx, actor, actName, siteID, targetSummary, ActivityDecisionForExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   ".NET assembly " + action,
		Params:    map[string]any{"action": action, "asm_id": in.AsmID, "type_name": in.TypeName, "method": in.Method, "force": in.Force},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
		HighRisk:  true,
	})
	return env
}
