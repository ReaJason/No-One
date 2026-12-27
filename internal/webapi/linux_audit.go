package webapi

import (
	"net/http"

	"noone/internal/store"
)

func (s *Server) handleRunLinuxPrivAudit(w http.ResponseWriter, r *http.Request) {
	siteActionHandler(1<<20, true, s.app.RunLinuxPrivAudit)(w, r)
}

func (s *Server) handleListLinuxPrivAuditHistory(w http.ResponseWriter, r *http.Request) {
	siteListLimitHandler(store.DefaultLinuxAuditHistoryLimit, "entries", s.app.ListLinuxPrivAuditHistory)(w, r)
}
