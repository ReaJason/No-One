package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/fsmanager"
	"noone/internal/javaclass"
	"noone/internal/javaexec"
	"noone/internal/javainspector"
	"noone/internal/store"
)

// JavaInspectorEnvelope is the unified response envelope across all Java Inspector panels.
type JavaInspectorEnvelope struct {
	EntryID         string              `json:"entry_id,omitempty"`
	Panel           string              `json:"panel"`
	Action          string              `json:"action"`
	PluginID        string              `json:"plugin_id"`
	LayerID         string              `json:"layer_id,omitempty"`
	PluginVer       string              `json:"plugin_ver"`
	RunID           string              `json:"run_id,omitempty"`
	Status          string              `json:"status"` // ok | error
	CacheHit        bool                `json:"cache_hit"`
	StartedAt       string              `json:"started_at,omitempty"`
	FinishedAt      string              `json:"finished_at,omitempty"`
	DurationMS      int64               `json:"duration_ms"`
	Truncated       bool                `json:"truncated"`
	TruncatedReason string              `json:"truncated_reason,omitempty"`
	ErrorCode       string              `json:"error_code,omitempty"`
	ErrorMessage    string              `json:"error_message,omitempty"`
	Data            any                 `json:"data,omitempty"`
	Logs            []PluginRunLogEntry `json:"logs,omitempty"`
}

var resolveJavaInspectorLayerOverride func(layerID string) ([]byte, error)

func (s *Service) resolveJavaInspectorLayerPayload(site *store.Site, keys envelope.DerivedKeys, layerID string) ([]byte, string, error) {
	variantID := javainspector.VariantForLayer(layerID)
	if variantID == "" {
		return nil, "", &javainspector.Error{Code: "invalid_input", Message: "unknown java.inspector layer: " + layerID}
	}
	var rawPayload []byte
	if resolveJavaInspectorLayerOverride != nil {
		ov, oerr := resolveJavaInspectorLayerOverride(layerID)
		if oerr != nil {
			return nil, "", oerr
		}
		rawPayload = ov
	}
	if len(rawPayload) == 0 {
		resolved, err := assets.ResolvePluginVariantByID(assets.PluginIDJavaInspector, "java", variantID)
		if err != nil {
			return nil, "", err
		}
		rawPayload = resolved.Payload
	}
	if layerID == javainspector.PluginID {
		// Probe plugin runs inline (cache: false) so randomization per site isn't cached permanently in target LRU.
		renamed, _, rerr := javaclass.RandomizeClassName(rawPayload, "Plugin")
		if rerr != nil {
			return nil, "", fmt.Errorf("randomize java.inspector probe: %w", rerr)
		}
		return renamed, variantID, nil
	}

	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
		if cached, ok := cur.javaPayloads[layerID]; ok && cached.variantID == variantID && len(cached.payload) > 0 {
			out := append([]byte(nil), cached.payload...)
			s.mu.Unlock()
			return out, variantID, nil
		}
	}
	s.mu.Unlock()

	renamed, _, err := javaclass.RandomizeClassName(rawPayload, "Plugin")
	if err != nil {
		return nil, "", fmt.Errorf("randomize java.inspector layer %s: %w", layerID, err)
	}

	s.mu.Lock()
	cur := s.ensureCachedPluginClientLocked(site, kh)
	if existing, ok := cur.javaPayloads[layerID]; ok && existing.variantID == variantID && len(existing.payload) > 0 {
		out := append([]byte(nil), existing.payload...)
		s.mu.Unlock()
		return out, variantID, nil
	}
	cur.javaPayloads[layerID] = cachedPluginPayload{
		variantID: variantID,
		payload:   append([]byte(nil), renamed...),
	}
	s.mu.Unlock()
	return renamed, variantID, nil
}

func (s *Service) persistJavaInspectorHistory(siteID string, env *JavaInspectorEnvelope, targetSummary string, reqObj any) {
	if s.store == nil || siteID == "" || env == nil {
		return
	}
	if env.EntryID == "" {
		env.EntryID = newID("jinsp")
	}
	var reqRaw, respRaw json.RawMessage
	if reqObj != nil {
		if b, err := json.Marshal(reqObj); err == nil {
			reqRaw = b
		}
	}
	if b, err := json.Marshal(env); err == nil {
		respRaw = b
	}
	entry := store.JavaInspectorHistoryEntry{
		ID:              env.EntryID,
		SiteID:          siteID,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339Nano),
		Panel:           env.Panel,
		Action:          env.Action,
		PluginID:        env.PluginID,
		LayerID:         env.LayerID,
		PluginVer:       env.PluginVer,
		RunID:           env.RunID,
		Status:          env.Status,
		TargetSummary:   summarizeText(targetSummary, 160),
		CacheHit:        env.CacheHit,
		DurationMS:      env.DurationMS,
		Truncated:       env.Truncated,
		TruncatedReason: env.TruncatedReason,
		ErrorCode:       env.ErrorCode,
		ErrorMessage:    env.ErrorMessage,
		Request:         reqRaw,
		Response:        respRaw,
	}
	if _, err := s.store.AppendJavaInspectorHistory(context.Background(), entry, store.DefaultJavaInspectorHistoryLimit); err != nil {
		log.Printf("app: persist java inspector history for %s: %v", siteID, err)
	}
}

func (s *Service) ListJavaInspectorHistory(ctx context.Context, siteID string, query store.JavaInspectorHistoryQuery) ([]store.JavaInspectorHistoryEntry, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(site.Runtime, "java") {
		return nil, &javainspector.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("java.inspector is only available for java sites (got %q)", site.Runtime),
		}
	}
	return s.store.ListJavaInspectorHistory(ctx, siteID, query)
}

type javaInspectorExecSpec struct {
	Panel         string
	Action        string
	ActivityName  string
	RequiredScope string
	HighRisk      bool
	PluginID      string
	LayerID       string
	PluginVer     string
	ForceInline   bool
	TimeoutMS     uint32
	TargetSummary string
	RequestBody   any
	Args          map[string]any
	Decode        func(data map[string]any) (decoded any, truncated bool, truncatedReason string, err error)
}

