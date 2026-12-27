package java

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/store"
)

func (s *Service) CompileJavaSnippet(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaSnippetCompileInput) (*JavaExecEnvelope, error) {
	source, actName := "java_exec", "java.code_exec.snippet.compile"
	if actor.Type == "mcp" {
		source, actName = "run_java_snippet", "mcp.run_java_snippet"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	site, err := s.RequireJavaSite(ctx, siteID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, in.ClassName, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java snippet compilation rejected",
			Params:    map[string]any{"template": in.Template, "target_release": in.TargetRelease, "compile_only": true},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
		return nil, err
	}
	resolvedTpl, err := resolveSnippetTemplate(in.Template, in.Mode)
	if err != nil {
		return nil, err
	}
	in.Template = resolvedTpl
	targetRelease := in.TargetRelease
	autoRelease := targetRelease <= 0
	if autoRelease {
		targetRelease = s.inferSiteDefaultTargetRelease(site)
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	targetRelease = s.maybeQuickProbeForCompile(ctx, site, autoRelease, targetRelease, allowedRoots)

	parentSpec, parentJarIDs, err := normalizeCompileParent(in)
	if err != nil {
		return nil, err
	}
	trace := hostdeps.NewPluginRunTrace()
	cpJars, err := s.resolveCompileSnippetClasspath(ctx, actor, actName, authScope, site.ID, in.ClasspathJarB64, parentJarIDs, allowedRoots)
	if err != nil {
		return nil, err
	}
	autoStub := in.AutoStub == nil || *in.AutoStub
	compileData, _, compileErr := s.compileSnippetWithAutoStub(
		ctx, site, parentSpec, autoStub,
		in.Template, in.Imports, in.Body, in.Source, in.SourceName, in.ClassName,
		targetRelease, s.inferSiteJakarta(site), cpJars, trace, nil,
	)
	if compileErr != nil && compileData == nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, in.ClassName, "allow", s.h.ErrorCodeOf(compileErr), &store.ActivityDetails{
			Summary: "Java snippet compilation failed",
			Params:  map[string]any{"template": in.Template, "target_release": targetRelease, "compile_only": true},
			Result:  s.h.ErrorResultDetails(compileErr),
		})
		return nil, compileErr
	}
	status, errCode, errMsg := "ok", "", ""
	if compileErr != nil {
		status = "error"
		errCode = s.h.ErrorCodeOf(compileErr)
		if je, ok := errors.AsType[*javaexec.Error](compileErr); ok {
			errMsg = je.Message
		} else {
			errMsg = compileErr.Error()
		}
	} else {
		trace.Add("complete", "success", "Compilation finished without running on target", nil)
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelSnippet, Action: "compile", Source: source,
		PluginID: javaexec.SnippetPluginID, PluginVer: javaexec.SnippetPluginVer,
		RunID: trace.RunID, Status: status, TargetSummary: compileData.PrimaryClass,
		DurationMS: compileData.CompileMS, ErrorCode: errCode, ErrorMessage: errMsg,
		Data: compileData, Logs: trace.Logs(),
	}
	s.PersistJavaExecHistory(site.ID, env, map[string]any{
		"template": compileData.Template, "target_release": compileData.TargetRelease,
		"source_name": in.SourceName, "class_name": in.ClassName,
		"imports": in.Imports, "body": in.Body, "source": in.Source,
	})
	s.h.LogActivityWithDetails(ctx, actor, actName, site.ID, compileData.PrimaryClass, "allow", hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Compiled Java snippet (" + compileData.Template + ")",
		Params:  map[string]any{"template": compileData.Template, "target_release": compileData.TargetRelease, "compile_only": true},
		Result:  map[string]any{"status": status, "class_count": compileData.ClassCount, "artifact_id": compileData.ArtifactID, "error_code": errCode},
	})
	return env, nil
}

