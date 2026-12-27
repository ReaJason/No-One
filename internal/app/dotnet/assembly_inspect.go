package dotnet

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

func normalizeDotNetAssemblyData(raw map[string]any) map[string]any {
	out := NormalizeNTLVByteMap(raw)
	if raw == nil {
		return out
	}
	if ec := NTLVString(raw, "exception_class"); ec != "" && NTLVString(out, "exception_type") == "" {
		out["exception_type"] = ec
	}
	if epType, epMethod := NTLVString(raw, "entry_point_type"), NTLVString(raw, "entry_point_method"); (epType != "" || epMethod != "") && NTLVString(out, "entry_point") == "" {
		if epType != "" && epMethod != "" {
			out["entry_point"] = epType + "." + epMethod
		} else {
			out["entry_point"] = hostdeps.FirstNonEmpty(epType, epMethod)
		}
	}
	if rawTypes := NTLVMapSlice(raw["types"]); len(rawTypes) > 0 {
		normTypes := make([]map[string]any, 0, len(rawTypes))
		for _, item := range rawTypes {
			t := make(map[string]any, len(item)+1)
			maps.Copy(t, item)
			if _, exists := t["has_default_ctor"]; !exists {
				if v, ok := t["has_parameterless_ctor"]; ok {
					t["has_default_ctor"] = v
				}
			}
			normTypes = append(normTypes, t)
		}
		out["types"] = normTypes
	}
	if rawHandles := NTLVMapSlice(raw["handles"]); len(rawHandles) > 0 {
		normHandles := make([]map[string]any, 0, len(rawHandles))
		for _, item := range rawHandles {
			h := make(map[string]any, len(item)+1)
			maps.Copy(h, item)
			if _, exists := h["parent_bundle_id"]; !exists {
				if bids, ok := h["bundle_ids"].([]any); ok && len(bids) > 0 {
					h["parent_bundle_id"] = NTLVAnyString(bids[0])
				} else if bid := NTLVString(h, "bundle_id"); bid != "" {
					h["parent_bundle_id"] = bid
				}
			}
			normHandles = append(normHandles, h)
		}
		out["handles"] = normHandles
	}
	return out
}

func (s *Service) resolveDotNetAssemblyBytes(
	ctx context.Context,
	siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	trace *hostdeps.PluginRunTrace,
	allowBlobStage bool,
	asmID, artifactID, payloadB64, payloadHex string,
	args map[string]any,
) (targetSummary string, err error) {
	asmID = strings.TrimSpace(asmID)
	artifactID = strings.TrimSpace(artifactID)
	if asmID != "" {
		args["asm_id"] = asmID
		return asmID, nil
	}

	var raw []byte
	if artifactID != "" {
		art, lerr := s.LookupArtifact(siteID, artifactID)
		if lerr != nil {
			return "", lerr
		}
		raw = art.Bytes
		targetSummary = hostdeps.FirstNonEmpty(art.PrimaryType, art.AssemblyName, artifactID)
	} else {
		raw, err = dotnetexec.DecodePayload(payloadB64, payloadHex, dotnetexec.MaxAssemblyBytes)
		if err != nil {
			return "", err
		}
		targetSummary = fmt.Sprintf("inline(%dB)", len(raw))
	}

	sha := dotnetexec.SHA256Hex(raw)
	args["sha256"] = sha
	if len(raw) <= dotnetexec.MaxInlineAssemblyBytes {
		args["payload"] = raw
		return targetSummary, nil
	}
	if !allowBlobStage {
		return "", dotnetexec.NewError("payload_too_large", fmt.Sprintf("inspect_dotnet_assembly inline payload (%d bytes > %d bytes limit) is not permitted under codeexec:read; use run_dotnet_assembly or pass asm_id/artifact_id", len(raw), dotnetexec.MaxInlineAssemblyBytes))
	}
	if caps == nil || !caps.Capabilities.BlobStage || !caps.Capabilities.HostCtx {
		return "", dotnetexec.NewError("connector_upgrade_required", fmt.Sprintf("assembly payload (%d bytes > %d bytes inline limit) requires blob_stage and host_ctx on connector", len(raw), dotnetexec.MaxInlineAssemblyBytes))
	}
	blobID, uerr := pc.UploadBlob(ctx, raw, session.ComputePluginSHA256(raw), 300000)
	if uerr != nil {
		if trace != nil {
			trace.Add("error", "error", "Assembly blob staging failed", map[string]any{
				"size_bytes": len(raw),
				"error":      uerr.Error(),
			})
		}
		return "", uerr
	}
	if trace != nil {
		trace.Add("stage", "info", "Staged assembly payload via blob_stage", map[string]any{
			"blob_id":    blobID,
			"size_bytes": len(raw),
			"chunks":     BlobChunkCount(len(raw)),
		})
	}
	args["blob_id"] = blobID
	return targetSummary, nil
}

