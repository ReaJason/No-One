package java

import (
	"context"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/javaexec"
	"noone/internal/store"
)

func (s *Service) InspectJavaJAR(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaJARInspectInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "list_jars"
	}
	actName := "java.code_exec.jar_inspect"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_java_code_exec"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecRead, nil)
	params := map[string]any{"action": action, "jar_id": in.JarID, "class_name": in.ClassName, "resource_name": in.ResourceName}
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR inspect rejected", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	if strings.TrimSpace(in.JarID) != "" && action != "list_jars" {
		if cerr := s.CheckCachedDiskJarAllowedRoots(siteID, strings.TrimSpace(in.JarID), allowedRoots); cerr != nil {
			s.h.LogActivityWithDetails(ctx, actor, actName, siteID, strings.TrimSpace(in.JarID), "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "JAR inspect denied outside allowed_roots", TargetPath: strings.TrimSpace(in.JarID),
				Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(cerr),
			})
			return nil, cerr
		}
	}
	layerArgs := buildJARInspectLayerArgs(action, in, allowedRoots)
	call, err := s.h.NewRemotePluginClient(ctx, siteID, s.h.PingTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR inspect denied", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	defer call.Cancel()
	if strings.TrimSpace(in.JarID) != "" && action != "list_jars" && len(allowedRoots) > 0 && !s.IsKnownAllowedJarHandle(call.Site.ID, strings.TrimSpace(in.JarID), allowedRoots) {
		if _, herr := s.LookupParentJarSHAFromHost(call.Ctx, call.Site, call.Keys, call.Sess, strings.TrimSpace(in.JarID), allowedRoots); herr != nil {
			code := s.h.ErrorCodeOf(herr)
			s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, strings.TrimSpace(in.JarID), DecisionForJavaExecCode(code), code, &store.ActivityDetails{
				Summary: "JAR inspect denied or handle validation failed", TargetPath: strings.TrimSpace(in.JarID),
				Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(herr),
			})
			return nil, herr
		}
	}
	trace := hostdeps.NewPluginRunTrace()
	started := time.Now()
	resp, err := s.InvokeJavaExecHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, 15000)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, in.JarID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR inspect RPC failed", Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "jar_inspect_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: hostdeps.FirstNonEmpty(errMsg, "path outside allowed_roots")}
			target := hostdeps.FirstNonEmpty(in.ClassName, in.ResourceName, in.JarID, action)
			s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, target, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "JAR inspect denied outside allowed_roots", TargetPath: target,
				Params: params, AuthScope: authScope, Result: s.h.ErrorResultDetails(pErr),
			})
			return nil, pErr
		}
	} else if action == "list_jars" {
		s.filterListedJARsByAllowedRoots(call.Site, call.Keys, resp.Data, allowedRoots)
	}
	targetSummary := hostdeps.FirstNonEmpty(in.ClassName, in.ResourceName, in.JarID, action)
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelJAR, Action: action, Source: hostdeps.FirstNonEmpty(ActorSource(actor, "inspect_java_code_exec"), "java_exec"),
		PluginID: javaexec.JARPluginID, LayerID: javaexec.JARHostLayerID, PluginVer: javaexec.JARPluginVer,
		RunID: trace.RunID, HostID: m["host_id"], Status: status, TargetSummary: targetSummary,
		CacheHit: m["layer_cache_hit"] == "1", DurationMS: time.Since(started).Milliseconds(),
		ErrorCode: errCode, ErrorMessage: errMsg, Data: resp.Data, Logs: trace.Logs(),
	}
	s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, targetSummary, DecisionForJavaExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Inspected JAR " + targetSummary, Params: params, AuthScope: authScope,
		Result: map[string]any{"status": status, "action": action, "error_code": errCode},
	})
	return env, nil
}

func buildJARInspectLayerArgs(action string, in JavaJARInspectInput, allowedRoots []string) map[string]any {
	layerArgs := map[string]any{"action": []byte(action)}
	ApplyAllowedRootsArg(layerArgs, allowedRoots)
	if in.JarID != "" {
		layerArgs["jar_id"] = []byte(strings.TrimSpace(in.JarID))
	}
	if in.Offset > 0 {
		layerArgs["offset"] = []byte(strconv.Itoa(in.Offset))
	}
	if in.Limit > 0 {
		layerArgs["limit"] = []byte(strconv.Itoa(in.Limit))
	}
	if in.Query != "" {
		layerArgs["query"] = []byte(in.Query)
	}
	if in.IncludeResources {
		layerArgs["include_resources"] = []byte("1")
	}
	if in.ClassName != "" {
		layerArgs["class_name"] = []byte(strings.TrimSpace(in.ClassName))
	}
	if in.ResourceName != "" {
		layerArgs["resource_name"] = []byte(strings.TrimSpace(in.ResourceName))
	}
	return layerArgs
}

