package webapi

import (
	"net/http"
	"strings"

	"noone/internal/store"
)

func parseHistoryResponseMode[T ~string](w http.ResponseWriter, r *http.Request, allowLatestPair bool) (T, bool) {
	rawMode := strings.TrimSpace(r.URL.Query().Get("include_response"))
	switch rawMode {
	case "", "all":
		return T("all"), true
	case "latest", "none":
		return T(rawMode), true
	case "latest_pair":
		if allowLatestPair {
			return T(rawMode), true
		}
	}
	if allowLatestPair {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be one of all, latest_pair, latest, none")
	} else {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be one of all, latest, none")
	}
	return "", false
}

func (s *Server) handleListCachedFSFiles(w http.ResponseWriter, r *http.Request) {
	siteID := r.PathValue("id")
	if targetPath := strings.TrimSpace(r.URL.Query().Get("path")); targetPath != "" {
		entries, err := s.app.ListCachedFSFileReads(r.Context(), siteID, targetPath)
		writeKeyedResult(w, http.StatusOK, "entries", entries, err)
		return
	}
	limit, ok := parseLimitOrWriteErr(w, r, store.DefaultFSFileCacheLimit)
	if !ok {
		return
	}
	files, err := s.app.ListCachedFSFiles(r.Context(), siteID, limit)
	writeKeyedResult(w, http.StatusOK, "files", files, err)
}

func (s *Server) handleListPortScanHistory(w http.ResponseWriter, r *http.Request) {
	filter, err := parsePortScanHistoryFilter(r)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	entries, err := s.app.ListPortScanHistoryFiltered(r.Context(), r.PathValue("id"), filter)
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
}

func (s *Server) handleListProcNetHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parseLimitOrWriteErr(w, r, store.DefaultProcNetHistoryLimit)
	if !ok {
		return
	}
	mode, ok := parseHistoryResponseMode[store.ProcNetHistoryResponseMode](w, r, true)
	if !ok {
		return
	}
	entries, err := s.app.QueryProcNetHistory(r.Context(), r.PathValue("id"), store.ProcNetHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
}

func (s *Server) handleListJavaContainerHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parseLimitOrWriteErr(w, r, store.DefaultJavaContainerHistoryLimit)
	if !ok {
		return
	}
	mode, ok := parseHistoryResponseMode[store.JavaContainerHistoryResponseMode](w, r, false)
	if !ok {
		return
	}
	entries, err := s.app.QueryJavaContainerHistory(r.Context(), r.PathValue("id"), store.JavaContainerHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
}

func (s *Server) handleListDotNetContainerHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parseLimitOrWriteErr(w, r, store.DefaultDotNetContainerHistoryLimit)
	if !ok {
		return
	}
	mode, ok := parseHistoryResponseMode[store.DotNetContainerHistoryResponseMode](w, r, false)
	if !ok {
		return
	}
	entries, err := s.app.QueryDotNetContainerHistory(r.Context(), r.PathValue("id"), store.DotNetContainerHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
}

func (s *Server) handleGetSitePluginsCache(w http.ResponseWriter, r *http.Request) {
	limit, ok := parseLimitOrWriteErr(w, r, store.DefaultPluginHistoryLimit)
	if !ok {
		return
	}
	mode, ok := parseHistoryResponseMode[store.PluginHistoryResponseMode](w, r, false)
	if !ok {
		return
	}
	resp, err := s.app.QuerySitePluginsCache(r.Context(), r.PathValue("id"), store.PluginActionHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	writeResult(w, http.StatusOK, resp, err)
}
