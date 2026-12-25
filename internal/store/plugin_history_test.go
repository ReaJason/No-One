package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func openPluginHistoryStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "plugin-history.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func createPluginHistorySite(t *testing.T, s *Store, siteID string) {
	t.Helper()
	site := Site{
		ID:            siteID,
		Name:          siteID,
		Runtime:       "java",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "cred-" + siteID,
		CreatedAt:     "2026-01-01T00:00:00Z",
	}
	if err := s.CreateSite(context.Background(), site); err != nil {
		t.Fatalf("CreateSite(%s): %v", siteID, err)
	}
}

func appendPluginHistory(t *testing.T, s *Store, entry PluginActionHistoryEntry) {
	t.Helper()
	if _, err := s.AppendPluginActionHistory(context.Background(), entry, 20); err != nil {
		t.Fatalf("AppendPluginActionHistory(%s): %v", entry.ID, err)
	}
}

func TestQueryPluginActionHistoryResponseModesAndSiteIsolation(t *testing.T) {
	ctx := context.Background()
	s := openPluginHistoryStore(t)
	createPluginHistorySite(t, s, "site-history-a")
	createPluginHistorySite(t, s, "site-history-b")

	appendPluginHistory(t, s, PluginActionHistoryEntry{
		ID:         "hist-old",
		SiteID:     "site-history-a",
		CreatedAt:  "2026-01-01T00:01:00Z",
		Action:     "exec",
		PluginID:   "desktop.screenshot",
		PluginVer:  "1.0.0",
		DurationMS: 30,
		Request:    json.RawMessage(`{"args":{"action":"capture","sequence":1}}`),
		Response:   json.RawMessage(`{"result":{"ok":"1","image_base64":"older"}}`),
	})
	appendPluginHistory(t, s, PluginActionHistoryEntry{
		ID:           "hist-middle",
		SiteID:       "site-history-a",
		CreatedAt:    "2026-01-01T00:02:00Z",
		Action:       "exec",
		PluginID:     "desktop.screenshot",
		PluginVer:    "1.0.0",
		DurationMS:   40,
		Request:      json.RawMessage(`{"args":{"action":"capture","sequence":2}}`),
		ErrorMessage: "target unavailable",
	})
	appendPluginHistory(t, s, PluginActionHistoryEntry{
		ID:         "hist-new",
		SiteID:     "site-history-a",
		CreatedAt:  "2026-01-01T00:03:00Z",
		Action:     "exec",
		PluginID:   "desktop.screenshot",
		PluginVer:  "1.0.0",
		DurationMS: 50,
		Request:    json.RawMessage(`{"args":{"action":"capture","sequence":3}}`),
		Response:   json.RawMessage(`{"result":{"ok":"1","image_base64":"newer"}}`),
	})
	appendPluginHistory(t, s, PluginActionHistoryEntry{
		ID:           "hist-newest-no-response",
		SiteID:       "site-history-a",
		CreatedAt:    "2026-01-01T00:04:00Z",
		Action:       "exec",
		PluginID:     "desktop.screenshot",
		PluginVer:    "1.0.0",
		DurationMS:   55,
		Request:      json.RawMessage(`{"args":{"action":"capture","sequence":4}}`),
		ErrorMessage: "write failed",
	})
	appendPluginHistory(t, s, PluginActionHistoryEntry{
		ID:         "hist-other-site",
		SiteID:     "site-history-b",
		CreatedAt:  "2026-01-01T00:05:00Z",
		Action:     "exec",
		PluginID:   "desktop.screenshot",
		PluginVer:  "1.0.0",
		DurationMS: 60,
		Request:    json.RawMessage(`{"args":{"action":"probe"}}`),
		Response:   json.RawMessage(`{"result":{"ok":"1","site":"b"}}`),
	})

	all, err := s.QueryPluginActionHistory(ctx, "site-history-a", PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: PluginHistoryResponseAll,
	})
	if err != nil {
		t.Fatalf("QueryPluginActionHistory(all): %v", err)
	}
	if len(all) != 4 || all[0].ID != "hist-newest-no-response" || all[1].ID != "hist-new" ||
		all[2].ID != "hist-middle" || all[3].ID != "hist-old" {
		t.Fatalf("all order = %+v", all)
	}
	if !all[1].HasResponse || !strings.Contains(string(all[1].Response), "newer") ||
		!all[3].HasResponse || !strings.Contains(string(all[3].Response), "older") {
		t.Fatalf("all responses = %+v", all)
	}
	if !strings.Contains(string(all[1].Request), "sequence\":3") {
		t.Fatalf("all request = %s", all[1].Request)
	}

	none, err := s.QueryPluginActionHistory(ctx, "site-history-a", PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: PluginHistoryResponseNone,
	})
	if err != nil {
		t.Fatalf("QueryPluginActionHistory(none): %v", err)
	}
	if len(none) != 4 {
		t.Fatalf("none len = %d", len(none))
	}
	for _, item := range none {
		if len(item.Response) != 0 {
			t.Fatalf("none response for %s = %s", item.ID, item.Response)
		}
		if len(item.Request) == 0 {
			t.Fatalf("none request for %s is empty", item.ID)
		}
	}
	if none[0].HasResponse || !none[1].HasResponse || none[2].HasResponse || !none[3].HasResponse {
		t.Fatalf("none has_response flags = %+v", none)
	}

	latest, err := s.QueryPluginActionHistory(ctx, "site-history-a", PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: PluginHistoryResponseLatest,
	})
	if err != nil {
		t.Fatalf("QueryPluginActionHistory(latest): %v", err)
	}
	if len(latest) != 4 {
		t.Fatalf("latest len = %d", len(latest))
	}
	if len(latest[0].Response) != 0 || !strings.Contains(string(latest[1].Response), "newer") ||
		len(latest[2].Response) != 0 || len(latest[3].Response) != 0 {
		t.Fatalf("latest responses = %+v", latest)
	}

	byID, err := s.QueryPluginActionHistory(ctx, "site-history-a", PluginActionHistoryQuery{
		EntryID: "hist-new",
	})
	if err != nil {
		t.Fatalf("QueryPluginActionHistory(entry_id): %v", err)
	}
	if len(byID) != 1 || byID[0].ID != "hist-new" ||
		!strings.Contains(string(byID[0].Response), "newer") {
		t.Fatalf("entry_id result = %+v", byID)
	}

	missing, err := s.QueryPluginActionHistory(ctx, "site-history-a", PluginActionHistoryQuery{
		EntryID: "hist-other-site",
	})
	if !errors.Is(err, ErrNotFound) || len(missing) != 0 {
		t.Fatalf("cross-site entry_id = %+v err=%v", missing, err)
	}

	otherSite, err := s.QueryPluginActionHistory(ctx, "site-history-b", PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: PluginHistoryResponseAll,
	})
	if err != nil {
		t.Fatalf("QueryPluginActionHistory(other site): %v", err)
	}
	if len(otherSite) != 1 || otherSite[0].ID != "hist-other-site" {
		t.Fatalf("other site entries = %+v", otherSite)
	}

	limited, err := s.QueryPluginActionHistory(ctx, "site-history-a", PluginActionHistoryQuery{
		Limit:        1,
		ResponseMode: PluginHistoryResponseNone,
	})
	if err != nil || len(limited) != 1 || limited[0].ID != "hist-newest-no-response" {
		t.Fatalf("limited = %+v err=%v", limited, err)
	}

	_, err = s.QueryPluginActionHistory(ctx, "site-history-a", PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: PluginHistoryResponseMode("unsupported"),
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported plugin history response mode") {
		t.Fatalf("unknown mode error = %v", err)
	}

	appendPluginHistory(t, s, PluginActionHistoryEntry{
		ID:         "hist-target-failed",
		SiteID:     "site-history-a",
		CreatedAt:  "2026-01-01T00:06:00Z",
		Action:     "exec",
		PluginID:   "desktop.screenshot",
		PluginVer:  "1.0.0",
		DurationMS: 12,
		Request:    json.RawMessage(`{"args":{"action":"capture"}}`),
		Response:   json.RawMessage(`{"result":{"ok":"0","error_code":"capability_unavailable","error_message":"JVM is headless"}}`),
	})
	noneWithFail, err := s.QueryPluginActionHistory(ctx, "site-history-a", PluginActionHistoryQuery{
		Limit:        10,
		ResponseMode: PluginHistoryResponseNone,
	})
	if err != nil {
		t.Fatalf("QueryPluginActionHistory(none, failed): %v", err)
	}
	if len(noneWithFail) == 0 || noneWithFail[0].ID != "hist-target-failed" ||
		noneWithFail[0].ResultOK != "0" ||
		noneWithFail[0].ResultErrorCode != "capability_unavailable" ||
		noneWithFail[0].ResultErrorMessage != "JVM is headless" ||
		len(noneWithFail[0].Response) != 0 {
		t.Fatalf("none-mode target failure summary = %+v", noneWithFail[0])
	}
	if noneWithFail[2].ResultOK != "1" {
		t.Fatalf("none-mode success summary = %+v", noneWithFail[2])
	}
}

