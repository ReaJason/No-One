package webapi

import (
	"net/http"

	"noone/internal/app"
)

func (s *Server) handleDeleteSiteTunnelPolicy(w http.ResponseWriter, r *http.Request) {
	resetPolicy, err := s.app.DeleteSiteTunnelPolicy(r.Context(), app.AdminActor(), r.PathValue("id"))
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "policy": resetPolicy}, err)
}

func (s *Server) handleGetTunnelMetrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.app.TunnelMetrics(r.Context()))
}
