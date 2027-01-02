package webapi_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"noone/internal/httpdownload"
)

func TestHTTPDownloadControllerConcurrencyAndPathExclusion(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	entered := make(chan string, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	var mu sync.Mutex
	started := map[string]bool{}
	blocked := 0

	siteID := newHTTPDownloadTestSite(t, svc, "nodejs", "20.0.0", func(_ context.Context, args map[string]string) (map[string]string, error) {
		taskID := args["task_id"]
		block := false
		mu.Lock()
		if !started[taskID] && blocked < 2 {
			started[taskID] = true
			blocked++
			block = true
		}
		mu.Unlock()
		if block {
			entered <- taskID
			<-release
		}
		state := httpdownload.TaskState{
			ID: taskID, Status: httpdownload.StatusCompleted, Mode: httpdownload.ModeBackground,
			BytesDownloaded: 128, TotalBytes: 128, TotalBytesKnown: true, NextOffset: 128,
			HTTPStatus: 200, FinalURL: args["url"],
		}
		return httpDownloadStatePluginResult(state)
	})
	t.Cleanup(closeRelease)

	startFirst := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"url": "http://artifacts.internal/pkg.bin", "dest_path": "/sandbox/dir/file.bin",
	})
	if startFirst.Code != http.StatusAccepted {
		t.Fatalf("first start = %d body=%s", startFirst.Code, startFirst.Body.String())
	}
	var first struct {
		Task httpdownload.TaskState `json:"task"`
	}
	if err := json.Unmarshal(startFirst.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode first start: %v", err)
	}
	if first.Task.Mode != httpdownload.ModeBackground {
		t.Fatalf("node download mode = %q, want background", first.Task.Mode)
	}

	conflict := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"url": "http://artifacts.internal/other.bin", "dest_path": "/sandbox/dir//file.bin",
	})
	if conflict.Code != http.StatusConflict || !containsJSONText(conflict.Body.Bytes(), httpdownload.CodeTaskInProgress) {
		t.Fatalf("normalized destination conflict = %d body=%s", conflict.Code, conflict.Body.String())
	}

	second := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"url": "http://artifacts.internal/other.bin", "dest_path": "/sandbox/other.bin",
	})
	third := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"url": "http://artifacts.internal/third.bin", "dest_path": "/sandbox/third.bin",
	})
	if second.Code != http.StatusAccepted || third.Code != http.StatusAccepted {
		t.Fatalf("start second/third = %d/%d", second.Code, third.Code)
	}
	var thirdBody struct {
		Task httpdownload.TaskState `json:"task"`
	}
	if err := json.Unmarshal(third.Body.Bytes(), &thirdBody); err != nil {
		t.Fatalf("decode third start: %v", err)
	}

	enteredIDs := map[string]bool{}
	for len(enteredIDs) < 2 {
		select {
		case id := <-entered:
			enteredIDs[id] = true
		case <-time.After(5 * time.Second):
			t.Fatal("two concurrent downloads did not enter the plugin")
		}
	}
	if enteredIDs[thirdBody.Task.ID] {
		t.Fatalf("third task bypassed per-site concurrency limit: %+v", enteredIDs)
	}

	activeList := waitHTTPDownloadSummary(t, h, token, siteID, func(summary httpdownload.TaskSummary) bool {
		return summary.Active == 3 && summary.Running == 2 && summary.Queued == 1
	})
	statusByID := map[string]string{}
	for _, task := range activeList.Tasks {
		statusByID[task.ID] = task.Status
	}
	if statusByID[thirdBody.Task.ID] != httpdownload.StatusQueued {
		t.Fatalf("third task status = %q, want queued; tasks=%+v", statusByID[thirdBody.Task.ID], activeList.Tasks)
	}
	if del := doAuthedJSON(t, h, token, http.MethodDelete, "/api/sites/"+siteID+"/http-downloads/"+first.Task.ID, nil); del.Code != http.StatusConflict {
		t.Fatalf("delete active task = %d body=%s", del.Code, del.Body.String())
	}

	closeRelease()
	completed := waitHTTPDownloadSummary(t, h, token, siteID, func(summary httpdownload.TaskSummary) bool {
		return summary.Completed == 3 && summary.Active == 0 && summary.Total == 3
	})
	for _, task := range completed.Tasks {
		if task.Status != httpdownload.StatusCompleted || task.Mode != httpdownload.ModeBackground {
			t.Fatalf("unexpected completed task: %+v", task)
		}
	}
}

