package webapi

import (
	"net/http"
	"strconv"
	"strings"

	"noone/internal/store"
)

func parsePositiveLimitParam(r *http.Request, defaultLimit int) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return defaultLimit, true
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

func (s *Server) handleGetSiteCacheSummary(w http.ResponseWriter, r *http.Request) {
	summary, err := s.app.GetSiteCacheSummary(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"summary": summary})
}

func (s *Server) handleListCachedFSDirs(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultFSDirCacheLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	dirs, err := s.app.ListCachedFSDirs(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dirs": dirs})
}

func (s *Server) handleListCachedFSFiles(w http.ResponseWriter, r *http.Request) {
	siteID := r.PathValue("id")
	if targetPath := strings.TrimSpace(r.URL.Query().Get("path")); targetPath != "" {
		entries, err := s.app.ListCachedFSFileReads(r.Context(), siteID, targetPath)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
		return
	}
	limit, ok := parsePositiveLimitParam(r, store.DefaultFSFileCacheLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	files, err := s.app.ListCachedFSFiles(r.Context(), siteID, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleClearSiteFSCache(w http.ResponseWriter, r *http.Request) {
	if err := s.app.ClearSiteFSCache(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListPortScanHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultPortScanHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	entries, err := s.app.ListPortScanHistory(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleDeletePortScanHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeletePortScanHistory(r.Context(), r.PathValue("id"), r.PathValue("entryId")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClearPortScanHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.app.ClearPortScanHistory(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListProcNetHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultProcNetHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	entries, err := s.app.ListProcNetHistory(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleDeleteProcNetHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteProcNetHistory(r.Context(), r.PathValue("id"), r.PathValue("entryId")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClearProcNetHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.app.ClearProcNetHistory(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetSitePluginsCache(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultPluginHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	resp, err := s.app.GetSitePluginsCache(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleClearSitePluginsCache(w http.ResponseWriter, r *http.Request) {
	if err := s.app.ClearSitePluginsCache(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