func (s *Service) maybeQuickProbeForCompile(ctx context.Context, site *store.Site, autoRelease bool, targetRelease int, allowedRoots []string) int {
	needProbe := s.h.CachedSiteProbedJakarta(site.ID) == nil &&
		strings.TrimSpace(site.Endpoint) != "" &&
		(site.Capabilities == nil ||
			(!strings.Contains(strings.ToLower(site.Capabilities.Capabilities.HostTrack), "jakarta") &&
				(site.Capabilities.Capabilities.RuntimeFlags&132) == 0))
	if !needProbe {
		return targetRelease
	}
	probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Second)
	defer probeCancel()
	if call, cerr := s.h.NewRemotePluginClient(probeCtx, site.ID, 2*time.Second); cerr == nil {
		probeArgs := map[string]any{"action": []byte("probe")}
		ApplyAllowedRootsArg(probeArgs, allowedRoots)
		if probeResp, perr := s.InvokeJavaExecHost(call.Ctx, call.Site, call.Keys, call.Sess, probeArgs, 2000); perr == nil && probeResp != nil && probeResp.OK {
			probeMap := NTLVStringMap(probeResp.Data)
			if probeMap["ok"] != "0" {
				s.rememberSiteProbedJakarta(site.ID, probeMap)
				if autoRelease {
					if cm, convErr := strconv.Atoi(probeMap["class_major"]); convErr == nil && cm > 0 {
						targetRelease = javaexec.RecommendedTargetRelease(cm)
					}
				}
			}
		}
		call.Cancel()
	}
	return targetRelease
}

func normalizeCompileParent(in JavaSnippetCompileInput) (javaexec.ParentSpec, []string, error) {
	if in.Parent == nil {
		return javaexec.ParentSpec{Kind: "tccl"}, javaexec.SplitJarIDRefs(in.ParentJarID, in.ParentJarIDs), nil
	}
	parentCopy := *in.Parent
	kind := strings.ToLower(strings.TrimSpace(parentCopy.Kind))
	if (kind == "jar" || kind == "jars") && len(parentCopy.EffectiveJarIDs()) == 0 {
		if merged := javaexec.SplitJarIDRefs(in.ParentJarID, in.ParentJarIDs); len(merged) > 0 {
			parentCopy.JarIDs = merged
		}
	}
	normParent, perr := javaexec.NormalizeParentSpec(&parentCopy)
	if perr != nil {
		return javaexec.ParentSpec{}, nil, perr
	}
	var parentJarIDs []string
	if normParent.Kind == "jar" || normParent.Kind == "jars" {
		parentJarIDs = normParent.EffectiveJarIDs()
	}
	return normParent, parentJarIDs, nil
}

func (s *Service) resolveCompileSnippetClasspath(
	ctx context.Context,
	actor hostdeps.Actor,
	actName string,
	authScope *store.ActivityAuthScope,
	siteID string,
	classpathJarB64 string,
	parentJarIDs []string,
	allowedRoots []string,
) ([]string, error) {
	var cpJars []string
	totalCPBytes := 0
	if strings.TrimSpace(classpathJarB64) != "" {
		rawCP, _, derr := javaexec.DecodeClassBytes(classpathJarB64, "", javaexec.MaxJARMemoryBytes)
		if derr != nil {
			return nil, derr
		}
		cpJars = append(cpJars, base64.StdEncoding.EncodeToString(rawCP))
		totalCPBytes += len(rawCP)
	}
	hasExplicitCP := len(cpJars) > 0
	if len(parentJarIDs) > javaexec.MaxSnippetClasspathJARs {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs)}
	}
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
	logDenied := func(jarID string, err error) {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, jarID, "deny", "path_not_allowed", &store.ActivityDetails{
			Summary: "Java snippet parent JAR denied outside allowed_roots", TargetPath: jarID,
			Params: map[string]any{"parent_jar_id": jarID, "compile_only": true}, AuthScope: authScope, Result: s.h.ErrorResultDetails(err),
		})
	}
	for _, parentJarID := range parentJarIDs {
		if !hasExplicitCP {
			raw, _, jerr := s.ResolveLoadedJarForCompile(ctx, siteID, parentJarID, allowedRoots)
			if jerr != nil {
				if code, _ := javaexec.IsErrorCode(jerr); code == "path_not_allowed" {
					logDenied(parentJarID, jerr)
				}
				return nil, jerr
			}
			if err := appendJar(raw); err != nil {
				return nil, err
			}
			continue
		}
		if cerr := s.CheckCachedDiskJarAllowedRoots(siteID, parentJarID, allowedRoots); cerr != nil {
			logDenied(parentJarID, cerr)
			return nil, cerr
		}
		if len(allowedRoots) > 0 && !s.IsKnownAllowedJarHandle(siteID, parentJarID, allowedRoots) {
			if _, herr := s.ResolveParentJarSHAForSite(ctx, siteID, parentJarID, allowedRoots); herr != nil {
				if code, _ := javaexec.IsErrorCode(herr); code == "path_not_allowed" {
					logDenied(parentJarID, herr)
				}
				return nil, herr
			}
		}
		if rawParent, _ := s.h.LookupLoadedJarBytes(siteID, parentJarID); len(rawParent) > 0 {
			if err := appendJar(rawParent); err != nil {
				return nil, err
			}
		}
	}
	return cpJars, nil
}

