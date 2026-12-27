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

func (s *Service) RunJavaBytecode(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaBytecodeRunInput) (*JavaExecEnvelope, error) {
	source, actName := "java_exec", "java.code_exec.bytecode"
	if actor.Type == "mcp" {
		source, actName = "run_java_bytecode", "mcp.run_java_bytecode"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeCodeExecManage, nil)
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, strings.TrimSpace(in.ClassName), "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Java bytecode execution rejected", Params: map[string]any{"class_name": in.ClassName, "method": in.Method},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	trace := hostdeps.NewPluginRunTrace()
	parent, err := javaexec.NormalizeParentSpec(in.Parent)
	if err != nil {
		return nil, err
	}
	method := strings.TrimSpace(in.Method)
	if method == "" {
		method = "auto"
	}
	className, classBytes, inputFormat, sourceArtifactID, err := s.resolveBytecodeClassBytes(siteID, in)
	if err != nil {
		return nil, err
	}
	timeoutMS := clampBytecodeTimeout(in.TimeoutMS)
	reqSummary := map[string]any{
		"class_name": className, "method": method, "args": in.Args, "parent": parent,
		"class_bytes_len": len(classBytes), "input_format": inputFormat,
		"timeout_ms": timeoutMS, "source_artifact_id": sourceArtifactID,
	}
	trace.Add("prepare", "info", "Validated bytecode execution request", reqSummary)

	callTimeout := max(s.h.FileTimeout(), time.Duration(timeoutMS)*time.Millisecond+8*time.Second)
	call, err := s.h.NewRemotePluginClient(ctx, siteID, callTimeout)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, className, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Java bytecode execution denied or failed", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	defer call.Cancel()

	payload, entry, pluginVer, variantID, err := s.h.ResolveBuiltinPluginArtifact(call.Ctx, call.Site, call.Keys, call.Sess, assets.PluginIDBytecodeLoader)
	if err != nil {
		return nil, err
	}
	trace.Add("artifact", "info", "Prepared java.bytecode plugin payload", map[string]any{
		"plugin_id": assets.PluginIDBytecodeLoader, "plugin_ver": pluginVer, "variant": variantID, "payload_bytes": len(payload),
	})

	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	execArgs := map[string]any{
		"method": []byte(method), "parent_kind": []byte(parent.Kind),
		"timeout_ms": []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	ApplyAllowedRootsArg(execArgs, allowedRoots)
	if err := s.attachBytecodeParentArgs(ctx, actor, actName, authScope, call, parent, allowedRoots, reqSummary, execArgs); err != nil {
		return nil, err
	}
	if className != "" {
		execArgs["class_name"] = []byte(className)
	}
	if in.Args != "" {
		execArgs["args"] = []byte(in.Args)
	}

	useHost := parent.RequiresHost()
	layerID := ""
	if useHost {
		layerID = assets.PluginIDBytecodeLoader
	}
	chunked, uploadID, uploadErrEnv := s.prepareBytecodePayload(ctx, actor, actName, source, authScope, call, useHost, layerID, pluginVer, payload, entry, className, method, classBytes, timeoutMS, reqSummary, execArgs, trace)
	if uploadErrEnv != nil {
		return uploadErrEnv, nil
	}

	trace.Add("dispatch", "info", "Invoking java.bytecode in memory", map[string]any{
		"class_name": className, "method": method, "parent": parent.Kind, "chunked": chunked,
	})
	started := time.Now()
	rpcTimeoutMS := timeoutMS + 4000
	var resp *session.PluginExecResponse
	if useHost {
		resp, err = s.InvokeJavaExecHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, assets.PluginIDBytecodeLoader, pluginVer, execArgs, rpcTimeoutMS)
	} else {
		resp, err = call.Sess.InvokePlugin(call.Ctx, session.PluginExecRequest{
			PluginID: assets.PluginIDBytecodeLoader, PluginVer: pluginVer, Payload: payload,
			Entry: entry, Args: execArgs, TimeoutMS: rpcTimeoutMS,
		})
	}
	durMS := time.Since(started).Milliseconds()
	if err != nil {
		if uploadID != "" {
			if useHost {
				s.AbortChunkedBytecodeHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, pluginVer, uploadID)
			} else {
				s.AbortChunkedBytecode(call.Ctx, call.Sess, pluginVer, payload, entry, false, uploadID)
			}
		}
		trace.Add("error", "error", "Target RPC failed", map[string]any{"error_code": s.h.ErrorCodeOf(err), "error_message": err.Error()})
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, className, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Java bytecode execution failed", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	return s.finalizeBytecodeResponse(ctx, actor, actName, source, authScope, call.Site.ID, useHost, layerID, pluginVer, className, method, parent.Kind, sourceArtifactID, len(classBytes), chunked, uploadID, reqSummary, resp, durMS, trace)
}

