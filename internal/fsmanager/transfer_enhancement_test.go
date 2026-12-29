package fsmanager

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTransferEnhancementsRandomChunksJitterPerChunkMD5AndStaging(t *testing.T) {
	payload := bytes.Repeat([]byte("Tier123-RandomChunk-Integrity-Payload!"), 3500) // ~133 KiB
	wantSHA := sha256.Sum256(payload)
	wantSHAHex := hex.EncodeToString(wantSHA[:])

	var mu sync.Mutex
	staging := map[string][]byte{}
	files := map[string][]byte{}
	fileMtimes := map[string]int64{}
	var seenUploadSizes []int
	var seenStagingModes []string
	corruptUploadOnce := true
	corruptDownloadOnce := true

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		mu.Lock()
		defer mu.Unlock()
		action := string(args["action"])
		target := string(args["path"])
		switch action {
		case "upload":
			uid := string(args["upload_id"])
			if string(args["probe"]) == "1" {
				buf, ok := staging[uid]
				if !ok {
					return map[string][]byte{"ok": []byte("1"), "exists": []byte("0"), "received_bytes": []byte("0"), "node_id": []byte("node-a")}
				}
				return map[string][]byte{"ok": []byte("1"), "exists": []byte("1"), "received_bytes": []byte(strconv.Itoa(len(buf))), "node_id": []byte("node-a")}
			}
			if string(args["abort"]) == "1" {
				delete(staging, uid)
				return map[string][]byte{"ok": []byte("1"), "aborted": []byte("1"), "node_id": []byte("node-a")}
			}
			if sm := string(args["staging_mode"]); sm != "" {
				seenStagingModes = append(seenStagingModes, sm)
			}
			chunk := args["chunk"]
			if wantLenStr := string(args["chunk_len"]); wantLenStr != "" {
				if wantLen, err := strconv.Atoi(wantLenStr); err == nil && wantLen != len(chunk) {
					return map[string][]byte{"ok": []byte("0"), "error_code": []byte("chunk_corrupted"), "error_message": []byte("len mismatch")}
				}
			}
			if wantMd5 := string(args["chunk_md5"]); wantMd5 != "" {
				sum := md5.Sum(chunk)
				if hex.EncodeToString(sum[:]) != wantMd5 {
					return map[string][]byte{"ok": []byte("0"), "error_code": []byte("chunk_corrupted"), "error_message": []byte("md5 mismatch")}
				}
			}
			off, _ := strconv.Atoi(string(args["offset"]))
			if off > 0 && corruptUploadOnce {
				corruptUploadOnce = false
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("chunk_corrupted"), "error_message": []byte("simulated chunk corruption")}
			}
			seenUploadSizes = append(seenUploadSizes, len(chunk))
			if off == 0 {
				staging[uid] = append([]byte(nil), chunk...)
			} else {
				staging[uid] = append(staging[uid], chunk...)
			}
			if string(args["is_last"]) != "1" {
				return map[string][]byte{
					"ok":             []byte("1"),
					"resolved_path":  []byte(target),
					"received_bytes": []byte(strconv.Itoa(len(staging[uid]))),
					"node_id":        []byte("node-a"),
				}
			}
			data := append([]byte(nil), staging[uid]...)
			delete(staging, uid)
			files[target] = data
			if mt, err := strconv.ParseInt(string(args["mtime"]), 10, 64); err == nil && mt > 0 {
				fileMtimes[target] = mt
			}
			sum := sha256.Sum256(data)
			out := map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"sha256":        []byte(hex.EncodeToString(sum[:])),
				"node_id":       []byte("node-a"),
			}
			if mt := fileMtimes[target]; mt > 0 {
				out["mtime"] = []byte(strconv.FormatInt(mt, 10))
			}
			return out

		case "download":
			data := files[target]
			off, _ := strconv.Atoi(string(args["offset"]))
			reqSize, _ := strconv.Atoi(string(args["chunk_size"]))
			end := min(off+reqSize, len(data))
			chunk := append([]byte(nil), data[off:end]...)
			sum := md5.Sum(chunk)
			chunkMd5 := hex.EncodeToString(sum[:])
			if off > 0 && corruptDownloadOnce {
				corruptDownloadOnce = false
				chunkMd5 = strings.Repeat("0", 32)
			}
			eof := "0"
			if end >= len(data) {
				eof = "1"
			}
			out := map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"file_size":     []byte(strconv.Itoa(len(data))),
				"mtime":         []byte(strconv.FormatInt(fileMtimes[target], 10)),
				"chunk":         chunk,
				"chunk_len":     []byte(strconv.Itoa(len(chunk))),
				"eof":           []byte(eof),
			}
			if string(args["with_chunk_md5"]) == "1" {
				out["chunk_md5"] = []byte(chunkMd5)
			}
			if eof == "1" {
				sha := sha256.Sum256(data)
				out["sha256"] = []byte(hex.EncodeToString(sha[:]))
			}
			return out
		}
		return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
	})

	const wantMtime int64 = 1712345678
	var uploadEvents []TransferChunkEvent
	upStart := time.Now()
	upRes, err := client.UploadReaderWithOptionsContext(
		context.Background(),
		"/sandbox/enhanced.bin",
		bytes.NewReader(payload),
		int64(len(payload)),
		true,
		TransferOptions{
			RandomChunkSize:   true,
			MinChunkSizeBytes: 16 * 1024,
			MaxChunkSizeBytes: 40 * 1024,
			DelayEnabled:      true,
			MinDelayMS:        5,
			MaxDelayMS:        15,
			TransportMode:     TransportModeAutoStream,
			ChecksumAlgorithm: ChecksumSHA256,
			VerifyPerChunk:    true,
			ChunkMaxRetries:   3,
			ChunkRetryBackoff: time.Millisecond,
			RemoteStagingMode: StagingTargetDir,
			PreserveMtime:     true,
			SourceMtime:       wantMtime,
			OnChunkEvent: func(ev TransferChunkEvent) {
				uploadEvents = append(uploadEvents, ev)
			},
		},
		[]string{"/sandbox"},
		nil,
	)
	if err != nil {
		t.Fatalf("enhanced upload failed: %v", err)
	}
	if !upRes.ChecksumVerified || upRes.SHA256 != wantSHAHex || upRes.ChunkRetries < 1 {
		t.Fatalf("unexpected upload result: %+v", upRes)
	}
	if time.Since(upStart) < 15*time.Millisecond {
		t.Fatalf("expected jitter delay to pace upload chunks")
	}
	if len(seenUploadSizes) < 4 {
		t.Fatalf("expected >=4 random chunks, got %v", seenUploadSizes)
	}
	for i, sz := range seenUploadSizes[:len(seenUploadSizes)-1] {
		if sz < 16*1024 || sz > 40*1024 {
			t.Fatalf("chunk %d size %d out of range [16KiB, 40KiB]", i, sz)
		}
	}
	if len(seenStagingModes) == 0 || seenStagingModes[0] != string(StagingTargetDir) {
		t.Fatalf("expected staging_mode=target_dir, got %v", seenStagingModes)
	}
	if fileMtimes["/sandbox/enhanced.bin"] != wantMtime {
		t.Fatalf("remote mtime = %d, want %d", fileMtimes["/sandbox/enhanced.bin"], wantMtime)
	}
	hasChecksumRetry := false
	for _, ev := range uploadEvents {
		if ev.Status == "checksum_error" {
			hasChecksumRetry = true
		}
	}
	if !hasChecksumRetry {
		t.Fatalf("expected checksum_error chunk event on simulated corruption, got %+v", uploadEvents)
	}

	dest := filepath.Join(t.TempDir(), "enhanced_dl.bin")
	var dlEvents []TransferChunkEvent
	dlRes, err := client.DownloadToFileWithOptionsContext(
		context.Background(),
		"/sandbox/enhanced.bin",
		dest,
		TransferOptions{
			RandomChunkSize:   true,
			MinChunkSizeBytes: 16 * 1024,
			MaxChunkSizeBytes: 36 * 1024,
			DelayEnabled:      true,
			MinDelayMS:        5,
			MaxDelayMS:        10,
			ChecksumAlgorithm: ChecksumSHA256,
			VerifyPerChunk:    true,
			ChunkMaxRetries:   3,
			ChunkRetryBackoff: time.Millisecond,
			PreserveMtime:     true,
			OnChunkEvent: func(ev TransferChunkEvent) {
				dlEvents = append(dlEvents, ev)
			},
		},
		[]string{"/sandbox"},
		nil,
	)
	if err != nil {
		t.Fatalf("enhanced download failed: %v", err)
	}
	if !dlRes.ChecksumVerified || dlRes.SHA256 != wantSHAHex || dlRes.ChunkRetries < 1 {
		t.Fatalf("unexpected download result: %+v", dlRes)
	}
	gotBytes, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("downloaded file mismatch: len=%d err=%v", len(gotBytes), err)
	}
	fi, err := os.Stat(dest)
	if err != nil || fi.ModTime().Unix() != wantMtime {
		t.Fatalf("local preserved mtime = %v (err=%v), want %d", fi.ModTime().Unix(), err, wantMtime)
	}
	if len(dlEvents) == 0 {
		t.Fatal("expected download chunk events")
	}
}

