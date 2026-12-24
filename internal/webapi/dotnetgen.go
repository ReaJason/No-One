package webapi

import "net/http"

func (s *Server) handleDotNetGenCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.app.DotNetGenCatalog())
}
