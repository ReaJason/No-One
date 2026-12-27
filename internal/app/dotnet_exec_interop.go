package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

type DotNetInteropInspectInput struct {
	Action string `json:"action"`
	LibID  string `json:"lib_id,omitempty"`
	Symbol string `json:"symbol,omitempty"`
}

type DotNetInteropRuntimeInput struct {
	Action   string `json:"action"`
	Library  string `json:"library,omitempty"`
	LibID    string `json:"lib_id,omitempty"`
	HandleID string `json:"handle_id,omitempty"`
	LeaseID  string `json:"lease_id,omitempty"`
	Force    bool   `json:"force,omitempty"`
}

type DotNetInteropArgSpec struct {
	Type  string `json:"type"`
	Value any    `json:"value,omitempty"`
}

type DotNetInteropNativeInput struct {
	Action           string                 `json:"action"`
	Library          string                 `json:"library,omitempty"`
	LibID            string                 `json:"lib_id,omitempty"`
	Symbol           string                 `json:"symbol,omitempty"`
	FnPtr            string                 `json:"fn_ptr,omitempty"`
	CallingConv      string                 `json:"calling_conv,omitempty"`
	ReturnType       string                 `json:"return_type,omitempty"`
	Args             []DotNetInteropArgSpec `json:"args,omitempty"`
	CaptureLastError bool                   `json:"capture_last_error,omitempty"`
	Size             int                    `json:"size,omitempty"`
	Wide             bool                   `json:"wide,omitempty"`
	Value            string                 `json:"value,omitempty"`
	HandleID         string                 `json:"handle_id,omitempty"`
	MemID            string                 `json:"mem_id,omitempty"`
	Address          string                 `json:"address,omitempty"`
	Offset           int                    `json:"offset,omitempty"`
	Length           int                    `json:"length,omitempty"`
	DataB64          string                 `json:"data_b64,omitempty"`
	Hex              string                 `json:"hex,omitempty"`
	Force            bool                   `json:"force,omitempty"`
}

func interopLibraryNeedsAllowedRoots(rawLib string) bool {
	return dotnetexec.InteropLibraryNeedsAllowedRoots(rawLib)
}

func normalizeInteropData(raw map[string]any) map[string]any {
	return normalizeNTLVByteMap(raw)
}

func normalizeInteropArgValue(argType string, v any) (any, error) {
	normType := strings.ToLower(strings.TrimSpace(argType))
	isFloatTarget := normType == "float" || normType == "double"
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, dotnetexec.NewError("invalid_input", "numeric argument must be finite")
		}
		if !isFloatTarget && math.Trunc(x) == x && x >= -math.Exp2(63) && x < math.Exp2(63) {
			return int64(x), nil
		}
		return strconv.FormatFloat(x, 'g', -1, 64), nil
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, dotnetexec.NewError("invalid_input", "numeric argument must be finite")
		}
		if !isFloatTarget && math.Trunc(f) == f && f >= -math.Exp2(63) && f < math.Exp2(63) {
			return int64(f), nil
		}
		return strconv.FormatFloat(f, 'g', -1, 32), nil
	case json.Number:
		if !isFloatTarget {
			if iv, err := x.Int64(); err == nil {
				return iv, nil
			}
		}
		if fv, err := x.Float64(); err != nil || math.IsNaN(fv) || math.IsInf(fv, 0) {
			return nil, dotnetexec.NewError("invalid_input", "invalid or non-finite numeric argument")
		}
		return x.String(), nil
	case uint64:
		if x > math.MaxInt64 {
			return strconv.FormatUint(x, 10), nil
		}
		return int64(x), nil
	default:
		return v, nil
	}
}

