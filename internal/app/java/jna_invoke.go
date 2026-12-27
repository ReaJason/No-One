package java

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"noone/internal/app/hostdeps"
	"noone/internal/javaexec"
	"noone/internal/store"
)

const (
	maxJNACallOnceOutBufferBytes int64 = 1048576     // 1 MiB per out_buffer/out_string
	maxJNACallOnceTotalOutBytes  int64 = 4 * 1048576 // 4 MiB total across out params in one call
	jnaMaxReadChunkBytes         int64 = 128 * 1024  // matches JavaCodeExecJnaAdapterPlugin MAX_MEMORY_READ_BYTES
	jnaOutUTF8PreviewMaxBytes          = 4096
)

func (s *Service) InvokeJavaJNANative(ctx context.Context, actor hostdeps.Actor, siteID string, in JavaJNANativeInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	actName := "java.code_exec.native_library"
	if actor.Type == "mcp" {
		actName = "mcp.invoke_java_native"
	}
	authScope := s.h.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeNativeExecute, nil)
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, action, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JNA native action rejected", Params: map[string]any{"action": action},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	if action == "" {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "action is required"}
	}
	if action == "call_once" {
		return s.invokeJavaJNACallOnce(ctx, actor, siteID, actName, authScope, in)
	}
	trace := hostdeps.NewPluginRunTrace()
	layerArgs, err := buildJNANativeLayerArgs(action, in, hostdeps.AllowedRootsFromScope(authScope))
	if err != nil {
		return nil, err
	}

	call, err := s.h.NewRemotePluginClient(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, siteID, action, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JNA native action denied", Params: map[string]any{"action": action},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	defer call.Cancel()
	started := time.Now()
	resp, err := s.InvokeJavaExecHostLayer(call.Ctx, call.Site, call.Keys, call.Sess, javaexec.JNAAdapterLayerID, javaexec.JNAPluginVer, layerArgs, 30000)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, action, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "JNA native RPC failed", Params: map[string]any{"action": action, "library": in.Library},
			AuthScope: authScope, Result: s.h.ErrorResultDetails(err), HighRisk: true,
		})
		return nil, err
	}
	m := NTLVStringMap(resp.Data)
	status, errCode, errMsg := "ok", "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "jna_native_failed")
		errMsg = hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	target := hostdeps.FirstNonEmpty(in.Symbol, in.Library, in.FnID, in.LibID, in.MemID, in.StrID, in.HandleID, action)
	env := &JavaExecEnvelope{
		Panel: javaexec.PanelJNA, Action: action, Source: ActorSource(actor, "invoke_java_native"),
		PluginID: javaexec.JNAPluginID, LayerID: javaexec.JNAAdapterLayerID, PluginVer: javaexec.JNAPluginVer,
		RunID: trace.RunID, HostID: m["host_id"], Status: status, TargetSummary: target,
		CacheHit: m["layer_cache_hit"] == "1", DurationMS: time.Since(started).Milliseconds(),
		ErrorCode: errCode, ErrorMessage: errMsg, Data: resp.Data, Logs: trace.Logs(),
	}
	if action != "list_handles" {
		s.PersistJavaExecHistory(call.Site.ID, env, map[string]any{"action": action, "target": target, "return_type": in.ReturnType})
	}
	s.h.LogActivityWithDetails(ctx, actor, actName, call.Site.ID, target, DecisionForJavaExecCode(errCode), hostdeps.FirstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "JNA native " + action + " on " + target, Params: map[string]any{"action": action, "target": target},
		AuthScope: authScope, Result: map[string]any{"status": status, "error_code": errCode}, HighRisk: true,
	})
	return env, nil
}

