package java

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/store"
)

func (s *Service) ManageJavaJNATool(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaJNARuntimeInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "status"
	}
	actName := "java.code_exec.jna_runtime"
	if actor.Type == "mcp" {
		actName = "mcp.manage_java_jna_tool"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, action, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JNA runtime action rejected", Params: map[string]any{"action": action},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	trace := hostdeps.NewPluginRunTrace()
	call, err := s.h.NewRemotePluginClient(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, action, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JNA runtime action denied", Params: map[string]any{"action": action},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	defer call.Cancel()
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	started := time.Now()
	var resp *session.PluginExecResponse

	if sub, ok := strings.CutPrefix(action, "bridge_"); ok {
		resp, err = s.invokeJNABridge(call.Ctx, call.Site, call.Keys, call.Sess, sub, in, allowedRoots)
	} else {
		resp, err = s.invokeJNALifecycle(ctx, actor, actName, authScope, call, action, in, allowedRoots, trace)
	}
	if err != nil {
		if logged, ok := errors.AsType[jnaLoggedError](err); ok {
			return nil, logged.err
		}
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, action, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JNA runtime RPC failed", Params: map[string]any{"action": action, "force": in.Force},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "jna_runtime_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelJNA, Action: action, Source: ActorSource(actor, "manage_java_jna_tool"),
		PluginID: javaexec.JNAPluginID, LayerID: javaexec.JNAAdapterLayerID, PluginVer: javaexec.JNAPluginVer,
		RunID: trace.RunID, HostID: m["host_id"], Status: status,
		TargetSummary: hostdeps.FirstNonEmpty(m["platform_id"], in.LeaseID, action),
		CacheHit:      m["layer_cache_hit"] == "1", DurationMS: time.Since(started).Milliseconds(),
		ErrorCode: errCode, ErrorMessage: errMsg, Data: resp.Data, Logs: trace.Logs(),
	}
	if action != "status" && action != "bridge_status" && action != "bridge_has" {
		s.PersistJavaExecHistory(call.Site.ID, env, map[string]any{"action": action, "force": in.Force, "staging_path": in.StagingPath})
	}
	s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, action, DecisionForJavaExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "JNA runtime action " + action, Params: map[string]any{"action": action, "force": in.Force},
		AuthScope: authScope, Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

type jnaLoggedError struct{ err error }

func (e jnaLoggedError) Error() string { return e.err.Error() }

func (s *Service) invokeJNABridge(
	reqCtx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	sub string,
	in JavaJNARuntimeInput,
	allowedRoots []string,
) (*session.PluginExecResponse, error) {
	toolID := strings.TrimSpace(in.ToolID)
	if toolID == "" {
		toolID = "jna"
	}
	isFFM := strings.EqualFold(toolID, "ffm")
	if isFFM && sub == "invoke" && strings.EqualFold(strings.TrimSpace(in.ToolAction), "probe") {
		layerArgs := map[string]any{"action": []byte("probe")}
		ApplyAllowedRootsArg(layerArgs, allowedRoots)
		return s.InvokeJavaExecHostLayer(reqCtx, site, keys, pc, assets.PluginIDJavaCodeExecFfmAdapter, "1.0.0", layerArgs, 10000)
	}
	if isFFM && sub != "has" && sub != "status" {
		kh := hex.EncodeToString(keys.Magic[:])
		if !s.h.IsHostLayerStagedAny(site.ID, site.Endpoint, kh, assets.PluginIDJavaCodeExecFfmAdapter) {
			_, _ = s.InvokeJavaExecHostLayer(reqCtx, site, keys, pc, assets.PluginIDJavaCodeExecFfmAdapter, "1.0.0", map[string]any{"action": []byte("probe")}, 10000)
		}
	}
	subArgs := map[string]any{"tool_id": []byte(toolID)}
	ApplyAllowedRootsArg(subArgs, allowedRoots)
	if in.ConsumerID != "" {
		subArgs["consumer_id"] = []byte(in.ConsumerID)
	}
	if in.LeaseID != "" {
		subArgs["lease_id"] = []byte(in.LeaseID)
	}
	if in.ToolAction != "" {
		subArgs["tool_action"] = []byte(in.ToolAction)
	}
	if isFFM || len(in.CallArgs) > 0 || len(allowedRoots) > 0 {
		callArgsCopy := make(map[string]any, len(in.CallArgs)+2)
		maps.Copy(callArgsCopy, in.CallArgs)
		if isFFM && strings.EqualFold(strings.TrimSpace(in.ToolAction), "call") {
			normalizeFFMCallArgs(callArgsCopy)
		}
		if len(allowedRoots) > 0 {
			callArgsCopy["allowed_roots"] = strings.Join(allowedRoots, "\n")
		}
		if len(callArgsCopy) > 0 {
			subArgs["call_args"] = ToNTLVMap(callArgsCopy)
		}
	}
	return s.InvokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
		"action":     []byte("tools_bridge"),
		"sub_action": []byte(sub),
		"sub_args":   subArgs,
	}, 15000)
}