func TestUploadNodeAffinityMismatchRetriesAndAdaptiveDowngradeAndDirectFastPath(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 128*1024) // 128 KiB
	wantSHA := sha256.Sum256(payload)
	wantSHAHex := hex.EncodeToString(wantSHA[:])

	var mu sync.Mutex
	staging := map[string][]byte{}
	files := map[string][]byte{}
	nodeMismatchInject := 2
	writeCalls := 0
	var acceptedChunkSizes []int

	client := newLocalNNEPFSServer(t, func(args map[string][]byte) map[string][]byte {
		mu.Lock()
		defer mu.Unlock()
		action := string(args["action"])
		target := string(args["path"])
		switch action {
		case "write":
			writeCalls++
			data := append([]byte(nil), args["content"]...)
			files[target] = data
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"bytes_written": []byte(strconv.Itoa(len(data))),
				"mtime":         []byte("1700000000"),
			}
		case "hash":
			data := files[target]
			sum := sha256.Sum256(data)
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"file_size":     []byte(strconv.Itoa(len(data))),
				"mtime":         []byte("1700000000"),
				"sha256":        []byte(hex.EncodeToString(sum[:])),
			}
		case "upload":
			uid := string(args["upload_id"])
			off, _ := strconv.Atoi(string(args["offset"]))
			chunk := args["chunk"]
			if len(chunk) > 32*1024 {
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("payload_too_large"), "error_message": []byte("WAF 32 KiB body cap")}
			}
			if off > 0 && nodeMismatchInject > 0 {
				nodeMismatchInject--
				return map[string][]byte{"ok": []byte("0"), "error_code": []byte("node_mismatch"), "error_message": []byte("routed to wrong backend node")}
			}
			acceptedChunkSizes = append(acceptedChunkSizes, len(chunk))
			if off == 0 {
				staging[uid] = append([]byte(nil), chunk...)
			} else {
				staging[uid] = append(staging[uid], chunk...)
			}
			if string(args["is_last"]) != "1" {
				return map[string][]byte{
					"ok":             []byte("1"),
					"resolved_path":  []byte(target),
					"received_bytes": []byte(strconv.Itoa(len(staging[uid]))),
					"node_id":        []byte("node-primary"),
				}
			}
			data := append([]byte(nil), staging[uid]...)
			delete(staging, uid)
			files[target] = data
			sum := sha256.Sum256(data)
			return map[string][]byte{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"sha256":        []byte(hex.EncodeToString(sum[:])),
				"node_id":       []byte("node-primary"),
			}
		}
		return map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
	})

	// 1. Adaptive downgrade from 128 KiB -> 64 -> 32 KiB + 2 node_mismatch retries with ChunkMaxRetries=0.
	affinityBudget := 4
	upRes, err := client.UploadReaderWithOptionsContext(
		context.Background(),
		"/sandbox/adaptive.bin",
		bytes.NewReader(payload),
		int64(len(payload)),
		true,
		TransferOptions{
			ChunkSize:           128 * 1024,
			ChecksumAlgorithm:   ChecksumSHA256,
			ChunkMaxRetries:     0,
			NodeAffinityRetries: &affinityBudget,
		},
		[]string{"/sandbox"},
		nil,
	)
	if err != nil {
		t.Fatalf("adaptive + affinity upload failed: %v", err)
	}
	if !upRes.ChecksumVerified || upRes.SHA256 != wantSHAHex {
		t.Fatalf("unexpected adaptive upload checksum: %+v", upRes)
	}
	if upRes.NodeAffinityMismatches != 2 {
		t.Fatalf("NodeAffinityMismatches = %d, want 2", upRes.NodeAffinityMismatches)
	}
	if upRes.EffectiveChunkSize != 32*1024 {
		t.Fatalf("EffectiveChunkSize = %d, want 32768", upRes.EffectiveChunkSize)
	}
	if len(acceptedChunkSizes) != 4 {
		t.Fatalf("expected 4 chunks of 32 KiB, got %v", acceptedChunkSizes)
	}

	// 2. Direct single-RPC fast path for small file below DirectTransferThresholdBytes.
	small := []byte("small-direct-payload")
	smallSum := sha256.Sum256(small)
	directRes, err := client.UploadReaderWithOptionsContext(
		context.Background(),
		"/sandbox/small.txt",
		bytes.NewReader(small),
		int64(len(small)),
		true,
		TransferOptions{
			ChunkSize:                    64 * 1024,
			ChecksumAlgorithm:            ChecksumSHA256,
			DirectTransferThresholdBytes: 32 * 1024,
		},
		[]string{"/sandbox"},
		nil,
	)
	if err != nil {
		t.Fatalf("direct fast-path upload failed: %v", err)
	}
	if writeCalls != 1 || !directRes.ChecksumVerified || directRes.SHA256 != hex.EncodeToString(smallSum[:]) {
		t.Fatalf("direct fast-path mismatch: writeCalls=%d res=%+v", writeCalls, directRes)
	}
}
