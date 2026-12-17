package httprepeater

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestNormalizeRequestQueryAuthAndBodies(t *testing.T) {
	t.Run("query params, bearer auth, json body", func(t *testing.T) {
		norm, err := NormalizeRequest(SendRequest{
			Method: "patch",
			URL:    "https://api.internal.local:8443/v1/items?old=1",
			QueryParams: []KeyValue{
				{Key: "page", Value: "2", Enabled: true},
				{Key: "debug", Value: "true", Enabled: false},
				{Key: "q", Value: "hello world", Enabled: true},
			},
			Headers: []KeyValue{
				{Key: "X-Custom", Value: "abc", Enabled: true},
				{Key: "X-Disabled", Value: "skip", Enabled: false},
			},
			Auth: AuthConfig{
				Type:  "bearer",
				Token: "tok-123",
			},
			BodyType:     "json",
			BodyText:     `{"active":true}`,
			TimeoutMS:    DefaultTimeoutMS,
			InsecureTLS:  new(false),
			MaxBodyBytes: DefaultMaxBodyBytes,
		})
		if err != nil {
			t.Fatalf("NormalizeRequest: %v", err)
		}
		if norm.Method != http.MethodPatch {
			t.Fatalf("method = %q, want PATCH", norm.Method)
		}
		if norm.InsecureTLS {
			t.Fatalf("insecure_tls = true, want false")
		}
		if norm.TimeoutMS != DefaultTimeoutMS || norm.MaxBodyBytes != DefaultMaxBodyBytes {
			t.Fatalf("timeout=%d max_body=%d, want %d/%d", norm.TimeoutMS, norm.MaxBodyBytes, DefaultTimeoutMS, DefaultMaxBodyBytes)
		}
		if norm.URL != "https://api.internal.local:8443/v1/items?page=2&q=hello+world" {
			t.Fatalf("url = %q", norm.URL)
		}
		if !strings.Contains(norm.HeaderWire, "Authorization: Bearer tok-123\r\n") {
			t.Fatalf("missing bearer header in %q", norm.HeaderWire)
		}
		if !strings.Contains(norm.HeaderWire, "Content-Type: application/json\r\n") {
			t.Fatalf("missing auto json content-type in %q", norm.HeaderWire)
		}
		if strings.Contains(norm.HeaderWire, "X-Disabled") {
			t.Fatalf("disabled header leaked into %q", norm.HeaderWire)
		}
		if string(norm.Body) != `{"active":true}` {
			t.Fatalf("body = %q", string(norm.Body))
		}
		if !strings.HasPrefix(norm.RawRequest, "PATCH /v1/items?page=2&q=hello+world HTTP/1.1\r\n") {
			t.Fatalf("unexpected raw request: %q", norm.RawRequest)
		}
	})

	t.Run("basic auth and multipart form-data with file", func(t *testing.T) {
		fileContent := "hello-file-data"
		norm, err := NormalizeRequest(SendRequest{
			Method: "POST",
			URL:    "http://127.0.0.1:8080/upload",
			Auth: AuthConfig{
				Type:     "basic",
				Username: "admin",
				Password: "secret",
			},
			BodyType: "form_data",
			FormData: []FormDataItem{
				{Key: "title", Type: "text", Value: "report", Enabled: true},
				{Key: "ignored", Type: "text", Value: "no", Enabled: false},
				{
					Key:           "file",
					Type:          "file",
					FileName:      "test.txt",
					ContentType:   "text/plain",
					ContentBase64: base64.StdEncoding.EncodeToString([]byte(fileContent)),
					Enabled:       true,
				},
			},
			TimeoutMS:    5000,
			InsecureTLS:  new(true),
			MaxBodyBytes: 65536,
		})
		if err != nil {
			t.Fatalf("NormalizeRequest form_data: %v", err)
		}
		if !norm.InsecureTLS || norm.TimeoutMS != 5000 || norm.MaxBodyBytes != 65536 {
			t.Fatalf("unexpected explicit options: insecure=%v timeout=%d max_body=%d", norm.InsecureTLS, norm.TimeoutMS, norm.MaxBodyBytes)
		}
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:secret"))
		if !strings.Contains(norm.HeaderWire, "Authorization: "+wantAuth+"\r\n") {
			t.Fatalf("missing basic auth header in %q", norm.HeaderWire)
		}
		if !strings.Contains(norm.HeaderWire, "Content-Type: multipart/form-data; boundary=") {
			t.Fatalf("missing multipart content-type in %q", norm.HeaderWire)
		}
		bodyStr := string(norm.Body)
		if !strings.Contains(bodyStr, `name="title"`) || !strings.Contains(bodyStr, "report") ||
			!strings.Contains(bodyStr, `filename="test.txt"`) || !strings.Contains(bodyStr, fileContent) ||
			strings.Contains(bodyStr, "ignored") {
			t.Fatalf("unexpected multipart body:\n%s", bodyStr)
		}
	})

	t.Run("api_key in query and urlencoded body", func(t *testing.T) {
		norm, err := NormalizeRequest(SendRequest{
			Method: "POST",
			URL:    "http://127.0.0.1:9000/submit",
			Auth: AuthConfig{
				Type:  "api_key",
				Key:   "api_key",
				Value: "k-999",
				In:    "query",
			},
			BodyType: "urlencoded",
			URLEncoded: []KeyValue{
				{Key: "a", Value: "1 2", Enabled: true},
				{Key: "b", Value: "3", Enabled: false},
			},
			TimeoutMS:    DefaultTimeoutMS,
			InsecureTLS:  new(false),
			MaxBodyBytes: DefaultMaxBodyBytes,
		})
		if err != nil {
			t.Fatalf("NormalizeRequest urlencoded: %v", err)
		}
		if !strings.Contains(norm.URL, "api_key=k-999") {
			t.Fatalf("api key missing from url %q", norm.URL)
		}
		if string(norm.Body) != "a=1+2" {
			t.Fatalf("body = %q, want a=1+2", string(norm.Body))
		}
	})

	t.Run("validation rejects missing required fields and invalid inputs", func(t *testing.T) {
		base := SendRequest{
			Method:       "GET",
			URL:          "http://127.0.0.1:8080/health",
			TimeoutMS:    DefaultTimeoutMS,
			InsecureTLS:  new(false),
			MaxBodyBytes: DefaultMaxBodyBytes,
		}
		cases := []struct {
			name     string
			mutate   func(*SendRequest)
			wantCode string
		}{
			{
				name:     "empty method",
				mutate:   func(r *SendRequest) { r.Method = "" },
				wantCode: "invalid_method",
			},
			{
				name:     "invalid method",
				mutate:   func(r *SendRequest) { r.Method = "TRACE" },
				wantCode: "invalid_method",
			},
			{
				name:     "missing url scheme",
				mutate:   func(r *SendRequest) { r.URL = "127.0.0.1:8080/health" },
				wantCode: "invalid_url",
			},
			{
				name:     "invalid scheme",
				mutate:   func(r *SendRequest) { r.URL = "file:///etc/passwd" },
				wantCode: "invalid_url",
			},
			{
				name:     "crlf header",
				mutate:   func(r *SendRequest) { r.Headers = []KeyValue{{Key: "X-Bad", Value: "a\r\nEvil: 1", Enabled: true}} },
				wantCode: "invalid_header",
			},
			{
				name:     "missing timeout",
				mutate:   func(r *SendRequest) { r.TimeoutMS = 0 },
				wantCode: "invalid_timeout",
			},
			{
				name:     "timeout below minimum",
				mutate:   func(r *SendRequest) { r.TimeoutMS = MinTimeoutMS - 1 },
				wantCode: "invalid_timeout",
			},
			{
				name:     "timeout above maximum",
				mutate:   func(r *SendRequest) { r.TimeoutMS = MaxTimeoutMS + 1 },
				wantCode: "invalid_timeout",
			},
			{
				name:     "missing max_body_bytes",
				mutate:   func(r *SendRequest) { r.MaxBodyBytes = 0 },
				wantCode: "invalid_max_body_bytes",
			},
			{
				name:     "max_body_bytes below minimum",
				mutate:   func(r *SendRequest) { r.MaxBodyBytes = MinMaxBodyBytes - 1 },
				wantCode: "invalid_max_body_bytes",
			},
			{
				name:     "max_body_bytes above maximum",
				mutate:   func(r *SendRequest) { r.MaxBodyBytes = MaxBodyBytesLimit + 1 },
				wantCode: "invalid_max_body_bytes",
			},
			{
				name:     "missing insecure_tls",
				mutate:   func(r *SendRequest) { r.InsecureTLS = nil },
				wantCode: "invalid_tls",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := base
				tc.mutate(&req)
				_, err := NormalizeRequest(req)
				if err == nil {
					t.Fatalf("expected error %q, got nil", tc.wantCode)
				}
				hre, ok := errors.AsType[*Error](err)
				if !ok || hre.Code != tc.wantCode {
					t.Fatalf("error = %#v, want code %q", err, tc.wantCode)
				}
			})
		}
	})
}