func (s *Service) updateDotNetInteropRuntimeStats(
	ctx context.Context,
	siteID string,
	pc session.EndpointSession,
	capsAvailable bool,
	data map[string]any,
	action string,
) {
	handles := len(ntlvMapSlice(data["handles"]))
	leases := len(ntlvMapSlice(data["leases"]))
	_, hasActiveLibs := data["active_libraries"]
	_, hasActiveMems := data["active_memories"]
	_, hasActiveLeases := data["active_leases"]
	hasExplicitCounts := data["handles"] != nil || data["leases"] != nil ||
		data["handle_count"] != nil || data["lease_count"] != nil ||
		hasActiveLibs || hasActiveMems || hasActiveLeases
	if v := ntlvAnyInt(data["handle_count"]); v > handles {
		handles = v
	}
	if hasActiveLibs || hasActiveMems {
		if activeTotal := ntlvAnyInt(data["active_libraries"]) + ntlvAnyInt(data["active_memories"]); activeTotal > handles {
			handles = activeTotal
		}
	}
	if v := ntlvAnyInt(data["lease_count"]); v > leases {
		leases = v
	}
	if hasActiveLeases {
		if v := ntlvAnyInt(data["active_leases"]); v > leases {
			leases = v
		}
	}
	if v := ntlvAnyInt(data["lib_count"]); v > 0 && handles == 0 {
		handles = v
	}

	s.dotNetExecMu.Lock()
	rt := s.getOrCreateDotNetRuntimeLocked(siteID)
	switch action {
	case "cleanup":
		if ntlvAnyBool(data["ok"]) {
			rt.activeInteropHndls = 0
			rt.activeInteropLease = 0
		}
	case "load_library", "alloc", "alloc_string":
		if rt.activeInteropHndls == 0 && ntlvAnyBool(data["ok"]) {
			rt.activeInteropHndls = 1
		}
	}
	if hasExplicitCounts {
		rt.activeInteropHndls = handles
		rt.activeInteropLease = leases
	}
	pinWanted := rt.activeInteropHndls > 0 || rt.activeInteropLease > 0
	prev := rt.pinnedPlugins[dotnetexec.InteropPluginID]
	if pinWanted {
		rt.pinnedPlugins[dotnetexec.InteropPluginID] = true
	} else {
		delete(rt.pinnedPlugins, dotnetexec.InteropPluginID)
	}
	s.dotNetExecMu.Unlock()

	if pc != nil && capsAvailable && prev != pinWanted {
		_, _ = pc.PluginPin(ctx, dotnetexec.InteropPluginID, pinWanted)
	}
}

