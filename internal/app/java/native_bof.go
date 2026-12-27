package java

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/javaexec"
	"noone/internal/store"
)

func (s *Service) ExecuteNativeBOF(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaNativeBOFInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.native_bof"
	if actor.Type == "mcp" {
		actName = "mcp.java_exec_native_bof"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeNativeExecute, nil)
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.BOFPath, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Native COFF/BOF execution rejected", Params: map[string]any{"bof_path": in.BOFPath, "bof_entry": in.BOFEntry},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	normReq, err := javaexec.NormalizeBOFRequest(javaexec.JavaExecNativeBOFRequest{
		BOFBytesB64: in.BOFBytesB64, BOFBytesHex: in.BOFBytesHex, BOFPath: in.BOFPath,
		BOFEntry: in.BOFEntry, Args: in.Args, BOFArgsB64: in.BOFArgsB64,
		TimeoutMS: in.TimeoutMS, MemoryLoadMode: in.MemoryLoadMode, StagingPath: in.StagingPath,
	})
	if err != nil {
		return nil, err
	}
	var payload []byte
	var bofArch string
	if normReq.BOFPath == "" {
		payload, _, err = javaexec.DecodeClassBytes(normReq.BOFBytesB64, normReq.BOFBytesHex, javaexec.MaxNativeInlineBytes)
		if err != nil {
			return nil, err
		}
		bofArch, err = javaexec.DetectCOFFMachine(payload)
		if err != nil {
			return nil, err
		}
	}
	packedArgs, err := javaexec.ResolveBOFArgs(normReq.Args, normReq.BOFArgsB64)
	if err != nil {
		return nil, err
	}
	trace := hostdeps.NewPluginRunTrace()
	call, err := s.h.NewRemotePluginClient(ctx, siteID, max(s.h.FileTimeout(), time.Duration(normReq.TimeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, normReq.BOFPath, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Native COFF/BOF execution denied", Params: map[string]any{"bof_path": normReq.BOFPath, "bof_entry": normReq.BOFEntry},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	defer call.Cancel()
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	probe, err := s.ProbeTargetPlatformForCodeExec(call.Ctx, call.Site, call.Keys, call.Sess, normReq.StagingPath, allowedRoots)
	if err != nil {
		code := s.h.ErrorCodeOf(err)
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, hostdeps.FirstNonEmpty(normReq.StagingPath, normReq.BOFPath), DecisionForJavaExecCode(code), code, &store.ActivityDetails{
			Summary: "Native COFF/BOF target probe failed", Params: map[string]any{"bof_path": normReq.BOFPath, "staging_path": normReq.StagingPath},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	tgtOS, _, _ := javaexec.NormalizePlatformTriple(probe["os_name"], probe["os_arch"], probe["bits"])
	if tgtOS != "windows" {
		uerr := &javaexec.Error{Code: "unsupported_platform", Message: fmt.Sprintf("Windows COFF/BOF execution requires a Windows target JVM (detected: %s)", tgtOS)}
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, normReq.BOFPath, "allow", uerr.Code, &store.ActivityDetails{
			Summary: "Windows COFF/BOF rejected on non-Windows target", Params: map[string]any{"target_os": tgtOS, "bof_path": normReq.BOFPath},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(uerr), HighRisk: true,
		})
		return nil, uerr
	}
	helperBin, platID, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], bofArch)
	if herr != nil {
		nerr := &javaexec.Error{Code: "helper_not_available", Message: herr.Error()}
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, normReq.BOFPath, "allow", nerr.Code, &store.ActivityDetails{
			Summary: "Windows native helper unavailable", Params: map[string]any{"bof_arch": bofArch},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(nerr), HighRisk: true,
		})
		return nil, nerr
	}
	layerArgs := map[string]any{
		"action":           []byte("exec_bof"),
		"bof_entry":        []byte(normReq.BOFEntry),
		"timeout_ms":       []byte(strconv.FormatUint(uint64(normReq.TimeoutMS), 10)),
		"memory_load_mode": []byte(normReq.MemoryLoadMode),
		"helper_bytes":     helperBin,
		"helper_sha256":    []byte(helperSHA),
	}
	ApplyAllowedRootsArg(layerArgs, allowedRoots)
	if normReq.StagingPath != "" {
		layerArgs["staging_dir"] = []byte(normReq.StagingPath)
	} else if probe["staging_dir"] != "" {
		layerArgs["staging_dir"] = []byte(probe["staging_dir"])
	}
	if normReq.BOFPath != "" {
		layerArgs["payload_path"] = []byte(normReq.BOFPath)
	} else {
		layerArgs["payload"] = payload
	}
	if len(packedArgs) > 0 {
		layerArgs["bof_args"] = packedArgs
	}
	started := time.Now()
	resp, err := s.InvokeJavaExecHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, javaexec.NativeHelperID, javaexec.NativeLoaderVer, layerArgs, normReq.TimeoutMS+6000)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, normReq.BOFPath, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Native COFF/BOF execution RPC failed", Params: map[string]any{"bof_path": normReq.BOFPath, "bof_entry": normReq.BOFEntry},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "bof_exec_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	reqSummary := map[string]any{
		"platform_id": platID, "bof_path": normReq.BOFPath, "bof_entry": normReq.BOFEntry,
		"payload_len": len(payload), "args_len": len(packedArgs),
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelNative, Action: "bof", Source: ActorSource(actor, "java_exec_native_bof"),
		PluginID: javaexec.NativeLoaderPluginID, LayerID: javaexec.NativeHelperID, PluginVer: javaexec.NativeLoaderVer,
		RunID: trace.RunID, HostID: m["host_id"], Status: status,
		TargetSummary: hostdeps.FirstNonEmpty(normReq.BOFEntry, normReq.BOFPath, platID),
		CacheHit:      m["layer_cache_hit"] == "1", DurationMS: time.Since(started).Milliseconds(),
		Truncated: m["truncated"] == "1", ErrorCode: errCode, ErrorMessage: errMsg,
		Data: resp.Data, Logs: trace.Logs(),
	}
	s.PersistJavaExecHistory(call.Site.ID, env, reqSummary)
	s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, env.TargetSummary, DecisionForJavaExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Executed Windows COFF/BOF via isolated helper", Params: reqSummary, AuthScope: authScope,
		Result: map[string]any{"status": status, "exit_code": m["exit_code"], "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func (s *Service) ProbeNativeLoader(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaNativeProbeInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.native_probe"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_java_code_exec"
	}
	memMode, err := javaexec.NormalizeMemoryLoadMode(in.MemoryLoadMode)
	if err != nil {
		return nil, err
	}
	trace := hostdeps.NewPluginRunTrace()
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecRead, nil)
	params := map[string]any{"staging_path": in.StagingPath, "verify_helper": in.VerifyHelper, "memory_load_mode": memMode}
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.StagingPath, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Native probe rejected", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	call, err := s.h.NewRemotePluginClient(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.StagingPath, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Native probe denied", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	defer call.Cancel()
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	probe, err := s.ProbeTargetPlatformForCodeExec(reqCtx, site, keys, pc, in.StagingPath, allowedRoots)
	if err != nil {
		code := s.h.ErrorCodeOf(err)
		s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, in.StagingPath, DecisionForJavaExecCode(code), code, &store.ActivityDetails{
			Summary: "Native probe platform check failed", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	s.maybePrestageFFMAdapter(reqCtx, site, keys, pc, probe, memMode)
	helperBin, platID, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], "")
	layerArgs := map[string]any{
		"action":           []byte("native_probe"),
		"memory_load_mode": []byte(memMode),
	}
	ApplyAllowedRootsArg(layerArgs, allowedRoots)
	if strings.TrimSpace(in.StagingPath) != "" {
		layerArgs["staging_dir"] = []byte(strings.TrimSpace(in.StagingPath))
	} else if probe["staging_dir"] != "" {
		layerArgs["staging_dir"] = []byte(probe["staging_dir"])
	}
	if in.VerifyHelper && herr == nil {
		layerArgs["verify_helper"] = []byte("1")
		layerArgs["helper_bytes"] = helperBin
		layerArgs["helper_sha256"] = []byte(helperSHA)
	}
	started := time.Now()
	resp, err := s.InvokeJavaExecHostLayer(reqCtx, site, keys, pc, javaexec.NativeHelperID, javaexec.NativeLoaderVer, layerArgs, 20000)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, in.StagingPath, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Native probe RPC failed", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	outData := map[string]any{}
	maps.Copy(outData, resp.Data)
	outData["helper_available"] = herr == nil
	outData["helper_platform_id"] = platID
	outData["helper_sha256_embedded"] = helperSHA
	if herr != nil {
		outData["helper_unavailable_reason"] = herr.Error()
	}
	outData["jna_status"] = probe["jna_status"]
	outData["ffm_supported"] = probe["ffm_supported"] == "1"
	outData["ffm_available"] = probe["ffm_available"] == "1" || m["ffm_available"] == "1"
	outData["memory_load_mode"] = memMode
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "native_probe_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelNative, Action: "probe", Source: ActorSource(actor, "inspect_java_code_exec"),
		PluginID: javaexec.NativeLoaderPluginID, LayerID: javaexec.NativeHelperID, PluginVer: javaexec.NativeLoaderVer,
		RunID: trace.RunID, HostID: m["host_id"], Status: status, TargetSummary: platID,
		CacheHit: m["layer_cache_hit"] == "1", DurationMS: time.Since(started).Milliseconds(),
		ErrorCode: errCode, ErrorMessage: errMsg, Data: outData, Logs: trace.Logs(),
	}
	s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, hostdeps.FirstNonEmpty(in.StagingPath, platID), DecisionForJavaExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Probed isolated native loader (" + hostdeps.FirstNonEmpty(platID, "unknown") + ")",
		Params:  params, AuthScope: authScope,
		Result: map[string]any{"status": status, "platform_id": platID, "helper_available": herr == nil, "error_code": errCode},
	})
	return env, nil
}
