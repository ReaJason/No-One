package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/diag"
	"noone/internal/dotnetexec"
	"noone/internal/javaexec"
	"noone/internal/store"
)

type DotNetNativeEnvelope struct {
	EntryID       string              `json:"entry_id,omitempty"`
	Panel         string              `json:"panel"`
	Action        string              `json:"action"`
	Source        string              `json:"source,omitempty"`
	PluginID      string              `json:"plugin_id"`
	LayerID       string              `json:"layer_id,omitempty"`
	PluginVer     string              `json:"plugin_ver"`
	RunID         string              `json:"run_id,omitempty"`
	HostID        string              `json:"host_id,omitempty"`
	Status        string              `json:"status"` // ok | error
	TargetSummary string              `json:"target_summary,omitempty"`
	CacheHit      bool                `json:"cache_hit"`
	DurationMS    int64               `json:"duration_ms"`
	Truncated     bool                `json:"truncated"`
	ErrorCode     string              `json:"error_code,omitempty"`
	ErrorMessage  string              `json:"error_message,omitempty"`
	Data          any                 `json:"data,omitempty"`
	Logs          []PluginRunLogEntry `json:"logs,omitempty"`
}

type DotNetNativeProbeInput struct {
	StagingPath  string `json:"staging_path,omitempty"`
	VerifyHelper bool   `json:"verify_helper,omitempty"`
}

type DotNetNativeShellcodeInput struct {
	PayloadB64       string `json:"payload_b64,omitempty"`
	PayloadHex       string `json:"payload_hex,omitempty"`
	PayloadPath      string `json:"payload_path,omitempty"`
	DeclaredOS       string `json:"declared_os"`
	DeclaredArch     string `json:"declared_arch"`
	DeclaredBits     string `json:"declared_bits"`
	EntryOffset      int    `json:"entry_offset,omitempty"`
	ArgText          string `json:"arg_text,omitempty"`
	ExecutionMode    string `json:"execution_mode,omitempty"` // "helper" (default) or "in_process"
	ConfirmInProcess bool   `json:"confirm_in_process,omitempty"`
	StagingPath      string `json:"staging_path,omitempty"`
	TimeoutMS        uint32 `json:"timeout_ms,omitempty"`
}

type DotNetNativePEInput struct {
	PayloadB64  string `json:"payload_b64,omitempty"`
	PayloadHex  string `json:"payload_hex,omitempty"`
	PayloadPath string `json:"payload_path,omitempty"`
	ExportName  string `json:"export_name,omitempty"`
	ArgText     string `json:"arg_text,omitempty"`
	StagingPath string `json:"staging_path,omitempty"`
	TimeoutMS   uint32 `json:"timeout_ms,omitempty"`
}

const dotNetNativeHelperVer = "1.0.0"

func isInternalDotNetNativePluginID(pluginID string) bool {
	trimmed := strings.TrimSpace(pluginID)
	return trimmed == assets.PluginIDDotNetNativeLoader || trimmed == assets.PluginIDDotNetNativeHelper
}

func parseCommaNewlineAllowedRoots(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func dotNetActorSource(actor Actor, mcpName string) string {
	if actor.Type == "mcp" {
		return mcpName
	}
	return "dotnet_native"
}

func (s *Service) requireDotNetSite(ctx context.Context, siteID string) error {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(site.Runtime, "dotnet") {
		return &javaexec.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("dotnet_native is only available for dotnet sites (got %q)", site.Runtime),
		}
	}
	return nil
}

