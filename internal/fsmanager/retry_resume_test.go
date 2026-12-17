package fsmanager

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/mux"
)

func TestFSClientUploadChunkAutoRetryAndDroppedResponseIdempotency(t *testing.T) {
	payload := bytes.Repeat([]byte("chunk-retry-idempotent-"), 220) // 5060 bytes -> 5 chunks at 1024B
	wantSHA := sha256.Sum256(payload)
	wantSHAHex := hex.EncodeToString(wantSHA[:])

	var mu sync.Mutex
	staging := map[string][]byte{}
	files := map[string][]byte{}
	failOffset1024Timeout := 1
	dropOffset2048AfterWrite := 1
	dropLastAfterWrite := 1
	probeCalls := 0

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		mu.Lock()
		defer mu.Unlock()
		action := string(args["action"])
		target := string(args["path"])
		if action != "upload" {
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		uid := string(args["upload_id"])
		if string(args["abort"]) == "1" {
			delete(staging, uid)
			return map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
		}
		if string(args["probe"]) == "1" {
			probeCalls++
			buf, exists := staging[uid]
			if !exists {
				return map[string][]byte{"ok": []byte("1"), "exists": []byte("0"), "received_bytes": []byte("0")}
			}
			return map[string][]byte{"ok": []byte("1"), "exists": []byte("1"), "received_bytes": []byte(strconv.Itoa(len(buf)))}
		}

		off, _ := strconv.Atoi(string(args["offset"]))
		chunk := args["chunk"]
		isLast := string(args["is_last"]) == "1"

		if off == 1024 && failOffset1024Timeout > 0 {
			failOffset1024Timeout--
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("timeout"), "error_message": []byte("simulated chunk timeout")}
		}

		if off == 0 {
			staging[uid] = append([]byte(nil), chunk...)
		} else {
			cur, ok := staging[uid]
			if !ok {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_range"), "error_message": []byte("upload session not found")}
			}
			if len(cur) != off {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_range"), "error_message": []byte("expected offset " + strconv.Itoa(len(cur)) + ", got " + strconv.Itoa(off))}
			}
			staging[uid] = append(cur, chunk...)
		}

		if off == 2048 && len(chunk) > 0 && dropOffset2048AfterWrite > 0 {
			dropOffset2048AfterWrite--
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("timeout"), "error_message": []byte("response dropped after write")}
		}
		if isLast && len(chunk) > 0 && dropLastAfterWrite > 0 {
			dropLastAfterWrite--
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("timeout"), "error_message": []byte("final response dropped after write")}
		}

		if !isLast {
			return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "received_bytes": []byte(strconv.Itoa(len(staging[uid])))}
		}
		data := append([]byte(nil), staging[uid]...)
		delete(staging, uid)
		sum := sha256.Sum256(data)
		gotSha := hex.EncodeToString(sum[:])
		if want := string(args["expected_sha256"]); want != "" && want != gotSha {
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("checksum_mismatch"), "error_message": []byte("sha256 mismatch")}
		}
		files[target] = data
		return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "sha256": []byte(gotSha)}
	})

	var maxRetrySeen int
	res, err := client.UploadReaderWithOptionsContext(
		context.Background(),
		"/sandbox/retry_idempotent.bin",
		bytes.NewReader(payload),
		int64(len(payload)),
		true,
		TransferOptions{
			ChunkSize:         1024,
			ChecksumAlgorithm: ChecksumSHA256,
			ChunkMaxRetries:   3,
			ChunkRetryBackoff: time.Millisecond,
		},
		[]string{"/sandbox"},
		func(p TransferProgress) {
			if p.RetryCount > maxRetrySeen {
				maxRetrySeen = p.RetryCount
			}
		},
	)
	if err != nil {
		t.Fatalf("UploadReaderWithOptionsContext failed: %v", err)
	}
	if !res.ChecksumVerified || res.SHA256 != wantSHAHex || res.ChunkRetries != 3 || maxRetrySeen != 3 {
		t.Fatalf("unexpected upload response: %+v maxRetrySeen=%d", res, maxRetrySeen)
	}
	mu.Lock()
	defer mu.Unlock()
	if !bytes.Equal(files["/sandbox/retry_idempotent.bin"], payload) {
		t.Fatalf("remote payload mismatch: got %d bytes, want %d", len(files["/sandbox/retry_idempotent.bin"]), len(payload))
	}
	if probeCalls < 3 {
		t.Fatalf("expected remote probe before retries, got %d probe calls", probeCalls)
	}
}