func (s *Service) compileSnippetInternal(
	ctx context.Context,
	siteID string,
	template string,
	imports []string,
	body string,
	source string,
	sourceName string,
	className string,
	targetRelease int,
	jakarta bool,
	classpathJarsB64 []string,
	stubClasses []javagen.StubClassSpec,
	trace *hostdeps.PluginRunTrace,
) (*JavaSnippetCompileData, []javagen.SnippetCompiledClass, error) {
	if targetRelease <= 0 {
		targetRelease = 8
	}
	wrapped, err := javaexec.WrapSource(javaexec.WrapSourceInput{
		Mode: template, Source: source, Body: body, Imports: imports, SourceName: sourceName, ClassName: className,
	})
	if err != nil {
		return nil, nil, err
	}
	tpl := wrapped.Mode
	compileSrc := wrapped.Source
	resolvedSourceName := wrapped.SourceName
	resolvedClassName := wrapped.ClassName
	bodyStartLine := wrapped.BodyStartLine
	bodyLineCount := wrapped.BodyLineCount
	bodyOriginalStart := max(wrapped.BodyOriginalStart, 1)
	bodyOriginalLineCount := max(wrapped.BodyOriginalLineCount, 1)

	trace.Add("compile", "info", "Compiling Java snippet with local ECJ", map[string]any{
		"template": tpl, "source_name": resolvedSourceName, "class_name": resolvedClassName,
		"target_release": targetRelease, "source_bytes": len(compileSrc), "stub_classes": len(stubClasses),
	})

	cliResp, err := javagen.DefaultRunner().CompileSnippet(ctx, javagen.SnippetCompileCLIRequest{
		Source: compileSrc, SourceName: resolvedSourceName, ClassName: resolvedClassName,
		TargetRelease: targetRelease, Jakarta: jakarta, ClasspathJarsB64: classpathJarsB64, StubClasses: stubClasses,
	}, javagen.DefaultSnippetCompileTO)
	if err != nil {
		trace.Add("compile", "error", "Local ECJ invocation failed", map[string]any{"error_code": s.h.ErrorCodeOf(err), "error_message": err.Error()})
		return nil, nil, err
	}

	diags, firstMappedPhysLine, firstMappedUserLine := mapSnippetDiagnostics(cliResp.Diagnostics, tpl, bodyStartLine, bodyLineCount, bodyOriginalStart, bodyOriginalLineCount)
	data := &JavaSnippetCompileData{
		Template: tpl, CompilerEngine: hostdeps.FirstNonEmpty(cliResp.CompilerEngine, "ecj"),
		TargetRelease: FirstPositiveInt(cliResp.TargetRelease, targetRelease), PrimaryClass: resolvedClassName,
		ClassCount: cliResp.ClassCount, TotalBytes: cliResp.TotalBytes,
		BodyStartLine: bodyStartLine, BodyLineCount: bodyLineCount, GeneratedSource: compileSrc,
		Diagnostics: diags, Classes: make([]JavaSnippetClassMeta, 0, len(cliResp.Classes)),
		CompileMS: cliResp.DurationMS, UnresolvedTypes: cliResp.UnresolvedTypes, GeneratedStubClasses: cliResp.GeneratedStubClasses,
	}

	if !cliResp.OK {
		errMsg := hostdeps.FirstNonEmpty(cliResp.ErrorMessage, "compilation failed")
		if firstMappedUserLine > 0 && firstMappedPhysLine > 0 {
			errMsg = strings.Replace(errMsg, fmt.Sprintf("line %d:", firstMappedPhysLine), fmt.Sprintf("line %d:", firstMappedUserLine), 1)
		}
		trace.Add("compile", "error", hostdeps.FirstNonEmpty(errMsg, "ECJ compilation failed"), map[string]any{
			"error_code": cliResp.ErrorCode, "diagnostic_count": len(diags),
			"unresolved_types": cliResp.UnresolvedTypes, "compile_ms": cliResp.DurationMS,
		})
		return data, nil, &javaexec.Error{Code: hostdeps.FirstNonEmpty(cliResp.ErrorCode, "compile_error"), Message: errMsg}
	}

	matchedPrimary := false
	for _, c := range cliResp.Classes {
		if c.ClassName == resolvedClassName {
			matchedPrimary = true
			break
		}
	}
	if !matchedPrimary && len(cliResp.Classes) > 0 {
		data.PrimaryClass = cliResp.Classes[0].ClassName
	}

	artID := s.CacheArtifact(siteID, data.PrimaryClass, data.TargetRelease, cliResp.Classes)
	data.ArtifactID = artID
	for _, c := range cliResp.Classes {
		meta := JavaSnippetClassMeta{
			ClassName: c.ClassName, SimpleName: c.SimpleName, MajorVersion: c.MajorVersion,
			SizeBytes: c.SizeBytes, SHA256: c.SHA256, IsPublic: c.IsPublic,
			IsInterfaceOrAbstract: c.IsInterfaceOrAbstract, HasNoArgConstructor: c.HasNoArgConstructor,
			OverridesToString: c.OverridesToString,
		}
		if len(cliResp.Classes) == 1 {
			meta.ClassBytesB64 = c.ClassBytesB64
		}
		data.Classes = append(data.Classes, meta)
	}
	trace.Add("compile", "success", fmt.Sprintf("Compiled %d class(es) (%d bytes) for Java %d", data.ClassCount, data.TotalBytes, data.TargetRelease), map[string]any{
		"artifact_id": artID, "primary_class": data.PrimaryClass, "class_count": data.ClassCount,
		"total_bytes": data.TotalBytes, "compile_ms": data.CompileMS,
	})
	return data, cliResp.Classes, nil
}