func (s *Service) updateDotNetAssemblyStateOnUnload(ctx context.Context, siteID string, pc session.EndpointSession, caps *handshake.EndpointCapabilities, asmID string, data map[string]any) {
	unloaded := NTLVAnyInt(data["unloaded"])
	trimmed := strings.TrimSpace(asmID)
	if trimmed == "" || trimmed == "*" {
		s.mu.Lock()
		rt := s.getOrCreateRuntimeLocked(siteID)
		rt.activeAssemblies = 0
		s.mu.Unlock()
		s.SetPluginPinned(ctx, siteID, pc, caps, dotnetexec.AssemblyPluginID, false)
	} else if unloaded > 0 {
		s.mu.Lock()
		rt := s.getOrCreateRuntimeLocked(siteID)
		rt.activeAssemblies = max(0, rt.activeAssemblies-unloaded)
		rem := rt.activeAssemblies
		s.mu.Unlock()
		if rem == 0 {
			s.SetPluginPinned(ctx, siteID, pc, caps, dotnetexec.AssemblyPluginID, false)
		}
	}
}

func (s *Service) InspectDotNetAssembly(ctx context.Context, actor hostdeps.Actor, siteID string, in DotNetAssemblyInspectInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "inspect"
	}
	switch action {
	case "inspect", "list_handles", "unload":
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported assembly inspect action %q", action))
	}

	actName := "dotnet.code_exec.inspect"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_dotnet_assembly"
	}
	reqScope := hostdeps.ScopeCodeExecRead
	if action == "unload" {
		reqScope = hostdeps.ScopeCodeExecManage
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, reqScope, nil)
	if _, err := s.EnsureSite(ctx, siteID); err != nil {
		s.LogDeny(ctx, actor, actName, siteID, in.AsmID, authScope, ".NET assembly inspect rejected", err)
		return nil, err
	}
	if action == "unload" && actor.Type == "mcp" && !s.HasActiveMCPScope(ctx, siteID, hostdeps.ScopeCodeExecManage) {
		err := dotnetexec.NewError("authorization_required", "unloading assembly handles requires codeexec:manage; use run_dotnet_assembly")
		s.LogDeny(ctx, actor, actName, siteID, in.AsmID, authScope, ".NET assembly unload denied without codeexec:manage", err)
		return nil, err
	}

	parent, err := dotnetexec.NormalizeParentSpec(in.Parent, in.ParentKind, in.ParentBundleID, in.ParentBundleIDs)
	if err != nil {
		s.LogDeny(ctx, actor, actName, siteID, in.AsmID, authScope, ".NET assembly inspect invalid parent", err)
		return nil, err
	}

	trace := hostdeps.NewPluginRunTrace()
	trace.Add("prepare", "info", "Preparing .NET assembly "+action, map[string]any{
		"action":      action,
		"asm_id":      strings.TrimSpace(in.AsmID),
		"artifact_id": strings.TrimSpace(in.ArtifactID),
		"parent_kind": parent.Kind,
	})

	call, err := s.host.NewRemotePluginClient(ctx, siteID, max(s.host.PingTimeout(), 30*time.Second))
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

	if parent.Kind == dotnetexec.ParentBundle && !caps.Capabilities.HostCtx {
		return nil, dotnetexec.NewError("connector_upgrade_required", "parent.kind='bundle' requires host_ctx support on connector")
	}

	args, targetSummary, err := s.prepareAssemblyInspectArgs(ctx, reqCtx, actor, actName, site.ID, pc, caps, authScope, trace, action, in, parent)
	if err != nil {
		return nil, err
	}

	trace.Add("dispatch", "info", "Dispatching dotnet.assembly plugin", map[string]any{
		"plugin_id": dotnetexec.AssemblyPluginID,
		"action":    action,
	})
	started := time.Now()
	resp, _, err := s.InvokePlugin(reqCtx, site, keys, pc, dotnetexec.AssemblyPluginID, args, dotnetexec.DefaultExecTimeoutMS)
	if err != nil {
		return nil, err
	}
	return s.finalizeAssemblyInspect(ctx, reqCtx, actor, actName, site.ID, pc, caps, authScope, trace, action, targetSummary, in, parent, resp, time.Since(started).Milliseconds()), nil
}