func (s *Service) resolveDotNetNativeHelperPayload(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession) ([]byte, error) {
	target, err := s.resolveSiteTargetProfile(ctx, site, pc)
	if err != nil {
		return nil, err
	}
	expectedPath, expectedVariant := assets.SelectDotNetNativeHelperVariant(target)
	keyHash := hex.EncodeToString(keys.Magic[:])

	s.mu.Lock()
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == keyHash && cur.ep == site.Endpoint {
		if cached, ok := cur.dotnetPayloads[assets.PluginIDDotNetNativeHelper]; ok && cached.variantID == expectedVariant && len(cached.payload) > 0 {
			out := append([]byte(nil), cached.payload...)
			s.mu.Unlock()
			return out, nil
		}
	}
	s.mu.Unlock()

	payload, variantID, err := assets.ResolveDotNetNativeHelperPlugin(target)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", expectedPath, err)
	}

	s.mu.Lock()
	cur := s.pluginClients[site.ID]
	if cur == nil || cur.keyHash != keyHash || cur.ep != site.Endpoint {
		cur = newDotNetCachedPluginClient(keyHash, site.Endpoint)
		s.pluginClients[site.ID] = cur
	}
	if cur.dotnetPayloads == nil {
		cur.dotnetPayloads = make(map[string]cachedPluginPayload)
	}
	if existing, ok := cur.dotnetPayloads[assets.PluginIDDotNetNativeHelper]; ok && existing.variantID == variantID && len(existing.payload) > 0 {
		out := append([]byte(nil), existing.payload...)
		s.mu.Unlock()
		return out, nil
	}
	cur.dotnetPayloads[assets.PluginIDDotNetNativeHelper] = cachedPluginPayload{
		variantID: variantID,
		payload:   append([]byte(nil), payload...),
	}
	s.mu.Unlock()
	return payload, nil
}

func (s *Service) invokeDotNetNativeHelper(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	args map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, error) {
	payload, err := s.resolveDotNetNativeHelperPayload(ctx, site, keys, pc)
	if err != nil {
		return nil, err
	}
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultHelperTimeoutMS
	}
	resp, err := pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  assets.PluginIDDotNetNativeHelper,
		PluginVer: dotNetNativeHelperVer,
		Payload:   payload,
		Entry:     "NoOnePlugin",
		Args:      args,
		TimeoutMS: timeoutMS,
	})
	if err != nil {
		return nil, err
	}
	if hostID := ntlvString(resp.Data, "host_id"); hostID != "" || resp.BootInstanceID != "" {
		s.resetDotNetSiteRuntimeOnHostOrBootChange(site.ID, hostID, resp.BootInstanceID)
	}
	return resp, nil
}

func (s *Service) resolveCachedDotNetNativePlatform(ctx context.Context, siteID string) (map[string]string, bool) {
	snapRecord, err := s.store.GetLatestSnapshot(ctx, siteID)
	if err != nil || snapRecord == nil || strings.TrimSpace(snapRecord.BodyJSON) == "" {
		return nil, false
	}
	var snap diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(snapRecord.BodyJSON), &snap); err != nil {
		return nil, false
	}
	osName := snap.Host.OSFamily
	if snap.Host.OSName != nil && strings.TrimSpace(*snap.Host.OSName) != "" {
		osName = strings.TrimSpace(*snap.Host.OSName)
	}
	osArch := strings.TrimSpace(snap.Host.Arch)
	bits := ""
	if snap.Runtime.Bitness != nil && *snap.Runtime.Bitness > 0 {
		bits = strconv.Itoa(*snap.Runtime.Bitness)
	} else {
		switch strings.ToLower(osArch) {
		case "amd64", "x86_64", "x64", "arm64", "aarch64":
			bits = "64"
		case "386", "x86", "i386", "i686":
			bits = "32"
		}
	}
	tgtOS, tgtArch, tgtBits := javaexec.NormalizePlatformTriple(osName, osArch, bits)
	if tgtOS != "linux" && tgtOS != "darwin" && tgtOS != "windows" {
		if family := strings.TrimSpace(snap.Host.OSFamily); family != "" && family != osName {
			tgtOS, tgtArch, tgtBits = javaexec.NormalizePlatformTriple(family, osArch, bits)
			if tgtOS == "linux" || tgtOS == "darwin" || tgtOS == "windows" {
				osName = family
			}
		}
	}
	if (tgtOS != "linux" && tgtOS != "darwin" && tgtOS != "windows") || tgtArch == "" || tgtBits == "" {
		return nil, false
	}
	out := map[string]string{
		"os_name":     osName,
		"os_arch":     osArch,
		"target_os":   tgtOS,
		"target_arch": tgtArch,
		"target_bits": tgtBits,
		"bits":        tgtBits,
	}
	if snap.Filesystem != nil && snap.Filesystem.TempDir != nil && strings.TrimSpace(*snap.Filesystem.TempDir) != "" {
		out["staging_dir"] = strings.TrimSpace(*snap.Filesystem.TempDir)
	}
	return out, true
}