func buildJNANativeLayerArgs(action string, in JavaJNANativeInput, allowedRoots []string) (map[string]any, error) {
	layerArgs := map[string]any{"action": []byte(action)}
	ApplyAllowedRootsArg(layerArgs, allowedRoots)
	setStr := func(key, val string) {
		if val != "" {
			layerArgs[key] = []byte(val)
		}
	}
	setStr("library", in.Library)
	setStr("lib_id", in.LibID)
	setStr("symbol", in.Symbol)
	if in.CallFlags != 0 {
		layerArgs["call_flags"] = []byte(strconv.Itoa(in.CallFlags))
	}
	setStr("fn_id", in.FnID)
	if in.ReturnType != "" {
		layerArgs["return_type"] = []byte(normalizeJNAArgType(in.ReturnType))
	}
	if in.ReturnLength > 0 {
		layerArgs["return_length"] = []byte(strconv.Itoa(in.ReturnLength))
	}
	if in.CaptureLastError {
		layerArgs["capture_last_error"] = []byte("1")
	}
	if len(in.NativeArgs) > 0 {
		arr := make([]any, len(in.NativeArgs))
		for i, a := range in.NativeArgs {
			arr[i] = map[string]any{
				"type":  []byte(normalizeJNAArgType(a.Type)),
				"value": []byte(formatJNAArgValue(a.Value)),
			}
		}
		layerArgs["native_args"] = arr
	}
	if in.Size > 0 {
		layerArgs["size"] = []byte(strconv.FormatInt(in.Size, 10))
	}
	if in.Wide {
		layerArgs["wide"] = []byte("1")
	}
	setStr("value", in.Value)
	setStr("handle_id", in.HandleID)
	setStr("mem_id", in.MemID)
	setStr("str_id", in.StrID)
	setStr("address", in.Address)
	if in.Offset != 0 {
		layerArgs["offset"] = []byte(strconv.FormatInt(in.Offset, 10))
	}
	if in.Length > 0 {
		layerArgs["length"] = []byte(strconv.Itoa(in.Length))
	}
	if in.DataB64 != "" {
		raw, _, err := javaexec.DecodeClassBytes(in.DataB64, "", javaexec.MaxJNASingleAllocBytes)
		if err != nil {
			return nil, err
		}
		layerArgs["data"] = raw
	} else if in.Hex != "" {
		layerArgs["hex"] = []byte(in.Hex)
	}
	return layerArgs, nil
}

func normalizeJNAArgType(raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == "wstring" {
		return "wide_string"
	}
	return t
}

func formatJNAArgValue(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func parseJNAReturnValue(retType, raw string) any {
	switch retType {
	case "void":
		return "void"
	case "int8", "uint8", "byte", "int16", "uint16", "short", "int32", "int", "uint32", "int64", "long":
		if iv, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil {
			return iv
		}
		return raw
	case "uint64":
		if uv, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64); err == nil {
			return uv
		}
		return raw
	case "float", "double":
		if fv, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
			return fv
		}
		return raw
	case "bool", "boolean":
		low := strings.ToLower(strings.TrimSpace(raw))
		if low == "true" || low == "1" {
			return true
		}
		if low == "false" || low == "0" {
			return false
		}
		return raw
	default:
		return raw
	}
}

func formatJNAOutUTF8Preview(raw []byte, maxBytes int) string {
	if len(raw) == 0 {
		return ""
	}
	preview := raw
	if nul := bytes.IndexByte(preview, 0); nul >= 0 {
		preview = preview[:nul]
	}
	if len(preview) == 0 {
		return ""
	}
	if maxBytes > 0 && len(preview) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(preview[cut]) {
			cut--
		}
		preview = preview[:cut]
	}
	return strings.ToValidUTF8(string(preview), "\uFFFD")
}

type jnaParsedArg struct {
	index int
	typ   string
	value any
	size  int64
	wide  bool
}

type jnaOutAllocSpec struct {
	index int
	typ   string
	size  int64
	wide  bool
	memID string
}

type jnaValidatedCallOnceInput struct {
	library     string
	symbol      string
	stagingPath string
	retType     string
	parsedArgs  []jnaParsedArg
}

