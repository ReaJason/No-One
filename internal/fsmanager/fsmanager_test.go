package fsmanager

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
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
		if boundary, ok := errors.AsType[*Error](err); !ok || boundary.Code != "permission_denied" {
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

	// Windows drive letter case normalization, drive-relative rejection, and prefix collision guard
	if err := CheckAllowedRoots(`c:\srv\app\sub\file.txt`, []string{`C:\srv\app`}); err != nil {
		t.Fatalf("Windows lowercase drive unexpectedly rejected: %v", err)
	}
	if err := CheckAllowedRoots(`C:\srv\app2\file.txt`, []string{`C:\srv\app`}); err == nil {
		t.Fatal("Windows prefix collision unexpectedly allowed")
	}
	for _, driveRel := range []string{`C:srv\app\file.txt`, `c:../secret`, `C:`} {
		if err := CheckAllowedRoots(driveRel, []string{`C:\srv\app`, `C:\`}); err == nil {
			t.Fatalf("Windows drive-relative path %q must be rejected", driveRel)
		}
	}
	if err := CheckAllowedRoots(`\\Server\Share\app\file.txt`, []string{`\\server\share\app`}); err != nil {
		t.Fatalf("Windows UNC path unexpectedly rejected: %v", err)
	}
	if err := CheckAllowedRoots(`\\server\share\app\..\..\extra\file.txt`, []string{`\\server\share`}); err == nil {
		t.Fatal("Windows UNC cross-share traversal must be rejected")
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
	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x55}, 32), func(_ context.Context, request map[string]any) map[string]any {
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		legacyArgs := make(map[string][]byte, len(args))
		for key, value := range args {
			if list, isList := value.([]any); isList {
				var parts []string
				for _, item := range list {
					parts = append(parts, ntlv.ScalarString(item))
				}
				legacyArgs[key] = []byte(strings.Join(parts, "\n"))
			} else {
				legacyArgs[key] = []byte(ntlv.ScalarString(value))
			}
		}
		legacyResult := handler(legacyArgs)
		data := make(map[string]any, len(legacyResult))
		for key, value := range legacyResult {
			data[key] = value
		}
		return map[string]any{"status": "ok", "runtime": "node", "data": data, "duration_ms": int64(4), "cache_hit": true}
	})
	return NewClient(sess, []byte("fs-plugin-bytes"), "")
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
			end := min(off+cs, len(data))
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
	if fsErr, ok := errors.AsType[*Error](err); !ok || fsErr.Code != "checksum_mismatch" {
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
	var blockCh chan struct{}
	var inFlightCh chan struct{}
	var chunkDelay time.Duration

	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x66}, 32), func(ctx context.Context, request map[string]any) map[string]any {
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		if blockCh != nil {
			select {
			case inFlightCh <- struct{}{}:
			default:
			}
			select {
			case <-ctx.Done():
				return nil
			case <-blockCh:
			}
		}
		if chunkDelay > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(chunkDelay):
			}
		}
		data := map[string]any{
			"ok":            true,
			"resolved_path": args["path"],
		}
		if ntlv.ScalarString(args["is_last"]) == "1" {
			data["sha256"] = args["expected_sha256"]
		}
		return map[string]any{
			"status": "ok", "runtime": "node", "cache_mode": "vm_context",
			"duration_ms": int64(4), "data": data,
		}
	})

	chunkDelay = 20 * time.Millisecond
	client := NewClientWithTimeout(sess, []byte("fs-plugin"), "", 60*time.Millisecond)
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
		if te, ok := errors.AsType[*carrier.TransportError](err); !ok || !errors.Is(te.Err, context.Canceled) {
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
			end := min(off+cs, len(data))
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
	if fsErr, ok := errors.AsType[*Error](err); !ok || fsErr.Code != "checksum_mismatch" {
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
		if fe, ok := errors.AsType[*Error](err); !ok || fe.Code != "permission_denied" {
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
	if fe, ok := errors.AsType[*Error](err); !ok || fe.Code != "io_error" {
		t.Fatalf("invalid file_size error = %v, want io_error", err)
	}

	mode = "bad_mtime"
	_, err = client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/file.bin", filepath.Join(dlDir, "bad_mtime.bin"), TransferOptions{ChunkSize: 1024, ChecksumAlgorithm: ChecksumNone}, roots, nil)
	if fe, ok := errors.AsType[*Error](err); !ok || fe.Code != "io_error" {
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
			end := min(off+cs, len(data))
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
	if fe, ok := errors.AsType[*Error](err); !ok || fe.Code != "already_exists" {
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

func TestOneMiBChunkTransferClampsFrameAndDowngradesDownload(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 80*1024) // 1.25 MiB
	var stored []byte
	var maxUploadChunkSeen int
	var downloadChunkSizes []int

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		action := string(args["action"])
		switch action {
		case "upload":
			chunk := args["chunk"]
			if len(chunk) > maxUploadChunkSeen {
				maxUploadChunkSeen = len(chunk)
			}
			stored = append(stored, chunk...)
			out := map[string][]byte{
				"ok":             []byte("1"),
				"resolved_path":  []byte("/sandbox/big.bin"),
				"received_bytes": []byte(strconv.Itoa(len(stored))),
			}
			if string(args["is_last"]) == "1" {
				sum := sha256.Sum256(stored)
				out["sha256"] = []byte(hex.EncodeToString(sum[:]))
			}
			return out
		case "download":
			cs, _ := strconv.Atoi(string(args["chunk_size"]))
			downloadChunkSizes = append(downloadChunkSizes, cs)
			// Simulate legacy double-encoded endpoint rejecting chunks > 512 KiB.
			if cs > 512*1024 {
				return map[string][]byte{
					"ok":            []byte("0"),
					"error_code":    []byte("payload_too_large"),
					"error_message": []byte("response exceeds 1 MiB frame limit"),
				}
			}
			off, _ := strconv.Atoi(string(args["offset"]))
			end := min(off+cs, len(stored))
			chunk := stored[off:end]
			eof := end >= len(stored)
			out := map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte("/sandbox/big.bin"),
				"file_size":     []byte(strconv.Itoa(len(stored))),
				"mtime":         []byte("1700000000"),
				"offset":        []byte(strconv.Itoa(off)),
				"next_offset":   []byte(strconv.Itoa(end)),
				"eof":           []byte("0"),
				"chunk":         chunk,
			}
			if eof {
				out["eof"] = []byte("1")
				sum := sha256.Sum256(stored)
				out["sha256"] = []byte(hex.EncodeToString(sum[:]))
			}
			return out
		}
		return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
	})

	// 1. 1 MiB upload must clamp chunk size below NNEP/3.0 1 MiB frame payload limit and succeed.
	upRes, err := client.UploadReaderWithOptionsContext(context.Background(), "/sandbox/big.bin", bytes.NewReader(data), int64(len(data)), true, TransferOptions{
		ChunkSize:         MaxChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil || !upRes.ChecksumVerified || !bytes.Equal(stored, data) {
		t.Fatalf("1 MiB chunk upload failed: res=%+v err=%v", upRes, err)
	}
	if maxUploadChunkSeen >= MaxChunkSize {
		t.Fatalf("expected upload chunk size clamped below 1 MiB frame ceiling, saw %d", maxUploadChunkSeen)
	}

	// 2. 1 MiB download clamps below 1 MiB and automatically downgrades to 256 KiB on payload_too_large.
	dlDest := filepath.Join(t.TempDir(), "big.bin")
	dlRes, err := client.DownloadToFileWithOptionsContext(context.Background(), "/sandbox/big.bin", dlDest, TransferOptions{
		ChunkSize:         MaxChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil || !dlRes.ChecksumVerified {
		t.Fatalf("1 MiB chunk download failed: res=%+v err=%v", dlRes, err)
	}
	got, err := os.ReadFile(dlDest)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("downloaded payload mismatch: len=%d err=%v", len(got), err)
	}
	if len(downloadChunkSizes) < 2 || downloadChunkSizes[0] >= MaxChunkSize || downloadChunkSizes[1] != DefaultChunkSize {
		t.Fatalf("unexpected download chunk progression: %+v", downloadChunkSizes)
	}
}

type testDuplexServerTransport struct {
	upCh       chan []byte
	w          io.Writer
	flusher    http.Flusher
	rawBinary  bool
	codec      *envelope.SessionCodec
	pending    []byte
	done       chan struct{}
	closeOnce  sync.Once
	mu         sync.Mutex
	closed     bool
	reorderMu  sync.Mutex
	nextSeq    uint64
	reorderBuf map[uint64][]byte
}

func (s *testDuplexServerTransport) pushBatch(batchSeq uint64, raw []byte) error {
	if len(raw) > 0 && len(raw) < envelope.SessionMinFrameSize {
		return io.ErrUnexpectedEOF
	}
	s.reorderMu.Lock()
	defer s.reorderMu.Unlock()
	if batchSeq < s.nextSeq {
		return nil
	}
	if batchSeq >= s.nextSeq+24 {
		return errors.New("reorder overflow")
	}
	if s.reorderBuf == nil {
		s.reorderBuf = make(map[uint64][]byte)
	}
	s.reorderBuf[batchSeq] = append([]byte(nil), raw...)
	for {
		ready, ok := s.reorderBuf[s.nextSeq]
		if !ok {
			break
		}
		delete(s.reorderBuf, s.nextSeq)
		s.nextSeq++
		if len(ready) == 0 {
			continue
		}
		select {
		case s.upCh <- ready:
		case <-s.done:
			return nil
		}
	}
	return nil
}

func (s *testDuplexServerTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	for {
		if len(s.pending) >= envelope.SessionHeaderSize {
			hdr, err := s.codec.PeekRecvHeader(s.pending[:envelope.SessionHeaderSize])
			if err != nil {
				return nil, err
			}
			fl := envelope.SessionMinFrameSize + int(hdr.PayloadLen)
			if len(s.pending) >= fl {
				frame := append([]byte(nil), s.pending[:fl]...)
				s.pending = s.pending[fl:]
				return frame, nil
			}
		}
		select {
		case batch := <-s.upCh:
			s.pending = append(s.pending, batch...)
		case <-s.done:
			return nil, io.EOF
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *testDuplexServerTransport) WriteFrame(_ context.Context, wire []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	if s.rawBinary {
		if _, err := s.w.Write(wire); err != nil {
			return err
		}
	} else {
		if _, err := io.WriteString(s.w, "data: "+base64.RawURLEncoding.EncodeToString(wire)+"\n\n"); err != nil {
			return err
		}
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return nil
}

func (s *testDuplexServerTransport) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.closeOnce.Do(func() { close(s.done) })
	return nil
}

func serveTestDuplexHTTP(
	w http.ResponseWriter,
	r *http.Request,
	keys envelope.DerivedKeys,
	epID [envelope.EndpointIDSize]byte,
	channels *sync.Map,
	handleUnary func(req map[string]any, viaStream bool) map[string]any,
	handleStream func(ms *mux.Session, s *mux.Stream, closeDown func()),
) {
	raw, readErr := io.ReadAll(io.LimitReader(r.Body, envelope.MinFrameSize+envelope.MaxFramePayloadBytes+1))
	if readErr != nil || len(raw) > envelope.MinFrameSize+envelope.MaxFramePayloadBytes {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if chID, batchSeq, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, raw); upErr == nil {
		channelID := hex.EncodeToString(chID[:])
		value, ok := channels.Load(channelID)
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		srvTr, ok := value.(*testDuplexServerTransport)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if batchSeq == ^uint64(0) {
			_ = srvTr.Close()
			channels.Delete(channelID)
			w.WriteHeader(http.StatusOK)
			return
		}
		if err := srvTr.pushBatch(batchSeq, raw[envelope.DuplexUplinkHeaderSize:]); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	hdr, plain, unpackErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
	if unpackErr != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	control, decodeErr := ntlv.DecodeMap(plain)
	if decodeErr == nil && hdr.Mode == envelope.ModeUnaryRPC && hdr.Flags == envelope.FlagDuplex {
		op, _ := ntlv.GetString(control, "op")
		channelID, channelOK := ntlv.GetString(control, "channel")
		if op == "duplex_open" && channelOK && len(channelID) == 32 {
			clientSaltBytes, ok := ntlv.GetBytes(control, "client_salt")
			if !ok || len(clientSaltBytes) != envelope.SessionSaltSize {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var clientSalt, serverSalt [envelope.SessionSaltSize]byte
			copy(clientSalt[:], clientSaltBytes)
			_, _ = rand.Read(serverSalt[:])
			rawBinary, _ := ntlv.GetBool(control, "raw_binary")

			suite := envelope.SuiteAES128GCM
			sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, suite, clientSalt, serverSalt)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			codec, err := envelope.NewSessionCodec(sessKeys, false)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			hsPlain, err := ntlv.EncodeMap(map[string]any{
				"status":      "ok",
				"suite":       int32(suite),
				"server_salt": serverSalt[:],
			})
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			hsWire, err := envelope.PackFrame(keys, envelope.Header{
				Mode:        envelope.ModeHandshake,
				Flags:       envelope.FlagResponse,
				CipherSuite: hdr.CipherSuite,
				EndpointID:  epID,
				Nonce:       nonce,
				TraceID:     hdr.TraceID,
			}, hsPlain)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}

			flusher, _ := w.(http.Flusher)
			srvTr := &testDuplexServerTransport{
				upCh:      make(chan []byte, 256),
				w:         w,
				flusher:   flusher,
				rawBinary: rawBinary,
				codec:     codec,
				done:      make(chan struct{}),
			}
			channels.Store(channelID, srvTr)
			defer channels.Delete(channelID)

			if rawBinary {
				w.Header().Set("Content-Type", "application/octet-stream")
			} else {
				w.Header().Set("Content-Type", "text/event-stream")
			}
			w.Header().Set("Cache-Control", "no-store, no-transform")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
			if flusher != nil {
				flusher.Flush()
			}
			if rawBinary {
				mask := envelope.DeriveDuplexInitLenMask(keys.PRK, clientSalt)
				var lenHdr [4]byte
				binary.BigEndian.PutUint32(lenHdr[:], uint32(len(hsWire)))
				for i := range 4 {
					lenHdr[i] ^= mask[i]
				}
				_, _ = w.Write(lenHdr[:])
			}
			if err := srvTr.WriteFrame(r.Context(), hsWire); err != nil {
				return
			}
			ms, sessionErr := mux.NewSession(srvTr, mux.Config{
				Role:  mux.RoleServer,
				Codec: codec,
				UnaryHandler: func(_ context.Context, req map[string]any) (map[string]any, uint8, error) {
					return handleUnary(req, true), 0, nil
				},
			})
			if sessionErr != nil {
				return
			}
			closeDown := make(chan struct{})
			var closeDownOnce sync.Once
			triggerCloseDown := func() { closeDownOnce.Do(func() { close(closeDown) }) }
			go func() {
				for {
					st, acceptErr := ms.AcceptStream(r.Context())
					if acceptErr != nil {
						return
					}
					go handleStream(ms, st, triggerCloseDown)
				}
			}()
			select {
			case <-r.Context().Done():
			case <-closeDown:
			case <-srvTr.done:
			}
			_ = srvTr.Close()
			_ = ms.Close()
			ms.Wait()
			return
		}
	}

	respBytes, _ := ntlv.EncodeMap(handleUnary(control, false))
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	wire, _ := envelope.PackFrame(keys, envelope.Header{
		Mode:        hdr.Mode,
		Flags:       envelope.FlagResponse,
		CipherSuite: hdr.CipherSuite,
		EndpointID:  epID,
		Nonce:       nonce,
		TraceID:     hdr.TraceID,
	}, respBytes)
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(wire)
}

func TestFSClientStreamDownloadOverHTTPDuplexAndFallback(t *testing.T) {
	psk := bytes.Repeat([]byte{0x44}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9})

	payload := bytes.Repeat([]byte("0123456789abcdef"), 192*1024) // 3 MiB
	sumBytes := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sumBytes[:])

	var (
		streamOpens        atomic.Int32
		unaryDownloadCalls atomic.Int32
		rejectStream       atomic.Bool
		mutateMtimeOnPost  atomic.Bool
		currentMtime       atomic.Int64
	)
	currentMtime.Store(1700000100)

	handleUnary := func(req map[string]any) map[string]any {
		op, _ := ntlv.GetString(req, "op")
		switch op {
		case "":
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-duplex-1",
				"runtime": map[string]any{
					"language":     "java",
					"worker_model": "resident",
				},
				"capabilities": map[string]any{
					"memory_resident":   true,
					"chunked_streaming": true,
					"stream_staged":     true,
					"host_track":        "java_servlet",
				},
				"limits":         map[string]any{"max_payload_bytes": int32(262144)},
				"cached_plugins": []any{"fs.manager@1.4.0"},
				"builtin_apis":   []any{"fs.stat_read", "log.tail"},
			}
		case "api.call":
			method, _ := ntlv.GetString(req, "method")
			if method == "fs.stat_read" {
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-duplex-1",
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": "/sandbox/stream.bin",
						"type":          "file",
						"file_size":     int64(len(payload)),
						"mtime":         currentMtime.Load(),
					},
				}
			}
		case "plugin_load":
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-duplex-1",
				"runtime":          "java",
				"plugin_id":        PluginID,
				"plugin_ver":       PluginVer,
			}
		case "plugin_exec":
			args, _ := ntlv.GetMap(req, "args")
			action := stringValue(args, "action")
			switch action {
			case "hash":
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-duplex-1",
					"runtime":          "java",
					"plugin_id":        PluginID,
					"plugin_ver":       PluginVer,
					"cache_hit":        true,
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": "/sandbox/stream.bin",
						"file_size":     strconv.Itoa(len(payload)),
						"mtime":         strconv.FormatInt(currentMtime.Load(), 10),
						"checksum_algo": "sha256",
						"checksum":      wantSHA,
						"sha256":        wantSHA,
					},
				}
			case "download":
				unaryDownloadCalls.Add(1)
				off, _ := strconv.Atoi(stringValue(args, "offset"))
				cs, _ := strconv.Atoi(stringValue(args, "chunk_size"))
				end := min(off+cs, len(payload))
				chunk := payload[off:end]
				eof := end >= len(payload)
				data := map[string]any{
					"ok":            "1",
					"resolved_path": "/sandbox/stream.bin",
					"file_size":     strconv.Itoa(len(payload)),
					"mtime":         strconv.FormatInt(currentMtime.Load(), 10),
					"offset":        strconv.Itoa(off),
					"next_offset":   strconv.Itoa(end),
					"eof":           "0",
					"chunk":         chunk,
				}
				if eof {
					data["eof"] = "1"
					data["sha256"] = wantSHA
				}
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-duplex-1",
					"runtime":          "java",
					"plugin_id":        PluginID,
					"plugin_ver":       PluginVer,
					"cache_hit":        true,
					"data":             data,
				}
			}
		}
		return map[string]any{"status": "error", "error_code": "unknown_op"}
	}

	var channels sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveTestDuplexHTTP(w, r, keys, epID, &channels,
			func(req map[string]any, _ bool) map[string]any { return handleUnary(req) },
			func(_ *mux.Session, s *mux.Stream, _ func()) {
				streamOpens.Add(1)
				if rejectStream.Load() {
					_ = s.Reset("stream_unsupported", "not supported")
					return
				}
				_, _ = s.Write(payload)
				if mutateMtimeOnPost.Load() {
					currentMtime.Add(10)
				}
				_ = s.Close()
			},
		)
	}))
	defer srv.Close()

	mgr := session.NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(session.SiteSpec{
		SiteID:     "site-stream-dl",
		SiteBaseID: siteBaseID,
		PSK:        psk,
		Endpoint:   srv.URL,
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("UpgradeTransport: %v", err)
	}

	client := NewClientWithTimeout(sess, []byte("fs-plugin"), "", 10*time.Second)

	// 1. Stream download with SHA-256 verification uses OpenStream and zero unary download chunks.
	dest1 := filepath.Join(t.TempDir(), "stream-sha.bin")
	var lastProgress TransferProgress
	res1, err := client.DownloadToFileWithOptionsContext(ctx, "/sandbox/stream.bin", dest1, TransferOptions{
		ChunkSize:         MaxChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, func(p TransferProgress) { lastProgress = p })
	if err != nil {
		t.Fatalf("stream download (sha256) failed: %v", err)
	}
	if !res1.ChecksumVerified || res1.SHA256 != wantSHA || res1.FileSize != int64(len(payload)) {
		t.Fatalf("unexpected stream download response: %+v", res1)
	}
	if streamOpens.Load() != 1 || unaryDownloadCalls.Load() != 0 {
		t.Fatalf("expected 1 stream open and 0 unary download calls, got streams=%d unary=%d", streamOpens.Load(), unaryDownloadCalls.Load())
	}
	if lastProgress.TransferredBytes != int64(len(payload)) || lastProgress.TotalBytes != int64(len(payload)) {
		t.Fatalf("unexpected final progress: %+v", lastProgress)
	}
	got1, err := os.ReadFile(dest1)
	if err != nil || !bytes.Equal(got1, payload) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(got1))
	}

	// 2. Stream download with checksum disabled verifies mtime via post-stat and detects mid-download changes.
	dest2 := filepath.Join(t.TempDir(), "stream-none.bin")
	res2, err := client.DownloadToFileWithOptionsContext(ctx, "/sandbox/stream.bin", dest2, TransferOptions{
		ChunkSize:         MaxChunkSize,
		ChecksumAlgorithm: ChecksumNone,
	}, []string{"/sandbox"}, nil)
	if err != nil || res2.ChecksumVerified {
		t.Fatalf("stream download (none) failed: res=%+v err=%v", res2, err)
	}
	mutateMtimeOnPost.Store(true)
	destMut := filepath.Join(t.TempDir(), "stream-mutated.bin")
	if _, err := client.DownloadToFileWithOptionsContext(ctx, "/sandbox/stream.bin", destMut, TransferOptions{
		ChunkSize:         MaxChunkSize,
		ChecksumAlgorithm: ChecksumNone,
	}, []string{"/sandbox"}, nil); err == nil {
		t.Fatal("expected mid-download mtime mutation to fail")
	}
	mutateMtimeOnPost.Store(false)

	// 3. Stream unsupported falls back seamlessly to unary chunked download.
	rejectStream.Store(true)
	dest3 := filepath.Join(t.TempDir(), "fallback.bin")
	res3, err := client.DownloadToFileWithOptionsContext(ctx, "/sandbox/stream.bin", dest3, TransferOptions{
		ChunkSize:         MaxChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil || !res3.ChecksumVerified || res3.SHA256 != wantSHA {
		t.Fatalf("fallback download failed: res=%+v err=%v", res3, err)
	}
	if unaryDownloadCalls.Load() == 0 {
		t.Fatal("expected unary chunked fallback calls when stream was rejected")
	}
}

func TestFSClientDeclarativeStatReadAndFallback(t *testing.T) {
	psk := bytes.Repeat([]byte{0x45}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 11})

	textData := []byte("alpha\nbeta\ngamma\n")
	binData := []byte{0x00, 0x01, 0xFE, 0xFF, 0x42}
	textSHA := sha256.Sum256(textData)
	textSHAHex := hex.EncodeToString(textSHA[:])
	textMD5 := md5.Sum(textData)
	textMD5Hex := hex.EncodeToString(textMD5[:])

	var (
		apiCalls        atomic.Int32
		pluginExecCalls atomic.Int32
		omitAPIHashMD5  atomic.Bool
	)

	handleUnary := func(req map[string]any) map[string]any {
		op, _ := ntlv.GetString(req, "op")
		switch op {
		case "":
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-decl-1",
				"runtime":          map[string]any{"language": "java"},
				"capabilities":     map[string]any{"memory_resident": true},
				"limits":           map[string]any{"max_payload_bytes": int32(262144)},
				"cached_plugins":   []any{"fs.manager@1.4.0"},
				"builtin_apis":     []any{"fs.stat_read"},
			}
		case "api.call":
			apiCalls.Add(1)
			method, _ := ntlv.GetString(req, "method")
			if method != "fs.stat_read" {
				return map[string]any{"status": "error", "error_code": "unknown_api"}
			}
			args, _ := ntlv.GetMap(req, "args")
			action := stringValue(args, "action")
			target := stringValue(args, "path")
			switch action {
			case "list":
				entriesJSON, _ := json.Marshal([]Entry{
					{Name: "z.txt", Path: "/sandbox/z.txt", Type: "file", Size: 20},
					{Name: "z_dir", Path: "/sandbox/z_dir", Type: "dir", Size: 0},
					{Name: "a.txt", Path: "/sandbox/a.txt", Type: "file", Size: 10},
				})
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-decl-1",
					"data": map[string]any{
						"resolved_path": target,
						"total":         int64(3),
						"page":          int64(1),
						"page_size":     int64(100),
						"has_more":      false,
						"entries":       string(entriesJSON),
					},
				}
			case "read":
				switch target {
				case "/sandbox/text.txt":
					return map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-decl-1",
						"data": map[string]any{
							"resolved_path": target,
							"file_size":     int64(len(textData)),
							"offset":        int64(0),
							"next_offset":   int64(len(textData)),
							"eof":           true,
							"content":       textData,
						},
					}
				case "/sandbox/bin.dat":
					return map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-decl-1",
						"data": map[string]any{
							"resolved_path": target,
							"file_size":     int64(len(binData)),
							"offset":        int64(0),
							"next_offset":   int64(len(binData)),
							"eof":           true,
							"content":       binData,
						},
					}
				case "/sandbox":
					return map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-decl-1",
						"data": map[string]any{
							"resolved_path": target,
							"entries":       "[]",
						},
					}
				default:
					return map[string]any{
						"status":           "error",
						"boot_instance_id": "boot-decl-1",
						"error_code":       "path_not_found",
						"error_message":    "not found",
					}
				}
			case "hash":
				data := map[string]any{
					"resolved_path": target,
					"file_size":     int64(len(textData)),
					"mtime":         int64(1700000200),
					"sha256":        textSHAHex,
				}
				if !omitAPIHashMD5.Load() {
					data["md5"] = textMD5Hex
				}
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-decl-1",
					"data":             data,
				}
			}
		case "plugin_exec":
			pluginExecCalls.Add(1)
			args, _ := ntlv.GetMap(req, "args")
			action := stringValue(args, "action")
			target := stringValue(args, "path")
			switch action {
			case "list":
				entriesJSON, _ := json.Marshal([]Entry{
					{Name: "z.txt", Path: "/sandbox/z.txt", Type: "file", Size: 20},
					{Name: "a.txt", Path: "/sandbox/a.txt", Type: "file", Size: 10},
				})
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-decl-1",
					"runtime":          "java",
					"plugin_id":        PluginID,
					"plugin_ver":       PluginVer,
					"cache_hit":        true,
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": target,
						"parent_path":   "/",
						"total":         "2",
						"page":          "1",
						"page_size":     "100",
						"has_more":      "0",
						"entries":       entriesJSON,
					},
				}
			case "read":
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-decl-1",
					"runtime":          "java",
					"plugin_id":        PluginID,
					"plugin_ver":       PluginVer,
					"cache_hit":        true,
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": target,
						"file_size":     strconv.Itoa(len(textData)),
						"offset":        "0",
						"next_offset":   strconv.Itoa(len("beta\n")),
						"eof":           "1",
						"is_binary":     "0",
						"encoding":      "utf-8",
						"content":       []byte("beta\n"),
					},
				}
			case "hash":
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-decl-1",
					"runtime":          "java",
					"plugin_id":        PluginID,
					"plugin_ver":       PluginVer,
					"cache_hit":        true,
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": target,
						"file_size":     strconv.Itoa(len(textData)),
						"mtime":         "1700000200",
						"checksum_algo": "md5",
						"checksum":      textMD5Hex,
						"md5":           textMD5Hex,
					},
				}
			}
		}
		return map[string]any{"status": "error", "error_code": "unknown_op"}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		hdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reqMap, err := ntlv.DecodeMap(plain)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		respBytes, _ := ntlv.EncodeMap(handleUnary(reqMap))
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		wire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:       hdr.Mode,
			Flags:      envelope.FlagResponse,
			EndpointID: epID,
			Nonce:      nonce,
			TraceID:    hdr.TraceID,
		}, respBytes)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	defer srv.Close()

	mgr := session.NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(session.SiteSpec{
		SiteID:     "site-decl-fs",
		SiteBaseID: siteBaseID,
		PSK:        psk,
		Endpoint:   srv.URL,
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	client := NewClientWithTimeout(sess, []byte("fs-plugin"), "", 5*time.Second)

	// 1. Default list uses declarative fs.stat_read, sorts directories before files by name asc, and derives ParentPath.
	listResp, err := client.ListContext(ctx, ListRequest{Path: "/sandbox", AllowedRoots: []string{"/sandbox"}})
	if err != nil {
		t.Fatalf("declarative ListContext: %v", err)
	}
	if listResp.ParentPath != "/" || len(listResp.Entries) != 3 ||
		listResp.Entries[0].Name != "z_dir" || listResp.Entries[1].Name != "a.txt" || listResp.Entries[2].Name != "z.txt" {
		t.Fatalf("unexpected declarative list response: %+v", listResp)
	}
	if apiCalls.Load() != 1 || pluginExecCalls.Load() != 0 {
		t.Fatalf("expected 1 api.call and 0 plugin_exec, got api=%d plugin=%d", apiCalls.Load(), pluginExecCalls.Load())
	}

	// 2. Non-default sort falls back to fs.manager plugin.
	if _, err := client.ListContext(ctx, ListRequest{Path: "/sandbox", Sort: "size", Order: "desc", AllowedRoots: []string{"/sandbox"}}); err != nil {
		t.Fatalf("fallback ListContext(sort=size): %v", err)
	}
	if pluginExecCalls.Load() != 1 {
		t.Fatalf("expected plugin_exec fallback for sort=size, got %d", pluginExecCalls.Load())
	}

	// 3. Bytes read <= 256 KiB uses declarative fs.stat_read (text, binary hex preview, directory -> not_a_file).
	txtResp, err := client.ReadContext(ctx, ReadRequest{Path: "/sandbox/text.txt", Mode: "bytes", Limit: 1024, AllowedRoots: []string{"/sandbox"}})
	if err != nil || txtResp.IsBinary || txtResp.ContentText != string(textData) {
		t.Fatalf("declarative text ReadContext: res=%+v err=%v", txtResp, err)
	}
	binResp, err := client.ReadContext(ctx, ReadRequest{Path: "/sandbox/bin.dat", Mode: "bytes", Limit: 1024, AllowedRoots: []string{"/sandbox"}})
	if err != nil || !binResp.IsBinary || binResp.ContentHex != hex.EncodeToString(binData) {
		t.Fatalf("declarative binary ReadContext: res=%+v err=%v", binResp, err)
	}
	if _, err := client.ReadContext(ctx, ReadRequest{Path: "/sandbox", Mode: "bytes", Limit: 1024, AllowedRoots: []string{"/sandbox"}}); err == nil {
		t.Fatal("expected not_a_file when reading a directory")
	} else {
		if fsErr, ok := errors.AsType[*Error](err); !ok || fsErr.Code != "not_a_file" {
			t.Fatalf("expected not_a_file error, got %v", err)
		}
	}
	if pluginExecCalls.Load() != 1 {
		t.Fatalf("declarative reads should not invoke plugin_exec, got %d", pluginExecCalls.Load())
	}

	// 4. Lines mode falls back to fs.manager plugin.
	lineResp, err := client.ReadContext(ctx, ReadRequest{Path: "/sandbox/text.txt", Mode: "lines", StartLine: 2, Limit: 1, AllowedRoots: []string{"/sandbox"}})
	if err != nil || lineResp.ContentText != "beta\n" {
		t.Fatalf("fallback lines ReadContext: res=%+v err=%v", lineResp, err)
	}
	if pluginExecCalls.Load() != 2 {
		t.Fatalf("expected plugin_exec fallback for lines mode, got %d", pluginExecCalls.Load())
	}

	// 5. Hash uses declarative fs.stat_read and falls back when requested digest field is absent.
	hashSHA, err := client.HashFileContext(ctx, "/sandbox/text.txt", ChecksumSHA256, []string{"/sandbox"})
	if err != nil || hashSHA.SHA256 != textSHAHex || hashSHA.FileSize != int64(len(textData)) {
		t.Fatalf("declarative HashFileContext(sha256): res=%+v err=%v", hashSHA, err)
	}
	if pluginExecCalls.Load() != 2 {
		t.Fatalf("declarative sha256 hash should not invoke plugin_exec, got %d", pluginExecCalls.Load())
	}
	omitAPIHashMD5.Store(true)
	hashMD5, err := client.HashFileContext(ctx, "/sandbox/text.txt", ChecksumMD5, []string{"/sandbox"})
	if err != nil || hashMD5.MD5 != textMD5Hex {
		t.Fatalf("fallback HashFileContext(md5): res=%+v err=%v", hashMD5, err)
	}
	if pluginExecCalls.Load() != 3 {
		t.Fatalf("expected plugin_exec fallback when declarative hash lacks md5, got %d", pluginExecCalls.Load())
	}
}

func TestFSClientStreamUploadOverHTTPDuplexAndFallback(t *testing.T) {
	psk := bytes.Repeat([]byte{0x46}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 12})

	payload := bytes.Repeat([]byte("upload-stream-block-"), 32*1024) // 640 KiB
	sumBytes := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sumBytes[:])

	var (
		mu               sync.Mutex
		storedFiles      = map[string][]byte{}
		uploadChunks     = map[string]*bytes.Buffer{}
		streamOpens      atomic.Int32
		unaryUploadCalls atomic.Int32
		rejectStream     atomic.Bool
	)

	handleUnary := func(req map[string]any) map[string]any {
		op, _ := ntlv.GetString(req, "op")
		switch op {
		case "":
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-up-1",
				"runtime":          map[string]any{"language": "java", "worker_model": "resident"},
				"capabilities": map[string]any{
					"memory_resident":   true,
					"chunked_streaming": true,
					"stream_staged":     true,
					"host_track":        "java_servlet",
				},
				"limits":         map[string]any{"max_payload_bytes": int32(262144)},
				"cached_plugins": []any{"fs.manager@1.4.0"},
				"builtin_apis":   []any{"fs.stat_read"},
			}
		case "api.call":
			method, _ := ntlv.GetString(req, "method")
			if method == "fs.stat_read" {
				args, _ := ntlv.GetMap(req, "args")
				target := stringValue(args, "path")
				mu.Lock()
				data, ok := storedFiles[target]
				mu.Unlock()
				if !ok {
					return map[string]any{"status": "error", "error_code": "path_not_found"}
				}
				sum := sha256.Sum256(data)
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-up-1",
					"data": map[string]any{
						"resolved_path": target,
						"file_size":     int64(len(data)),
						"mtime":         int64(1700000300),
						"sha256":        hex.EncodeToString(sum[:]),
					},
				}
			}
		case "plugin_exec":
			args, _ := ntlv.GetMap(req, "args")
			action := stringValue(args, "action")
			target := stringValue(args, "path")
			if action == "upload" {
				unaryUploadCalls.Add(1)
				uid := stringValue(args, "upload_id")
				chunk := bytesValue(args, "chunk")
				mu.Lock()
				buf, ok := uploadChunks[uid]
				if !ok {
					buf = &bytes.Buffer{}
					uploadChunks[uid] = buf
				}
				buf.Write(chunk)
				isLast := stringValue(args, "is_last") == "1"
				var out map[string]any
				if isLast {
					finalBytes := append([]byte(nil), buf.Bytes()...)
					storedFiles[target] = finalBytes
					delete(uploadChunks, uid)
					sum := sha256.Sum256(finalBytes)
					out = map[string]any{
						"ok":             "1",
						"resolved_path":  target,
						"received_bytes": strconv.Itoa(len(finalBytes)),
						"sha256":         hex.EncodeToString(sum[:]),
					}
				} else {
					out = map[string]any{
						"ok":            "1",
						"resolved_path": target,
					}
				}
				mu.Unlock()
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-up-1",
					"runtime":          "java",
					"plugin_id":        PluginID,
					"plugin_ver":       PluginVer,
					"cache_hit":        true,
					"data":             out,
				}
			}
		}
		return map[string]any{"status": "error", "error_code": "unknown_op"}
	}

	var channels sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveTestDuplexHTTP(w, r, keys, epID, &channels,
			func(req map[string]any, _ bool) map[string]any { return handleUnary(req) },
			func(_ *mux.Session, s *mux.Stream, _ func()) {
				streamOpens.Add(1)
				if rejectStream.Load() {
					_ = s.Reset("stream_unsupported", "upload stream unsupported")
					return
				}
				args := s.Args()
				target := stringValue(args, "path")
				overwrite := boolValue(args, "overwrite")
				mu.Lock()
				_, exists := storedFiles[target]
				mu.Unlock()
				if exists && !overwrite {
					_ = s.Reset("file_exists", "file already exists")
					return
				}
				received, readAllErr := io.ReadAll(s)
				if readAllErr != nil {
					_ = s.Reset("io_error", readAllErr.Error())
					return
				}
				mu.Lock()
				storedFiles[target] = received
				mu.Unlock()
				_ = s.Close()
			},
		)
	}))
	defer srv.Close()

	mgr := session.NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(session.SiteSpec{
		SiteID:     "site-stream-up",
		SiteBaseID: siteBaseID,
		PSK:        psk,
		Endpoint:   srv.URL,
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("UpgradeTransport: %v", err)
	}
	client := NewClientWithTimeout(sess, []byte("fs-plugin"), "", 10*time.Second)

	// 1. Stream upload with SHA-256 verification uses OpenStream and zero unary upload calls.
	var lastProgress TransferProgress
	res1, err := client.UploadReaderWithOptionsContext(ctx, "/sandbox/up.bin", bytes.NewReader(payload), int64(len(payload)), false, TransferOptions{
		ChunkSize:         DefaultChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, func(p TransferProgress) { lastProgress = p })
	if err != nil {
		t.Fatalf("stream upload failed: %v", err)
	}
	if !res1.ChecksumVerified || res1.SHA256 != wantSHA || res1.ReceivedBytes != int64(len(payload)) {
		t.Fatalf("unexpected stream upload response: %+v", res1)
	}
	if streamOpens.Load() != 1 || unaryUploadCalls.Load() != 0 {
		t.Fatalf("expected 1 stream open and 0 unary uploads, got streams=%d unary=%d", streamOpens.Load(), unaryUploadCalls.Load())
	}
	if lastProgress.TransferredBytes != int64(len(payload)) || lastProgress.TotalBytes != int64(len(payload)) {
		t.Fatalf("unexpected final upload progress: %+v", lastProgress)
	}
	mu.Lock()
	gotStored := append([]byte(nil), storedFiles["/sandbox/up.bin"]...)
	mu.Unlock()
	if !bytes.Equal(gotStored, payload) {
		t.Fatalf("uploaded payload mismatch: len=%d", len(gotStored))
	}

	// 2. Zero-byte stream upload succeeds cleanly.
	resEmpty, err := client.UploadReaderWithOptionsContext(ctx, "/sandbox/empty.bin", bytes.NewReader(nil), 0, false, TransferOptions{
		ChunkSize:         DefaultChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil || !resEmpty.ChecksumVerified || resEmpty.ReceivedBytes != 0 {
		t.Fatalf("empty stream upload failed: res=%+v err=%v", resEmpty, err)
	}

	// 3. overwrite=false maps StreamReset(file_exists) to already_exists without falling back to unary.
	overwriteFalse := false
	_, err = client.UploadReaderWithOptionsContext(ctx, "/sandbox/up.bin", bytes.NewReader([]byte("x")), 1, false, TransferOptions{
		ChunkSize:         DefaultChunkSize,
		ChecksumAlgorithm: ChecksumNone,
		Overwrite:         &overwriteFalse,
	}, []string{"/sandbox"}, nil)
	if fsErr, ok := errors.AsType[*Error](err); !ok || fsErr.Code != "already_exists" {
		t.Fatalf("expected already_exists from stream reset, got %v", err)
	}
	if unaryUploadCalls.Load() != 0 {
		t.Fatalf("already_exists must not fall back to unary upload, got %d calls", unaryUploadCalls.Load())
	}

	// 4. createParents=true uses unary chunked upload directly.
	if _, err := client.UploadReaderWithOptionsContext(ctx, "/sandbox/sub/new.bin", bytes.NewReader([]byte("hello")), 5, true, TransferOptions{
		ChunkSize:         DefaultChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil); err != nil {
		t.Fatalf("createParents unary upload failed: %v", err)
	}
	if unaryUploadCalls.Load() == 0 {
		t.Fatal("expected createParents=true to use unary upload")
	}

	// 5. StreamReset(stream_unsupported) rewinds seekable reader and falls back seamlessly to unary upload.
	unaryBefore := unaryUploadCalls.Load()
	rejectStream.Store(true)
	resFallback, err := client.UploadReaderWithOptionsContext(ctx, "/sandbox/fallback.bin", bytes.NewReader(payload), int64(len(payload)), false, TransferOptions{
		ChunkSize:         DefaultChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil || !resFallback.ChecksumVerified || resFallback.SHA256 != wantSHA {
		t.Fatalf("fallback upload failed: res=%+v err=%v", resFallback, err)
	}
	if unaryUploadCalls.Load() <= unaryBefore {
		t.Fatal("expected unary fallback upload calls after stream_unsupported")
	}
}

func TestFSClientStreamDownloadStatOrderSlowProxyAndMidStreamFallback(t *testing.T) {
	psk := bytes.Repeat([]byte{0x47}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 17})

	// > 1 MiB payload to exercise multi-chunk stream download and slow-SSE fallback.
	payload := bytes.Repeat([]byte("NOONE-DUPLEX-STREAM-FALLBACK-0123456789\n"), 32000)
	wantSum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(wantSum[:])
	const fileMtime int64 = 1700000500

	var (
		orderMu              sync.Mutex
		orderEvents          []string
		unaryDownloadOffsets []int
		dropAfterFirstChunk  atomic.Bool
		stallFirstChunk      atomic.Bool
		directUnaryDownloads atomic.Int32
		muxUnaryDownloads    atomic.Int32
		channels             sync.Map
		firstWindowPersisted = make(chan struct{})
		firstWindowOnce      sync.Once
	)
	recordEvent := func(ev string) {
		orderMu.Lock()
		orderEvents = append(orderEvents, ev)
		orderMu.Unlock()
	}

	handleUnary := func(req map[string]any, viaMux bool) map[string]any {
		op, _ := ntlv.GetString(req, "op")
		switch op {
		case "":
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-duplex-fb-1",
				"runtime":          map[string]any{"language": "java", "worker_model": "resident"},
				"capabilities": map[string]any{
					"memory_resident":   true,
					"chunked_streaming": true,
					"stream_staged":     true,
					"host_track":        "java_servlet",
				},
				"limits":         map[string]any{"max_payload_bytes": int32(262144)},
				"cached_plugins": []any{"fs.manager@1.4.0"},
				"builtin_apis":   []any{"fs.stat_read"},
			}
		case "api.call":
			method, _ := ntlv.GetString(req, "method")
			if method == "fs.stat_read" {
				args, _ := ntlv.GetMap(req, "args")
				if stringValue(args, "action") == "stat" {
					recordEvent("stat")
				}
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-duplex-fb-1",
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": "/sandbox/large.bin",
						"type":          "file",
						"file_size":     int64(len(payload)),
						"mtime":         fileMtime,
						"sha256":        wantSHA,
					},
				}
			}
		case "plugin_exec":
			args, _ := ntlv.GetMap(req, "args")
			switch stringValue(args, "action") {
			case "hash":
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-duplex-fb-1",
					"runtime":          "java",
					"plugin_id":        PluginID,
					"plugin_ver":       PluginVer,
					"cache_hit":        true,
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": "/sandbox/large.bin",
						"file_size":     strconv.Itoa(len(payload)),
						"mtime":         strconv.FormatInt(fileMtime, 10),
						"checksum_algo": "sha256",
						"checksum":      wantSHA,
						"sha256":        wantSHA,
					},
				}
			case "download":
				if viaMux {
					muxUnaryDownloads.Add(1)
				} else {
					directUnaryDownloads.Add(1)
				}
				off, _ := strconv.Atoi(stringValue(args, "offset"))
				orderMu.Lock()
				unaryDownloadOffsets = append(unaryDownloadOffsets, off)
				orderMu.Unlock()
				cs, _ := strconv.Atoi(stringValue(args, "chunk_size"))
				end := min(off+cs, len(payload))
				eof := "0"
				if end >= len(payload) {
					eof = "1"
				}
				data := map[string]any{
					"ok":            "1",
					"resolved_path": "/sandbox/large.bin",
					"file_size":     strconv.Itoa(len(payload)),
					"mtime":         strconv.FormatInt(fileMtime, 10),
					"offset":        strconv.Itoa(off),
					"next_offset":   strconv.Itoa(end),
					"eof":           eof,
					"chunk":         payload[off:end],
				}
				if eof == "1" {
					data["sha256"] = wantSHA
				}
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-duplex-fb-1",
					"runtime":          "java",
					"plugin_id":        PluginID,
					"plugin_ver":       PluginVer,
					"cache_hit":        true,
					"data":             data,
				}
			}
		}
		return map[string]any{"status": "error", "error_code": "unknown_op"}
	}

	const firstBurstBytes = 512 * 1024
	testDone := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveTestDuplexHTTP(w, r, keys, epID, &channels, handleUnary,
			func(ms *mux.Session, s *mux.Stream, closeDown func()) {
				recordEvent("open_stream")
				if stallFirstChunk.Load() {
					// Simulate an SSE-throttled proxy that delays the first chunk past probe threshold.
					select {
					case <-time.After(500 * time.Millisecond):
					case <-testDone:
						return
					case <-r.Context().Done():
						return
					}
					_, _ = s.Write(payload[:firstBurstBytes])
					_ = s.Close()
					return
				}
				if dropAfterFirstChunk.Load() {
					_, _ = s.Write(payload[:firstBurstBytes])
					select {
					case <-firstWindowPersisted:
					case <-r.Context().Done():
						return
					}
					_ = ms.Close()
					closeDown()
					return
				}
				_, _ = s.Write(payload)
				_ = s.Close()
			},
		)
	}))
	defer srv.Close()
	defer close(testDone)

	mgr := session.NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(session.SiteSpec{
		SiteID:     "site-stream-dl-fb",
		SiteBaseID: siteBaseID,
		PSK:        psk,
		Endpoint:   srv.URL,
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("UpgradeTransport: %v", err)
	}

	client := NewClientWithTimeout(sess, []byte("fs-plugin"), "", 10*time.Second)

	// 1. Mid-stream session close after first chunk falls back cleanly to unary HTTP instead of failing.
	dropAfterFirstChunk.Store(true)
	dest1 := filepath.Join(t.TempDir(), "mid-drop.bin")
	res1, err := client.DownloadToFileWithOptionsContext(ctx, "/sandbox/large.bin", dest1, TransferOptions{
		ChunkSize:         MaxChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, func(p TransferProgress) {
		if p.TransferredBytes >= firstBurstBytes {
			firstWindowOnce.Do(func() { close(firstWindowPersisted) })
		}
	})
	if err != nil {
		t.Fatalf("mid-stream disconnect download failed instead of falling back: %v", err)
	}
	if !res1.ChecksumVerified || res1.SHA256 != wantSHA {
		t.Fatalf("unexpected mid-stream fallback response: %+v", res1)
	}
	got1, err := os.ReadFile(dest1)
	if err != nil || !bytes.Equal(got1, payload) {
		t.Fatalf("mid-stream fallback payload mismatch: err=%v len=%d", err, len(got1))
	}
	orderMu.Lock()
	if len(orderEvents) < 2 || orderEvents[0] != "stat" || orderEvents[1] != "open_stream" {
		orderMu.Unlock()
		t.Fatalf("expected stat before open_stream on upgraded transport, got order=%v", orderEvents)
	}
	if len(unaryDownloadOffsets) == 0 || unaryDownloadOffsets[0] != firstBurstBytes {
		orderMu.Unlock()
		t.Fatalf("expected mid-stream unary fallback to resume at %d instead of 0, got offsets=%v", firstBurstBytes, unaryDownloadOffsets)
	}
	orderMu.Unlock()
	dropAfterFirstChunk.Store(false)

	// 2. Throttled http_duplex SSE proxy falls back to direct unary HTTP (ForceUnary) while keeping http_duplex active.
	if _, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("re-UpgradeTransport: %v", err)
	}
	client.SetChunkTimeout(80 * time.Millisecond)
	directBefore := directUnaryDownloads.Load()
	muxBefore := muxUnaryDownloads.Load()
	stallFirstChunk.Store(true)
	dest2 := filepath.Join(t.TempDir(), "slow-sse.bin")
	res2, err := client.DownloadToFileWithOptionsContext(ctx, "/sandbox/large.bin", dest2, TransferOptions{
		ChunkSize:         MaxChunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, []string{"/sandbox"}, nil)
	if err != nil {
		t.Fatalf("throttled http_duplex download failed: %v", err)
	}
	if !res2.ChecksumVerified || res2.SHA256 != wantSHA {
		t.Fatalf("unexpected throttled fallback response: %+v", res2)
	}
	if directUnaryDownloads.Load() <= directBefore {
		t.Fatalf("expected direct unary HTTP fallback calls, got direct=%d mux=%d", directUnaryDownloads.Load()-directBefore, muxUnaryDownloads.Load()-muxBefore)
	}
	if muxUnaryDownloads.Load() != muxBefore {
		t.Fatalf("fallback must bypass throttled http_duplex mux channel, got %d mux unary download calls", muxUnaryDownloads.Load()-muxBefore)
	}
	if sess.ActiveTransport() != handshake.TransportHTTPDuplex {
		t.Fatalf("expected http_duplex transport to stay active after slow-stream fallback, got %s", sess.ActiveTransport())
	}
	got2, err := os.ReadFile(dest2)
	if err != nil || !bytes.Equal(got2, payload) {
		t.Fatalf("throttled fallback payload mismatch: err=%v len=%d", err, len(got2))
	}
}

func TestFSClientSetAttributesProtocol(t *testing.T) {
	var gotAction, gotPath, gotMode, gotMtime, gotAtime string
	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		gotAction = string(args["action"])
		gotPath = string(args["path"])
		gotMode = string(args["mode"])
		gotMtime = string(args["mtime"])
		gotAtime = string(args["atime"])
		return map[string][]byte{
			"ok":            []byte("1"),
			"resolved_path": []byte("/sandbox/run.sh"),
			"mode":          []byte("493"),
			"mtime":         []byte("1700000000"),
			"atime":         []byte("1700001234"),
		}
	})
	mode := 0o755
	mtime := int64(1700000000)
	atime := int64(1700001234)
	resp, err := client.SetAttributesContext(context.Background(), SetAttributesRequest{
		Path: "/sandbox/run.sh", Mode: &mode, Mtime: &mtime, Atime: &atime,
		AllowedRoots: []string{"/sandbox"},
	})
	if err != nil {
		t.Fatalf("SetAttributesContext: %v", err)
	}
	if gotAction != "setattr" || gotPath != "/sandbox/run.sh" || gotMode != "493" || gotMtime != "1700000000" || gotAtime != "1700001234" {
		t.Fatalf("unexpected setattr args: action=%q path=%q mode=%q mtime=%q atime=%q", gotAction, gotPath, gotMode, gotMtime, gotAtime)
	}
	if resp.ResolvedPath != "/sandbox/run.sh" || resp.Mode != 0o755 || resp.Mtime != 1700000000 || resp.Atime != 1700001234 {
		t.Fatalf("unexpected setattr response: %+v", resp)
	}

	if _, err := client.SetAttributesContext(context.Background(), SetAttributesRequest{
		Path: "/sandbox/run.sh", AllowedRoots: []string{"/sandbox"},
	}); err == nil {
		t.Fatal("expected invalid_argument when no attribute is provided")
	}
	badMode := 0o10000
	if _, err := client.SetAttributesContext(context.Background(), SetAttributesRequest{
		Path: "/sandbox/run.sh", Mode: &badMode, AllowedRoots: []string{"/sandbox"},
	}); err == nil {
		t.Fatal("expected invalid_argument for out-of-range mode")
	}
	if _, err := client.SetAttributesContext(context.Background(), SetAttributesRequest{
		Path: "/etc/passwd", Mode: &mode, AllowedRoots: []string{"/sandbox"},
	}); err == nil {
		t.Fatal("expected path boundary rejection")
	}
}

func TestFSEntryParsesAttributeFields(t *testing.T) {
	raw := []byte(`[{"name":"a.sh","path":"/a.sh","type":"file","size":1,"mtime":10,"readable":true,"writable":true,"mode":493,"atime":20,"executable":true}]`)
	var entries []Entry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(entries) != 1 || entries[0].Mode == nil || *entries[0].Mode != 0o755 || entries[0].Atime == nil || *entries[0].Atime != 20 || entries[0].Executable == nil || !*entries[0].Executable {
		t.Fatalf("attribute fields not parsed: %+v", entries)
	}
}

func TestClientCopyContextAndAllowedRoots(t *testing.T) {
	var gotAction, gotPath, gotNewPath, gotOverwrite, gotRecursive, gotCreateParents string
	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		gotAction = string(args["action"])
		gotPath = string(args["path"])
		gotNewPath = string(args["new_path"])
		gotOverwrite = string(args["overwrite"])
		gotRecursive = string(args["recursive"])
		gotCreateParents = string(args["create_parents"])
		return map[string][]byte{
			"ok":            []byte("1"),
			"resolved_path": []byte(gotNewPath),
			"copied_files":  []byte("3"),
			"copied_dirs":   []byte("1"),
			"bytes_copied":  []byte("512"),
		}
	})
	recTrue := true
	resp, err := client.CopyContext(context.Background(), CopyRequest{
		Path:          "/sandbox/src",
		NewPath:       "/sandbox/dst",
		Overwrite:     true,
		Recursive:     &recTrue,
		CreateParents: true,
		AllowedRoots:  []string{"/sandbox"},
	})
	if err != nil {
		t.Fatalf("CopyContext: %v", err)
	}
	if gotAction != "copy" || gotPath != "/sandbox/src" || gotNewPath != "/sandbox/dst" || gotOverwrite != "1" || gotRecursive != "1" || gotCreateParents != "1" {
		t.Fatalf("unexpected copy args: action=%q path=%q new=%q ov=%q rec=%q cp=%q", gotAction, gotPath, gotNewPath, gotOverwrite, gotRecursive, gotCreateParents)
	}
	if resp.ResolvedPath != "/sandbox/dst" || resp.CopiedFiles != 3 || resp.CopiedDirs != 1 || resp.BytesCopied != 512 {
		t.Fatalf("unexpected copy response: %+v", resp)
	}
	if _, err := client.CopyContext(context.Background(), CopyRequest{
		Path: "/etc/passwd", NewPath: "/sandbox/out", AllowedRoots: []string{"/sandbox"},
	}); err == nil {
		t.Fatal("expected source path outside allowed_roots to be denied")
	}
	if _, err := client.CopyContext(context.Background(), CopyRequest{
		Path: "/sandbox/src", NewPath: "/etc/out", AllowedRoots: []string{"/sandbox"},
	}); err == nil {
		t.Fatal("expected destination path outside allowed_roots to be denied")
	}
}

func TestWriteOperationsRejectTraversalSegments(t *testing.T) {
	for _, bad := range []string{"..", "../escape", "/tmp/../escape", `C:\tmp\..\escape`, "a/b/../c"} {
		if !HasTraversalSegment(bad) {
			t.Fatalf("HasTraversalSegment(%q) = false, want true", bad)
		}
	}
	for _, okPath := range []string{"", "/", "/tmp/file.txt", "/tmp/foo..bar/baz.txt", "/tmp/.../x", `C:\tmp\file..name`} {
		if HasTraversalSegment(okPath) {
			t.Fatalf("HasTraversalSegment(%q) = true, want false", okPath)
		}
	}

	called := false
	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		called = true
		return map[string][]byte{"ok": []byte("1"), "resolved_path": args["path"]}
	})

	assertInvalidArg := func(name string, err error) {
		t.Helper()
		if fsErr, ok := errors.AsType[*Error](err); !ok || fsErr.Code != "invalid_argument" {
			t.Fatalf("%s err = %v, want invalid_argument", name, err)
		}
	}

	ctx := context.Background()
	_, err := client.WriteContext(ctx, WriteRequest{Path: "/tmp/../escape.txt", Content: []byte("x")})
	assertInvalidArg("WriteContext", err)

	_, err = client.MkdirContext(ctx, MkdirRequest{Path: "../escape_dir"})
	assertInvalidArg("MkdirContext", err)

	_, err = client.DeleteContext(ctx, DeleteRequest{Path: `/tmp/sub\..\escape`})
	assertInvalidArg("DeleteContext", err)

	_, err = client.RenameContext(ctx, RenameRequest{Path: "/tmp/../src", NewPath: "/tmp/dst"})
	assertInvalidArg("RenameContext(path)", err)

	_, err = client.RenameContext(ctx, RenameRequest{Path: "/tmp/src", NewPath: "/tmp/../dst"})
	assertInvalidArg("RenameContext(new_path)", err)

	_, err = client.CopyContext(ctx, CopyRequest{Path: "/tmp/src", NewPath: "../dst"})
	assertInvalidArg("CopyContext(new_path)", err)

	_, err = client.UploadReaderWithOptionsContext(ctx, "/tmp/../up.bin", strings.NewReader("abc"), 3, false, TransferOptions{}, nil, nil)
	assertInvalidArg("UploadReaderWithOptionsContext", err)

	if called {
		t.Fatal("remote plugin must not be invoked when traversal segment is rejected")
	}

	// Clean path without ".." segment continues to succeed.
	if _, err := client.MkdirContext(ctx, MkdirRequest{Path: "/tmp/foo..bar/clean"}); err != nil {
		t.Fatalf("MkdirContext(clean path with .. inside name) failed: %v", err)
	}
	if !called {
		t.Fatal("expected clean path MkdirContext to invoke plugin")
	}
}