func (s *Service) InspectDotNetInterop(ctx context.Context, actor Actor, siteID string, in DotNetInteropInspectInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "status"
	}
	switch action {
	case "status", "list_handles", "list_leases", "bridge_status", "get_export", "get_last_error":
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported interop inspect action %q", action))
	}

	actName := "dotnet.code_exec.inspect"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_dotnet_interop"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, action, authScope, ".NET interop inspect rejected", err)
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

	if action == "bridge_status" && !caps.Capabilities.HostCtx {
		return nil, dotnetexec.NewError("connector_upgrade_required", "tools:interop bridge requires host_ctx support on connector")
	}

	args := map[string]any{"action": action}
	applyDotNetAllowedRootsArg(args, allowedRootsFromScope(authScope))
	if strings.TrimSpace(in.LibID) != "" {
		args["lib_id"] = strings.TrimSpace(in.LibID)
	}
	if strings.TrimSpace(in.Symbol) != "" {
		args["symbol"] = strings.TrimSpace(in.Symbol)
	}

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET interop "+action, map[string]any{
		"action": action,
		"lib_id": strings.TrimSpace(in.LibID),
		"symbol": strings.TrimSpace(in.Symbol),
	})
	trace.add("dispatch", "info", "Dispatching dotnet.interop "+action, map[string]any{
		"plugin_id": dotnetexec.InteropPluginID,
		"action":    action,
	})
	started := time.Now()
	resp, _, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.InteropPluginID, args, 20000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeInteropData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(data["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(data, "error_code"), "interop_inspect_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.interop "+action+" response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	s.updateDotNetInteropRuntimeStats(reqCtx, site.ID, pc, caps.Capabilities.PluginPin, data, action)

	targetSummary := firstNonEmpty(in.Symbol, in.LibID, action)
	if status == "ok" {
		trace.add("complete", "success", ".NET interop "+action+" completed", map[string]any{
			"target":      targetSummary,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET interop "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelInterop,
		Action:        action,
		Source:        dotNetExecActorSource(actor, "inspect_dotnet_interop"),
		PluginID:      dotnetexec.InteropPluginID,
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
		Summary:   ".NET interop " + action,
		Params:    map[string]any{"action": action, "lib_id": in.LibID, "symbol": in.Symbol},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
	})
	return env, nil
}

func (s *Service) ManageDotNetInteropRuntime(ctx context.Context, actor Actor, siteID string, in DotNetInteropRuntimeInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "status"
	}
	switch action {
	case "status", "list_handles", "list_leases", "bridge_status", "bridge_release", "release_handle", "cleanup",
		"load_library", "release_library", "unload_library":
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported interop runtime action %q", action))
	}

	actName := "dotnet.code_exec.interop_runtime"
	if actor.Type == "mcp" {
		actName = "mcp.manage_dotnet_interop_tool"
	}
	reqScope := ScopeCodeExecManage
	requiresNative := action == "load_library" || action == "release_library" || action == "unload_library"
	if requiresNative {
		reqScope = ScopeNativeExecute
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, reqScope, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, action, authScope, ".NET interop runtime rejected", err)
		return nil, err
	}
	if requiresNative && actor.Type == "mcp" && !s.hasActiveMCPScope(ctx, siteID, ScopeNativeExecute) {
		err := dotnetexec.NewError("authorization_required", fmt.Sprintf("interop action %q requires native:execute; use invoke_dotnet_native", action))
		s.logDotNetExecDeny(ctx, actor, actName, siteID, action, authScope, ".NET interop library action denied without native:execute", err)
		return nil, err
	}

	allowedRoots := allowedRootsFromScope(authScope)
	lib := strings.TrimSpace(in.Library)
	if action == "load_library" && lib != "" && interopLibraryNeedsAllowedRoots(lib) {
		if cerr := dotnetexec.CheckAllowedRoots(lib, allowedRoots); cerr != nil {
			s.logDotNetExecDeny(ctx, actor, actName, siteID, lib, authScope, ".NET interop runtime path denied", cerr)
			return nil, cerr
		}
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

	if (action == "bridge_status" || action == "bridge_release") && !caps.Capabilities.HostCtx {
		return nil, dotnetexec.NewError("connector_upgrade_required", "tools:interop bridge requires host_ctx support on connector")
	}

	wireAction := action
	if wireAction == "unload_library" {
		wireAction = "release_library"
	}
	args := map[string]any{"action": wireAction}
	if lib != "" {
		args["library"] = lib
	}
	if strings.TrimSpace(in.LibID) != "" {
		args["lib_id"] = strings.TrimSpace(in.LibID)
	}
	if strings.TrimSpace(in.HandleID) != "" {
		args["handle_id"] = strings.TrimSpace(in.HandleID)
	}
	if strings.TrimSpace(in.LeaseID) != "" {
		args["lease_id"] = strings.TrimSpace(in.LeaseID)
	}
	if in.Force {
		args["force"] = true
	}
	applyDotNetAllowedRootsArg(args, allowedRoots)

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET interop runtime "+action, map[string]any{
		"action":    action,
		"library":   lib,
		"lib_id":    strings.TrimSpace(in.LibID),
		"handle_id": strings.TrimSpace(in.HandleID),
		"lease_id":  strings.TrimSpace(in.LeaseID),
		"force":     in.Force,
	})
	trace.add("dispatch", "info", "Dispatching dotnet.interop "+wireAction, map[string]any{
		"plugin_id": dotnetexec.InteropPluginID,
		"action":    wireAction,
	})
	started := time.Now()
	resp, _, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.InteropPluginID, args, 20000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeInteropData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(data["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(data, "error_code"), "interop_runtime_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.interop "+wireAction+" response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	s.updateDotNetInteropRuntimeStats(reqCtx, site.ID, pc, caps.Capabilities.PluginPin, data, wireAction)

	targetSummary := firstNonEmpty(lib, in.LibID, in.HandleID, in.LeaseID, action)
	if status == "ok" {
		trace.add("complete", "success", ".NET interop runtime "+action+" completed", map[string]any{
			"target":      targetSummary,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET interop runtime "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelInterop,
		Action:        action,
		Source:        dotNetExecActorSource(actor, "manage_dotnet_interop_tool"),
		PluginID:      dotnetexec.InteropPluginID,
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
		Summary:   ".NET interop runtime " + action,
		Params:    map[string]any{"action": action, "library": lib, "lib_id": in.LibID, "handle_id": in.HandleID},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
		HighRisk:  action != "status" && action != "bridge_status" && action != "list_handles" && action != "list_leases",
	})
	return env, nil
}

func (s *Service) InvokeDotNetInteropNative(ctx context.Context, actor Actor, siteID string, in DotNetInteropNativeInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		return nil, dotnetexec.NewError("invalid_input", "interop native action is required")
	}
	switch action {
	case "call", "invoke", "load_library", "get_export", "release_library", "unload_library", "release_handle",
		"alloc", "free", "alloc_string",
		"read_memory", "write_memory", "read_string", "write_string",
		"read_cstring", "write_cstring", "get_last_error", "list_handles", "list_leases":
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported interop native action %q", action))
	}

	actName := "dotnet.code_exec.native_library"
	if actor.Type == "mcp" {
		actName = "mcp.invoke_dotnet_native"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, action, authScope, ".NET native interop rejected", err)
		return nil, err
	}
	allowedRoots := allowedRootsFromScope(authScope)
	lib := strings.TrimSpace(in.Library)
	if lib != "" && interopLibraryNeedsAllowedRoots(lib) {
		if cerr := dotnetexec.CheckAllowedRoots(lib, allowedRoots); cerr != nil {
			s.logDotNetExecDeny(ctx, actor, actName, siteID, lib, authScope, ".NET native interop path denied", cerr)
			return nil, cerr
		}
	}

	wireAction := action
	switch wireAction {
	case "invoke":
		wireAction = "call"
	case "unload_library":
		wireAction = "release_library"
	}
	args := map[string]any{"action": wireAction}
	if lib != "" {
		args["library"] = lib
	}
	if strings.TrimSpace(in.LibID) != "" {
		args["lib_id"] = strings.TrimSpace(in.LibID)
	}
	if strings.TrimSpace(in.Symbol) != "" {
		args["symbol"] = strings.TrimSpace(in.Symbol)
	}
	if strings.TrimSpace(in.FnPtr) != "" {
		args["fn_ptr"] = strings.TrimSpace(in.FnPtr)
	}
	if strings.TrimSpace(in.CallingConv) != "" {
		args["calling_conv"] = strings.ToLower(strings.TrimSpace(in.CallingConv))
	}
	if strings.TrimSpace(in.ReturnType) != "" {
		args["return_type"] = strings.TrimSpace(in.ReturnType)
	}
	if in.CaptureLastError {
		args["capture_last_error"] = true
	}
	if in.Size > 0 {
		args["size"] = in.Size
	}
	if in.Wide {
		args["wide"] = true
	}
	if in.Value != "" {
		args["value"] = in.Value
	}
	if strings.TrimSpace(in.HandleID) != "" {
		args["handle_id"] = strings.TrimSpace(in.HandleID)
	}
	if strings.TrimSpace(in.MemID) != "" {
		args["mem_id"] = strings.TrimSpace(in.MemID)
	}
	if strings.TrimSpace(in.Address) != "" {
		args["address"] = strings.TrimSpace(in.Address)
	}
	if in.Offset > 0 {
		args["offset"] = in.Offset
	}
	if in.Length > 0 {
		args["length"] = in.Length
	}
	if strings.TrimSpace(in.DataB64) != "" {
		args["data_b64"] = strings.TrimSpace(in.DataB64)
	}
	if strings.TrimSpace(in.Hex) != "" {
		args["hex"] = strings.TrimSpace(in.Hex)
	}
	if in.Force {
		args["force"] = true
	}
	applyDotNetAllowedRootsArg(args, allowedRoots)
	if len(in.Args) > 0 {
		wireArgs := make([]any, 0, len(in.Args))
		for i, item := range in.Args {
			t := strings.TrimSpace(item.Type)
			if t == "" {
				return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("args[%d].type is required", i))
			}
			m := map[string]any{"type": t}
			if item.Value != nil {
				normVal, nerr := normalizeInteropArgValue(t, item.Value)
				if nerr != nil {
					return nil, nerr
				}
				m["value"] = normVal
			}
			wireArgs = append(wireArgs, m)
		}
		args["args"] = wireArgs
	}

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.pingTimeout, 30*time.Second))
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

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET native interop "+action, map[string]any{
		"action":      action,
		"library":     lib,
		"lib_id":      strings.TrimSpace(in.LibID),
		"symbol":      strings.TrimSpace(in.Symbol),
		"return_type": strings.TrimSpace(in.ReturnType),
		"arg_count":   len(in.Args),
	})
	trace.add("dispatch", "info", "Dispatching dotnet.interop "+wireAction, map[string]any{
		"plugin_id": dotnetexec.InteropPluginID,
		"action":    wireAction,
	})
	started := time.Now()
	resp, _, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.InteropPluginID, args, dotnetexec.DefaultExecTimeoutMS)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeInteropData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(data["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(data, "error_code"), "interop_native_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.interop "+wireAction+" response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	s.updateDotNetInteropRuntimeStats(reqCtx, site.ID, pc, caps.Capabilities.PluginPin, data, wireAction)

	targetSummary := firstNonEmpty(in.Symbol, lib, in.FnPtr, in.MemID, in.HandleID, action)
	if status == "ok" {
		trace.add("complete", "success", ".NET native interop "+action+" completed", map[string]any{
			"target":      targetSummary,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET native interop "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelInterop,
		Action:        action,
		Source:        dotNetExecActorSource(actor, "invoke_dotnet_native"),
		PluginID:      dotnetexec.InteropPluginID,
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
		Summary:   ".NET native interop " + action,
		Params:    map[string]any{"action": action, "library": lib, "symbol": in.Symbol},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}
