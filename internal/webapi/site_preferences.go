package webapi

import (
	"net/http"

	"noone/internal/store"
)

func (s *Server) handleGetSitePreferences(w http.ResponseWriter, r *http.Request) {
	prefs, err := s.app.GetSiteWorkspacePreferences(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preferences": prefs})
}

func (s *Server) handleUpdateSitePreferences(w http.ResponseWriter, r *http.Request) {
	var in store.SiteWorkspacePreferences
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	prefs, err := s.app.UpdateSiteWorkspacePreferences(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preferences": prefs})
}