func TestFSClientUploadResumeFromFailedChunkAndRemoteLossFallback(t *testing.T) {
	payload := bytes.Repeat([]byte("upload-resume-payload-"), 240) // 5280 bytes -> 6 chunks at 1024B
	wantSHA := sha256.Sum256(payload)
	wantSHAHex := hex.EncodeToString(wantSHA[:])

	var mu sync.Mutex
	staging := map[string][]byte{}
	files := map[string][]byte{}
	failOnceAtOffset := 2048
	var seenOffsets []int

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		mu.Lock()
		defer mu.Unlock()
		action := string(args["action"])
		target := string(args["path"])
		if action != "upload" {
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		uid := string(args["upload_id"])
		if string(args["abort"]) == "1" {
			delete(staging, uid)
			return map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
		}
		if string(args["probe"]) == "1" {
			buf, exists := staging[uid]
			if !exists {
				return map[string][]byte{"ok": []byte("1"), "exists": []byte("0"), "received_bytes": []byte("0")}
			}
			return map[string][]byte{"ok": []byte("1"), "exists": []byte("1"), "received_bytes": []byte(strconv.Itoa(len(buf)))}
		}
		off, _ := strconv.Atoi(string(args["offset"]))
		seenOffsets = append(seenOffsets, off)
		if failOnceAtOffset >= 0 && off == failOnceAtOffset {
			failOnceAtOffset = -1
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("transient write failure")}
		}
		chunk := args["chunk"]
		if off == 0 {
			staging[uid] = append([]byte(nil), chunk...)
		} else {
			cur, ok := staging[uid]
			if !ok || len(cur) != off {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_range"), "error_message": []byte("offset mismatch")}
			}
			staging[uid] = append(cur, chunk...)
		}
		if string(args["is_last"]) != "1" {
			return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "received_bytes": []byte(strconv.Itoa(len(staging[uid])))}
		}
		data := append([]byte(nil), staging[uid]...)
		delete(staging, uid)
		sum := sha256.Sum256(data)
		gotSha := hex.EncodeToString(sum[:])
		if want := string(args["expected_sha256"]); want != "" && want != gotSha {
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("checksum_mismatch")}
		}
		files[target] = data
		return map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "sha256": []byte(gotSha)}
	})

	uploadID := "resumeup01"
	var lastCP TransferCheckpoint
	_, err := client.UploadReaderWithOptionsContext(
		context.Background(),
		"/sandbox/resume_up.bin",
		bytes.NewReader(payload),
		int64(len(payload)),
		true,
		TransferOptions{
			ChunkSize:         1024,
			ChecksumAlgorithm: ChecksumSHA256,
			UploadID:          uploadID,
			DisableAutoAbort:  true,
			OnCheckpoint: func(cp TransferCheckpoint) {
				lastCP = cp
			},
		},
		[]string{"/sandbox"},
		nil,
	)
	if err == nil {
		t.Fatal("expected first upload attempt to fail at offset 2048")
	}
	if lastCP.Offset != 2048 || lastCP.CompletedChunks != 2 {
		t.Fatalf("unexpected checkpoint: %+v", lastCP)
	}

	mu.Lock()
	seenOffsets = nil
	mu.Unlock()

	res, err := client.UploadReaderWithOptionsContext(
		context.Background(),
		"/sandbox/resume_up.bin",
		bytes.NewReader(payload),
		int64(len(payload)),
		true,
		TransferOptions{
			ChunkSize:             1024,
			ChecksumAlgorithm:     ChecksumSHA256,
			UploadID:              uploadID,
			DisableAutoAbort:      true,
			ResumeOffset:          lastCP.Offset,
			ResumeCompletedChunks: lastCP.CompletedChunks,
		},
		[]string{"/sandbox"},
		nil,
	)
	if err != nil {
		t.Fatalf("resumed upload failed: %v", err)
	}
	if !res.ChecksumVerified || res.SHA256 != wantSHAHex || res.ResumedFromBytes != 2048 || res.Chunks != 6 {
		t.Fatalf("unexpected resumed upload result: %+v", res)
	}
	mu.Lock()
	resumedOffsets := append([]int(nil), seenOffsets...)
	mu.Unlock()
	if len(resumedOffsets) != 4 || resumedOffsets[0] != 2048 {
		t.Fatalf("expected resumed upload to send only remaining offsets starting at 2048, got %v", resumedOffsets)
	}

	// Remote staging file disappeared before resume -> probe returns exists=0 and client falls back cleanly to offset 0.
	mu.Lock()
	seenOffsets = nil
	mu.Unlock()
	resFallback, err := client.UploadReaderWithOptionsContext(
		context.Background(),
		"/sandbox/resume_up_lost.bin",
		bytes.NewReader(payload),
		int64(len(payload)),
		true,
		TransferOptions{
			ChunkSize:             1024,
			ChecksumAlgorithm:     ChecksumSHA256,
			UploadID:              "missing_remote_part",
			DisableAutoAbort:      true,
			ResumeOffset:          2048,
			ResumeCompletedChunks: 2,
		},
		[]string{"/sandbox"},
		nil,
	)
	if err != nil {
		t.Fatalf("fallback upload after remote staging loss failed: %v", err)
	}
	if resFallback.ResumedFromBytes != 0 || resFallback.SHA256 != wantSHAHex {
		t.Fatalf("unexpected fallback upload result: %+v", resFallback)
	}
	mu.Lock()
	fallbackOffsets := append([]int(nil), seenOffsets...)
	mu.Unlock()
	if len(fallbackOffsets) != 6 || fallbackOffsets[0] != 0 {
		t.Fatalf("expected fallback upload from offset 0, got %v", fallbackOffsets)
	}
}

