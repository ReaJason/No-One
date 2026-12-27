package java

import (
	"context"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/store"
)

func (s *Service) ProbeJavaCodeExec(ctx context.Context, actor hostdeps.Actor, siteID, stagingPath string) (*JavaExecEnvelope, error) {
	trace := hostdeps.NewPluginRunTrace()
	source := "java_exec"
	actName := "java.code_exec.probe"
	if actor.Type == "mcp" {
		source = "inspect_java_code_exec"
		actName = "mcp.inspect_java_code_exec"
	}
	staging := strings.TrimSpace(stagingPath)
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecRead, nil)
	params := map[string]any{"action": "probe"}
	if staging != "" {
		params["staging_path"] = staging
	}
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, staging, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Java code execution probe rejected", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	s.PruneSitePendingJarUploads(siteID, time.Now())
	trace.Add("prepare", "info", "Preparing Java code execution runtime probe", params)

	call, err := s.h.NewRemotePluginClient(ctx, siteID, max(s.h.PingTimeout(), 12*time.Second))
	if err != nil {
		trace.Add("error", "error", "Failed to initialize site session", map[string]any{"error_code": s.h.ErrorCodeOf(err), "error_message": err.Error()})
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, staging, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Java code execution probe denied or failed", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	defer call.Cancel()
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess

	trace.Add("artifact", "info", "Prepared internal Java code execution host", map[string]any{
		"plugin_id": assets.PluginIDJavaCodeExecHost, "plugin_ver": "1.0.0", "layer_id": assets.PluginIDJavaCodeExecHost,
	})
	execArgs := map[string]any{"action": []byte("probe")}
	if staging != "" {
		execArgs["staging_path"] = []byte(staging)
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	ApplyAllowedRootsArg(execArgs, allowedRoots)

	trace.Add("dispatch", "info", "Probing target JVM runtime and staging directory", nil)
	started := time.Now()
	resp, err := s.InvokeJavaExecHost(reqCtx, site, keys, pc, execArgs, 10000)
	durMS := time.Since(started).Milliseconds()
	if err != nil {
		trace.Add("error", "error", "Target probe RPC failed", map[string]any{"error_code": s.h.ErrorCodeOf(err), "error_message": err.Error()})
		s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, staging, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Java code execution probe failed", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		return s.handleProbeError(ctx, actor, actName, source, site.ID, staging, params, authScope, resp, m, durMS, trace)
	}
	if len(allowedRoots) > 0 {
		remoteStaging := strings.TrimSpace(m["staging_dir"])
		if cerr := javaexec.CheckAllowedRoots(remoteStaging, allowedRoots); cerr != nil {
			deniedTarget := hostdeps.FirstNonEmpty(remoteStaging, staging)
			s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, deniedTarget, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "Java code execution probe staging_dir denied outside allowed_roots", TargetPath: deniedTarget,
				Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(cerr),
			})
			return nil, cerr
		}
	}

	probeData := s.buildProbeData(reqCtx, site, keys, pc, m)
	trace.Add("response", "success", "Received runtime probe snapshot", map[string]any{
		"java_version": probeData.JavaVersion, "class_major": probeData.ClassMajor,
		"recommended_target_release": probeData.RecommendedTargetRelease,
		"compiler_engine":            probeData.Compiler.Engine, "staging_noexec": probeData.StagingNoExec,
	})
	trace.Add("complete", "success", "Probe completed", map[string]any{"duration_ms": max(resp.DurationMS, durMS)})

	summary := strings.TrimSpace("Java " + probeData.JavaVersion + " (" + probeData.OSName + "/" + probeData.OSArch + ")")
	env := &JavaExecEnvelope{
		Panel: "probe", Action: "probe", Source: source, PluginID: javaexec.HostPluginID,
		LayerID: assets.PluginIDJavaCodeExecHost, PluginVer: "1.0.0", RunID: trace.RunID,
		HostID: probeData.HostID, Status: "ok", TargetSummary: summary, CacheHit: resp.CacheHit,
		DurationMS: max(resp.DurationMS, durMS), Data: probeData, Logs: trace.Logs(),
	}
	s.PersistJavaExecHistory(site.ID, env, params)
	s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, staging, "allow", "ok", &store.ActivityDetails{
		Summary: "Probed Java code execution runtime: " + summary, Params: params, AuthScope: authScope,
		Result: map[string]any{
			"java_version": probeData.JavaVersion, "class_major": probeData.ClassMajor,
			"recommended_target_release": probeData.RecommendedTargetRelease,
			"staging_noexec":             probeData.StagingNoExec, "compiler_available": probeData.Compiler.Available,
		},
	})
	return env, nil
}

