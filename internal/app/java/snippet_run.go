package java

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/store"
)

type snippetRunCtx struct {
	svc        *Service
	ctx        context.Context
	actor      hostdeps.Actor
	source     string
	actName    string
	skipAudit  bool
	authScope  *store.ActivityAuthScope
	call       *hostdeps.RemotePluginCall
	reqSummary map[string]any
	trace      *hostdeps.PluginRunTrace
}

func (rc *snippetRunCtx) logActivity(targetSiteID, targetPath, decision, resultCode string, details *store.ActivityDetails) {
	if rc.skipAudit {
		return
	}
	rc.svc.h.LogActivityWithDetails(rc.ctx, rc.actor, rc.actName, targetSiteID, targetPath, decision, resultCode, details)
}

func (rc *snippetRunCtx) recordError(targetSummary string, durationMS int64, errCode, errMsg string, data JavaSnippetRunData, summary string, result map[string]any) (*JavaExecEnvelope, error) {
	if result == nil {
		result = map[string]any{"error_code": errCode, "error_message": errMsg}
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelSnippet, Action: "run", Source: rc.source,
		PluginID: javaexec.SnippetPluginID, LayerID: assets.PluginIDJavaCodeExecSnippetRunner,
		PluginVer: javaexec.SnippetPluginVer, RunID: rc.trace.RunID, Status: "error",
		TargetSummary: targetSummary, DurationMS: durationMS, ErrorCode: errCode, ErrorMessage: errMsg,
		Data: data, Logs: rc.trace.Logs(),
	}
	rc.svc.PersistJavaExecHistory(rc.call.Site.ID, env, rc.reqSummary)
	rc.logActivity(rc.call.Site.ID, targetSummary, "allow", errCode, &store.ActivityDetails{
		Summary: summary, Params: rc.reqSummary, AuthScope: rc.authScope, Result: result, HighRisk: true,
	})
	return env, nil
}

