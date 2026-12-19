package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/fsmanager"
)

func TestTransfersStateMachineRandomInterleaving(t *testing.T) {
	seeds := []uint64{11, 23, 37}
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			runTransfersStateMachineSeed(t, seed)
		})
	}
}

func runTransfersStateMachineSeed(t *testing.T, seed uint64) {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, seed^0x517cc1b727220a95))

	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: fmt.Sprintf("SM-%d", seed), Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := decodeSitePSK(site)
	if err != nil {
		t.Fatalf("decodeSitePSK: %v", err)
	}

	var mu sync.Mutex
	files := map[string][]byte{}
	uploads := map[string]*bytes.Buffer{}
	failOnceKeys := map[string]bool{}

	// Seed deterministic remote files for download tasks.
	remoteFixtures := map[string][]byte{}
	for i := range 3 {
		remotePath := fmt.Sprintf("/sandbox/remote_%d.bin", i)
		size := (24 + i*16) * 1024
		buf := make([]byte, size)
		for j := range buf {
			buf[j] = byte((seed + uint64(i)*19 + uint64(j)*13) & 0xff)
		}
		files[remotePath] = buf
		remoteFixtures[remotePath] = buf
		if rng.IntN(2) == 0 {
			failOnceKeys["dl:"+remotePath] = true
		}
	}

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

		// Brief bounded jitter to force real overlap between concurrent workers and cancel/query calls.
		select {
		case <-rctx.Done():
			return nil
		case <-time.After(3 * time.Millisecond):
		}

		mu.Lock()
		defer mu.Unlock()

		var res map[string][]byte
		switch action {
		case "stat":
			if data, exists := files[target]; exists {
				res = map[string][]byte{
					"ok":     []byte("1"),
					"exists": []byte("1"),
					"type":   []byte("file"),
					"size":   []byte(strconv.Itoa(len(data))),
				}
			} else {
				res = map[string][]byte{"ok": []byte("1"), "exists": []byte("0")}
			}
		case "upload":
			uid := string(args["upload_id"])
			offset, _ := strconv.Atoi(string(args["offset"]))
			switch {
			case string(args["abort"]) == "1":
				delete(uploads, uid)
				res = map[string][]byte{"ok": []byte("1"), "aborted": []byte("1")}
			case offset > 0 && failOnceKeys["ul:"+target]:
				delete(failOnceKeys, "ul:"+target)
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("injected transient upload error")}
			default:
				buf, exists := uploads[uid]
				if !exists {
					buf = &bytes.Buffer{}
					uploads[uid] = buf
				}
				if offset < buf.Len() {
					buf.Truncate(offset)
				}
				buf.Write(args["chunk"])
				written := buf.Len()
				if string(args["is_last"]) == "1" {
					data := append([]byte(nil), buf.Bytes()...)
					files[target] = data
					delete(uploads, uid)
					sum := sha256.Sum256(data)
					res = map[string][]byte{
						"ok":       []byte("1"),
						"written":  []byte(strconv.Itoa(written)),
						"complete": []byte("1"),
						"sha256":   []byte(hex.EncodeToString(sum[:])),
					}
				} else {
					res = map[string][]byte{
						"ok":       []byte("1"),
						"written":  []byte(strconv.Itoa(written)),
						"complete": []byte("0"),
					}
				}
			}
		case "download":
			offset, _ := strconv.Atoi(string(args["offset"]))
			chunkSize, _ := strconv.Atoi(string(args["chunk_size"]))
			if offset > 0 && failOnceKeys["dl:"+target] {
				delete(failOnceKeys, "dl:"+target)
				res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("io_error"), "error_message": []byte("injected transient download error")}
			} else {
				data, exists := files[target]
				if !exists {
					res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("not_found")}
				} else {
					end := min(offset+chunkSize, len(data))
					slice := data[offset:end]
					eof := "0"
					if end >= len(data) {
						eof = "1"
					}
					sum := sha256.Sum256(data)
					res = map[string][]byte{
						"ok":          []byte("1"),
						"data":        slice,
						"total_bytes": []byte(strconv.Itoa(len(data))),
						"next_offset": []byte(strconv.Itoa(end)),
						"eof":         []byte(eof),
						"sha256":      []byte(hex.EncodeToString(sum[:])),
					}
				}
			}
		default:
			res = map[string][]byte{"ok": []byte("0"), "error_code": []byte("unsupported")}
		}

		out := make(map[string]any, len(res))
		for k, v := range res {
			if k == "data" {
				out[k] = v
			} else {
				out[k] = string(v)
			}
		}
		return map[string]any{"status": "ok", "data": out}
	})
	defer ts.Close()

	if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{Endpoint: &ts.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	stagingDir, err := svc.TransferStagingDir()
	if err != nil {
		t.Fatalf("TransferStagingDir: %v", err)
	}

	type trackedTask struct {
		id         string
		direction  TransferDirection
		remotePath string
		wantBytes  []byte
		cancelable bool
	}

	zeroRetries := 0
	var tasks []trackedTask

	// Launch interleaved upload and download tasks.
	for i := range 3 {
		uploadPath := fmt.Sprintf("/sandbox/uploaded_%d.bin", i)
		payload := make([]byte, (20+i*12)*1024)
		for j := range payload {
			payload[j] = byte((seed*7 + uint64(i)*29 + uint64(j)*11) & 0xff)
		}
		if rng.IntN(2) == 0 {
			mu.Lock()
			failOnceKeys["ul:"+uploadPath] = true
			mu.Unlock()
		}
		stagedPath := filepath.Join(stagingDir, fmt.Sprintf("seed-%d-up-%d.bin", seed, i))
		if err := os.WriteFile(stagedPath, payload, 0o600); err != nil {
			t.Fatalf("write staged upload: %v", err)
		}
		upTask, err := svc.StartFileUploadTransfer(ctx, AdminActor(), site.ID, StartUploadTransferInput{
			RemotePath:        uploadPath,
			FileName:          filepath.Base(uploadPath),
			StagedFilePath:    stagedPath,
			TotalBytes:        int64(len(payload)),
			Overwrite:         true,
			ChunkSize:         8 * 1024,
			ChunkMaxRetries:   &zeroRetries,
			ChecksumAlgorithm: fsmanager.ChecksumSHA256,
		})
		if err != nil {
			t.Fatalf("StartFileUploadTransfer(%d): %v", i, err)
		}
		tasks = append(tasks, trackedTask{
			id:         upTask.ID,
			direction:  TransferDirectionUpload,
			remotePath: uploadPath,
			wantBytes:  payload,
			cancelable: i == 1,
		})

		dlPath := fmt.Sprintf("/sandbox/remote_%d.bin", i)
		dlTask, err := svc.StartFileDownloadTransfer(ctx, AdminActor(), site.ID, StartDownloadTransferInput{
			RemotePath:        dlPath,
			Destination:       TransferDestWorkspace,
			SaveAs:            fmt.Sprintf("seed-%d-dl-%d.bin", seed, i),
			ChunkSize:         8 * 1024,
			ChunkMaxRetries:   &zeroRetries,
			ChecksumAlgorithm: fsmanager.ChecksumSHA256,
		})
		if err != nil {
			t.Fatalf("StartFileDownloadTransfer(%d): %v", i, err)
		}
		tasks = append(tasks, trackedTask{
			id:         dlTask.ID,
			direction:  TransferDirectionDownload,
			remotePath: dlPath,
			wantBytes:  remoteFixtures[dlPath],
			cancelable: i == 2,
		})
	}

	// Concurrent observer goroutines continuously query list/get while cancellations and retries execute.
	obsCtx, stopObs := context.WithCancel(ctx)
	var obsWG sync.WaitGroup
	obsWG.Go(func() {
		for {
			select {
			case <-obsCtx.Done():
				return
			default:
				if _, err := svc.ListFileTransfers(obsCtx, site.ID, "", ""); err != nil && obsCtx.Err() == nil {
					t.Errorf("ListFileTransfers error: %v", err)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	})

	// Cancel selected tasks mid-flight.
	for _, tk := range tasks {
		if tk.cancelable {
			time.Sleep(time.Duration(2+rng.IntN(8)) * time.Millisecond)
			_, _ = svc.CancelFileTransfer(ctx, AdminActor(), site.ID, tk.id)
		}
	}

	// Wait for every task to reach a terminal state, retrying failed tasks once to exercise checkpoint resume.
	for idx := range tasks {
		tk := &tasks[idx]
		final := waitForTransferStatus(t, svc, site.ID, tk.id, isTerminalTransferStatus)
		if final.Status == TransferStatusFailed {
			retried, err := svc.RetryFileTransfer(ctx, AdminActor(), site.ID, tk.id, RetryTransferInput{})
			if err != nil {
				t.Fatalf("RetryFileTransfer(%s): %v", tk.id, err)
			}
			tk.id = retried.ID
			final = waitForTransferStatus(t, svc, site.ID, tk.id, isTerminalTransferStatus)
		}

		// Completed tasks must stay immutable under late cancellation and match payload digest.
		if final.Status == TransferStatusCompleted {
			_, _ = svc.CancelFileTransfer(ctx, AdminActor(), site.ID, tk.id)
			afterCancel, err := svc.GetFileTransfer(ctx, site.ID, tk.id)
			if err != nil {
				t.Fatalf("GetFileTransfer after late cancel: %v", err)
			}
			if afterCancel.Status != TransferStatusCompleted {
				t.Fatalf("completed task %s regressed to %s after late cancel", tk.id, afterCancel.Status)
			}

			wantSum := sha256.Sum256(tk.wantBytes)
			wantHex := hex.EncodeToString(wantSum[:])
			if tk.direction == TransferDirectionUpload {
				mu.Lock()
				got := append([]byte(nil), files[tk.remotePath]...)
				mu.Unlock()
				gotSum := sha256.Sum256(got)
				if hex.EncodeToString(gotSum[:]) != wantHex {
					t.Fatalf("uploaded file %s digest mismatch", tk.remotePath)
				}
			} else {
				art, err := svc.GetFileTransferArtifact(ctx, site.ID, tk.id)
				if err != nil {
					t.Fatalf("GetFileTransferArtifact(%s): %v", tk.id, err)
				}
				diskBytes, err := os.ReadFile(art.Path)
				if err != nil {
					t.Fatalf("read downloaded artifact %s: %v", art.Path, err)
				}
				gotSum := sha256.Sum256(diskBytes)
				if hex.EncodeToString(gotSum[:]) != wantHex {
					t.Fatalf("downloaded artifact %s digest mismatch", art.Path)
				}
			}
		}
	}

	stopObs()
	obsWG.Wait()

	// No orphan .part files may remain in the workspace downloads directory once all tasks are terminal.
	var orphanParts []string
	_ = filepath.WalkDir(svc.DownloadsDir(), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".part") {
			orphanParts = append(orphanParts, p)
		}
		return nil
	})
	if len(orphanParts) > 0 {
		t.Fatalf("seed=%d leaked orphan .part files: %v", seed, orphanParts)
	}
}
