package webapi

import (
	"errors"
	"net/http"

	"noone/internal/store"
)

func (s *Server) handleListGeneratorHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parsePositiveLimitParam(r, store.DefaultGeneratorHistoryLimit)
	if !ok {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	entries, err := s.app.ListGeneratorHistory(r.Context(), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleAppendGeneratorHistory(w http.ResponseWriter, r *http.Request) {
	var in store.GeneratorHistoryEntry
	if err := decodeJSONLimit(w, r, &in, 16<<20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "generator history entry exceeds 16 MiB limit")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saved, err := s.app.AppendGeneratorHistory(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"entry": saved})
}

func (s *Server) handleDeleteGeneratorHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteGeneratorHistory(r.Context(), r.PathValue("entryId")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
