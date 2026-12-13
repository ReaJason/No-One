package fsmanager

import (
	"bytes"
	"context"
	"crypto/md5"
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
	// Binary detection & hex preview cap: default caps at 256 bytes (for MCP), explicit MaxBinaryHexBytes exposes full chunk
	rb, err := client.Read(ReadRequest{Path: "/sandbox/bin.dat", Mode: "bytes"})
	if err != nil || !rb.IsBinary || rb.ContentHex != "0001feff7f" {
		t.Fatalf("Binary Read failed: %+v err=%v", rb, err)
	}
	largeBin := bytes.Repeat([]byte{0x00, 0x41, 0x42, 0x43}, 256) // 1024 bytes
	files["/sandbox/large.bin"] = largeBin
	rbDefault, err := client.Read(ReadRequest{Path: "/sandbox/large.bin", Mode: "bytes", Limit: 1024})
	if err != nil || !rbDefault.IsBinary || len(rbDefault.ContentHex) != DefaultBinaryHexPreviewBytes*2 {
		t.Fatalf("Default binary read hex len = %d, want %d (err=%v)", len(rbDefault.ContentHex), DefaultBinaryHexPreviewBytes*2, err)
	}
	rbFull, err := client.Read(ReadRequest{Path: "/sandbox/large.bin", Mode: "bytes", Limit: 1024, MaxBinaryHexBytes: MaxReadBytes})
	if err != nil || !rbFull.IsBinary || len(rbFull.ContentHex) != len(largeBin)*2 {
		t.Fatalf("Full binary read hex len = %d, want %d (err=%v)", len(rbFull.ContentHex), len(largeBin)*2, err)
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

func TestFSClientTransferOptionsMD5AndDisabledChecksum(t *testing.T) {
	files := map[string][]byte{}
	uploadBufs := map[string]*bytes.Buffer{}
	abortedIDs := map[string]bool{}
	var lastUploadAlgo string
	var lastDownloadWithSha string
	var lastDownloadWithMd5 string
	corruptMD5 := false

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		action := string(args["action"])
		target := string(args["path"])
		switch action {
		case "upload":
			uid := string(args["upload_id"])
			if string(args["abort"]) == "1" {
				delete(uploadBufs, uid)
				abortedIDs[uid] = true
				return map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
			}
			buf, exists := uploadBufs[uid]
			if !exists {
				buf = &bytes.Buffer{}
				uploadBufs[uid] = buf
			}
			buf.Write(args["chunk"])
			if string(args["is_last"]) != "1" {
				return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target)}
			}
			algo := string(args["checksum_algo"])
			lastUploadAlgo = algo
			data := append([]byte(nil), buf.Bytes()...)
			delete(uploadBufs, uid)
			switch algo {
			case "none":
				files[target] = data
				return map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"checksum_algo": []byte("none"),
				}
			case "md5":
				sum := md5.Sum(data)
				got := hex.EncodeToString(sum[:])
				if want := string(args["expected_md5"]); want != "" && want != got {
					return map[string][]byte{"ok": []byte("0"), "error_code": []byte("checksum_mismatch")}
				}
				files[target] = data
				return map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"checksum_algo": []byte("md5"),
					"md5":           []byte(got),
					"checksum":      []byte(got),
				}
			default:
				sum := sha256.Sum256(data)
				got := hex.EncodeToString(sum[:])
				if want := string(args["expected_sha256"]); want != "" && want != got {
					return map[string][]byte{"ok": []byte("0"), "error_code": []byte("checksum_mismatch")}
				}
				files[target] = data
				return map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"checksum_algo": []byte("sha256"),
					"sha256":        []byte(got),
					"checksum":      []byte(got),
				}
			}
		case "download":
			data, ok := files[target]
			if !ok {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			}
			off, _ := strconv.Atoi(string(args["offset"]))
			cs, _ := strconv.Atoi(string(args["chunk_size"]))
			end := off + cs
			if end > len(data) {
				end = len(data)
			}
			eof := "0"
			resp := map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"file_size":     []byte(strconv.Itoa(len(data))),
				"mtime":         []byte("1700000001"),
				"chunk":         data[off:end],
			}
			if end >= len(data) {
				eof = "1"
				lastDownloadWithSha = string(args["with_sha256"])
				lastDownloadWithMd5 = string(args["with_md5"])
				if lastDownloadWithSha == "1" {
					sum := sha256.Sum256(data)
					resp["sha256"] = []byte(hex.EncodeToString(sum[:]))
				}
				if lastDownloadWithMd5 == "1" {
					sum := md5.Sum(data)
					got := hex.EncodeToString(sum[:])
					if corruptMD5 {
						got = strings.Repeat("f", 32)
					}
					resp["md5"] = []byte(got)
				}
			}
			resp["eof"] = []byte(eof)
			return resp
		default:
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
	})

	payload := bytes.Repeat([]byte("md5-chunk-test-"), 300) // 4500 bytes
	wantMD5Sum := md5.Sum(payload)
	wantMD5 := hex.EncodeToString(wantMD5Sum[:])

	// 1. Validation rejects out-of-range chunk size & unsupported checksum
	if _, err := client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/bad.bin", bytes.NewReader(payload), int64(len(payload)), true, TransferOptions{ChunkSize: 512, ChecksumAlgorithm: ChecksumMD5}, nil, nil); err == nil {
		t.Fatal("expected error for chunk_size < MinChunkSize")
	}
	if _, err := client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/bad.bin", bytes.NewReader(payload), int64(len(payload)), true, TransferOptions{ChunkSize: 2048, ChecksumAlgorithm: "crc32"}, nil, nil); err == nil {
		t.Fatal("expected error for unsupported checksum algorithm")
	}

	// 2. Upload with MD5 + 1500B chunks -> 3 chunks, verified MD5
	var progressUpdates []TransferProgress
	upMD5, err := client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/md5.bin", bytes.NewReader(payload), int64(len(payload)), true, TransferOptions{
		ChunkSize:         1500,
		ChecksumAlgorithm: ChecksumMD5,
	}, []string{"/sandbox"}, func(p TransferProgress) {
		progressUpdates = append(progressUpdates, p)
	})
	if err != nil {
		t.Fatalf("MD5 upload failed: %v", err)
	}
	if upMD5.Chunks != 3 || upMD5.ChecksumAlgorithm != ChecksumMD5 || !upMD5.ChecksumVerified || upMD5.MD5 != wantMD5 || upMD5.Checksum != wantMD5 || lastUploadAlgo != "md5" {
		t.Fatalf("MD5 upload response mismatch: %+v lastAlgo=%q", upMD5, lastUploadAlgo)
	}
	if len(progressUpdates) != 3 || progressUpdates[2].CompletedChunks != 3 || progressUpdates[2].TotalChunks != 3 {
		t.Fatalf("unexpected progress updates: %+v", progressUpdates)
	}

	// 3. Upload with ChecksumNone skips hashing
	upNone, err := client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/none.bin", bytes.NewReader(payload), int64(len(payload)), true, TransferOptions{
		ChunkSize:         2048,
		ChecksumAlgorithm: ChecksumNone,
	}, []string{"/sandbox"}, nil)
	if err != nil {
		t.Fatalf("ChecksumNone upload failed: %v", err)
	}
	if upNone.Chunks != 3 || upNone.ChecksumAlgorithm != ChecksumNone || upNone.ChecksumVerified || upNone.Checksum != "" || lastUploadAlgo != "none" {
		t.Fatalf("ChecksumNone upload response mismatch: %+v lastAlgo=%q", upNone, lastUploadAlgo)
	}

	// 4. Download with MD5 + 1500B chunks -> verified MD5
	dlDir := t.TempDir()
	dlMD5, err := client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/md5.bin", filepath.Join(dlDir, "md5.bin"), TransferOptions{
		ChunkSize:         1500,
		ChecksumAlgorithm: ChecksumMD5,
	}, []string{"/sandbox"}, nil)
	if err != nil {
		t.Fatalf("MD5 download failed: %v", err)
	}
	if dlMD5.Chunks != 3 || dlMD5.ChecksumAlgorithm != ChecksumMD5 || !dlMD5.ChecksumVerified || dlMD5.MD5 != wantMD5 || lastDownloadWithMd5 != "1" || lastDownloadWithSha != "" {
		t.Fatalf("MD5 download mismatch: %+v withMd5=%q withSha=%q", dlMD5, lastDownloadWithMd5, lastDownloadWithSha)
	}

	// 5. Download with corrupted MD5 fails with checksum_mismatch and cleans .part file
	corruptMD5 = true
	_, err = client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/md5.bin", filepath.Join(dlDir, "bad_md5.bin"), TransferOptions{
		ChunkSize:         1500,
		ChecksumAlgorithm: ChecksumMD5,
	}, []string{"/sandbox"}, nil)
	corruptMD5 = false
	var fsErr *Error
	if !errors.As(err, &fsErr) || fsErr.Code != "checksum_mismatch" {
		t.Fatalf("expected checksum_mismatch on corrupt MD5, got %v", err)
	}

	// 6. Download with ChecksumNone sends neither with_sha256 nor with_md5
	dlNone, err := client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/md5.bin", filepath.Join(dlDir, "none.bin"), TransferOptions{
		ChunkSize:         2048,
		ChecksumAlgorithm: ChecksumNone,
	}, []string{"/sandbox"}, nil)
	if err != nil {
		t.Fatalf("ChecksumNone download failed: %v", err)
	}
	if dlNone.ChecksumAlgorithm != ChecksumNone || dlNone.ChecksumVerified || dlNone.Checksum != "" || lastDownloadWithSha != "" || lastDownloadWithMd5 != "" {
		t.Fatalf("ChecksumNone download mismatch: %+v withSha=%q withMd5=%q", dlNone, lastDownloadWithSha, lastDownloadWithMd5)
	}

	// 7. AbortUploadContext cleans remote staging upload session
	if err := client.AbortUploadContext(context.Background(), "up_abort_123", []string{"/sandbox"}); err != nil {
		t.Fatalf("AbortUploadContext: %v", err)
	}
	if !abortedIDs["up_abort_123"] {
		t.Fatalf("expected abort to reach plugin for up_abort_123")
	}

	// 8. ParseChecksumAlgorithm combinations
	falseVal := false
	trueVal := true
	if a, err := ParseChecksumAlgorithm("md5", nil); err != nil || a != ChecksumMD5 {
		t.Fatalf("ParseChecksumAlgorithm(md5, nil) = %q, %v", a, err)
	}
	if a, err := ParseChecksumAlgorithm("sha256", &falseVal); err != nil || a != ChecksumNone {
		t.Fatalf("ParseChecksumAlgorithm(sha256, false) = %q, %v", a, err)
	}
	if _, err := ParseChecksumAlgorithm("none", &trueVal); err == nil {
		t.Fatal("expected error when verify=true and algorithm=none")
	}
}