func (s *Service) RunJavaSnippet(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaSnippetRunInput) (*JavaExecEnvelope, error) {
	source, actName := "java_exec", "java.code_exec.snippet.run"
	if actor.Type == "mcp" {
		source, actName = "run_java_snippet", "mcp.run_java_snippet"
	}
	if customSource := strings.TrimSpace(in.HistorySource); customSource != "" {
		source = customSource
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		if !in.SkipActivityAudit {
			s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.ClassName, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
				Summary: "Java snippet execution rejected", Params: map[string]any{"template": in.Template, "class_name": in.ClassName},
				AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
			})
		}
		return nil, err
	}
	resolvedTpl, err := resolveSnippetTemplate(in.Template, in.Mode)
	if err != nil {
		return nil, err
	}
	in.Template = resolvedTpl
	parent, err := javaexec.NormalizeParentSpec(in.Parent)
	if err != nil {
		return nil, err
	}
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultSnippetTimeoutMS
	}
	if timeoutMS > javaexec.MaxSnippetTimeoutMS {
		timeoutMS = javaexec.MaxSnippetTimeoutMS
	}
	reqSummary := buildSnippetRunReqSummary(in, parent, timeoutMS)
	trace := hostdeps.NewPluginRunTrace()
	trace.Add("prepare", "info", "Preparing Java snippet compile & run", map[string]any{
		"template": in.Template, "parent": parent.Kind, "target_release": in.TargetRelease, "timeout_ms": timeoutMS,
	})

	callTimeout := max(s.h.FileTimeout(), time.Duration(timeoutMS)*time.Millisecond+12*time.Second)
	call, err := s.h.NewRemotePluginClient(ctx, siteID, callTimeout)
	if err != nil {
		if !in.SkipActivityAudit {
			s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.ClassName, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
				Summary: "Java snippet execution denied or failed", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
			})
		}
		return nil, err
	}
	defer call.Cancel()

	rc := &snippetRunCtx{
		svc: s, ctx: ctx, actor: actor, source: source, actName: actName,
		skipAudit: in.SkipActivityAudit, authScope: authScope, call: call, reqSummary: reqSummary, trace: trace,
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	targetRelease := s.resolveRunTargetRelease(call, in.TargetRelease, allowedRoots)

	cpJars, expectedSHAs, hasExpectedSHA, errEnv, err := rc.resolveRunClasspath(in.ClasspathJarB64, parent, allowedRoots)
	if errEnv != nil || err != nil {
		return errEnv, err
	}

	autoStub := in.AutoStub == nil || *in.AutoStub
	compileData, compiledClasses, compileErr := s.compileSnippetWithAutoStub(
		call.Ctx, call.Site, parent, autoStub,
		in.Template, in.Imports, in.Body, in.Source, in.SourceName, in.ClassName,
		targetRelease, s.inferSiteJakarta(call.Site), cpJars, trace, call,
	)
	if compileErr != nil && compileData == nil {
		return nil, compileErr
	}
	if compileErr != nil {
		return rc.recordError(
			compileData.PrimaryClass, compileData.CompileMS, s.h.ErrorCodeOf(compileErr), JavaExecErrorMessage(compileErr),
			JavaSnippetRunData{Compile: *compileData, ClassName: compileData.PrimaryClass, ParentKind: parent.Kind},
			"Java snippet compilation failed", nil,
		)
	}

	execArgs, extraUploadID, reqMethod, errEnv, err := rc.buildSnippetExecArgs(in, parent, compileData, compiledClasses, timeoutMS, allowedRoots, expectedSHAs, hasExpectedSHA)
	if errEnv != nil || err != nil {
		return errEnv, err
	}
	trace.Add("artifact", "info", "Prepared compiled classes for in-memory execution", map[string]any{
		"layer_id": assets.PluginIDJavaCodeExecSnippetRunner, "artifact_id": compileData.ArtifactID,
		"primary_class": compileData.PrimaryClass, "class_count": len(compiledClasses), "total_bytes": compileData.TotalBytes,
	})
	trace.Add("dispatch", "info", "Executing compiled snippet on daemon worker thread", map[string]any{
		"main_class": compileData.PrimaryClass, "method": reqMethod, "parent_kind": parent.Kind, "timeout_ms": timeoutMS,
	})

	started := time.Now()
	resp, err := s.InvokeJavaExecHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, assets.PluginIDJavaCodeExecSnippetRunner, javaexec.SnippetPluginVer, execArgs, timeoutMS+4000)
	execMS := time.Since(started).Milliseconds()
	if err != nil {
		if extraUploadID != "" {
			s.AbortHostUpload(call.Ctx, call.Site, call.Keys, call.Sess, extraUploadID)
		}
		trace.Add("error", "error", "Snippet runner RPC failed", map[string]any{"error_code": s.h.ErrorCodeOf(err), "error_message": err.Error()})
		rc.logActivity(call.Site.ID, compileData.PrimaryClass, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Java snippet execution failed", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	return rc.finalizeSnippetRunResponse(compileData, parent.Kind, resp, execMS)
}

func buildSnippetRunReqSummary(in JavaSnippetRunInput, parent javaexec.ParentSpec, timeoutMS uint32) map[string]any {
	reqSummary := map[string]any{
		"template": in.Template, "source_name": in.SourceName, "class_name": in.ClassName,
		"imports": in.Imports, "body": in.Body, "source": in.Source,
		"method": in.Method, "args": in.Args, "params": in.Params, "parent": parent,
		"object_handle": strings.TrimSpace(in.ObjectHandle), "target_release": in.TargetRelease, "timeout_ms": timeoutMS,
	}
	if pluginID := strings.TrimSpace(in.ScriptPluginID); pluginID != "" {
		reqSummary["plugin_id"] = pluginID
	}
	if pluginName := strings.TrimSpace(in.ScriptPluginName); pluginName != "" {
		reqSummary["plugin_name"] = pluginName
	}
	return reqSummary
}

func (s *Service) resolveRunTargetRelease(call *hostdeps.RemotePluginCall, requested int, allowedRoots []string) int {
	targetRelease := requested
	autoRelease := targetRelease <= 0
	if autoRelease {
		targetRelease = s.inferSiteDefaultTargetRelease(call.Site)
	}
	hostTrack, runtimeVersion := "", ""
	if call.Site.Capabilities != nil {
		hostTrack = call.Site.Capabilities.Capabilities.HostTrack
		runtimeVersion = strings.TrimSpace(call.Site.Capabilities.Runtime.Version)
	}
	needReleaseProbe := autoRelease && runtimeVersion == ""
	needJakartaProbe := s.h.CachedSiteProbedJakarta(call.Site.ID) == nil && !strings.Contains(strings.ToLower(hostTrack), "jakarta")
	if needReleaseProbe || needJakartaProbe {
		probeArgs := map[string]any{"action": []byte("probe")}
		ApplyAllowedRootsArg(probeArgs, allowedRoots)
		if probeResp, perr := s.InvokeJavaExecHost(call.Ctx, call.Site, call.Keys, call.Sess, probeArgs, 8000); perr == nil && probeResp != nil && probeResp.OK {
			probeMap := NTLVStringMap(probeResp.Data)
			if probeMap["ok"] != "0" {
				s.rememberSiteProbedJakarta(call.Site.ID, probeMap)
				if autoRelease {
					if cm, convErr := strconv.Atoi(probeMap["class_major"]); convErr == nil && cm > 0 {
						targetRelease = javaexec.RecommendedTargetRelease(cm)
					}
				}
			}
		}
	}
	return targetRelease
}

func (rc *snippetRunCtx) resolveRunClasspath(classpathJarB64 string, parent javaexec.ParentSpec, allowedRoots []string) ([]string, []string, bool, *JavaExecEnvelope, error) {
	var cpJars []string
	totalCPBytes := 0
	if strings.TrimSpace(classpathJarB64) != "" {
		rawCP, _, derr := javaexec.DecodeClassBytes(classpathJarB64, "", javaexec.MaxJARMemoryBytes)
		if derr != nil {
			return nil, nil, false, nil, derr
		}
		cpJars = append(cpJars, base64.StdEncoding.EncodeToString(rawCP))
		totalCPBytes += len(rawCP)
	}
	if parent.Kind != "jar" && parent.Kind != "jars" {
		return cpJars, nil, false, nil, nil
	}
	jarIDs := parent.EffectiveJarIDs()
	if len(jarIDs) > javaexec.MaxSnippetClasspathJARs {
		return nil, nil, false, nil, &javaexec.Error{Code: "invalid_argument", Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs)}
	}
	expectedSHAs := make([]string, len(jarIDs))
	hasExpectedSHA := false
	hasExplicitCP := len(cpJars) > 0

	appendJar := func(raw []byte) error {
		if len(raw) == 0 {
			return nil
		}
		if len(cpJars) >= javaexec.MaxSnippetClasspathJARs {
			return &javaexec.Error{Code: "invalid_argument", Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs)}
		}
		if totalCPBytes+len(raw) > javaexec.MaxJARMemoryBytes {
			return &javaexec.Error{Code: "payload_too_large", Message: "combined compile classpath JARs exceed 16 MiB limit"}
		}
		cpJars = append(cpJars, base64.StdEncoding.EncodeToString(raw))
		totalCPBytes += len(raw)
		return nil
	}
	handleParentErr := func(targetJarID string, jerr error) (*JavaExecEnvelope, error) {
		errCode := rc.svc.h.ErrorCodeOf(jerr)
		if errCode == "path_not_allowed" {
			rc.logActivity(rc.call.Site.ID, targetJarID, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "Java snippet parent JAR denied outside allowed_roots", TargetPath: targetJarID,
				Params: rc.reqSummary, AuthScope: rc.authScope, Result: rc.svc.h.ErrorResultDetails(jerr), HighRisk: true,
			})
			return nil, jerr
		}
		if errCode == "jar_digest_mismatch" || errCode == "handle_not_found" {
			return rc.recordError(targetJarID, 0, errCode, JavaExecErrorMessage(jerr), JavaSnippetRunData{ParentKind: parent.Kind}, "Java snippet parent JAR check failed", nil)
		}
		return nil, jerr
	}

	for i, jid := range jarIDs {
		if !hasExplicitCP {
			rawCP, sha, jerr := rc.svc.FetchOrLookupLoadedJarForCompile(rc.call.Ctx, rc.call.Site, rc.call.Keys, rc.call.Sess, jid, allowedRoots)
			if jerr != nil {
				env, err := handleParentErr(jid, jerr)
				return nil, nil, false, env, err
			}
			if err := appendJar(rawCP); err != nil {
				return nil, nil, false, nil, err
			}
			if sha != "" {
				expectedSHAs[i] = sha
				hasExpectedSHA = true
			}
			continue
		}
		if cerr := rc.svc.CheckCachedDiskJarAllowedRoots(rc.call.Site.ID, jid, allowedRoots); cerr != nil {
			env, err := handleParentErr(jid, cerr)
			return nil, nil, false, env, err
		}
		rawParent, cachedSHA := rc.svc.h.LookupLoadedJarBytes(rc.call.Site.ID, jid)
		if cachedSHA == "" {
			cachedSHA = rc.svc.h.LookupLoadedJarSHA(rc.call.Site.ID, jid)
		}
		if cachedSHA == "" || (len(allowedRoots) > 0 && !rc.svc.IsKnownAllowedJarHandle(rc.call.Site.ID, jid, allowedRoots)) {
			hostSHA, herr := rc.svc.LookupParentJarSHAFromHost(rc.call.Ctx, rc.call.Site, rc.call.Keys, rc.call.Sess, jid, allowedRoots)
			if herr != nil {
				env, err := handleParentErr(jid, herr)
				return nil, nil, false, env, err
			}
			cachedSHA = hostSHA
		}
		if err := appendJar(rawParent); err != nil {
			return nil, nil, false, nil, err
		}
		if cachedSHA != "" {
			expectedSHAs[i] = cachedSHA
			hasExpectedSHA = true
		}
	}
	return cpJars, expectedSHAs, hasExpectedSHA, nil, nil
}

