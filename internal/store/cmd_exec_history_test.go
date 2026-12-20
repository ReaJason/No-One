package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestCmdExecHistoryCRUDTrimAndCascadeDelete(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "noone.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	site := Site{
		ID:       "site-cmd-hist",
		Name:     "Win Tomcat",
		Runtime:  "java",
		Endpoint: "http://127.0.0.1:8080/api",
		PSKHex:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	base := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for i := range 4 {
		code := i
		dur := int64(10 + i)
		var privilege json.RawMessage
		if i == 2 {
			privilege = json.RawMessage(`{"requested_identity":"elevated","effective_identity":"elevated","identity_label":"NT AUTHORITY\\SYSTEM","elevated":true}`)
		}
		_, err := st.AppendCmdExecHistory(ctx, CmdExecHistoryEntry{
			ID:         fmt.Sprintf("cmdh-%d", i),
			SiteID:     site.ID,
			CreatedAt:  base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
			Cmd:        fmt.Sprintf("echo %d", i),
			CwdBefore:  "/tmp",
			CwdAfter:   "/tmp",
			Shell:      "auto",
			Encoding:   "utf-8",
			ExitCode:   &code,
			Stdout:     fmt.Sprintf("%d\n", i),
			Backend:    "ProcessBuilder",
			DurationMS: &dur,
			Privilege:  privilege,
		}, 3)
		if err != nil {
			t.Fatalf("AppendCmdExecHistory(%d): %v", i, err)
		}
	}

	entries, err := st.ListCmdExecHistory(ctx, site.ID, 10)
	if err != nil {
		t.Fatalf("ListCmdExecHistory: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("len(entries) = %d, want 3 (trimmed to maxPerSite)", len(entries))
	}
	// Entries must be returned in chronological order (oldest -> newest).
	wantCmds := []string{"echo 1", "echo 2", "echo 3"}
	for i, want := range wantCmds {
		if entries[i].Cmd != want {
			t.Fatalf("entries[%d].Cmd = %q, want %q", i, entries[i].Cmd, want)
		}
		if entries[i].ExitCode == nil || *entries[i].ExitCode != i+1 {
			t.Fatalf("entries[%d].ExitCode = %v, want %d", i, entries[i].ExitCode, i+1)
		}
	}
	var persistedPrivilege map[string]any
	if err := json.Unmarshal(entries[1].Privilege, &persistedPrivilege); err != nil {
		t.Fatalf("Unmarshal persisted privilege: %v", err)
	}
	if persistedPrivilege["identity_label"] != `NT AUTHORITY\SYSTEM` {
		t.Fatalf("persisted identity_label = %v", persistedPrivilege["identity_label"])
	}

	if _, err := st.AppendCmdExecHistory(ctx, CmdExecHistoryEntry{
		ID:        "cmdh-invalid-json",
		SiteID:    site.ID,
		Cmd:       "whoami",
		CwdBefore: "/tmp",
		Privilege: json.RawMessage(`{invalid`),
	}, 10); err == nil {
		t.Fatalf("expected AppendCmdExecHistory to reject invalid privilege_json")
	}

	if _, err := st.AppendCmdExecHistory(ctx, CmdExecHistoryEntry{
		ID:           "cmdh-err",
		SiteID:       site.ID,
		Cmd:          "bad-cmd",
		CwdBefore:    "/tmp",
		ErrorMessage: "exec_failed: boom",
	}, 10); err != nil {
		t.Fatalf("AppendCmdExecHistory(error): %v", err)
	}
	if err := st.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	leftover, err := st.ListCmdExecHistory(ctx, site.ID, 10)
	if err != nil {
		t.Fatalf("ListCmdExecHistory after delete site: %v", err)
	}
	if len(leftover) != 0 {
		t.Fatalf("expected cascade delete to remove history, got %d", len(leftover))
	}
}
