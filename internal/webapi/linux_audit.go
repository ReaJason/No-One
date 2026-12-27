package webapi

import (
	"net/http"

	"noone/internal/app"
	"noone/internal/linuxaudit"
	"noone/internal/store"
)

func (s *Server) handleRunLinuxPrivAudit(w http.ResponseWriter, r *http.Request) {
	var in linuxaudit.AuditRequest
	if err := decodeActionEnvelopeOpt(w, r, 1<<20, true, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	report, err := s.app.RunLinuxPrivAudit(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleListLinuxPrivAuditHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultLinuxAuditHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	entries, err := s.app.ListLinuxPrivAuditHistory(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}