func (s *Service) runJavaInspectorLayer(ctx context.Context, actor Actor, siteID string, spec javaInspectorExecSpec) (*JavaInspectorEnvelope, error) {
	if spec.PluginID == "" {
		spec.PluginID = javainspector.PluginID
	}
	if spec.PluginVer == "" {
		spec.PluginVer = javainspector.PluginVer
	}
	if spec.TimeoutMS == 0 {
		spec.TimeoutMS = javainspector.DefaultReadTimeoutMS
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, spec.RequiredScope, nil)
	trace := newPluginRunTrace()
	trace.add("prepare", "info", fmt.Sprintf("Preparing Java Inspector %s.%s", spec.Panel, spec.Action), map[string]any{
		"plugin_id":  spec.PluginID,
		"layer_id":   spec.LayerID,
		"plugin_ver": spec.PluginVer,
		"inline":     spec.ForceInline,
		"timeout_ms": spec.TimeoutMS,
	})

	preSite, preErr := s.store.GetSite(ctx, siteID)
	if preErr != nil {
		s.logActivityWithDetails(ctx, actor, spec.ActivityName, siteID, spec.TargetSummary, "deny", errorCodeOf(preErr), &store.ActivityDetails{
			Summary:    fmt.Sprintf("Java Inspector %s.%s site lookup failed", spec.Panel, spec.Action),
			Params:     map[string]any{"panel": spec.Panel, "action": spec.Action, "request": spec.RequestBody},
			TargetPath: spec.TargetSummary,
			AuthScope:  authScope,
			Result:     errorResultDetails(preErr),
			HighRisk:   spec.HighRisk,
		})
		return nil, preErr
	}
	if !strings.EqualFold(preSite.Runtime, "java") {
		uErr := &javainspector.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("java.inspector is only available for java sites (got %q)", preSite.Runtime),
		}
		s.logActivityWithDetails(ctx, actor, spec.ActivityName, preSite.ID, spec.TargetSummary, "deny", uErr.Code, &store.ActivityDetails{
			Summary:   fmt.Sprintf("Java Inspector %s.%s rejected for non-Java site", spec.Panel, spec.Action),
			Params:    map[string]any{"panel": spec.Panel, "action": spec.Action, "runtime": preSite.Runtime},
			AuthScope: authScope,
			Result:    errorResultDetails(uErr),
			HighRisk:  spec.HighRisk,
		})
		return nil, uErr
	}

	callTimeout := max(s.fileTimeout, time.Duration(spec.TimeoutMS)*time.Millisecond+15*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, callTimeout)
	if err != nil {
		trace.add("error", "error", "Failed to acquire remote plugin client", map[string]any{"error_code": errorCodeOf(err), "error_message": err.Error()})
		failEnv := &JavaInspectorEnvelope{
			Panel:        spec.Panel,
			Action:       spec.Action,
			PluginID:     spec.PluginID,
			LayerID:      spec.LayerID,
			PluginVer:    spec.PluginVer,
			RunID:        trace.runID,
			Status:       "error",
			StartedAt:    trace.startedAtText(),
			FinishedAt:   trace.finishedAtText(),
			ErrorCode:    errorCodeOf(err),
			ErrorMessage: err.Error(),
			Logs:         trace.logs(),
		}
		s.persistJavaInspectorHistory(preSite.ID, failEnv, spec.TargetSummary, spec.RequestBody)
		s.logActivityWithDetails(ctx, actor, spec.ActivityName, preSite.ID, spec.TargetSummary, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    fmt.Sprintf("Java Inspector %s.%s denied or failed", spec.Panel, spec.Action),
			Params:     map[string]any{"panel": spec.Panel, "action": spec.Action, "request": spec.RequestBody},
			TargetPath: spec.TargetSummary,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   spec.HighRisk,
		})
		return failEnv, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	var (
		resp      *session.PluginExecResponse
		execStart time.Time
		decodeFn  = spec.Decode
	)
	if spec.ForceInline {
		kh := hex.EncodeToString(keys.Magic[:])
		s.mu.Lock()
		cur := s.pluginClients[site.ID]
		hostResident := cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint && cur.codeExecHostID != ""
		s.mu.Unlock()

		if hostResident {
			trace.add("artifact", "info", "Reusing resident java.code_exec.host for inspector probe", map[string]any{
				"plugin_id":  spec.PluginID,
				"layer_id":   assets.PluginIDJavaCodeExecHost,
				"plugin_ver": spec.PluginVer,
				"inline":     false,
			})
			trace.add("dispatch", "info", "Dispatching inspector probe via resident host", map[string]any{
				"layer_id":   assets.PluginIDJavaCodeExecHost,
				"timeout_ms": spec.TimeoutMS,
			})
			decodeFn = decodeHostProbeForInspector
			execStart = time.Now()
			resp, err = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{"action": []byte("probe")}, spec.TimeoutMS)
		} else {
			payload, variantID, pErr := s.resolveJavaInspectorLayerPayload(site, keys, spec.LayerID)
			if pErr != nil {
				trace.add("error", "error", "Failed to resolve plugin artifact", map[string]any{"error_code": errorCodeOf(pErr), "error_message": pErr.Error()})
				failEnv := &JavaInspectorEnvelope{
					Panel:        spec.Panel,
					Action:       spec.Action,
					PluginID:     spec.PluginID,
					LayerID:      spec.LayerID,
					PluginVer:    spec.PluginVer,
					RunID:        trace.runID,
					Status:       "error",
					StartedAt:    trace.startedAtText(),
					FinishedAt:   trace.finishedAtText(),
					ErrorCode:    errorCodeOf(pErr),
					ErrorMessage: pErr.Error(),
					Logs:         trace.logs(),
				}
				s.persistJavaInspectorHistory(site.ID, failEnv, spec.TargetSummary, spec.RequestBody)
				s.logActivityWithDetails(ctx, actor, spec.ActivityName, site.ID, spec.TargetSummary, "allow", errorCodeOf(pErr), &store.ActivityDetails{
					Summary:   fmt.Sprintf("Java Inspector %s.%s artifact error", spec.Panel, spec.Action),
					Params:    map[string]any{"panel": spec.Panel, "action": spec.Action, "layer_id": spec.LayerID},
					AuthScope: authScope,
					Result:    errorResultDetails(pErr),
					HighRisk:  spec.HighRisk,
				})
				return failEnv, pErr
			}
			trace.add("artifact", "info", "Plugin artifact ready", map[string]any{
				"plugin_id":     spec.PluginID,
				"layer_id":      spec.LayerID,
				"plugin_ver":    spec.PluginVer,
				"variant":       variantID,
				"payload_bytes": len(payload),
				"cache":         false,
			})
			trace.add("dispatch", "info", "Dispatching inspector request to target JVM", map[string]any{
				"layer_id":   spec.LayerID,
				"timeout_ms": spec.TimeoutMS,
				"inline":     true,
			})
			execStart = time.Now()
			resp, err = pc.InvokePlugin(reqCtx, session.PluginExecRequest{
				PluginID:    spec.LayerID,
				PluginVer:   spec.PluginVer,
				Payload:     payload,
				ForceInline: true,
				Args:        spec.Args,
				TimeoutMS:   spec.TimeoutMS,
			})
		}
	} else {
		if spec.PluginID == assets.PluginIDMemoryDump && spec.PluginVer == "" {
			spec.PluginVer = javainspector.MemoryDumpPluginVer
		}
		trace.add("artifact", "info", "Staging inspector layer inside java.code_exec.host", map[string]any{
			"plugin_id":  spec.PluginID,
			"layer_id":   spec.LayerID,
			"plugin_ver": spec.PluginVer,
			"cache":      true,
		})
		trace.add("dispatch", "info", "Dispatching inspector layer request via java.code_exec.host", map[string]any{
			"layer_id":   spec.LayerID,
			"timeout_ms": spec.TimeoutMS,
			"inline":     false,
		})
		execStart = time.Now()
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, spec.LayerID, spec.PluginVer, spec.Args, spec.TimeoutMS)
	}
	wallMS := time.Since(execStart).Milliseconds()

	env := &JavaInspectorEnvelope{
		Panel:      spec.Panel,
		Action:     spec.Action,
		PluginID:   spec.PluginID,
		LayerID:    spec.LayerID,
		PluginVer:  spec.PluginVer,
		RunID:      trace.runID,
		StartedAt:  trace.startedAtText(),
		DurationMS: wallMS,
	}

	if err != nil {
		trace.add("response", "error", "Target RPC failed", map[string]any{"error_code": errorCodeOf(err), "error_message": err.Error(), "duration_ms": wallMS})
		trace.add("error", "error", "Java Inspector execution failed", map[string]any{"error_code": errorCodeOf(err)})
		env.Status = "error"
		env.ErrorCode = errorCodeOf(err)
		env.ErrorMessage = err.Error()
		env.FinishedAt = trace.finishedAtText()
		env.Logs = trace.logs()
		s.persistJavaInspectorHistory(site.ID, env, spec.TargetSummary, spec.RequestBody)
		s.logActivityWithDetails(ctx, actor, spec.ActivityName, site.ID, spec.TargetSummary, "allow", env.ErrorCode, &store.ActivityDetails{
			Summary:    fmt.Sprintf("Java Inspector %s.%s failed", spec.Panel, spec.Action),
			Params:     map[string]any{"panel": spec.Panel, "action": spec.Action, "request": spec.RequestBody},
			TargetPath: spec.TargetSummary,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   spec.HighRisk,
		})
		return env, err
	}

	env.CacheHit = strings.TrimSpace(ntlv.ScalarString(resp.Data["layer_cache_hit"])) == "1" || resp.CacheHit
	if resp.DurationMS > 0 {
		env.DurationMS = resp.DurationMS
	}

	if !resp.OK {
		pErr := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		trace.add("response", "error", "Target returned plugin error", map[string]any{"error_code": pErr.Code, "error_message": pErr.Detail, "duration_ms": env.DurationMS})
		trace.add("error", "error", "Java Inspector execution failed", map[string]any{"error_code": pErr.Code})
		env.Status = "error"
		env.ErrorCode = pErr.Code
		env.ErrorMessage = pErr.Error()
		env.FinishedAt = trace.finishedAtText()
		env.Logs = trace.logs()
		s.persistJavaInspectorHistory(site.ID, env, spec.TargetSummary, spec.RequestBody)
		s.logActivityWithDetails(ctx, actor, spec.ActivityName, site.ID, spec.TargetSummary, "allow", env.ErrorCode, &store.ActivityDetails{
			Summary:    fmt.Sprintf("Java Inspector %s.%s plugin error", spec.Panel, spec.Action),
			Params:     map[string]any{"panel": spec.Panel, "action": spec.Action, "request": spec.RequestBody},
			TargetPath: spec.TargetSummary,
			AuthScope:  authScope,
			Result:     errorResultDetails(pErr),
			HighRisk:   spec.HighRisk,
		})
		return env, pErr
	}

	decoded, trunc, truncReason, decErr := decodeFn(resp.Data)
	if decErr != nil {
		errCode := errorCodeOf(decErr)
		errMsg := decErr.Error()
		var errData any
		if je, ok := errors.AsType[*javainspector.Error](decErr); ok {
			errMsg = je.Message
			if len(je.Details) > 0 {
				errData = je.Details
			}
		}
		decision := "allow"
		if errCode == "permission_denied" || errCode == "protected_thread" {
			decision = "deny"
		}
		trace.add("response", "error", "Target returned error result", map[string]any{"error_code": errCode, "error_message": errMsg, "duration_ms": env.DurationMS})
		trace.add("error", "error", "Java Inspector action failed", map[string]any{"error_code": errCode})
		env.Status = "error"
		env.ErrorCode = errCode
		env.ErrorMessage = errMsg
		env.Data = errData
		env.FinishedAt = trace.finishedAtText()
		env.Logs = trace.logs()
		s.persistJavaInspectorHistory(site.ID, env, spec.TargetSummary, spec.RequestBody)
		s.logActivityWithDetails(ctx, actor, spec.ActivityName, site.ID, spec.TargetSummary, decision, errCode, &store.ActivityDetails{
			Summary:    fmt.Sprintf("Java Inspector %s.%s returned error", spec.Panel, spec.Action),
			Params:     map[string]any{"panel": spec.Panel, "action": spec.Action, "request": spec.RequestBody},
			TargetPath: spec.TargetSummary,
			AuthScope:  authScope,
			Result:     errorResultDetails(decErr),
			HighRisk:   spec.HighRisk,
		})
		return env, decErr
	}

	trace.add("response", "success", "Received response from target JVM", map[string]any{
		"cache_hit":        env.CacheHit,
		"duration_ms":      env.DurationMS,
		"truncated":        trunc,
		"truncated_reason": truncReason,
	})
	trace.add("complete", "success", fmt.Sprintf("Java Inspector %s.%s completed", spec.Panel, spec.Action), map[string]any{
		"duration_ms": env.DurationMS,
	})

	env.Status = "ok"
	env.Truncated = trunc
	env.TruncatedReason = truncReason
	env.Data = decoded
	env.FinishedAt = trace.finishedAtText()
	env.Logs = trace.logs()
	s.persistJavaInspectorHistory(site.ID, env, spec.TargetSummary, spec.RequestBody)
	s.logActivityWithDetails(ctx, actor, spec.ActivityName, site.ID, spec.TargetSummary, "allow", "ok", &store.ActivityDetails{
		Summary:    fmt.Sprintf("Java Inspector %s.%s succeeded", spec.Panel, spec.Action),
		Params:     map[string]any{"panel": spec.Panel, "action": spec.Action, "request": spec.RequestBody},
		TargetPath: spec.TargetSummary,
		AuthScope:  authScope,
		Result: map[string]any{
			"entry_id":    env.EntryID,
			"layer_id":    env.LayerID,
			"cache_hit":   env.CacheHit,
			"duration_ms": env.DurationMS,
			"truncated":   env.Truncated,
		},
		HighRisk: spec.HighRisk,
	})
	return env, nil
}