func (s *Service) handleProbeError(
	ctx context.Context,
	actor hostdeps.Actor,
	actName, source, siteID, staging string,
	params map[string]any,
	authScope *store.ActivityAuthScope,
	resp *session.PluginExecResponse,
	m map[string]string,
	durMS int64,
	trace *hostdeps.PluginRunTrace,
) (*JavaExecEnvelope, error) {
	errCode := hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "probe_failed")
	errMsg := hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
	if errCode == "path_not_allowed" {
		pErr := &javaexec.Error{Code: "path_not_allowed", Message: hostdeps.FirstNonEmpty(errMsg, "path outside allowed_roots")}
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, staging, "deny", "path_not_allowed", &store.ActivityDetails{
			Summary: "Java code execution probe staging_dir denied outside allowed_roots", TargetPath: staging,
			Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(pErr),
		})
		return nil, pErr
	}
	trace.Add("response", "error", "Target probe returned error", map[string]any{"error_code": errCode, "error_message": errMsg})
	env := &JavaExecEnvelope{
		Panel: "probe", Action: "probe", Source: source, PluginID: javaexec.HostPluginID,
		LayerID: assets.PluginIDJavaCodeExecHost, PluginVer: "1.0.0", RunID: trace.RunID,
		Status: "error", CacheHit: resp.CacheHit, DurationMS: max(resp.DurationMS, durMS),
		ErrorCode: errCode, ErrorMessage: errMsg, Logs: trace.Logs(),
	}
	s.PersistJavaExecHistory(siteID, env, params)
	s.h.LogActivityWithDetails(ctx, actor, actName, siteID, staging, "allow", errCode, &store.ActivityDetails{
		Summary: "Java code execution probe returned error", Params: params, AuthScope: authScope,
		Result: map[string]any{"error_code": errCode, "error_message": errMsg},
	})
	return env, nil
}

