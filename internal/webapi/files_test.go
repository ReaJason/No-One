package webapi_test

import (
	"bytes"
	"context"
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

	"noone/internal/app"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/store"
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
		args, _ := ntlv.DecodeMap(req["args"])
		action := ntlv.ScalarString(args["action"])
		target := ntlv.ScalarString(args["path"])
		var res map[string]any
		switch action {
		case "read":
			data, ok := files[target]
			if !ok {
				res = map[string]any{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				off, _ := strconv.Atoi(ntlv.ScalarString(args["offset"]))
				limit, _ := strconv.Atoi(ntlv.ScalarString(args["limit"]))
				if limit <= 0 {
					limit = 65536
				}
				if off < 0 || off > len(data) {
					res = map[string]any{"ok": []byte("0"), "error_code": []byte("invalid_range")}
					break
				}
				end := min(off+limit, len(data))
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
				res = map[string]any{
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
			uid := ntlv.ScalarString(args["upload_id"])
			buf, ok := uploads[uid]
			if !ok {
				buf = &bytes.Buffer{}
				uploads[uid] = buf
			}
			chunk, _ := ntlv.GetBytes(args, "chunk")
			buf.Write(chunk)
			if ntlv.ScalarString(args["is_last"]) == "1" {
				sum := sha256.Sum256(buf.Bytes())
				files[target] = append([]byte(nil), buf.Bytes()...)
				delete(uploads, uid)
				res = map[string]any{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"sha256":        []byte(hex.EncodeToString(sum[:])),
				}
			} else {
				res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target)}
			}
		case "download":
			data, ok := files[target]
			if !ok {
				res = map[string]any{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				sum := sha256.Sum256(data)
				res = map[string]any{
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
			res = map[string]any{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		resBytes, _ := ntlv.EncodeMap(res)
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
	dlReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/download?path=/sandbox/uploaded.txt&save_as=custom-name.txt", http.NoBody)
	dlReq.Header.Set("X-NoOne-Token", token)
	dlRec := httptest.NewRecorder()
	h.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK || dlRec.Body.String() != "fresh-upload-body" {
		t.Fatalf("GET /files/download = %d body=%q", dlRec.Code, dlRec.Body.String())
	}
	if cd := dlRec.Header().Get("Content-Disposition"); !strings.Contains(cd, `filename="custom-name.txt"`) {
		t.Fatalf("GET /files/download Content-Disposition = %q, want custom-name.txt", cd)
	}

	winDlReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/download?path=C%3A%5Cinetpub%5Cwwwroot%5C%E4%B8%AD%E6%96%87%E6%8A%A5%E5%91%8A.txt", http.NoBody)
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
	for i := range 6 {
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
		r := httptest.NewRequest(http.MethodGet, readURL, http.NoBody)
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

func TestFileArchivePackEndpointIntegration(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	psk := generateTestPSK(t)
	existingOutput := "/sandbox/already.zip"
	lastArchivePassword := ""
	lastArchiveLevel := ""
	ts, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		if ntlv.ScalarString(req["op"]) != session.OpPluginExec {
			return map[string]any{"status": "error", "error": "unexpected_op"}
		}
		if ntlv.ScalarString(req["plugin_id"]) != "archive.pack" {
			return map[string]any{"status": "error", "error": "unexpected_plugin"}
		}
		args, _ := req["args"].(map[string]any)
		output := ntlv.ScalarString(args["output"])
		overwrite := ntlv.ScalarString(args["overwrite"])
		lastArchivePassword = ntlv.ScalarString(args["password"])
		lastArchiveLevel = ntlv.ScalarString(args["level"])
		if output == existingOutput && overwrite != "1" {
			return map[string]any{
				"status":      "ok",
				"runtime":     "java",
				"plugin_id":   "archive.pack",
				"plugin_ver":  "1.0.0",
				"duration_ms": int64(4),
				"data": map[string]any{
					"ok":            "0",
					"error_code":    "output_exists",
					"error_message": "output already exists: " + output,
				},
			}
		}
		data := map[string]any{
			"ok":          "1",
			"archive":     output,
			"format":      "zip",
			"files":       "3",
			"directories": "1",
			"skipped":     "0",
			"size":        "4096",
			"sha256":      strings.Repeat("ab", 32),
			"duration_ms": "15",
		}
		if lastArchivePassword != "" {
			data["encrypted"] = "1"
		} else {
			data["encrypted"] = "0"
		}
		return map[string]any{
			"status":      "ok",
			"runtime":     "java",
			"plugin_id":   "archive.pack",
			"plugin_ver":  "1.0.0",
			"duration_ms": int64(15),
			"data":        data,
		}
	})

	javaSite, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Archive-Java-Site",
		Runtime:  "java",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite java: %v", err)
	}
	phpSite, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Archive-PHP-Site",
		Runtime:  "php",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite php: %v", err)
	}
	aspSite, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Archive-ASP-Site",
		Runtime:  "asp",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite asp: %v", err)
	}

	postArchive := func(siteID string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+siteID+"/files/archive", bytes.NewReader(raw))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Success on Java and PHP sites
	okRec := postArchive(javaSite.ID, map[string]any{
		"paths":  []string{"/sandbox/a.txt", "/sandbox/dir"},
		"output": "/sandbox/bundle.zip",
		"level":  6,
	})
	if okRec.Code != http.StatusOK {
		t.Fatalf("POST /files/archive success = %d body=%s", okRec.Code, okRec.Body.String())
	}
	var okResp app.FileArchiveResponse
	if err := json.Unmarshal(okRec.Body.Bytes(), &okResp); err != nil {
		t.Fatalf("decode archive response: %v", err)
	}
	if okResp.Archive != "/sandbox/bundle.zip" || okResp.Files != 3 || okResp.Directories != 1 || okResp.Size != 4096 {
		t.Fatalf("unexpected archive response: %+v", okResp)
	}
	if okResp.Encrypted {
		t.Fatalf("unexpected encrypted flag without password: %+v", okResp)
	}
	if lastArchiveLevel != "6" || lastArchivePassword != "" {
		t.Fatalf("archive level/password args not forwarded: level=%q password=%q", lastArchiveLevel, lastArchivePassword)
	}

	secretRec := postArchive(javaSite.ID, map[string]any{
		"paths":    []string{"/sandbox/a.txt", "/sandbox/dir"},
		"output":   "/sandbox/secret.zip",
		"level":    9,
		"password": "p@ss-密码",
	})
	if secretRec.Code != http.StatusOK {
		t.Fatalf("POST /files/archive encrypted = %d body=%s", secretRec.Code, secretRec.Body.String())
	}
	var secretResp app.FileArchiveResponse
	if err := json.Unmarshal(secretRec.Body.Bytes(), &secretResp); err != nil {
		t.Fatalf("decode encrypted archive response: %v", err)
	}
	if !secretResp.Encrypted || lastArchivePassword != "p@ss-密码" || lastArchiveLevel != "9" {
		t.Fatalf("password/encrypted response missing: resp=%+v password=%q level=%q", secretResp, lastArchivePassword, lastArchiveLevel)
	}

	phpRec := postArchive(phpSite.ID, map[string]any{
		"paths":  []string{"/sandbox/a.txt"},
		"output": "/sandbox/php_bundle.zip",
	})
	if phpRec.Code != http.StatusOK {
		t.Fatalf("POST /files/archive php = %d body=%s", phpRec.Code, phpRec.Body.String())
	}

	// archive.pack from File Manager must NOT record into site_plugin_history
	pluginCache, err := svc.QuerySitePluginsCache(context.Background(), javaSite.ID, store.PluginActionHistoryQuery{
		Limit:        50,
		ResponseMode: store.PluginHistoryResponseAll,
	})
	if err != nil {
		t.Fatalf("QuerySitePluginsCache: %v", err)
	}
	if len(pluginCache.History) != 0 {
		t.Fatalf("expected file.archive not to write site_plugin_history, got %d entries", len(pluginCache.History))
	}

	// 2. output_exists maps to 409 already_exists
	conflictRec := postArchive(javaSite.ID, map[string]any{
		"paths":     []string{"/sandbox/a.txt"},
		"output":    existingOutput,
		"overwrite": false,
	})
	if conflictRec.Code != http.StatusConflict || !strings.Contains(conflictRec.Body.String(), `"already_exists"`) {
		t.Fatalf("POST /files/archive conflict = %d body=%s", conflictRec.Code, conflictRec.Body.String())
	}

	// 3. Classic ASP site returns 403 unsupported_runtime
	aspRec := postArchive(aspSite.ID, map[string]any{
		"paths":  []string{"/sandbox/a.txt"},
		"output": "/sandbox/bundle.zip",
	})
	if aspRec.Code != http.StatusForbidden || !strings.Contains(aspRec.Body.String(), `"unsupported_runtime"`) {
		t.Fatalf("POST /files/archive asp = %d body=%s", aspRec.Code, aspRec.Body.String())
	}
}

func TestFileCopyAndArchiveListExtractEndpointsIntegration(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	psk := generateTestPSK(t)
	ts, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		if ntlv.ScalarString(req["op"]) != session.OpPluginExec {
			return map[string]any{"status": "error", "error": "unexpected_op"}
		}
		pluginID := ntlv.ScalarString(req["plugin_id"])
		args, _ := req["args"].(map[string]any)
		action := ntlv.ScalarString(args["action"])
		switch pluginID {
		case "fs.manager":
			if action == "copy" {
				dst := ntlv.ScalarString(args["new_path"])
				if dst == "/sandbox/exists.txt" && ntlv.ScalarString(args["overwrite"]) != "1" {
					return map[string]any{
						"status":      "ok",
						"runtime":     "java",
						"plugin_id":   "fs.manager",
						"plugin_ver":  "1.3.0",
						"duration_ms": int64(2),
						"data": map[string]any{
							"ok":            "0",
							"error_code":    "already_exists",
							"error_message": "destination exists",
						},
					}
				}
				return map[string]any{
					"status":      "ok",
					"runtime":     "java",
					"plugin_id":   "fs.manager",
					"plugin_ver":  "1.3.0",
					"duration_ms": int64(3),
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": dst,
						"copied_files":  "2",
						"copied_dirs":   "1",
						"bytes_copied":  "128",
					},
				}
			}
		case "archive.pack":
			archivePath := ntlv.ScalarString(args["archive"])
			if action == "list" {
				if strings.Contains(archivePath, "evil.zip") {
					entriesJSON := `[{"name":"../escape.txt","type":"file","size":4,"compressed_size":4,"mtime":1700000000,"crc32":"deadbeef","method":"store","mode":420,"unsafe_reason":"path_traversal: entry escapes destination"}]`
					return map[string]any{
						"status":      "ok",
						"runtime":     "java",
						"plugin_id":   "archive.pack",
						"plugin_ver":  "1.1.0",
						"duration_ms": int64(4),
						"data": map[string]any{
							"ok":                       "1",
							"archive":                  archivePath,
							"format":                   "zip",
							"size":                     "120",
							"total_entries":            "1",
							"filtered_entries":         "1",
							"files":                    "1",
							"directories":              "0",
							"symlinks":                 "0",
							"total_uncompressed_bytes": "4",
							"safe":                     "0",
							"violation_count":          "1",
							"first_violation":          "path_traversal: entry escapes destination",
							"page":                     "1",
							"page_size":                "200",
							"has_more":                 "0",
							"entries_json":             entriesJSON,
						},
					}
				}
				entriesJSON := `[{"name":"app/readme.txt","type":"file","size":12,"compressed_size":12,"mtime":1700000000,"crc32":"12345678","method":"store","mode":420,"encrypted":true}]`
				return map[string]any{
					"status":      "ok",
					"runtime":     "java",
					"plugin_id":   "archive.pack",
					"plugin_ver":  "1.1.0",
					"duration_ms": int64(4),
					"data": map[string]any{
						"ok":                       "1",
						"archive":                  archivePath,
						"format":                   "zip",
						"size":                     "240",
						"total_entries":            "1",
						"filtered_entries":         "1",
						"files":                    "1",
						"directories":              "0",
						"symlinks":                 "0",
						"total_uncompressed_bytes": "12",
						"safe":                     "1",
						"violation_count":          "0",
						"page":                     "1",
						"page_size":                "200",
						"has_more":                 "0",
						"entries_json":             entriesJSON,
					},
				}
			}
			if action == "extract" {
				if strings.Contains(archivePath, "evil.zip") {
					return map[string]any{
						"status":      "ok",
						"runtime":     "java",
						"plugin_id":   "archive.pack",
						"plugin_ver":  "1.1.0",
						"duration_ms": int64(3),
						"data": map[string]any{
							"ok":            "0",
							"error_code":    "unsafe_archive_entry",
							"error_message": "path_traversal: ../escape.txt escapes destination",
						},
					}
				}
				return map[string]any{
					"status":      "ok",
					"runtime":     "java",
					"plugin_id":   "archive.pack",
					"plugin_ver":  "1.1.0",
					"duration_ms": int64(6),
					"data": map[string]any{
						"ok":              "1",
						"archive":         archivePath,
						"output":          ntlv.ScalarString(args["output"]),
						"format":          "zip",
						"files":           "1",
						"directories":     "1",
						"symlinks":        "0",
						"bytes_extracted": "12",
						"duration_ms":     "6",
					},
				}
			}
		}
		return map[string]any{"status": "error", "error": "unexpected_call"}
	})

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Copy-Archive-Site",
		Runtime:  "java",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	postJSON := func(path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+site.ID+path, bytes.NewReader(raw))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Copy success & conflict
	cpRec := postJSON("/files/copy", map[string]any{"path": "/sandbox/src", "new_path": "/sandbox/dst", "recursive": true})
	if cpRec.Code != http.StatusOK || !strings.Contains(cpRec.Body.String(), `"copied_files":2`) {
		t.Fatalf("POST /files/copy = %d body=%s", cpRec.Code, cpRec.Body.String())
	}
	cpConflict := postJSON("/files/copy", map[string]any{"path": "/sandbox/src", "new_path": "/sandbox/exists.txt", "overwrite": false})
	if cpConflict.Code != http.StatusConflict || !strings.Contains(cpConflict.Body.String(), `"already_exists"`) {
		t.Fatalf("POST /files/copy conflict = %d body=%s", cpConflict.Code, cpConflict.Body.String())
	}

	// 2. Archive list (safe & unsafe)
	listOK := postJSON("/files/archive/list", map[string]any{"archive": "/sandbox/good.zip"})
	if listOK.Code != http.StatusOK || !strings.Contains(listOK.Body.String(), `"safe":true`) || !strings.Contains(listOK.Body.String(), `"encrypted":true`) {
		t.Fatalf("POST /files/archive/list ok = %d body=%s", listOK.Code, listOK.Body.String())
	}
	listEvil := postJSON("/files/archive/list", map[string]any{"archive": "/sandbox/evil.zip"})
	if listEvil.Code != http.StatusOK || !strings.Contains(listEvil.Body.String(), `"safe":false`) || !strings.Contains(listEvil.Body.String(), `"violation_count":1`) {
		t.Fatalf("POST /files/archive/list evil = %d body=%s", listEvil.Code, listEvil.Body.String())
	}

	// 3. Archive extract (safe -> 200, unsafe -> 422 unsafe_archive_entry)
	extOK := postJSON("/files/archive/extract", map[string]any{"archive": "/sandbox/good.zip", "output": "/sandbox/out"})
	if extOK.Code != http.StatusOK || !strings.Contains(extOK.Body.String(), `"bytes_extracted":12`) {
		t.Fatalf("POST /files/archive/extract ok = %d body=%s", extOK.Code, extOK.Body.String())
	}
	extEvil := postJSON("/files/archive/extract", map[string]any{"archive": "/sandbox/evil.zip", "output": "/sandbox/out"})
	if extEvil.Code != http.StatusUnprocessableEntity || !strings.Contains(extEvil.Body.String(), `"unsafe_archive_entry"`) {
		t.Fatalf("POST /files/archive/extract evil = %d body=%s", extEvil.Code, extEvil.Body.String())
	}

	// 4. UTF-8 byte password length guard (>1024 bytes rejected on list & extract)
	tooLongPassword := strings.Repeat("密", 342) // 1026 UTF-8 bytes, 342 runes
	listBadPw := postJSON("/files/archive/list", map[string]any{"archive": "/sandbox/good.zip", "password": tooLongPassword})
	if listBadPw.Code != http.StatusBadRequest {
		t.Fatalf("POST /files/archive/list long utf8 password = %d body=%s", listBadPw.Code, listBadPw.Body.String())
	}
	extBadPw := postJSON("/files/archive/extract", map[string]any{"archive": "/sandbox/good.zip", "output": "/sandbox/out", "password": tooLongPassword})
	if extBadPw.Code != http.StatusBadRequest {
		t.Fatalf("POST /files/archive/extract long utf8 password = %d body=%s", extBadPw.Code, extBadPw.Body.String())
	}

	// 5. File write operations reject unnormalized ".." traversal segments with 400 invalid_argument.
	for _, tc := range []struct {
		name string
		path string
		body map[string]any
	}{
		{"write", "/files/write", map[string]any{"path": "/tmp/../escape.txt", "content": "hi"}},
		{"mkdir", "/files/mkdir", map[string]any{"path": "../escape_dir"}},
		{"delete", "/files/delete", map[string]any{"path": "/tmp/../escape.txt"}},
		{"rename_src", "/files/rename", map[string]any{"path": "/tmp/../a", "new_path": "/tmp/b"}},
		{"rename_dst", "/files/rename", map[string]any{"path": "/tmp/a", "new_path": "/tmp/../b"}},
		{"copy_dst", "/files/copy", map[string]any{"path": "/tmp/a", "new_path": `C:\tmp\..\b`}},
	} {
		rec := postJSON(tc.path, tc.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_argument"`) {
			t.Fatalf("%s traversal request: status=%d body=%s, want 400 invalid_argument", tc.name, rec.Code, rec.Body.String())
		}
	}
}
