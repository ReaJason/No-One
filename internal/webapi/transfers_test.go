package webapi_test

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/fsmanager"
)

type fakePathSaver struct {
	mu           sync.Mutex
	lastFilename string
	lastSrcPath  string
	savedBytes   []byte
}

func (f *fakePathSaver) SaveFile(filename string, data []byte) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastFilename = filename
	f.savedBytes = append([]byte(nil), data...)
	return "/tmp/fake-saved/" + filename, false, nil
}

func (f *fakePathSaver) SaveFileFromPath(filename, srcPath string) (string, bool, error) {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return "", false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastFilename = filename
	f.lastSrcPath = srcPath
	f.savedBytes = raw
	return "/tmp/fake-saved/" + filename, false, nil
}

func TestAsyncFileTransferAPIEndToEnd(t *testing.T) {
	srv, svc, token := newTestServer(t)
	saver := &fakePathSaver{}
	srv.SetFileSaver(saver)
	h := srv.Handler()

	var mu sync.Mutex
	files := map[string][]byte{
		"/sandbox/existing.bin": []byte("existing-bytes"),
	}
	uploads := map[string]*bytes.Buffer{}
	var seenChunkSizes []int
	var seenAlgos []string

	siteID, _ := newSiteWithLocalNNEPServer(t, svc, func(_ envelope.DerivedKeys, _ envelope.Header, req map[string][]byte) (map[string][]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if string(req["op"]) == session.OpPluginLoad {
			return map[string][]byte{"status": []byte("ok"), "runtime": []byte("node"), "cache_mode": []byte(handshake.CacheVMContext)}, nil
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
				res = map[string]any{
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
			uid := ntlv.ScalarString(args["upload_id"])
			if ntlv.ScalarString(args["abort"]) == "1" {
				delete(uploads, uid)
				res = map[string]any{"ok": []byte("1"), "aborted": []byte("1")}
			} else {
				buf, ok := uploads[uid]
				if !ok {
					buf = &bytes.Buffer{}
					uploads[uid] = buf
				}
				chunk, _ := ntlv.GetBytes(args, "chunk")
				buf.Write(chunk)
				if ntlv.ScalarString(args["is_last"]) == "1" {
					data := append([]byte(nil), buf.Bytes()...)
					delete(uploads, uid)
					algo := ntlv.ScalarString(args["checksum_algo"])
					seenAlgos = append(seenAlgos, algo)
					files[target] = data
					switch algo {
					case "none":
						res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target), "checksum_algo": []byte("none")}
					case "md5":
						sum := md5.Sum(data)
						got := hex.EncodeToString(sum[:])
						res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target), "checksum_algo": []byte("md5"), "md5": []byte(got), "checksum": []byte(got)}
					default:
						sum := sha256.Sum256(data)
						got := hex.EncodeToString(sum[:])
						res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target), "checksum_algo": []byte("sha256"), "sha256": []byte(got), "checksum": []byte(got)}
					}
				} else {
					res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target)}
				}
			}
		case "download":
			data, ok := files[target]
			if !ok {
				res = map[string]any{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				off, _ := strconv.Atoi(ntlv.ScalarString(args["offset"]))
				cs, _ := strconv.Atoi(ntlv.ScalarString(args["chunk_size"]))
				seenChunkSizes = append(seenChunkSizes, cs)
				end := min(off+cs, len(data))
				eof := "0"
				res = map[string]any{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"mtime":         []byte("1700000010"),
					"chunk":         data[off:end],
				}
				if end >= len(data) {
					eof = "1"
					if ntlv.ScalarString(args["with_sha256"]) == "1" {
						sum := sha256.Sum256(data)
						res["sha256"] = []byte(hex.EncodeToString(sum[:]))
					}
					if ntlv.ScalarString(args["with_md5"]) == "1" {
						sum := md5.Sum(data)
						res["md5"] = []byte(hex.EncodeToString(sum[:]))
					}
				}
				res["eof"] = []byte(eof)
			}
		default:
			res = map[string]any{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		resBytes, _ := ntlv.EncodeMap(res)
		return map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"plugin_id":   []byte(fsmanager.PluginID),
			"plugin_ver":  []byte(fsmanager.PluginVer),
			"cache_mode":  []byte(handshake.CacheVMContext),
			"duration_ms": []byte("2"),
			"result":      resBytes,
		}, nil
	})

	doReq := func(method, path string, body []byte, ct string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", token)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	makeMultipart := func(fields map[string]string, fileName string, fileBytes []byte) ([]byte, string) {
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
		return buf.Bytes(), mw.FormDataContentType()
	}

	waitDone := func(taskID string) app.FileTransferTask {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			rec := doReq(http.MethodGet, "/api/sites/"+siteID+"/files/transfers/"+taskID, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET transfer %s = %d: %s", taskID, rec.Code, rec.Body.String())
			}
			var resp struct {
				Transfer app.FileTransferTask `json:"transfer"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode transfer: %v", err)
			}
			if resp.Transfer.Status == app.TransferStatusCompleted || resp.Transfer.Status == app.TransferStatusFailed || resp.Transfer.Status == app.TransferStatusCanceled {
				return resp.Transfer
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for transfer %s", taskID)
		return app.FileTransferTask{}
	}

	// 1. Overwrite conflict returns 409 already_exists before starting async upload
	body, ct := makeMultipart(map[string]string{
		"path":               "/sandbox/existing.bin",
		"overwrite":          "0",
		"chunk_size":         "2048",
		"checksum_algorithm": "md5",
	}, "existing.bin", []byte("replacement"))
	rec := doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/upload", body, ct)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already_exists") {
		t.Fatalf("conflict upload = %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Invalid chunk_size or chunk_max_retries rejected with 400 invalid_input
	body, ct = makeMultipart(map[string]string{
		"path":       "/sandbox/bad_chunk.bin",
		"chunk_size": "256",
	}, "bad.bin", []byte("x"))
	rec = doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/upload", body, ct)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid chunk_size = %d body=%s", rec.Code, rec.Body.String())
	}
	body, ct = makeMultipart(map[string]string{
		"path":              "/sandbox/bad_retries.bin",
		"chunk_size":        "2048",
		"chunk_max_retries": "99",
	}, "bad.bin", []byte("x"))
	rec = doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/upload", body, ct)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid chunk_max_retries = %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Async upload with custom chunk_size=2048 and MD5 verification
	payload := bytes.Repeat([]byte("webapi-async-md5-payload"), 250) // 6000 bytes -> 3 chunks
	wantMD5Sum := md5.Sum(payload)
	wantMD5 := hex.EncodeToString(wantMD5Sum[:])
	body, ct = makeMultipart(map[string]string{
		"path":               "/sandbox/async_up.bin",
		"create_parents":     "1",
		"overwrite":          "1",
		"chunk_size":         "2048",
		"checksum_algorithm": "md5",
		"verify_checksum":    "1",
	}, "async_up.bin", payload)
	rec = doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/upload", body, ct)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async upload = %d body=%s", rec.Code, rec.Body.String())
	}
	var upStart struct {
		Transfer app.FileTransferTask `json:"transfer"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &upStart)
	doneUp := waitDone(upStart.Transfer.ID)
	if doneUp.Status != app.TransferStatusCompleted || doneUp.MD5 != wantMD5 || doneUp.CompletedChunks != 3 || !doneUp.ChecksumVerified {
		t.Fatalf("done upload = %+v", doneUp)
	}

	// 4. Async download (browser destination) with custom chunk_size=1500 & verify_checksum=false
	dlBody, _ := json.Marshal(map[string]any{
		"path":            "/sandbox/async_up.bin",
		"destination":     "browser",
		"chunk_size":      1500,
		"verify_checksum": false,
	})
	rec = doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/download", dlBody, "application/json")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async download = %d body=%s", rec.Code, rec.Body.String())
	}
	var dlStart struct {
		Transfer app.FileTransferTask `json:"transfer"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &dlStart)
	doneDl := waitDone(dlStart.Transfer.ID)
	if doneDl.Status != app.TransferStatusCompleted || doneDl.ChecksumVerified || doneDl.ChecksumAlgorithm != fsmanager.ChecksumNone || doneDl.CompletedChunks != 4 || !doneDl.ArtifactAvailable {
		t.Fatalf("done download = %+v", doneDl)
	}

	// 5. Stream browser download artifact & desktop save-as
	artRec := doReq(http.MethodGet, "/api/sites/"+siteID+"/files/transfers/"+doneDl.ID+"/artifact", nil, "")
	if artRec.Code != http.StatusOK || !bytes.Equal(artRec.Body.Bytes(), payload) {
		t.Fatalf("GET artifact = %d len=%d", artRec.Code, artRec.Body.Len())
	}
	saveRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/"+doneDl.ID+"/save-desktop", nil, "")
	if saveRec.Code != http.StatusOK || !bytes.Equal(saver.savedBytes, payload) || saver.lastFilename != "async_up.bin" {
		t.Fatalf("POST save-desktop = %d body=%s filename=%q", saveRec.Code, saveRec.Body.String(), saver.lastFilename)
	}

	// 6. List transfers + clear finished
	listRec := doReq(http.MethodGet, "/api/sites/"+siteID+"/files/transfers", nil, "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET transfers = %d body=%s", listRec.Code, listRec.Body.String())
	}
	var listResp app.FileTransferListResponse
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Transfers) != 2 || listResp.Summary.Completed != 2 {
		t.Fatalf("unexpected transfers list: %+v", listResp)
	}

	clearRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/clear", nil, "")
	if clearRec.Code != http.StatusOK || !strings.Contains(clearRec.Body.String(), `"removed_count":2`) {
		t.Fatalf("POST clear = %d body=%s", clearRec.Code, clearRec.Body.String())
	}

	mu.Lock()
	gotAlgos := append([]string(nil), seenAlgos...)
	gotChunkSizes := append([]int(nil), seenChunkSizes...)
	mu.Unlock()
	if len(gotAlgos) != 1 || gotAlgos[0] != "md5" {
		t.Fatalf("expected plugin upload checksum_algo=[md5], got %v", gotAlgos)
	}
	if len(gotChunkSizes) != 4 || gotChunkSizes[0] != 1500 {
		t.Fatalf("expected plugin download chunk_size=1500 x4, got %v", gotChunkSizes)
	}
}

func TestAsyncFileTransferAPIRetryResumeAndRestart(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	var mu sync.Mutex
	files := map[string][]byte{}
	staging := map[string][]byte{}
	var seenUploadOffsets []int
	failUploadAt := 2048

	siteID, _ := newSiteWithLocalNNEPServer(t, svc, func(_ envelope.DerivedKeys, _ envelope.Header, req map[string][]byte) (map[string][]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if string(req["op"]) == session.OpPluginLoad {
			return map[string][]byte{"status": []byte("ok"), "runtime": []byte("node"), "cache_mode": []byte(handshake.CacheVMContext)}, nil
		}
		args, _ := ntlv.DecodeMap(req["args"])
		action := ntlv.ScalarString(args["action"])
		target := ntlv.ScalarString(args["path"])
		var res map[string]any
		switch action {
		case "upload":
			uid := ntlv.ScalarString(args["upload_id"])
			switch {
			case ntlv.ScalarString(args["abort"]) == "1":
				delete(staging, uid)
				res = map[string]any{"ok": []byte("1"), "aborted": []byte("1")}
			case ntlv.ScalarString(args["probe"]) == "1":
				if buf, ok := staging[uid]; ok {
					res = map[string]any{"ok": []byte("1"), "exists": []byte("1"), "received_bytes": []byte(strconv.Itoa(len(buf)))}
				} else {
					res = map[string]any{"ok": []byte("1"), "exists": []byte("0"), "received_bytes": []byte("0")}
				}
			default:
				off, _ := strconv.Atoi(ntlv.ScalarString(args["offset"]))
				seenUploadOffsets = append(seenUploadOffsets, off)
				if failUploadAt >= 0 && off == failUploadAt {
					failUploadAt = -1
					res = map[string]any{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("simulated chunk failure")}
				} else {
					chunk, _ := ntlv.GetBytes(args, "chunk")
					if off == 0 {
						staging[uid] = append([]byte(nil), chunk...)
					} else {
						cur, ok := staging[uid]
						if !ok || len(cur) != off {
							res = map[string]any{"ok": []byte("0"), "error_code": []byte("invalid_range"), "error_message": []byte("offset mismatch")}
							break
						}
						staging[uid] = append(cur, chunk...)
					}
					if ntlv.ScalarString(args["is_last"]) == "1" {
						data := append([]byte(nil), staging[uid]...)
						delete(staging, uid)
						files[target] = data
						sum := sha256.Sum256(data)
						got := hex.EncodeToString(sum[:])
						res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target), "checksum_algo": []byte("sha256"), "sha256": []byte(got), "checksum": []byte(got)}
					} else {
						res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target), "received_bytes": []byte(strconv.Itoa(len(staging[uid])))}
					}
				}
			}
		default:
			res = map[string]any{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		resBytes, _ := ntlv.EncodeMap(res)
		return map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"plugin_id":   []byte(fsmanager.PluginID),
			"plugin_ver":  []byte(fsmanager.PluginVer),
			"cache_mode":  []byte(handshake.CacheVMContext),
			"duration_ms": []byte("2"),
			"result":      resBytes,
		}, nil
	})

	doReq := func(method, path string, body []byte, ct string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", token)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	waitDone := func(taskID string) app.FileTransferTask {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			rec := doReq(http.MethodGet, "/api/sites/"+siteID+"/files/transfers/"+taskID, nil, "")
			var resp struct {
				Transfer app.FileTransferTask `json:"transfer"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if resp.Transfer.Status == app.TransferStatusCompleted || resp.Transfer.Status == app.TransferStatusFailed || resp.Transfer.Status == app.TransferStatusCanceled {
				return resp.Transfer
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for transfer %s", taskID)
		return app.FileTransferTask{}
	}

	payload := bytes.Repeat([]byte("webapi-resume-payload!"), 240) // 5280 bytes
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("path", "/sandbox/webapi_resume.bin")
	_ = mw.WriteField("chunk_size", "1024")
	_ = mw.WriteField("chunk_max_retries", "0")
	_ = mw.WriteField("checksum_algorithm", "sha256")
	fw, _ := mw.CreateFormFile("file", "webapi_resume.bin")
	_, _ = fw.Write(payload)
	_ = mw.Close()

	rec := doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/upload", buf.Bytes(), mw.FormDataContentType())
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST upload = %d body=%s", rec.Code, rec.Body.String())
	}
	var startResp struct {
		Transfer app.FileTransferTask `json:"transfer"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startResp)
	if startResp.Transfer.ChunkMaxRetries != 0 {
		t.Fatalf("expected ChunkMaxRetries=0, got %d", startResp.Transfer.ChunkMaxRetries)
	}
	failed := waitDone(startResp.Transfer.ID)
	if failed.Status != app.TransferStatusFailed || !failed.Resumable || failed.ResumeOffset != 2048 || failed.RetryCount != 0 {
		t.Fatalf("expected resumable failed upload at 2048 with 0 retries, got %+v", failed)
	}

	mu.Lock()
	seenUploadOffsets = nil
	mu.Unlock()
	retryRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/files/transfers/"+failed.ID+"/retry", []byte(`{"chunk_size":1024,"chunk_max_retries":5,"checksum_algorithm":"sha256"}`), "application/json")
	if retryRec.Code != http.StatusAccepted {
		t.Fatalf("POST retry = %d body=%s", retryRec.Code, retryRec.Body.String())
	}
	done := waitDone(failed.ID)
	if done.Status != app.TransferStatusCompleted || done.Resumable || done.ChunkMaxRetries != 5 {
		t.Fatalf("expected resumed upload completed with ChunkMaxRetries=5, got %+v", done)
	}
	mu.Lock()
	gotOffsets := append([]int(nil), seenUploadOffsets...)
	mu.Unlock()
	if len(gotOffsets) == 0 || gotOffsets[0] != 2048 {
		t.Fatalf("expected WebAPI retry to resume from offset 2048, got %v", gotOffsets)
	}
}