func TestFSClientDownloadChunkAutoRetryAndResumeWithRemoteChangeFallback(t *testing.T) {
	payloadV1 := bytes.Repeat([]byte("download-resume-v1-"), 280) // 5320 bytes -> 6 chunks at 1024B
	wantMD5Raw := md5.Sum(payloadV1)
	wantMD5 := hex.EncodeToString(wantMD5Raw[:])
	payloadV2 := bytes.Repeat([]byte("download-resume-v2-changed-"), 210) // 5670 bytes
	wantV2SHA := sha256.Sum256(payloadV2)
	wantV2SHAHex := hex.EncodeToString(wantV2SHA[:])

	var mu sync.Mutex
	curData := payloadV1
	curMtime := int64(1700001000)
	failTransientOnceAt := 1024
	failHardOnceAt := 3072
	var seenOffsets []int

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		mu.Lock()
		defer mu.Unlock()
		action := string(args["action"])
		target := string(args["path"])
		if action != "download" {
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		off, _ := strconv.Atoi(string(args["offset"]))
		cs, _ := strconv.Atoi(string(args["chunk_size"]))
		seenOffsets = append(seenOffsets, off)
		if failTransientOnceAt >= 0 && off == failTransientOnceAt {
			failTransientOnceAt = -1
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("timeout"), "error_message": []byte("transient chunk timeout")}
		}
		if failHardOnceAt >= 0 && off == failHardOnceAt {
			failHardOnceAt = -1
			return map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("disk read interrupted")}
		}
		end := min(off+cs, len(curData))
		eof := "0"
		out := map[string][]byte{
			"ok":            []byte("1"),
			"resolved_path": []byte(target),
			"file_size":     []byte(strconv.Itoa(len(curData))),
			"mtime":         []byte(strconv.FormatInt(curMtime, 10)),
			"chunk":         curData[off:end],
		}
		if end >= len(curData) {
			eof = "1"
			if string(args["with_md5"]) == "1" {
				sum := md5.Sum(curData)
				out["md5"] = []byte(hex.EncodeToString(sum[:]))
			}
			if string(args["with_sha256"]) == "1" {
				sum := sha256.Sum256(curData)
				out["sha256"] = []byte(hex.EncodeToString(sum[:]))
			}
		}
		out["eof"] = []byte(eof)
		return out
	})

	dir := t.TempDir()
	dest := filepath.Join(dir, "dl.bin")
	partPath := dest + ".part"
	var lastCP TransferCheckpoint

	_, err := client.DownloadToFileWithOptionsContext(
		context.Background(),
		"/sandbox/dl.bin",
		dest,
		TransferOptions{
			ChunkSize:           1024,
			ChecksumAlgorithm:   ChecksumMD5,
			ChunkMaxRetries:     2,
			ChunkRetryBackoff:   time.Millisecond,
			PartFilePath:        partPath,
			PreservePartOnError: true,
			OnCheckpoint: func(cp TransferCheckpoint) {
				lastCP = cp
			},
		},
		[]string{"/sandbox"},
		nil,
	)
	if err == nil {
		t.Fatal("expected first download to fail at offset 3072")
	}
	if lastCP.Offset != 3072 || lastCP.TotalBytes != int64(len(payloadV1)) || lastCP.FileMtime != curMtime {
		t.Fatalf("unexpected download checkpoint: %+v", lastCP)
	}
	st, statErr := os.Stat(partPath)
	if statErr != nil || st.Size() != 3072 {
		t.Fatalf("expected preserved part file of 3072 bytes, stat=%v err=%v", st, statErr)
	}

	mu.Lock()
	seenOffsets = nil
	mu.Unlock()

	dlRes, err := client.DownloadToFileWithOptionsContext(
		context.Background(),
		"/sandbox/dl.bin",
		dest,
		TransferOptions{
			ChunkSize:             1024,
			ChecksumAlgorithm:     ChecksumMD5,
			ChunkMaxRetries:       2,
			ChunkRetryBackoff:     time.Millisecond,
			ResumeOffset:          lastCP.Offset,
			ResumeCompletedChunks: lastCP.CompletedChunks,
			ExpectedFileSize:      lastCP.TotalBytes,
			ExpectedMtime:         lastCP.FileMtime,
			PartFilePath:          partPath,
			PreservePartOnError:   true,
		},
		[]string{"/sandbox"},
		nil,
	)
	if err != nil {
		t.Fatalf("resumed download failed: %v", err)
	}
	if !dlRes.ChecksumVerified || dlRes.MD5 != wantMD5 || dlRes.ResumedFromBytes != 3072 || dlRes.Chunks != 6 {
		t.Fatalf("unexpected resumed download result: %+v", dlRes)
	}
	gotBytes, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(gotBytes, payloadV1) {
		t.Fatalf("resumed download content mismatch: len=%d err=%v", len(gotBytes), err)
	}
	mu.Lock()
	resumedOffsets := append([]int(nil), seenOffsets...)
	mu.Unlock()
	if len(resumedOffsets) != 3 || resumedOffsets[0] != 3072 {
		t.Fatalf("expected resumed download to fetch only offsets >= 3072, got %v", resumedOffsets)
	}

	// Remote file modified between failure and resume -> client resets part file and restarts cleanly from offset 0.
	dest2 := filepath.Join(dir, "dl_v2.bin")
	part2 := dest2 + ".part"
	if err := os.WriteFile(part2, payloadV1[:2048], 0o600); err != nil {
		t.Fatalf("seed stale part file: %v", err)
	}
	mu.Lock()
	curData = payloadV2
	curMtime = 1700002000
	seenOffsets = nil
	mu.Unlock()

	dlV2, err := client.DownloadToFileWithOptionsContext(
		context.Background(),
		"/sandbox/dl.bin",
		dest2,
		TransferOptions{
			ChunkSize:             1024,
			ChecksumAlgorithm:     ChecksumSHA256,
			ResumeOffset:          2048,
			ResumeCompletedChunks: 2,
			ExpectedFileSize:      int64(len(payloadV1)),
			ExpectedMtime:         1700001000,
			PartFilePath:          part2,
			PreservePartOnError:   true,
		},
		[]string{"/sandbox"},
		nil,
	)
	if err != nil {
		t.Fatalf("remote-changed fallback download failed: %v", err)
	}
	if dlV2.ResumedFromBytes != 0 || dlV2.SHA256 != wantV2SHAHex {
		t.Fatalf("unexpected remote-changed download result: %+v", dlV2)
	}
	gotV2, err := os.ReadFile(dest2)
	if err != nil || !bytes.Equal(gotV2, payloadV2) {
		t.Fatalf("remote-changed download content mismatch: len=%d err=%v", len(gotV2), err)
	}
}