func (s *Service) buildProbeData(
	reqCtx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	m map[string]string,
) JavaExecProbeData {
	classMajor, _ := strconv.Atoi(m["class_major"])
	activeJARs, _ := strconv.Atoi(m["active_jars"])
	activeUploads, _ := strconv.Atoi(m["active_uploads"])
	activeJNAHandles, _ := strconv.Atoi(m["active_jna_handles"])
	activeToolLeases, _ := strconv.Atoi(m["active_tool_leases"])
	hungExecThreads, _ := strconv.Atoi(m["hung_exec_threads"])
	helperStaged := m["helper_staged"] == "1"
	bytecodeLoaded := false
	runnerLoaded := true
	if listResp, lerr := pc.PluginList(reqCtx); lerr == nil && listResp != nil {
		runnerLoaded = false
		hostLoaded := false
		for _, p := range listResp.Plugins {
			switch p.PluginID {
			case assets.PluginIDBytecodeLoader:
				bytecodeLoaded = true
			case assets.PluginIDJavaCodeExecSnippetRunner:
				runnerLoaded = true
			case assets.PluginIDJavaCodeExecHost:
				hostLoaded = true
			}
		}
		if hostLoaded {
			kh := hex.EncodeToString(keys.Magic[:])
			if s.h.IsHostLayerStagedAny(site.ID, site.Endpoint, kh, assets.PluginIDBytecodeLoader) {
				bytecodeLoaded = true
			}
			if s.h.IsHostLayerStagedAny(site.ID, site.Endpoint, kh, assets.PluginIDJavaCodeExecSnippetRunner) {
				runnerLoaded = true
			}
		}
	}
	s.rememberSiteProbedJakarta(site.ID, m)
	_, _, _, helperErr := assets.ResolveNativeHelperBinary(m["os_name"], m["os_arch"], "")
	return JavaExecProbeData{
		HostID:                   m["host_id"],
		JavaVersion:              m["java_version"],
		JavaVMVersion:            m["java_vm_version"],
		JavaVendor:               m["java_vendor"],
		JavaVMName:               m["java_vm_name"],
		ClassVersion:             m["class_version"],
		ClassMajor:               classMajor,
		RecommendedTargetRelease: javaexec.RecommendedTargetRelease(classMajor),
		PID:                      m["pid"],
		OSName:                   m["os_name"],
		OSArch:                   m["os_arch"],
		Bits:                     m["bits"],
		Endian:                   m["endian"],
		TmpDir:                   m["tmp_dir"],
		WorkDir:                  m["work_dir"],
		StagingDir:               m["staging_dir"],
		StagingWritable:          m["staging_writable"] == "1",
		StagingNoExec:            m["staging_noexec"],
		JNAStatus:                m["jna_status"],
		FFMSupported:             m["ffm_supported"] == "1",
		FFMAvailable:             m["ffm_available"] == "1",
		FFMStatus:                m["ffm_status"],
		ActiveJARs:               activeJARs,
		ActiveUploads:            activeUploads,
		ActiveJNAHandles:         activeJNAHandles,
		ActiveToolLeases:         activeToolLeases,
		HelperAvailable:          helperErr == nil || helperStaged,
		HelperStaged:             helperStaged,
		HungExecThreads:          hungExecThreads,
		BytecodeLoaded:           bytecodeLoaded,
		RunnerLoaded:             runnerLoaded,
		JakartaServlet:           m["jakarta_servlet"] == "1",
		JavaxServlet:             m["javax_servlet"] == "1",
		Compiler:                 javagen.DefaultRunner().CompilerMatrix(),
	}
}

func (s *Service) inferSiteDefaultTargetRelease(site *store.Site) int {
	if site != nil && site.Capabilities != nil {
		if v := strings.TrimSpace(site.Capabilities.Runtime.Version); v != "" {
			if rel := parseJavaMajorFromVersionString(v); rel > 0 {
				return javaexec.RecommendedTargetRelease(rel)
			}
		}
	}
	return 8
}

func (s *Service) rememberSiteProbedJakarta(siteID string, probeMap map[string]string) {
	if siteID == "" || len(probeMap) == 0 {
		return
	}
	if probeMap["jakarta_servlet"] == "1" && probeMap["javax_servlet"] != "1" {
		s.h.RememberSiteProbedJakarta(siteID, true)
	} else if probeMap["javax_servlet"] == "1" && probeMap["jakarta_servlet"] != "1" {
		s.h.RememberSiteProbedJakarta(siteID, false)
	}
}

func (s *Service) inferSiteJakarta(site *store.Site) bool {
	if site == nil {
		return false
	}
	if probed := s.h.CachedSiteProbedJakarta(site.ID); probed != nil {
		return *probed
	}
	if site.Capabilities == nil {
		return false
	}
	caps := site.Capabilities.Capabilities
	if strings.Contains(strings.ToLower(caps.HostTrack), "jakarta") {
		return true
	}
	return (caps.RuntimeFlags & 132) != 0
}

func parseJavaMajorFromVersionString(ver string) int {
	clean := strings.TrimSpace(ver)
	if rest, ok := strings.CutPrefix(clean, "1."); ok {
		if idx := strings.IndexAny(rest, "._-"); idx >= 0 {
			rest = rest[:idx]
		}
		if minor, err := strconv.Atoi(rest); err == nil && minor >= 5 {
			return 44 + minor
		}
	}
	if idx := strings.IndexAny(clean, "._-+"); idx >= 0 {
		clean = clean[:idx]
	}
	if major, err := strconv.Atoi(clean); err == nil && major >= 5 {
		return 44 + major
	}
	return 0
}
