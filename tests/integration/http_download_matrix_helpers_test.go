package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
)

func phpMatrixHTTPDownloadSourceURL(target phpMatrixTarget) string {
	baseURL := target.httpRepeaterBaseURL
	if baseURL == "" {
		port := target.portScanTargetPort
		if port <= 0 {
			port = 80
		}
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	return strings.TrimRight(baseURL, "/") + "/" + phpMatrixBusinessName
}

func assertPHPMatrixHTTPDownload(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	target phpMatrixTarget,
) {
	t.Helper()
	assertMatrixHTTPDownload(t, ctx, env, actor, siteID, phpMatrixHTTPDownloadSourceURL(target))
}

func waitMatrixHTTPDownloadTerminal(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	siteID, taskID string,
) *httpdownload.TaskState {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		state, err := env.svc.GetHTTPDownload(ctx, siteID, taskID)
		if err != nil {
			t.Fatalf("GetHTTPDownload(%s): %v", taskID, err)
		}
		if httpdownload.IsTerminalStatus(state.Status) {
			return state
		}
		time.Sleep(100 * time.Millisecond)
	}
	state, _ := env.svc.GetHTTPDownload(ctx, siteID, taskID)
	t.Fatalf("HTTP download %s did not finish within 60s: %+v", taskID, state)
	return nil
}

func assertMatrixHTTPDownload(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	sourceURL string,
) {
	t.Helper()
	assertMatrixHTTPDownloadWithMarker(t, ctx, env, actor, siteID, sourceURL, `"business_ok":true`)
}

func assertMatrixHTTPDownloadWithMarker(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	sourceURL string,
	wantMarker string,
) {
	t.Helper()
	workDir := fmt.Sprintf("/tmp/noone-http-download-%d", time.Now().UnixNano())
	roots := []string{workDir}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second) //nolint:usetesting // t.Context() is already canceled during t.Cleanup
		defer cancel()
		_, _ = env.svc.FileDelete(cleanCtx, actor, siteID, fsmanager.DeleteRequest{
			Path: workDir, Recursive: true, AllowedRoots: []string{"/tmp"},
		})
	})

	probe, err := env.svc.ProbeHTTPDownload(ctx, actor, siteID, map[string]string{"url": sourceURL})
	if err != nil {
		t.Fatalf("ProbeHTTPDownload(%s): %v", sourceURL, err)
	}
	if probe.StatusCode != http.StatusOK || probe.ContentLength < 0 || probe.ErrorCode != "" || len(probe.ResponseHeaders) == 0 {
		t.Fatalf("ProbeHTTPDownload(%s) unexpected result: %+v", sourceURL, probe)
	}

	destPath := workDir + "/nested/download.json"
	task, err := env.svc.StartHTTPDownload(ctx, actor, siteID, map[string]string{
		"url":              sourceURL,
		"dest_path":        destPath,
		"create_parents":   "1",
		"overwrite":        "1",
		"follow_redirects": "1",
		"max_bytes":        "16777216",
		"allowed_roots":    workDir,
	})
	if err != nil {
		t.Fatalf("StartHTTPDownload(%s): %v", sourceURL, err)
	}
	final := waitMatrixHTTPDownloadTerminal(t, ctx, env, siteID, task.ID)
	if final.Status != httpdownload.StatusCompleted {
		t.Fatalf("HTTP download final state = %+v, want completed", final)
	}
	if final.BytesDownloaded <= 0 || final.HTTPStatus != http.StatusOK || strings.TrimSpace(final.SHA256) == "" {
		t.Fatalf("HTTP download completed state missing metadata: %+v", final)
	}
	if probe.ContentLength > 0 && final.BytesDownloaded != probe.ContentLength {
		t.Fatalf("HTTP download bytes = %d, want probed Content-Length %d", final.BytesDownloaded, probe.ContentLength)
	}

	readResp, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{
		Path: destPath, Limit: 262144, AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileRead(downloaded %s): %v", destPath, err)
	}
	if int64(len(readResp.Content)) != final.BytesDownloaded {
		t.Fatalf("downloaded file size = %d, want %d", len(readResp.Content), final.BytesDownloaded)
	}
	if wantMarker != "" && !strings.Contains(string(readResp.Content), wantMarker) {
		t.Fatalf("downloaded content missing %q: %q", wantMarker, string(readResp.Content))
	}

	list, err := env.svc.ListHTTPDownloads(ctx, siteID, "", 50, 0)
	if err != nil {
		t.Fatalf("ListHTTPDownloads: %v", err)
	}
	found := false
	for _, item := range list.Tasks {
		if item.ID == task.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ListHTTPDownloads missing task %s", task.ID)
	}

	_, err = env.svc.StartHTTPDownload(ctx, actor, siteID, map[string]string{
		"url":           sourceURL,
		"dest_path":     "/tmp/noone-denied-http-download/out.bin",
		"allowed_roots": workDir,
	})
	if !httpdownload.IsCode(err, httpdownload.CodePathOutsideRoots) {
		t.Fatalf("StartHTTPDownload outside allowed_roots = %v, want path_outside_allowed_roots", err)
	}
	if err := env.svc.DeleteHTTPDownload(ctx, siteID, task.ID); err != nil {
		t.Fatalf("DeleteHTTPDownload(%s): %v", task.ID, err)
	}
}