func TestIsRetryableChunkErrorClassification(t *testing.T) {
	ctx := context.Background()
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	if isRetryableChunkError(canceledCtx, context.DeadlineExceeded) {
		t.Fatal("must not retry when outer context is canceled")
	}
	if !isRetryableChunkError(ctx, context.DeadlineExceeded) {
		t.Fatal("per-chunk deadline exceeded must be retryable when outer context is active")
	}
	if !isRetryableChunkError(ctx, &carrier.TransportError{Code: carrier.ErrCodeHTTPStatus, HTTPStatus: http.StatusBadGateway}) {
		t.Fatal("HTTP 502 must be retryable")
	}
	if !isRetryableChunkError(ctx, &carrier.TransportError{Code: carrier.TransportErrUnauthenticated, HTTPStatus: http.StatusServiceUnavailable}) {
		t.Fatal("normalized HTTP 503 must be retryable")
	}
	if !isRetryableChunkError(ctx, &carrier.TransportError{Code: carrier.TransportErrConnectionRefused}) {
		t.Fatal("normalized connection_refused must be retryable")
	}
	if isRetryableChunkError(ctx, &carrier.TransportError{Code: carrier.TransportErrUnauthenticated, HTTPStatus: http.StatusUnauthorized}) {
		t.Fatal("HTTP 401 must not be retryable")
	}
	if isRetryableChunkError(ctx, &carrier.TransportError{Code: carrier.ErrCodeHTTPStatus, HTTPStatus: http.StatusForbidden}) {
		t.Fatal("HTTP 403 must not be retryable")
	}
	if isRetryableChunkError(ctx, &Error{Code: "permission_denied", Message: "denied"}) {
		t.Fatal("permission_denied must not be retryable")
	}
	if !isRetryableChunkError(ctx, mux.ErrDeadlineExceeded) {
		t.Fatal("mux deadline exceeded must be retryable")
	}
	if IsResumableTransferError(&Error{Code: "checksum_mismatch", Message: "bad hash"}) {
		t.Fatal("checksum_mismatch must not be marked resumable")
	}
	if !IsResumableTransferError(errors.New("connection reset by peer")) {
		t.Fatal("connection reset must be marked resumable")
	}
}
