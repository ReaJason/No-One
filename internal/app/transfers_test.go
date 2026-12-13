package app

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/fsmanager"
	"noone/internal/nnep"
	"noone/internal/secrets"
)

func waitForTransferStatus(t *testing.T, svc *Service, siteID, taskID string, match func(TransferStatus) bool) *FileTransferTask {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, err := svc.GetFileTransfer(context.Background(), siteID, taskID)
		if err != nil {
			t.Fatalf("GetFileTransfer(%s): %v", taskID, err)
		}
		if match(task.Status) {
			return task
		}
		time.Sleep(15 * time.Millisecond)
	}
	task, _ := svc.GetFileTransfer(context.Background(), siteID, taskID)
	t.Fatalf("timed out waiting for transfer %s, last state=%+v", taskID, task)
	return nil
}

func TestAsyncFileTransfersLifecycleCancelRetryAndChecksums(t *testing.T) {
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "TransferTest", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := sec.Get(site.CredentialRef)
	if err != nil {
		t.Fatalf("get psk: %v", err)
	}
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	var mu sync.Mutex
	files := map[string][]byte{}
	uploads := map[string]*bytes.Buffer{}
	abortedUploads := map[string]bool{}
	var blockUploadChunk2 chan struct{}
	var chunk2Arrived chan struct{}
	failUploadOnce := false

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
		if string(reqKV["op"]) == nnep.OpPluginLoad {
			wire, _ := nnep.PackFrame(keys, true, map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(nnep.CacheModeVMContext),
			}, uint32(time.Now().Unix()), nil)
			_, _ = w.Write(wire)
			return
		}
		args, _ := nnep.DecodeKV(reqKV["args"])
		action := string(args["action"])
		target := string(args["path"])

		mu.Lock()
		blk := blockUploadChunk2
		arrived := chunk2Arrived
		mu.Unlock()

		if action == "upload" && string(args["offset"]) != "0" && string(args["abort"]) != "1" && blk != nil {
			select {
			case arrived <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				return
			case <-blk:
			}
		}

		mu.Lock()
		var res map[string][]byte
		switch action {
		case "upload":
			uid := string(args["upload_id"])
			if string(args["abort"]) == "1" {
				delete(uploads, uid)
				abortedUploads[uid] = true
				res = map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
			} else if failUploadOnce && string(args["is_last"]) == "1" {
				failUploadOnce = false
				delete(uploads, uid)
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("transient disk error")}
			} else {
				buf, ok := uploads[uid]
				if !ok {
					buf = &bytes.Buffer{}
					uploads[uid] = buf
				}
				buf.Write(args["chunk"])
				if string(args["is_last"]) != "1" {
					res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target)}
				} else {
					data := append([]byte(nil), buf.Bytes()...)
					delete(uploads, uid)
					algo := string(args["checksum_algo"])
					switch algo {
					case "none":
						files[target] = data
						res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "checksum_algo": []byte("none")}
					case "md5":
						sum := md5.Sum(data)
						got := hex.EncodeToString(sum[:])
						files[target] = data
						res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "checksum_algo": []byte("md5"), "md5": []byte(got), "checksum": []byte(got)}
					default:
						sum := sha256.Sum256(data)
						got := hex.EncodeToString(sum[:])
						files[target] = data
						res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "checksum_algo": []byte("sha256"), "sha256": []byte(got), "checksum": []byte(got)}
					}
				}
			}
		case "download":
			data, ok := files[target]
			if !ok {
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				off, _ := strconv.Atoi(string(args["offset"]))
				cs, _ := strconv.Atoi(string(args["chunk_size"]))
				end := off + cs
				if end > len(data) {
					end = len(data)
				}
				eof := "0"
				res = map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"mtime":         []byte("1700000010"),
					"chunk":         data[off:end],
				}
				if end >= len(data) {
					eof = "1"
					if string(args["with_sha256"]) == "1" {
						sum := sha256.Sum256(data)
						res["sha256"] = []byte(hex.EncodeToString(sum[:]))
					}
					if string(args["with_md5"]) == "1" {
						sum := md5.Sum(data)
						res["md5"] = []byte(hex.EncodeToString(sum[:]))
					}
				}
				res["eof"] = []byte(eof)
			}
		default:
			res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		mu.Unlock()

		resBytes, _ := nnep.EncodeKV(res)
		wire, _ := nnep.PackFrame(keys, true, map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"plugin_id":   []byte(fsmanager.PluginID),
			"plugin_ver":  []byte(fsmanager.PluginVer),
			"cache_mode":  []byte(nnep.CacheModeVMContext),
			"duration_ms": []byte("2"),
			"result":      resBytes,
		}, uint32(time.Now().Unix()), nil)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	defer ts.Close()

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
		f, err := os.CreateTemp(dir, "up-test-*")
		if err != nil {
			t.Fatalf("CreateTemp: %v", err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatalf("Write: %v", err)
		}
		_ = f.Close()
		return f.Name()
	}

	// 1. Async upload with MD5 and 1024B chunks
	payload := bytes.Repeat([]byte("async-upload-md5!"), 300) // 5100 bytes -> 5 chunks
	wantMD5Raw := md5.Sum(payload)
	wantMD5 := hex.EncodeToString(wantMD5Raw[:])
	staged1 := stageBytes(payload)
	upTask, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/async_md5.bin",
		FileName:          "async_md5.bin",
		StagedFilePath:    staged1,
		TotalBytes:        int64(len(payload)),
		CreateParents:     true,
		Overwrite:         true,
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumMD5,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer: %v", err)
	}
	doneUp := waitForTransferStatus(t, svc, site.ID, upTask.ID, func(st TransferStatus) bool {
		return isTerminalTransferStatus(st)
	})
	if doneUp.Status != TransferStatusCompleted || doneUp.CompletedChunks != 5 || doneUp.MD5 != wantMD5 || !doneUp.ChecksumVerified {
		t.Fatalf("unexpected upload completion: %+v", doneUp)
	}
	if _, statErr := os.Stat(staged1); !os.IsNotExist(statErr) {
		t.Fatalf("expected upload staged file to be removed after completion, err=%v", statErr)
	}

	// 2. Async download to browser staging with ChecksumNone + artifact export
	dlBrowser, err := svc.StartFileDownloadTransfer(ctx, AdminActor(), site.ID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/async_md5.bin",
		Destination:       TransferDestBrowser,
		SaveAs:            "async_md5.bin",
		ChunkSize:         2048,
		ChecksumAlgorithm: fsmanager.ChecksumNone,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer browser: %v", err)
	}
	doneDlBrowser := waitForTransferStatus(t, svc, site.ID, dlBrowser.ID, isTerminalTransferStatus)
	if doneDlBrowser.Status != TransferStatusCompleted || doneDlBrowser.ChecksumVerified || doneDlBrowser.CompletedChunks != 3 || !doneDlBrowser.ArtifactAvailable {
		t.Fatalf("unexpected browser download completion: %+v", doneDlBrowser)
	}
	art, err := svc.GetFileTransferArtifact(ctx, site.ID, doneDlBrowser.ID)
	if err != nil {
		t.Fatalf("GetFileTransferArtifact: %v", err)
	}
	gotArt, err := os.ReadFile(art.Path)
	if err != nil || !bytes.Equal(gotArt, payload) {
		t.Fatalf("artifact content mismatch: len=%d err=%v", len(gotArt), err)
	}

	// 3. Async download to workspace with MD5
	dlWs, err := svc.StartFileDownloadTransfer(ctx, AdminActor(), site.ID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/async_md5.bin",
		Destination:       TransferDestWorkspace,
		SaveAs:            "ws_copy.bin",
		ChunkSize:         1536,
		ChecksumAlgorithm: fsmanager.ChecksumMD5,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer workspace: %v", err)
	}
	doneDlWs := waitForTransferStatus(t, svc, site.ID, dlWs.ID, isTerminalTransferStatus)
	if doneDlWs.Status != TransferStatusCompleted || doneDlWs.MD5 != wantMD5 || !doneDlWs.ChecksumVerified || doneDlWs.LocalPath == "" {
		t.Fatalf("unexpected workspace download completion: %+v", doneDlWs)
	}
	gotWs, err := os.ReadFile(doneDlWs.LocalPath)
	if err != nil || !bytes.Equal(gotWs, payload) {
		t.Fatalf("workspace download content mismatch: err=%v", err)
	}

	// 4. Failed upload keeps staging payload so retry with updated chunk size & SHA-256 succeeds
	mu.Lock()
	failUploadOnce = true
	mu.Unlock()
	stagedRetry := stageBytes(payload)
	retryTask, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/retry_target.bin",
		FileName:          "retry_target.bin",
		StagedFilePath:    stagedRetry,
		TotalBytes:        int64(len(payload)),
		CreateParents:     true,
		Overwrite:         true,
		ChunkSize:         2048,
		ChecksumAlgorithm: fsmanager.ChecksumMD5,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer retry candidate: %v", err)
	}
	failedTask := waitForTransferStatus(t, svc, site.ID, retryTask.ID, isTerminalTransferStatus)
	if failedTask.Status != TransferStatusFailed || !failedTask.CanRetry {
		t.Fatalf("expected failed retryable task, got %+v", failedTask)
	}
	newChunk := 4096
	newAlgo := fsmanager.ChecksumSHA256
	requeued, err := svc.RetryFileTransfer(ctx, AdminActor(), site.ID, retryTask.ID, RetryTransferInput{
		ChunkSize:         &newChunk,
		ChecksumAlgorithm: &newAlgo,
	})
	if err != nil {
		t.Fatalf("RetryFileTransfer: %v", err)
	}
	if requeued.ChunkSize != 4096 || requeued.ChecksumAlgorithm != fsmanager.ChecksumSHA256 {
		t.Fatalf("retry did not apply updated options: %+v", requeued)
	}
	doneRetry := waitForTransferStatus(t, svc, site.ID, retryTask.ID, isTerminalTransferStatus)
	wantSHARaw := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(wantSHARaw[:])
	if doneRetry.Status != TransferStatusCompleted || doneRetry.SHA256 != wantSHA || doneRetry.CompletedChunks != 2 {
		t.Fatalf("retried upload completion mismatch: %+v", doneRetry)
	}

	// 5. Mid-flight cancel aborts immediately and sends remote abort=1 cleanup
	mu.Lock()
	blockUploadChunk2 = make(chan struct{})
	chunk2Arrived = make(chan struct{}, 1)
	mu.Unlock()
	stagedCancel := stageBytes(payload)
	cancelTask, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/cancel_target.bin",
		FileName:          "cancel_target.bin",
		StagedFilePath:    stagedCancel,
		TotalBytes:        int64(len(payload)),
		CreateParents:     true,
		Overwrite:         true,
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer cancel candidate: %v", err)
	}
	select {
	case <-chunk2Arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chunk 2 to arrive")
	}
	canceledSnap, err := svc.CancelFileTransfer(ctx, AdminActor(), site.ID, cancelTask.ID)
	if err != nil {
		t.Fatalf("CancelFileTransfer: %v", err)
	}
	if canceledSnap.Status != TransferStatusCanceled {
		t.Fatalf("expected canceled status immediately, got %+v", canceledSnap)
	}
	mu.Lock()
	close(blockUploadChunk2)
	blockUploadChunk2 = nil
	mu.Unlock()
	// Wait briefly for detached worker cleanup to finish and send abort=1
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		nAborted := len(abortedUploads)
		mu.Unlock()
		if nAborted > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	nAborted := len(abortedUploads)
	mu.Unlock()
	if nAborted == 0 {
		t.Fatal("expected canceled upload to send remote abort=1 cleanup")
	}

	// 6. List, filter, delete single, clear finished
	listed, err := svc.ListFileTransfers(ctx, site.ID, "download", "")
	if err != nil {
		t.Fatalf("ListFileTransfers: %v", err)
	}
	if len(listed.Transfers) != 2 || listed.Summary.Total != 5 || listed.Summary.Completed != 4 || listed.Summary.Canceled != 1 {
		t.Fatalf("unexpected list/summary: len=%d summary=%+v", len(listed.Transfers), listed.Summary)
	}
	if err := svc.DeleteFileTransfer(ctx, site.ID, cancelTask.ID); err != nil {
		t.Fatalf("DeleteFileTransfer: %v", err)
	}
	if _, statErr := os.Stat(stagedCancel); !os.IsNotExist(statErr) {
		t.Fatalf("expected deleted canceled upload staging file to be removed, err=%v", statErr)
	}
	cleared, err := svc.ClearFinishedFileTransfers(ctx, site.ID)
	if err != nil || cleared != 4 {
		t.Fatalf("ClearFinishedFileTransfers = %d, %v (want 4)", cleared, err)
	}
}