func (s *Service) filterListedJARsByAllowedRoots(site *store.Site, keys envelope.DerivedKeys, data map[string]any, allowedRoots []string) {
	rawList, ok := data["jars"].([]any)
	if !ok {
		return
	}
	graph := s.refreshLoadedJarGraphFromList(site, keys, rawList)
	if len(allowedRoots) == 0 {
		return
	}
	filtered := make([]any, 0, len(rawList))
	for _, item := range rawList {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		jid := strings.TrimSpace(ntlv.ScalarString(entry["jar_id"]))
		if jid == "" {
			continue
		}
		if s.checkJarGraphAllowedRoots(site.ID, jid, graph, allowedRoots) == nil {
			filtered = append(filtered, item)
		}
	}
	data["jars"] = filtered
	data["count"] = strconv.Itoa(len(filtered))
}

func (s *Service) InvokeJavaJAR(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaJARInvokeInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "invoke"
	}
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultSnippetTimeoutMS
	}
	if timeoutMS > javaexec.MaxSnippetTimeoutMS {
		timeoutMS = javaexec.MaxSnippetTimeoutMS
	}
	actName := "java.code_exec.jar_invoke"
	if actor.Type == "mcp" {
		actName = "mcp.invoke_java_jar"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	reqSummary := map[string]any{"action": action, "jar_id": in.JarID, "class_name": in.ClassName, "method": in.Method}
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR invoke rejected", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	if cerr := s.CheckCachedDiskJarAllowedRoots(siteID, strings.TrimSpace(in.JarID), allowedRoots); cerr != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, strings.TrimSpace(in.JarID), "deny", "path_not_allowed", &store.ActivityDetails{
			Summary: "JAR invoke denied outside allowed_roots", TargetPath: strings.TrimSpace(in.JarID),
			Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(cerr), HighRisk: true,
		})
		return nil, cerr
	}
	trace := hostdeps.NewPluginRunTrace()
	layerArgs := map[string]any{
		"action":     []byte(action),
		"jar_id":     []byte(strings.TrimSpace(in.JarID)),
		"timeout_ms": []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	ApplyAllowedRootsArg(layerArgs, allowedRoots)
	if in.ClassName != "" {
		layerArgs["class_name"] = []byte(strings.TrimSpace(in.ClassName))
	}
	if in.Method != "" {
		layerArgs["method"] = []byte(strings.TrimSpace(in.Method))
	}
	if len(in.InvokeArgs) > 0 {
		layerArgs["invoke_args"] = append([]string(nil), in.InvokeArgs...)
	} else if in.Args != "" {
		layerArgs["args"] = []byte(in.Args)
	}

	call, err := s.h.NewRemotePluginClient(ctx, siteID, max(s.h.FileTimeout(), time.Duration(timeoutMS)*time.Millisecond+8*time.Second))
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.JarID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR invoke denied", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	defer call.Cancel()
	if strings.TrimSpace(in.JarID) != "" && len(allowedRoots) > 0 && !s.IsKnownAllowedJarHandle(call.Site.ID, strings.TrimSpace(in.JarID), allowedRoots) {
		if _, herr := s.LookupParentJarSHAFromHost(call.Ctx, call.Site, call.Keys, call.Sess, strings.TrimSpace(in.JarID), allowedRoots); herr != nil {
			code := s.h.ErrorCodeOf(herr)
			s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, strings.TrimSpace(in.JarID), DecisionForJavaExecCode(code), code, &store.ActivityDetails{
				Summary: "JAR invoke denied or handle validation failed", TargetPath: strings.TrimSpace(in.JarID),
				Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(herr), HighRisk: true,
			})
			return nil, herr
		}
	}
	trace.Add("dispatch", "info", "Invoking JAR entry", reqSummary)
	started := time.Now()
	resp, err := s.InvokeJavaExecHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, timeoutMS+4000)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, in.JarID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR invoke RPC failed", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "invocation_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: hostdeps.FirstNonEmpty(errMsg, "path outside allowed_roots")}
			target := hostdeps.FirstNonEmpty(m["class_name"], in.ClassName, in.JarID)
			s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, target, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "JAR invoke denied outside allowed_roots", TargetPath: target,
				Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(pErr), HighRisk: true,
			})
			return nil, pErr
		}
		trace.Add("response", "error", "JAR invocation failed", map[string]any{"error_code": errCode, "error_message": errMsg})
	} else {
		trace.Add("response", "success", "JAR invocation completed", map[string]any{"result_type": m["result_type"]})
	}
	target := hostdeps.FirstNonEmpty(m["class_name"], in.ClassName, in.JarID)
	if m["method"] != "" {
		target += "#" + m["method"]
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelJAR, Action: action, Source: ActorSource(actor, "invoke_java_jar"),
		PluginID: javaexec.JARPluginID, LayerID: javaexec.JARHostLayerID, PluginVer: javaexec.JARPluginVer,
		RunID: trace.RunID, HostID: m["host_id"], Status: status, TargetSummary: target,
		CacheHit:   m["layer_cache_hit"] == "1",
		DurationMS: time.Since(started).Milliseconds(),
		Truncated:  m["truncated"] == "1" || m["stack_truncated"] == "1" || m["stdout_truncated"] == "1" || m["stderr_truncated"] == "1",
		ErrorCode:  errCode, ErrorMessage: errMsg, Data: resp.Data, Logs: trace.Logs(),
	}
	s.PersistJavaExecHistory(call.Site.ID, env, reqSummary)
	s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, target, DecisionForJavaExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Invoked JAR " + target, Params: reqSummary, AuthScope: authScope,
		Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func (s *Service) UnloadJavaJAR(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaJARUnloadInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.jar_unload"
	if actor.Type == "mcp" {
		actName = "mcp.unload_java_jar"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	jarID := strings.TrimSpace(in.JarID)
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, jarID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR unload rejected", Params: map[string]any{"jar_id": jarID, "force": in.Force},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	trace := hostdeps.NewPluginRunTrace()
	if jarID == "" {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "jar_id is required"}
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	if cerr := s.CheckCachedDiskJarAllowedRoots(siteID, jarID, allowedRoots); cerr != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, jarID, "deny", "path_not_allowed", &store.ActivityDetails{
			Summary: "JAR unload denied outside allowed_roots", TargetPath: jarID,
			Params: map[string]any{"jar_id": jarID, "force": in.Force}, AuthScope: authScope,
			Result: s.h.ErrorResultDetails(cerr), HighRisk: true,
		})
		return nil, cerr
	}
	call, err := s.h.NewRemotePluginClient(ctx, siteID, s.h.PingTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, jarID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR unload denied", Params: map[string]any{"jar_id": jarID, "force": in.Force},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	defer call.Cancel()
	if len(allowedRoots) > 0 && !s.IsKnownAllowedJarHandle(call.Site.ID, jarID, allowedRoots) {
		if _, herr := s.LookupParentJarSHAFromHost(call.Ctx, call.Site, call.Keys, call.Sess, jarID, allowedRoots); herr != nil {
			code := s.h.ErrorCodeOf(herr)
			s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, jarID, DecisionForJavaExecCode(code), code, &store.ActivityDetails{
				Summary: "JAR unload denied or handle validation failed", TargetPath: jarID,
				Params: map[string]any{"jar_id": jarID, "force": in.Force}, AuthScope: authScope,
				Result: s.h.ErrorResultDetails(herr), HighRisk: true,
			})
			return nil, herr
		}
	}
	started := time.Now()
	unloadArgs := map[string]any{"action": []byte("unload"), "jar_id": []byte(jarID), "force": []byte(BoolFlag(in.Force))}
	ApplyAllowedRootsArg(unloadArgs, allowedRoots)
	resp, err := s.InvokeJavaExecHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, javaexec.JARHostLayerID, javaexec.JARPluginVer, unloadArgs, 15000)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, jarID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JAR unload RPC failed", Params: map[string]any{"jar_id": jarID, "force": in.Force},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "unload_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: hostdeps.FirstNonEmpty(errMsg, "path outside allowed_roots")}
			s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, jarID, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "JAR unload denied outside allowed_roots", TargetPath: jarID,
				Params: map[string]any{"jar_id": jarID, "force": in.Force}, AuthScope: authScope,
				Result: s.h.ErrorResultDetails(pErr), HighRisk: true,
			})
			return nil, pErr
		}
	} else {
		s.ForgetLoadedJarBytes(call.Site.ID, jarID)
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelJAR, Action: "unload", Source: ActorSource(actor, "unload_java_jar"),
		PluginID: javaexec.JARPluginID, LayerID: javaexec.JARHostLayerID, PluginVer: javaexec.JARPluginVer,
		RunID: trace.RunID, HostID: m["host_id"], Status: status, TargetSummary: jarID,
		DurationMS: time.Since(started).Milliseconds(), ErrorCode: errCode, ErrorMessage: errMsg,
		Data: resp.Data, Logs: trace.Logs(),
	}
	s.PersistJavaExecHistory(call.Site.ID, env, map[string]any{"jar_id": jarID, "force": in.Force})
	s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, jarID, DecisionForJavaExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Unloaded JAR " + jarID, Params: map[string]any{"jar_id": jarID, "force": in.Force}, AuthScope: authScope,
		Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}
