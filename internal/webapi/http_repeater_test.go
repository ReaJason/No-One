package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"noone/internal/app"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/httprepeater"
)

func TestHTTPRepeaterWebAPICompatibilityDefaultsAndExplicitValues(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	var mu sync.Mutex
	var capturedArgs []map[string]any

	siteID, _ := newSiteWithLocalNNEPServer(t, svc, func(_ envelope.DerivedKeys, _ envelope.Header, req map[string][]byte) (map[string][]byte, error) {
		switch string(req["op"]) {
		case session.OpPluginExec:
			args, err := ntlv.DecodeMap(req["args"])
			if err != nil {
				return nil, err
			}
			mu.Lock()
			capturedArgs = append(capturedArgs, args)
			mu.Unlock()
			result, err := ntlv.EncodeMap(map[string]any{
				"ok": []byte("1"),
				"sc": []byte("200"),
				"st": []byte("OK"),
				"pv": []byte("HTTP/1.1"),
				"rh": []byte("Content-Type: application/json\r\n"),
				"rb": []byte(`{"ok":true}`),
				"sz": []byte("11"),
				"tr": []byte("0"),
				"ms": []byte("5"),
				"b":  []byte("http"),
				"fu": []byte(ntlv.ScalarString(args["u"])),
			})
			if err != nil {
				return nil, err
			}
			return map[string][]byte{
				"status":      []byte("ok"),
				"runtime":     []byte("node"),
				"cache_mode":  []byte(handshake.CacheVMContext),
				"duration_ms": []byte("5"),
				"result":      result,
			}, nil
		default:
			return map[string][]byte{"status": []byte("ok")}, nil
		}
	})

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/sites/"+siteID+"/http-repeater", bytes.NewBufferString(body))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Minimal WebAPI payload fills compatibility defaults: GET, http://, default timeout, default max body, insecure_tls=true.
	rec := post(`{"url":"127.0.0.1:8080/health"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("minimal request status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp1 httprepeater.SendResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("decode resp1: %v", err)
	}
	if resp1.Method != http.MethodGet || resp1.URL != "http://127.0.0.1:8080/health" {
		t.Fatalf("resp1 method/url = %q/%q", resp1.Method, resp1.URL)
	}

	// 2. Explicit WebAPI values (including insecure_tls=false) and out-of-range clamping.
	rec = post(`{"method":"post","url":"https://127.0.0.1:8443/api","timeout_ms":100,"max_body_bytes":100,"insecure_tls":false,"follow_redirects":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("explicit request status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// 3. Invalid scheme is NOT prefixed with http:// and is rejected with 400 invalid_url.
	rec = post(`{"url":"file:///etc/passwd"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid scheme status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
	var errPayload struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errPayload); err != nil || errPayload.ErrorCode != "invalid_url" {
		t.Fatalf("invalid scheme error_code = %q (err=%v), want invalid_url", errPayload.ErrorCode, err)
	}

	// 4. Empty URL is NOT prefixed with http:// and is rejected with 400 invalid_url.
	rec = post(`{"url":"   "}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty url status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}

	// 4b. Bare invalid single-label string is NOT prefixed with http:// and is rejected with 400 invalid_url.
	rec = post(`{"url":"not-a-url"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bare invalid url status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
	errPayload.ErrorCode = ""
	if err := json.Unmarshal(rec.Body.Bytes(), &errPayload); err != nil || errPayload.ErrorCode != "invalid_url" {
		t.Fatalf("bare invalid url error_code = %q (err=%v), want invalid_url", errPayload.ErrorCode, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(capturedArgs) != 2 {
		t.Fatalf("capturedArgs len = %d, want 2", len(capturedArgs))
	}

	first := capturedArgs[0]
	if ntlv.ScalarString(first["m"]) != "GET" ||
		ntlv.ScalarString(first["u"]) != "http://127.0.0.1:8080/health" ||
		ntlv.ScalarString(first["t"]) != "10000" ||
		ntlv.ScalarString(first["r"]) != "0" ||
		ntlv.ScalarString(first["k"]) != "1" ||
		ntlv.ScalarString(first["mx"]) != "2097152" {
		t.Fatalf("unexpected default plugin args: m=%q u=%q t=%q r=%q k=%q mx=%q",
			first["m"], first["u"], first["t"], first["r"], first["k"], first["mx"])
	}

	second := capturedArgs[1]
	if ntlv.ScalarString(second["m"]) != "POST" ||
		ntlv.ScalarString(second["u"]) != "https://127.0.0.1:8443/api" ||
		ntlv.ScalarString(second["t"]) != "500" ||
		ntlv.ScalarString(second["r"]) != "1" ||
		ntlv.ScalarString(second["k"]) != "0" ||
		ntlv.ScalarString(second["mx"]) != "1024" {
		t.Fatalf("unexpected explicit plugin args: m=%q u=%q t=%q r=%q k=%q mx=%q",
			second["m"], second["u"], second["t"], second["r"], second["k"], second["mx"])
	}

	// 5. Internal Service.SendHTTPRequest rejects omitted InsecureTLS directly without applying WebAPI defaults.
	_, err := svc.SendHTTPRequest(context.Background(), app.AdminActor(), siteID, httprepeater.SendRequest{
		Method:       http.MethodGet,
		URL:          "https://127.0.0.1:8443/api",
		TimeoutMS:    httprepeater.DefaultTimeoutMS,
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	var hre *httprepeater.Error
	if !errors.As(err, &hre) || hre.Code != "invalid_tls" {
		t.Fatalf("internal SendHTTPRequest without InsecureTLS err = %v, want invalid_tls", err)
	}
}

func TestHTTPRepeaterPreviewAndSQLiteHistoryLifecycle(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "Repeater History Site",
		Runtime: "nodejs",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:18760"
		req.Header.Set("X-NoOne-Token", token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Preview returns canonical Go-formatted raw HTTP request (matching + encoding and Content-Length).
	prevRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/http-repeater/preview", `{
		"method": "POST",
		"url": "http://127.0.0.1:8080/search",
		"query_params": [{"key":"q","value":"hello world","enabled":true}],
		"body_type": "json",
		"body_text": "{\"a\":1}"
	}`)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview status = %d body=%s", prevRec.Code, prevRec.Body.String())
	}
	var prevPayload struct {
		URL        string `json:"url"`
		RawRequest string `json:"raw_request"`
	}
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prevPayload); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if prevPayload.URL != "http://127.0.0.1:8080/search?q=hello+world" ||
		!strings.Contains(prevPayload.RawRequest, "Content-Length: 7\r\n") {
		t.Fatalf("unexpected canonical preview: %+v", prevPayload)
	}

	// 2. Append and list history entries in SQLite.
	addRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/http-repeater/history", `{
		"method": "POST",
		"url": "http://127.0.0.1:8080/search?q=hello+world",
		"status_code": 200,
		"status_text": "OK",
		"duration_ms": 15,
		"body_size": 42,
		"draft": {"method":"POST","url":"http://127.0.0.1:8080/search","queryParams":[],"headers":[],"bodyType":"json","bodyText":"{\"a\":1}","formData":[],"urlencoded":[],"auth":{"type":"none"},"timeoutMs":10000,"followRedirects":false,"insecureTls":true}
	}`)
	if addRec.Code != http.StatusCreated {
		t.Fatalf("append history status = %d body=%s", addRec.Code, addRec.Body.String())
	}
	var addPayload struct {
		Entry struct {
			ID string `json:"id"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(addRec.Body.Bytes(), &addPayload); err != nil || addPayload.Entry.ID == "" {
		t.Fatalf("decode appended entry: err=%v body=%s", err, addRec.Body.String())
	}

	listRec := doReq(http.MethodGet, "/api/sites/"+site.ID+"/http-repeater/history", "")
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), addPayload.Entry.ID) {
		t.Fatalf("list history failed: status=%d body=%s", listRec.Code, listRec.Body.String())
	}

	// Append another entry and verify deleting the site cascades cleanup cleanly.
	addRec2 := doReq(http.MethodPost, "/api/sites/"+site.ID+"/http-repeater/history", `{
		"method": "GET",
		"url": "http://127.0.0.1:8080/ping",
		"draft": {"method":"GET","url":"http://127.0.0.1:8080/ping"}
	}`)
	if addRec2.Code != http.StatusCreated {
		t.Fatalf("append history 2 status = %d", addRec2.Code)
	}
	if err := svc.DeleteSite(context.Background(), site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	leftover, err := svc.Store().ListHTTPRepeaterHistory(context.Background(), site.ID, 10)
	if err != nil || len(leftover) != 0 {
		t.Fatalf("expected cascade cleanup of repeater history on site delete, got len=%d err=%v", len(leftover), err)
	}
}