func (s *Service) probeDotNetNativePlatform(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	stagingPath string,
	allowedRoots []string,
) (*session.PluginExecResponse, map[string]string, error) {
	staging := strings.TrimSpace(stagingPath)
	if staging != "" && len(allowedRoots) > 0 {
		if cerr := javaexec.CheckAllowedRoots(staging, allowedRoots); cerr != nil {
			return nil, nil, cerr
		}
	}
	args := map[string]any{"action": []byte("native_probe")}
	if staging != "" {
		args["staging_dir"] = []byte(staging)
	}
	applyAllowedRootsArg(args, allowedRoots)

	resp, err := s.invokeDotNetNativeHelper(ctx, site, keys, pc, args, 15000)
	if err != nil {
		return nil, nil, err
	}
	m := ntlvStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		errCode := firstNonEmpty(resp.ErrorCode, m["error_code"], "probe_failed")
		errMsg := firstNonEmpty(resp.ErrorMessage, m["error_message"], "target probe failed")
		return nil, nil, &javaexec.Error{Code: errCode, Message: errMsg}
	}
	if len(allowedRoots) > 0 {
		remoteStaging := strings.TrimSpace(m["staging_dir"])
		if remoteStaging == "" {
			return nil, nil, &javaexec.Error{Code: "path_not_allowed", Message: "path outside allowed_roots: no staging directory within allowed_roots"}
		}
		if cerr := javaexec.CheckAllowedRoots(remoteStaging, allowedRoots); cerr != nil {
			return nil, nil, cerr
		}
	}
	return resp, m, nil
}

func (s *Service) ProbeDotNetNative(ctx context.Context, actor Actor, siteID string, in DotNetNativeProbeInput) (*DotNetNativeEnvelope, error) {
	actName := "dotnet.native.probe"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_dotnet_native"
	}
	trace := newPluginRunTrace()
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	staging := strings.TrimSpace(in.StagingPath)
	params := map[string]any{"staging_path": staging, "verify_helper": in.VerifyHelper}
	trace.add("prepare", "info", "Preparing .NET native probe", params)
	if err := s.requireDotNetSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, staging, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   ".NET native probe rejected",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	allowedRoots := allowedRootsFromScope(authScope)
	if staging != "" && len(allowedRoots) > 0 {
		if cerr := javaexec.CheckAllowedRoots(staging, allowedRoots); cerr != nil {
			s.logActivityWithDetails(ctx, actor, actName, siteID, staging, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    ".NET native probe staging_path denied outside allowed_roots",
				TargetPath: staging,
				Params:     params,
				AuthScope:  authScope,
				Result:     errorResultDetails(cerr),
			})
			return nil, cerr
		}
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, staging, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   ".NET native probe denied",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	trace.add("dispatch", "info", "Dispatching dotnet.native.helper native_probe", map[string]any{
		"plugin_id":     assets.PluginIDDotNetNativeHelper,
		"verify_helper": in.VerifyHelper,
	})
	started := time.Now()
	resp, probe, err := s.probeDotNetNativePlatform(reqCtx, site, keys, pc, staging, allowedRoots)
	if err != nil {
		code := errorCodeOf(err)
		s.logActivityWithDetails(ctx, actor, actName, site.ID, staging, activityDecisionForExecCode(code), code, &store.ActivityDetails{
			Summary:   ".NET native probe platform check failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	helperBin, platID, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], "")
	if in.VerifyHelper && herr == nil {
		layerArgs := map[string]any{
			"action":        []byte("native_probe"),
			"verify_helper": []byte("1"),
			"helper_bytes":  helperBin,
			"helper_sha256": []byte(helperSHA),
		}
		applyAllowedRootsArg(layerArgs, allowedRoots)
		if staging != "" {
			layerArgs["staging_dir"] = []byte(staging)
		} else if probe["staging_dir"] != "" {
			layerArgs["staging_dir"] = []byte(probe["staging_dir"])
		}
		verifyResp, verr := s.invokeDotNetNativeHelper(reqCtx, site, keys, pc, layerArgs, 20000)
		if verr != nil {
			s.logActivityWithDetails(ctx, actor, actName, site.ID, staging, "allow", errorCodeOf(verr), &store.ActivityDetails{
				Summary:   ".NET native probe verify RPC failed",
				Params:    params,
				AuthScope: authScope,
				Result:    errorResultDetails(verr),
			})
			return nil, verr
		}
		resp = verifyResp
		probe = ntlvStringMap(resp.Data)
		if len(allowedRoots) > 0 {
			if cerr := javaexec.CheckAllowedRoots(strings.TrimSpace(probe["staging_dir"]), allowedRoots); cerr != nil {
				s.logActivityWithDetails(ctx, actor, actName, site.ID, probe["staging_dir"], "deny", "path_not_allowed", &store.ActivityDetails{
					Summary:    ".NET native probe staging_dir denied outside allowed_roots",
					TargetPath: probe["staging_dir"],
					Params:     params,
					AuthScope:  authScope,
					Result:     errorResultDetails(cerr),
				})
				return nil, cerr
			}
		}
	}

	outData := map[string]any{}
	maps.Copy(outData, resp.Data)
	outData["helper_available"] = herr == nil
	outData["helper_platform_id"] = platID
	outData["helper_sha256_embedded"] = helperSHA
	if herr != nil {
		outData["helper_unavailable_reason"] = herr.Error()
	}

	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || probe["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, probe["error_code"], "native_probe_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, probe["error_message"])
	}
	durationMS := time.Since(started).Milliseconds()
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received .NET native probe response", map[string]any{
		"status":           status,
		"platform_id":      platID,
		"helper_available": herr == nil,
		"cache_hit":        resp.CacheHit,
		"duration_ms":      durationMS,
		"error_code":       errCode,
	})
	if status == "ok" {
		trace.add("complete", "success", ".NET native probe completed", map[string]any{
			"platform_id": platID,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET native probe failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	env := &DotNetNativeEnvelope{
		Panel:         javaexec.PanelNative,
		Action:        "probe",
		Source:        dotNetActorSource(actor, "inspect_dotnet_native"),
		PluginID:      assets.PluginIDDotNetNativeLoader,
		LayerID:       assets.PluginIDDotNetNativeHelper,
		PluginVer:     dotNetNativeHelperVer,
		RunID:         trace.runID,
		HostID:        probe["host_id"],
		Status:        status,
		TargetSummary: platID,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          outData,
		Logs:          trace.logs(),
	}
	s.persistDotNetNativeHistory(ctx, site.ID, env, params)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, firstNonEmpty(staging, platID), activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Probed .NET isolated native loader (" + firstNonEmpty(platID, "unknown") + ")",
		Params:    params,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "platform_id": platID, "helper_available": herr == nil, "error_code": errCode},
	})
	return env, nil
}

