package java

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/store"
)

type jnaCallOnceState struct {
	svc           *Service
	ctx           context.Context
	actor         hostdeps.Actor
	actName       string
	authScope     *store.ActivityAuthScope
	allowedRoots  []string
	call          *hostdeps.RemotePluginCall
	library       string
	symbol        string
	retType       string
	targetSummary string
	reqSummary    map[string]any
	trace         *hostdeps.PluginRunTrace
	started       time.Time
	hostID        string
	cacheHit      bool
	autoInstalled bool
}

func (st *jnaCallOnceState) callJNA(layerArgs map[string]any, timeoutMS uint32) (*session.PluginExecResponse, map[string]string, error) {
	ApplyAllowedRootsArg(layerArgs, st.allowedRoots)
	r, rerr := st.svc.InvokeJavaExecHostLayer(st.call.Ctx, st.call.Site, st.call.Keys, st.call.Sess, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, layerArgs, timeoutMS)
	if rerr != nil {
		return nil, nil, rerr
	}
	m := NTLVStringMap(r.Data)
	if hid := strings.TrimSpace(m["host_id"]); hid != "" {
		st.hostID = hid
	}
	if m["layer_cache_hit"] == "1" {
		st.cacheHit = true
	}
	return r, m, nil
}

func (st *jnaCallOnceState) returnErrEnvelope(errCode, errMsg string) (*JavaExecEnvelope, error) {
	if errCode == "path_not_allowed" {
		pErr := &javaexec.Error{Code: "path_not_allowed", Message: hostdeps.FirstNonEmpty(errMsg, "path outside allowed_roots")}
		st.svc.h.LogActivityWithDetails(st.ctx, st.actor, st.actName, st.call.Site.ID, st.targetSummary, "deny", "path_not_allowed", &store.ActivityDetails{
			Summary: "JNA call_once denied outside allowed_roots", TargetPath: st.targetSummary,
			Params: st.reqSummary, AuthScope: st.authScope, Result: st.svc.h.ErrorResultDetails(pErr), HighRisk: true,
		})
		return nil, pErr
	}
	st.trace.Add("error", "error", hostdeps.FirstNonEmpty(errMsg, errCode), map[string]any{"error_code": errCode})
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelJNA, Action: "call_once", Source: ActorSource(st.actor, "invoke_java_native"),
		PluginID: javaexec.JNAPluginID, LayerID: javaexec.JNAAdapterLayerID, PluginVer: javaexec.JNAPluginVer,
		RunID: st.trace.RunID, HostID: st.hostID, Status: "error", TargetSummary: st.targetSummary,
		CacheHit: st.cacheHit, DurationMS: time.Since(st.started).Milliseconds(),
		ErrorCode: errCode, ErrorMessage: errMsg,
		Data: map[string]any{
			"ok": false, "library": st.library, "symbol": st.symbol, "return_type": st.retType,
			"auto_installed": st.autoInstalled, "error_code": errCode, "error_message": errMsg,
		},
		Logs: st.trace.Logs(),
	}
	st.svc.PersistJavaExecHistory(st.call.Site.ID, env, st.reqSummary)
	st.svc.h.LogActivityWithDetails(st.ctx, st.actor, st.actName, st.call.Site.ID, st.targetSummary, "allow", errCode, &store.ActivityDetails{
		Summary: "JNA call_once failed on " + st.targetSummary, Params: st.reqSummary, AuthScope: st.authScope,
		Result:   map[string]any{"status": "error", "error_code": errCode, "error_message": errMsg, "auto_installed": st.autoInstalled},
		HighRisk: true,
	})
	return env, nil
}