func clampBytecodeTimeout(timeoutMS uint32) uint32 {
	if timeoutMS == 0 {
		return javaexec.DefaultBytecodeTimeoutMS
	}
	if timeoutMS < 100 {
		return 100
	}
	if timeoutMS > javaexec.MaxExecTimeoutMS {
		return javaexec.MaxExecTimeoutMS
	}
	return timeoutMS
}

func (s *Service) resolveBytecodeClassBytes(siteID string, in JavaBytecodeRunInput) (className string, classBytes []byte, inputFormat, sourceArtifactID string, err error) {
	className = strings.TrimSpace(in.ClassName)
	sourceArtifactID = strings.TrimSpace(in.ArtifactID)
	if sourceArtifactID == "" {
		classBytes, inputFormat, err = javaexec.DecodeClassBytes(in.ClassBytesB64, in.ClassBytesHex, javaexec.MaxBytecodeTotalBytes)
		return className, classBytes, inputFormat, "", err
	}
	art, ok := s.LookupArtifact(siteID, sourceArtifactID)
	if !ok {
		return "", nil, "", "", &javaexec.Error{Code: "not_found", Message: "compiled artifact not found or expired: " + sourceArtifactID}
	}
	want := strings.TrimSpace(in.ArtifactClassName)
	if want == "" && className != "" {
		want = className
	}
	var chosen *javagen.SnippetCompiledClass
	if want != "" {
		for i := range art.Classes {
			if art.Classes[i].ClassName == want || art.Classes[i].SimpleName == want {
				chosen = &art.Classes[i]
				break
			}
		}
		if chosen == nil {
			return "", nil, "", "", &javaexec.Error{Code: "not_found", Message: fmt.Sprintf("class %q not found in artifact %s", want, sourceArtifactID)}
		}
	} else if len(art.Classes) > 0 {
		for i := range art.Classes {
			if art.Classes[i].ClassName == art.PrimaryClassName {
				chosen = &art.Classes[i]
				break
			}
		}
		if chosen == nil {
			chosen = &art.Classes[0]
		}
	}
	if chosen == nil {
		return "", nil, "", "", &javaexec.Error{Code: "invalid_class_bytes", Message: "artifact contains no compiled classes"}
	}
	classBytes, err = base64.StdEncoding.DecodeString(chosen.ClassBytesB64)
	if err != nil {
		return "", nil, "", "", &javaexec.Error{Code: "invalid_class_bytes", Message: "corrupt artifact class bytes"}
	}
	if className == "" {
		className = chosen.ClassName
	}
	return className, classBytes, "artifact", sourceArtifactID, nil
}

