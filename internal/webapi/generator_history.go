package webapi

import (
	"context"
	"net/http"

	"noone/internal/store"
)

func (s *Server) handleListGeneratorHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := parseLimitOrWriteErr(w, r, store.DefaultGeneratorHistoryLimit)
	if !ok {
		return
	}
	entries, err := s.app.ListGeneratorHistory(r.Context(), limit)
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
}

func (s *Server) handleAppendGeneratorHistory(w http.ResponseWriter, r *http.Request) {
	jsonHandler(decodeLimit(16<<20), http.StatusCreated, "entry", "generator history entry exceeds 16 MiB limit", func(ctx context.Context, _ *http.Request, in store.GeneratorHistoryEntry) (*store.GeneratorHistoryEntry, error) {
		return s.app.AppendGeneratorHistory(ctx, in)
	})(w, r)
}

func (s *Server) handleDeleteGeneratorHistory(w http.ResponseWriter, r *http.Request) {
	writeOKResult(w, s.app.DeleteGeneratorHistory(r.Context(), r.PathValue("entryId")))
}