func decodeInspectorJSON(data map[string]any) (any, bool, string, error) {
	return javainspector.DecodeJSONPayload(data)
}

func decodeHostProbeForInspector(data map[string]any) (any, bool, string, error) {
	if data == nil {
		return nil, false, "", &javainspector.Error{Code: "empty_response", Message: "target host returned empty probe data"}
	}
	if strings.TrimSpace(ntlv.ScalarString(data["ok"])) == "0" {
		code := firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(data["error_code"])), "probe_failed")
		msg := firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(data["error_message"])), code)
		return nil, false, "", &javainspector.Error{Code: code, Message: msg}
	}
	classMajor, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["class_major"])))
	startTimeMS, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(data["start_time_ms"])), 10, 64)
	uptimeMS, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(data["uptime_ms"])), 10, 64)
	caps := map[string]any{}
	if capRaw := strings.TrimSpace(ntlv.ScalarString(data["capabilities_json"])); capRaw != "" {
		_ = json.Unmarshal([]byte(capRaw), &caps)
	}
	out := map[string]any{
		"java_version":    ntlv.ScalarString(data["java_version"]),
		"java_vm_name":    ntlv.ScalarString(data["java_vm_name"]),
		"java_vm_version": ntlv.ScalarString(data["java_vm_version"]),
		"java_vendor":     ntlv.ScalarString(data["java_vendor"]),
		"java_home":       ntlv.ScalarString(data["java_home"]),
		"class_version":   ntlv.ScalarString(data["class_version"]),
		"class_major":     classMajor,
		"pid":             ntlv.ScalarString(data["pid"]),
		"start_time_ms":   startTimeMS,
		"uptime_ms":       uptimeMS,
		"capabilities":    caps,
	}
	return out, false, "", nil
}

func (s *Service) inspectorActivityName(actor Actor, webName, mcpName string) string {
	if actor.Type == "mcp" {
		return mcpName
	}
	return webName
}

// ==================== Public panel methods ====================