func (s *Service) invokeJNALifecycle(
	ctx context.Context,
	actor hostdeps.Actor,
	actName string,
	authScope *store.ActivityAuthScope,
	call *hostdeps.RemotePluginCall,
	action string,
	in JavaJNARuntimeInput,
	allowedRoots []string,
	trace *hostdeps.PluginRunTrace,
) (*session.PluginExecResponse, error) {
	memMode, merr := javaexec.NormalizeMemoryLoadMode(in.MemoryLoadMode)
	if merr != nil {
		return nil, jnaLoggedError{err: merr}
	}
	layerArgs := map[string]any{
		"action":           []byte(action),
		"memory_load_mode": []byte(memMode),
	}
	ApplyAllowedRootsArg(layerArgs, allowedRoots)
	if action == "install" {
		if err := s.prepareJNAInstallArgs(ctx, actor, actName, authScope, call, in, memMode, allowedRoots, layerArgs, trace); err != nil {
			return nil, jnaLoggedError{err: err}
		}
	} else if action == "uninstall" && in.Force {
		layerArgs["force"] = []byte("1")
	}
	return s.InvokeJavaExecHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, layerArgs, 30000)
}

func (s *Service) prepareJNAInstallArgs(
	ctx context.Context,
	actor hostdeps.Actor,
	actName string,
	authScope *store.ActivityAuthScope,
	call *hostdeps.RemotePluginCall,
	in JavaJNARuntimeInput,
	memMode string,
	allowedRoots []string,
	layerArgs map[string]any,
	trace *hostdeps.PluginRunTrace,
) error {
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess
	if len(allowedRoots) > 0 {
		statusArgs := map[string]any{"action": []byte("status")}
		ApplyAllowedRootsArg(statusArgs, allowedRoots)
		if stResp, stErr := s.InvokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, statusArgs, 10000); stErr == nil && stResp != nil && stResp.OK {
			sm := NTLVStringMap(stResp.Data)
			if sm["installed"] == "1" {
				if existingDir := hostdeps.FirstNonEmpty(sm["extract_dir"], sm["staging_dir"]); existingDir != "" {
					if cerr := javaexec.CheckAllowedRoots(existingDir, allowedRoots); cerr != nil {
						s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, existingDir, "deny", "path_not_allowed", &store.ActivityDetails{
							Summary: "Existing JNA installation is outside allowed_roots", TargetPath: existingDir,
							Params:    map[string]any{"action": "install", "existing_dir": existingDir},
							AuthScope: authScope, Result: map[string]any{"error_code": "path_not_allowed", "error_message": cerr.Error()}, HighRisk: true,
						})
						return cerr
					}
				}
			}
		}
	}
	probe, perr := s.ProbeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
	if perr != nil {
		code := s.h.ErrorCodeOf(perr)
		s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, hostdeps.FirstNonEmpty(in.StagingPath, "install"), DecisionForJavaExecCode(code), code, &store.ActivityDetails{
			Summary: "JNA runtime target probe failed", Params: map[string]any{"action": "install", "staging_path": in.StagingPath},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(perr), HighRisk: true,
		})
		return perr
	}
	s.maybePrestageFFMAdapter(reqCtx, site, keys, pc, probe, memMode)
	jarBytes, platID, _, jerr := assets.ResolveSlimJNAJar(probe["os_name"], probe["os_arch"])
	if jerr != nil {
		uerr := &javaexec.Error{Code: "unsupported_platform", Message: jerr.Error()}
		s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, "install", "allow", uerr.Code, &store.ActivityDetails{
			Summary: "JNA runtime platform unsupported", Params: map[string]any{"action": "install", "os_name": probe["os_name"], "os_arch": probe["os_arch"]},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(uerr), HighRisk: true,
		})
		return uerr
	}
	trace.Add("artifact", "info", "Resolved slimmed JNA JAR for target platform", map[string]any{"platform_id": platID, "size_bytes": len(jarBytes)})
	if len(jarBytes) > javaexec.MaxJARInlineBytes {
		uid, uerr := s.UploadChunkedToHost(reqCtx, site, keys, pc, "jna", jarBytes, 20000)
		if uerr != nil {
			s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, "install", "allow", s.h.ErrorCodeOf(uerr), &store.ActivityDetails{
				Summary: "JNA runtime chunked upload failed", Params: map[string]any{"action": "install"},
				AuthScope: authScope, Result: s.h.ErrorResultDetails(uerr), HighRisk: true,
			})
			return uerr
		}
		layerArgs["upload_id"] = []byte(uid)
	} else {
		layerArgs["jna_jar_bytes"] = jarBytes
	}
	layerArgs["platform_id"] = []byte(platID)
	if strings.TrimSpace(in.StagingPath) != "" {
		layerArgs["staging_dir"] = []byte(strings.TrimSpace(in.StagingPath))
	} else if probe["staging_dir"] != "" {
		layerArgs["staging_dir"] = []byte(probe["staging_dir"])
	}
	return nil
}

