package webapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type memoryClipboard struct {
	text     string
	readErr  error
	writeErr error
}

func (c *memoryClipboard) ReadClipboardText() (string, error) {
	if c.readErr != nil {
		return "", c.readErr
	}
	return c.text, nil
}

func (c *memoryClipboard) WriteClipboardText(text string) error {
	if c.writeErr != nil {
		return c.writeErr
	}
	c.text = text
	return nil
}

func TestHandleDesktopClipboardReadAndWrite(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	sendRead := func(origin string, withToken bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/desktop/clipboard", http.NoBody)
		if withToken {
			req.Header.Set("X-NoOne-Token", token)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	sendWrite := func(body any, origin string, withToken bool) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/desktop/clipboard", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if withToken {
			req.Header.Set("X-NoOne-Token", token)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	workspaceNativeClipboard := func() bool {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/workspace", http.NoBody)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/workspace status = %d", rec.Code)
		}
		var ws struct {
			NativeClipboard bool `json:"native_clipboard"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
			t.Fatalf("decode workspace: %v", err)
		}
		return ws.NativeClipboard
	}

	if rec := sendRead("", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated read status = %d, want 401", rec.Code)
	}
	if rec := sendWrite(map[string]any{"text": "x"}, "", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated write status = %d, want 401", rec.Code)
	}

	if workspaceNativeClipboard() {
		t.Fatalf("headless workspace native_clipboard = true, want false")
	}
	if rec := sendRead("", true); rec.Code != http.StatusNotImplemented {
		t.Fatalf("headless read status = %d, want 501 (body=%s)", rec.Code, rec.Body.String())
	} else if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "desktop_unavailable" {
		t.Fatalf("headless read error_code = %q, want desktop_unavailable", errBody.ErrorCode)
	}
	if rec := sendWrite(map[string]any{"text": "x"}, "", true); rec.Code != http.StatusNotImplemented {
		t.Fatalf("headless write status = %d, want 501 (body=%s)", rec.Code, rec.Body.String())
	} else if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "desktop_unavailable" {
		t.Fatalf("headless write error_code = %q, want desktop_unavailable", errBody.ErrorCode)
	}

	clip := &memoryClipboard{}
	srv.SetClipboard(clip)

	if !workspaceNativeClipboard() {
		t.Fatalf("desktop workspace native_clipboard = false, want true")
	}

	if rec := sendWrite(map[string]any{}, "mygo://localhost", true); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing text write status = %d, want 400", rec.Code)
	} else if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "invalid_input" {
		t.Fatalf("missing text error_code = %q, want invalid_input", errBody.ErrorCode)
	}

	wantText := "noone://site/v1/abc123\n中文备注"
	for _, origin := range []string{"mygo://localhost", "http://mygo.localhost"} {
		wRec := sendWrite(map[string]any{"text": wantText}, origin, true)
		if wRec.Code != http.StatusOK {
			t.Fatalf("desktop write (%s) status = %d, want 200 (body=%s)", origin, wRec.Code, wRec.Body.String())
		}
		if got := wRec.Header().Get("Access-Control-Allow-Origin"); got != origin {
			t.Fatalf("desktop write (%s) ACAO = %q, want %q", origin, got, origin)
		}
		if got := wRec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("desktop write (%s) Cache-Control = %q, want no-store", origin, got)
		}

		rRec := sendRead(origin, true)
		if rRec.Code != http.StatusOK {
			t.Fatalf("desktop read (%s) status = %d, want 200 (body=%s)", origin, rRec.Code, rRec.Body.String())
		}
		var body struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(rRec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode clipboard response: %v", err)
		}
		if body.Text != wantText {
			t.Fatalf("clipboard text = %q, want %q", body.Text, wantText)
		}
	}

	if wRec := sendWrite(map[string]any{"text": ""}, "mygo://localhost", true); wRec.Code != http.StatusOK {
		t.Fatalf("empty write status = %d, want 200", wRec.Code)
	}
	rRec := sendRead("mygo://localhost", true)
	var emptyBody struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(rRec.Body.Bytes(), &emptyBody); err != nil {
		t.Fatalf("decode empty clipboard response: %v", err)
	}
	if emptyBody.Text != "" {
		t.Fatalf("empty clipboard text = %q, want empty", emptyBody.Text)
	}

	clip.readErr = errors.New("pasteboard busy")
	if rec := sendRead("mygo://localhost", true); rec.Code != http.StatusInternalServerError {
		t.Fatalf("error read status = %d, want 500", rec.Code)
	} else if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "io_error" {
		t.Fatalf("error read error_code = %q, want io_error", errBody.ErrorCode)
	}

	clip.writeErr = errors.New("pasteboard locked")
	if rec := sendWrite(map[string]any{"text": "x"}, "mygo://localhost", true); rec.Code != http.StatusInternalServerError {
		t.Fatalf("error write status = %d, want 500", rec.Code)
	} else if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "io_error" {
		t.Fatalf("error write error_code = %q, want io_error", errBody.ErrorCode)
	}
}
