package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/fsmanager"
)

func TestAsyncTransferResumeFromFailedChunkRestartAndAutoRetry(t *testing.T) {
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "ResumeTransferSite", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := decodeSitePSK(site)
	if err != nil {
		t.Fatalf("decodeSitePSK: %v", err)
	}

	var mu sync.Mutex
	files := map[string][]byte{}
	staging := map[string][]byte{}
	abortedIDs := map[string]bool{}
	var uploadOffsets []int
	var downloadOffsets []int
	failUploadHardAt := -1
	failDownloadHardAt := -1
	failDownloadTimeoutOnceAt := -1

	ts, _ := sessiontest.NewServer(t, psk, func(_ context.Context, request map[string]any) map[string]any {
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

		mu.Lock()
		var res map[string][]byte
		switch action {
		case "upload":
			uid := string(args["upload_id"])
			switch {
			case string(args["abort"]) == "1":
				delete(staging, uid)
				abortedIDs[uid] = true
				res = map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
			case string(args["probe"]) == "1":
				if buf, exists := staging[uid]; exists {
					res = map[string][]byte{"ok": []byte("1"), "exists": []byte("1"), "received_bytes": []byte(strconv.Itoa(len(buf)))}
				} else {
					res = map[string][]byte{"ok": []byte("1"), "exists": []byte("0"), "received_bytes": []byte("0")}
				}
			default:
				off, _ := strconv.Atoi(string(args["offset"]))
				uploadOffsets = append(uploadOffsets, off)
				if failUploadHardAt >= 0 && off == failUploadHardAt {
					failUploadHardAt = -1
					res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("disk write interrupted")}
				} else {
					chunk := args["chunk"]
					if off == 0 {
						staging[uid] = append([]byte(nil), chunk...)
					} else {
						cur, exists := staging[uid]
						if !exists || len(cur) != off {
							res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_range"), "error_message": []byte("offset mismatch")}
							break
						}
						staging[uid] = append(cur, chunk...)
					}
					if string(args["is_last"]) != "1" {
						res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "received_bytes": []byte(strconv.Itoa(len(staging[uid])))}
					} else {
						data := append([]byte(nil), staging[uid]...)
						delete(staging, uid)
						sum := sha256.Sum256(data)
						got := hex.EncodeToString(sum[:])
						files[target] = data
						res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "checksum_algo": []byte("sha256"), "sha256": []byte(got), "checksum": []byte(got)}
					}
				}
			}
		case "download":
			data, exists := files[target]
			if !exists {
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				off, _ := strconv.Atoi(string(args["offset"]))
				cs, _ := strconv.Atoi(string(args["chunk_size"]))
				downloadOffsets = append(downloadOffsets, off)
				switch {
				case failDownloadTimeoutOnceAt >= 0 && off == failDownloadTimeoutOnceAt:
					failDownloadTimeoutOnceAt = -1
					res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("timeout"), "error_message": []byte("transient chunk timeout")}
				case failDownloadHardAt >= 0 && off == failDownloadHardAt:
					failDownloadHardAt = -1
					res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("disk read interrupted")}
				default:
					end := min(off+cs, len(data))
					eof := "0"
					res = map[string][]byte{
						"ok":            []byte("1"),
						"resolved_path": []byte(target),
						"file_size":     []byte(strconv.Itoa(len(data))),
						"mtime":         []byte("1700000100"),
						"chunk":         data[off:end],
					}
					if end >= len(data) {
						eof = "1"
						if string(args["with_sha256"]) == "1" {
							sum := sha256.Sum256(data)
							res["sha256"] = []byte(hex.EncodeToString(sum[:]))
						}
					}
					res["eof"] = []byte(eof)
				}
			}
		default:
			res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		mu.Unlock()

		return map[string]any{
			"status": "ok", "runtime": "node", "plugin_id": fsmanager.PluginID,
			"plugin_ver": fsmanager.PluginVer, "cache_mode": "vm_context",
			"duration_ms": int64(2), "data": ntlv.LegacyArgs(res),
		}
	})

	ep := ts.URL
	if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{Endpoint: &ep}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := svc.ConfirmCredentialBinding(ctx, site.ID); err != nil {
		t.Fatalf("ConfirmCredentialBinding: %v", err)
	}

	stageBytes := func(data []byte) string {
		dir, err := svc.TransferStagingDir()
		if err != nil {
			t.Fatalf("TransferStagingDir: %v", err)
		}
		f, err := os.CreateTemp(dir, "resume-up-*")
		if err != nil {
			t.Fatalf("CreateTemp: %v", err)
		}
		_, _ = f.Write(data)
		_ = f.Close()
		return f.Name()
	}

	payload := bytes.Repeat([]byte("async-resume-test!"), 290) // 5220 bytes -> 6 chunks at 1024B
	wantSHARaw := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(wantSHARaw[:])

	// 1. Upload fails at chunk 3 (offset 2048) -> checkpoint preserved -> Retry resumes from 2048 without resending 0/1024.
	mu.Lock()
	failUploadHardAt = 2048
	uploadOffsets = nil
	abortedIDs = map[string]bool{}
	mu.Unlock()

	upTask, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/resumed_up.bin",
		FileName:          "resumed_up.bin",
		StagedFilePath:    stageBytes(payload),
		TotalBytes:        int64(len(payload)),
		CreateParents:     true,
		Overwrite:         true,
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer: %v", err)
	}
	failedUp := waitForTransferStatus(t, svc, site.ID, upTask.ID, isTerminalTransferStatus)
	if failedUp.Status != TransferStatusFailed || !failedUp.CanRetry || !failedUp.Resumable || failedUp.ResumeOffset != 2048 || failedUp.TransferredBytes != 2048 {
		t.Fatalf("expected resumable failed upload at offset 2048, got %+v", failedUp)
	}
	mu.Lock()
	abortedAfterFail := len(abortedIDs)
	uploadOffsets = nil
	mu.Unlock()
	if abortedAfterFail != 0 {
		t.Fatalf("resumable upload failure must not abort remote staging part, aborted=%d", abortedAfterFail)
	}

	resumedQueued, err := svc.RetryFileTransfer(ctx, AdminActor(), site.ID, upTask.ID, RetryTransferInput{})
	if err != nil {
		t.Fatalf("RetryFileTransfer resume upload: %v", err)
	}
	if resumedQueued.ResumeOffset != 2048 && resumedQueued.Status != TransferStatusCompleted {
		t.Fatalf("expected resumed task to preserve ResumeOffset=2048, got %+v", resumedQueued)
	}
	doneUp := waitForTransferStatus(t, svc, site.ID, upTask.ID, isTerminalTransferStatus)
	if doneUp.Status != TransferStatusCompleted || doneUp.SHA256 != wantSHA || doneUp.CompletedChunks != 6 || doneUp.Resumable {
		t.Fatalf("resumed upload did not complete cleanly: %+v", doneUp)
	}
	mu.Lock()
	resumedUpOffsets := append([]int(nil), uploadOffsets...)
	mu.Unlock()
	if len(resumedUpOffsets) != 4 || resumedUpOffsets[0] != 2048 {
		t.Fatalf("expected resumed upload to send only offsets >= 2048, got %v", resumedUpOffsets)
	}

	// 2. Upload fails at offset 2048 -> Restart=true aborts old remote part and starts from offset 0.
	mu.Lock()
	failUploadHardAt = 2048
	uploadOffsets = nil
	abortedIDs = map[string]bool{}
	mu.Unlock()
	upRestart, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/restarted_up.bin",
		FileName:          "restarted_up.bin",
		StagedFilePath:    stageBytes(payload),
		TotalBytes:        int64(len(payload)),
		CreateParents:     true,
		Overwrite:         true,
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer restart: %v", err)
	}
	failedRestart := waitForTransferStatus(t, svc, site.ID, upRestart.ID, isTerminalTransferStatus)
	if !failedRestart.Resumable || failedRestart.ResumeOffset != 2048 {
		t.Fatalf("expected resumable failed upload before restart, got %+v", failedRestart)
	}
	mu.Lock()
	uploadOffsets = nil
	mu.Unlock()
	if _, err := svc.RetryFileTransfer(ctx, AdminActor(), site.ID, upRestart.ID, RetryTransferInput{Restart: true}); err != nil {
		t.Fatalf("RetryFileTransfer restart=true: %v", err)
	}
	doneRestart := waitForTransferStatus(t, svc, site.ID, upRestart.ID, isTerminalTransferStatus)
	if doneRestart.Status != TransferStatusCompleted || doneRestart.SHA256 != wantSHA {
		t.Fatalf("restarted upload failed: %+v", doneRestart)
	}
	mu.Lock()
	restartOffsets := append([]int(nil), uploadOffsets...)
	mu.Unlock()
	if len(restartOffsets) != 6 || restartOffsets[0] != 0 {
		t.Fatalf("expected restart=true upload from offset 0, got %v", restartOffsets)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		nAborted := len(abortedIDs)
		mu.Unlock()
		if nAborted > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(abortedIDs) == 0 {
		mu.Unlock()
		t.Fatal("expected restart=true to abort previous remote staging upload")
	}
	mu.Unlock()

	// 3. Download fails at offset 2048 -> checkpoint & part preserved -> Retry resumes from 2048 + auto-retries transient timeout at 3072.
	mu.Lock()
	failDownloadHardAt = 2048
	failDownloadTimeoutOnceAt = -1
	downloadOffsets = nil
	mu.Unlock()
	dlTask, err := svc.StartFileDownloadTransfer(ctx, AdminActor(), site.ID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/resumed_up.bin",
		Destination:       TransferDestWorkspace,
		SaveAs:            "resumed_dl.bin",
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer: %v", err)
	}
	failedDl := waitForTransferStatus(t, svc, site.ID, dlTask.ID, isTerminalTransferStatus)
	if failedDl.Status != TransferStatusFailed || !failedDl.CanRetry || !failedDl.Resumable || failedDl.ResumeOffset != 2048 {
		t.Fatalf("expected resumable failed download at offset 2048, got %+v", failedDl)
	}

	mu.Lock()
	downloadOffsets = nil
	failDownloadTimeoutOnceAt = 3072
	mu.Unlock()
	if _, err := svc.RetryFileTransfer(ctx, AdminActor(), site.ID, dlTask.ID, RetryTransferInput{}); err != nil {
		t.Fatalf("RetryFileTransfer resume download: %v", err)
	}
	doneDl := waitForTransferStatus(t, svc, site.ID, dlTask.ID, isTerminalTransferStatus)
	if doneDl.Status != TransferStatusCompleted || doneDl.SHA256 != wantSHA || doneDl.RetryCount < 1 || doneDl.Resumable {
		t.Fatalf("resumed download completion mismatch: %+v", doneDl)
	}
	gotLocal, err := os.ReadFile(doneDl.LocalPath)
	if err != nil || !bytes.Equal(gotLocal, payload) {
		t.Fatalf("resumed download local bytes mismatch: len=%d err=%v", len(gotLocal), err)
	}
	mu.Lock()
	resumedDlOffsets := append([]int(nil), downloadOffsets...)
	mu.Unlock()
	if len(resumedDlOffsets) == 0 || resumedDlOffsets[0] != 2048 {
		t.Fatalf("expected resumed download to start at offset 2048, got %v", resumedDlOffsets)
	}
	for _, off := range resumedDlOffsets {
		if off < 2048 {
			t.Fatalf("resumed download must not re-fetch offset %d < 2048: %v", off, resumedDlOffsets)
		}
	}

	// 4. Deleting a failed resumable upload task aborts its orphaned remote upload staging file.
	mu.Lock()
	failUploadHardAt = 1024
	abortedIDs = map[string]bool{}
	mu.Unlock()
	orphanTask, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/orphan_up.bin",
		FileName:          "orphan_up.bin",
		StagedFilePath:    stageBytes(payload),
		TotalBytes:        int64(len(payload)),
		CreateParents:     true,
		Overwrite:         true,
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer orphan: %v", err)
	}
	failedOrphan := waitForTransferStatus(t, svc, site.ID, orphanTask.ID, isTerminalTransferStatus)
	if !failedOrphan.Resumable || failedOrphan.ResumeOffset != 1024 {
		t.Fatalf("expected resumable failed orphan upload, got %+v", failedOrphan)
	}
	if err := svc.DeleteFileTransfer(ctx, site.ID, orphanTask.ID); err != nil {
		t.Fatalf("DeleteFileTransfer orphan: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		nAborted := len(abortedIDs)
		mu.Unlock()
		if nAborted > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(abortedIDs) == 0 {
		mu.Unlock()
		t.Fatal("expected deleting failed resumable upload to abort remote staging part")
	}
	mu.Unlock()
}