func TestQueryPluginActionHistoryRejectsInvalidStoredJSON(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name         string
		requestJSON  string
		responseJSON string
		query        PluginActionHistoryQuery
		wantField    string
	}{
		{
			name:         "all-invalid-response",
			requestJSON:  `{"args":{}}`,
			responseJSON: `{"result":`,
			query:        PluginActionHistoryQuery{Limit: 10, ResponseMode: PluginHistoryResponseAll},
			wantField:    "response_json",
		},
		{
			name:         "latest-invalid-response",
			requestJSON:  `{"args":{}}`,
			responseJSON: `{"result":`,
			query:        PluginActionHistoryQuery{Limit: 10, ResponseMode: PluginHistoryResponseLatest},
			wantField:    "response_json",
		},
		{
			name:         "entry-id-invalid-response",
			requestJSON:  `{"args":{}}`,
			responseJSON: `{"result":`,
			query:        PluginActionHistoryQuery{EntryID: "hist-bad"},
			wantField:    "response_json",
		},
		{
			name:         "none-invalid-request",
			requestJSON:  `{"args":`,
			responseJSON: `{"result":{"ok":"1"}}`,
			query:        PluginActionHistoryQuery{Limit: 10, ResponseMode: PluginHistoryResponseNone},
			wantField:    "request_json",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openPluginHistoryStore(t)
			createPluginHistorySite(t, s, "site-invalid-json")
			if _, err := s.db.Exec(
				`INSERT INTO site_plugin_history
				 (id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json, response_json)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				"hist-bad", "site-invalid-json", "2026-01-01T00:00:00Z",
				"exec", "desktop.screenshot", "1.0.0", 0, "", tc.requestJSON, tc.responseJSON,
			); err != nil {
				t.Fatalf("insert malformed history: %v", err)
			}
			_, err := s.QueryPluginActionHistory(ctx, "site-invalid-json", tc.query)
			if err == nil || !strings.Contains(err.Error(), tc.wantField) {
				t.Fatalf("invalid JSON error = %v", err)
			}
		})
	}
}