func (rc *snippetRunCtx) buildSnippetExecArgs(
	in JavaSnippetRunInput,
	parent javaexec.ParentSpec,
	compileData *JavaSnippetCompileData,
	compiledClasses []javagen.SnippetCompiledClass,
	timeoutMS uint32,
	allowedRoots []string,
	expectedSHAs []string,
	hasExpectedSHA bool,
) (map[string]any, string, string, *JavaExecEnvelope, error) {
	reqMethod := strings.TrimSpace(in.Method)
	if reqMethod == "" {
		reqMethod = "auto"
	}
	execArgs := map[string]any{
		"action": []byte("run_snippet"), "main_class": []byte(compileData.PrimaryClass),
		"mode": []byte(compileData.Template), "method": []byte(reqMethod),
		"parent_kind": []byte(parent.Kind), "timeout_ms": []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	if objectHandle := strings.TrimSpace(in.ObjectHandle); objectHandle != "" {
		execArgs["object_handle"] = []byte(objectHandle)
	}
	if in.DisallowDefaultToString {
		execArgs["allow_default_to_string"] = []byte("0")
	} else if in.AllowDefaultToString {
		execArgs["allow_default_to_string"] = []byte("1")
	}
	ApplyAllowedRootsArg(execArgs, allowedRoots)
	switch parent.Kind {
	case "jar", "jars":
		if wireRef := parent.WireJarRef(); wireRef != "" {
			execArgs["parent_jar_id"] = []byte(wireRef)
		}
		if hasExpectedSHA {
			execArgs["expected_parent_jar_sha256"] = []byte(strings.Join(expectedSHAs, ","))
		}
	case "loader":
		execArgs["parent_loader_id"] = []byte(parent.LoaderID)
	}

	packedEntries := make([]javaexec.PackedClassEntry, 0, len(compiledClasses))
	for _, cls := range compiledClasses {
		rawBytes, decErr := base64.StdEncoding.DecodeString(cls.ClassBytesB64)
		if decErr != nil {
			return nil, "", "", nil, fmt.Errorf("decode compiled class %s: %w", cls.ClassName, decErr)
		}
		packedEntries = append(packedEntries, javaexec.PackedClassEntry{ClassName: cls.ClassName, Bytes: rawBytes})
	}
	var extraUploadID string
	if len(packedEntries) == 1 && len(packedEntries[0].Bytes) <= javaexec.MaxSnippetInlinePackBytes {
		execArgs["class_count"] = []byte("1")
		execArgs["class_name_0"] = []byte(packedEntries[0].ClassName)
		execArgs["class_bytes_0"] = packedEntries[0].Bytes
	} else {
		packBytes, packErr := javaexec.PackCompiledClasses(packedEntries)
		if packErr != nil {
			return nil, "", "", nil, packErr
		}
		if len(packBytes) > javaexec.MaxSnippetPackTotalBytes {
			errCode := "artifact_too_large"
			errMsg := fmt.Sprintf("compiled classes pack (%d bytes) exceeds 2 MiB direct-run limit; mount artifact %s as an in-memory JAR instead", len(packBytes), compileData.ArtifactID)
			rc.trace.Add("artifact", "error", errMsg, map[string]any{"artifact_id": compileData.ArtifactID, "pack_bytes": len(packBytes), "class_count": len(packedEntries)})
			env, err := rc.recordError(compileData.PrimaryClass, compileData.CompileMS, errCode, errMsg,
				JavaSnippetRunData{Compile: *compileData, ClassName: compileData.PrimaryClass, ParentKind: parent.Kind},
				"Compiled snippet pack exceeds 2 MiB direct-run limit",
				map[string]any{"error_code": errCode, "error_message": errMsg, "pack_bytes": len(packBytes)},
			)
			return nil, "", "", env, err
		}
		if len(packBytes) <= javaexec.MaxSnippetInlinePackBytes {
			execArgs["extra_classes_pack"] = packBytes
		} else {
			uid, uerr := rc.svc.UploadChunkedToHost(rc.call.Ctx, rc.call.Site, rc.call.Keys, rc.call.Sess, "classes_pack", packBytes, timeoutMS)
			if uerr != nil {
				errCode, errMsg := rc.svc.h.ErrorCodeOf(uerr), JavaExecErrorMessage(uerr)
				rc.trace.Add("artifact", "error", "Chunked classes_pack upload failed", map[string]any{"error_code": errCode, "error_message": errMsg, "pack_bytes": len(packBytes)})
				env, err := rc.recordError(compileData.PrimaryClass, compileData.CompileMS, errCode, errMsg,
					JavaSnippetRunData{Compile: *compileData, ClassName: compileData.PrimaryClass, ParentKind: parent.Kind},
					"Java snippet chunked classes_pack upload failed", rc.svc.h.ErrorResultDetails(uerr),
				)
				return nil, "", "", env, err
			}
			extraUploadID = uid
			execArgs["extra_classes_upload_id"] = []byte(uid)
			rc.trace.Add("artifact", "info", "Uploaded compiled classes pack to host in chunks", map[string]any{"upload_id": uid, "pack_bytes": len(packBytes), "class_count": len(packedEntries)})
		}
	}
	if len(in.Args) > 0 {
		execArgs["snippet_args"] = []byte(strings.Join(in.Args, "\n"))
	}
	if len(in.Params) > 0 {
		pm := make(map[string]any, len(in.Params))
		for k, v := range in.Params {
			pm[k] = []byte(v)
		}
		execArgs["snippet_params"] = pm
	}
	return execArgs, extraUploadID, reqMethod, nil, nil
}

func (rc *snippetRunCtx) finalizeSnippetRunResponse(compileData *JavaSnippetCompileData, parentKind string, resp *session.PluginExecResponse, execMS int64) (*JavaExecEnvelope, error) {
	m := NTLVStringMap(resp.Data)
	classMajor, _ := strconv.Atoi(m["class_major"])
	targetMajor, _ := strconv.Atoi(m["target_class_major"])
	resultTotalBytes, _ := strconv.Atoi(m["result_total_bytes"])
	remoteDurMS, _ := strconv.ParseInt(m["duration_ms"], 10, 64)
	if remoteDurMS <= 0 {
		remoteDurMS = max(resp.DurationMS, execMS)
	}
	runData := JavaSnippetRunData{
		Compile: *compileData, ClassName: hostdeps.FirstNonEmpty(m["class_name"], compileData.PrimaryClass),
		Method: m["method"], MethodSignature: m["method_signature"],
		ParentKind:         hostdeps.FirstNonEmpty(m["parent_kind"], parentKind),
		ObjectHandleStatus: m["object_handle_status"], ClassMajor: classMajor, TargetClassMajor: targetMajor,
		TimedOut: m["timed_out"] == "1", Result: m["result"], BufferedOutput: m["buffered_output"],
		Stdout: m["stdout"], Stderr: m["stderr"],
		StdoutTruncated: m["stdout_truncated"] == "1", StderrTruncated: m["stderr_truncated"] == "1",
		ResultType: m["result_type"], ResultTotalBytes: resultTotalBytes, Truncated: m["truncated"] == "1",
		ExceptionClass: m["exception_class"], ExceptionMessage: m["exception_message"],
		StackTrace: m["stack_trace"], StackTruncated: m["stack_truncated"] == "1", ExecMS: remoteDurMS,
	}
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "invocation_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: hostdeps.FirstNonEmpty(errMsg, "path outside allowed_roots")}
			rc.logActivity(rc.call.Site.ID, runData.ClassName, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "Java snippet execution denied outside allowed_roots", TargetPath: runData.ClassName,
				Params: rc.reqSummary, AuthScope: rc.authScope, Result: rc.svc.h.ErrorResultDetails(pErr), HighRisk: true,
			})
			return nil, pErr
		}
		rc.trace.Add("response", "error", "Snippet execution returned error", map[string]any{
			"error_code": errCode, "error_message": errMsg, "exception_class": runData.ExceptionClass,
			"timed_out": runData.TimedOut, "exec_ms": remoteDurMS,
		})
	} else {
		rc.trace.Add("response", "success", "Snippet executed on target JVM", map[string]any{
			"result_type": runData.ResultType, "truncated": runData.Truncated, "exec_ms": remoteDurMS,
		})
		rc.trace.Add("complete", "success", "Completed java.snippet run", nil)
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelSnippet, Action: "run", Source: rc.source,
		PluginID: javaexec.SnippetPluginID, LayerID: assets.PluginIDJavaCodeExecSnippetRunner,
		PluginVer: javaexec.SnippetPluginVer, RunID: rc.trace.RunID, HostID: m["host_id"],
		Status: status, TargetSummary: runData.ClassName,
		CacheHit: m["layer_cache_hit"] == "1" || resp.CacheHit, DurationMS: compileData.CompileMS + remoteDurMS,
		Truncated: runData.Truncated || runData.StackTruncated || runData.StdoutTruncated || runData.StderrTruncated,
		ErrorCode: errCode, ErrorMessage: errMsg, Data: runData, Logs: rc.trace.Logs(),
	}
	rc.svc.PersistJavaExecHistory(rc.call.Site.ID, env, rc.reqSummary)
	rc.logActivity(rc.call.Site.ID, runData.ClassName, "allow", hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Ran Java snippet " + runData.ClassName, Params: rc.reqSummary, AuthScope: rc.authScope,
		Result: map[string]any{
			"status": status, "artifact_id": compileData.ArtifactID, "class_count": compileData.ClassCount,
			"timed_out": runData.TimedOut, "exception_class": runData.ExceptionClass,
			"error_code": errCode, "duration_ms": env.DurationMS,
		},
		HighRisk: true,
	})
	return env, nil
}
