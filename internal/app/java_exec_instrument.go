package app

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/javacontainer"
	"noone/internal/javaexec"
	"noone/internal/store"
)

type JavaInstrumentStatusInput struct {
	StagingPath string `json:"staging_path,omitempty"`
}

type JavaInstrumentActionInput struct {
	Action             string   `json:"action"`            // bootstrap | jpms_open | hotswap | redefine | transformers_list | transformers_remove
	Channel            string   `json:"channel,omitempty"` // auto | attach | jvmti_jna
	StagingPath        string   `json:"staging_path,omitempty"`
	Module             string   `json:"module,omitempty"`
	Package            string   `json:"package,omitempty"`
	Packages           []string `json:"packages,omitempty"`
	TargetClass        string   `json:"target_class,omitempty"`
	ClassName          string   `json:"class_name,omitempty"`
	Name               string   `json:"name,omitempty"`
	LoaderID           string   `json:"loader_id,omitempty"`
	ClassBytesB64      string   `json:"class_bytes_b64,omitempty"`
	ClassBytesHex      string   `json:"class_bytes_hex,omitempty"`
	ArtifactID         string   `json:"artifact_id,omitempty"`
	TransformerHash    string   `json:"transformer_hash,omitempty"`
	RetransformClasses []string `json:"retransform_classes,omitempty"`
	Force              bool     `json:"force,omitempty"`
	TimeoutMS          uint32   `json:"timeout_ms,omitempty"`
}

func (s *Service) InspectJavaInstrumentation(ctx context.Context, actor Actor, siteID string, in JavaInstrumentStatusInput) (*JavaExecEnvelope, error) {
	actName := "java.code_exec.instrument.status"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_java_instrumentation"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	params := map[string]any{"action": "status"}
	if strings.TrimSpace(in.StagingPath) != "" {
		params["staging_path"] = strings.TrimSpace(in.StagingPath)
	}
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, "status", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java instrumentation status rejected",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, "status", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java instrumentation status denied",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()

	allowedRoots := allowedRootsFromScope(authScope)
	layerArgs := map[string]any{"action": []byte("status")}
	applyAllowedRootsArg(layerArgs, allowedRoots)
	trace := newPluginRunTrace()
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.InstrumentLayerID, javaexec.InstrumentPluginVer, layerArgs, 15000)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, "status", "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java instrumentation status RPC failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}

	m := ntlvStringMap(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "instrument_status_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelInstrument,
		Action:        "status",
		Source:        actorSource(actor, "inspect_java_instrumentation"),
		PluginID:      javaexec.InstrumentPluginID,
		LayerID:       javaexec.InstrumentLayerID,
		PluginVer:     javaexec.InstrumentPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: firstNonEmpty(m["control_kind"], "none"),
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, env.TargetSummary, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Inspected Java instrumentation runtime state (" + env.TargetSummary + ")",
		Params:    params,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "control_kind": m["control_kind"], "channel": m["channel"], "error_code": errCode},
	})
	return env, nil
}