func (s *Service) prepareAssemblyInspectArgs(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	action string,
	in DotNetAssemblyInspectInput,
	parent dotnetexec.ParentSpec,
) (map[string]any, string, error) {
	args := map[string]any{"action": action}
	ApplyDotNetAllowedRootsArg(args, hostdeps.AllowedRootsFromScope(authScope))

	targetSummary := action
	switch action {
	case "inspect":
		cacheHandle := true
		allowBlobStage := true
		if actor.Type == "mcp" && !s.HasActiveMCPScope(ctx, siteID, hostdeps.ScopeCodeExecManage) {
			cacheHandle = false
			allowBlobStage = false
			tier := dotNetRuntimeTierName(caps.Capabilities.RuntimeTier)
			if tier == "" {
				s.mu.Lock()
				if rt := s.runtimes[siteID]; rt != nil {
					tier = rt.runtimeTier
				}
				s.mu.Unlock()
			}
			if (tier == "net35" || tier == "net45") && strings.TrimSpace(in.AsmID) == "" {
				err := dotnetexec.NewError("authorization_required", "inspecting raw assembly bytes on net35/net45 permanently loads into AppDomain and requires codeexec:manage; use list_handles, asm_id, or a net8 target")
				s.LogDeny(ctx, actor, actName, siteID, targetSummary, authScope, ".NET assembly raw inspect denied on net35/net45 without codeexec:manage", err)
				return nil, "", err
			}
		}
		args["cache"] = cacheHandle
		summary, perr := s.resolveDotNetAssemblyBytes(reqCtx, siteID, pc, caps, trace, allowBlobStage, in.AsmID, in.ArtifactID, in.PayloadBase64, in.PayloadHex, args)
		if perr != nil {
			return nil, "", perr
		}
		targetSummary = summary
		args["parent"] = parent.ToWireMap()
		if in.Offset > 0 {
			args["offset"] = in.Offset
		}
		if in.Limit > 0 {
			args["limit"] = in.Limit
		}
		if strings.TrimSpace(in.Query) != "" {
			args["query"] = strings.TrimSpace(in.Query)
		}
		if in.IncludeMethods != nil {
			args["include_methods"] = *in.IncludeMethods
		}
	case "unload":
		if strings.TrimSpace(in.AsmID) != "" {
			args["asm_id"] = strings.TrimSpace(in.AsmID)
			targetSummary = strings.TrimSpace(in.AsmID)
		}
		if in.Force {
			args["force"] = true
		}
	}
	return args, targetSummary, nil
}

func (s *Service) finalizeAssemblyInspect(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	action, targetSummary string,
	in DotNetAssemblyInspectInput,
	parent dotnetexec.ParentSpec,
	resp *session.PluginExecResponse,
	durationMS int64,
) *DotNetExecEnvelope {
	data := normalizeDotNetAssemblyData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || (resp.Data != nil && !NTLVAnyBool(resp.Data["ok"]) && NTLVString(resp.Data, "error_code") != "") {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, NTLVString(resp.Data, "error_code"), "plugin_failed")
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

	if status == "ok" {
		s.applyAssemblyInspectSuccessState(reqCtx, siteID, pc, caps, action, in.AsmID, data)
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
		Source:        DotNetExecActorSource(actor, "inspect_dotnet_assembly"),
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
		"parent":      parent,
	})
	s.host.LogActivityWithDetails(ctx, actor, actName, siteID, targetSummary, ActivityDecisionForExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   ".NET assembly " + action,
		Params:    map[string]any{"action": action, "asm_id": in.AsmID},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
	})
	return env
}

func (s *Service) applyAssemblyInspectSuccessState(reqCtx context.Context, siteID string, pc session.EndpointSession, caps *handshake.EndpointCapabilities, action, asmID string, data map[string]any) {
	switch action {
	case "inspect":
		if NTLVString(data, "asm_id") != "" {
			s.mu.Lock()
			rt := s.getOrCreateRuntimeLocked(siteID)
			if rt.activeAssemblies == 0 {
				rt.activeAssemblies = 1
			}
			s.mu.Unlock()
			s.SetPluginPinned(reqCtx, siteID, pc, caps, dotnetexec.AssemblyPluginID, true)
		}
	case "list_handles":
		handles := NTLVMapSlice(data["handles"])
		s.mu.Lock()
		rt := s.getOrCreateRuntimeLocked(siteID)
		rt.activeAssemblies = len(handles)
		s.mu.Unlock()
		s.SetPluginPinned(reqCtx, siteID, pc, caps, dotnetexec.AssemblyPluginID, len(handles) > 0)
	case "unload":
		s.updateDotNetAssemblyStateOnUnload(reqCtx, siteID, pc, caps, asmID, data)
	}
}