func (s *Service) ProbeJavaInspector(ctx context.Context, actor Actor, siteID string) (*JavaInspectorEnvelope, error) {
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelRuntime,
		Action:        "probe",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.probe", "mcp.inspect_java_runtime"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.PluginID,
		ForceInline:   true, // MUST NOT occupy a 16-slot connector LRU cache slot
		TimeoutMS:     javainspector.DefaultReadTimeoutMS,
		TargetSummary: "runtime",
		RequestBody:   map[string]any{"action": "probe"},
		Args:          map[string]any{"action": []byte("probe")},
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) InspectJavaThreadsList(ctx context.Context, actor Actor, siteID string, req javainspector.ThreadsListRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeThreadsListArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.threads", "mcp.inspect_java_threads"), siteID, "list", "deny", errorCodeOf(err))
		return nil, err
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelThreads,
		Action:        "list",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.threads", "mcp.inspect_java_threads"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalThreadsID,
		TargetSummary: firstNonEmpty(req.NameContains, req.State, "all"),
		RequestBody:   req,
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) InspectJavaThreadStack(ctx context.Context, actor Actor, siteID string, req javainspector.ThreadsStackRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeThreadsStackArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.threads", "mcp.inspect_java_threads"), siteID, "stack", "deny", errorCodeOf(err))
		return nil, err
	}
	target := req.ThreadName
	if req.ThreadID > 0 {
		target = strconv.FormatInt(req.ThreadID, 10)
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelThreads,
		Action:        "stack",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.threads", "mcp.inspect_java_threads"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalThreadsID,
		TargetSummary: target,
		RequestBody:   req,
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) InspectJavaThreadDeadlocks(ctx context.Context, actor Actor, siteID string, req javainspector.ThreadsDeadlockRequest) (*JavaInspectorEnvelope, error) {
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelThreads,
		Action:        "deadlock",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.threads", "mcp.inspect_java_threads"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalThreadsID,
		TargetSummary: "deadlock",
		RequestBody:   req,
		Args:          javainspector.EncodeThreadsDeadlockArgs(req),
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) InterruptJavaThread(ctx context.Context, actor Actor, siteID string, req javainspector.ThreadInterruptRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeThreadInterruptArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.thread_interrupt", "mcp.interrupt_java_thread"), siteID, strconv.FormatInt(req.ThreadID, 10), "deny", errorCodeOf(err))
		return nil, err
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelThreads,
		Action:        "interrupt",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.thread_interrupt", "mcp.interrupt_java_thread"),
		RequiredScope: ScopeJavaInspectorManage,
		HighRisk:      true,
		LayerID:       javainspector.InternalThreadsID,
		TargetSummary: strconv.FormatInt(req.ThreadID, 10),
		RequestBody:   req,
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) InspectJavaObjectRoots(ctx context.Context, actor Actor, siteID string) (*JavaInspectorEnvelope, error) {
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelObjects,
		Action:        "roots",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.objects", "mcp.search_java_objects"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalObjectsID,
		TargetSummary: "roots",
		RequestBody:   map[string]any{"action": "roots"},
		Args:          map[string]any{"action": []byte("roots")},
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) SearchJavaObjects(ctx context.Context, actor Actor, siteID string, req javainspector.ObjectsSearchRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeObjectsSearchArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.objects", "mcp.search_java_objects"), siteID, req.RootKind, "deny", errorCodeOf(err))
		return nil, err
	}
	timeoutMS := javainspector.DefaultReadTimeoutMS
	if req.TimeoutMS > 0 {
		timeoutMS = max(timeoutMS, uint32(req.TimeoutMS)+5000)
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelObjects,
		Action:        "search",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.objects", "mcp.search_java_objects"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalObjectsID,
		TimeoutMS:     timeoutMS,
		TargetSummary: firstNonEmpty(req.ClassFilter, req.FieldFilter, req.RootKind),
		RequestBody:   req,
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) InspectJavaObject(ctx context.Context, actor Actor, siteID string, req javainspector.ObjectsInspectRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeObjectsInspectArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.objects", "mcp.search_java_objects"), siteID, req.RootKind, "deny", errorCodeOf(err))
		return nil, err
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelObjects,
		Action:        "inspect",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.objects", "mcp.search_java_objects"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalObjectsID,
		TargetSummary: req.RootKind,
		RequestBody:   req,
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) SearchJavaClasses(ctx context.Context, actor Actor, siteID string, req javainspector.ClassesSearchRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeClassesSearchArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes"), siteID, req.Pattern, "deny", errorCodeOf(err))
		return nil, err
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelClasses,
		Action:        "search",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalClassesID,
		TargetSummary: req.Pattern,
		RequestBody:   req,
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) GetJavaClassInfo(ctx context.Context, actor Actor, siteID string, req javainspector.ClassesInfoRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeClassesInfoArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes"), siteID, req.ClassName, "deny", errorCodeOf(err))
		return nil, err
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelClasses,
		Action:        "info",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalClassesID,
		TargetSummary: req.ClassName,
		RequestBody:   req,
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) GetJavaClassBytecode(ctx context.Context, actor Actor, siteID string, req javainspector.ClassesBytecodeRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeClassesBytecodeArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes"), siteID, req.ClassName, "deny", errorCodeOf(err))
		return nil, err
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelClasses,
		Action:        "bytecode",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalClassesID,
		TargetSummary: req.ClassName,
		RequestBody:   req,
		Args:          args,
		Decode: func(data map[string]any) (any, bool, string, error) {
			bc, berr := javainspector.DecodeBytecodeResponse(data)
			return bc, false, "", berr
		},
	})
}

const (
	decompilePrimaryMaxBytesDefault = 2 * 1024 * 1024
	decompileChunkSizeBytes         = 196608
	decompileMaxInnerClasses        = 16
	decompileInnerSingleMaxBytes    = 512 * 1024
	decompileTotalBudgetBytes       = 4 * 1024 * 1024
)

type fetchedClassBytecode struct {
	className               string
	loaderID                string
	bytes                   []byte
	sha256                  string
	effectiveSource         string
	memoryEngine            string
	memoryUnavailableReason string
	cacheHit                bool
}

func (s *Service) fetchClassBytecodeChunked(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	className string,
	loaderID string,
	bytecodeSource string,
	maxBytes int,
) (*fetchedClassBytecode, error) {
	var (
		buf                     bytes.Buffer
		offset                  int
		expectedLen             = -1
		resolvedCN              = className
		resolvedLID             = loaderID
		targetSHA               string
		effectiveSource         string
		memoryEngine            string
		memoryUnavailableReason string
		cacheHit                bool
	)
	const maxChunks = 64
	for range maxChunks {
		args, err := javainspector.EncodeClassesBytecodeArgs(javainspector.ClassesBytecodeRequest{
			ClassName:      className,
			LoaderID:       loaderID,
			BytecodeSource: bytecodeSource,
			Offset:         offset,
			ChunkBytes:     decompileChunkSizeBytes,
			MaxBytes:       maxBytes,
		})
		if err != nil {
			return nil, err
		}
		resp, err := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javainspector.InternalClassesID, javainspector.PluginVer, args, javainspector.DefaultReadTimeoutMS)
		if err != nil {
			return nil, err
		}
		if !resp.OK {
			return nil, &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		}
		if strings.TrimSpace(ntlv.ScalarString(resp.Data["layer_cache_hit"])) == "1" || resp.CacheHit {
			cacheHit = true
		}
		chunk, err := javainspector.DecodeBytecodeChunk(resp.Data)
		if err != nil {
			return nil, err
		}
		if chunk.ClassName != "" {
			resolvedCN = chunk.ClassName
		}
		if chunk.LoaderID != "" {
			resolvedLID = chunk.LoaderID
		}
		if chunk.EffectiveSource != "" && effectiveSource == "" {
			effectiveSource = chunk.EffectiveSource
		}
		if chunk.MemoryEngine != "" && memoryEngine == "" {
			memoryEngine = chunk.MemoryEngine
		}
		if chunk.MemoryUnavailableReason != "" && memoryUnavailableReason == "" {
			memoryUnavailableReason = chunk.MemoryUnavailableReason
		}
		if expectedLen < 0 {
			expectedLen = chunk.TotalSize
			targetSHA = strings.ToLower(strings.TrimSpace(chunk.SHA256))
			if expectedLen > maxBytes {
				return nil, &javainspector.Error{
					Code:    "bytecode_too_large",
					Message: fmt.Sprintf("class bytecode size %d exceeds max_bytes=%d", expectedLen, maxBytes),
					Details: map[string]any{"class_name": resolvedCN, "size": expectedLen, "max_bytes": maxBytes, "sha256": targetSHA},
				}
			}
		}
		if len(chunk.Bytes) > 0 {
			buf.Write(chunk.Bytes)
			offset += len(chunk.Bytes)
		}
		if !chunk.HasMore {
			break
		}
		if len(chunk.Bytes) == 0 {
			return nil, &javainspector.Error{Code: "io_error", Message: "target returned empty bytecode chunk with has_more=1"}
		}
	}
	raw := buf.Bytes()
	if expectedLen >= 0 && len(raw) != expectedLen {
		return nil, &javainspector.Error{
			Code:    "io_error",
			Message: fmt.Sprintf("assembled bytecode length mismatch for %s: got %d, want %d", resolvedCN, len(raw), expectedLen),
		}
	}
	sum := sha256.Sum256(raw)
	actualSHA := hex.EncodeToString(sum[:])
	if targetSHA != "" && actualSHA != targetSHA {
		return nil, &javainspector.Error{
			Code:    "io_error",
			Message: fmt.Sprintf("assembled bytecode sha256 mismatch for %s: got %s, want %s", resolvedCN, actualSHA, targetSHA),
		}
	}
	return &fetchedClassBytecode{
		className:               resolvedCN,
		loaderID:                resolvedLID,
		bytes:                   raw,
		sha256:                  actualSHA,
		effectiveSource:         effectiveSource,
		memoryEngine:            memoryEngine,
		memoryUnavailableReason: memoryUnavailableReason,
		cacheHit:                cacheHit,
	}, nil
}