func (s *Service) attachBytecodeParentArgs(
	ctx context.Context,
	actor hostdeps.Actor,
	actName string,
	authScope *store.ActivityAuthScope,
	call *hostdeps.RemotePluginCall,
	parent javaexec.ParentSpec,
	allowedRoots []string,
	reqSummary map[string]any,
	execArgs map[string]any,
) error {
	switch parent.Kind {
	case "jar", "jars":
		jarIDs := parent.EffectiveJarIDs()
		execArgs["parent_jar_id"] = []byte(strings.Join(jarIDs, ","))
		expectedSHAs := make([]string, len(jarIDs))
		hasExpectedSHA := false
		for i, jid := range jarIDs {
			if cerr := s.CheckCachedDiskJarAllowedRoots(call.Site.ID, jid, allowedRoots); cerr != nil {
				s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, jid, "deny", "path_not_allowed", &store.ActivityDetails{
					Summary: "Java bytecode parent JAR outside allowed_roots", TargetPath: jid,
					Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(cerr), HighRisk: true,
				})
				return cerr
			}
			expectedSHA := s.h.LookupLoadedJarSHA(call.Site.ID, jid)
			if expectedSHA == "" || (len(allowedRoots) > 0 && !s.IsKnownAllowedJarHandle(call.Site.ID, jid, allowedRoots)) {
				hostSHA, herr := s.LookupParentJarSHAFromHost(call.Ctx, call.Site, call.Keys, call.Sess, jid, allowedRoots)
				if herr != nil {
					errCode := s.h.ErrorCodeOf(herr)
					if errCode == "path_not_allowed" {
						s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, jid, "deny", "path_not_allowed", &store.ActivityDetails{
							Summary: "Java bytecode parent JAR outside allowed_roots", TargetPath: jid,
							Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(herr), HighRisk: true,
						})
						return herr
					}
					if len(allowedRoots) > 0 {
						s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, jid, "allow", errCode, &store.ActivityDetails{
							Summary: "Java bytecode parent JAR validation failed", TargetPath: jid,
							Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(herr), HighRisk: true,
						})
						return herr
					}
				} else if hostSHA != "" {
					expectedSHA = hostSHA
				}
			}
			if expectedSHA != "" {
				expectedSHAs[i] = expectedSHA
				hasExpectedSHA = true
			}
		}
		if hasExpectedSHA {
			execArgs["expected_parent_jar_sha256"] = []byte(strings.Join(expectedSHAs, ","))
		}
	case "loader":
		execArgs["parent_loader_id"] = []byte(parent.LoaderID)
	}
	return nil
}

func (s *Service) prepareBytecodePayload(
	ctx context.Context,
	actor hostdeps.Actor,
	actName, source string,
	authScope *store.ActivityAuthScope,
	call *hostdeps.RemotePluginCall,
	useHost bool,
	layerID, pluginVer string,
	payload []byte,
	entry, className, method string,
	classBytes []byte,
	timeoutMS uint32,
	reqSummary map[string]any,
	execArgs map[string]any,
	trace *hostdeps.PluginRunTrace,
) (bool, string, *JavaExecEnvelope) {
	if len(classBytes) <= javaexec.MaxBytecodeInlineBytes {
		execArgs["class_bytes"] = classBytes
		return false, "", nil
	}
	var uploadID string
	var err error
	if useHost {
		uploadID, err = s.UploadChunkedBytecodeHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, pluginVer, classBytes, timeoutMS)
	} else {
		uploadID, err = s.UploadChunkedBytecode(call.Ctx, call.Sess, pluginVer, payload, entry, false, classBytes, timeoutMS)
	}
	if err != nil {
		trace.Add("error", "error", "Chunked bytecode upload failed", map[string]any{"error_code": s.h.ErrorCodeOf(err), "error_message": err.Error()})
		env := &JavaExecEnvelope{
			Panel: javaexec.PanelBytecode, Action: "exec", Source: source,
			PluginID: assets.PluginIDBytecodeLoader, LayerID: layerID, PluginVer: pluginVer,
			RunID: trace.RunID, Status: "error", TargetSummary: FormatBytecodeTarget(className, method),
			ErrorCode: s.h.ErrorCodeOf(err), ErrorMessage: err.Error(), Logs: trace.Logs(),
		}
		s.PersistJavaExecHistory(call.Site.ID, env, reqSummary)
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, className, "allow", env.ErrorCode, &store.ActivityDetails{
			Summary: "Java bytecode chunked upload failed", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return true, "", env
	}
	execArgs["upload_id"] = []byte(uploadID)
	trace.Add("artifact", "info", "Uploaded large bytecode in chunks", map[string]any{
		"upload_id": uploadID, "total_bytes": len(classBytes), "chunk_bytes": javaexec.BytecodeChunkBytes,
	})
	return true, uploadID, nil
}

