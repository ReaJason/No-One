package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

type DotNetBundleLoadInput struct {
	Mode            string                 `json:"mode"`
	Path            string                 `json:"path,omitempty"`
	BundleBytesB64  string                 `json:"bundle_bytes_b64,omitempty"`
	ArtifactID      string                 `json:"artifact_id,omitempty"`
	Label           string                 `json:"label,omitempty"`
	TFM             string                 `json:"tfm,omitempty"`
	Parent          *dotnetexec.ParentSpec `json:"parent,omitempty"`
	ParentKind      string                 `json:"parent_kind,omitempty"`
	ParentBundleID  string                 `json:"parent_bundle_id,omitempty"`
	ParentBundleIDs []string               `json:"parent_bundle_ids,omitempty"`
}

type DotNetBundleInspectInput struct {
	Action       string `json:"action"`
	BundleID     string `json:"bundle_id,omitempty"`
	AssemblyName string `json:"assembly_name,omitempty"`
	TypeName     string `json:"type_name,omitempty"`
	ResourceName string `json:"resource_name,omitempty"`
	Query        string `json:"query,omitempty"`
	Offset       int    `json:"offset,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

type DotNetBundleInvokeInput struct {
	Action         string   `json:"action"`
	BundleID       string   `json:"bundle_id"`
	AssemblyName   string   `json:"assembly_name,omitempty"`
	TypeName       string   `json:"type_name,omitempty"`
	Method         string   `json:"method,omitempty"`
	Args           []string `json:"args,omitempty"`
	CaptureConsole *bool    `json:"capture_console,omitempty"`
	TimeoutMS      uint32   `json:"timeout_ms,omitempty"`
}

type DotNetBundleUnloadInput struct {
	BundleID string `json:"bundle_id"`
	Force    bool   `json:"force,omitempty"`
}

func normalizeBundleData(raw map[string]any) map[string]any {
	out := normalizeNTLVByteMap(raw)
	if raw == nil {
		return out
	}
	if ec := ntlvString(raw, "exception_class"); ec != "" && ntlvString(out, "exception_type") == "" {
		out["exception_type"] = ec
	}
	return out
}

func (s *Service) LoadDotNetBundle(ctx context.Context, actor Actor, siteID string, in DotNetBundleLoadInput) (*DotNetExecEnvelope, error) {
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode != "disk" && mode != "memory" {
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported bundle mode %q: must be disk or memory", in.Mode))
	}

	actName := "dotnet.code_exec.bundle_load"
	if actor.Type == "mcp" {
		actName = "mcp.load_dotnet_bundle"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.Path, authScope, ".NET bundle load rejected", err)
		return nil, err
	}
	parent, err := dotnetexec.NormalizeParentSpec(in.Parent, in.ParentKind, in.ParentBundleID, in.ParentBundleIDs)
	if err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.Path, authScope, ".NET bundle load invalid parent", err)
		return nil, err
	}
	allowedRoots := allowedRootsFromScope(authScope)

	args := map[string]any{
		"action": "load",
		"mode":   mode,
		"parent": parent.ToWireMap(),
	}
	if strings.TrimSpace(in.Label) != "" {
		args["label"] = strings.TrimSpace(in.Label)
	}
	if strings.TrimSpace(in.TFM) != "" {
		args["tfm"] = strings.TrimSpace(in.TFM)
	}
	if len(allowedRoots) > 0 {
		args["allowed_roots"] = strings.Join(allowedRoots, "\n")
	}

	var memPayload []byte
	targetSummary := strings.TrimSpace(in.Label)
	if mode == "disk" {
		p := strings.TrimSpace(in.Path)
		if p == "" {
			return nil, dotnetexec.NewError("invalid_input", "path is required when mode is 'disk'")
		}
		if cerr := dotnetexec.CheckAllowedRoots(p, allowedRoots); cerr != nil {
			s.logDotNetExecDeny(ctx, actor, actName, siteID, p, authScope, ".NET bundle disk path denied", cerr)
			return nil, cerr
		}
		args["path"] = p
		if targetSummary == "" {
			targetSummary = p
		}
	} else {
		if strings.TrimSpace(in.ArtifactID) != "" {
			art, aerr := s.lookupDotNetExecArtifact(siteID, in.ArtifactID)
			if aerr != nil {
				return nil, aerr
			}
			memPayload = art.Bytes
			if targetSummary == "" {
				targetSummary = firstNonEmpty(art.AssemblyName, in.ArtifactID)
			}
		} else {
			memPayload, err = dotnetexec.DecodePayload(in.BundleBytesB64, "", dotnetexec.MaxBundleBytes)
			if err != nil {
				return nil, err
			}
			if targetSummary == "" {
				targetSummary = fmt.Sprintf("memory(%dB)", len(memPayload))
			}
		}
	}

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET bundle load ("+mode+")", map[string]any{
		"mode":        mode,
		"path":        strings.TrimSpace(in.Path),
		"label":       strings.TrimSpace(in.Label),
		"parent_kind": parent.Kind,
	})

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, 45*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	caps, err := pc.Capabilities(reqCtx)
	if err != nil {
		return nil, err
	}
	s.observeDotNetSiteCaps(site.ID, caps)

	if parent.Kind == dotnetexec.ParentBundle && !caps.Capabilities.HostCtx {
		return nil, dotnetexec.NewError("connector_upgrade_required", "parent.kind='bundle' requires host_ctx support on connector")
	}

	if mode == "memory" {
		sha := dotnetexec.SHA256Hex(memPayload)
		args["sha256"] = sha
		if len(memPayload) <= dotnetexec.MaxInlineBundleBytes {
			args["bundle_bytes"] = memPayload
		} else {
			if !caps.Capabilities.BlobStage || !caps.Capabilities.HostCtx {
				return nil, dotnetexec.NewError("connector_upgrade_required", fmt.Sprintf("memory bundle (%d bytes > %d bytes inline limit) requires blob_stage and host_ctx on connector", len(memPayload), dotnetexec.MaxInlineBundleBytes))
			}
			blobID, uerr := pc.UploadBlob(reqCtx, memPayload, session.ComputePluginSHA256(memPayload), 300000)
			if uerr != nil {
				trace.add("error", "error", "Memory bundle blob staging failed", map[string]any{
					"size_bytes": len(memPayload),
					"error":      uerr.Error(),
				})
				return nil, uerr
			}
			trace.add("stage", "info", "Staged memory bundle via blob_stage", map[string]any{
				"blob_id":    blobID,
				"size_bytes": len(memPayload),
				"chunks":     blobChunkCount(len(memPayload)),
			})
			args["blob_id"] = blobID
		}
	}

	trace.add("dispatch", "info", "Dispatching dotnet.bundle load", map[string]any{
		"plugin_id": dotnetexec.BundlePluginID,
		"mode":      mode,
	})
	started := time.Now()
	resp, _, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.BundlePluginID, args, 45000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeBundleData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(data["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(data, "error_code"), "bundle_load_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.bundle load response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})

	bundleID := ntlvString(data, "bundle_id")
	if status == "ok" {
		if bundleID != "" {
			s.dotNetExecMu.Lock()
			rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
			rt.loadedBundles[bundleID] = true
			s.dotNetExecMu.Unlock()
			s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.BundlePluginID, true)
		}
		trace.add("complete", "success", ".NET bundle loaded", map[string]any{
			"bundle_id":   bundleID,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET bundle load failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelBundle,
		Action:        "load",
		Source:        dotNetExecActorSource(actor, "load_dotnet_bundle"),
		PluginID:      dotnetexec.BundlePluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(data, "host_id"),
		Status:        status,
		TargetSummary: firstNonEmpty(bundleID, targetSummary),
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     ntlvAnyBool(data["truncated"]),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, map[string]any{
		"mode":        mode,
		"path":        in.Path,
		"artifact_id": in.ArtifactID,
		"label":       in.Label,
		"tfm":         in.TFM,
		"parent":      parent,
	})
	s.logActivityWithDetails(ctx, actor, actName, site.ID, env.TargetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:    "Loaded .NET bundle (" + mode + ")",
		TargetPath: in.Path,
		Params:     map[string]any{"mode": mode, "path": in.Path, "bundle_id": bundleID},
		AuthScope:  authScope,
		Result:     map[string]any{"status": status, "bundle_id": bundleID, "error_code": errCode},
		HighRisk:   true,
	})
	return env, nil
}

func (s *Service) InspectDotNetBundle(ctx context.Context, actor Actor, siteID string, in DotNetBundleInspectInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "list_bundles"
	}
	switch action {
	case "list_bundles", "inspect", "list_assemblies", "list_types", "list_resources", "describe":
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported bundle inspect action %q", action))
	}
	if action != "list_bundles" && strings.TrimSpace(in.BundleID) == "" {
		return nil, dotnetexec.NewError("invalid_input", "bundle_id is required")
	}

	actName := "dotnet.code_exec.inspect"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_dotnet_bundle"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.BundleID, authScope, ".NET bundle inspect rejected", err)
		return nil, err
	}

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.pingTimeout, 20*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	caps, err := pc.Capabilities(reqCtx)
	if err != nil {
		return nil, err
	}
	s.observeDotNetSiteCaps(site.ID, caps)

	args := map[string]any{"action": action}
	applyDotNetAllowedRootsArg(args, allowedRootsFromScope(authScope))
	if strings.TrimSpace(in.BundleID) != "" {
		args["bundle_id"] = strings.TrimSpace(in.BundleID)
	}
	if strings.TrimSpace(in.AssemblyName) != "" {
		args["assembly_name"] = strings.TrimSpace(in.AssemblyName)
	}
	if strings.TrimSpace(in.TypeName) != "" {
		args["type_name"] = strings.TrimSpace(in.TypeName)
	}
	if strings.TrimSpace(in.ResourceName) != "" {
		args["resource_name"] = strings.TrimSpace(in.ResourceName)
	}
	if strings.TrimSpace(in.Query) != "" {
		args["query"] = strings.TrimSpace(in.Query)
	}
	if in.Offset > 0 {
		args["offset"] = in.Offset
	}
	if in.Limit > 0 {
		args["limit"] = in.Limit
	}

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET bundle "+action, map[string]any{
		"action":    action,
		"bundle_id": strings.TrimSpace(in.BundleID),
	})
	trace.add("dispatch", "info", "Dispatching dotnet.bundle "+action, map[string]any{
		"plugin_id": dotnetexec.BundlePluginID,
		"action":    action,
	})
	started := time.Now()
	resp, _, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.BundlePluginID, args, 20000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeBundleData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(data["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(data, "error_code"), "bundle_inspect_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.bundle "+action+" response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})

	if action == "list_bundles" && status == "ok" {
		items := ntlvMapSlice(data["bundles"])
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
		rt.loadedBundles = make(map[string]bool, len(items))
		for _, item := range items {
			if bid := ntlvString(item, "bundle_id"); bid != "" {
				rt.loadedBundles[bid] = true
			}
		}
		hasBundles := len(rt.loadedBundles) > 0
		s.dotNetExecMu.Unlock()
		s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.BundlePluginID, hasBundles)
	}

	targetSummary := firstNonEmpty(in.TypeName, in.ResourceName, in.AssemblyName, in.BundleID, action)
	if status == "ok" {
		trace.add("complete", "success", ".NET bundle "+action+" completed", map[string]any{
			"target":      targetSummary,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET bundle "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelBundle,
		Action:        action,
		Source:        dotNetExecActorSource(actor, "inspect_dotnet_bundle"),
		PluginID:      dotnetexec.BundlePluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(data, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     ntlvAnyBool(data["truncated"]),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, in)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   ".NET bundle " + action,
		Params:    map[string]any{"action": action, "bundle_id": in.BundleID},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
	})
	return env, nil
}

func (s *Service) InvokeDotNetBundle(ctx context.Context, actor Actor, siteID string, in DotNetBundleInvokeInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "invoke"
	}
	if action != "invoke" && action != "run_main" {
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported bundle invoke action %q: must be invoke or run_main", action))
	}
	if strings.TrimSpace(in.BundleID) == "" {
		return nil, dotnetexec.NewError("invalid_input", "bundle_id is required")
	}

	actName := "dotnet.code_exec.bundle_invoke"
	if actor.Type == "mcp" {
		actName = "mcp.invoke_dotnet_bundle"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.BundleID, authScope, ".NET bundle invoke rejected", err)
		return nil, err
	}
	timeoutMS := dotnetexec.ClampExecTimeoutMS(in.TimeoutMS)

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.pingTimeout, time.Duration(timeoutMS)*time.Millisecond+15*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	args := map[string]any{
		"action":     action,
		"bundle_id":  strings.TrimSpace(in.BundleID),
		"timeout_ms": int(timeoutMS),
	}
	applyDotNetAllowedRootsArg(args, allowedRootsFromScope(authScope))
	if strings.TrimSpace(in.AssemblyName) != "" {
		args["assembly_name"] = strings.TrimSpace(in.AssemblyName)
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

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET bundle "+action, map[string]any{
		"action":     action,
		"bundle_id":  strings.TrimSpace(in.BundleID),
		"type_name":  strings.TrimSpace(in.TypeName),
		"method":     strings.TrimSpace(in.Method),
		"timeout_ms": timeoutMS,
	})
	trace.add("dispatch", "info", "Dispatching dotnet.bundle "+action, map[string]any{
		"plugin_id":  dotnetexec.BundlePluginID,
		"action":     action,
		"timeout_ms": timeoutMS,
	})
	started := time.Now()
	resp, _, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.BundlePluginID, args, timeoutMS+5000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeBundleData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(data["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(data, "error_code"), "bundle_invoke_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.bundle "+action+" response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})

	targetSummary := firstNonEmpty(in.TypeName, in.AssemblyName, in.BundleID)
	if in.Method != "" && in.TypeName != "" {
		targetSummary = in.TypeName + "." + in.Method
	}
	if status == "ok" {
		trace.add("complete", "success", ".NET bundle "+action+" completed", map[string]any{
			"target":      targetSummary,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET bundle "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelBundle,
		Action:        action,
		Source:        dotNetExecActorSource(actor, "invoke_dotnet_bundle"),
		PluginID:      dotnetexec.BundlePluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(data, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     ntlvAnyBool(data["truncated"]),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, in)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   ".NET bundle " + action,
		Params:    map[string]any{"action": action, "bundle_id": in.BundleID, "type_name": in.TypeName, "method": in.Method},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}

func (s *Service) UnloadDotNetBundle(ctx context.Context, actor Actor, siteID string, in DotNetBundleUnloadInput) (*DotNetExecEnvelope, error) {
	bundleID := strings.TrimSpace(in.BundleID)
	if bundleID == "" {
		return nil, dotnetexec.NewError("invalid_input", "bundle_id is required")
	}

	actName := "dotnet.code_exec.bundle_unload"
	if actor.Type == "mcp" {
		actName = "mcp.unload_dotnet_bundle"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, bundleID, authScope, ".NET bundle unload rejected", err)
		return nil, err
	}

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.pingTimeout, 20*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	args := map[string]any{
		"action":    "unload",
		"bundle_id": bundleID,
	}
	applyDotNetAllowedRootsArg(args, allowedRootsFromScope(authScope))
	if in.Force {
		args["force"] = true
	}

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET bundle unload", map[string]any{
		"bundle_id": bundleID,
		"force":     in.Force,
	})
	trace.add("dispatch", "info", "Dispatching dotnet.bundle unload", map[string]any{
		"plugin_id": dotnetexec.BundlePluginID,
		"bundle_id": bundleID,
	})
	started := time.Now()
	resp, caps, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.BundlePluginID, args, 20000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeBundleData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(data["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(data, "error_code"), "bundle_unload_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.bundle unload response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})

	if status == "ok" {
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
		if bundleID == "*" {
			rt.loadedBundles = make(map[string]bool)
		} else {
			delete(rt.loadedBundles, bundleID)
		}
		rem := len(rt.loadedBundles)
		s.dotNetExecMu.Unlock()
		if rem == 0 {
			s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.BundlePluginID, false)
		}
		trace.add("complete", "success", ".NET bundle unloaded", map[string]any{
			"bundle_id":   bundleID,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET bundle unload failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelBundle,
		Action:        "unload",
		Source:        dotNetExecActorSource(actor, "unload_dotnet_bundle"),
		PluginID:      dotnetexec.BundlePluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(data, "host_id"),
		Status:        status,
		TargetSummary: bundleID,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, in)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, bundleID, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Unloaded .NET bundle " + bundleID,
		Params:    map[string]any{"bundle_id": bundleID, "force": in.Force},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}
