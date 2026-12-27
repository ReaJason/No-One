package dotnet

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

func decodeSnippetDiagnostics(raw any) []DotNetSnippetDiagnostic {
	items := NTLVMapSlice(raw)
	out := make([]DotNetSnippetDiagnostic, 0, len(items))
	for _, m := range items {
		out = append(out, DotNetSnippetDiagnostic{
			Severity: strings.ToLower(hostdeps.FirstNonEmpty(NTLVString(m, "severity"), "error")),
			ID:       hostdeps.FirstNonEmpty(NTLVString(m, "id"), NTLVString(m, "code")),
			Line:     NTLVAnyInt(m["line"]),
			UserLine: NTLVAnyInt(m["user_line"]),
			Column:   NTLVAnyInt(m["column"]),
			Message:  NTLVString(m, "message"),
		})
	}
	return out
}

func prepareSnippetPluginArgs(
	action string,
	mode string,
	source string,
	body string,
	imports []string,
	references []string,
	includeAppRefs *bool,
	className string,
	compileTimeoutMS uint32,
	allowedRoots []string,
) (map[string]any, error) {
	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode == "" {
		normMode = "body"
	}
	if normMode != "body" && normMode != "class" {
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported snippet mode %q: must be body or class", mode))
	}

	effectiveSource := source
	if normMode == "body" && strings.TrimSpace(effectiveSource) == "" {
		effectiveSource = body
	}
	if strings.TrimSpace(effectiveSource) == "" {
		return nil, dotnetexec.NewError("invalid_input", "snippet source is required")
	}

	cleanImports, err := dotnetexec.NormalizeImports(imports)
	if err != nil {
		return nil, err
	}

	var cleanRefs []string
	for _, r := range references {
		ref := strings.TrimSpace(r)
		if ref == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(ref), "bnd_") {
			if cerr := dotnetexec.CheckAllowedRoots(ref, allowedRoots); cerr != nil {
				return nil, cerr
			}
		}
		cleanRefs = append(cleanRefs, ref)
	}

	args := map[string]any{
		"action":             action,
		"mode":               normMode,
		"source":             effectiveSource,
		"compile_timeout_ms": int(dotnetexec.ClampSnippetCompileTimeoutMS(compileTimeoutMS)),
	}
	if len(cleanImports) > 0 {
		args["imports"] = cleanImports
	}
	if len(cleanRefs) > 0 {
		args["references"] = cleanRefs
	}
	if includeAppRefs != nil {
		args["include_app_references"] = *includeAppRefs
	}
	if strings.TrimSpace(className) != "" {
		args["entry_class"] = strings.TrimSpace(className)
	}
	ApplyDotNetAllowedRootsArg(args, allowedRoots)
	return args, nil
}

func extractSnippetAssemblyBytes(dataMap map[string]any) []byte {
	if dataMap == nil {
		return nil
	}
	if b, ok := dataMap["assembly_bytes"].([]byte); ok && len(b) > 0 {
		return b
	}
	if b64 := NTLVString(dataMap, "assembly_bytes_b64"); b64 != "" {
		if decoded, derr := base64.StdEncoding.DecodeString(b64); derr == nil && len(decoded) > 0 {
			return decoded
		}
	}
	return nil
}

func (s *Service) updateSnippetCompilerState(reqCtx context.Context, siteID string, pc session.EndpointSession, caps *handshake.EndpointCapabilities, engine, errCode string, pinIfRoslyn bool) {
	if errCode == "roslyn_not_installed" || errCode == "compiler_unavailable" {
		s.mu.Lock()
		rt := s.getOrCreateRuntimeLocked(siteID)
		rt.roslynInstalled = false
		s.mu.Unlock()
	} else if engine == "roslyn" {
		s.mu.Lock()
		rt := s.getOrCreateRuntimeLocked(siteID)
		rt.roslynInstalled = true
		s.mu.Unlock()
		if pinIfRoslyn && caps != nil {
			s.SetPluginPinned(reqCtx, siteID, pc, caps, dotnetexec.SnippetPluginID, true)
		}
	}
}

