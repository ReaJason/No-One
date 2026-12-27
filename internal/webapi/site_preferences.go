package webapi

import (
	"context"
	"net/http"

	"noone/internal/store"
)

func (s *Server) handleGetSitePreferences(w http.ResponseWriter, r *http.Request) {
	siteGetHandler("preferences", s.app.GetSiteWorkspacePreferences)(w, r)
}

func (s *Server) handleUpdateSitePreferences(w http.ResponseWriter, r *http.Request) {
	jsonHandler(decodeStandard, http.StatusOK, "preferences", "", func(ctx context.Context, r *http.Request, in store.SiteWorkspacePreferences) (*store.SiteWorkspacePreferences, error) {
		return s.app.UpdateSiteWorkspacePreferences(ctx, r.PathValue("id"), in)
	})(w, r)
}