func TestDecodeResponseGzipAndDuplicateHeaders(t *testing.T) {
	norm, err := NormalizeRequest(SendRequest{
		Method:       "GET",
		URL:          "http://127.0.0.1:8080/api",
		TimeoutMS:    DefaultTimeoutMS,
		InsecureTLS:  new(false),
		MaxBodyBytes: DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("NormalizeRequest: %v", err)
	}
	payload := `{"ok":true,"items":[1,2,3]}`
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write([]byte(payload))
	_ = gw.Close()

	resp, err := DecodeResponse(norm, map[string]any{
		"ok": "1",
		"sc": "200",
		"st": "OK",
		"pv": "HTTP/1.1",
		"rh": "Content-Type: application/json\r\nSet-Cookie: a=1\r\nSet-Cookie: b=2\r\n",
		"rb": gzBuf.Bytes(),
		"z":  "g",
		"sz": "27",
		"tr": "0",
		"ms": "18",
		"b":  "socket",
		"fu": "http://127.0.0.1:8080/api",
	}, 0)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.StatusCode != http.StatusOK || resp.BodyText != payload || resp.IsBinary {
		t.Fatalf("unexpected decoded response: %+v", resp)
	}
	if len(resp.Headers) != 3 || resp.Headers[1].Value != "a=1" || resp.Headers[2].Value != "b=2" {
		t.Fatalf("duplicate headers not preserved: %+v", resp.Headers)
	}
	if !strings.Contains(resp.RawResponse, "HTTP/1.1 200 OK\r\n") || !strings.Contains(resp.RawResponse, payload) {
		t.Fatalf("unexpected raw response:\n%s", resp.RawResponse)
	}
}

func TestDecodeResponseRejectsMalformedStatusHeadersAndGzip(t *testing.T) {
	norm, err := NormalizeRequest(SendRequest{
		Method:       "GET",
		URL:          "http://127.0.0.1:8080/api",
		TimeoutMS:    DefaultTimeoutMS,
		InsecureTLS:  new(false),
		MaxBodyBytes: DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("NormalizeRequest: %v", err)
	}

	cases := []struct {
		name string
		data map[string]any
	}{
		{
			name: "missing status code",
			data: map[string]any{"ok": "1", "sc": "", "rh": "Content-Type: text/plain\r\n", "rb": []byte("ok")},
		},
		{
			name: "non-numeric status code",
			data: map[string]any{"ok": "1", "sc": "abc", "rh": "Content-Type: text/plain\r\n", "rb": []byte("ok")},
		},
		{
			name: "out-of-range status code",
			data: map[string]any{"ok": "1", "sc": "999", "rh": "Content-Type: text/plain\r\n", "rb": []byte("ok")},
		},
		{
			name: "header missing colon",
			data: map[string]any{"ok": "1", "sc": "200", "rh": "MalformedHeaderLine\r\n", "rb": []byte("ok")},
		},
		{
			name: "header empty name",
			data: map[string]any{"ok": "1", "sc": "200", "rh": ": value\r\n", "rb": []byte("ok")},
		},
		{
			name: "corrupt content-encoding gzip body",
			data: map[string]any{
				"ok": "1",
				"sc": "200",
				"rh": "Content-Encoding: gzip\r\nContent-Type: application/json\r\n",
				"rb": []byte{0x1f, 0x8b, 0x08, 0x00, 0xde, 0xad, 0xbe, 0xef},
				"tr": "0",
			},
		},
		{
			name: "non-gzip bytes with content-encoding gzip",
			data: map[string]any{
				"ok": "1",
				"sc": "200",
				"rh": "Content-Encoding: gzip\r\n",
				"rb": []byte("plain-not-gzip"),
				"tr": "0",
			},
		},
		{
			name: "unknown wire compression flag",
			data: map[string]any{"ok": "1", "sc": "200", "z": "zstd", "rb": []byte("ok")},
		},
		{
			name: "invalid body size",
			data: map[string]any{"ok": "1", "sc": "200", "sz": "-5", "rb": []byte("ok")},
		},
		{
			name: "invalid duration",
			data: map[string]any{"ok": "1", "sc": "200", "ms": "nan", "rb": []byte("ok")},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeResponse(norm, tc.data, 0)
			if err == nil {
				t.Fatalf("expected decode_failed error, got nil")
			}
			hre, ok := errors.AsType[*Error](err)
			if !ok || hre.Code != "decode_failed" {
				t.Fatalf("error = %#v, want decode_failed", err)
			}
		})
	}

	t.Run("intentionally truncated gzip body is preserved without decode error", func(t *testing.T) {
		resp, err := DecodeResponse(norm, map[string]any{
			"ok": "1",
			"sc": "200",
			"rh": "Content-Encoding: gzip\r\nContent-Type: application/octet-stream\r\n",
			"rb": []byte{0x1f, 0x8b, 0x08, 0x00},
			"tr": "1",
		}, 10)
		if err != nil {
			t.Fatalf("expected truncated gzip response to succeed, got %v", err)
		}
		if !resp.Truncated || resp.Decompressed {
			t.Fatalf("unexpected truncated gzip flags: truncated=%v decompressed=%v", resp.Truncated, resp.Decompressed)
		}
	})
}

func TestDecodeResponseContentEncodingGzipSeparatesWireAndDecodedRaw(t *testing.T) {
	norm, err := NormalizeRequest(SendRequest{
		Method:       "GET",
		URL:          "http://127.0.0.1:8080/compressed",
		TimeoutMS:    DefaultTimeoutMS,
		InsecureTLS:  new(false),
		MaxBodyBytes: DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("NormalizeRequest: %v", err)
	}
	payload := `{"hello":"world"}`
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write([]byte(payload))
	_ = gw.Close()
	wireBytes := gzBuf.Bytes()

	resp, err := DecodeResponse(norm, map[string]any{
		"ok": "1",
		"sc": "200",
		"st": "OK",
		"pv": "HTTP/1.1",
		"rh": "Content-Type: application/json\r\nContent-Encoding: gzip\r\nContent-Length: " + strconv.Itoa(len(wireBytes)) + "\r\n",
		"rb": wireBytes,
		"tr": "0",
		"ms": "12",
		"b":  "socket",
		"fu": "http://127.0.0.1:8080/compressed",
	}, 0)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if !resp.Decompressed || resp.BodyText != payload {
		t.Fatalf("expected decompressed payload %q, got decompressed=%v body=%q", payload, resp.Decompressed, resp.BodyText)
	}
	if !strings.Contains(resp.RawResponse, "Content-Encoding: gzip\r\n") || strings.Contains(resp.RawResponse, payload) {
		t.Fatalf("wire RawResponse must retain original encoding header and wire bytes:\n%s", resp.RawResponse)
	}
	if strings.Contains(resp.DecodedRawResponse, "Content-Encoding:") || !strings.Contains(resp.DecodedRawResponse, "Content-Length: "+strconv.Itoa(len(payload))) || !strings.Contains(resp.DecodedRawResponse, payload) {
		t.Fatalf("DecodedRawResponse must omit Content-Encoding and reflect decoded length/body:\n%s", resp.DecodedRawResponse)
	}
}