func (s *Service) maybePrestageFFMAdapter(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, probe map[string]string, memMode string) {
	if memMode == javaexec.MemoryLoadDisk {
		return
	}
	if probe["ffm_supported"] != "1" || probe["ffm_available"] != "1" {
		return
	}
	tgtOS, _, _ := javaexec.NormalizePlatformTriple(probe["os_name"], probe["os_arch"], probe["bits"])
	if tgtOS != "linux" {
		return
	}
	kh := hex.EncodeToString(keys.Magic[:])
	if s.h.IsHostLayerStagedAny(site.ID, site.Endpoint, kh, assets.PluginIDJavaCodeExecFfmAdapter) {
		return
	}
	_, _ = s.InvokeJavaExecHostLayer(ctx, site, keys, pc, assets.PluginIDJavaCodeExecFfmAdapter, "1.0.0", map[string]any{"action": []byte("probe")}, 8000)
}

func normalizeFFMCallArgs(callArgs map[string]any) {
	if callArgs == nil {
		return
	}
	if _, hasArgsJSON := callArgs["args_json"]; hasArgsJSON {
		return
	}
	rawList, ok := callArgs["native_args"].([]any)
	if !ok || len(rawList) == 0 {
		return
	}
	types := make([]string, 0, len(rawList))
	vals := make([]any, 0, len(rawList))
	for _, item := range rawList {
		if m, isMap := item.(map[string]any); isMap {
			t := strings.TrimSpace(fmt.Sprint(m["type"]))
			if t == "" || t == "<nil>" {
				t = "i64"
			}
			types = append(types, t)
			vals = append(vals, m["value"])
		} else {
			types = append(types, "i64")
			vals = append(vals, item)
		}
	}
	if rawJSON, err := json.Marshal(vals); err == nil {
		callArgs["args_json"] = string(rawJSON)
		if _, hasCSV := callArgs["arg_types_csv"]; !hasCSV {
			callArgs["arg_types_csv"] = strings.Join(types, ",")
		}
		delete(callArgs, "native_args")
	}
}