func (s *Service) ManageJavaInstrumentation(ctx context.Context, actor Actor, siteID string, in JavaInstrumentActionInput) (*JavaExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "bootstrap"
	}
	if action == "redefine" {
		action = "hotswap"
	}
	actName := "java.code_exec.instrument." + action
	if actor.Type == "mcp" {
		actName = "mcp.manage_java_instrumentation"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	reqSummary := map[string]any{
		"action":       action,
		"channel":      strings.TrimSpace(in.Channel),
		"module":       strings.TrimSpace(in.Module),
		"package":      strings.TrimSpace(in.Package),
		"class_name":   strings.TrimSpace(in.ClassName),
		"staging_path": strings.TrimSpace(in.StagingPath),
	}
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, action, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java instrumentation action rejected",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}

	allowedRoots := allowedRootsFromScope(authScope)
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = 30000
	}
	if timeoutMS > javaexec.MaxExecTimeoutMS {
		timeoutMS = javaexec.MaxExecTimeoutMS
	}

	layerArgs := map[string]any{"action": []byte(action)}
	applyAllowedRootsArg(layerArgs, allowedRoots)
	var targetSummary string
	var hotswapBytes []byte

	switch action {
	case "bootstrap":
		ch, cerr := javaexec.NormalizeInstrumentChannel(in.Channel)
		if cerr != nil {
			return nil, cerr
		}
		if sp := strings.TrimSpace(in.StagingPath); sp != "" {
			if len(allowedRoots) > 0 {
				if rerr := javaexec.CheckAllowedRoots(sp, allowedRoots); rerr != nil {
					s.logActivityWithDetails(ctx, actor, actName, siteID, sp, "deny", "path_not_allowed", &store.ActivityDetails{
						Summary:    "Instrumentation bootstrap staging_path denied outside allowed_roots",
						TargetPath: sp,
						Params:     reqSummary,
						AuthScope:  authScope,
						Result:     errorResultDetails(rerr),
						HighRisk:   true,
					})
					return nil, rerr
				}
			}
			layerArgs["staging_path"] = []byte(sp)
		}
		layerArgs["channel"] = []byte(ch)
		targetSummary = "bootstrap:" + ch

	case "jpms_open":
		if m := strings.TrimSpace(in.Module); m != "" {
			layerArgs["module"] = []byte(m)
		}
		if tc := strings.TrimSpace(in.TargetClass); tc != "" {
			layerArgs["target_class"] = []byte(tc)
		}
		if p := strings.TrimSpace(in.Package); p != "" {
			layerArgs["package"] = []byte(p)
		} else if len(in.Packages) > 0 {
			layerArgs["package"] = []byte(strings.Join(in.Packages, ","))
		}
		targetSummary = firstNonEmpty(strings.TrimSpace(in.Module), strings.TrimSpace(in.TargetClass), "defaults")

	case "transformers_list":
		targetSummary = "transformers_list"

	case "transformers_remove":
		clsName := strings.TrimSpace(in.ClassName)
		compName := strings.TrimSpace(in.Name)
		hash := strings.TrimSpace(in.TransformerHash)
		if clsName == "" && compName == "" && hash == "" {
			return nil, &javaexec.Error{Code: "invalid_argument", Message: "class_name, name, or transformer_hash is required for transformers_remove"}
		}
		if clsName != "" {
			layerArgs["class_name"] = []byte(clsName)
		}
		if compName != "" {
			layerArgs["name"] = []byte(compName)
		}
		if hash != "" {
			layerArgs["transformer_hash"] = []byte(hash)
		}
		if len(in.RetransformClasses) > 0 {
			layerArgs["retransform_classes"] = []byte(strings.Join(in.RetransformClasses, ","))
		}
		if in.Force {
			layerArgs["force"] = []byte("1")
		}
		targetSummary = firstNonEmpty(clsName, compName, hash)

	case "hotswap":
		clsName := strings.TrimSpace(in.ClassName)
		if clsName == "" {
			return nil, &javaexec.Error{Code: "invalid_argument", Message: "class_name is required for hotswap"}
		}
		var err error
		if strings.TrimSpace(in.ClassBytesB64) != "" || strings.TrimSpace(in.ClassBytesHex) != "" {
			hotswapBytes, _, err = javaexec.DecodeClassBytes(in.ClassBytesB64, in.ClassBytesHex, javaexec.MaxBytecodeTotalBytes)
			if err != nil {
				return nil, err
			}
		} else if artID := strings.TrimSpace(in.ArtifactID); artID != "" {
			hotswapBytes, err = s.resolveArtifactClassBytes(siteID, artID, clsName)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, &javaexec.Error{Code: "invalid_argument", Message: "class_bytes_b64, class_bytes_hex, or artifact_id is required for hotswap"}
		}
		if len(hotswapBytes) < 8 || binary.BigEndian.Uint32(hotswapBytes[0:4]) != 0xCAFEBABE {
			return nil, &javaexec.Error{Code: "invalid_class_bytes", Message: "payload is not a valid JVM .class file"}
		}
		layerArgs["class_name"] = []byte(clsName)
		if lid := strings.TrimSpace(in.LoaderID); lid != "" {
			layerArgs["loader_id"] = []byte(lid)
		}
		targetSummary = clsName

	default:
		return nil, &javaexec.Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported instrument action %q", action)}
	}

	trace := newPluginRunTrace()
	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+10*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, targetSummary, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java instrumentation action denied",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	defer call.cancel()

	if action == "hotswap" && len(hotswapBytes) > 0 {
		if len(hotswapBytes) > javaexec.MaxBytecodeInlineBytes {
			uid, uerr := s.uploadChunkedToHost(call.ctx, call.site, call.keys, call.sess, "hotswap", hotswapBytes, timeoutMS)
			if uerr != nil {
				s.logActivityWithDetails(ctx, actor, actName, call.site.ID, targetSummary, "allow", errorCodeOf(uerr), &store.ActivityDetails{
					Summary:   "HotSwap chunked upload failed",
					Params:    reqSummary,
					AuthScope: authScope,
					Result:    errorResultDetails(uerr),
					HighRisk:  true,
				})
				return nil, uerr
			}
			layerArgs["upload_id"] = []byte(uid)
			trace.add("artifact", "info", "Uploaded chunked class bytes for HotSwap", map[string]any{"upload_id": uid, "bytes_len": len(hotswapBytes)})
		} else {
			layerArgs["class_bytes"] = hotswapBytes
		}
	}

	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.InstrumentLayerID, javaexec.InstrumentPluginVer, layerArgs, timeoutMS)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, call.site.ID, targetSummary, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java instrumentation RPC failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}

	m := ntlvStringMap(resp.Data)
	if action == "bootstrap" && (!resp.OK || m["ok"] == "0") && m["error_code"] == "jna_not_installed" {
		trace.add("prepare", "info", "Auto-installing slim JNA runtime for JVMTI/native attach bootstrap", nil)
		jnaEnv, jnaErr := s.ManageJavaJNATool(call.ctx, actor, call.site.ID, JavaJNARuntimeInput{
			Action:      "install",
			StagingPath: strings.TrimSpace(in.StagingPath),
		})
		if jnaErr != nil {
			if code, ok := javaexec.IsErrorCode(jnaErr); ok && code == "path_not_allowed" {
				return nil, jnaErr
			}
		} else if jnaEnv != nil && jnaEnv.Status == "ok" {
			resp, err = s.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javaexec.InstrumentLayerID, javaexec.InstrumentPluginVer, layerArgs, timeoutMS)
			if err != nil {
				return nil, err
			}
			m = ntlvStringMap(resp.Data)
		}
	}

	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "instrument_action_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: firstNonEmpty(errMsg, "path outside allowed_roots")}
			s.logActivityWithDetails(ctx, actor, actName, call.site.ID, targetSummary, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    "Java instrumentation action denied outside allowed_roots",
				TargetPath: targetSummary,
				Params:     reqSummary,
				AuthScope:  authScope,
				Result:     errorResultDetails(pErr),
				HighRisk:   true,
			})
			return nil, pErr
		}
	}

	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelInstrument,
		Action:        action,
		Source:        actorSource(actor, "manage_java_instrumentation"),
		PluginID:      javaexec.InstrumentPluginID,
		LayerID:       javaexec.InstrumentLayerID,
		PluginVer:     javaexec.InstrumentPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      m["layer_cache_hit"] == "1",
		DurationMS:    time.Since(started).Milliseconds(),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          resp.Data,
		Logs:          trace.logs(),
	}
	if action != "transformers_list" {
		s.persistJavaExecHistory(call.site.ID, env, reqSummary)
	}
	s.logActivityWithDetails(ctx, actor, actName, call.site.ID, targetSummary, decisionForJavaExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Java instrumentation " + action + " (" + targetSummary + ")",
		Params:    reqSummary,
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "channel": m["channel"], "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}

func (s *Service) resolveArtifactClassBytes(siteID, artifactID, className string) ([]byte, error) {
	art, ok := s.lookupJavaExecArtifact(siteID, artifactID)
	if !ok || art == nil {
		return nil, &javaexec.Error{Code: "not_found", Message: "compiled artifact not found or expired: " + artifactID}
	}
	for i := range art.Classes {
		if art.Classes[i].ClassName == className || art.Classes[i].SimpleName == className {
			raw, err := base64.StdEncoding.DecodeString(art.Classes[i].ClassBytesB64)
			if err != nil {
				return nil, fmt.Errorf("decode artifact class %s: %w", className, err)
			}
			return raw, nil
		}
	}
	if len(art.Classes) == 1 {
		raw, err := base64.StdEncoding.DecodeString(art.Classes[0].ClassBytesB64)
		if err != nil {
			return nil, fmt.Errorf("decode artifact class %s: %w", art.Classes[0].ClassName, err)
		}
		return raw, nil
	}
	return nil, &javaexec.Error{Code: "not_found", Message: fmt.Sprintf("class %q not found in artifact %s", className, artifactID)}
}

// ==================== M5 Container Collaboration Helpers ====================

// HasActiveJavaExecHost reports whether siteID currently has a staged java.code_exec.host session.
func (s *Service) HasActiveJavaExecHost(siteID string) bool {
	if siteID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.pluginClients[siteID]
	return cur != nil && cur.codeExecHostID != ""
}

// InspectJavaInstrumentTransformers queries java.code_exec.instrument for active ClassFileTransformers
// in javacontainer.SnapshotResponse format. If Instrumentation is not yet initialized on the host,
// it returns (nil, nil) so container inspection degrades gracefully without triggering disk bootstrap.
func (s *Service) InspectJavaInstrumentTransformers(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
) (*javacontainer.SnapshotResponse, error) {
	if site == nil || pc == nil {
		return nil, nil
	}
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javaexec.InstrumentLayerID, javaexec.InstrumentPluginVer, map[string]any{
		"action":           []byte("transformers_list"),
		"container_format": []byte("1"),
	}, 12000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		if m["error_code"] == "instrumentation_required" || m["error_code"] == "capability_unavailable" {
			return nil, nil
		}
		return nil, &javaexec.Error{
			Code:    firstNonEmpty(resp.ErrorCode, m["error_code"], "instrument_list_failed"),
			Message: firstNonEmpty(resp.ErrorMessage, m["error_message"]),
		}
	}
	return javacontainer.DecodeResponseData(resp.Data, time.Since(started).Milliseconds())
}

