package webapi

import (
	"mime"
	"net/http"
	"strconv"
	"strings"

	"noone/internal/app"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

const (
	maxDotNetAssemblyHTTPBodyBytes = 32 << 20
	maxDotNetBundleHTTPBodyBytes   = 48 << 20
	maxDotNetRoslynHTTPBodyBytes   = 96 << 20
)

func (s *Server) handleDotNetExecStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.app.GetDotNetExecStatus(r.Context(), app.AdminActor(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleDotNetExecAssemblyInspect(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetAssemblyInspectInput
	if err := decodeActionEnvelope(w, r, maxDotNetAssemblyHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectDotNetAssembly(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecAssemblyInvoke(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetAssemblyInvokeInput
	if err := decodeActionEnvelope(w, r, maxDotNetAssemblyHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InvokeDotNetAssembly(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecSnippetCompile(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetSnippetCompileInput
	if err := decodeActionEnvelope(w, r, 4<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.CompileDotNetSnippet(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecSnippetRun(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetSnippetRunInput
	if err := decodeActionEnvelope(w, r, 4<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.RunDotNetSnippet(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecCompilerStatus(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetCompilerManageInput
	if err := decodeActionEnvelopeOpt(w, r, 1<<20, true, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	in.Action = "status"
	resp, err := s.app.ManageDotNetCompiler(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecCompilerInstall(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetCompilerManageInput
	if err := decodeActionEnvelope(w, r, maxDotNetRoslynHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch action {
	case "":
		in.Action = "install"
	case "install", "compiler_install", "uninstall", "compiler_uninstall":
		in.Action = action
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "action must be install or uninstall")
		return
	}
	resp, err := s.app.ManageDotNetCompiler(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecInteropInspect(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetInteropInspectInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectDotNetInterop(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecInteropRuntime(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetInteropRuntimeInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.ManageDotNetInteropRuntime(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecInteropNative(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetInteropNativeInput
	if err := decodeActionEnvelope(w, r, 4<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InvokeDotNetInteropNative(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecBundleLoad(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetBundleLoadInput
	if err := decodeActionEnvelope(w, r, maxDotNetBundleHTTPBodyBytes, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.LoadDotNetBundle(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecBundleInspect(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetBundleInspectInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InspectDotNetBundle(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecBundleInvoke(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetBundleInvokeInput
	if err := decodeActionEnvelope(w, r, 2<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.InvokeDotNetBundle(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDotNetExecBundleUnload(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetBundleUnloadInput
	if err := decodeActionEnvelope(w, r, 1<<20, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.UnloadDotNetBundle(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListDotNetExecHistory(w http.ResponseWriter, r *http.Request) {
	includeMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("include_response")))
	switch includeMode {
	case "", "all", "latest", "none":
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be all, latest, or none")
		return
	}
	q := store.DotNetExecHistoryQuery{
		Panel:           strings.TrimSpace(r.URL.Query().Get("panel")),
		Status:          strings.TrimSpace(r.URL.Query().Get("status")),
		EntryID:         strings.TrimSpace(r.URL.Query().Get("entry_id")),
		IncludeResponse: includeMode,
	}
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n <= 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
			return
		}
		q.Limit = n
	}
	entries, err := s.app.ListDotNetExecHistory(r.Context(), app.AdminActor(), r.PathValue("id"), q)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleGetDotNetExecArtifact(w http.ResponseWriter, r *http.Request) {
	art, err := s.app.GetDotNetExecArtifact(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("artifactId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	safe := dotnetexec.SanitizeArtifactFilename(art.Filename)
	disp := mime.FormatMediaType("attachment", map[string]string{"filename": safe})
	if disp == "" {
		disp = `attachment; filename="snippet-assembly.dll"`
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", disp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(art.Bytes)
}

func dotNetExecHTTPStatus(code string) int {
	switch code {
	case "path_not_allowed", "authorization_required":
		return http.StatusForbidden
	case "invalid_input", "invalid_argument", "invalid_action", "unsupported_runtime", "unsupported_platform", "platform_mismatch", "invalid_payload", "unsupported_parent_context":
		return http.StatusBadRequest
	case "connector_upgrade_required", "roslyn_not_installed", "compiler_unavailable":
		return http.StatusPreconditionFailed
	case "payload_too_large":
		return http.StatusRequestEntityTooLarge
	case "not_found", "artifact_not_found", "handle_not_found", "bundle_not_found":
		return http.StatusNotFound
	case "handle_in_use", "bundle_in_use":
		return http.StatusConflict
	case "too_many_active_executions":
		return http.StatusTooManyRequests
	case "zip_bomb_suspected", "helper_staging_unavailable":
		return http.StatusUnprocessableEntity
	case "timeout":
		return http.StatusGatewayTimeout
	default:
		return http.StatusUnprocessableEntity
	}
}

func writeDotNetExecErr(w http.ResponseWriter, de *dotnetexec.Error) {
	writeErrCode(w, dotNetExecHTTPStatus(de.Code), de.Code, de.Message)
}
