package fsmanager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"noone/internal/nnep"
)

func TestCheckAllowedRootsRejectsTraversalAndMixedSeparators(t *testing.T) {
	for _, target := range []string{
		"",
		"/srv/app/../secret",
		"/srv/app2/secret",
		"/srv/application/file.txt",
		`C:\srv\app\..\secret`,
		"relative/file",
	} {
		err := CheckAllowedRoots(target, []string{"/srv/app"})
		var boundary *Error
		if !errors.As(err, &boundary) || boundary.Code != "permission_denied" {
			t.Fatalf("path %q error = %v, want permission_denied", target, err)
		}
	}

	// Exact root match and descendant match
	for _, okPath := range []string{"/srv/app", "/srv/app/index.php", "/srv/app/nested/a.txt"} {
		if err := CheckAllowedRoots(okPath, []string{"/srv/app"}); err != nil {
			t.Fatalf("path %q unexpectedly rejected: %v", okPath, err)
		}
	}

	// Root "/" permits any clean absolute path
	if err := CheckAllowedRoots("/etc/hosts", []string{"/"}); err != nil {
		t.Fatalf("root '/' should allow /etc/hosts: %v", err)
	}
	if err := CheckAllowedRoots("relative.txt", []string{"/"}); err == nil {
		t.Fatal("root '/' must still reject relative paths")
	}

	// Windows drive letter case normalization and prefix collision guard
	if err := CheckAllowedRoots(`c:\srv\app\sub\file.txt`, []string{`C:\srv\app`}); err != nil {
		t.Fatalf("Windows lowercase drive unexpectedly rejected: %v", err)
	}
	if err := CheckAllowedRoots(`C:\srv\app2\file.txt`, []string{`C:\srv\app`}); err == nil {
		t.Fatal("Windows prefix collision unexpectedly allowed")
	}
}

func TestEnsureWithinLocalDirRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(base, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := EnsureWithinLocalDir(base, filepath.Join("link", "file.txt")); err == nil {
		t.Fatal("symlink escape unexpectedly accepted")
	}
	for _, bad := range []string{"/tmp/escaped.txt", `\tmp\escaped.txt`, "../escaped.txt"} {
		if _, err := EnsureWithinLocalDir(base, bad); err == nil {
			t.Fatalf("EnsureWithinLocalDir(%q) unexpectedly accepted", bad)
		}
	}
	inside, err := EnsureWithinLocalDir(base, "nested/file.txt")
	if err != nil {
		t.Fatalf("valid destination = %q, err=%v", inside, err)
	}
	realBase, _ := filepath.EvalSymlinks(base)
	if rel, relErr := filepath.Rel(realBase, inside); relErr != nil || rel != filepath.Join("nested", "file.txt") {
		t.Fatalf("valid destination = %q, rel=%q err=%v", inside, rel, relErr)
	}
}