func TestAsyncFileTransfersCancelRetryRaceArchiveAndCarrierLimits(t *testing.T) {
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()

	// 1. Non-body TrafficProfile rejects oversized chunk_size before queueing
	headerProfile := nnep.TrafficProfile{
		ID:   "header-test",
		Name: "Header Carrier",
		Request: nnep.RequestSpec{
			Method:   "POST",
			Encoding: nnep.EncodingBase64URL,
			Carrier:  nnep.CarrierSpec{Type: nnep.CarrierHeader, FieldName: "X-Data"},
		},
		Response: nnep.ResponseSpec{
			StatusCode:  200,
			ContentType: "application/octet-stream",
			Encoding:    nnep.EncodingBase64,
			Carrier:     nnep.CarrierSpec{Type: nnep.CarrierRawBody},
		},
	}
	if _, err := svc.CreateTrafficProfile(ctx, headerProfile); err != nil {
		t.Fatalf("CreateTrafficProfile: %v", err)
	}
	siteHeader, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "HeaderCarrierSite",
		Runtime:          "nodejs",
		TrafficProfileID: headerProfile.ID,
	})
	if err != nil {
		t.Fatalf("CreateSite header: %v", err)
	}
	epDummy := "http://127.0.0.1:1"
	if _, err := svc.UpdateSite(ctx, siteHeader.ID, UpdateSiteInput{Endpoint: &epDummy}); err != nil {
		t.Fatalf("UpdateSite header: %v", err)
	}
	if _, err := svc.ConfirmCredentialBinding(ctx, siteHeader.ID); err != nil {
		t.Fatalf("ConfirmCredentialBinding header: %v", err)
	}
	dir, err := svc.TransferStagingDir()
	if err != nil {
		t.Fatalf("TransferStagingDir: %v", err)
	}
	stageHeader := filepath.Join(dir, "header-stage.bin")
	if err := os.WriteFile(stageHeader, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write stageHeader: %v", err)
	}
	_, err = svc.StartFileUploadTransfer(ctx, AdminActor(), siteHeader.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/h.bin",
		FileName:          "h.bin",
		StagedFilePath:    stageHeader,
		TotalBytes:        5,
		Overwrite:         true,
		ChunkSize:         8192,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	var te *nnep.TransportError
	if !errors.As(err, &te) || te.Code != nnep.TransportErrPayloadExceedsCarrierLimit {
		t.Fatalf("expected payload_exceeds_carrier_limit for header carrier, got %v", err)
	}
	if _, statErr := os.Stat(stageHeader); !os.IsNotExist(statErr) {
		t.Fatalf("expected rejected upload staging file to be cleaned up, err=%v", statErr)
	}

	// 2. Setup live NNEP site for cancel/retry race, same-path download serialization, archive & delete
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "RaceSite", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := sec.Get(site.CredentialRef)
	if err != nil {
		t.Fatalf("sec.Get: %v", err)
	}
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	var mu sync.Mutex
	files := map[string][]byte{
		"/sandbox/same_dl.bin": bytes.Repeat([]byte("download-serialize-"), 150),
	}
	uploads := map[string]*bytes.Buffer{}
	abortedIDs := map[string]bool{}
	var blockChunk0 chan struct{}
	var chunk0Arrived chan struct{}
	var blockDownload chan struct{}
	var dlArrived chan struct{}
	var concurrentDownloads atomic.Int32
	var maxConcurrentDownloads atomic.Int32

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
		if string(reqKV["op"]) == nnep.OpPluginLoad {
			wire, _ := nnep.PackFrame(keys, true, map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(nnep.CacheModeVMContext),
			}, uint32(time.Now().Unix()), nil)
			_, _ = w.Write(wire)
			return
		}
		args, _ := nnep.DecodeKV(reqKV["args"])
		action := string(args["action"])
		target := string(args["path"])

		mu.Lock()
		blk0 := blockChunk0
		arr0 := chunk0Arrived
		blkDl := blockDownload
		arrDl := dlArrived
		mu.Unlock()

		if action == "upload" && string(args["abort"]) != "1" && string(args["offset"]) == "0" && blk0 != nil {
			select {
			case arr0 <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				return
			case <-blk0:
			}
		}
		if action == "download" {
			cur := concurrentDownloads.Add(1)
			for {
				prev := maxConcurrentDownloads.Load()
				if cur <= prev || maxConcurrentDownloads.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer concurrentDownloads.Add(-1)
			if blkDl != nil {
				select {
				case arrDl <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
					return
				case <-blkDl:
				}
			}
		}

		mu.Lock()
		var res map[string][]byte
		switch action {
		case "read":
			data, ok := files[target]
			if !ok {
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("path_not_found")}
			} else {
				res = map[string][]byte{
					"ok":            []byte("1"),
					"resolved_path": []byte(target),
					"file_size":     []byte(strconv.Itoa(len(data))),
					"offset":        []byte("0"),
					"next_offset":   []byte("1"),
					"eof":           []byte("1"),
					"is_binary":     []byte("0"),
					"encoding":      []byte("utf-8"),
					"content":       data[:1],
				}
			}
		case "upload":
			uid := string(args["upload_id"])
			if string(args["abort"]) == "1" {
				delete(uploads, uid)
				abortedIDs[uid] = true
				res = map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
			} else {
				buf, ok := uploads[uid]
				if !ok {
					buf = &bytes.Buffer{}
					uploads[uid] = buf
				}
				buf.Write(args["chunk"])
				if string(args["is_last"]) != "1" {
					res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target)}
				} else {
					data := append([]byte(nil), buf.Bytes()...)
					delete(uploads, uid)
					files[target] = data
					sum := sha256.Sum256(data)
					got := hex.EncodeToString(sum[:])
					res = map[string][]byte{"ok": []byte("1"), "resolved_path": []byte(target), "sha256": []byte(got), "checksum": []byte(got), "checksum_algo": []byte("sha256")}
				}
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
					"mtime":         []byte("1700000010"),
					"chunk":         data,
					"eof":           []byte("1"),
					"sha256":        []byte(hex.EncodeToString(sum[:])),
				}
			}
		default:
			res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("invalid_action")}
		}
		mu.Unlock()

		resBytes, _ := nnep.EncodeKV(res)
		wire, _ := nnep.PackFrame(keys, true, map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"plugin_id":   []byte(fsmanager.PluginID),
			"plugin_ver":  []byte(fsmanager.PluginVer),
			"cache_mode":  []byte(nnep.CacheModeVMContext),
			"duration_ms": []byte("2"),
			"result":      resBytes,
		}, uint32(time.Now().Unix()), nil)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	defer ts.Close()

	ep := ts.URL
	if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{Endpoint: &ep}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := svc.ConfirmCredentialBinding(ctx, site.ID); err != nil {
		t.Fatalf("ConfirmCredentialBinding: %v", err)
	}

	stageBytes := func(data []byte) string {
		f, err := os.CreateTemp(dir, "race-up-*")
		if err != nil {
			t.Fatalf("CreateTemp: %v", err)
		}
		_, _ = f.Write(data)
		_ = f.Close()
		return f.Name()
	}

	// 2a. Cancel while chunk 0 is in-flight -> immediately returns CanRetry=true & FinishedAt, sends abort=1,
	//     and immediate RetryFileTransfer waits cleanly for old worker exit and succeeds without race.
	mu.Lock()
	blockChunk0 = make(chan struct{})
	chunk0Arrived = make(chan struct{}, 1)
	mu.Unlock()
	payload := bytes.Repeat([]byte("chunk0-cancel-"), 200)
	st1 := stageBytes(payload)
	t1, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/c0.bin",
		FileName:          "c0.bin",
		StagedFilePath:    st1,
		TotalBytes:        int64(len(payload)),
		CreateParents:     true,
		Overwrite:         false,
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer c0: %v", err)
	}
	select {
	case <-chunk0Arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chunk 0")
	}
	canceledSnap, err := svc.CancelFileTransfer(ctx, AdminActor(), site.ID, t1.ID)
	if err != nil {
		t.Fatalf("CancelFileTransfer: %v", err)
	}
	if canceledSnap.Status != TransferStatusCanceled || !canceledSnap.CanRetry || canceledSnap.FinishedAt == "" || canceledSnap.SpeedBytesPerSec != 0 {
		t.Fatalf("cancel snapshot missing immediate CanRetry/FinishedAt: %+v", canceledSnap)
	}

	// Unblock chunk 0 and immediately retry on the same task ID
	mu.Lock()
	close(blockChunk0)
	blockChunk0 = nil
	mu.Unlock()

	if _, err := svc.RetryFileTransfer(ctx, AdminActor(), site.ID, t1.ID, RetryTransferInput{}); err != nil {
		t.Fatalf("immediate RetryFileTransfer after cancel: %v", err)
	}
	doneT1 := waitForTransferStatus(t, svc, site.ID, t1.ID, isTerminalTransferStatus)
	if doneT1.Status != TransferStatusCompleted {
		t.Fatalf("retried c0 task status = %+v, want completed", doneT1)
	}
	mu.Lock()
	abortedCount := len(abortedIDs)
	mu.Unlock()
	if abortedCount == 0 {
		t.Fatal("expected chunk-0-in-flight cancel to still emit remote abort=1")
	}

	// 2b. RetryFileTransfer on overwrite=false upload rejects if remote target now exists
	mu.Lock()
	blockChunk0 = make(chan struct{})
	chunk0Arrived = make(chan struct{}, 1)
	mu.Unlock()
	st2 := stageBytes([]byte("second"))
	t2, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/conflict_on_retry.bin",
		FileName:          "conflict_on_retry.bin",
		StagedFilePath:    st2,
		TotalBytes:        6,
		CreateParents:     true,
		Overwrite:         false,
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer t2: %v", err)
	}
	select {
	case <-chunk0Arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for t2 chunk 0")
	}
	if _, err := svc.CancelFileTransfer(ctx, AdminActor(), site.ID, t2.ID); err != nil {
		t.Fatalf("CancelFileTransfer t2: %v", err)
	}
	mu.Lock()
	close(blockChunk0)
	blockChunk0 = nil
	files["/sandbox/conflict_on_retry.bin"] = []byte("created-meanwhile")
	mu.Unlock()
	_, err = svc.RetryFileTransfer(ctx, AdminActor(), site.ID, t2.ID, RetryTransferInput{})
	var fe *fsmanager.Error
	if !errors.As(err, &fe) || fe.Code != "already_exists" {
		t.Fatalf("RetryFileTransfer overwrite=false conflict = %v, want already_exists", err)
	}

	// 2c. Two workspace downloads targeting the same local save_as path serialize (max concurrent == 1)
	mu.Lock()
	blockDownload = make(chan struct{})
	dlArrived = make(chan struct{}, 2)
	mu.Unlock()
	maxConcurrentDownloads.Store(0)
	dl1, err := svc.StartFileDownloadTransfer(ctx, AdminActor(), site.ID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/same_dl.bin",
		Destination:       TransferDestWorkspace,
		SaveAs:            "shared_target.bin",
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer dl1: %v", err)
	}
	select {
	case <-dlArrived:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for dl1")
	}
	dl2, err := svc.StartFileDownloadTransfer(ctx, AdminActor(), site.ID, StartDownloadTransferInput{
		RemotePath:        "/sandbox/same_dl.bin",
		Destination:       TransferDestWorkspace,
		SaveAs:            "shared_target.bin",
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileDownloadTransfer dl2: %v", err)
	}
	if dl2.Status != TransferStatusQueued {
		t.Fatalf("expected second same-path workspace download to remain queued while first runs, got %s", dl2.Status)
	}
	mu.Lock()
	close(blockDownload)
	blockDownload = nil
	mu.Unlock()
	doneDl1 := waitForTransferStatus(t, svc, site.ID, dl1.ID, isTerminalTransferStatus)
	doneDl2 := waitForTransferStatus(t, svc, site.ID, dl2.ID, isTerminalTransferStatus)
	if doneDl1.Status != TransferStatusCompleted || doneDl2.Status != TransferStatusCompleted {
		t.Fatalf("same-path serialized downloads failed: dl1=%+v dl2=%+v", doneDl1, doneDl2)
	}
	if maxConcurrentDownloads.Load() > 1 {
		t.Fatalf("same-path workspace downloads overlapped: maxConcurrent=%d", maxConcurrentDownloads.Load())
	}

	// 2d. ArchiveSite cancels active transfers; DeleteSite waits for workers and cleans staging files
	mu.Lock()
	blockChunk0 = make(chan struct{})
	chunk0Arrived = make(chan struct{}, 1)
	mu.Unlock()
	stArch := stageBytes([]byte("arch-payload"))
	archTask, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
		RemotePath:        "/sandbox/archive_cancel.bin",
		FileName:          "archive_cancel.bin",
		StagedFilePath:    stArch,
		TotalBytes:        12,
		CreateParents:     true,
		Overwrite:         true,
		ChunkSize:         1024,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	})
	if err != nil {
		t.Fatalf("StartFileUploadTransfer archTask: %v", err)
	}
	select {
	case <-chunk0Arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for archTask chunk 0")
	}
	if _, err := svc.ArchiveSite(ctx, site.ID); err != nil {
		t.Fatalf("ArchiveSite: %v", err)
	}
	mu.Lock()
	close(blockChunk0)
	blockChunk0 = nil
	mu.Unlock()
	archSnap := waitForTransferStatus(t, svc, site.ID, archTask.ID, isTerminalTransferStatus)
	if archSnap.Status != TransferStatusCanceled {
		t.Fatalf("expected ArchiveSite to cancel running transfer, got %+v", archSnap)
	}
	if err := svc.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	if _, statErr := os.Stat(stArch); !os.IsNotExist(statErr) {
		t.Fatalf("expected DeleteSite pruneSite to remove staging file %s, err=%v", stArch, statErr)
	}
}
