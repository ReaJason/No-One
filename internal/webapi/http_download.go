package webapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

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

func decodeHTTPDownloadArgs(w http.ResponseWriter, r *http.Request) (map[string]string, bool) {
	var raw map[string]any
	if !decodeJSONOrWriteErr(w, r, &raw, decodeLimit(maxHTTPDownloadRequestBodyBytes), "request body exceeds 1 MiB limit") {
		return nil, false
	}
	if raw == nil {
		raw = map[string]any{}
	}
	args, err := httpDownloadArgsFromJSON(raw)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return nil, false
	}
	return args, true
}

func (s *Server) handleStartHTTPDownload(w http.ResponseWriter, r *http.Request) {
	args, ok := decodeHTTPDownloadArgs(w, r)
	if !ok {
		return
	}
	task, err := s.app.StartHTTPDownload(r.Context(), app.AdminActor(), r.PathValue("id"), args)
	writeKeyedResult(w, http.StatusAccepted, "task", task, err)
}

func (s *Server) handleProbeHTTPDownload(w http.ResponseWriter, r *http.Request) {
	args, ok := decodeHTTPDownloadArgs(w, r)
	if !ok {
		return
	}
	result, err := s.app.ProbeHTTPDownload(r.Context(), app.AdminActor(), r.PathValue("id"), args)
	writeResult(w, http.StatusOK, result, err)
}

func (s *Server) handleListHTTPDownloads(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := parsePaginationOrWriteErr(w, r, store.DefaultHTTPDownloadListLimit, false)
	if !ok {
		return
	}
	result, err := s.app.ListHTTPDownloads(r.Context(), r.PathValue("id"), r.URL.Query().Get("status"), limit, offset)
	writeResult(w, http.StatusOK, result, err)
}

func (s *Server) handleRetryHTTPDownload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Restart  bool   `json:"restart"`
		MaxBytes *int64 `json:"max_bytes"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	task, err := s.app.RetryHTTPDownload(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("taskId"), app.HTTPDownloadRetryInput{
		Restart: body.Restart, MaxBytes: body.MaxBytes,
	})
	writeKeyedResult(w, http.StatusAccepted, "task", task, err)
}