func newLocalNNEPFSServer(t *testing.T, handler func(args map[string][]byte) map[string][]byte) *Client {
	t.Helper()
	psk := bytes.Repeat([]byte{0x55}, nnep.KeySize)
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, reqKV, err := nnep.UnpackFrame(keys, false, raw, uint32(time.Now().Unix()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		args, err := nnep.DecodeKV(reqKV["args"])
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resBytes, err := nnep.EncodeKV(handler(args))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		wire, err := nnep.PackFrame(keys, true, map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"cache_mode":  []byte(nnep.CacheModeVMContext),
			"duration_ms": []byte("4"),
			"result":      resBytes,
		}, uint32(time.Now().Unix()), nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	t.Cleanup(ts.Close)

	tr, err := nnep.NewHTTPTransport(context.Background(), nnep.HTTPTransportOptions{
		Endpoint: ts.URL,
		Timeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewHTTPTransport: %v", err)
	}
	return NewClient(nnep.NewPluginClient(keys, tr), []byte("fs-plugin-bytes"), "")
}

func TestFSClientCoreOperationsAndTransfers(t *testing.T) {
	files := map[string][]byte{
		"/sandbox/text.txt": []byte("line1\nline2\nline3\n"),
		"/sandbox/bin.dat":  {0x00, 0x01, 0xFE, 0xFF, 0x7F},
	}
	uploadBufs := map[string]*bytes.Buffer{}
	corruptDownloadSHA := false
	failDownloadChunk2 := false

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		action := string(args["action"])
		target := string(args["path"])
		switch action {
		case "list":
			entriesJSON, _ := json.Marshal([]Entry{
				{Name: "text.txt", Path: "/sandbox/text.txt", Type: "file", Size: int64(len(files["/sandbox/text.txt"]))},
			})
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"parent_path":   []byte("/"),
				"total":         []byte("1"),
				"page":          args["page"],
				"page_size":     args["page_size"],
				"has_more":      []byte("0"),
				"entries":       entriesJSON,
			}
		case "read":
			data, ok := files[target]
			if !ok {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found"), "error_message": []byte("missing")}
			}
			mode := string(args["mode"])
			if mode == "lines" {
				startLine, _ := strconv.Atoi(string(args["start_line"]))
				lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
				if startLine < 1 {
					startLine = 1
				}
				slice := ""
				if startLine <= len(lines) {
					slice = lines[startLine-1] + "\n"
				}
				return map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"offset":        []byte("0"),
					"next_offset":   []byte(strconv.Itoa(len(slice))),
					"eof":           []byte("1"),
					"is_binary":     []byte("0"),
					"encoding":      []byte("utf-8"),
					"content":       []byte(slice),
				}
			}
			off, _ := strconv.Atoi(string(args["offset"]))
			limit, _ := strconv.Atoi(string(args["limit"]))
			if limit <= 0 || off+limit > len(data) {
				limit = len(data) - off
			}
			chunk := data[off : off+limit]
			isBin := "0"
			if bytes.IndexByte(chunk, 0) >= 0 {
				isBin = "1"
			}
			eof := "0"
			if off+len(chunk) >= len(data) {
				eof = "1"
			}
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"file_size":     []byte(strconv.Itoa(len(data))),
				"offset":        []byte(strconv.Itoa(off)),
				"next_offset":   []byte(strconv.Itoa(off + len(chunk))),
				"eof":           []byte(eof),
				"is_binary":     []byte(isBin),
				"encoding":      []byte("utf-8"),
				"content":       chunk,
			}
		case "write":
			files[target] = append([]byte(nil), args["content"]...)
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"bytes_written": []byte(strconv.Itoa(len(args["content"]))),
				"mtime":         []byte("1700000000"),
			}
		case "upload":
			uid := string(args["upload_id"])
			buf, exists := uploadBufs[uid]
			if !exists {
				buf = &bytes.Buffer{}
				uploadBufs[uid] = buf
			}
			buf.Write(args["chunk"])
			if string(args["is_last"]) == "1" {
				sum := sha256.Sum256(buf.Bytes())
				gotSha := hex.EncodeToString(sum[:])
				if want := string(args["expected_sha256"]); want != "" && want != gotSha {
					return map[string][]byte{"ok": []byte("0"), "error_code": []byte("checksum_mismatch")}
				}
				files[target] = append([]byte(nil), buf.Bytes()...)
				delete(uploadBufs, uid)
				return map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"sha256":        []byte(gotSha),
				}
			}
			return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target)}
		case "download":
			data, ok := files[target]
			if !ok {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			}
			off, _ := strconv.Atoi(string(args["offset"]))
			if failDownloadChunk2 && off > 0 {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("disk interrupted")}
			}
			cs, _ := strconv.Atoi(string(args["chunk_size"]))
			end := off + cs
			if end > len(data) {
				end = len(data)
			}
			eof := "0"
			shaHex := ""
			if end >= len(data) {
				eof = "1"
				sum := sha256.Sum256(data)
				shaHex = hex.EncodeToString(sum[:])
				if corruptDownloadSHA {
					shaHex = strings.Repeat("0", 64)
				}
			}
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"file_size":     []byte(strconv.Itoa(len(data))),
				"mtime":         []byte("1700000001"),
				"chunk":         data[off:end],
				"eof":           []byte(eof),
				"sha256":        []byte(shaHex),
			}
		case "delete":
			delete(files, target)
			return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "deleted_count": []byte("1")}
		case "mkdir":
			return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target)}
		case "rename":
			dst := string(args["new_path"])
			files[dst] = files[target]
			delete(files, target)
			return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(dst)}
		default:
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
	})

	// List
	lr, err := client.List(ListRequest{Path: "/sandbox", Page: 1, PageSize: 20, AllowedRoots: []string{"/sandbox"}})
	if err != nil || lr.Total != 1 || len(lr.Entries) != 1 || lr.Entries[0].Name != "text.txt" {
		t.Fatalf("List failed: %+v err=%v", lr, err)
	}

	// Byte-paged read
	r1, err := client.Read(ReadRequest{Path: "/sandbox/text.txt", Mode: "bytes", Offset: 0, Limit: 6})
	if err != nil || r1.ContentText != "line1\n" || r1.EOF || r1.NextOffset != 6 {
		t.Fatalf("Read page 1 failed: %+v err=%v", r1, err)
	}
	// Line-paged read
	rl, err := client.Read(ReadRequest{Path: "/sandbox/text.txt", Mode: "lines", StartLine: 2, Limit: 1})
	if err != nil || rl.ContentText != "line2\n" {
		t.Fatalf("Read lines failed: %+v err=%v", rl, err)
	}
	// Binary detection
	rb, err := client.Read(ReadRequest{Path: "/sandbox/bin.dat", Mode: "bytes"})
	if err != nil || !rb.IsBinary || rb.ContentHex != "0001feff7f" {
		t.Fatalf("Binary Read failed: %+v err=%v", rb, err)
	}

	// Write & MaxWriteBytes guard
	oversize := make([]byte, MaxWriteBytes+1)
	if _, err := client.Write(WriteRequest{Path: "/sandbox/big.txt", Content: oversize}); err == nil {
		t.Fatal("Write exceeding MaxWriteBytes should fail")
	}
	wr, err := client.Write(WriteRequest{Path: "/sandbox/new.txt", Content: []byte("hello"), Overwrite: true})
	if err != nil || wr.BytesWritten != 5 {
		t.Fatalf("Write failed: %+v err=%v", wr, err)
	}

	// Multi-chunk upload + empty upload + canceled upload
	payload := bytes.Repeat([]byte("chunk-data-"), 500)
	upRes, err := client.UploadReaderContext(context.Background(), "/sandbox/up.bin", bytes.NewReader(payload), int64(len(payload)), true, 1024, []string{"/sandbox"}, nil)
	if err != nil || upRes.Chunks < 5 || upRes.ReceivedBytes != int64(len(payload)) {
		t.Fatalf("UploadReaderContext failed: %+v err=%v", upRes, err)
	}
	if !bytes.Equal(files["/sandbox/up.bin"], payload) {
		t.Fatal("uploaded payload content mismatch")
	}
	emptyUp, err := client.UploadReaderContext(context.Background(), "/sandbox/empty.bin", bytes.NewReader(nil), 0, true, 1024, []string{"/sandbox"}, nil)
	if err != nil || emptyUp.ReceivedBytes != 0 || emptyUp.Chunks != 1 {
		t.Fatalf("empty upload failed: %+v err=%v", emptyUp, err)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.UploadReaderContext(canceledCtx, "/sandbox/cancel.bin", bytes.NewReader(payload), int64(len(payload)), true, 1024, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled upload err = %v, want context.Canceled", err)
	}

	// Multi-chunk download + SHA-256 verification
	dlDir := t.TempDir()
	dlDest := filepath.Join(dlDir, "down.bin")
	dlRes, err := client.DownloadToFileContext(context.Background(), "/sandbox/up.bin", dlDest, 1024, []string{"/sandbox"}, nil)
	if err != nil || dlRes.Chunks < 5 || dlRes.FileSize != int64(len(payload)) {
		t.Fatalf("DownloadToFileContext failed: %+v err=%v", dlRes, err)
	}
	gotDisk, err := os.ReadFile(dlDest)
	if err != nil || !bytes.Equal(gotDisk, payload) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(gotDisk))
	}

	// Checksum mismatch cleans up temporary .part.* file
	corruptDownloadSHA = true
	badDest := filepath.Join(dlDir, "bad_sha.bin")
	_, err = client.DownloadToFileContext(context.Background(), "/sandbox/up.bin", badDest, 1024, []string{"/sandbox"}, nil)
	corruptDownloadSHA = false
	var fsErr *Error
	if !errors.As(err, &fsErr) || fsErr.Code != "checksum_mismatch" {
		t.Fatalf("expected checksum_mismatch, got %v", err)
	}
	entries, _ := os.ReadDir(dlDir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".part.") || e.Name() == "bad_sha.bin" {
			t.Fatalf("temp/bad download artifact left behind: %s", e.Name())
		}
	}

	// Mid-stream download failure cleans up temporary .part.* file
	failDownloadChunk2 = true
	midDest := filepath.Join(dlDir, "mid_fail.bin")
	if _, err := client.DownloadToFileContext(context.Background(), "/sandbox/up.bin", midDest, 1024, []string{"/sandbox"}, nil); err == nil {
		t.Fatal("expected mid-stream download error")
	}
	failDownloadChunk2 = false
	entries, _ = os.ReadDir(dlDir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".part.") || e.Name() == "mid_fail.bin" {
			t.Fatalf("temp/partial download artifact left behind: %s", e.Name())
		}
	}

	// Mkdir, Rename, Delete
	if mk, err := client.Mkdir(MkdirRequest{Path: "/sandbox/dir1", CreateParents: true, AllowedRoots: []string{"/sandbox"}}); err != nil || mk.ResolvedPath != "/sandbox/dir1" {
		t.Fatalf("Mkdir failed: %+v err=%v", mk, err)
	}
	if rn, err := client.Rename(RenameRequest{Path: "/sandbox/new.txt", NewPath: "/sandbox/renamed.txt", AllowedRoots: []string{"/sandbox"}}); err != nil || rn.ResolvedPath != "/sandbox/renamed.txt" {
		t.Fatalf("Rename failed: %+v err=%v", rn, err)
	}
	if del, err := client.Delete(DeleteRequest{Path: "/sandbox/renamed.txt", AllowedRoots: []string{"/sandbox"}}); err != nil || del.DeletedCount != 1 {
		t.Fatalf("Delete failed: %+v err=%v", del, err)
	}
}