func TestHTTPDownloadCancelAndRetryWithRestartAndMaxBytes(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	var mu sync.Mutex
	allowComplete := false
	cancelCalls := 0
	retryArgs := map[string]string{}
	statusCalls := 0

	siteID := newHTTPDownloadTestSite(t, svc, "java", "11.0.0", func(_ context.Context, args map[string]string) (map[string]string, error) {
		mu.Lock()
		complete := allowComplete
		mu.Unlock()
		state := httpdownload.TaskState{
			ID: args["task_id"], Mode: httpdownload.ModeBackground,
			Request: httpdownload.RequestSnapshot{URL: args["url"], DestPath: args["dest_path"]},
		}
		switch args["action"] {
		case httpdownload.ActionStart:
			mu.Lock()
			if complete {
				retryArgs = maps.Clone(args)
			}
			mu.Unlock()
			if complete {
				state.Status = httpdownload.StatusCompleted
				state.BytesDownloaded = 64
				state.TotalBytes = 64
				state.TotalBytesKnown = true
				state.NextOffset = 64
				state.HTTPStatus = 200
				state.SHA256 = "completed-after-retry"
			} else {
				state.Status = httpdownload.StatusRunning
			}
			return httpDownloadStatePluginResult(state)
		case httpdownload.ActionStatus:
			mu.Lock()
			statusCalls++
			mu.Unlock()
			if complete {
				state.Status = httpdownload.StatusCompleted
				state.BytesDownloaded = 64
				state.TotalBytes = 64
				state.TotalBytesKnown = true
				state.NextOffset = 64
				state.HTTPStatus = 200
			} else {
				state.Status = httpdownload.StatusRunning
				state.BytesDownloaded = 16
				state.TotalBytes = 64
				state.TotalBytesKnown = true
				state.NextOffset = 16
			}
			return httpDownloadStatePluginResult(state)
		case httpdownload.ActionCancel:
			mu.Lock()
			cancelCalls++
			mu.Unlock()
			state.Status = httpdownload.StatusCanceled
			state.ErrorCode = httpdownload.CodeCanceled
			state.ErrorMessage = "download canceled"
			state.CanRetry = true
			return httpDownloadStatePluginResult(state)
		default:
			return httpDownloadErrorPluginResult(httpdownload.CodeInvalidArgument, "unexpected action", false), nil
		}
	})

	startRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"url": "http://artifacts.internal/cancel.bin", "dest_path": "/sandbox/cancel.bin",
	})
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("start background download = %d body=%s", startRec.Code, startRec.Body.String())
	}
	var startBody struct {
		Task httpdownload.TaskState `json:"task"`
	}
	if err := json.Unmarshal(startRec.Body.Bytes(), &startBody); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if startBody.Task.Mode != httpdownload.ModeBackground {
		t.Fatalf("java download mode = %q, want background", startBody.Task.Mode)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		polls := statusCalls
		mu.Unlock()
		if polls > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background download was not polled")
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancelRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/"+startBody.Task.ID+"/cancel", nil)
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("cancel = %d body=%s", cancelRec.Code, cancelRec.Body.String())
	}
	var cancelBody struct {
		Task httpdownload.TaskState `json:"task"`
	}
	if err := json.Unmarshal(cancelRec.Body.Bytes(), &cancelBody); err != nil {
		t.Fatalf("decode cancel: %v", err)
	}
	if cancelBody.Task.Status != httpdownload.StatusCanceled || !cancelBody.Task.CanRetry {
		t.Fatalf("unexpected canceled task: %+v", cancelBody.Task)
	}
	mu.Lock()
	if cancelCalls == 0 {
		t.Fatal("remote cancel action was not invoked")
	}
	allowComplete = true
	mu.Unlock()

	retryRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/"+startBody.Task.ID+"/retry", map[string]any{
		"restart": true, "max_bytes": 1234,
	})
	if retryRec.Code != http.StatusAccepted {
		t.Fatalf("retry = %d body=%s", retryRec.Code, retryRec.Body.String())
	}
	done := waitHTTPDownloadStatus(t, h, token, siteID, startBody.Task.ID, httpdownload.StatusCompleted)
	if done.RetryCount != 1 || !done.Request.Restart || done.Request.MaxBytes != 1234 || done.Request.Resume {
		t.Fatalf("unexpected retried task: %+v", done)
	}
	mu.Lock()
	if retryArgs["action"] != httpdownload.ActionStart || retryArgs["restart"] != "1" ||
		retryArgs["resume"] != "0" || retryArgs["max_bytes"] != "1234" {
		t.Fatalf("unexpected retry plugin args: %+v", retryArgs)
	}
	mu.Unlock()

	again := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/"+startBody.Task.ID+"/retry", map[string]any{})
	if again.Code != http.StatusBadRequest || !containsJSONText(again.Body.Bytes(), httpdownload.CodeInvalidArgument) {
		t.Fatalf("retry completed task = %d body=%s", again.Code, again.Body.String())
	}
}