func mapSnippetDiagnostics(src []javagen.SnippetDiagnostic, tpl string, bodyStartLine, bodyLineCount, bodyOriginalStart, bodyOriginalLineCount int) ([]JavaSnippetDiagnosticInfo, int, int) {
	maxBodyLines := max(bodyLineCount, 1)
	var firstMappedPhysLine, firstMappedUserLine int
	diags := make([]JavaSnippetDiagnosticInfo, 0, len(src))
	for _, d := range src {
		info := JavaSnippetDiagnosticInfo{Kind: d.Kind, Line: d.Line, Column: d.Column, Code: d.Code, Message: d.Message}
		if tpl == "body" && bodyStartLine > 0 && d.Line >= bodyStartLine {
			if d.Line <= bodyStartLine+maxBodyLines || strings.EqualFold(d.Kind, "ERROR") {
				info.UserLine = min((d.Line-bodyStartLine)+bodyOriginalStart, bodyOriginalLineCount)
				if firstMappedUserLine == 0 && strings.EqualFold(d.Kind, "ERROR") {
					firstMappedPhysLine = d.Line
					firstMappedUserLine = info.UserLine
				}
			}
		}
		diags = append(diags, info)
	}
	if firstMappedUserLine == 0 {
		for _, d := range diags {
			if d.UserLine > 0 {
				firstMappedPhysLine = d.Line
				firstMappedUserLine = d.UserLine
				break
			}
		}
	}
	return diags, firstMappedPhysLine, firstMappedUserLine
}
