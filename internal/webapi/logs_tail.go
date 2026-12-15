package webapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"noone/internal/app"
)

func (s *Server) handleLogTail(w http.ResponseWriter, r *http.Request) {
	siteID := r.PathValue("id")
	logPath := strings.TrimSpace(r.URL.Query().Get("path"))
	var offset int64
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "offset must be a non-negative integer")
			return
		}
		offset = parsed
	}
	limit := 16 * 1024
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
			return
		}
		limit = parsed
	}
	follow := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("follow")), "true") || r.URL.Query().Get("follow") == "1"

	started := false
	flusher, _ := w.(http.Flusher)

	err := s.app.TailLogs(r.Context(), app.AdminActor(), siteID, logPath, offset, limit, follow, func(chunk app.LogTailChunk) error {
		if !started {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store, no-transform")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
			started = true
		}
		b, mErr := json.Marshal(chunk)
		if mErr != nil {
			return mErr
		}
		if _, wErr := fmt.Fprintf(w, "data: %s\n\n", b); wErr != nil {
			return wErr
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	})
	if err != nil {
		if !started {
			writeErr(w, err)
			return
		}
		errPayload, _ := json.Marshal(map[string]string{"error": err.Error()})
		_, _ = fmt.Fprintf(w, "event: error\ndata: %s\n\n", errPayload)
		if flusher != nil {
			flusher.Flush()
		}
	}
}
