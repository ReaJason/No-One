package webapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"noone/internal/app"
	"noone/internal/httprepeater"
	"noone/internal/store"
)

type httpRepeaterRequest struct {
	Method          string                      `json:"method"`
	URL             string                      `json:"url"`
	QueryParams     []httprepeater.KeyValue     `json:"query_params,omitempty"`
	Headers         []httprepeater.KeyValue     `json:"headers,omitempty"`
	BodyType        string                      `json:"body_type,omitempty"`
	BodyText        string                      `json:"body_text,omitempty"`
	FormData        []httprepeater.FormDataItem `json:"form_data,omitempty"`
	URLEncoded      []httprepeater.KeyValue     `json:"urlencoded,omitempty"`
	Auth            httprepeater.AuthConfig     `json:"auth,omitzero"`
	TimeoutMS       *int                        `json:"timeout_ms,omitempty"`
	FollowRedirects bool                        `json:"follow_redirects,omitempty"`
	InsecureTLS     *bool                       `json:"insecure_tls,omitempty"`
	MaxBodyBytes    *int                        `json:"max_body_bytes,omitempty"`
}

func resolveHTTPRepeaterRequest(in httpRepeaterRequest) httprepeater.SendRequest {
	method := strings.TrimSpace(in.Method)
	if method == "" {
		method = http.MethodGet
	}
	rawURL := strings.TrimSpace(in.URL)
	if rawURL != "" && !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	timeoutMS := httprepeater.DefaultTimeoutMS
	if in.TimeoutMS != nil && *in.TimeoutMS > 0 {
		timeoutMS = *in.TimeoutMS
	}
	timeoutMS = max(httprepeater.MinTimeoutMS, min(httprepeater.MaxTimeoutMS, timeoutMS))

	maxBodyBytes := httprepeater.DefaultMaxBodyBytes
	if in.MaxBodyBytes != nil && *in.MaxBodyBytes > 0 {
		maxBodyBytes = *in.MaxBodyBytes
	}
	maxBodyBytes = max(httprepeater.MinMaxBodyBytes, min(httprepeater.MaxBodyBytesLimit, maxBodyBytes))

	insecureTLS := true
	if in.InsecureTLS != nil {
		insecureTLS = *in.InsecureTLS
	}

	return httprepeater.SendRequest{
		Method:          method,
		URL:             rawURL,
		QueryParams:     in.QueryParams,
		Headers:         in.Headers,
		BodyType:        in.BodyType,
		BodyText:        in.BodyText,
		FormData:        in.FormData,
		URLEncoded:      in.URLEncoded,
		Auth:            in.Auth,
		TimeoutMS:       timeoutMS,
		FollowRedirects: in.FollowRedirects,
		InsecureTLS:     &insecureTLS,
		MaxBodyBytes:    maxBodyBytes,
	}
}

func (s *Server) handleHTTPRepeater(w http.ResponseWriter, r *http.Request) {
	var in httpRepeaterRequest
	if err := decodeJSONLimit(w, r, &in, 12<<20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 12 MiB limit")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.SendHTTPRequest(r.Context(), app.AdminActor(), r.PathValue("id"), resolveHTTPRepeaterRequest(in))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePreviewHTTPRepeater(w http.ResponseWriter, r *http.Request) {
	if _, err := s.app.GetSite(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	var in httpRepeaterRequest
	if err := decodeJSONLimit(w, r, &in, 12<<20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 12 MiB limit")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	norm, err := httprepeater.NormalizeRequest(resolveHTTPRepeaterRequest(in))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"method":      norm.Method,
		"url":         norm.URL,
		"raw_request": norm.RawRequest,
	})
}

func (s *Server) handleListHTTPRepeaterHistory(w http.ResponseWriter, r *http.Request) {
	limit := store.DefaultHTTPRepeaterHistoryLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
			return
		}
		limit = v
	}
	rawMode := strings.TrimSpace(r.URL.Query().Get("include_response"))
	var mode store.HTTPRepeaterHistoryResponseMode
	switch rawMode {
	case "", string(store.HTTPRepeaterHistoryResponseAll):
		mode = store.HTTPRepeaterHistoryResponseAll
	case string(store.HTTPRepeaterHistoryResponseLatest):
		mode = store.HTTPRepeaterHistoryResponseLatest
	case string(store.HTTPRepeaterHistoryResponseNone):
		mode = store.HTTPRepeaterHistoryResponseNone
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "include_response must be one of all, latest, none")
		return
	}
	entries, err := s.app.QueryHTTPRepeaterHistory(r.Context(), r.PathValue("id"), store.HTTPRepeaterHistoryQuery{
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

func (s *Server) handleAppendHTTPRepeaterHistory(w http.ResponseWriter, r *http.Request) {
	var in store.HTTPRepeaterHistoryEntry
	if err := decodeJSONLimit(w, r, &in, 16<<20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "history entry exceeds 16 MiB limit")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saved, err := s.app.AppendHTTPRepeaterHistory(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"entry": saved})
}
