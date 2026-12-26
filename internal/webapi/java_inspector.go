package webapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"noone/internal/app"
	"noone/internal/javainspector"
	"noone/internal/store"
)

func decodeJavaInspectorActionBody(r *http.Request, dst any) error {
	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		return err
	}
	if argsRaw, ok := raw["args"]; ok && len(argsRaw) > 0 && string(argsRaw) != "null" {
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(argsRaw, &nested); err != nil {
			return err
		}
		for k, v := range nested {
			if k == "action" {
				continue
			}
			if _, exists := raw[k]; !exists {
				raw[k] = v
			}
		}
		delete(raw, "args")
	}
	merged, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(merged, dst)
}

func (s *Server) handleProbeJavaInspector(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ProbeJavaInspector(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaInspectorThreads(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
		javainspector.ThreadsListRequest
		ThreadID     int64  `json:"thread_id,omitempty"`
		ThreadName   string `json:"thread_name,omitempty"`
		MaxFrames    int    `json:"max_frames,omitempty"`
		IncludeLocks *bool  `json:"include_locks,omitempty"`
		IncludeStack *bool  `json:"include_stacks,omitempty"`
	}
	if err := decodeJavaInspectorActionBody(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "list"
	}
	siteID := r.PathValue("id")
	var (
		resp *app.JavaInspectorEnvelope
		err  error
	)
	switch action {
	case "list":
		resp, err = s.app.InspectJavaThreadsList(r.Context(), app.AdminActor(), siteID, in.ThreadsListRequest)
	case "stack":
		resp, err = s.app.InspectJavaThreadStack(r.Context(), app.AdminActor(), siteID, javainspector.ThreadsStackRequest{
			ThreadID:     in.ThreadID,
			ThreadName:   in.ThreadName,
			MaxFrames:    in.MaxFrames,
			IncludeLocks: in.IncludeLocks,
		})
	case "deadlock":
		resp, err = s.app.InspectJavaThreadDeadlocks(r.Context(), app.AdminActor(), siteID, javainspector.ThreadsDeadlockRequest{
			IncludeStacks: in.IncludeStack,
			MaxFrames:     in.MaxFrames,
		})
	default:
		s.app.LogActivityWithDetails(r.Context(), app.AdminActor(), "java.inspector.threads", siteID, action, "deny", "invalid_action", &store.ActivityDetails{
			Summary:    "Java Inspector threads rejected invalid action",
			TargetPath: action,
			Params:     map[string]any{"action": action},
			Result:     map[string]any{"error_code": "invalid_action"},
		})
		writeErrCode(w, http.StatusBadRequest, "invalid_action", "action must be list, stack, or deadlock")
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaInspectorThreadInterrupt(w http.ResponseWriter, r *http.Request) {
	var in javainspector.ThreadInterruptRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InterruptJavaThread(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaInspectorObjects(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action             string                            `json:"action"`
		RootKind           string                            `json:"root_kind,omitempty"`
		ContextPath        string                            `json:"context_path,omitempty"`
		ThreadID           int64                             `json:"thread_id,omitempty"`
		ThreadName         string                            `json:"thread_name,omitempty"`
		LoaderID           string                            `json:"loader_id,omitempty"`
		ClassFilter        string                            `json:"class_filter,omitempty"`
		Match              string                            `json:"match,omitempty"`
		IncludeSubtypes    bool                              `json:"include_subtypes,omitempty"`
		FieldFilter        string                            `json:"field_filter,omitempty"`
		ValueFilter        string                            `json:"value_filter,omitempty"`
		ValueMatch         string                            `json:"value_match,omitempty"`
		IncludeMetaObjects bool                              `json:"include_meta_objects,omitempty"`
		MaxDepth           int                               `json:"max_depth,omitempty"`
		MaxNodes           int                               `json:"max_nodes,omitempty"`
		MaxResults         int                               `json:"max_results,omitempty"`
		MaxFields          int                               `json:"max_fields,omitempty"`
		MaxArrayLength     int                               `json:"max_array_length,omitempty"`
		MaxStringLength    int                               `json:"max_string_length,omitempty"`
		TimeoutMS          int                               `json:"timeout_ms,omitempty"`
		Path               []javainspector.ObjectPathSegment `json:"path,omitempty"`
	}
	if err := decodeJavaInspectorActionBody(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "roots"
	}
	siteID := r.PathValue("id")
	var (
		resp *app.JavaInspectorEnvelope
		err  error
	)
	switch action {
	case "roots":
		resp, err = s.app.InspectJavaObjectRoots(r.Context(), app.AdminActor(), siteID)
	case "search":
		resp, err = s.app.SearchJavaObjects(r.Context(), app.AdminActor(), siteID, javainspector.ObjectsSearchRequest{
			RootKind:           in.RootKind,
			ContextPath:        in.ContextPath,
			ThreadID:           in.ThreadID,
			ThreadName:         in.ThreadName,
			LoaderID:           in.LoaderID,
			ClassFilter:        in.ClassFilter,
			Match:              in.Match,
			IncludeSubtypes:    in.IncludeSubtypes,
			FieldFilter:        in.FieldFilter,
			ValueFilter:        in.ValueFilter,
			ValueMatch:         in.ValueMatch,
			IncludeMetaObjects: in.IncludeMetaObjects,
			MaxDepth:           in.MaxDepth,
			MaxNodes:           in.MaxNodes,
			MaxResults:         in.MaxResults,
			MaxArrayLength:     in.MaxArrayLength,
			MaxStringLength:    in.MaxStringLength,
			TimeoutMS:          in.TimeoutMS,
		})
	case "inspect":
		resp, err = s.app.InspectJavaObject(r.Context(), app.AdminActor(), siteID, javainspector.ObjectsInspectRequest{
			RootKind:        in.RootKind,
			ContextPath:     in.ContextPath,
			ThreadID:        in.ThreadID,
			ThreadName:      in.ThreadName,
			LoaderID:        in.LoaderID,
			Path:            in.Path,
			MaxFields:       in.MaxFields,
			MaxArrayLength:  in.MaxArrayLength,
			MaxStringLength: in.MaxStringLength,
		})
	default:
		s.app.LogActivityWithDetails(r.Context(), app.AdminActor(), "java.inspector.objects", siteID, action, "deny", "invalid_action", &store.ActivityDetails{
			Summary:    "Java Inspector objects rejected invalid action",
			TargetPath: action,
			Params:     map[string]any{"action": action},
			Result:     map[string]any{"error_code": "invalid_action"},
		})
		writeErrCode(w, http.StatusBadRequest, "invalid_action", "action must be roots, search, or inspect")
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaInspectorClasses(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action         string   `json:"action"`
		Pattern        string   `json:"pattern,omitempty"`
		Match          string   `json:"match,omitempty"`
		ClassName      string   `json:"class_name,omitempty"`
		ClassNames     []string `json:"class_names,omitempty"`
		LoaderID       string   `json:"loader_id,omitempty"`
		Source         string   `json:"source,omitempty"`
		BytecodeSource string   `json:"bytecode_source,omitempty"`
		Page           int      `json:"page,omitempty"`
		PageSize       int      `json:"page_size,omitempty"`
		MaxMembers     int      `json:"max_members,omitempty"`
		MaxBytes       int      `json:"max_bytes,omitempty"`
		Offset         int      `json:"offset,omitempty"`
		ChunkBytes     int      `json:"chunk_bytes,omitempty"`
		MaxDepth       int      `json:"max_depth,omitempty"`
		MaxClasses     int      `json:"max_classes,omitempty"`
	}
	if err := decodeJavaInspectorActionBody(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "search"
	}
	siteID := r.PathValue("id")
	var (
		resp *app.JavaInspectorEnvelope
		err  error
	)
	switch action {
	case "search":
		resp, err = s.app.SearchJavaClasses(r.Context(), app.AdminActor(), siteID, javainspector.ClassesSearchRequest{
			Pattern:  in.Pattern,
			Match:    in.Match,
			LoaderID: in.LoaderID,
			Source:   in.Source,
			Page:     in.Page,
			PageSize: in.PageSize,
		})
	case "info":
		resp, err = s.app.GetJavaClassInfo(r.Context(), app.AdminActor(), siteID, javainspector.ClassesInfoRequest{
			ClassName:  in.ClassName,
			LoaderID:   in.LoaderID,
			MaxMembers: in.MaxMembers,
		})
	case "bytecode":
		resp, err = s.app.GetJavaClassBytecode(r.Context(), app.AdminActor(), siteID, javainspector.ClassesBytecodeRequest{
			ClassName:      in.ClassName,
			LoaderID:       in.LoaderID,
			BytecodeSource: in.BytecodeSource,
			MaxBytes:       in.MaxBytes,
			Offset:         in.Offset,
			ChunkBytes:     in.ChunkBytes,
		})
	case "decompile":
		resp, err = s.app.DecompileJavaClass(r.Context(), app.AdminActor(), siteID, javainspector.ClassesDecompileRequest{
			ClassName:      in.ClassName,
			LoaderID:       in.LoaderID,
			BytecodeSource: in.BytecodeSource,
			MaxBytes:       in.MaxBytes,
		})
	case "tamper_check":
		resp, err = s.app.CompareJavaClassBytecode(r.Context(), app.AdminActor(), siteID, javainspector.ClassesTamperCheckRequest{
			ClassName: in.ClassName,
			LoaderID:  in.LoaderID,
			MaxBytes:  in.MaxBytes,
		})
	case "stub_metadata":
		resp, err = s.app.GetJavaClassStubMetadata(r.Context(), app.AdminActor(), siteID, javainspector.ClassesStubMetadataRequest{
			ClassName:  in.ClassName,
			ClassNames: in.ClassNames,
			LoaderID:   in.LoaderID,
			MaxDepth:   in.MaxDepth,
			MaxClasses: in.MaxClasses,
		})
	default:
		s.app.LogActivityWithDetails(r.Context(), app.AdminActor(), "java.inspector.classes", siteID, action, "deny", "invalid_action", &store.ActivityDetails{
			Summary:    "Java Inspector classes rejected invalid action",
			TargetPath: action,
			Params:     map[string]any{"action": action},
			Result:     map[string]any{"error_code": "invalid_action"},
		})
		writeErrCode(w, http.StatusBadRequest, "invalid_action", "action must be search, info, bytecode, decompile, tamper_check, or stub_metadata")
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaInspectorClassloaders(w http.ResponseWriter, r *http.Request) {
	var in javainspector.ClassloadersTreeRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectJavaClassloaders(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaInspectorHeapInfo(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectJavaHeapInfo(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaInspectorHeapHistogram(w http.ResponseWriter, r *http.Request) {
	var in javainspector.HeapHistogramRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.HistogramJavaHeap(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJavaInspectorHeapDump(w http.ResponseWriter, r *http.Request) {
	var in javainspector.HeapDumpRequest
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.DumpJavaHeap(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListJavaInspectorHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultJavaInspectorHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	includeMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("include_response")))
	switch includeMode {
	case "", "all", "latest", "none":
		if includeMode == "" {
			includeMode = "all"
		}
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be all, latest, or none")
		return
	}
	entries, err := s.app.ListJavaInspectorHistory(r.Context(), r.PathValue("id"), store.JavaInspectorHistoryQuery{
		Limit:           limit,
		Panel:           strings.TrimSpace(r.URL.Query().Get("panel")),
		Action:          strings.TrimSpace(r.URL.Query().Get("action")),
		EntryID:         strings.TrimSpace(r.URL.Query().Get("entry_id")),
		IncludeResponse: includeMode,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func javaInspectorHTTPStatus(code string) int {
	switch code {
	case "invalid_input", "invalid_action", "invalid_argument", "unsupported_runtime":
		return http.StatusBadRequest
	case "permission_denied":
		return http.StatusForbidden
	case "thread_not_found", "loader_not_found", "class_not_found", "root_not_found", "path_not_resolvable":
		return http.StatusNotFound
	case "protected_thread", "output_exists", "ambiguous_loader", "ambiguous_thread", "bytecode_too_large":
		return http.StatusConflict
	case "unsupported", "capability_unavailable", "bytecode_unavailable":
		return http.StatusUnprocessableEntity
	case "javagen_unavailable":
		return http.StatusServiceUnavailable
	default:
		return http.StatusUnprocessableEntity
	}
}

func writeJavaInspectorErr(w http.ResponseWriter, je *javainspector.Error) {
	if len(je.Details) > 0 {
		writeJSON(w, javaInspectorHTTPStatus(je.Code), map[string]any{
			"error_code":    je.Code,
			"error_message": je.Message,
			"details":       je.Details,
		})
		return
	}
	writeErrCode(w, javaInspectorHTTPStatus(je.Code), je.Code, je.Message)
}
