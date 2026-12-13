package webapi_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

type tempDirFileSaver struct {
	dir      string
	canceled bool
	lastName string
}

func (f *tempDirFileSaver) SaveFile(filename string, data []byte) (string, bool, error) {
	f.lastName = filename
	if f.canceled {
		return "", true, nil
	}
	dest := filepath.Join(f.dir, filename)
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		return "", false, err
	}
	return dest, false, nil
}

func TestHandleSaveDesktopFile(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	send := func(body any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/desktop/save-file", bytes.NewReader(raw))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Headless mode without FileSaver returns 501 desktop_unavailable
	rec := send(map[string]any{"filename": "noone.jsp", "content": "<% ok %>", "encoding": "utf8"})
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("headless status = %d, want 501 (body=%s)", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "desktop_unavailable" {
		t.Fatalf("headless error_code = %q, want desktop_unavailable", errBody.ErrorCode)
	}

	// 2. Desktop mode saves UTF-8 content
	destDir := t.TempDir()
	saver := &tempDirFileSaver{dir: destDir}
	srv.SetFileSaver(saver)

	rec = send(map[string]any{"filename": "noone.jsp", "content": "<% hello %>", "encoding": "utf8"})
	if rec.Code != http.StatusOK {
		t.Fatalf("utf8 save status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var res struct {
		Saved    bool   `json:"saved"`
		Canceled bool   `json:"canceled"`
		Path     string `json:"path"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !res.Saved || res.Canceled || res.Path != filepath.Join(destDir, "noone.jsp") {
		t.Fatalf("unexpected utf8 save response: %+v", res)
	}
	gotBytes, err := os.ReadFile(res.Path)
	if err != nil || string(gotBytes) != "<% hello %>" {
		t.Fatalf("saved file content = %q, err=%v", string(gotBytes), err)
	}

	// 3. Desktop mode saves base64 binary artifact
	rawBin := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34}
	rec = send(map[string]any{
		"filename": "Adapter.class",
		"content":  base64.StdEncoding.EncodeToString(rawBin),
		"encoding": "base64",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("base64 save status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	gotBin, err := os.ReadFile(res.Path)
	if err != nil || !bytes.Equal(gotBin, rawBin) {
		t.Fatalf("saved binary = %x, want %x, err=%v", gotBin, rawBin, err)
	}

	// 4. User cancels native save dialog
	saver.canceled = true
	rec = send(map[string]any{"filename": "cancel.jsp", "content": "x", "encoding": "utf8"})
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode cancel response: %v", err)
	}
	if res.Saved || !res.Canceled || res.Path != "" {
		t.Fatalf("unexpected cancel response: %+v", res)
	}

	// 5. Rejects invalid filename and invalid encoding/base64
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"empty filename", map[string]any{"filename": " ", "content": "x"}},
		{"path traversal", map[string]any{"filename": "../evil.jsp", "content": "x"}},
		{"slash in name", map[string]any{"filename": "dir/file.jsp", "content": "x"}},
		{"invalid encoding", map[string]any{"filename": "a.jsp", "content": "x", "encoding": "hex"}},
		{"invalid base64", map[string]any{"filename": "a.class", "content": "!!!not-base64!!!", "encoding": "base64"}},
	} {
		rec := send(tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (body=%s)", tc.name, rec.Code, rec.Body.String())
		}
	}
}
