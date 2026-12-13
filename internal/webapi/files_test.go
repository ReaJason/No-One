package webapi_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"noone/internal/nnep"
)

func TestFileUploadDownloadAndLimitsIntegration(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	var mu sync.Mutex
	files := map[string][]byte{
		"/sandbox/existing.txt": []byte("original-content"),
	}
	uploads := map[string]*bytes.Buffer{}

	siteID, _ := newSiteWithLocalNNEPServer(t, svc, func(_ nnep.DerivedKeys, _ nnep.Header, req map[string][]byte) (map[string][]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if string(req["op"]) == nnep.OpPluginLoad {
			return map[string][]byte{"status": []byte("ok"), "runtime": []byte("node"), "cache_mode": []byte(nnep.CacheModeVMContext)}, nil
		}
		args, _ := nnep.DecodeKV(req["args"])
		action := string(args["action"])
		target := string(args["path"])
		var res map[string][]byte
		switch action {
		case "read":
			data, ok := files[target]
			if !ok {
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				res = map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"offset":        []byte("0"),
					"next_offset":   []byte(strconv.Itoa(len(data))),
					"eof":           []byte("1"),
					"is_binary":     []byte("0"),
					"encoding":      []byte("utf-8"),
					"content":       data,
				}
			}
		case "upload":
			uid := string(args["upload_id"])
			buf, ok := uploads[uid]
			if !ok {
				buf = &bytes.Buffer{}
				uploads[uid] = buf
			}
			buf.Write(args["chunk"])
			if string(args["is_last"]) == "1" {
				sum := sha256.Sum256(buf.Bytes())
				files[target] = append([]byte(nil), buf.Bytes()...)
				delete(uploads, uid)
				res = map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"sha256":        []byte(hex.EncodeToString(sum[:])),
				}
			} else {
				res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target)}
			}
		case "download":
			data, ok := files[target]
			if !ok {
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				sum := sha256.Sum256(data)
				res = map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"mtime":         []byte("1700000001"),
					"chunk":         data,
					"eof":           []byte("1"),
					"sha256":        []byte(hex.EncodeToString(sum[:])),
				}
			}
		default:
			res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		resBytes, _ := nnep.EncodeKV(res)
		return map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"cache_mode":  []byte(nnep.CacheModeVMContext),
			"duration_ms": []byte("3"),
			"result":      resBytes,
		}, nil
	})

	makeMultipart := func(fields map[string]string, fileName string, fileBytes []byte) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		if fileName != "" {
			fw, _ := mw.CreateFormFile("file", fileName)
			_, _ = fw.Write(fileBytes)
		}
		_ = mw.Close()
		return &buf, mw.FormDataContentType()
	}

	// 1. Missing required multipart fields rejected with 400
	buf, ct := makeMultipart(map[string]string{"path": "/sandbox/a.txt"}, "", nil)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/upload", buf)
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("upload without file field = %d, want 400", rec.Code)
	}

	// 2. Upload with overwrite=0 against existing file returns 409 already_exists
	buf, ct = makeMultipart(map[string]string{"path": "/sandbox/existing.txt", "overwrite": "0"}, "existing.txt", []byte("new-data"))
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/upload", buf)
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already_exists") {
		t.Fatalf("upload overwrite=0 conflict = %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Upload new file with overwrite=0 succeeds
	buf, ct = makeMultipart(map[string]string{"path": "/sandbox/uploaded.txt", "overwrite": "0"}, "uploaded.txt", []byte("fresh-upload-body"))
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/upload", buf)
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload new file = %d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Streaming browser download via GET returns exact file bytes
	dlReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/download?path=/sandbox/uploaded.txt", nil)
	dlReq.Header.Set("X-NoOne-Token", token)
	dlRec := httptest.NewRecorder()
	h.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK || dlRec.Body.String() != "fresh-upload-body" {
		t.Fatalf("GET /files/download = %d body=%q", dlRec.Code, dlRec.Body.String())
	}

	// 5. Save to workspace via POST /files/download-to-workspace writes file on disk
	saveBody, _ := json.Marshal(map[string]string{"path": "/sandbox/uploaded.txt", "save_as": "saved-copy.txt"})
	saveReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/download-to-workspace", bytes.NewReader(saveBody))
	saveReq.Header.Set("X-NoOne-Token", token)
	saveReq.Header.Set("Content-Type", "application/json")
	saveRec := httptest.NewRecorder()
	h.ServeHTTP(saveRec, saveReq)
	if saveRec.Code != http.StatusOK {
		t.Fatalf("POST /files/download-to-workspace = %d body=%s", saveRec.Code, saveRec.Body.String())
	}
	var saveResp struct {
		LocalPath string `json:"local_path"`
	}
	if err := json.Unmarshal(saveRec.Body.Bytes(), &saveResp); err != nil {
		t.Fatalf("decode save response: %v", err)
	}
	diskData, err := os.ReadFile(saveResp.LocalPath)
	if err != nil || string(diskData) != "fresh-upload-body" {
		t.Fatalf("saved workspace file mismatch: %q err=%v", string(diskData), err)
	}

	// 6. Upload body exceeding 32 MiB cap is rejected with 400 invalid_input
	oversize := io.LimitReader(bytes.NewReader(make([]byte, 33<<20)), 33<<20)
	overReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/upload", oversize)
	overReq.Header.Set("X-NoOne-Token", token)
	overReq.Header.Set("Content-Type", "multipart/form-data; boundary=testboundary")
	overRec := httptest.NewRecorder()
	h.ServeHTTP(overRec, overReq)
	if overRec.Code != http.StatusBadRequest {
		t.Fatalf("oversize upload = %d, want 400 (body=%s)", overRec.Code, overRec.Body.String())
	}

	// 7. Concurrent uploads to distinct paths succeed cleanly under -race
	var wg sync.WaitGroup
	errCh := make(chan int, 8)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			p := "/sandbox/conc_" + strconv.Itoa(idx) + ".txt"
			b, ctype := makeMultipart(map[string]string{"path": p, "overwrite": "1"}, "c.txt", []byte("payload-"+strconv.Itoa(idx)))
			r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/upload", b)
			r.Header.Set("X-NoOne-Token", token)
			r.Header.Set("Content-Type", ctype)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				errCh <- w.Code
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for code := range errCh {
		t.Fatalf("concurrent upload failed with status %d", code)
	}
}