func (s *Service) collectInnerClassesForDecompile(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	primary *fetchedClassBytecode,
	bytecodeSource string,
	warnings *[]string,
) ([]javaexec.DecompileClassInput, []string) {
	classInputs := []javaexec.DecompileClassInput{{
		ClassName:     primary.className,
		ClassBytesB64: base64.StdEncoding.EncodeToString(primary.bytes),
	}}
	totalFetchedBytes := len(primary.bytes)
	innerClassNames := []string{}

	searchReq := javainspector.ClassesSearchRequest{
		Pattern:  primary.className + "$",
		Match:    "prefix",
		Source:   "all",
		Page:     1,
		PageSize: decompileMaxInnerClasses * 2,
	}
	if primary.loaderID != "" && primary.loaderID != "bootstrap@0:0" {
		searchReq.LoaderID = primary.loaderID
	}
	if searchArgs, serr := javainspector.EncodeClassesSearchArgs(searchReq); serr == nil {
		searchResp, rpcErr := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javainspector.InternalClassesID, javainspector.PluginVer, searchArgs, javainspector.DefaultReadTimeoutMS)
		if rpcErr == nil && searchResp != nil && searchResp.OK {
			if decoded, _, _, derr := javainspector.DecodeJSONPayload(searchResp.Data); derr == nil {
				if rawList, ok := decoded["classes"].([]any); ok {
					seenInner := map[string]struct{}{}
					candidates := make([]string, 0, len(rawList))
					prefix := primary.className + "$"
					for _, rawItem := range rawList {
						m, ok := rawItem.(map[string]any)
						if !ok {
							continue
						}
						cn, _ := m["class_name"].(string)
						cn = strings.TrimSpace(cn)
						if cn == "" || cn == primary.className || !strings.HasPrefix(cn, prefix) {
							continue
						}
						if primary.loaderID != "" {
							itemLID, _ := m["loader_id"].(string)
							if itemLID != "" && itemLID != primary.loaderID {
								continue
							}
						}
						if _, dup := seenInner[cn]; dup {
							continue
						}
						seenInner[cn] = struct{}{}
						candidates = append(candidates, cn)
					}
					slices.Sort(candidates)
					if len(candidates) > decompileMaxInnerClasses {
						*warnings = append(*warnings, fmt.Sprintf("inner classes truncated to %d of %d", decompileMaxInnerClasses, len(candidates)))
						candidates = candidates[:decompileMaxInnerClasses]
					}
					for _, innerCN := range candidates {
						remaining := decompileTotalBudgetBytes - totalFetchedBytes
						if remaining <= 0 {
							*warnings = append(*warnings, "skipped remaining inner classes: total bytecode budget reached")
							break
						}
						innerCap := min(remaining, decompileInnerSingleMaxBytes)
						innerFetched, ierr := s.fetchClassBytecodeChunked(
							ctx, site, keys, pc,
							innerCN, primary.loaderID, bytecodeSource,
							innerCap,
						)
						if ierr != nil {
							*warnings = append(*warnings, fmt.Sprintf("inner class %s skipped: %s", innerCN, ierr.Error()))
							continue
						}
						totalFetchedBytes += len(innerFetched.bytes)
						innerClassNames = append(innerClassNames, innerFetched.className)
						classInputs = append(classInputs, javaexec.DecompileClassInput{
							ClassName:     innerFetched.className,
							ClassBytesB64: base64.StdEncoding.EncodeToString(innerFetched.bytes),
						})
					}
				}
			}
		}
	}
	return classInputs, innerClassNames
}