func TestFSClientWindowsCaseRootsAndLocalDriveRelativeGuard(t *testing.T) {
	if err := CheckAllowedRoots(`C:\SRV\APP\Sub\Report.txt`, []string{`c:\srv\app`}); err != nil {
		t.Fatalf("Windows case-insensitive AllowedRoots unexpectedly rejected: %v", err)
	}
	if err := CheckAllowedRoots(`D:\srv\app\Report.txt`, []string{`C:\srv\app`}); err == nil {
		t.Fatal("different Windows drive must be rejected")
	}

	base := t.TempDir()
	for _, bad := range []string{"C:relative.txt", "c:sub/file.txt", `D:..\escape.txt`} {
		if _, err := EnsureWithinLocalDir(base, bad); err == nil {
			t.Fatalf("EnsureWithinLocalDir(%q) unexpectedly accepted drive-relative path", bad)
		}
	}
	if got := RemoteBaseName(`C:\inetpub\wwwroot\web.config`); got != "web.config" {
		t.Fatalf("RemoteBaseName windows = %q, want web.config", got)
	}
	if got := RemoteBaseName(`C:\`); got != "download.bin" {
		t.Fatalf("RemoteBaseName drive root = %q, want download.bin", got)
	}
}

func TestFSClientPostExecutionResolvedPathGuardAndMetadataValidation(t *testing.T) {
	mode := "escape"
	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		action := string(args["action"])
		switch action {
		case "list":
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte("/etc/secret"),
				"parent_path":   []byte("/etc"),
				"total":         []byte("0"),
				"page":          []byte("1"),
				"page_size":     []byte("20"),
				"has_more":      []byte("0"),
				"entries":       []byte("[]"),
			}
		case "read":
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte("/etc/passwd"),
				"file_size":     []byte("4"),
				"offset":        []byte("0"),
				"next_offset":   []byte("4"),
				"eof":           []byte("1"),
				"is_binary":     []byte("0"),
				"encoding":      []byte("utf-8"),
				"content":       []byte("root"),
			}
		case "upload":
			if string(args["abort"]) == "1" {
				return map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
			}
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte("/etc/cron.d/pwn"),
				"sha256":        args["expected_sha256"],
			}
		case "download":
			if mode == "bad_size" {
				return map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte("/sandbox/file.bin"),
					"file_size":     []byte("not-a-number"),
					"mtime":         []byte("1700000000"),
					"chunk":         []byte("abc"),
					"eof":           []byte("1"),
				}
			}
			if mode == "bad_mtime" {
				return map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte("/sandbox/file.bin"),
					"file_size":     []byte("3"),
					"mtime":         []byte("nan"),
					"chunk":         []byte("abc"),
					"eof":           []byte("1"),
				}
			}
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte("/etc/shadow"),
				"file_size":     []byte("4"),
				"mtime":         []byte("1700000000"),
				"chunk":         []byte("data"),
				"eof":           []byte("1"),
			}
		case "hash":
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte("/etc/shadow"),
				"sha256":        []byte(strings.Repeat("a", 64)),
			}
		default:
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
	})

	roots := []string{"/sandbox"}
	expectDenied := func(name string, err error) {
		t.Helper()
		var fe *Error
		if !errors.As(err, &fe) || fe.Code != "permission_denied" {
			t.Fatalf("%s error = %v, want permission_denied", name, err)
		}
	}

	_, err := client.List(ListRequest{Path: "/sandbox/link", AllowedRoots: roots})
	expectDenied("List", err)

	_, err = client.Read(ReadRequest{Path: "/sandbox/link", AllowedRoots: roots})
	expectDenied("Read", err)

	_, err = client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/link", bytes.NewReader([]byte("abc")), 3, true, TransferOptions{ChunkSize: 1024, ChecksumAlgorithm: ChecksumNone}, roots, nil)
	expectDenied("Upload", err)

	_, err = client.HashFileContext(context.Background(), "/sandbox/link", ChecksumSHA256, roots)
	expectDenied("Hash", err)

	dlDir := t.TempDir()
	dlDest := filepath.Join(dlDir, "escaped.bin")
	_, err = client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/link", dlDest, TransferOptions{ChunkSize: 1024, ChecksumAlgorithm: ChecksumNone}, roots, nil)
	expectDenied("Download", err)
	if entries, _ := os.ReadDir(dlDir); len(entries) != 0 {
		t.Fatalf("download permission_denied left artifacts behind: %+v", entries)
	}

	mode = "bad_size"
	_, err = client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/file.bin", filepath.Join(dlDir, "bad_size.bin"), TransferOptions{ChunkSize: 1024, ChecksumAlgorithm: ChecksumNone}, roots, nil)
	var fe *Error
	if !errors.As(err, &fe) || fe.Code != "io_error" {
		t.Fatalf("invalid file_size error = %v, want io_error", err)
	}

	mode = "bad_mtime"
	_, err = client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/file.bin", filepath.Join(dlDir, "bad_mtime.bin"), TransferOptions{ChunkSize: 1024, ChecksumAlgorithm: ChecksumNone}, roots, nil)
	if !errors.As(err, &fe) || fe.Code != "io_error" {
		t.Fatalf("invalid mtime error = %v, want io_error", err)
	}
}

func TestFSClientOverwritePropagationAutoAbortAndLargeTwoPhaseTransfer(t *testing.T) {
	origThreshold := largeTransferSeparateHashThreshold
	largeTransferSeparateHashThreshold = 2048
	t.Cleanup(func() {
		largeTransferSeparateHashThreshold = origThreshold
	})

	files := map[string][]byte{
		"/sandbox/existing.bin": []byte("old"),
	}
	uploadBufs := map[string]*bytes.Buffer{}
	abortedIDs := []string{}
	var seenOverwriteFlags []string
	var uploadFrames []struct {
		offset int
		size   int
		isLast string
	}
	var downloadWithShaFlags []string
	var hashCalls int
	failChunk2 := false
	disableHashAction := false

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		action := string(args["action"])
		target := string(args["path"])
		switch action {
		case "upload":
			uid := string(args["upload_id"])
			if string(args["abort"]) == "1" {
				delete(uploadBufs, uid)
				abortedIDs = append(abortedIDs, uid)
				return map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
			}
			ov := string(args["overwrite"])
			seenOverwriteFlags = append(seenOverwriteFlags, ov)
			off, _ := strconv.Atoi(string(args["offset"]))
			if ov == "0" {
				if _, exists := files[target]; exists {
					return map[string][]byte{"ok": []byte("0"), "error_code": []byte("already_exists"), "error_message": []byte("target exists")}
				}
			}
			if failChunk2 && off > 0 {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("disk full")}
			}
			uploadFrames = append(uploadFrames, struct {
				offset int
				size   int
				isLast string
			}{offset: off, size: len(args["chunk"]), isLast: string(args["is_last"])})
			buf, ok := uploadBufs[uid]
			if !ok {
				buf = &bytes.Buffer{}
				uploadBufs[uid] = buf
			}
			buf.Write(args["chunk"])
			if string(args["is_last"]) != "1" {
				return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target)}
			}
			data := append([]byte(nil), buf.Bytes()...)
			delete(uploadBufs, uid)
			sum := sha256.Sum256(data)
			got := hex.EncodeToString(sum[:])
			if want := string(args["expected_sha256"]); want != "" && want != got {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("checksum_mismatch")}
			}
			files[target] = data
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"checksum_algo": []byte("sha256"),
				"sha256":        []byte(got),
				"checksum":      []byte(got),
			}
		case "download":
			data, ok := files[target]
			if !ok {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			}
			off, _ := strconv.Atoi(string(args["offset"]))
			cs, _ := strconv.Atoi(string(args["chunk_size"]))
			if off > len(data) {
				off = len(data)
			}
			end := off + cs
			if end > len(data) {
				end = len(data)
			}
			eof := "0"
			if end >= len(data) {
				eof = "1"
			}
			downloadWithShaFlags = append(downloadWithShaFlags, string(args["with_sha256"]))
			resp := map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"file_size":     []byte(strconv.Itoa(len(data))),
				"mtime":         []byte("1700000010"),
				"chunk":         data[off:end],
				"eof":           []byte(eof),
			}
			if eof == "1" && string(args["with_sha256"]) == "1" {
				sum := sha256.Sum256(data)
				resp["sha256"] = []byte(hex.EncodeToString(sum[:]))
			}
			return resp
		case "hash":
			hashCalls++
			if disableHashAction {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action"), "error_message": []byte("unsupported action")}
			}
			data, ok := files[target]
			if !ok {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			}
			sum := sha256.Sum256(data)
			got := hex.EncodeToString(sum[:])
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"file_size":     []byte(strconv.Itoa(len(data))),
				"mtime":         []byte("1700000010"),
				"checksum_algo": []byte("sha256"),
				"sha256":        []byte(got),
				"checksum":      []byte(got),
			}
		default:
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
	})

	// 1. Overwrite=false propagates overwrite=0 and rejects existing remote file
	noOverwrite := false
	_, err := client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/existing.bin", bytes.NewReader([]byte("new")), 3, true, TransferOptions{
		ChunkSize:         1024,
		ChecksumAlgorithm: ChecksumSHA256,
		Overwrite:         &noOverwrite,
	}, []string{"/sandbox"}, nil)
	var fe *Error
	if !errors.As(err, &fe) || fe.Code != "already_exists" {
		t.Fatalf("overwrite=false error = %v, want already_exists", err)
	}
	if len(seenOverwriteFlags) == 0 || seenOverwriteFlags[0] != "0" {
		t.Fatalf("expected overwrite=0 in upload frame, got %+v", seenOverwriteFlags)
	}

	// 2. Mid-upload failure triggers automatic best-effort abort=1 unless DisableAutoAbort is set
	failChunk2 = true
	abortedIDs = nil
	_, err = client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/abort_me.bin", bytes.NewReader(bytes.Repeat([]byte("x"), 2500)), 2500, true, TransferOptions{
		ChunkSize:         1024,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err == nil || len(abortedIDs) != 1 {
		t.Fatalf("expected auto abort on chunk 2 error, err=%v aborted=%+v", err, abortedIDs)
	}
	abortedIDs = nil
	_, err = client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/no_abort.bin", bytes.NewReader(bytes.Repeat([]byte("x"), 2500)), 2500, true, TransferOptions{
		ChunkSize:         1024,
		ChecksumAlgorithm: ChecksumSHA256,
		DisableAutoAbort:  true,
	}, []string{"/sandbox"}, nil)
	if err == nil || len(abortedIDs) != 0 {
		t.Fatalf("expected DisableAutoAbort to skip auto abort, err=%v aborted=%+v", err, abortedIDs)
	}
	failChunk2 = false

	// 3. Large upload (> threshold) splits last data chunk and final commit/hash frame
	largePayload := bytes.Repeat([]byte("ABCD"), 1024) // 4096 bytes > 2048 threshold
	uploadFrames = nil
	upRes, err := client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/large_two_phase.bin", bytes.NewReader(largePayload), int64(len(largePayload)), true, TransferOptions{
		ChunkSize:         1024,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil || !upRes.ChecksumVerified || upRes.ReceivedBytes != 4096 {
		t.Fatalf("large two-phase upload failed: %+v err=%v", upRes, err)
	}
	if len(uploadFrames) != 5 {
		t.Fatalf("expected 4 data frames + 1 finalize frame, got %d: %+v", len(uploadFrames), uploadFrames)
	}
	if uploadFrames[3].size != 1024 || uploadFrames[3].isLast != "0" || uploadFrames[4].size != 0 || uploadFrames[4].isLast != "1" || uploadFrames[4].offset != 4096 {
		t.Fatalf("unexpected two-phase upload frames: %+v", uploadFrames)
	}

	// 4. Large download (> threshold) omits inline checksum on chunks and invokes separate action=hash
	dlDir := t.TempDir()
	downloadWithShaFlags = nil
	hashCalls = 0
	dlRes, err := client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/large_two_phase.bin", filepath.Join(dlDir, "dl_hash.bin"), TransferOptions{
		ChunkSize:         1024,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil || !dlRes.ChecksumVerified || hashCalls != 1 {
		t.Fatalf("large hash download failed: %+v hashCalls=%d err=%v", dlRes, hashCalls, err)
	}
	if len(downloadWithShaFlags) != 4 {
		t.Fatalf("expected 4 download chunks, got %d: %+v", len(downloadWithShaFlags), downloadWithShaFlags)
	}
	// Chunk 0 discovers file_size (> threshold); subsequent chunks including EOF omit inline with_sha256.
	for i := 1; i < len(downloadWithShaFlags); i++ {
		if downloadWithShaFlags[i] != "" {
			t.Fatalf("expected chunk %d to skip inline with_sha256, got %q", i, downloadWithShaFlags[i])
		}
	}

	// 5. Legacy plugin returning invalid_action for hash falls back to tail download checksum query
	disableHashAction = true
	downloadWithShaFlags = nil
	hashCalls = 0
	dlFallback, err := client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/large_two_phase.bin", filepath.Join(dlDir, "dl_fallback.bin"), TransferOptions{
		ChunkSize:         1024,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil || !dlFallback.ChecksumVerified || hashCalls != 1 {
		t.Fatalf("legacy fallback hash download failed: %+v hashCalls=%d err=%v", dlFallback, hashCalls, err)
	}
	if len(downloadWithShaFlags) != 5 || downloadWithShaFlags[4] != "1" {
		t.Fatalf("expected 4 data chunks + 1 fallback checksum query, got %+v", downloadWithShaFlags)
	}
}
