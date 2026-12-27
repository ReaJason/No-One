package webapi

import (
	"mime"
	"net/http"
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

func (s *Server) handleDotNetExecCompilerStatus(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetCompilerManageInput
	if !decodeActionEnvelopeOrWriteErr(w, r, &in, actionEnvelopeLimit(1<<20, true)) {
		return
	}
	in.Action = "status"
	resp, err := s.app.ManageDotNetCompiler(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	writeResult(w, http.StatusOK, resp, err)
}

func (s *Server) handleDotNetExecCompilerInstall(w http.ResponseWriter, r *http.Request) {
	var in app.DotNetCompilerManageInput
	if !decodeActionEnvelopeOrWriteErr(w, r, &in, actionEnvelopeLimit(maxDotNetRoslynHTTPBodyBytes, false)) {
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
	writeResult(w, http.StatusOK, resp, err)
}

func (s *Server) handleListDotNetExecHistory(w http.ResponseWriter, r *http.Request) {
	includeMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("include_response")))
	switch includeMode {
	case "", "all", "latest", "none":
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be all, latest, or none")
		return
	}
	limit, ok := parseLimitOrWriteErr(w, r, 0)
	if !ok {
		return
	}
	q := store.DotNetExecHistoryQuery{
		Panel:           strings.TrimSpace(r.URL.Query().Get("panel")),
		Status:          strings.TrimSpace(r.URL.Query().Get("status")),
		EntryID:         strings.TrimSpace(r.URL.Query().Get("entry_id")),
		IncludeResponse: includeMode,
		Limit:           limit,
	}
	entries, err := s.app.ListDotNetExecHistory(r.Context(), app.AdminActor(), r.PathValue("id"), q)
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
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
