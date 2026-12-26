package httprepeater

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

const (
	PluginID            = "net.http_repeater"
	PluginVer           = "1.0.0"
	DefaultTimeoutMS    = 10000
	MinTimeoutMS        = 500
	MaxTimeoutMS        = 25000
	DefaultMaxBodyBytes = 2 * 1024 * 1024
	MinMaxBodyBytes     = 1024
	MaxBodyBytesLimit   = 4 * 1024 * 1024
	MaxRequestBodyBytes = 8 * 1024 * 1024
	MaxBinaryHexBytes   = 4096
)

var allowedMethods = map[string]bool{
	"GET":     true,
	"POST":    true,
	"PUT":     true,
	"DELETE":  true,
	"PATCH":   true,
	"HEAD":    true,
	"OPTIONS": true,
}

type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type KeyValue struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
}

type FormDataItem struct {
	Key           string `json:"key"`
	Type          string `json:"type"` // text | file
	Value         string `json:"value,omitempty"`
	FileName      string `json:"file_name,omitempty"`
	ContentType   string `json:"content_type,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
	Enabled       bool   `json:"enabled"`
}

type AuthConfig struct {
	Type     string `json:"type"` // none | basic | bearer | api_key
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Token    string `json:"token,omitempty"`
	Key      string `json:"key,omitempty"`
	Value    string `json:"value,omitempty"`
	In       string `json:"in,omitempty"` // header | query
}

type SendRequest struct {
	Method          string
	URL             string
	QueryParams     []KeyValue
	Headers         []KeyValue
	BodyType        string // none | json | form_data | urlencoded | raw | xml
	BodyText        string
	FormData        []FormDataItem
	URLEncoded      []KeyValue
	Auth            AuthConfig
	TimeoutMS       int
	FollowRedirects bool
	InsecureTLS     *bool
	MaxBodyBytes    int
}

type HeaderEntry struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type SendResponse struct {
	Method             string        `json:"method"`
	URL                string        `json:"url"`
	FinalURL           string        `json:"final_url"`
	StatusCode         int           `json:"status_code"`
	StatusText         string        `json:"status_text"`
	Protocol           string        `json:"protocol"`
	Headers            []HeaderEntry `json:"headers"`
	ContentType        string        `json:"content_type"`
	BodyText           string        `json:"body_text"`
	BodyBase64         string        `json:"body_base64,omitempty"`
	BodyHex            string        `json:"body_hex,omitempty"`
	IsBinary           bool          `json:"is_binary"`
	BodySize           int           `json:"body_size"`
	Truncated          bool          `json:"truncated,omitempty"`
	DurationMS         int64         `json:"duration_ms"`
	Backend            string        `json:"backend"`
	RawRequest         string        `json:"raw_request"`
	RawResponse        string        `json:"raw_response"`
	DecodedRawResponse string        `json:"decoded_raw_response,omitempty"`
	Decompressed       bool          `json:"decompressed,omitempty"`
}

type NormalizedRequest struct {
	Method          string
	URL             string
	ParsedURL       *url.URL
	Headers         []HeaderEntry
	HeaderWire      string
	Body            []byte
	TimeoutMS       int
	FollowRedirects bool
	InsecureTLS     bool
	MaxBodyBytes    int
	RawRequest      string
}

func NormalizeRequest(req SendRequest) (NormalizedRequest, error) {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		return NormalizedRequest{}, &Error{Code: "invalid_method", Message: "HTTP method is required"}
	}
	if !allowedMethods[method] {
		return NormalizedRequest{}, &Error{Code: "invalid_method", Message: fmt.Sprintf("unsupported HTTP method %q", method)}
	}

	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		return NormalizedRequest{}, &Error{Code: "invalid_url", Message: "target URL is required"}
	}
	if !strings.Contains(rawURL, "://") {
		return NormalizedRequest{}, &Error{Code: "invalid_url", Message: "URL scheme (http or https) is required"}
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return NormalizedRequest{}, &Error{Code: "invalid_url", Message: fmt.Sprintf("invalid URL: %v", err)}
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return NormalizedRequest{}, &Error{Code: "invalid_url", Message: fmt.Sprintf("unsupported URL scheme %q (only http and https are allowed)", parsed.Scheme)}
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return NormalizedRequest{}, &Error{Code: "invalid_url", Message: "URL host is required"}
	}
	parsed.Scheme = scheme

	if req.QueryParams != nil {
		parts := make([]string, 0, len(req.QueryParams))
		for _, qp := range req.QueryParams {
			if !qp.Enabled {
				continue
			}
			k := strings.TrimSpace(qp.Key)
			if k == "" {
				continue
			}
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(qp.Value))
		}
		parsed.RawQuery = strings.Join(parts, "&")
	}

	authType := strings.ToLower(strings.TrimSpace(req.Auth.Type))
	if authType == "api_key" && strings.ToLower(strings.TrimSpace(req.Auth.In)) == "query" {
		ak := strings.TrimSpace(req.Auth.Key)
		if ak != "" {
			extra := url.QueryEscape(ak) + "=" + url.QueryEscape(req.Auth.Value)
			if parsed.RawQuery == "" {
				parsed.RawQuery = extra
			} else {
				parsed.RawQuery += "&" + extra
			}
		}
	}

	headers := make([]HeaderEntry, 0, len(req.Headers)+2)
	for _, h := range req.Headers {
		if !h.Enabled {
			continue
		}
		k := strings.TrimSpace(h.Key)
		if k == "" {
			continue
		}
		v := strings.TrimSpace(h.Value)
		if strings.ContainsAny(k, "\r\n:") || strings.ContainsAny(v, "\r\n") {
			return NormalizedRequest{}, &Error{Code: "invalid_header", Message: fmt.Sprintf("header %q contains forbidden characters", k)}
		}
		headers = append(headers, HeaderEntry{Key: k, Value: v})
	}

	switch authType {
	case "", "none":
	case "basic":
		creds := base64.StdEncoding.EncodeToString([]byte(req.Auth.Username + ":" + req.Auth.Password))
		headers = upsertHeader(headers, "Authorization", "Basic "+creds)
	case "bearer":
		tok := strings.TrimSpace(req.Auth.Token)
		if tok != "" {
			if strings.ContainsAny(tok, "\r\n") {
				return NormalizedRequest{}, &Error{Code: "invalid_auth", Message: "bearer token contains newline characters"}
			}
			headers = upsertHeader(headers, "Authorization", "Bearer "+tok)
		}
	case "api_key":
		inWhere := strings.ToLower(strings.TrimSpace(req.Auth.In))
		if inWhere == "" || inWhere == "header" {
			ak := strings.TrimSpace(req.Auth.Key)
			av := strings.TrimSpace(req.Auth.Value)
			if ak != "" {
				if strings.ContainsAny(ak, "\r\n:") || strings.ContainsAny(av, "\r\n") {
					return NormalizedRequest{}, &Error{Code: "invalid_auth", Message: "API key header contains forbidden characters"}
				}
				headers = upsertHeader(headers, ak, av)
			}
		}
	default:
		return NormalizedRequest{}, &Error{Code: "invalid_auth", Message: fmt.Sprintf("unsupported auth type %q", req.Auth.Type)}
	}

	bodyType := strings.ToLower(strings.TrimSpace(req.BodyType))
	var bodyBytes []byte
	var autoContentType string
	switch bodyType {
	case "", "none":
	case "json":
		bodyBytes = []byte(req.BodyText)
		autoContentType = "application/json"
	case "xml":
		bodyBytes = []byte(req.BodyText)
		autoContentType = "application/xml"
	case "raw":
		bodyBytes = []byte(req.BodyText)
		autoContentType = "text/plain; charset=utf-8"
	case "urlencoded":
		parts := make([]string, 0, len(req.URLEncoded))
		for _, item := range req.URLEncoded {
			if !item.Enabled {
				continue
			}
			k := strings.TrimSpace(item.Key)
			if k == "" {
				continue
			}
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(item.Value))
		}
		bodyBytes = []byte(strings.Join(parts, "&"))
		autoContentType = "application/x-www-form-urlencoded"
	case "form_data":
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for _, item := range req.FormData {
			if !item.Enabled {
				continue
			}
			k := strings.TrimSpace(item.Key)
			if k == "" {
				continue
			}
			kind := strings.ToLower(strings.TrimSpace(item.Type))
			if kind == "file" {
				fileBytes, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(item.ContentBase64))
				if decErr != nil {
					return NormalizedRequest{}, &Error{Code: "invalid_body", Message: fmt.Sprintf("invalid base64 file content for field %q", k)}
				}
				fileName := strings.TrimSpace(item.FileName)
				if fileName == "" {
					fileName = "upload.bin"
				}
				ct := strings.TrimSpace(item.ContentType)
				if ct == "" {
					ct = "application/octet-stream"
				}
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf("form-data; name=%q; filename=%q", k, fileName))
				h.Set("Content-Type", ct)
				part, perr := mw.CreatePart(h)
				if perr != nil {
					return NormalizedRequest{}, &Error{Code: "invalid_body", Message: perr.Error()}
				}
				if _, werr := part.Write(fileBytes); werr != nil {
					return NormalizedRequest{}, &Error{Code: "invalid_body", Message: werr.Error()}
				}
			} else {
				if ferr := mw.WriteField(k, item.Value); ferr != nil {
					return NormalizedRequest{}, &Error{Code: "invalid_body", Message: ferr.Error()}
				}
			}
		}
		if cerr := mw.Close(); cerr != nil {
			return NormalizedRequest{}, &Error{Code: "invalid_body", Message: cerr.Error()}
		}
		bodyBytes = buf.Bytes()
		autoContentType = mw.FormDataContentType()
	default:
		return NormalizedRequest{}, &Error{Code: "invalid_body", Message: fmt.Sprintf("unsupported body type %q", req.BodyType)}
	}

	if len(bodyBytes) > MaxRequestBodyBytes {
		return NormalizedRequest{}, &Error{Code: "payload_too_large", Message: fmt.Sprintf("request body exceeds maximum (%d bytes)", MaxRequestBodyBytes)}
	}

	if autoContentType != "" {
		if bodyType == "form_data" {
			headers = upsertHeader(headers, "Content-Type", autoContentType)
		} else if !hasHeader(headers, "Content-Type") {
			headers = append(headers, HeaderEntry{Key: "Content-Type", Value: autoContentType})
		}
	}

	if req.TimeoutMS < MinTimeoutMS || req.TimeoutMS > MaxTimeoutMS {
		return NormalizedRequest{}, &Error{
			Code:    "invalid_timeout",
			Message: fmt.Sprintf("timeout_ms must be between %d and %d", MinTimeoutMS, MaxTimeoutMS),
		}
	}
	if req.MaxBodyBytes < MinMaxBodyBytes || req.MaxBodyBytes > MaxBodyBytesLimit {
		return NormalizedRequest{}, &Error{
			Code:    "invalid_max_body_bytes",
			Message: fmt.Sprintf("max_body_bytes must be between %d and %d", MinMaxBodyBytes, MaxBodyBytesLimit),
		}
	}
	if req.InsecureTLS == nil {
		return NormalizedRequest{}, &Error{
			Code:    "invalid_tls",
			Message: "insecure_tls is required",
		}
	}

	var hdrBuf strings.Builder
	for _, h := range headers {
		hdrBuf.WriteString(h.Key)
		hdrBuf.WriteString(": ")
		hdrBuf.WriteString(h.Value)
		hdrBuf.WriteString("\r\n")
	}

	finalURL := parsed.String()
	rawReq := formatRawRequest(method, parsed, headers, bodyBytes)

	return NormalizedRequest{
		Method:          method,
		URL:             finalURL,
		ParsedURL:       parsed,
		Headers:         headers,
		HeaderWire:      hdrBuf.String(),
		Body:            bodyBytes,
		TimeoutMS:       req.TimeoutMS,
		FollowRedirects: req.FollowRedirects,
		InsecureTLS:     *req.InsecureTLS,
		MaxBodyBytes:    req.MaxBodyBytes,
		RawRequest:      rawReq,
	}, nil
}

type Client struct {
	pc      session.EndpointSession
	payload []byte
	sha256  []byte
	entry   string
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return &Client{
		pc:      pc,
		payload: payload,
		sha256:  session.ComputePluginSHA256(payload),
		entry:   entry,
	}
}

func (c *Client) SendContext(ctx context.Context, req SendRequest) (*SendResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm, err := NormalizeRequest(req)
	if err != nil {
		return nil, err
	}

	followFlag := "0"
	if norm.FollowRedirects {
		followFlag = "1"
	}
	insecureFlag := "0"
	if norm.InsecureTLS {
		insecureFlag = "1"
	}

	args := map[string]any{
		"m":  norm.Method,
		"u":  norm.URL,
		"h":  norm.HeaderWire,
		"t":  int32(norm.TimeoutMS),
		"r":  followFlag,
		"k":  insecureFlag,
		"mx": int32(norm.MaxBodyBytes),
	}
	if len(norm.Body) > 0 {
		args["b"] = norm.Body
	}
	pluginTimeout := min(uint32(norm.TimeoutMS+4000), session.MaxTimeoutMS)

	res, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: pluginTimeout,
	})
	if err != nil {
		return nil, err
	}
	if !res.OK {
		return nil, &Error{
			Code:    fallbackStr(res.ErrorCode, "plugin_exec_failed"),
			Message: fallbackStr(res.ErrorMessage, res.ErrorCode),
		}
	}

	return DecodeResponse(norm, res.Data, res.DurationMS)
}

func DecodeResponse(norm NormalizedRequest, data map[string]any, fallbackDurMS int64) (*SendResponse, error) {
	if data == nil {
		return nil, &Error{Code: "empty_response", Message: "http repeater plugin returned empty response"}
	}
	if ntlv.ScalarString(data["ok"]) != "1" {
		code := fallbackStr(ntlv.ScalarString(data["error_code"]), "request_failed")
		msg := fallbackStr(ntlv.ScalarString(data["error_message"]), code)
		return nil, &Error{Code: code, Message: msg}
	}

	scRaw := strings.TrimSpace(ntlv.ScalarString(data["sc"]))
	statusCode, err := strconv.Atoi(scRaw)
	if err != nil || statusCode < 100 || statusCode > 599 {
		return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("invalid HTTP status code %q", scRaw)}
	}
	statusText := strings.TrimSpace(ntlv.ScalarString(data["st"]))
	proto := fallbackStr(strings.TrimSpace(ntlv.ScalarString(data["pv"])), "HTTP/1.1")
	rawHdrs := ntlv.ScalarString(data["rh"])
	headers, err := parseResponseHeaders(rawHdrs)
	if err != nil {
		return nil, err
	}
	contentType := firstHeaderValue(headers, "Content-Type")
	contentEncoding := strings.ToLower(strings.TrimSpace(firstHeaderValue(headers, "Content-Encoding")))

	bodyBytes := anyBytes(data["rb"])
	zFlag := strings.TrimSpace(ntlv.ScalarString(data["z"]))
	switch zFlag {
	case "":
	case "g":
		if len(bodyBytes) > 0 {
			inflated, zErr := gunzipCapped(bodyBytes, MaxBodyBytesLimit*2)
			if zErr != nil {
				return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("failed to decompress plugin payload: %v", zErr)}
			}
			bodyBytes = inflated
		}
	default:
		return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("unsupported plugin payload compression %q", zFlag)}
	}

	bodySize := len(bodyBytes)
	if szStr := strings.TrimSpace(ntlv.ScalarString(data["sz"])); szStr != "" {
		parsedSz, szErr := strconv.Atoi(szStr)
		if szErr != nil || parsedSz < 0 {
			return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("invalid response body size %q", szStr)}
		}
		if parsedSz > bodySize {
			bodySize = parsedSz
		}
	}

	truncated := strings.TrimSpace(ntlv.ScalarString(data["tr"])) == "1"

	displayBytes := bodyBytes
	decompressed := false
	if !truncated && strings.Contains(contentEncoding, "gzip") && len(bodyBytes) > 0 {
		inflated, gzErr := gunzipCapped(bodyBytes, MaxBodyBytesLimit*2)
		if gzErr != nil {
			return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("failed to decompress gzip response body: %v", gzErr)}
		}
		displayBytes = inflated
		decompressed = true
	}

	isBinary := detectBinary(displayBytes, contentType)
	var bodyText, bodyB64, bodyHex string
	if isBinary {
		if len(displayBytes) <= DefaultMaxBodyBytes {
			bodyB64 = base64.StdEncoding.EncodeToString(displayBytes)
		}
		previewLen := min(len(displayBytes), MaxBinaryHexBytes)
		bodyHex = hex.Dump(displayBytes[:previewLen])
		bodyText = fmt.Sprintf("[binary body: %d bytes]", len(displayBytes))
	} else {
		bodyText = string(displayBytes)
	}

	durMS := fallbackDurMS
	if msRaw := strings.TrimSpace(ntlv.ScalarString(data["ms"])); msRaw != "" {
		parsedDur, msErr := strconv.ParseInt(msRaw, 10, 64)
		if msErr != nil || parsedDur < 0 {
			return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("invalid response duration %q", msRaw)}
		}
		durMS = parsedDur
	}
	backend := strings.TrimSpace(ntlv.ScalarString(data["b"]))
	finalURL := fallbackStr(strings.TrimSpace(ntlv.ScalarString(data["fu"])), norm.URL)

	var rawResp, decodedRawResp string
	if decompressed {
		rawResp = formatWireCompressedRawResponse(proto, statusCode, statusText, headers, bodyBytes)
		decodedRawResp = formatDecodedRawResponse(proto, statusCode, statusText, headers, bodyText, isBinary, len(displayBytes))
	} else {
		rawResp = formatRawResponse(proto, statusCode, statusText, headers, bodyText, isBinary, len(displayBytes))
	}

	return &SendResponse{
		Method:             norm.Method,
		URL:                norm.URL,
		FinalURL:           finalURL,
		StatusCode:         statusCode,
		StatusText:         statusText,
		Protocol:           proto,
		Headers:            headers,
		ContentType:        contentType,
		BodyText:           bodyText,
		BodyBase64:         bodyB64,
		BodyHex:            bodyHex,
		IsBinary:           isBinary,
		BodySize:           bodySize,
		Truncated:          truncated,
		DurationMS:         durMS,
		Backend:            backend,
		RawRequest:         norm.RawRequest,
		RawResponse:        rawResp,
		DecodedRawResponse: decodedRawResp,
		Decompressed:       decompressed,
	}, nil
}

func formatRawRequest(method string, u *url.URL, headers []HeaderEntry, body []byte) string {
	var b strings.Builder
	target := u.RequestURI()
	if target == "" {
		target = "/"
	}
	b.WriteString(method)
	b.WriteByte(' ')
	b.WriteString(target)
	b.WriteString(" HTTP/1.1\r\n")
	if !hasHeader(headers, "Host") {
		b.WriteString("Host: ")
		b.WriteString(u.Host)
		b.WriteString("\r\n")
	}
	if len(body) > 0 && !hasHeader(headers, "Content-Length") {
		b.WriteString("Content-Length: ")
		b.WriteString(strconv.Itoa(len(body)))
		b.WriteString("\r\n")
	}
	for _, h := range headers {
		b.WriteString(h.Key)
		b.WriteString(": ")
		b.WriteString(h.Value)
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n")
	if len(body) > 0 {
		if utf8.Valid(body) && !bytes.ContainsRune(body, 0) {
			b.Write(body)
		} else {
			preview := min(len(body), 512)
			fmt.Fprintf(&b, "[binary request body: %d bytes]\n%s", len(body), hex.Dump(body[:preview]))
		}
	}
	return b.String()
}

func formatWireCompressedRawResponse(proto string, statusCode int, statusText string, headers []HeaderEntry, wireBody []byte) string {
	var b strings.Builder
	b.WriteString(proto)
	b.WriteByte(' ')
	b.WriteString(strconv.Itoa(statusCode))
	if statusText != "" {
		b.WriteByte(' ')
		b.WriteString(statusText)
	}
	b.WriteString("\r\n")
	for _, h := range headers {
		b.WriteString(h.Key)
		b.WriteString(": ")
		b.WriteString(h.Value)
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n")
	preview := min(len(wireBody), 512)
	fmt.Fprintf(&b, "[compressed wire body: %d bytes]\n%s", len(wireBody), hex.Dump(wireBody[:preview]))
	return b.String()
}

func formatDecodedRawResponse(proto string, statusCode int, statusText string, headers []HeaderEntry, bodyText string, isBinary bool, decodedLen int) string {
	adjusted := make([]HeaderEntry, 0, len(headers))
	hasLen := false
	for _, h := range headers {
		switch strings.ToLower(strings.TrimSpace(h.Key)) {
		case "content-encoding":
			continue
		case "content-length":
			adjusted = append(adjusted, HeaderEntry{Key: h.Key, Value: strconv.Itoa(decodedLen)})
			hasLen = true
		default:
			adjusted = append(adjusted, h)
		}
	}
	if !hasLen {
		adjusted = append(adjusted, HeaderEntry{Key: "Content-Length", Value: strconv.Itoa(decodedLen)})
	}
	return formatRawResponse(proto, statusCode, statusText, adjusted, bodyText, isBinary, decodedLen)
}

func formatRawResponse(proto string, statusCode int, statusText string, headers []HeaderEntry, bodyText string, isBinary bool, bodyLen int) string {
	var b strings.Builder
	b.WriteString(proto)
	b.WriteByte(' ')
	b.WriteString(strconv.Itoa(statusCode))
	if statusText != "" {
		b.WriteByte(' ')
		b.WriteString(statusText)
	}
	b.WriteString("\r\n")
	for _, h := range headers {
		b.WriteString(h.Key)
		b.WriteString(": ")
		b.WriteString(h.Value)
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n")
	if isBinary {
		fmt.Fprintf(&b, "[binary response body: %d bytes]", bodyLen)
	} else {
		b.WriteString(bodyText)
	}
	return b.String()
}

func parseResponseHeaders(raw string) ([]HeaderEntry, error) {
	if strings.TrimSpace(raw) == "" {
		return []HeaderEntry{}, nil
	}
	lines := strings.Split(raw, "\n")
	out := make([]HeaderEntry, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimRight(line, "\r")
		if trimmed == "" {
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("malformed response header line %q", trimmed)}
		}
		k = strings.TrimSpace(k)
		if k == "" {
			return nil, &Error{Code: "decode_failed", Message: fmt.Sprintf("empty response header name in %q", trimmed)}
		}
		out = append(out, HeaderEntry{Key: k, Value: strings.TrimSpace(v)})
	}
	return out, nil
}

func firstHeaderValue(headers []HeaderEntry, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Key, name) {
			return h.Value
		}
	}
	return ""
}

func hasHeader(headers []HeaderEntry, name string) bool {
	for _, h := range headers {
		if strings.EqualFold(h.Key, name) {
			return true
		}
	}
	return false
}

func upsertHeader(headers []HeaderEntry, name, value string) []HeaderEntry {
	for i := range headers {
		if strings.EqualFold(headers[i].Key, name) {
			headers[i].Value = value
			return headers
		}
	}
	return append(headers, HeaderEntry{Key: name, Value: value})
}

func gunzipCapped(src []byte, limit int) ([]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	defer func() { _ = gr.Close() }()
	lr := io.LimitReader(gr, int64(limit)+1)
	out, err := io.ReadAll(lr)
	if err != nil {
		return nil, err
	}
	if len(out) > limit {
		return nil, fmt.Errorf("decompressed payload exceeds %d byte limit", limit)
	}
	return out, nil
}

func detectBinary(b []byte, contentType string) bool {
	if len(b) == 0 {
		return false
	}
	ct := strings.ToLower(contentType)
	if strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "video/") ||
		strings.Contains(ct, "application/octet-stream") || strings.Contains(ct, "application/pdf") ||
		strings.Contains(ct, "application/zip") || strings.Contains(ct, "application/gzip") {
		return true
	}
	if !utf8.Valid(b) {
		return true
	}
	sample := min(len(b), 4096)
	ctrl := 0
	for i := range sample {
		c := b[i]
		if c == 0 {
			return true
		}
		if c < 0x09 || (c > 0x0d && c < 0x20) {
			ctrl++
		}
	}
	return ctrl*10 > sample
}

func anyBytes(v any) []byte {
	switch x := v.(type) {
	case []byte:
		return x
	case string:
		return []byte(x)
	default:
		return nil
	}
}

func fallbackStr(val, def string) string {
	if strings.TrimSpace(val) != "" {
		return val
	}
	return def
}
