package webapi

import (
	"net/http"

	"noone/internal/app"
	"noone/internal/opsec"
)

type opsecResponseWriter struct {
	http.ResponseWriter
	operation   string
	wroteHeader bool
}

func (w *opsecResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func isPreExecutionRejectionStatus(code int) bool {
	switch code {
	case http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusConflict,
		http.StatusPreconditionFailed,
		http.StatusRequestEntityTooLarge,
		http.StatusUnprocessableEntity:
		return true
	default:
		return false
	}
}

func (w *opsecResponseWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		if !isPreExecutionRejectionStatus(code) {
			w.Header().Set(opsec.HeaderOpsec, opsec.HeaderValueNoOpsec)
			w.Header().Set(opsec.HeaderOpsecOperation, w.operation)
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *opsecResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// wrapOpsecResponseWriter marks responses for executed NO OPSEC operations
// while OPSEC mode is enabled, skipping pre-execution client rejection codes.
// Errors reading the setting fail safe to enabled (the default).
func (s *Server) wrapOpsecResponseWriter(w http.ResponseWriter, r *http.Request, pattern string) http.ResponseWriter {
	enabled, err := s.app.OpsecEnabled(r.Context())
	if err != nil {
		enabled = true
	}
	if !enabled {
		return w
	}
	op, ok := opsec.RoutePatternOperation(pattern)
	if !ok || !op.NoOpsec {
		return w
	}
	return &opsecResponseWriter{
		ResponseWriter: w,
		operation:      op.ID,
	}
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
	status, err := s.app.SetOpsecEnabled(r.Context(), app.AdminActor(), *in.Enabled)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
