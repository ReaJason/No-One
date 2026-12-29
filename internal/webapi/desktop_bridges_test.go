package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"noone/internal/webapi"
)

type recordingNotifier struct {
	supported bool
	status    webapi.DesktopNotificationStatus
	err       error
	received  []webapi.DesktopNotificationInput
}

func (n *recordingNotifier) NotificationsSupported() bool {
	return n.supported
}

func (n *recordingNotifier) SendNotification(_ context.Context, input webapi.DesktopNotificationInput) (webapi.DesktopNotificationStatus, error) {
	n.received = append(n.received, input)
	if n.err != nil {
		return webapi.DesktopNotificationUnsupported, n.err
	}
	return n.status, nil
}

type recordingCloseGuardController struct {
	guards map[string]webapi.WindowCloseGuard
}

func (c *recordingCloseGuardController) SetSiteWindowCloseGuard(siteID string, guard webapi.WindowCloseGuard) {
	if c.guards == nil {
		c.guards = make(map[string]webapi.WindowCloseGuard)
	}
	c.guards[siteID] = guard
}

func TestHandleDesktopNotifications(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	send := func(body any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/desktop/notifications", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Origin", "mygo://localhost")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	workspaceNativeNotifications := func() bool {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/workspace", http.NoBody)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/workspace status = %d", rec.Code)
		}
		var ws struct {
			NativeNotifications bool `json:"native_notifications"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
			t.Fatalf("decode workspace: %v", err)
		}
		return ws.NativeNotifications
	}

	if workspaceNativeNotifications() {
		t.Fatalf("headless workspace native_notifications = true, want false")
	}
	if rec := send(map[string]any{"title": "  "}); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty title status = %d, want 400", rec.Code)
	}
	if rec := send(map[string]any{"title": "Scan complete", "body": "3 open ports"}); rec.Code != http.StatusNotImplemented {
		t.Fatalf("headless notify status = %d, want 501 (body=%s)", rec.Code, rec.Body.String())
	} else if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "desktop_unavailable" {
		t.Fatalf("headless notify error_code = %q, want desktop_unavailable", errBody.ErrorCode)
	}

	notifier := &recordingNotifier{
		supported: true,
		status:    webapi.DesktopNotificationDelivered,
	}
	srv.SetDesktopNotifier(notifier)

	if !workspaceNativeNotifications() {
		t.Fatalf("desktop workspace native_notifications = false, want true")
	}

	rec := send(map[string]any{
		"id":      "notif-1",
		"title":   "Transfer finished",
		"body":    "archive.tar.gz downloaded",
		"site_id": "site_42",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("desktop notify status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var deliveredRes struct {
		Delivered bool   `json:"delivered"`
		Status    string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &deliveredRes); err != nil {
		t.Fatalf("decode notify response: %v", err)
	}
	if !deliveredRes.Delivered || deliveredRes.Status != "delivered" {
		t.Fatalf("unexpected delivered response: %+v", deliveredRes)
	}
	if len(notifier.received) != 1 || notifier.received[0].SiteID != "site_42" || notifier.received[0].ID != "notif-1" {
		t.Fatalf("unexpected notifier input: %+v", notifier.received)
	}

	notifier.status = webapi.DesktopNotificationDenied
	rec = send(map[string]any{"title": "Blocked", "body": "denied by OS"})
	if rec.Code != http.StatusOK {
		t.Fatalf("denied notify status = %d, want 200", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &deliveredRes); err != nil {
		t.Fatalf("decode denied response: %v", err)
	}
	if deliveredRes.Delivered || deliveredRes.Status != "denied" {
		t.Fatalf("unexpected denied response: %+v", deliveredRes)
	}

	notifier.supported = false
	if workspaceNativeNotifications() {
		t.Fatalf("unsupported notifier workspace native_notifications = true, want false")
	}

	notifier.err = errors.New("notification daemon unavailable")
	if rec = send(map[string]any{"title": "Fail"}); rec.Code != http.StatusInternalServerError {
		t.Fatalf("error notify status = %d, want 500", rec.Code)
	} else if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "io_error" {
		t.Fatalf("error notify error_code = %q, want io_error", errBody.ErrorCode)
	}
}

func TestHandleSiteWindowCloseGuard(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	send := func(siteID string, body any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		req := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:18760/api/windows/site/"+siteID+"/close-guard", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := send("site_1", map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing dirty status = %d, want 400", rec.Code)
	}

	rec := send("site_1", map[string]any{"dirty": true, "title": "Discard?"})
	if rec.Code != http.StatusOK {
		t.Fatalf("browser mode close-guard status = %d, want 200", rec.Code)
	}
	var browserRes struct {
		OK    bool   `json:"ok"`
		Mode  string `json:"mode"`
		Dirty bool   `json:"dirty"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &browserRes); err != nil {
		t.Fatalf("decode browser close-guard response: %v", err)
	}
	if !browserRes.OK || browserRes.Mode != "browser" || !browserRes.Dirty {
		t.Fatalf("unexpected browser close-guard response: %+v", browserRes)
	}

	ctrl := &recordingCloseGuardController{}
	srv.SetWindowCloseGuardController(ctrl)

	rec = send("site_9", map[string]any{
		"dirty":         true,
		"title":         "放弃未保存的更改？",
		"detail":        "文件 /etc/hosts 存在未保存的编辑内容。",
		"keep_label":    "继续编辑",
		"discard_label": "放弃更改",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("desktop mode close-guard status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var desktopRes struct {
		OK    bool   `json:"ok"`
		Mode  string `json:"mode"`
		Dirty bool   `json:"dirty"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &desktopRes); err != nil {
		t.Fatalf("decode desktop close-guard response: %v", err)
	}
	if !desktopRes.OK || desktopRes.Mode != "desktop" || !desktopRes.Dirty {
		t.Fatalf("unexpected desktop close-guard response: %+v", desktopRes)
	}
	got := ctrl.guards["site_9"]
	if !got.Dirty || got.Title != "放弃未保存的更改？" || got.KeepLabel != "继续编辑" || got.DiscardLabel != "放弃更改" {
		t.Fatalf("unexpected recorded close guard: %+v", got)
	}

	rec = send("site_9", map[string]any{"dirty": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("clear close-guard status = %d, want 200", rec.Code)
	}
	if ctrl.guards["site_9"].Dirty {
		t.Fatalf("expected site_9 close guard cleared, got %+v", ctrl.guards["site_9"])
	}
}
