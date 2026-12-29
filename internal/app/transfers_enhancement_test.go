package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

func TestTransfersSplitCapConcurrencyConflictAndRestartPersistence(t *testing.T) {
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws, SkipLock: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "EnhancedXfer", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := decodeSitePSK(site)
	if err != nil {
		t.Fatalf("decodeSitePSK: %v", err)
	}

	var mu sync.Mutex
	files := map[string][]byte{
		"/sandbox/existing.txt": []byte("already-here"),
		"/sandbox/resume.bin":   bytes.Repeat([]byte("R"), 48*1024),
	}
	uploads := map[string]*bytes.Buffer{}
	var maxUploadChunkSeen int
	var concurrentActive atomic.Int32
	var maxConcurrentSeen atomic.Int32
	var slowDownloadGate chan struct{}
	var chunk1Done chan struct{}
	var blockDownloadAtOffset atomic.Int64

	ts, _ := sessiontest.NewServer(t, psk, func(rctx context.Context, request map[string]any) map[string]any {
		nativeArgs, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		args := make(map[string][]byte, len(nativeArgs))
		for key, value := range nativeArgs {
			args[key] = []byte(ntlv.ScalarString(value))
		}
		if chunk, isBytes := nativeArgs["chunk"].([]byte); isBytes {
			args["chunk"] = chunk
		}
		action := string(args["action"])
		target := string(args["path"])

		if action == "download" {
			cur := concurrentActive.Add(1)
			for {
				prev := maxConcurrentSeen.Load()
				if cur <= prev || maxConcurrentSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer concurrentActive.Add(-1)

			off, _ := strconv.ParseInt(string(args["offset"]), 10, 64)
			if blkOff := blockDownloadAtOffset.Load(); blkOff > 0 && off >= blkOff {
				mu.Lock()
				doneCh := chunk1Done
				gate := slowDownloadGate
				mu.Unlock()
				if doneCh != nil {
					select {
					case doneCh <- struct{}{}:
					default:
					}
				}
				if gate != nil {
					select {
					case <-rctx.Done():
						return nil
					case <-gate:
					}
				}
			}
		}

		mu.Lock()
		defer mu.Unlock()
		var res map[string]any
		switch action {
		case "list", "read":
			data, exists := files[target]
			if !exists {
				res = map[string]any{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				res = map[string]any{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"offset":        []byte("0"),
					"next_offset":   []byte(strconv.Itoa(len(data))),
					"eof":           []byte("1"),
					"content":       data,
				}
			}
		case "upload":
			uid := string(args["upload_id"])
			if string(args["abort"]) == "1" {
				delete(uploads, uid)
				res = map[string]any{"ok": []byte("1"), "aborted": []byte("1")}
				break
			}
			chunk := args["chunk"]
			if len(chunk) > maxUploadChunkSeen {
				maxUploadChunkSeen = len(chunk)
			}
			buf, ok := uploads[uid]
			if !ok {
				buf = &bytes.Buffer{}
				uploads[uid] = buf
			}
			buf.Write(chunk)
			if string(args["is_last"]) != "1" {
				res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target), "received_bytes": []byte(strconv.Itoa(buf.Len()))}
			} else {
				data := append([]byte(nil), buf.Bytes()...)
				delete(uploads, uid)
				files[target] = data
				sum := sha256.Sum256(data)
				res = map[string]any{"ok": []byte("1"), "resolved_path": []byte(target), "sha256": []byte(hex.EncodeToString(sum[:]))}
			}
		case "download":
			data, exists := files[target]
			if !exists {
				res = map[string]any{"ok": []byte("0"), "error_code": []byte("path_not_found")}
				break
			}
			off, _ := strconv.Atoi(string(args["offset"]))
			reqSize, _ := strconv.Atoi(string(args["chunk_size"]))
			end := min(off+reqSize, len(data))
			chunk := data[off:end]
			eof := "0"
			if end >= len(data) {
				eof = "1"
			}
			res = map[string]any{
				"ok":            []byte("1"),
				"resolved_path": []byte(target),
				"file_size":     []byte(strconv.Itoa(len(data))),
				"mtime":         []byte("1700000001"),
				"chunk":         chunk,
				"chunk_len":     []byte(strconv.Itoa(len(chunk))),
				"eof":           []byte(eof),
			}
			if eof == "1" {
				sum := sha256.Sum256(data)
				res["sha256"] = []byte(hex.EncodeToString(sum[:]))
			}
		default:
			res = map[string]any{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		return map[string]any{"status": "ok", "runtime": "nodejs", "duration_ms": int64(2), "data": res}
	})

	if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{Endpoint: &ts.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := svc.ConfirmCredentialBinding(ctx, site.ID); err != nil {
		t.Fatalf("ConfirmCredentialBinding: %v", err)
	}

	// 1. PayloadSplitBytes acts as upper-bound cap on upload chunk sizing & records EffectiveSplitCapBytes.
	if _, err := svc.UpdateSiteWorkspacePreferences(ctx, site.ID, store.SiteWorkspacePreferences{
		Connection: &store.SiteConnectionPreferences{
			PayloadSplitBytes: 8192,
		},
		Files: &store.SiteFilesPreferences{
			Transfer: &store.SiteTransferPreferences{
				Enabled:                new(true),
				MaxConcurrentTransfers: new(4),
			},
		},
	}); err != nil {
		t.Fatalf("UpdateSiteWorkspacePreferences: %v", err)
	}

	stage1 := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(stage1, bytes.Repeat([]byte("S"), 20*1024), 0o600); err != nil {
		t.Fatalf("write stage1: %v", err)
	}
	t1, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/capped.bin",
		FileName:          "capped.bin",
		StagedFilePath:    stage1,
		TotalBytes:        20 * 1024,
		CreateParents:     true,
		Overwrite:         true,
		ChunkSize:         32 * 1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer capped: %v", err)
	}
	if t1.EffectiveSplitCapBytes != 8192 || t1.ChunkSize != 8192 {
		t.Fatalf("expected split cap 8192, got cap=%d chunk=%d", t1.EffectiveSplitCapBytes, t1.ChunkSize)
	}
	done1 := waitForTransferStatus(t, svc, site.ID, t1.ID, func(st TransferStatus) bool { return st == TransferStatusCompleted })
	if len(done1.ChunkEvents) < 3 {
		t.Fatalf("expected chunk telemetry events on completed transfer, got %d", len(done1.ChunkEvents))
	}
	mu.Lock()
	if maxUploadChunkSeen > 8192 {
		mu.Unlock()
		t.Fatalf("upload chunk exceeded PayloadSplitBytes cap: saw %d", maxUploadChunkSeen)
	}
	mu.Unlock()

	// 2. ConflictPolicy: skip & rename on remote upload.
	stageSkip := filepath.Join(t.TempDir(), "skip.txt")
	_ = os.WriteFile(stageSkip, []byte("new-data"), 0o600)
	tSkip, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/existing.txt",
		FileName:          "existing.txt",
		StagedFilePath:    stageSkip,
		TotalBytes:        8,
		ConflictPolicy:    ConflictSkip,
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil || tSkip.Status != TransferStatusCompleted || tSkip.ErrorCode != "skipped" {
		t.Fatalf("expected skipped upload task, got task=%+v err=%v", tSkip, err)
	}

	stageRen := filepath.Join(t.TempDir(), "ren.txt")
	_ = os.WriteFile(stageRen, []byte("renamed-data"), 0o600)
	tRen, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/existing.txt",
		FileName:          "existing.txt",
		StagedFilePath:    stageRen,
		TotalBytes:        12,
		ConflictPolicy:    ConflictRename,
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer rename: %v", err)
	}
	if tRen.RemotePath != "/sandbox/existing_1.txt" || tRen.FileName != "existing_1.txt" {
		t.Fatalf("expected renamed remote path /sandbox/existing_1.txt, got %q (%q)", tRen.RemotePath, tRen.FileName)
	}
	waitForTransferStatus(t, svc, site.ID, tRen.ID, func(st TransferStatus) bool { return st == TransferStatusCompleted })

	// 3. ConflictPolicy: rename on Workspace download.
	if err := os.WriteFile(filepath.Join(svc.DownloadsDir(), "existing.txt"), []byte("local-original"), 0o600); err != nil {
		t.Fatalf("seed local existing.txt: %v", err)
	}
	dlRen, err := svc.StartFileDownloadTransfer(ctx, AdminActor(), site.ID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/existing.txt",
		Destination:       TransferDestWorkspace,
		SaveAs:            "existing.txt",
		ConflictPolicy:    ConflictRename,
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer rename: %v", err)
	}
	if dlRen.SaveAs != "existing_1.txt" {
		t.Fatalf("expected local rename existing_1.txt, got %q", dlRen.SaveAs)
	}
	waitForTransferStatus(t, svc, site.ID, dlRen.ID, func(st TransferStatus) bool { return st == TransferStatusCompleted })

	// 4. Cross-restart checkpoint persistence (PersistPartOnRestart=true).
	mu.Lock()
	chunk1Done = make(chan struct{}, 1)
	slowDownloadGate = make(chan struct{})
	mu.Unlock()
	blockDownloadAtOffset.Store(16 * 1024)

	dlPersist, err := svc.StartFileDownloadTransfer(ctx, AdminActor(), site.ID, StartDownloadTransferInput{
		RemotePath:           "/sandbox/resume.bin",
		Destination:          TransferDestWorkspace,
		SaveAs:               "resume.bin",
		ChunkSize:            16 * 1024,
		ChecksumAlgorithm:    fsmanager.ChecksumSHA256,
		PersistPartOnRestart: true,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer persist: %v", err)
	}
	select {
	case <-chunk1Done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first chunk before shutdown")
	}

	// Shut down the service while the download is paused mid-flight.
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	blockDownloadAtOffset.Store(0)

	// Reopen the service from the same workspace and verify the task is resumable across restart.
	svc2, err := Open(Options{WorkspaceDir: ws, SkipLock: true})
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = svc2.Close() }()

	restored, err := svc2.GetFileTransfer(ctx, site.ID, dlPersist.ID)
	if err != nil {
		t.Fatalf("GetFileTransfer after restart: %v", err)
	}
	if restored.ErrorCode != "interrupted" || !restored.Resumable || restored.ResumeOffset < 16*1024 || !restored.CanRetry {
		t.Fatalf("expected resumable interrupted task after restart, got %+v", restored)
	}

	resumed, err := svc2.RetryFileTransfer(ctx, AdminActor(), site.ID, dlPersist.ID, RetryTransferInput{})
	if err != nil {
		t.Fatalf("RetryFileTransfer after restart: %v", err)
	}
	if resumed.ResumeOffset < 16*1024 {
		t.Fatalf("expected resumed offset >= 16384, got %d", resumed.ResumeOffset)
	}
	doneResumed := waitForTransferStatus(t, svc2, site.ID, dlPersist.ID, func(st TransferStatus) bool { return st == TransferStatusCompleted })
	if !doneResumed.ChecksumVerified {
		t.Fatalf("expected resumed download checksum verified, got %+v", doneResumed)
	}
	gotLocal, err := os.ReadFile(filepath.Join(svc2.DownloadsDir(), "resume.bin"))
	if err != nil || len(gotLocal) != 48*1024 {
		t.Fatalf("resumed local file mismatch: len=%d err=%v", len(gotLocal), err)
	}
}