func (s *Service) invokeJavaJNACallOnce(
	ctx context.Context,
	actor hostdeps.Actor,
	siteID string,
	actName string,
	authScope *store.ActivityAuthScope,
	in JavaJNANativeInput,
) (*JavaExecEnvelope, error) {
	validated, err := s.validateJNACallOnceInput(ctx, actor, siteID, actName, authScope, in)
	if err != nil {
		return nil, err
	}
	library := validated.library
	symbol := validated.symbol
	stagingPath := validated.stagingPath
	retType := validated.retType
	parsedArgs := validated.parsedArgs
	targetSummary := library + "!" + symbol
	reqSummary := map[string]any{
		"action": "call_once", "library": library, "symbol": symbol,
		"return_type": retType, "capture_last_error": in.CaptureLastError, "arg_count": len(parsedArgs),
	}
	if stagingPath != "" {
		reqSummary["staging_path"] = stagingPath
	}
	trace := hostdeps.NewPluginRunTrace()
	trace.Add("prepare", "info", "Preparing one-shot JNA native call "+targetSummary, reqSummary)

	call, err := s.h.NewRemotePluginClient(ctx, siteID, max(s.h.FileTimeout(), 45*time.Second))
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, targetSummary, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JNA call_once denied", Params: reqSummary, AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	defer call.Cancel()

	st := &jnaCallOnceState{
		svc: s, ctx: ctx, actor: actor, actName: actName, authScope: authScope,
		allowedRoots: hostdeps.AllowedRootsFromScope(authScope), call: call,
		library: library, symbol: symbol, retType: retType,
		targetSummary: targetSummary, reqSummary: reqSummary, trace: trace, started: time.Now(),
	}
	if env, err := st.ensureJNAInstalled(in.AutoInstall, stagingPath); env != nil || err != nil {
		return env, err
	}

	var loadedLibID string
	var allocatedMemIDs []string
	defer func() { st.cleanupHandles(loadedLibID, allocatedMemIDs) }()

	loadedLibID, fnID, env, err := st.loadLibraryAndSymbol(in.CallFlags)
	if env != nil || err != nil {
		return env, err
	}
	outSpecs, nativeArgs, env, err := st.allocateOutArgs(parsedArgs, &allocatedMemIDs)
	if env != nil || err != nil {
		return env, err
	}
	invMap, env, err := st.invokeNativeFunction(fnID, nativeArgs, in, len(outSpecs))
	if env != nil || err != nil {
		return env, err
	}
	outParams, env, err := st.readOutParams(outSpecs)
	if env != nil || err != nil {
		return env, err
	}
	return st.finishSuccess(invMap, in.CaptureLastError, outParams), nil
}

