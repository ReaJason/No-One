package dotnet

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

func (s *Service) RunDotNetSnippet(ctx context.Context, actor hostdeps.Actor, siteID string, in DotNetSnippetRunInput) (*DotNetExecEnvelope, error) {
	actName := "dotnet.code_exec.snippet"
	if actor.Type == "mcp" {
		actName = "mcp.run_dotnet_snippet"
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	if _, err := s.EnsureSite(ctx, siteID); err != nil {
		s.LogDeny(ctx, actor, actName, siteID, in.ClassName, authScope, ".NET snippet run rejected", err)
		return nil, err
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	args, err := prepareSnippetPluginArgs("run", in.Mode, in.Source, in.Body, in.Imports, in.References, in.IncludeAppReferences, in.ClassName, in.TimeoutMS, allowedRoots)
	if err != nil {
		s.LogDeny(ctx, actor, actName, siteID, in.ClassName, authScope, ".NET snippet run invalid input", err)
		return nil, err
	}
	execTimeout := applySnippetRunArgs(args, in)
	compileTimeout := dotnetexec.ClampSnippetCompileTimeoutMS(in.TimeoutMS)

	trace := hostdeps.NewPluginRunTrace()
	trace.Add("prepare", "info", "Preparing .NET snippet run", map[string]any{
		"mode":               args["mode"],
		"method":             strings.TrimSpace(in.Method),
		"capture_console":    args["capture_console"],
		"compile_timeout_ms": compileTimeout,
		"exec_timeout_ms":    execTimeout,
	})

	totalWait := max(s.host.PingTimeout(), time.Duration(compileTimeout+execTimeout)*time.Millisecond+15*time.Second)
	call, err := s.host.NewRemotePluginClient(ctx, siteID, totalWait)
	if err != nil {
		return nil, err
	}
	defer call.Cancel()
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess

	trace.Add("dispatch", "info", "Dispatching dotnet.snippet run", map[string]any{
		"plugin_id":  dotnetexec.SnippetPluginID,
		"timeout_ms": compileTimeout + execTimeout,
	})
	started := time.Now()
	resp, caps, err := s.InvokePlugin(reqCtx, site, keys, pc, dotnetexec.SnippetPluginID, args, compileTimeout+execTimeout+5000)
	if err != nil {
		return nil, err
	}
	return s.finalizeSnippetRun(ctx, reqCtx, actor, actName, site.ID, pc, caps, authScope, trace, in, args, resp, time.Since(started).Milliseconds()), nil
}

func applySnippetRunArgs(args map[string]any, in DotNetSnippetRunInput) uint32 {
	execTimeout := dotnetexec.ClampSnippetExecTimeoutMS(firstNonZeroUint32(in.ExecTimeoutMS, in.TimeoutMS))
	args["timeout_ms"] = int(execTimeout)
	if strings.TrimSpace(in.Method) != "" {
		args["method"] = strings.TrimSpace(in.Method)
	}
	if len(in.Args) > 0 {
		args["args"] = in.Args
	}
	if len(in.Params) > 0 {
		args["params"] = in.Params
	}
	if in.AllowDefaultToString {
		args["allow_default_to_string"] = true
	}
	switch {
	case in.CaptureConsole != nil:
		args["capture_console"] = *in.CaptureConsole
	case args["mode"] != "body":
		args["capture_console"] = true
	default:
		args["capture_console"] = strings.Contains(in.Body, "Console.") || strings.Contains(in.Source, "Console.")
	}
	return execTimeout
}

func (s *Service) finalizeSnippetRun(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	in DotNetSnippetRunInput,
	args map[string]any,
	resp *session.PluginExecResponse,
	durationMS int64,
) *DotNetExecEnvelope {
	dataMap := resp.Data
	engine := hostdeps.FirstNonEmpty(NTLVString(dataMap, "backend"), s.DefaultCompilerEngine(siteID, caps))

	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !NTLVAnyBool(dataMap["ok"]) {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, NTLVString(dataMap, "error_code"), "invocation_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, NTLVString(dataMap, "error_message"))
	}
	s.updateSnippetCompilerState(reqCtx, siteID, pc, caps, engine, errCode, true)

	runData := s.buildSnippetRunData(siteID, engine, errCode, in, args, dataMap, durationMS)

	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.Add("compile", respLevel, "Compiled C# snippet ("+engine+")", map[string]any{
		"engine":      engine,
		"mode":        runData.Compile.Mode,
		"compile_ms":  runData.Compile.CompileMS,
		"artifact_id": runData.Compile.ArtifactID,
		"diagnostics": len(runData.Compile.Diagnostics),
	})
	trace.Add("response", respLevel, "Received dotnet.snippet run response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"exec_ms":     runData.ExecMS,
		"timed_out":   runData.TimedOut,
		"error_code":  errCode,
	})
	if status == "ok" {
		trace.Add("complete", "success", ".NET snippet execution completed", map[string]any{
			"type_name":   runData.TypeName,
			"method":      runData.Method,
			"duration_ms": durationMS,
		})
	} else {
		trace.Add("error", "error", ".NET snippet execution failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	targetSummary := hostdeps.FirstNonEmpty(runData.TypeName, runData.Compile.Mode, "snippet")
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelSnippet,
		Action:        "run",
		Source:        DotNetExecActorSource(actor, "run_dotnet_snippet"),
		PluginID:      dotnetexec.SnippetPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.RunID,
		HostID:        NTLVString(dataMap, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     runData.Truncated,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          runData,
		Logs:          trace.Logs(),
	}
	s.PersistExecHistory(ctx, siteID, env, map[string]any{
		"mode":   args["mode"],
		"source": args["source"],
		"method": in.Method,
		"args":   in.Args,
		"params": in.Params,
	})
	s.host.LogActivityWithDetails(ctx, actor, actName, siteID, targetSummary, ActivityDecisionForExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Executed .NET C# snippet (" + engine + ")",
		Params:    map[string]any{"mode": args["mode"], "method": in.Method},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
		HighRisk:  true,
	})
	return env
}

func (s *Service) buildSnippetRunData(
	siteID, engine, errCode string,
	in DotNetSnippetRunInput,
	args, dataMap map[string]any,
	durationMS int64,
) DotNetSnippetRunData {
	compileData := DotNetSnippetCompileData{
		Mode:            hostdeps.FirstNonEmpty(NTLVString(dataMap, "mode"), NTLVAnyString(args["mode"])),
		CompilerEngine:  engine,
		AssemblyName:    NTLVString(dataMap, "assembly_name"),
		PrimaryType:     NTLVString(dataMap, "entry_class"),
		SizeBytes:       NTLVAnyInt(dataMap["size_bytes"]),
		SHA256:          NTLVString(dataMap, "sha256"),
		BodyStartLine:   NTLVAnyInt(dataMap["user_line_offset"]) + 1,
		GeneratedSource: NTLVString(dataMap, "generated_source"),
		Diagnostics:     decodeSnippetDiagnostics(dataMap["diagnostics"]),
		CompileMS:       NTLVAnyInt64(dataMap["compile_ms"]),
	}
	asmBytes := extractSnippetAssemblyBytes(dataMap)
	truncated := NTLVAnyBool(dataMap["truncated"])
	if len(asmBytes) > 0 {
		if compileData.SizeBytes == 0 {
			compileData.SizeBytes = len(asmBytes)
		}
		if compileData.SHA256 == "" {
			compileData.SHA256 = dotnetexec.SHA256Hex(asmBytes)
		}
		art := s.CacheArtifact(siteID, compileData.AssemblyName, compileData.PrimaryType, asmBytes)
		compileData.ArtifactID = art.ID
		if len(asmBytes) <= dotNetSnippetMaxInlineAssemblyBytes {
			compileData.AssemblyBytesB64 = base64.StdEncoding.EncodeToString(asmBytes)
		} else {
			truncated = true
		}
	}

	runData := DotNetSnippetRunData{
		Compile:          compileData,
		TypeName:         hostdeps.FirstNonEmpty(NTLVString(dataMap, "type_name"), NTLVString(dataMap, "entry_class")),
		Method:           hostdeps.FirstNonEmpty(NTLVString(dataMap, "method"), in.Method),
		TimedOut:         errCode == "timeout" || NTLVAnyBool(dataMap["timed_out"]),
		Result:           NTLVString(dataMap, "result"),
		ResultType:       NTLVString(dataMap, "result_type"),
		BufferedOutput:   hostdeps.FirstNonEmpty(NTLVString(dataMap, "output"), NTLVString(dataMap, "buffered_output")),
		Stdout:           NTLVString(dataMap, "stdout"),
		Stderr:           NTLVString(dataMap, "stderr"),
		Truncated:        truncated,
		ExceptionType:    hostdeps.FirstNonEmpty(NTLVString(dataMap, "exception_type"), NTLVString(dataMap, "exception_class")),
		ExceptionMessage: NTLVString(dataMap, "exception_message"),
		StackTrace:       NTLVString(dataMap, "stack_trace"),
		ExecMS:           firstNonZeroInt64(NTLVAnyInt64(dataMap["exec_ms"]), durationMS),
	}
	if runData.Compile.AssemblyBytesB64 != "" {
		if encoded, merr := json.Marshal(runData); merr == nil && len(encoded) > dotNetSnippetMaxDataBytes {
			runData.Compile.AssemblyBytesB64 = ""
			runData.Truncated = true
		}
	}
	return runData
}