func TestHTTPDownloadCustomTaskIDQueuedCancelProbeLocationAndRestartRequired(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	entered := make(chan string, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	var mu sync.Mutex
	queuedCancelCalls := 0
	failResumeOnce := true

	siteID := newHTTPDownloadTestSite(t, svc, "nodejs", "20.0.0", func(_ context.Context, args map[string]string) (map[string]string, error) {
		taskID := args["task_id"]
		switch args["action"] {
		case httpdownload.ActionProbe:
			return map[string]string{
				"ok":            "0",
				"error_code":    httpdownload.CodeHTTPStatusError,
				"error_message": "HTTP status 302",
				"http_status":   "302",
				"final_url":     args["url"],
				"headers_json":  `[{"name":"Location","value":"https://artifacts.internal/next.bin"}]`,
			}, nil
		case httpdownload.ActionStart:
			if taskID == "queued_zero_rpc" {
				mu.Lock()
				queuedCancelCalls++
				mu.Unlock()
			}
			if taskID == "custom_resume_inv" {
				mu.Lock()
				failNow := failResumeOnce
				failResumeOnce = false
				mu.Unlock()
				if failNow {
					state := httpdownload.TaskState{
						ID: taskID, Status: httpdownload.StatusFailed, Mode: httpdownload.ModeBackground,
						ErrorCode: httpdownload.CodeResumeInvalidated, ErrorMessage: "resource ETag changed",
						ResumeInvalidated: true, CanRetry: true,
						Events: []httpdownload.Event{
							{Timestamp: "2026-01-01T00:00:00Z", Level: "error", Kind: "error", Message: "resource ETag changed"},
						},
					}
					res, _ := httpDownloadStatePluginResult(state)
					res["ok"] = "0"
					return res, nil
				}
				state := httpdownload.TaskState{
					ID: taskID, Status: httpdownload.StatusCompleted, Mode: httpdownload.ModeBackground,
					BytesDownloaded: 16, TotalBytes: 16, TotalBytesKnown: true, NextOffset: 16, HTTPStatus: 200,
					Events: []httpdownload.Event{
						{Timestamp: "2026-01-01T00:00:05Z", Level: "info", Kind: "complete", Message: "Download completed"},
					},
				}
				return httpDownloadStatePluginResult(state)
			}
			if taskID == "slot_a" || taskID == "slot_b" {
				entered <- taskID
				<-release
			}
			state := httpdownload.TaskState{
				ID: taskID, Status: httpdownload.StatusCompleted, Mode: httpdownload.ModeBackground,
				BytesDownloaded: 8, TotalBytes: 8, TotalBytesKnown: true, NextOffset: 8, HTTPStatus: 200,
			}
			return httpDownloadStatePluginResult(state)
		case httpdownload.ActionCancel:
			if taskID == "queued_zero_rpc" {
				mu.Lock()
				queuedCancelCalls++
				mu.Unlock()
			}
			return httpDownloadStatePluginResult(httpdownload.TaskState{
				ID: taskID, Status: httpdownload.StatusCanceled, Mode: httpdownload.ModeBackground,
				ErrorCode: httpdownload.CodeCanceled, ErrorMessage: "download canceled", CanRetry: true,
			})
		default:
			return httpDownloadErrorPluginResult(httpdownload.CodeInvalidArgument, "unexpected action", false), nil
		}
	})
	t.Cleanup(closeRelease)

	// 1. Probe with follow_redirects=0 preserves Location metadata on 3xx error.
	probeRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/probe", map[string]any{
		"url": "http://artifacts.internal/redirect", "follow_redirects": false,
	})
	if probeRec.Code != http.StatusBadGateway ||
		!containsJSONText(probeRec.Body.Bytes(), `"location":"https://artifacts.internal/next.bin"`) ||
		!containsJSONText(probeRec.Body.Bytes(), `"http_status":302`) {
		t.Fatalf("probe 3xx error missing Location metadata: status=%d body=%s", probeRec.Code, probeRec.Body.String())
	}

	// 2. Caller-supplied task_id is honored, duplicate is rejected, resume_invalidated requires restart=true, and retry preserves events.
	startCustom := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"task_id": "custom_resume_inv", "url": "http://artifacts.internal/v2.bin", "dest_path": "/sandbox/v2.bin",
	})
	if startCustom.Code != http.StatusAccepted || !containsJSONText(startCustom.Body.Bytes(), `"id":"custom_resume_inv"`) {
		t.Fatalf("custom task_id start = %d body=%s", startCustom.Code, startCustom.Body.String())
	}
	failed := waitHTTPDownloadStatus(t, h, token, siteID, "custom_resume_inv", httpdownload.StatusFailed)
	if failed.ErrorCode != httpdownload.CodeResumeInvalidated {
		t.Fatalf("expected resume_invalidated, got %+v", failed)
	}
	dupCustom := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"task_id": "custom_resume_inv", "url": "http://artifacts.internal/v2.bin", "dest_path": "/sandbox/v2-other.bin",
	})
	if dupCustom.Code != http.StatusConflict || !containsJSONText(dupCustom.Body.Bytes(), httpdownload.CodeAlreadyExists) {
		t.Fatalf("duplicate task_id = %d body=%s, want 409 already_exists", dupCustom.Code, dupCustom.Body.String())
	}
	retryNoRestart := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/custom_resume_inv/retry", map[string]any{
		"restart": false,
	})
	if retryNoRestart.Code != http.StatusBadRequest || !containsJSONText(retryNoRestart.Body.Bytes(), httpdownload.CodeInvalidArgument) {
		t.Fatalf("retry without restart after resume_invalidated = %d body=%s, want 400", retryNoRestart.Code, retryNoRestart.Body.String())
	}
	retryRestart := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/custom_resume_inv/retry", map[string]any{
		"restart": true,
	})
	if retryRestart.Code != http.StatusAccepted {
		t.Fatalf("retry with restart=true = %d body=%s", retryRestart.Code, retryRestart.Body.String())
	}
	doneCustom := waitHTTPDownloadStatus(t, h, token, siteID, "custom_resume_inv", httpdownload.StatusCompleted)
	hasRetryEvent := false
	hasCompleteEvent := false
	for _, ev := range doneCustom.Events {
		if ev.Kind == "retry" {
			hasRetryEvent = true
		}
		if ev.Kind == "complete" {
			hasCompleteEvent = true
		}
	}
	if !hasRetryEvent || !hasCompleteEvent {
		t.Fatalf("retry events were overwritten: %+v", doneCustom.Events)
	}

	// 3. Canceling a queued task sends zero remote RPCs.
	for _, id := range []string{"slot_a", "slot_b"} {
		rec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
			"task_id": id, "url": "http://artifacts.internal/" + id, "dest_path": "/sandbox/" + id,
		})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("start %s = %d", id, rec.Code)
		}
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("slots did not enter plugin")
		}
	}
	queuedRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
		"task_id": "queued_zero_rpc", "url": "http://artifacts.internal/q", "dest_path": "/sandbox/q",
	})
	if queuedRec.Code != http.StatusAccepted {
		t.Fatalf("start queued = %d", queuedRec.Code)
	}
	cancelQueued := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads/queued_zero_rpc/cancel", nil)
	if cancelQueued.Code != http.StatusOK || !containsJSONText(cancelQueued.Body.Bytes(), `"status":"canceled"`) {
		t.Fatalf("cancel queued = %d body=%s", cancelQueued.Code, cancelQueued.Body.String())
	}
	mu.Lock()
	calls := queuedCancelCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("canceling queued task sent %d remote RPCs, want 0", calls)
	}
	closeRelease()
	waitHTTPDownloadStatus(t, h, token, siteID, "slot_a", httpdownload.StatusCompleted)
	waitHTTPDownloadStatus(t, h, token, siteID, "slot_b", httpdownload.StatusCompleted)
}