func (s *Service) ExecuteDotNetNativeShellcode(ctx context.Context, actor Actor, siteID string, in DotNetNativeShellcodeInput) (*DotNetNativeEnvelope, error) {
	actName := "dotnet.native.payload"
	if actor.Type == "mcp" {
		actName = "mcp.execute_dotnet_native_shellcode"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	payloadPath := strings.TrimSpace(in.PayloadPath)
	stagingPath := strings.TrimSpace(in.StagingPath)
	if err := s.requireDotNetSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, payloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   ".NET native payload execution rejected",
			Params:    map[string]any{"payload_path": payloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}

	mode := strings.ToLower(strings.TrimSpace(in.ExecutionMode))
	if mode == "" {
		mode = "helper"
	}
	if mode != "helper" && mode != "in_process" {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "execution_mode must be 'helper' or 'in_process' for .NET native execution"}
	}
	if mode == "in_process" && !in.ConfirmInProcess {
		return nil, &javaexec.Error{Code: "invalid_argument", Message: "confirm_in_process=true is required when execution_mode is 'in_process'"}
	}

	declOS, declArch, declBits := javaexec.NormalizePlatformTriple(in.DeclaredOS, in.DeclaredArch, in.DeclaredBits)
	if declOS == "" || declArch == "" || declBits == "" {
		return nil, &javaexec.Error{Code: "platform_mismatch", Message: "declared_os, declared_arch, and declared_bits are required"}
	}
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultHelperTimeoutMS
	}
	if timeoutMS > javaexec.MaxHelperTimeoutMS {
		timeoutMS = javaexec.MaxHelperTimeoutMS
	}

	allowedRoots := allowedRootsFromScope(authScope)
	for _, p := range []struct{ key, val string }{{"payload_path", payloadPath}, {"staging_path", stagingPath}} {
		if p.val != "" && len(allowedRoots) > 0 {
			if cerr := javaexec.CheckAllowedRoots(p.val, allowedRoots); cerr != nil {
				s.logActivityWithDetails(ctx, actor, actName, siteID, p.val, "deny", "path_not_allowed", &store.ActivityDetails{
					Summary:    ".NET shellcode " + p.key + " denied outside allowed_roots",
					TargetPath: p.val,
					Params:     map[string]any{p.key: p.val},
					AuthScope:  authScope,
					Result:     errorResultDetails(cerr),
					HighRisk:   true,
				})
				return nil, cerr
			}
		}
	}

	var payload []byte
	var err error
	if payloadPath == "" {
		payload, _, err = javaexec.DecodeClassBytes(in.PayloadB64, in.PayloadHex, dotnetexec.MaxAssemblyBytes)
		if err != nil {
			return nil, err
		}
	}

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET native payload execution", map[string]any{
		"execution_mode": mode,
		"declared_os":    declOS,
		"declared_arch":  declArch,
		"declared_bits":  declBits,
		"payload_len":    len(payload),
		"payload_path":   payloadPath,
		"timeout_ms":     timeoutMS,
	})
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, payloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   ".NET native payload execution denied",
			Params:    map[string]any{"payload_path": payloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	probe, usedCachedPlatform := s.resolveCachedDotNetNativePlatform(reqCtx, site.ID)
	if !usedCachedPlatform {
		_, probe, err = s.probeDotNetNativePlatform(reqCtx, site, keys, pc, stagingPath, allowedRoots)
		if err != nil {
			code := errorCodeOf(err)
			s.logActivityWithDetails(ctx, actor, actName, site.ID, firstNonEmpty(stagingPath, payloadPath), activityDecisionForExecCode(code), code, &store.ActivityDetails{
				Summary:   ".NET native payload target probe failed",
				Params:    map[string]any{"execution_mode": mode, "staging_path": stagingPath},
				AuthScope: authScope,
				Result:    errorResultDetails(err),
				HighRisk:  true,
			})
			return nil, err
		}
	}

	tgtOS, tgtArch, tgtBits := javaexec.NormalizePlatformTriple(probe["os_name"], probe["os_arch"], firstNonEmpty(probe["target_bits"], probe["bits"]))
	if tgtOS != declOS || tgtArch != declArch || tgtBits != declBits {
		merr := &javaexec.Error{
			Code:    "platform_mismatch",
			Message: fmt.Sprintf("declared platform %s/%s/%s does not match target %s/%s/%s", declOS, declArch, declBits, tgtOS, tgtArch, tgtBits),
		}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, payloadPath, "allow", merr.Code, &store.ActivityDetails{
			Summary:   ".NET native payload platform mismatch",
			Params:    map[string]any{"declared_os": declOS, "declared_arch": declArch, "declared_bits": declBits},
			AuthScope: authScope,
			Result:    errorResultDetails(merr),
			HighRisk:  true,
		})
		return nil, merr
	}

	layerArgs := map[string]any{
		"action":         []byte("exec_shellcode"),
		"execution_mode": []byte(mode),
		"declared_os":    []byte(declOS),
		"declared_arch":  []byte(declArch),
		"declared_bits":  []byte(declBits),
		"entry_offset":   []byte(strconv.Itoa(in.EntryOffset)),
		"timeout_ms":     []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	if mode == "in_process" {
		layerArgs["confirm_in_process"] = []byte("1")
	} else {
		helperBin, _, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], "")
		if herr != nil {
			nerr := &javaexec.Error{Code: "helper_not_available", Message: herr.Error()}
			s.logActivityWithDetails(ctx, actor, actName, site.ID, payloadPath, "allow", nerr.Code, &store.ActivityDetails{
				Summary:   ".NET native helper binary unavailable",
				Params:    map[string]any{"execution_mode": mode},
				AuthScope: authScope,
				Result:    errorResultDetails(nerr),
				HighRisk:  true,
			})
			return nil, nerr
		}
		if err := s.stageOptionalDotNetNativeBlob(reqCtx, pc, trace, layerArgs, "helper_bytes", "helper_blob_id", helperBin); err != nil {
			return nil, err
		}
		layerArgs["helper_sha256"] = []byte(helperSHA)
	}
	applyAllowedRootsArg(layerArgs, allowedRoots)
	if stagingPath != "" {
		layerArgs["staging_dir"] = []byte(stagingPath)
	} else if probe["staging_dir"] != "" && (!usedCachedPlatform || len(allowedRoots) == 0) {
		layerArgs["staging_dir"] = []byte(probe["staging_dir"])
	}
	if payloadPath != "" {
		layerArgs["payload_path"] = []byte(payloadPath)
	} else {
		if err := s.stageOptionalDotNetNativeBlob(reqCtx, pc, trace, layerArgs, "payload", "payload_blob_id", payload); err != nil {
			return nil, err
		}
	}
	if in.ArgText != "" {
		layerArgs["arg_text"] = []byte(in.ArgText)
	}

	trace.add("dispatch", "info", "Dispatching dotnet.native.helper native execution", map[string]any{
		"plugin_id":      assets.PluginIDDotNetNativeHelper,
		"execution_mode": mode,
		"cached_probe":   usedCachedPlatform,
		"timeout_ms":     timeoutMS,
	})
	started := time.Now()
	resp, err := s.invokeDotNetNativeHelper(reqCtx, site, keys, pc, layerArgs, timeoutMS+6000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, site.ID, payloadPath, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   ".NET native payload execution RPC failed",
			Params:    map[string]any{"execution_mode": mode, "payload_path": payloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}

	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "native_exec_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	durationMS := time.Since(started).Milliseconds()
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received .NET native payload response", map[string]any{
		"status":      status,
		"exit_code":   m["exit_code"],
		"crashed":     m["crashed"],
		"timed_out":   m["timed_out"],
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	if status == "ok" {
		trace.add("complete", "success", ".NET native payload execution completed", map[string]any{
			"exit_code":   m["exit_code"],
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET native payload execution failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	reqSummary := map[string]any{
		"execution_mode":     mode,
		"confirm_in_process": in.ConfirmInProcess,
		"declared_os":        declOS,
		"declared_arch":      declArch,
		"declared_bits":      declBits,
		"payload_path":       payloadPath,
		"payload_len":        len(payload),
	}
	env := &DotNetNativeEnvelope{
		Panel:         javaexec.PanelNative,
		Action:        "shellcode",
		Source:        dotNetActorSource(actor, "execute_dotnet_native_shellcode"),
		PluginID:      assets.PluginIDDotNetNativeLoader,
		LayerID:       assets.PluginIDDotNetNativeHelper,
		PluginVer:     dotNetNativeHelperVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: fmt.Sprintf("%s (%s/%s-%s)", mode, declOS, declArch, declBits),
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     m["truncated"] == "1",
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.persistDotNetNativeHistory(ctx, site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, env.TargetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Executed .NET native shellcode (" + mode + ")",
		Params:    reqSummary,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "exit_code": m["exit_code"], "crashed": m["crashed"], "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}

func (s *Service) ExecuteDotNetNativePE(ctx context.Context, actor Actor, siteID string, in DotNetNativePEInput) (*DotNetNativeEnvelope, error) {
	actName := "dotnet.native.payload"
	if actor.Type == "mcp" {
		actName = "mcp.execute_dotnet_native_pe"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeNativeExecute, nil)
	payloadPath := strings.TrimSpace(in.PayloadPath)
	stagingPath := strings.TrimSpace(in.StagingPath)
	if err := s.requireDotNetSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, payloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   ".NET native PE execution rejected",
			Params:    map[string]any{"payload_path": payloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}

	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultHelperTimeoutMS
	}
	if timeoutMS > javaexec.MaxHelperTimeoutMS {
		timeoutMS = javaexec.MaxHelperTimeoutMS
	}

	allowedRoots := allowedRootsFromScope(authScope)
	for _, p := range []struct{ key, val string }{{"payload_path", payloadPath}, {"staging_path", stagingPath}} {
		if p.val != "" && len(allowedRoots) > 0 {
			if cerr := javaexec.CheckAllowedRoots(p.val, allowedRoots); cerr != nil {
				s.logActivityWithDetails(ctx, actor, actName, siteID, p.val, "deny", "path_not_allowed", &store.ActivityDetails{
					Summary:    ".NET PE " + p.key + " denied outside allowed_roots",
					TargetPath: p.val,
					Params:     map[string]any{p.key: p.val},
					AuthScope:  authScope,
					Result:     errorResultDetails(cerr),
					HighRisk:   true,
				})
				return nil, cerr
			}
		}
	}

	var payload []byte
	var peArch string
	var err error
	if payloadPath == "" {
		payload, _, err = javaexec.DecodeClassBytes(in.PayloadB64, in.PayloadHex, dotnetexec.MaxAssemblyBytes)
		if err != nil {
			return nil, err
		}
		peArch, err = javaexec.DetectPEMachine(payload)
		if err != nil {
			return nil, err
		}
	}

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET native PE execution", map[string]any{
		"payload_path": payloadPath,
		"payload_len":  len(payload),
		"pe_arch":      peArch,
		"export_name":  strings.TrimSpace(in.ExportName),
		"timeout_ms":   timeoutMS,
	})
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, payloadPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   ".NET native PE execution denied",
			Params:    map[string]any{"payload_path": payloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	probe, usedCachedPlatform := s.resolveCachedDotNetNativePlatform(reqCtx, site.ID)
	if !usedCachedPlatform {
		_, probe, err = s.probeDotNetNativePlatform(reqCtx, site, keys, pc, stagingPath, allowedRoots)
		if err != nil {
			code := errorCodeOf(err)
			s.logActivityWithDetails(ctx, actor, actName, site.ID, firstNonEmpty(stagingPath, payloadPath), activityDecisionForExecCode(code), code, &store.ActivityDetails{
				Summary:   ".NET native PE target probe failed",
				Params:    map[string]any{"payload_path": payloadPath, "staging_path": stagingPath},
				AuthScope: authScope,
				Result:    errorResultDetails(err),
				HighRisk:  true,
			})
			return nil, err
		}
	}

	tgtOS, _, _ := javaexec.NormalizePlatformTriple(probe["os_name"], probe["os_arch"], firstNonEmpty(probe["target_bits"], probe["bits"]))
	if tgtOS != "windows" {
		uerr := &javaexec.Error{Code: "unsupported_platform", Message: fmt.Sprintf("Windows PE execution requires a Windows target .NET runtime (detected: %s)", tgtOS)}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, payloadPath, "allow", uerr.Code, &store.ActivityDetails{
			Summary:   "Windows PE rejected on non-Windows .NET target",
			Params:    map[string]any{"target_os": tgtOS, "payload_path": payloadPath},
			AuthScope: authScope,
			Result:    errorResultDetails(uerr),
			HighRisk:  true,
		})
		return nil, uerr
	}

	if peArch == "" && payloadPath != "" {
		inspArgs := map[string]any{
			"action":       []byte("inspect_pe_file"),
			"payload_path": []byte(payloadPath),
		}
		applyAllowedRootsArg(inspArgs, allowedRoots)
		inspResp, ierr := s.invokeDotNetNativeHelper(reqCtx, site, keys, pc, inspArgs, 15000)
		if ierr != nil {
			s.logActivityWithDetails(ctx, actor, actName, site.ID, payloadPath, "allow", errorCodeOf(ierr), &store.ActivityDetails{
				Summary:   "Remote .NET PE inspection RPC failed",
				Params:    map[string]any{"payload_path": payloadPath},
				AuthScope: authScope,
				Result:    errorResultDetails(ierr),
				HighRisk:  true,
			})
			return nil, ierr
		}
		im := ntlvStringMap(inspResp.Data)
		if !inspResp.OK || im["ok"] == "0" {
			perr := &javaexec.Error{
				Code:    firstNonEmpty(inspResp.ErrorCode, im["error_code"], "invalid_payload"),
				Message: firstNonEmpty(inspResp.ErrorMessage, im["error_message"], "failed to inspect remote PE header"),
			}
			s.logActivityWithDetails(ctx, actor, actName, site.ID, payloadPath, activityDecisionForExecCode(perr.Code), perr.Code, &store.ActivityDetails{
				Summary:   "Remote .NET PE inspection rejected",
				Params:    map[string]any{"payload_path": payloadPath},
				AuthScope: authScope,
				Result:    errorResultDetails(perr),
				HighRisk:  true,
			})
			return nil, perr
		}
		peArch = strings.TrimSpace(im["pe_arch"])
	}

	helperBin, platID, helperSHA, herr := assets.ResolveNativeHelperBinary(probe["os_name"], probe["os_arch"], peArch)
	if herr != nil {
		nerr := &javaexec.Error{Code: "helper_not_available", Message: herr.Error()}
		s.logActivityWithDetails(ctx, actor, actName, site.ID, payloadPath, "allow", nerr.Code, &store.ActivityDetails{
			Summary:   "Windows native helper unavailable",
			Params:    map[string]any{"pe_arch": peArch},
			AuthScope: authScope,
			Result:    errorResultDetails(nerr),
			HighRisk:  true,
		})
		return nil, nerr
	}

	layerArgs := map[string]any{
		"action":        []byte("exec_pe"),
		"timeout_ms":    []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
		"helper_sha256": []byte(helperSHA),
	}
	if err := s.stageOptionalDotNetNativeBlob(reqCtx, pc, trace, layerArgs, "helper_bytes", "helper_blob_id", helperBin); err != nil {
		return nil, err
	}
	applyAllowedRootsArg(layerArgs, allowedRoots)
	if stagingPath != "" {
		layerArgs["staging_dir"] = []byte(stagingPath)
	} else if probe["staging_dir"] != "" && (!usedCachedPlatform || len(allowedRoots) == 0) {
		layerArgs["staging_dir"] = []byte(probe["staging_dir"])
	}
	if payloadPath != "" {
		layerArgs["payload_path"] = []byte(payloadPath)
	} else {
		if err := s.stageOptionalDotNetNativeBlob(reqCtx, pc, trace, layerArgs, "payload", "payload_blob_id", payload); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(in.ExportName) != "" {
		layerArgs["export_name"] = []byte(strings.TrimSpace(in.ExportName))
	}
	if in.ArgText != "" {
		layerArgs["arg_text"] = []byte(in.ArgText)
	}

	trace.add("dispatch", "info", "Dispatching dotnet.native.helper exec_pe", map[string]any{
		"plugin_id":    assets.PluginIDDotNetNativeHelper,
		"platform_id":  platID,
		"cached_probe": usedCachedPlatform,
		"timeout_ms":   timeoutMS,
	})
	started := time.Now()
	resp, err := s.invokeDotNetNativeHelper(reqCtx, site, keys, pc, layerArgs, timeoutMS+6000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, site.ID, payloadPath, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   ".NET native PE execution RPC failed",
			Params:    map[string]any{"payload_path": payloadPath, "export_name": in.ExportName, "arg_text": in.ArgText},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	if in.ArgText != "" {
		if resp.Data == nil {
			resp.Data = make(map[string]any)
		}
		if _, exists := resp.Data["arg_text_supported"]; !exists {
			resp.Data["arg_text_supported"] = "0"
		}
		if _, exists := resp.Data["arg_text_note"]; !exists {
			resp.Data["arg_text_note"] = "Helper v1 PE mode only carries export_name in the arg frame; PE command-line arg_text is accepted for compatibility and not forwarded to the PE entrypoint"
		}
	}

	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "pe_exec_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	durationMS := time.Since(started).Milliseconds()
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received .NET native PE response", map[string]any{
		"status":      status,
		"exit_code":   m["exit_code"],
		"crashed":     m["crashed"],
		"timed_out":   m["timed_out"],
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	if status == "ok" {
		trace.add("complete", "success", ".NET native PE execution completed", map[string]any{
			"platform_id": platID,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET native PE execution failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	reqSummary := map[string]any{
		"platform_id":  platID,
		"payload_path": payloadPath,
		"payload_len":  len(payload),
		"export_name":  in.ExportName,
	}
	if in.ArgText != "" {
		reqSummary["arg_text"] = in.ArgText
	}
	env := &DotNetNativeEnvelope{
		Panel:         javaexec.PanelNative,
		Action:        "pe",
		Source:        dotNetActorSource(actor, "execute_dotnet_native_pe"),
		PluginID:      assets.PluginIDDotNetNativeLoader,
		LayerID:       assets.PluginIDDotNetNativeHelper,
		PluginVer:     dotNetNativeHelperVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: firstNonEmpty(in.ExportName, payloadPath, platID),
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     m["truncated"] == "1",
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.persistDotNetNativeHistory(ctx, site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, env.TargetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Executed Windows PE via .NET isolated helper",
		Params:    reqSummary,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "exit_code": m["exit_code"], "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}