func (s *Service) validateJNACallOnceInput(
	ctx context.Context,
	actor hostdeps.Actor,
	siteID string,
	actName string,
	authScope *store.ActivityAuthScope,
	in JavaJNANativeInput,
) (jnaValidatedCallOnceInput, error) {
	library := strings.TrimSpace(in.Library)
	symbol := strings.TrimSpace(in.Symbol)
	if library == "" {
		return jnaValidatedCallOnceInput{}, &javaexec.Error{Code: "invalid_argument", Message: "library is required for call_once"}
	}
	if symbol == "" {
		return jnaValidatedCallOnceInput{}, &javaexec.Error{Code: "invalid_argument", Message: "symbol is required for call_once"}
	}
	allowedRoots := hostdeps.AllowedRootsFromScope(authScope)
	stagingPath := strings.TrimSpace(in.StagingPath)
	if stagingPath != "" && len(allowedRoots) > 0 {
		if cerr := javaexec.CheckAllowedRoots(stagingPath, allowedRoots); cerr != nil {
			s.h.LogActivityWithDetails(ctx, actor, actName, siteID, stagingPath, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "JNA call_once staging_path denied outside allowed_roots", TargetPath: stagingPath,
				Params:    map[string]any{"action": "call_once", "library": library, "symbol": symbol, "staging_path": stagingPath},
				AuthScope: authScope, Result: s.h.ErrorResultDetails(cerr), HighRisk: true,
			})
			return jnaValidatedCallOnceInput{}, cerr
		}
	}
	if len(allowedRoots) > 0 && javaexec.IsSharedLibraryOrPathLike(library) {
		if cerr := javaexec.CheckAllowedRoots(library, allowedRoots); cerr != nil {
			s.h.LogActivityWithDetails(ctx, actor, actName, siteID, library, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary: "JNA call_once library path denied outside allowed_roots", TargetPath: library,
				Params:    map[string]any{"action": "call_once", "library": library, "symbol": symbol},
				AuthScope: authScope, Result: s.h.ErrorResultDetails(cerr), HighRisk: true,
			})
			return jnaValidatedCallOnceInput{}, cerr
		}
	}
	retType := normalizeJNAArgType(in.ReturnType)
	if retType == "" {
		retType = "void"
	}
	parsedArgs := make([]jnaParsedArg, len(in.NativeArgs))
	var totalOutBytes int64
	for i, a := range in.NativeArgs {
		t := normalizeJNAArgType(a.Type)
		if t == "" {
			return jnaValidatedCallOnceInput{}, &javaexec.Error{Code: "invalid_argument", Message: fmt.Sprintf("args[%d].type is required", i)}
		}
		if t == "out_buffer" || t == "out_string" {
			if a.Size < 1 || a.Size > maxJNACallOnceOutBufferBytes {
				return jnaValidatedCallOnceInput{}, &javaexec.Error{
					Code:    "invalid_argument",
					Message: fmt.Sprintf("args[%d].size must be between 1 and %d for %s", i, maxJNACallOnceOutBufferBytes, t),
				}
			}
			if t == "out_string" && a.Wide && a.Size < 4 {
				return jnaValidatedCallOnceInput{}, &javaexec.Error{
					Code:    "invalid_argument",
					Message: fmt.Sprintf("args[%d].size must be at least 4 when wide=true for out_string", i),
				}
			}
			totalOutBytes += a.Size
			if totalOutBytes > maxJNACallOnceTotalOutBytes {
				return jnaValidatedCallOnceInput{}, &javaexec.Error{
					Code:    "allocation_limit_exceeded",
					Message: fmt.Sprintf("total out parameter allocation %d exceeds %d byte call_once limit", totalOutBytes, maxJNACallOnceTotalOutBytes),
				}
			}
		}
		parsedArgs[i] = jnaParsedArg{index: i, typ: t, value: a.Value, size: a.Size, wide: a.Wide}
	}
	return jnaValidatedCallOnceInput{
		library:     library,
		symbol:      symbol,
		stagingPath: stagingPath,
		retType:     retType,
		parsedArgs:  parsedArgs,
	}, nil
}
