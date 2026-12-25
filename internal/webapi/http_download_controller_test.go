package webapi_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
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

	close(release)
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
