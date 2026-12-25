package webapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"noone/internal/app"
	"noone/internal/httpdownload"
	"noone/internal/store"
)

const maxHTTPDownloadRequestBodyBytes = 1 << 20

func httpDownloadArgsFromJSON(raw map[string]any) (map[string]string, error) {
	if nested, ok := raw["args"].(map[string]any); ok {
		raw = nested
	}
	out := make(map[string]string, len(raw))
	for key, value := range raw {
		switch typed := value.(type) {
		case nil:
			out[key] = ""
		case string:
			out[key] = typed
		case bool:
			out[key] = httpdownload.BoolArg(typed)
		case float64:
			if typed != float64(int64(typed)) {
				return nil, fmt.Errorf("%s must be a string, boolean, or integer", key)
			}
			out[key] = strconv.FormatInt(int64(typed), 10)
		case json.Number:
			out[key] = typed.String()
		default:
			return nil, fmt.Errorf("%s must be a string, boolean, or integer", key)
		}
	}
	return out, nil
}

func decodeHTTPDownloadArgs(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	var raw map[string]any
	if err := decodeJSONLimit(w, r, &raw, maxHTTPDownloadRequestBodyBytes); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 1 MiB limit")
			return nil, false
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return nil, false
	}
	if raw == nil {
		raw = map[string]any{}
	}
	return raw, true
}

func (s *Server) handleStartHTTPDownload(w http.ResponseWriter, r *http.Request) {
	rawJSON, ok := decodeHTTPDownloadArgs(w, r)
	if !ok {
		return
	}
	args, err := httpDownloadArgsFromJSON(rawJSON)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	task, err := s.app.StartHTTPDownload(r.Context(), app.AdminActor(), r.PathValue("id"), args)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
}

func (s *Server) handleProbeHTTPDownload(w http.ResponseWriter, r *http.Request) {
	rawJSON, ok := decodeHTTPDownloadArgs(w, r)
	if !ok {
		return
	}
	args, err := httpDownloadArgsFromJSON(rawJSON)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	result, err := s.app.ProbeHTTPDownload(r.Context(), app.AdminActor(), r.PathValue("id"), args)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleListHTTPDownloads(w http.ResponseWriter, r *http.Request) {
	limit := store.DefaultHTTPDownloadListLimit
	offset := 0
	var err error
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
			return
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "offset must be a non-negative integer")
			return
		}
	}
	result, err := s.app.ListHTTPDownloads(r.Context(), r.PathValue("id"), r.URL.Query().Get("status"), limit, offset)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleGetHTTPDownload(w http.ResponseWriter, r *http.Request) {
	task, err := s.app.GetHTTPDownload(r.Context(), r.PathValue("id"), r.PathValue("taskId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

func (s *Server) handleCancelHTTPDownload(w http.ResponseWriter, r *http.Request) {
	task, err := s.app.CancelHTTPDownload(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("taskId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

func (s *Server) handleRetryHTTPDownload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Restart  bool   `json:"restart"`
		MaxBytes *int64 `json:"max_bytes"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	task, err := s.app.RetryHTTPDownload(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("taskId"), app.HTTPDownloadRetryInput{
		Restart: body.Restart, MaxBytes: body.MaxBytes,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
}

func (s *Server) handleDeleteHTTPDownload(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteHTTPDownload(r.Context(), r.PathValue("id"), r.PathValue("taskId")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleClearHTTPDownloads(w http.ResponseWriter, r *http.Request) {
	removed, err := s.app.ClearHTTPDownloads(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": removed})
}
