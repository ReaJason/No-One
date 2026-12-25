package httpdownload

import (
	"net/http"
	"testing"
)

func TestDecodePluginResponseAndSubdocuments(t *testing.T) {
	raw := map[string]string{
		"ok":                 "1",
		"status":             "running",
		"task_id":            "task_1",
		"mode":               ModeBackground,
		"bytes_downloaded":   "1024",
		"total_bytes":        "4096",
		"next_offset":        "1024",
		"slice_completed":    "0",
		"can_retry":          "1",
		"resume_invalidated": "0",
		"http_status":        "206",
		"final_url":          "https://example.com/final.bin",
		"etag":               `"abc"`,
		"last_modified":      "Mon, 01 Jan 2024 00:00:00 GMT",
		"accept_ranges":      "1",
		"content_length":     "4096",
		"sha256":             "ABCDEF",
		"checksum_verified":  "0",
		"state_json":         `{"id":"task_1","status":"running","bytes_downloaded":1024}`,
		"tasks_json":         `[{"id":"task_1","status":"running"}]`,
		"headers_json":       `[{"name":"Content-Length","value":"4096"}]`,
		"redirects_json":     `[{"url":"http://example.com/a","status_code":302,"location":"https://example.com/final.bin"}]`,
		"events_json":        `[{"timestamp":"2024-01-01T00:00:00Z","level":"info","kind":"start","message":"started"}]`,
	}
	resp, err := DecodePluginResponse(raw)
	if err != nil {
		t.Fatalf("DecodePluginResponse: %v", err)
	}
	if !resp.OK || resp.Status != StatusRunning || resp.TaskID != "task_1" || resp.Mode != ModeBackground {
		t.Fatalf("unexpected scalar response: %+v", resp)
	}
	if resp.BytesDownloaded != 1024 || resp.TotalBytes != 4096 || resp.NextOffset != 1024 || resp.ContentLength != 4096 {
		t.Fatalf("unexpected byte fields: %+v", resp)
	}
	if resp.HTTPStatus != 206 || !resp.AcceptRanges || resp.SHA256 != "abcdef" || resp.ChecksumVerified {
		t.Fatalf("unexpected decoded flags: %+v", resp)
	}
	task, err := resp.Task()
	if err != nil || task.ID != "task_1" || task.BytesDownloaded != 1024 {
		t.Fatalf("Task() = %+v, %v", task, err)
	}
	tasks, err := resp.Tasks()
	if err != nil || len(tasks) != 1 || tasks[0].Status != StatusRunning {
		t.Fatalf("Tasks() = %+v, %v", tasks, err)
	}
	headers, err := resp.Headers()
	if err != nil || len(headers) != 1 || headers[0].Value != "4096" {
		t.Fatalf("Headers() = %+v, %v", headers, err)
	}
	redirects, err := resp.Redirects()
	if err != nil || len(redirects) != 1 || redirects[0].StatusCode != http.StatusFound {
		t.Fatalf("Redirects() = %+v, %v", redirects, err)
	}
	events, err := resp.Events()
	if err != nil || len(events) != 1 || events[0].Kind != "start" {
		t.Fatalf("Events() = %+v, %v", events, err)
	}
	probe, err := resp.Probe("https://example.com/start", 42)
	if err != nil || probe.FinalURL != resp.FinalURL || probe.DurationMS != 42 || len(probe.Headers) != 1 {
		t.Fatalf("Probe() = %+v, %v", probe, err)
	}
}

func TestDecodePluginResponseRejectsCorruptNumbersAndJSON(t *testing.T) {
	if _, err := DecodePluginResponse(map[string]string{"bytes_downloaded": "oops"}); err == nil {
		t.Fatal("expected numeric decode error")
	}
	resp, err := DecodePluginResponse(map[string]string{"ok": "1", "tasks_json": "{"})
	if err != nil {
		t.Fatalf("DecodePluginResponse should defer JSON parsing: %v", err)
	}
	if _, err := resp.Tasks(); err == nil {
		t.Fatal("expected task list decode error")
	}
}

func TestTaskStatusHelpers(t *testing.T) {
	for _, status := range []string{StatusCompleted, StatusFailed, StatusCanceled} {
		if !IsTerminalStatus(status) {
			t.Fatalf("%s should be terminal", status)
		}
	}
	for _, status := range []string{StatusQueued, StatusRunning, StatusCanceling} {
		if !IsActiveStatus(status) || IsTerminalStatus(status) {
			t.Fatalf("%s should be active and non-terminal", status)
		}
	}
}