func (s *Service) finalizeBytecodeResponse(
	ctx context.Context,
	actor hostdeps.Actor,
	actName, source string,
	authScope *store.ActivityAuthScope,
	siteID string,
	useHost bool,
	layerID, pluginVer, className, method, parentKind, sourceArtifactID string,
	classBytesLen int,
	chunked bool,
	uploadID string,
	reqSummary map[string]any,
	resp *session.PluginExecResponse,
	durMS int64,
	trace *hostdeps.PluginRunTrace,
) (*JavaExecEnvelope, error) {
	m := NTLVStringMap(resp.Data)
	classMajor, _ := strconv.Atoi(m["class_major"])
	targetMajor, _ := strconv.Atoi(m["target_class_major"])
	resultTotalBytes, _ := strconv.Atoi(m["result_total_bytes"])
	resolvedClass := m["class_name"]
	if resolvedClass == "" {
		resolvedClass = className
	}
	data := JavaBytecodeRunData{
		ClassName: resolvedClass, Method: hostdeps.FirstNonEmpty(m["method"], method),
		MethodSignature: m["method_signature"], Static: m["static"] == "1",
		ParentKind: hostdeps.FirstNonEmpty(m["parent_kind"], parentKind),
		ClassMajor: classMajor, TargetClassMajor: targetMajor, ClassBytesLen: classBytesLen,
		ChunkedUpload: chunked, UploadID: uploadID, Result: m["result"],
		ResultEncoding: m["result_encoding"], ResultType: m["result_type"],
		ResultTotalBytes: resultTotalBytes, Stdout: m["stdout"], Stderr: m["stderr"],
		StdoutTruncated: m["stdout_truncated"] == "1", StderrTruncated: m["stderr_truncated"] == "1",
		Truncated: m["truncated"] == "1", ExceptionClass: m["exception_class"],
		ExceptionMessage: m["exception_message"], StackTrace: m["stack_trace"],
		StackTruncated: m["stack_truncated"] == "1", AvailableMethods: m["available_methods"],
		Expected: m["expected"], Actual: m["actual"], SourceArtifactID: sourceArtifactID,
	}
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "invocation_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: hostdeps.FirstNonEmpty(errMsg, "path outside allowed_roots")}
			s.h.LogActivityWithDetails(ctx, actor, actName, siteID, data.ClassName, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "Java bytecode execution denied outside allowed_roots", TargetPath: data.ClassName,
				Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(pErr), HighRisk: true,
			})
			return nil, pErr
		}
		trace.Add("response", "error", "Bytecode execution returned error", map[string]any{
			"error_code": errCode, "error_message": errMsg, "exception_class": data.ExceptionClass, "duration_ms": max(resp.DurationMS, durMS),
		})
	} else {
		trace.Add("response", "success", "Bytecode executed in memory", map[string]any{
			"class_name": data.ClassName, "method": data.Method, "result_type": data.ResultType,
			"truncated": data.Truncated, "duration_ms": max(resp.DurationMS, durMS),
		})
		trace.Add("complete", "success", "Completed java.bytecode invocation", nil)
	}
	cacheHit := resp.CacheHit
	if useHost {
		cacheHit = m["layer_cache_hit"] == "1" || resp.CacheHit
	}
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelBytecode, Action: "exec", Source: source,
		PluginID: assets.PluginIDBytecodeLoader, LayerID: layerID, PluginVer: pluginVer,
		RunID: trace.RunID, HostID: m["host_id"], Status: status,
		TargetSummary: FormatBytecodeTarget(data.ClassName, data.Method),
		CacheHit:      cacheHit, DurationMS: max(resp.DurationMS, durMS),
		Truncated: data.Truncated || data.StackTruncated || data.StdoutTruncated || data.StderrTruncated,
		ErrorCode: errCode, ErrorMessage: errMsg, Data: data, Logs: trace.Logs(),
	}
	s.PersistJavaExecHistory(siteID, env, reqSummary)
	s.h.LogActivityWithDetails(ctx, actor, actName, siteID, data.ClassName, "allow", hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Executed Java bytecode " + env.TargetSummary, Params: reqSummary, AuthScope: authScope,
		Result: map[string]any{
			"status": status, "class_name": data.ClassName, "method": data.Method,
			"parent_kind": data.ParentKind, "chunked_upload": chunked,
			"exception_class": data.ExceptionClass, "error_code": errCode, "duration_ms": env.DurationMS,
		},
		HighRisk: true,
	})
	return env, nil
}
