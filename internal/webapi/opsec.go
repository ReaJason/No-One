package webapi

import (
	"net/http"

	"noone/internal/opsec"
)

// applyOpsecHeaders marks responses for NO OPSEC operations while OPSEC mode
// is enabled. The frontend turns these headers into explicit warnings. Errors
// reading the setting fail safe to enabled (the default).
func (s *Server) applyOpsecHeaders(w http.ResponseWriter, r *http.Request, pattern string) {
	enabled, err := s.app.OpsecEnabled(r.Context())
	if err != nil {
		enabled = true
	}
	if !enabled {
		return
	}
	op, ok := opsec.RoutePatternOperation(pattern)
	if !ok || !op.NoOpsec {
		return
	}
	w.Header().Set(opsec.HeaderOpsec, opsec.HeaderValueNoOpsec)
	w.Header().Set(opsec.HeaderOpsecOperation, op.ID)
}

func (s *Server) handleGetOpsec(w http.ResponseWriter, r *http.Request) {
	status, err := s.app.GetOpsecStatus(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleSetOpsec(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if in.Enabled == nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "enabled is required")
		return
	}
	status, err := s.app.SetOpsecEnabled(r.Context(), *in.Enabled)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