func (s *Service) DecompileJavaClass(ctx context.Context, actor Actor, siteID string, req javainspector.ClassesDecompileRequest) (*JavaInspectorEnvelope, error) {
	actName := s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes")
	className := strings.TrimSpace(req.ClassName)
	if className == "" {
		err := &javainspector.Error{Code: "invalid_input", Message: "class_name is required"}
		s.logActivity(ctx, actor, actName, siteID, "", "deny", err.Code)
		return nil, err
	}
	bcSource, srcErr := javainspector.NormalizeBytecodeSource(req.BytecodeSource)
	if srcErr != nil {
		s.logActivity(ctx, actor, actName, siteID, className, "deny", errorCodeOf(srcErr))
		return nil, srcErr
	}
	if req.MaxBytes < 0 {
		err := &javainspector.Error{Code: "invalid_input", Message: "max_bytes must be >= 0"}
		s.logActivity(ctx, actor, actName, siteID, className, "deny", err.Code)
		return nil, err
	}
	maxBytes := req.MaxBytes
	if maxBytes == 0 {
		maxBytes = decompilePrimaryMaxBytesDefault
	}
	if maxBytes > decompilePrimaryMaxBytesDefault {
		maxBytes = decompilePrimaryMaxBytesDefault
	}

	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeJavaInspectorRead, nil)
	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing Java Inspector classes.decompile", map[string]any{
		"class_name":      className,
		"loader_id":       strings.TrimSpace(req.LoaderID),
		"bytecode_source": bcSource,
		"max_bytes":       maxBytes,
	})

	preSite, preErr := s.store.GetSite(ctx, siteID)
	if preErr != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, className, "deny", errorCodeOf(preErr), &store.ActivityDetails{
			Summary:    "Java Inspector classes.decompile site lookup failed",
			Params:     map[string]any{"panel": javainspector.PanelClasses, "action": "decompile", "request": req},
			TargetPath: className,
			AuthScope:  authScope,
			Result:     errorResultDetails(preErr),
		})
		return nil, preErr
	}
	if !strings.EqualFold(preSite.Runtime, "java") {
		uErr := &javainspector.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("java.inspector is only available for java sites (got %q)", preSite.Runtime),
		}
		s.logActivityWithDetails(ctx, actor, actName, preSite.ID, className, "deny", uErr.Code, &store.ActivityDetails{
			Summary:   "Java Inspector classes.decompile rejected for non-Java site",
			Params:    map[string]any{"panel": javainspector.PanelClasses, "action": "decompile", "runtime": preSite.Runtime},
			AuthScope: authScope,
			Result:    errorResultDetails(uErr),
		})
		return nil, uErr
	}

	failAndPersist := func(siteObj *store.Site, started time.Time, err error) (*JavaInspectorEnvelope, error) {
		errCode := errorCodeOf(err)
		errMsg := err.Error()
		var errData any
		if je, ok := errors.AsType[*javainspector.Error](err); ok {
			errMsg = je.Message
			if len(je.Details) > 0 {
				errData = je.Details
			}
		}
		trace.add("error", "error", "Java Inspector classes.decompile failed", map[string]any{"error_code": errCode, "error_message": errMsg})
		env := &JavaInspectorEnvelope{
			Panel:        javainspector.PanelClasses,
			Action:       "decompile",
			PluginID:     javainspector.PluginID,
			LayerID:      javainspector.InternalClassesID,
			PluginVer:    javainspector.PluginVer,
			RunID:        trace.runID,
			Status:       "error",
			StartedAt:    trace.startedAtText(),
			FinishedAt:   trace.finishedAtText(),
			DurationMS:   time.Since(started).Milliseconds(),
			ErrorCode:    errCode,
			ErrorMessage: errMsg,
			Data:         errData,
			Logs:         trace.logs(),
		}
		s.persistJavaInspectorHistory(siteObj.ID, env, className, req)
		s.logActivityWithDetails(ctx, actor, actName, siteObj.ID, className, "allow", errCode, &store.ActivityDetails{
			Summary:    "Java Inspector classes.decompile failed",
			Params:     map[string]any{"panel": javainspector.PanelClasses, "action": "decompile", "request": req},
			TargetPath: className,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return env, err
	}

	execStart := time.Now()
	callTimeout := max(s.fileTimeout, 60*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, callTimeout)
	if err != nil {
		return failAndPersist(preSite, execStart, err)
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	trace.add("dispatch", "info", "Fetching primary class bytecode in chunks", map[string]any{
		"class_name":      className,
		"loader_id":       strings.TrimSpace(req.LoaderID),
		"bytecode_source": bcSource,
	})
	primary, err := s.fetchClassBytecodeChunked(
		reqCtx, site, keys, pc,
		className, strings.TrimSpace(req.LoaderID), bcSource,
		maxBytes,
	)
	if err != nil {
		return failAndPersist(site, execStart, err)
	}

	warnings := []string{}
	classInputs, innerClassNames := s.collectInnerClassesForDecompile(reqCtx, site, keys, pc, primary, bcSource, &warnings)

	trace.add("decompile", "info", "Running local CFR decompiler via javagen-cli", map[string]any{
		"primary_class":    primary.className,
		"class_count":      len(classInputs),
		"effective_source": primary.effectiveSource,
	})
	decResp, decErr := javaexec.DecompileClasses(reqCtx, javaexec.DecompileRequest{
		PrimaryClassName: primary.className,
		Classes:          classInputs,
	}, javaexec.DefaultDecompileTimeout)
	if decErr != nil {
		code := errorCodeOf(decErr)
		msg := decErr.Error()
		if je, ok := errors.AsType[*javaexec.Error](decErr); ok {
			code = je.Code
			msg = je.Message
		}
		return failAndPersist(site, execStart, &javainspector.Error{Code: code, Message: msg})
	}
	for _, w := range decResp.Warnings {
		if trimmed := strings.TrimSpace(w); trimmed != "" {
			warnings = append(warnings, trimmed)
		}
	}

	data := map[string]any{
		"class_name":       primary.className,
		"loader_id":        primary.loaderID,
		"size":             len(primary.bytes),
		"sha256":           primary.sha256,
		"bytecode_source":  bcSource,
		"effective_source": firstNonEmpty(primary.effectiveSource, bcSource),
		"decompiler":       decResp.Decompiler,
		"source_code":      decResp.SourceCode,
		"warnings":         warnings,
		"inner_classes":    innerClassNames,
		"bytes_base64":     base64.StdEncoding.EncodeToString(primary.bytes),
	}
	if primary.memoryEngine != "" {
		data["memory_engine"] = primary.memoryEngine
	}
	if primary.memoryUnavailableReason != "" {
		data["memory_unavailable_reason"] = primary.memoryUnavailableReason
	}

	wallMS := time.Since(execStart).Milliseconds()
	trace.add("complete", "success", "Java Inspector classes.decompile completed", map[string]any{
		"decompiler":       decResp.Decompiler,
		"effective_source": data["effective_source"],
		"duration_ms":      wallMS,
		"inner_count":      len(innerClassNames),
	})

	env := &JavaInspectorEnvelope{
		Panel:      javainspector.PanelClasses,
		Action:     "decompile",
		PluginID:   javainspector.PluginID,
		LayerID:    javainspector.InternalClassesID,
		PluginVer:  javainspector.PluginVer,
		RunID:      trace.runID,
		Status:     "ok",
		CacheHit:   primary.cacheHit,
		StartedAt:  trace.startedAtText(),
		FinishedAt: trace.finishedAtText(),
		DurationMS: wallMS,
		Data:       data,
		Logs:       trace.logs(),
	}
	s.persistJavaInspectorHistory(site.ID, env, primary.className, req)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, primary.className, "allow", "ok", &store.ActivityDetails{
		Summary:    "Java Inspector classes.decompile succeeded",
		Params:     map[string]any{"panel": javainspector.PanelClasses, "action": "decompile", "request": req},
		TargetPath: primary.className,
		AuthScope:  authScope,
		Result: map[string]any{
			"entry_id":         env.EntryID,
			"layer_id":         env.LayerID,
			"decompiler":       decResp.Decompiler,
			"effective_source": data["effective_source"],
			"size":             len(primary.bytes),
			"inner_count":      len(innerClassNames),
			"duration_ms":      wallMS,
		},
	})
	return env, nil
}

func (s *Service) GetJavaClassStubMetadata(ctx context.Context, actor Actor, siteID string, req javainspector.ClassesStubMetadataRequest) (*JavaInspectorEnvelope, error) {
	args, err := javainspector.EncodeClassesStubMetadataArgs(req)
	if err != nil {
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes"), siteID, req.ClassName, "deny", errorCodeOf(err))
		return nil, err
	}
	targetSummary := strings.TrimSpace(req.ClassName)
	if targetSummary == "" && len(req.ClassNames) > 0 {
		targetSummary = strings.Join(req.ClassNames, ",")
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelClasses,
		Action:        "stub_metadata",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalClassesID,
		TargetSummary: summarizeText(targetSummary, 160),
		RequestBody:   req,
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) CompareJavaClassBytecode(ctx context.Context, actor Actor, siteID string, req javainspector.ClassesTamperCheckRequest) (*JavaInspectorEnvelope, error) {
	actName := s.inspectorActivityName(actor, "java.inspector.classes", "mcp.search_java_classes")
	className := strings.TrimSpace(req.ClassName)
	if className == "" {
		err := &javainspector.Error{Code: "invalid_input", Message: "class_name is required"}
		s.logActivity(ctx, actor, actName, siteID, "", "deny", err.Code)
		return nil, err
	}
	if req.MaxBytes < 0 {
		err := &javainspector.Error{Code: "invalid_input", Message: "max_bytes must be >= 0"}
		s.logActivity(ctx, actor, actName, siteID, className, "deny", err.Code)
		return nil, err
	}
	maxBytes := req.MaxBytes
	if maxBytes == 0 || maxBytes > decompilePrimaryMaxBytesDefault {
		maxBytes = decompilePrimaryMaxBytesDefault
	}

	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeJavaInspectorRead, nil)
	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing Java Inspector classes.tamper_check", map[string]any{
		"class_name": className,
		"loader_id":  strings.TrimSpace(req.LoaderID),
		"max_bytes":  maxBytes,
	})

	preSite, preErr := s.store.GetSite(ctx, siteID)
	if preErr != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, className, "deny", errorCodeOf(preErr), &store.ActivityDetails{
			Summary:    "Java Inspector classes.tamper_check site lookup failed",
			Params:     map[string]any{"panel": javainspector.PanelClasses, "action": "tamper_check", "request": req},
			TargetPath: className,
			AuthScope:  authScope,
			Result:     errorResultDetails(preErr),
		})
		return nil, preErr
	}
	if !strings.EqualFold(preSite.Runtime, "java") {
		uErr := &javainspector.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("java.inspector is only available for java sites (got %q)", preSite.Runtime),
		}
		s.logActivityWithDetails(ctx, actor, actName, preSite.ID, className, "deny", uErr.Code, &store.ActivityDetails{
			Summary:   "Java Inspector classes.tamper_check rejected for non-Java site",
			Params:    map[string]any{"panel": javainspector.PanelClasses, "action": "tamper_check", "runtime": preSite.Runtime},
			AuthScope: authScope,
			Result:    errorResultDetails(uErr),
		})
		return nil, uErr
	}

	failAndPersist := func(siteObj *store.Site, started time.Time, err error) (*JavaInspectorEnvelope, error) {
		errCode := errorCodeOf(err)
		errMsg := err.Error()
		var errData any
		if je, ok := errors.AsType[*javainspector.Error](err); ok {
			errMsg = je.Message
			if len(je.Details) > 0 {
				errData = je.Details
			}
		}
		trace.add("error", "error", "Java Inspector classes.tamper_check failed", map[string]any{"error_code": errCode, "error_message": errMsg})
		env := &JavaInspectorEnvelope{
			Panel:        javainspector.PanelClasses,
			Action:       "tamper_check",
			PluginID:     javainspector.PluginID,
			LayerID:      javainspector.InternalClassesID,
			PluginVer:    javainspector.PluginVer,
			RunID:        trace.runID,
			Status:       "error",
			StartedAt:    trace.startedAtText(),
			FinishedAt:   trace.finishedAtText(),
			DurationMS:   time.Since(started).Milliseconds(),
			ErrorCode:    errCode,
			ErrorMessage: errMsg,
			Data:         errData,
			Logs:         trace.logs(),
		}
		s.persistJavaInspectorHistory(siteObj.ID, env, className, req)
		s.logActivityWithDetails(ctx, actor, actName, siteObj.ID, className, "allow", errCode, &store.ActivityDetails{
			Summary:    "Java Inspector classes.tamper_check failed",
			Params:     map[string]any{"panel": javainspector.PanelClasses, "action": "tamper_check", "request": req},
			TargetPath: className,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return env, err
	}

	execStart := time.Now()
	callTimeout := max(s.fileTimeout, 60*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, callTimeout)
	if err != nil {
		return failAndPersist(preSite, execStart, err)
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	checkArgs, err := javainspector.EncodeClassesTamperCheckArgs(req)
	if err != nil {
		return failAndPersist(site, execStart, err)
	}
	checkResp, err := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, javainspector.InternalClassesID, javainspector.PluginVer, checkArgs, javainspector.DefaultReadTimeoutMS)
	if err != nil {
		return failAndPersist(site, execStart, err)
	}
	if !checkResp.OK {
		return failAndPersist(site, execStart, &session.PluginError{Code: checkResp.ErrorCode, Detail: checkResp.ErrorMessage, Runtime: checkResp.Runtime})
	}
	meta, _, _, decErr := javainspector.DecodeJSONPayload(checkResp.Data)
	if decErr != nil {
		return failAndPersist(site, execStart, decErr)
	}

	resolvedCN := firstNonEmpty(ntlv.ScalarString(meta["class_name"]), className)
	resolvedLID := firstNonEmpty(ntlv.ScalarString(meta["loader_id"]), strings.TrimSpace(req.LoaderID))
	memoryAvailable, _ := meta["memory_available"].(bool)
	diskAvailable, _ := meta["disk_available"].(bool)
	tampered, _ := meta["tampered"].(bool)

	warnings := []string{}
	var (
		memFetched   *fetchedClassBytecode
		diskFetched  *fetchedClassBytecode
		memorySource string
		diskSource   string
		decompiler   string
	)

	if memoryAvailable {
		memFetched, err = s.fetchClassBytecodeChunked(reqCtx, site, keys, pc, resolvedCN, resolvedLID, "memory", maxBytes)
		if err != nil {
			warnings = append(warnings, "memory bytecode fetch skipped: "+err.Error())
		}
	}
	if diskAvailable {
		diskFetched, err = s.fetchClassBytecodeChunked(reqCtx, site, keys, pc, resolvedCN, resolvedLID, "disk", maxBytes)
		if err != nil {
			warnings = append(warnings, "disk bytecode fetch skipped: "+err.Error())
		}
	}

	if memFetched != nil && diskFetched != nil && bytes.Equal(memFetched.bytes, diskFetched.bytes) {
		inputs, _ := s.collectInnerClassesForDecompile(reqCtx, site, keys, pc, memFetched, "auto", &warnings)
		decResp, dErr := javaexec.DecompileClasses(reqCtx, javaexec.DecompileRequest{
			PrimaryClassName: memFetched.className,
			Classes:          inputs,
		}, javaexec.DefaultDecompileTimeout)
		if dErr != nil {
			warnings = append(warnings, "decompile failed: "+dErr.Error())
		} else {
			decompiler = decResp.Decompiler
			memorySource = decResp.SourceCode
			diskSource = decResp.SourceCode
			for _, w := range decResp.Warnings {
				if t := strings.TrimSpace(w); t != "" {
					warnings = append(warnings, t)
				}
			}
		}
	} else {
		if memFetched != nil {
			inputs, _ := s.collectInnerClassesForDecompile(reqCtx, site, keys, pc, memFetched, "memory", &warnings)
			decResp, dErr := javaexec.DecompileClasses(reqCtx, javaexec.DecompileRequest{
				PrimaryClassName: memFetched.className,
				Classes:          inputs,
			}, javaexec.DefaultDecompileTimeout)
			if dErr != nil {
				warnings = append(warnings, "memory decompile failed: "+dErr.Error())
			} else {
				decompiler = decResp.Decompiler
				memorySource = decResp.SourceCode
				for _, w := range decResp.Warnings {
					if t := strings.TrimSpace(w); t != "" {
						warnings = append(warnings, t)
					}
				}
			}
		}
		if diskFetched != nil {
			inputs, _ := s.collectInnerClassesForDecompile(reqCtx, site, keys, pc, diskFetched, "disk", &warnings)
			decResp, dErr := javaexec.DecompileClasses(reqCtx, javaexec.DecompileRequest{
				PrimaryClassName: diskFetched.className,
				Classes:          inputs,
			}, javaexec.DefaultDecompileTimeout)
			if dErr != nil {
				warnings = append(warnings, "disk decompile failed: "+dErr.Error())
			} else {
				if decompiler == "" {
					decompiler = decResp.Decompiler
				}
				diskSource = decResp.SourceCode
				for _, w := range decResp.Warnings {
					if t := strings.TrimSpace(w); t != "" {
						warnings = append(warnings, t)
					}
				}
			}
		}
	}

	if memFetched != nil && diskFetched != nil {
		tampered = memFetched.sha256 != diskFetched.sha256
	}

	data := make(map[string]any, len(meta)+6)
	maps.Copy(data, meta)
	data["tampered"] = tampered
	data["memory_source"] = memorySource
	data["disk_source"] = diskSource
	if decompiler != "" {
		data["decompiler"] = decompiler
	}
	data["warnings"] = warnings
	if memFetched != nil {
		data["memory_sha256"] = memFetched.sha256
		data["memory_bytes_len"] = len(memFetched.bytes)
	}
	if diskFetched != nil {
		data["disk_sha256"] = diskFetched.sha256
		data["disk_bytes_len"] = len(diskFetched.bytes)
	}

	wallMS := time.Since(execStart).Milliseconds()
	cacheHit := strings.TrimSpace(ntlv.ScalarString(checkResp.Data["layer_cache_hit"])) == "1" || checkResp.CacheHit
	trace.add("complete", "success", "Java Inspector classes.tamper_check completed", map[string]any{
		"tampered":         tampered,
		"memory_available": memoryAvailable,
		"disk_available":   diskAvailable,
		"duration_ms":      wallMS,
	})

	env := &JavaInspectorEnvelope{
		Panel:      javainspector.PanelClasses,
		Action:     "tamper_check",
		PluginID:   javainspector.PluginID,
		LayerID:    javainspector.InternalClassesID,
		PluginVer:  javainspector.PluginVer,
		RunID:      trace.runID,
		Status:     "ok",
		CacheHit:   cacheHit,
		StartedAt:  trace.startedAtText(),
		FinishedAt: trace.finishedAtText(),
		DurationMS: wallMS,
		Data:       data,
		Logs:       trace.logs(),
	}
	s.persistJavaInspectorHistory(site.ID, env, resolvedCN, req)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, resolvedCN, "allow", "ok", &store.ActivityDetails{
		Summary:    "Java Inspector classes.tamper_check completed",
		Params:     map[string]any{"panel": javainspector.PanelClasses, "action": "tamper_check", "request": req},
		TargetPath: resolvedCN,
		AuthScope:  authScope,
		Result: map[string]any{
			"entry_id":         env.EntryID,
			"tampered":         tampered,
			"memory_available": memoryAvailable,
			"disk_available":   diskAvailable,
			"duration_ms":      wallMS,
		},
	})
	return env, nil
}