func (s *Service) CompileDotNetSnippet(ctx context.Context, actor hostdeps.Actor, siteID string, in DotNetSnippetCompileInput) (*DotNetExecEnvelope, error) {
	actName := "dotnet.code_exec.snippet"
	if actor.Type == "mcp" {
		actName = "mcp.compile_dotnet_snippet"
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	if _, err := s.EnsureSite(ctx, siteID); err != nil {
		s.LogDeny(ctx, actor, actName, siteID, in.ClassName, authScope, ".NET snippet compile rejected", err)
		return nil, err
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	args, err := prepareSnippetPluginArgs("compile", in.Mode, in.Source, in.Body, in.Imports, in.References, in.IncludeAppReferences, in.ClassName, in.TimeoutMS, allowedRoots)
	if err != nil {
		s.LogDeny(ctx, actor, actName, siteID, in.ClassName, authScope, ".NET snippet compile invalid input", err)
		return nil, err
	}

	compileTimeout := dotnetexec.ClampSnippetCompileTimeoutMS(in.TimeoutMS)
	trace := hostdeps.NewPluginRunTrace()
	trace.Add("prepare", "info", "Preparing .NET snippet compilation", map[string]any{
		"mode":               args["mode"],
		"compile_timeout_ms": compileTimeout,
		"reference_count":    len(in.References),
	})

	call, err := s.host.NewRemotePluginClient(ctx, siteID, max(s.host.PingTimeout(), time.Duration(compileTimeout)*time.Millisecond+15*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.Cancel()
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess

	trace.Add("dispatch", "info", "Dispatching dotnet.snippet compile", map[string]any{
		"plugin_id":  dotnetexec.SnippetPluginID,
		"timeout_ms": compileTimeout,
	})
	started := time.Now()
	resp, caps, err := s.InvokePlugin(reqCtx, site, keys, pc, dotnetexec.SnippetPluginID, args, compileTimeout+5000)
	if err != nil {
		return nil, err
	}
	return s.finalizeSnippetCompile(ctx, reqCtx, actor, actName, site.ID, pc, caps, authScope, trace, in, args, resp, time.Since(started).Milliseconds()), nil
}

func (s *Service) finalizeSnippetCompile(
	ctx, reqCtx context.Context,
	actor hostdeps.Actor,
	actName, siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	authScope *store.ActivityAuthScope,
	trace *hostdeps.PluginRunTrace,
	in DotNetSnippetCompileInput,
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
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, NTLVString(dataMap, "error_code"), "compile_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, NTLVString(dataMap, "error_message"))
	}
	s.updateSnippetCompilerState(reqCtx, siteID, pc, caps, engine, errCode, status == "ok")

	asmBytes := extractSnippetAssemblyBytes(dataMap)
	truncated := NTLVAnyBool(dataMap["truncated"])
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
		CompileMS:       firstNonZeroInt64(NTLVAnyInt64(dataMap["compile_ms"]), durationMS),
	}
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
			if encoded, merr := json.Marshal(compileData); merr == nil && len(encoded) > dotNetSnippetMaxDataBytes {
				compileData.AssemblyBytesB64 = ""
				truncated = true
			}
		} else {
			truncated = true
		}
	}

	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.Add("response", respLevel, "Received dotnet.snippet compile response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	trace.Add("compile", respLevel, "Compiled C# snippet ("+engine+")", map[string]any{
		"engine":      engine,
		"mode":        compileData.Mode,
		"compile_ms":  compileData.CompileMS,
		"size_bytes":  compileData.SizeBytes,
		"artifact_id": compileData.ArtifactID,
		"diagnostics": len(compileData.Diagnostics),
		"truncated":   truncated,
	})
	if status == "ok" {
		trace.Add("complete", "success", ".NET snippet compilation completed", map[string]any{
			"artifact_id": compileData.ArtifactID,
			"duration_ms": durationMS,
		})
	} else {
		trace.Add("error", "error", ".NET snippet compilation failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	targetSummary := hostdeps.FirstNonEmpty(compileData.PrimaryType, compileData.Mode, "snippet")
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelSnippet,
		Action:        "compile",
		Source:        DotNetExecActorSource(actor, "compile_dotnet_snippet"),
		PluginID:      dotnetexec.SnippetPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.RunID,
		HostID:        NTLVString(dataMap, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     truncated,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          compileData,
		Logs:          trace.Logs(),
	}
	s.PersistExecHistory(ctx, siteID, env, map[string]any{
		"mode":   args["mode"],
		"source": args["source"],
	})
	s.host.LogActivityWithDetails(ctx, actor, actName, siteID, targetSummary, ActivityDecisionForExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Compiled .NET C# snippet (" + engine + ")",
		Params:    map[string]any{"mode": args["mode"], "class_name": in.ClassName},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "artifact_id": compileData.ArtifactID, "error_code": errCode},
	})
	return env
}