func TestHTTPDownloadConcurrentCompletionAndImmediateCloseRemovesWorkspaceDir(t *testing.T) {
	wsDir := t.TempDir()

	srv, svc, token := newHTTPDownloadTestServer(t, wsDir)
	h := srv.Handler()
	entered := make(chan string, 2)
	release := make(chan struct{})
	var closeReleaseOnce sync.Once
	closeRelease := func() { closeReleaseOnce.Do(func() { close(release) }) }

	siteID := newHTTPDownloadTestSite(t, svc, "nodejs", "20.0.0", func(_ context.Context, args map[string]string) (map[string]string, error) {
		taskID := args["task_id"]
		entered <- taskID
		<-release
		return httpDownloadStatePluginResult(httpdownload.TaskState{
			ID: taskID, Status: httpdownload.StatusCompleted, Mode: httpdownload.ModeBackground,
			BytesDownloaded: 16, TotalBytes: 16, TotalBytesKnown: true, NextOffset: 16, HTTPStatus: 200,
		})
	})
	t.Cleanup(closeRelease)

	for _, id := range []string{"close_a", "close_b"} {
		rec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/http-downloads", map[string]any{
			"task_id": id, "url": "http://artifacts.internal/" + id, "dest_path": "/sandbox/" + id,
		})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("start %s = %d body=%s", id, rec.Code, rec.Body.String())
		}
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("downloads did not enter plugin")
		}
	}
	closeRelease()
	waitHTTPDownloadStatus(t, h, token, siteID, "close_a", httpdownload.StatusCompleted)
	waitHTTPDownloadStatus(t, h, token, siteID, "close_b", httpdownload.StatusCompleted)

	if err := svc.Close(); err != nil {
		t.Fatalf("svc.Close: %v", err)
	}
	if err := os.RemoveAll(wsDir); err != nil {
		t.Fatalf("RemoveAll workspace after svc.Close: %v", err)
	}
}