func (s *Service) InspectJavaClassloaders(ctx context.Context, actor Actor, siteID string, req javainspector.ClassloadersTreeRequest) (*JavaInspectorEnvelope, error) {
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelClassloaders,
		Action:        "tree",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.classloaders", "mcp.inspect_java_classloaders"),
		RequiredScope: ScopeJavaInspectorRead,
		LayerID:       javainspector.InternalClassloadersID,
		TargetSummary: firstNonEmpty(req.FocusLoaderID, "tree"),
		RequestBody:   req,
		Args:          javainspector.EncodeClassloadersTreeArgs(req),
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) InspectJavaHeapInfo(ctx context.Context, actor Actor, siteID string) (*JavaInspectorEnvelope, error) {
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelHeap,
		Action:        "info",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.heap_info", "mcp.inspect_java_heap"),
		RequiredScope: ScopeJavaInspectorRead,
		PluginID:      assets.PluginIDMemoryDump,
		LayerID:       assets.PluginIDMemoryDump,
		PluginVer:     javainspector.MemoryDumpPluginVer,
		TimeoutMS:     javainspector.DefaultReadTimeoutMS,
		TargetSummary: "info",
		RequestBody:   map[string]any{"action": "info"},
		Args:          map[string]any{"action": []byte("info")},
		Decode: func(data map[string]any) (any, bool, string, error) {
			if strings.TrimSpace(ntlv.ScalarString(data["ok"])) == "0" {
				return nil, false, "", &javainspector.Error{
					Code:    firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(data["error_code"])), "heap_error"),
					Message: firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(data["error_message"])), "heap info failed"),
				}
			}
			out := make(map[string]any, len(data))
			for k, v := range data {
				str := ntlv.ScalarString(v)
				if (k == "pools_json" || k == "gc_json") && str != "" {
					var parsed any
					if json.Unmarshal([]byte(str), &parsed) == nil {
						out[strings.TrimSuffix(k, "_json")] = parsed
					}
				}
				out[k] = str
			}
			return out, false, "", nil
		},
	})
}