// MergeJavaContainerWithInstrumentTransformers merges an existing container snapshot with
// transformers discovered via java.code_exec.instrument when an active java.code_exec.host exists.
func (s *Service) MergeJavaContainerWithInstrumentTransformers(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	base *javacontainer.SnapshotResponse,
) *javacontainer.SnapshotResponse {
	if site == nil || !s.HasActiveJavaExecHost(site.ID) {
		return base
	}
	extra, err := s.InspectJavaInstrumentTransformers(ctx, site, keys, pc)
	if err != nil || extra == nil || len(extra.Components) == 0 {
		return base
	}
	if base == nil {
		return javacontainer.AnalyzeAndSummarize(extra)
	}
	return javacontainer.MergeSnapshots(base, extra)
}

// RemoveJavaInstrumentTransformer removes a ClassFileTransformer via java.code_exec.instrument
// and returns the refreshed javacontainer.SnapshotResponse.
func (s *Service) RemoveJavaInstrumentTransformer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	req javacontainer.RemoveRequest,
) (*javacontainer.SnapshotResponse, error) {
	norm, err := javacontainer.ValidateRemoveRequest(req)
	if err != nil {
		return nil, err
	}
	layerArgs := map[string]any{
		"action":           []byte("transformers_remove"),
		"container_format": []byte("1"),
	}
	if norm.ClassName != "" {
		layerArgs["class_name"] = []byte(norm.ClassName)
	}
	if norm.Name != "" {
		layerArgs["name"] = []byte(norm.Name)
	}
	if len(norm.RetransformClasses) > 0 {
		layerArgs["retransform_classes"] = []byte(strings.Join(norm.RetransformClasses, ","))
	}
	if norm.Force {
		layerArgs["force"] = []byte("1")
	}
	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javaexec.InstrumentLayerID, javaexec.InstrumentPluginVer, layerArgs, 15000)
	if err != nil {
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		return nil, &javacontainer.Error{
			Code:    firstNonEmpty(resp.ErrorCode, m["error_code"], "remove_failed"),
			Message: firstNonEmpty(resp.ErrorMessage, m["error_message"], "transformer removal failed"),
		}
	}
	// Ensure integer parsing sanity for removed_count if present.
	if rcStr := strings.TrimSpace(m["removed_count"]); rcStr != "" {
		_, _ = strconv.Atoi(rcStr)
	}
	return javacontainer.DecodeResponseData(resp.Data, time.Since(started).Milliseconds())
}