func (st *jnaCallOnceState) ensureJNAInstalled(autoInstall *bool, stagingPath string) (*JavaExecEnvelope, error) {
	stResp, stMap, err := st.callJNA(map[string]any{"action": []byte("status")}, 15000)
	if err != nil {
		st.svc.h.LogActivityWithDetails(st.ctx, st.actor, st.actName, st.call.Site.ID, st.targetSummary, "allow", st.svc.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JNA call_once status RPC failed", Params: st.reqSummary, AuthScope: st.authScope, Result: st.svc.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	if !stResp.OK || stMap["ok"] == "0" {
		return st.returnErrEnvelope(
			hostdeps.FirstNonEmpty(stResp.ErrorCode, stMap["error_code"], "jna_status_failed"),
			hostdeps.FirstNonEmpty(stResp.ErrorMessage, stMap["error_message"], "failed to query JNA status"),
		)
	}
	if stMap["installed"] == "1" {
		if len(st.allowedRoots) > 0 {
			if existingDir := hostdeps.FirstNonEmpty(stMap["extract_dir"], stMap["staging_dir"]); existingDir != "" {
				if cerr := javaexec.CheckAllowedRoots(existingDir, st.allowedRoots); cerr != nil {
					return st.returnErrEnvelope("path_not_allowed", cerr.Error())
				}
			}
		}
		return nil, nil
	}
	if autoInstall != nil && !*autoInstall {
		return st.returnErrEnvelope("jna_not_installed", "JNA runtime is not installed and auto_install is false")
	}
	probe, perr := st.svc.ProbeTargetPlatformForCodeExec(st.call.Ctx, st.call.Site, st.call.Keys, st.call.Sess, stagingPath, st.allowedRoots)
	if perr != nil {
		if code, ok := javaexec.IsErrorCode(perr); ok {
			return st.returnErrEnvelope(code, perr.Error())
		}
		return nil, perr
	}
	jarBytes, platID, _, jerr := assets.ResolveSlimJNAJar(probe["os_name"], probe["os_arch"])
	if jerr != nil {
		return st.returnErrEnvelope("unsupported_platform", jerr.Error())
	}
	st.trace.Add("artifact", "info", "Auto-installing slim JNA runtime for "+platID, map[string]any{"platform_id": platID, "size_bytes": len(jarBytes)})
	installArgs := map[string]any{"action": []byte("install"), "platform_id": []byte(platID)}
	if len(jarBytes) > javaexec.MaxJARInlineBytes {
		uid, uerr := st.svc.UploadChunkedToHost(st.call.Ctx, st.call.Site, st.call.Keys, st.call.Sess, "jna", jarBytes, 20000)
		if uerr != nil {
			return nil, uerr
		}
		installArgs["upload_id"] = []byte(uid)
	} else {
		installArgs["jna_jar_bytes"] = jarBytes
	}
	if stagingPath != "" {
		installArgs["staging_dir"] = []byte(stagingPath)
	} else if probe["staging_dir"] != "" {
		installArgs["staging_dir"] = []byte(probe["staging_dir"])
	}
	instResp, instMap, ierr := st.callJNA(installArgs, 30000)
	if ierr != nil {
		return nil, ierr
	}
	if !instResp.OK || instMap["ok"] == "0" {
		return st.returnErrEnvelope(
			hostdeps.FirstNonEmpty(instResp.ErrorCode, instMap["error_code"], "jna_install_failed"),
			hostdeps.FirstNonEmpty(instResp.ErrorMessage, instMap["error_message"], "JNA auto_install failed"),
		)
	}
	st.autoInstalled = true
	return nil, nil
}

func (st *jnaCallOnceState) cleanupHandles(loadedLibID string, allocatedMemIDs []string) {
	if len(allocatedMemIDs) == 0 && loadedLibID == "" {
		return
	}
	cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cleanCancel()
	for _, memID := range slices.Backward(allocatedMemIDs) {
		freeArgs := map[string]any{"action": []byte("free"), "mem_id": []byte(memID)}
		ApplyAllowedRootsArg(freeArgs, st.allowedRoots)
		_, _ = st.svc.InvokeJavaExecHostLayer(cleanCtx, st.call.Site, st.call.Keys, st.call.Sess, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, freeArgs, 10000)
	}
	if loadedLibID != "" {
		relArgs := map[string]any{"action": []byte("release_library"), "lib_id": []byte(loadedLibID)}
		ApplyAllowedRootsArg(relArgs, st.allowedRoots)
		_, _ = st.svc.InvokeJavaExecHostLayer(cleanCtx, st.call.Site, st.call.Keys, st.call.Sess, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, relArgs, 10000)
	}
}

func (st *jnaCallOnceState) loadLibraryAndSymbol(callFlags int) (libID, fnID string, env *JavaExecEnvelope, err error) {
	wireLib := st.library
	if strings.EqualFold(wireLib, "libc") {
		wireLib = "c"
	}
	loadResp, loadMap, err := st.callJNA(map[string]any{"action": []byte("load_library"), "library": []byte(wireLib)}, 20000)
	if err != nil {
		return "", "", nil, err
	}
	if !loadResp.OK || loadMap["ok"] == "0" {
		env, err = st.returnErrEnvelope(
			hostdeps.FirstNonEmpty(loadResp.ErrorCode, loadMap["error_code"], "jna_load_library_failed"),
			hostdeps.FirstNonEmpty(loadResp.ErrorMessage, loadMap["error_message"], "failed to load native library: "+st.library),
		)
		return "", "", env, err
	}
	libID = strings.TrimSpace(loadMap["lib_id"])
	if libID == "" {
		env, err = st.returnErrEnvelope("jna_load_library_failed", "load_library did not return lib_id")
		return "", "", env, err
	}
	fnArgs := map[string]any{"action": []byte("get_function"), "lib_id": []byte(libID), "symbol": []byte(st.symbol)}
	if callFlags != 0 {
		fnArgs["call_flags"] = []byte(strconv.Itoa(callFlags))
	}
	fnResp, fnMap, err := st.callJNA(fnArgs, 15000)
	if err != nil {
		return libID, "", nil, err
	}
	if !fnResp.OK || fnMap["ok"] == "0" {
		env, err = st.returnErrEnvelope(
			hostdeps.FirstNonEmpty(fnResp.ErrorCode, fnMap["error_code"], "jna_symbol_not_found"),
			hostdeps.FirstNonEmpty(fnResp.ErrorMessage, fnMap["error_message"], "failed to resolve symbol: "+st.symbol),
		)
		return libID, "", env, err
	}
	fnID = strings.TrimSpace(fnMap["fn_id"])
	if fnID == "" {
		env, err = st.returnErrEnvelope("jna_symbol_not_found", "get_function did not return fn_id")
		return libID, "", env, err
	}
	return libID, fnID, nil, nil
}

func (st *jnaCallOnceState) allocateOutArgs(parsedArgs []jnaParsedArg, allocatedMemIDs *[]string) ([]jnaOutAllocSpec, []any, *JavaExecEnvelope, error) {
	var outSpecs []jnaOutAllocSpec
	nativeArgs := make([]any, 0, len(parsedArgs))
	for _, a := range parsedArgs {
		if a.typ == "out_buffer" || a.typ == "out_string" {
			allocResp, allocMap, aerr := st.callJNA(map[string]any{
				"action": []byte("alloc"),
				"size":   []byte(strconv.FormatInt(a.size, 10)),
			}, 15000)
			if aerr != nil {
				return nil, nil, nil, aerr
			}
			if !allocResp.OK || allocMap["ok"] == "0" {
				env, err := st.returnErrEnvelope(
					hostdeps.FirstNonEmpty(allocResp.ErrorCode, allocMap["error_code"], "jna_alloc_failed"),
					hostdeps.FirstNonEmpty(allocResp.ErrorMessage, allocMap["error_message"], "failed to allocate output buffer"),
				)
				return nil, nil, env, err
			}
			memID := strings.TrimSpace(hostdeps.FirstNonEmpty(allocMap["mem_id"], allocMap["handle_id"]))
			if memID == "" {
				env, err := st.returnErrEnvelope("jna_alloc_failed", "alloc did not return mem_id")
				return nil, nil, env, err
			}
			*allocatedMemIDs = append(*allocatedMemIDs, memID)
			outSpecs = append(outSpecs, jnaOutAllocSpec{index: a.index, typ: a.typ, size: a.size, wide: a.wide, memID: memID})
			nativeArgs = append(nativeArgs, map[string]any{"type": []byte("pointer"), "value": []byte(memID)})
		} else {
			nativeArgs = append(nativeArgs, map[string]any{"type": []byte(a.typ), "value": []byte(formatJNAArgValue(a.value))})
		}
	}
	return outSpecs, nativeArgs, nil, nil
}

func (st *jnaCallOnceState) invokeNativeFunction(fnID string, nativeArgs []any, in JavaJNANativeInput, outCount int) (map[string]string, *JavaExecEnvelope, error) {
	st.trace.Add("dispatch", "info", "Invoking native function "+st.targetSummary, map[string]any{
		"return_type": st.retType, "out_params": outCount,
	})
	invArgs := map[string]any{
		"action": []byte("invoke"), "fn_id": []byte(fnID),
		"return_type": []byte(st.retType), "native_args": nativeArgs,
	}
	if in.ReturnLength > 0 {
		invArgs["return_length"] = []byte(strconv.Itoa(in.ReturnLength))
	}
	if in.CaptureLastError {
		invArgs["capture_last_error"] = []byte("1")
	}
	invResp, invMap, err := st.callJNA(invArgs, 30000)
	if err != nil {
		return nil, nil, err
	}
	if !invResp.OK || invMap["ok"] == "0" {
		env, err := st.returnErrEnvelope(
			hostdeps.FirstNonEmpty(invResp.ErrorCode, invMap["error_code"], "jna_invoke_failed"),
			hostdeps.FirstNonEmpty(invResp.ErrorMessage, invMap["error_message"], "native invoke failed"),
		)
		return nil, env, err
	}
	return invMap, nil, nil
}

func (st *jnaCallOnceState) readOutParams(outSpecs []jnaOutAllocSpec) ([]JavaJNAOutParam, *JavaExecEnvelope, error) {
	if len(outSpecs) == 0 {
		return nil, nil, nil
	}
	outParams := make([]JavaJNAOutParam, 0, len(outSpecs))
	for _, ospec := range outSpecs {
		if ospec.typ == "out_string" {
			readArgs := map[string]any{"action": []byte("read_string"), "mem_id": []byte(ospec.memID)}
			if ospec.wide {
				readArgs["wide"] = []byte("1")
			}
			rResp, rMap, rerr := st.callJNA(readArgs, 15000)
			if rerr != nil {
				return nil, nil, rerr
			}
			if !rResp.OK || rMap["ok"] == "0" {
				env, err := st.returnErrEnvelope(
					hostdeps.FirstNonEmpty(rResp.ErrorCode, rMap["error_code"], "jna_read_failed"),
					hostdeps.FirstNonEmpty(rResp.ErrorMessage, rMap["error_message"], "failed to read out_string"),
				)
				return nil, env, err
			}
			outParams = append(outParams, JavaJNAOutParam{Index: ospec.index, Type: "out_string", Size: ospec.size, Value: rMap["value"]})
			continue
		}
		buf := make([]byte, 0, ospec.size)
		for off := int64(0); off < ospec.size; {
			chunkLen := min(ospec.size-off, jnaMaxReadChunkBytes)
			rResp, rMap, rerr := st.callJNA(map[string]any{
				"action": []byte("read_memory"), "mem_id": []byte(ospec.memID),
				"offset": []byte(strconv.FormatInt(off, 10)), "length": []byte(strconv.FormatInt(chunkLen, 10)),
			}, 15000)
			if rerr != nil {
				return nil, nil, rerr
			}
			if !rResp.OK || rMap["ok"] == "0" {
				env, err := st.returnErrEnvelope(
					hostdeps.FirstNonEmpty(rResp.ErrorCode, rMap["error_code"], "jna_read_failed"),
					hostdeps.FirstNonEmpty(rResp.ErrorMessage, rMap["error_message"], "failed to read out_buffer"),
				)
				return nil, env, err
			}
			chunk, ok := rResp.Data["data"].([]byte)
			if !ok && rMap["hex"] != "" {
				if dec, derr := hex.DecodeString(rMap["hex"]); derr == nil {
					chunk = dec
				}
			}
			buf = append(buf, chunk...)
			if len(chunk) == 0 {
				break
			}
			off += int64(len(chunk))
		}
		outParams = append(outParams, JavaJNAOutParam{
			Index: ospec.index, Type: "out_buffer", Size: ospec.size,
			BytesBase64: base64.StdEncoding.EncodeToString(buf),
			Hex:         hex.EncodeToString(buf),
			UTF8Preview: formatJNAOutUTF8Preview(buf, jnaOutUTF8PreviewMaxBytes),
		})
	}
	return outParams, nil, nil
}

func (st *jnaCallOnceState) finishSuccess(invMap map[string]string, captureLastError bool, outParams []JavaJNAOutParam) *JavaExecEnvelope {
	var lastErrPtr *int
	if captureLastError && strings.TrimSpace(invMap["last_error"]) != "" {
		if le, convErr := strconv.Atoi(strings.TrimSpace(invMap["last_error"])); convErr == nil {
			lastErrPtr = &le
		}
	}
	callData := JavaJNACallOnceData{
		OK: true, Library: st.library, Symbol: st.symbol, ReturnType: st.retType,
		ReturnValue: parseJNAReturnValue(st.retType, invMap["result"]),
		ReturnHex:   invMap["result_hex"], LastError: lastErrPtr,
		AutoInstalled: st.autoInstalled, OutParams: outParams,
	}
	st.trace.Add("response", "success", "Completed one-shot JNA call "+st.targetSummary, map[string]any{
		"return_type": st.retType, "auto_installed": st.autoInstalled, "out_params": len(outParams),
	})
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelJNA, Action: "call_once", Source: ActorSource(st.actor, "invoke_java_native"),
		PluginID: javaexec.JNAPluginID, LayerID: javaexec.JNAAdapterLayerID, PluginVer: javaexec.JNAPluginVer,
		RunID: st.trace.RunID, HostID: st.hostID, Status: "ok", TargetSummary: st.targetSummary,
		CacheHit: st.cacheHit, DurationMS: time.Since(st.started).Milliseconds(),
		Data: callData, Logs: st.trace.Logs(),
	}
	st.svc.PersistJavaExecHistory(st.call.Site.ID, env, st.reqSummary)
	st.svc.h.LogActivityWithDetails(st.ctx, st.actor, st.actName, st.call.Site.ID, st.targetSummary, "allow", "ok", &store.ActivityDetails{
		Summary: "JNA call_once " + st.targetSummary, Params: st.reqSummary, AuthScope: st.authScope,
		Result:   map[string]any{"status": "ok", "return_type": st.retType, "auto_installed": st.autoInstalled, "out_params": len(outParams)},
		HighRisk: true,
	})
	return env
}