func (s *Service) HistogramJavaHeap(ctx context.Context, actor Actor, siteID string, req javainspector.HeapHistogramRequest) (*JavaInspectorEnvelope, error) {
	top := req.Top
	if top == 0 {
		top = 100
	}
	if top < 1 || top > 1000 {
		err := &javainspector.Error{Code: "invalid_input", Message: "top must be between 1 and 1000"}
		s.logActivity(ctx, actor, s.inspectorActivityName(actor, "java.inspector.heap_histogram", "mcp.histogram_java_heap"), siteID, "histogram", "deny", err.Code)
		return nil, err
	}
	allObj := true
	if req.AllObjects != nil {
		allObj = *req.AllObjects
	}
	args := map[string]any{
		"action":      []byte("histogram"),
		"top":         []byte(strconv.Itoa(top)),
		"all_objects": []byte("0"),
	}
	if allObj {
		args["all_objects"] = []byte("1")
	}
	if cf := strings.TrimSpace(req.ClassFilter); cf != "" {
		args["class_filter"] = []byte(cf)
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelHeap,
		Action:        "histogram",
		ActivityName:  s.inspectorActivityName(actor, "java.inspector.heap_histogram", "mcp.histogram_java_heap"),
		RequiredScope: ScopeJavaInspectorManage,
		HighRisk:      true,
		PluginID:      assets.PluginIDMemoryDump,
		LayerID:       assets.PluginIDMemoryDump,
		PluginVer:     javainspector.MemoryDumpPluginVer,
		TimeoutMS:     javainspector.DefaultHistogramTimeoutMS,
		TargetSummary: firstNonEmpty(strings.TrimSpace(req.ClassFilter), fmt.Sprintf("top=%d", top)),
		RequestBody:   map[string]any{"top": top, "all_objects": allObj, "class_filter": req.ClassFilter},
		Args:          args,
		Decode:        decodeInspectorJSON,
	})
}

func (s *Service) DumpJavaHeap(ctx context.Context, actor Actor, siteID string, req javainspector.HeapDumpRequest) (*JavaInspectorEnvelope, error) {
	actName := s.inspectorActivityName(actor, "java.inspector.heap_dump", "mcp.dump_java_heap")
	timeoutMS, err := javainspector.NormalizeHeapDumpTimeoutMS(req.TimeoutMS)
	if err != nil {
		s.logActivity(ctx, actor, actName, siteID, req.Path, "deny", errorCodeOf(err))
		return nil, err
	}
	path := strings.TrimSpace(req.Path)
	if len(req.AllowedRoots) > 0 && path != "" {
		if rerr := fsmanager.CheckAllowedRoots(path, req.AllowedRoots); rerr != nil {
			authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeJavaInspectorManage, req.AllowedRoots)
			s.logActivityWithDetails(ctx, actor, actName, siteID, path, "deny", "permission_denied", &store.ActivityDetails{
				Summary:    "Heap dump path outside allowed_roots",
				Params:     map[string]any{"path": path, "timeout_ms": timeoutMS},
				TargetPath: path,
				AuthScope:  authScope,
				Result:     errorResultDetails(rerr),
				HighRisk:   true,
			})
			return nil, &javainspector.Error{Code: "permission_denied", Message: rerr.Error()}
		}
	}
	live := true
	if req.Live != nil {
		live = *req.Live
	}
	overwrite := true
	if req.Overwrite != nil {
		overwrite = *req.Overwrite
	}
	args := map[string]any{
		"action":    []byte("dump"),
		"live":      []byte("0"),
		"overwrite": []byte("0"),
	}
	if live {
		args["live"] = []byte("1")
	}
	if overwrite {
		args["overwrite"] = []byte("1")
	}
	if path != "" {
		args["path"] = []byte(path)
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}
	return s.runJavaInspectorLayer(ctx, actor, siteID, javaInspectorExecSpec{
		Panel:         javainspector.PanelHeap,
		Action:        "dump",
		ActivityName:  actName,
		RequiredScope: ScopeJavaInspectorManage,
		HighRisk:      true,
		PluginID:      assets.PluginIDMemoryDump,
		LayerID:       assets.PluginIDMemoryDump,
		PluginVer:     javainspector.MemoryDumpPluginVer,
		TimeoutMS:     timeoutMS,
		TargetSummary: firstNonEmpty(path, "auto"),
		RequestBody:   map[string]any{"path": path, "live": live, "overwrite": overwrite, "timeout_ms": timeoutMS},
		Args:          args,
		Decode: func(data map[string]any) (any, bool, string, error) {
			if strings.TrimSpace(ntlv.ScalarString(data["ok"])) == "0" {
				return nil, false, "", &javainspector.Error{
					Code:    firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(data["error_code"])), "io_error"),
					Message: firstNonEmpty(strings.TrimSpace(ntlv.ScalarString(data["error_message"])), "heap dump failed"),
				}
			}
			out := make(map[string]any, len(data))
			for k, v := range data {
				out[k] = ntlv.ScalarString(v)
			}
			return out, false, "", nil
		},
	})
}
