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
	filter, err := parsePortScanHistoryFilter(r)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	entries, err := s.app.ListPortScanHistoryFiltered(r.Context(), r.PathValue("id"), filter)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleListProcNetHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultProcNetHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	rawMode := strings.TrimSpace(r.URL.Query().Get("include_response"))
	var mode store.ProcNetHistoryResponseMode
	switch rawMode {
	case "", string(store.ProcNetHistoryResponseAll):
		mode = store.ProcNetHistoryResponseAll
	case string(store.ProcNetHistoryResponseLatestPair):
		mode = store.ProcNetHistoryResponseLatestPair
	case string(store.ProcNetHistoryResponseLatest):
		mode = store.ProcNetHistoryResponseLatest
	case string(store.ProcNetHistoryResponseNone):
		mode = store.ProcNetHistoryResponseNone
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be one of all, latest_pair, latest, none")
		return
	}
	entries, err := s.app.QueryProcNetHistory(r.Context(), r.PathValue("id"), store.ProcNetHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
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

func (s *Server) handleListJavaContainerHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultJavaContainerHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	rawMode := strings.TrimSpace(r.URL.Query().Get("include_response"))
	var mode store.JavaContainerHistoryResponseMode
	switch rawMode {
	case "", string(store.JavaContainerHistoryResponseAll):
		mode = store.JavaContainerHistoryResponseAll
	case string(store.JavaContainerHistoryResponseLatest):
		mode = store.JavaContainerHistoryResponseLatest
	case string(store.JavaContainerHistoryResponseNone):
		mode = store.JavaContainerHistoryResponseNone
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be one of all, latest, none")
		return
	}
	entries, err := s.app.QueryJavaContainerHistory(r.Context(), r.PathValue("id"), store.JavaContainerHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleListDotNetContainerHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultDotNetContainerHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	rawMode := strings.TrimSpace(r.URL.Query().Get("include_response"))
	var mode store.DotNetContainerHistoryResponseMode
	switch rawMode {
	case "", string(store.DotNetContainerHistoryResponseAll):
		mode = store.DotNetContainerHistoryResponseAll
	case string(store.DotNetContainerHistoryResponseLatest):
		mode = store.DotNetContainerHistoryResponseLatest
	case string(store.DotNetContainerHistoryResponseNone):
		mode = store.DotNetContainerHistoryResponseNone
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be one of all, latest, none")
		return
	}
	entries, err := s.app.QueryDotNetContainerHistory(r.Context(), r.PathValue("id"), store.DotNetContainerHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleGetSitePluginsCache(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultPluginHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	rawMode := strings.TrimSpace(r.URL.Query().Get("include_response"))
	var mode store.PluginHistoryResponseMode
	switch rawMode {
	case "", string(store.PluginHistoryResponseAll):
		mode = store.PluginHistoryResponseAll
	case string(store.PluginHistoryResponseLatest):
		mode = store.PluginHistoryResponseLatest
	case string(store.PluginHistoryResponseNone):
		mode = store.PluginHistoryResponseNone
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be one of all, latest, none")
		return
	}
	resp, err := s.app.QuerySitePluginsCache(r.Context(), r.PathValue("id"), store.PluginActionHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