func TestFSClientPerChunkTimeoutAndMidRequestCancellation(t *testing.T) {
	psk := bytes.Repeat([]byte{0x66}, nnep.KeySize)
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	var blockCh chan struct{}
	var inFlightCh chan struct{}
	var chunkDelay time.Duration

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, reqKV, err := nnep.UnpackFrame(keys, false, raw, uint32(time.Now().Unix()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		args, err := nnep.DecodeKV(reqKV["args"])
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if blockCh != nil {
			select {
			case inFlightCh <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				return
			case <-blockCh:
			}
		}
		if chunkDelay > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(chunkDelay):
			}
		}
		resMap := map[string][]byte{
			"ok":            []byte("1"),
			"resolved_path": args["path"],
		}
		if string(args["is_last"]) == "1" {
			resMap["sha256"] = args["expected_sha256"]
		}
		resBytes, _ := nnep.EncodeKV(resMap)
		wire, _ := nnep.PackFrame(keys, true, map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"cache_mode":  []byte(nnep.CacheModeVMContext),
			"duration_ms": []byte("4"),
			"result":      resBytes,
		}, uint32(time.Now().Unix()), nil)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	defer ts.Close()

	// Bind a long-lived HTTPTransport with a large client timeout; per-call ctx controls cancellation and chunk timeout.
	tr, err := nnep.NewHTTPTransport(context.Background(), nnep.HTTPTransportOptions{
		Endpoint: ts.URL,
		Timeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewHTTPTransport: %v", err)
	}

	// 1. Multi-chunk upload whose total time (4 chunks * 70ms = 280ms) exceeds chunkTimeout (180ms),
	//    while each individual chunk completes well under 180ms -> must succeed.
	chunkDelay = 70 * time.Millisecond
	client := NewClientWithTimeout(nnep.NewPluginClient(keys, tr), []byte("fs-plugin"), "", 180*time.Millisecond)
	payload := bytes.Repeat([]byte("a"), 4096)
	up, err := client.UploadReaderContext(context.Background(), "/sandbox/large.bin", bytes.NewReader(payload), int64(len(payload)), true, 1024, nil, nil)
	if err != nil {
		t.Fatalf("multi-chunk upload with per-chunk timeout failed: %v", err)
	}
	if up.Chunks != 4 || up.ReceivedBytes != 4096 {
		t.Fatalf("upload result = %+v, want 4 chunks / 4096 bytes", up)
	}
	chunkDelay = 0

	// 2. Canceling caller ctx aborts an in-flight remote HTTP request immediately instead of waiting for timeout.
	blockCh = make(chan struct{})
	inFlightCh = make(chan struct{}, 1)
	defer close(blockCh)

	cancelCtx, cancel := context.WithCancel(context.Background())
	start := time.Now()
	go func() {
		<-inFlightCh
		cancel()
	}()
	_, err = client.ListContext(cancelCtx, ListRequest{Path: "/sandbox"})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected canceled ListContext to fail")
	}
	if !errors.Is(err, context.Canceled) {
		var te *nnep.TransportError
		if !errors.As(err, &te) || !errors.Is(te.Cause, context.Canceled) {
			t.Fatalf("expected context.Canceled error, got %T: %v", err, err)
		}
	}
	if elapsed > time.Second {
		t.Fatalf("in-flight cancellation took %v, expected immediate abort", elapsed)
	}
}
