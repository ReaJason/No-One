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

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

func TestFileUploadDownloadAndLimitsIntegration(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	var mu sync.Mutex
	largeBin := bytes.Repeat([]byte{0x00, 0x50, 0x4b, 0x03}, 40*1024) // 160 KiB
	files := map[string][]byte{
		"/sandbox/existing.txt":       []byte("original-content"),
		"/sandbox/archive.war":        largeBin,
		`C:\inetpub\wwwroot\中文报告.txt`: []byte("win-utf8-content"),
	}
	uploads := map[string]*bytes.Buffer{}

	siteID, _ := newSiteWithLocalNNEPServer(t, svc, func(_ envelope.DerivedKeys, _ envelope.Header, req map[string][]byte) (map[string][]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if string(req["op"]) == session.OpPluginLoad {
			return map[string][]byte{"status": []byte("ok"), "runtime": []byte("node"), "cache_mode": []byte(session.CacheModeVMContext)}, nil
		}
		args, _ := ntlv.DecodeLegacyMap(req["args"])
		action := string(args["action"])
		target := string(args["path"])
		var res map[string][]byte
		switch action {
		case "read":
			data, ok := files[target]
			if !ok {
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				off, _ := strconv.Atoi(string(args["offset"]))
				limit, _ := strconv.Atoi(string(args["limit"]))
				if limit <= 0 {
					limit = 65536
				}
				if off < 0 || off > len(data) {
					res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_range")}
					break
				}
				end := off + limit
				if end > len(data) {
					end = len(data)
				}
				chunk := data[off:end]
				isBin := "0"
				enc := "utf-8"
				if bytes.IndexByte(chunk, 0) >= 0 {
					isBin = "1"
					enc = "binary"
				}
				eof := "0"
				if end >= len(data) {
					eof = "1"
				}
				res = map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"offset":        []byte(strconv.Itoa(off)),
					"next_offset":   []byte(strconv.Itoa(end)),
					"eof":           []byte(eof),
					"is_binary":     []byte(isBin),
					"encoding":      []byte(enc),
					"content":       chunk,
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
		resBytes, _ := ntlv.EncodeLegacyMap(res)
		return map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"cache_mode":  []byte(session.CacheModeVMContext),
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

	// 4. Streaming browser download via GET returns exact file bytes, honors save_as, and encodes RFC 5987 UTF-8 filenames
	dlReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/download?path=/sandbox/uploaded.txt&save_as=custom-name.txt", nil)
	dlReq.Header.Set("X-NoOne-Token", token)
	dlRec := httptest.NewRecorder()
	h.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK || dlRec.Body.String() != "fresh-upload-body" {
		t.Fatalf("GET /files/download = %d body=%q", dlRec.Code, dlRec.Body.String())
	}
	if cd := dlRec.Header().Get("Content-Disposition"); !strings.Contains(cd, `filename="custom-name.txt"`) {
		t.Fatalf("GET /files/download Content-Disposition = %q, want custom-name.txt", cd)
	}

	winDlReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/download?path=C%3A%5Cinetpub%5Cwwwroot%5C%E4%B8%AD%E6%96%87%E6%8A%A5%E5%91%8A.txt", nil)
	winDlReq.Header.Set("X-NoOne-Token", token)
	winDlRec := httptest.NewRecorder()
	h.ServeHTTP(winDlRec, winDlReq)
	if winDlRec.Code != http.StatusOK || winDlRec.Body.String() != "win-utf8-content" {
		t.Fatalf("GET /files/download windows utf8 = %d body=%q", winDlRec.Code, winDlRec.Body.String())
	}
	if cd := winDlRec.Header().Get("Content-Disposition"); !strings.Contains(cd, "filename*=UTF-8''%E4%B8%AD%E6%96%87%E6%8A%A5%E5%91%8A.txt") {
		t.Fatalf("GET /files/download UTF-8 Content-Disposition = %q, want RFC 5987 filename*", cd)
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

	// 6a. Upload with known Content-Length exceeding 32 MiB cap is rejected immediately with 413 payload_too_large
	knownOversize := bytes.NewReader(make([]byte, 33<<20))
	overReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/upload", knownOversize)
	overReq.Header.Set("X-NoOne-Token", token)
	overReq.Header.Set("Content-Type", "multipart/form-data; boundary=testboundary")
	overRec := httptest.NewRecorder()
	h.ServeHTTP(overRec, overReq)
	if overRec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(overRec.Body.String(), "payload_too_large") {
		t.Fatalf("known-length oversize upload = %d, want 413 payload_too_large (body=%s)", overRec.Code, overRec.Body.String())
	}

	// 6b. Chunked/unknown-length multipart upload exceeding 32 MiB cap hits MaxBytesReader and returns 413 payload_too_large
	multipartPrefix := "--testboundary\r\n" +
		"Content-Disposition: form-data; name=\"path\"\r\n\r\n" +
		"/sandbox/too_big.bin\r\n" +
		"--testboundary\r\n" +
		"Content-Disposition: form-data; name=\"file\"; filename=\"too_big.bin\"\r\n" +
		"Content-Type: application/octet-stream\r\n\r\n"
	streamOversize := io.MultiReader(
		strings.NewReader(multipartPrefix),
		io.LimitReader(bytes.NewReader(bytes.Repeat([]byte("A"), 33<<20)), 33<<20),
	)
	streamReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/upload", streamOversize)
	streamReq.Header.Set("X-NoOne-Token", token)
	streamReq.Header.Set("Content-Type", "multipart/form-data; boundary=testboundary")
	streamRec := httptest.NewRecorder()
	h.ServeHTTP(streamRec, streamReq)
	if streamRec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(streamRec.Body.String(), "payload_too_large") {
		t.Fatalf("streaming oversize upload = %d, want 413 payload_too_large (body=%s)", streamRec.Code, streamRec.Body.String())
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

	// 8. WebAPI binary file read returns full chunk content_hex matching requested limit (64 KiB vs 128 KiB)
	for _, wantLimit := range []int{65536, 131072} {
		readURL := "http://127.0.0.1:18760/api/sites/" + siteID + "/files/read?path=/sandbox/archive.war&mode=bytes&offset=0&limit=" + strconv.Itoa(wantLimit)
		r := httptest.NewRequest(http.MethodGet, readURL, nil)
		r.Header.Set("X-NoOne-Token", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /files/read limit=%d status=%d body=%s", wantLimit, w.Code, w.Body.String())
		}
		var rr struct {
			NextOffset int64  `json:"next_offset"`
			BytesRead  int    `json:"bytes_read"`
			IsBinary   bool   `json:"is_binary"`
			ContentHex string `json:"content_hex"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &rr); err != nil {
			t.Fatalf("decode read response: %v", err)
		}
		if !rr.IsBinary || rr.NextOffset != int64(wantLimit) || rr.BytesRead != wantLimit || len(rr.ContentHex) != wantLimit*2 {
			t.Fatalf("limit=%d got is_binary=%v next_offset=%d bytes_read=%d hex_len=%d", wantLimit, rr.IsBinary, rr.NextOffset, rr.BytesRead, len(rr.ContentHex))
		}
	}
}
