package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestSiteWorkspacePreferencesMergeValidateAndCascade(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "prefs.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if err := s.CreateSite(ctx, Site{
		ID:            "site-pref-1",
		Name:          "Pref Site",
		Runtime:       "php",
		PSKHex:        strings.Repeat("11", 32),
		CredentialRef: "site-pref-1-key",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	initial, err := s.GetSiteWorkspacePreferences(ctx, "site-pref-1")
	if err != nil {
		t.Fatalf("GetSiteWorkspacePreferences(empty): %v", err)
	}
	if initial.SiteID != "site-pref-1" || initial.Terminal != nil || initial.Files != nil {
		t.Fatalf("initial preferences = %+v, want empty for site-pref-1", initial)
	}

	first, err := s.PatchSiteWorkspacePreferences(ctx, "site-pref-1", SiteWorkspacePreferences{
		Terminal: &SiteTerminalPreferences{
			Shell:     new("bash"),
			Encoding:  new("gbk"),
			TimeoutMS: new(25000),
			WrapLines: new(true),
			Cwd:       new("/var/www"),
		},
		Diagnostics: &SiteDiagnosticsPreferences{
			ActiveTab: new("env"),
		},
	})
	if err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(first): %v", err)
	}
	if first.Terminal == nil || *first.Terminal.Shell != "bash" || *first.Terminal.Encoding != "gbk" ||
		*first.Terminal.TimeoutMS != 25000 || !*first.Terminal.WrapLines || *first.Terminal.Cwd != "/var/www" {
		t.Fatalf("first terminal prefs = %+v", first.Terminal)
	}

	// Second partial patch preserves prior fields and merges new tool sections.
	second, err := s.PatchSiteWorkspacePreferences(ctx, "site-pref-1", SiteWorkspacePreferences{
		Terminal: &SiteTerminalPreferences{
			Shell: new("powershell"),
		},
		Files: &SiteFilesPreferences{
			TreeOpen:        new(false),
			SortBy:          new("mtime"),
			Order:           new("desc"),
			PageSize:        new(100),
			ReadMode:        new("lines"),
			BytesChunkLimit: new(131072),
			LinesChunkLimit: new(500),
		},
		PortScan: &SitePortScanPreferences{
			TargetIP:      new("10.0.0.5"),
			IncludeCommon: new(false),
			PortsExpr:     new("80,443,8080-8090"),
			TimeoutMS:     new(1500),
			Concurrency:   new(32),
		},
		ProcNet: &SiteProcNetPreferences{
			ViewLayout:          new("proc"),
			SplitRatio:          new(62),
			InspectorHeight:     new(300),
			ProcSortKey:         new("ports"),
			ProcSortDir:         new("desc"),
			PortSortKey:         new("local"),
			PortSortDir:         new("desc"),
			OnlyWithPorts:       new(true),
			OnlyAnomalous:       new(true),
			PortStateFilter:     new("LISTEN"),
			OnlyUnknownPidPorts: new(true),
			CompareWithPrevious: new(true),
			DiffOnlyChanges:     new(true),
		},
		HTTPRepeater: &SiteHTTPRepeaterPreferences{
			TimeoutMS:       new(15000),
			FollowRedirects: new(true),
			InsecureTLS:     new(true),
			HistoryOpen:     new(false),
			ReqTab:          new("headers"),
			RespTab:         new("raw"),
		},
	})
	if err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(second): %v", err)
	}
	if second.Terminal == nil || *second.Terminal.Shell != "powershell" || *second.Terminal.Encoding != "gbk" ||
		*second.Terminal.TimeoutMS != 25000 || !*second.Terminal.WrapLines || *second.Terminal.Cwd != "/var/www" {
		t.Fatalf("merged terminal prefs = %+v", second.Terminal)
	}
	if second.Diagnostics == nil || *second.Diagnostics.ActiveTab != "env" {
		t.Fatalf("preserved diagnostics prefs = %+v", second.Diagnostics)
	}

	reloaded, err := s.GetSiteWorkspacePreferences(ctx, "site-pref-1")
	if err != nil {
		t.Fatalf("GetSiteWorkspacePreferences(reloaded): %v", err)
	}
	if reloaded.Files == nil || *reloaded.Files.TreeOpen || *reloaded.Files.SortBy != "mtime" || *reloaded.Files.PageSize != 100 ||
		*reloaded.Files.ReadMode != "lines" || *reloaded.Files.BytesChunkLimit != 131072 || *reloaded.Files.LinesChunkLimit != 500 {
		t.Fatalf("reloaded files prefs = %+v", reloaded.Files)
	}
	if reloaded.PortScan == nil || *reloaded.PortScan.TargetIP != "10.0.0.5" || *reloaded.PortScan.IncludeCommon ||
		*reloaded.PortScan.PortsExpr != "80,443,8080-8090" || *reloaded.PortScan.TimeoutMS != 1500 || *reloaded.PortScan.Concurrency != 32 {
		t.Fatalf("reloaded portscan prefs = %+v", reloaded.PortScan)
	}
	if reloaded.ProcNet == nil || *reloaded.ProcNet.ViewLayout != "proc" || *reloaded.ProcNet.SplitRatio != 62 ||
		*reloaded.ProcNet.InspectorHeight != 300 || *reloaded.ProcNet.PortStateFilter != "LISTEN" {
		t.Fatalf("reloaded procnet prefs = %+v", reloaded.ProcNet)
	}
	if reloaded.HTTPRepeater == nil || *reloaded.HTTPRepeater.TimeoutMS != 15000 || !*reloaded.HTTPRepeater.FollowRedirects ||
		!*reloaded.HTTPRepeater.InsecureTLS || *reloaded.HTTPRepeater.HistoryOpen || *reloaded.HTTPRepeater.ReqTab != "headers" || *reloaded.HTTPRepeater.RespTab != "raw" {
		t.Fatalf("reloaded http_repeater prefs = %+v", reloaded.HTTPRepeater)
	}

	// Invalid enum / out-of-range values must be rejected without mutating stored data.
	if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-pref-1", SiteWorkspacePreferences{
		Terminal: &SiteTerminalPreferences{Shell: new("zsh")},
	}); err == nil {
		t.Fatal("expected unsupported terminal.shell to fail validation")
	}
	if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-pref-1", SiteWorkspacePreferences{
		PortScan: &SitePortScanPreferences{Concurrency: new(999)},
	}); err == nil {
		t.Fatal("expected out-of-range portscan.concurrency to fail validation")
	}

	// Corrupt JSON must fail explicitly instead of silently returning empty defaults.
	if _, err := s.db.ExecContext(ctx, `UPDATE site_workspace_preferences SET preferences_json = '{bad' WHERE site_id = 'site-pref-1'`); err != nil {
		t.Fatalf("corrupt json update: %v", err)
	}
	if _, err := s.GetSiteWorkspacePreferences(ctx, "site-pref-1"); err == nil {
		t.Fatal("expected corrupt JSON to fail GetSiteWorkspacePreferences")
	}

	// Deleting the site must cascade-delete preferences.
	if err := s.DeleteSite(ctx, "site-pref-1"); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_workspace_preferences WHERE site_id = 'site-pref-1'`).Scan(&count); err != nil {
		t.Fatalf("count site_workspace_preferences: %v", err)
	}
	if count != 0 {
		t.Fatalf("site_workspace_preferences count after DeleteSite = %d, want 0", count)
	}
}
