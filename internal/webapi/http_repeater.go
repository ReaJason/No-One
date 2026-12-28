package webapi

import (
	"net"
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
	if looksLikeBareHTTPTarget(rawURL) {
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

func looksLikeBareHTTPTarget(raw string) bool {
	if raw == "" || strings.Contains(raw, "://") || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "?") || strings.HasPrefix(raw, "#") {
		return false
	}
	authority := raw
	if idx := strings.IndexAny(authority, "/?#"); idx >= 0 {
		authority = authority[:idx]
	}
	if authority == "" {
		return false
	}
	if strings.HasPrefix(authority, "[") {
		if host, port, err := net.SplitHostPort(authority); err == nil {
			return net.ParseIP(host) != nil && isValidHTTPPort(port)
		}
		if strings.HasSuffix(authority, "]") {
			return net.ParseIP(authority[1:len(authority)-1]) != nil
		}
		return false
	}
	host := authority
	hasPort := false
	if h, p, err := net.SplitHostPort(authority); err == nil {
		if h == "" || !isValidHTTPPort(p) {
			return false
		}
		host = h
		hasPort = true
	} else if strings.Contains(authority, ":") {
		return false
	}
	if strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil {
		return true
	}
	if hasPort {
		return isValidHostLabelSequence(host)
	}
	return strings.Contains(host, ".") && isValidHostLabelSequence(host)
}

func isValidHTTPPort(raw string) bool {
	if raw == "" {
		return false
	}
	port, err := strconv.Atoi(raw)
	return err == nil && port >= 1 && port <= 65535
}

func isValidHostLabelSequence(host string) bool {
	if host == "" {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

func (s *Server) handleHTTPRepeater(w http.ResponseWriter, r *http.Request) {
	var in httpRepeaterRequest
	if !decodeJSONOrWriteErr(w, r, &in, decodeLimit(12<<20), "request body exceeds 12 MiB limit") {
		return
	}
	resp, err := s.app.SendHTTPRequest(r.Context(), app.AdminActor(), r.PathValue("id"), resolveHTTPRepeaterRequest(in))
	writeResult(w, http.StatusOK, resp, err)
}

func (s *Server) handlePreviewHTTPRepeater(w http.ResponseWriter, r *http.Request) {
	if _, err := s.app.GetSite(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	var in httpRepeaterRequest
	if !decodeJSONOrWriteErr(w, r, &in, decodeLimit(12<<20), "request body exceeds 12 MiB limit") {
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
	limit, ok := parseLimitOrWriteErr(w, r, store.DefaultHTTPRepeaterHistoryLimit)
	if !ok {
		return
	}
	mode, ok := parseHistoryResponseMode[store.HTTPRepeaterHistoryResponseMode](w, r, false)
	if !ok {
		return
	}
	entries, err := s.app.QueryHTTPRepeaterHistory(r.Context(), r.PathValue("id"), store.HTTPRepeaterHistoryQuery{
		Limit:        limit,
		EntryID:      strings.TrimSpace(r.URL.Query().Get("entry_id")),
		ResponseMode: mode,
	})
	writeKeyedResult(w, http.StatusOK, "entries", entries, err)
}

func (s *Server) handleAppendHTTPRepeaterHistory(w http.ResponseWriter, r *http.Request) {
	var in store.HTTPRepeaterHistoryEntry
	if !decodeJSONOrWriteErr(w, r, &in, decodeLimit(16<<20), "history entry exceeds 16 MiB limit") {
		return
	}
	saved, err := s.app.AppendHTTPRepeaterHistory(r.Context(), r.PathValue("id"), in)
	writeKeyedResult(w, http.StatusCreated, "entry", saved, err)
}
