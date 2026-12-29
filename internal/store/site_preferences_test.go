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
			Shell:           new("bash"),
			ShellPath:       new("/bin/bash"),
			CommandTemplate: new("{{command}} 2>&1"),
			Encoding:        new("gbk"),
			TimeoutMS:       new(25000),
			WrapLines:       new(true),
			Cwd:             new("/var/www"),
		},
		Diagnostics: &SiteDiagnosticsPreferences{
			ActiveTab: new("env"),
		},
	})
	if err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(first): %v", err)
	}
	if first.Terminal == nil || *first.Terminal.Shell != "bash" || *first.Terminal.ShellPath != "/bin/bash" ||
		*first.Terminal.CommandTemplate != "{{command}} 2>&1" || *first.Terminal.Encoding != "gbk" ||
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
	if second.Terminal == nil || *second.Terminal.Shell != "powershell" || *second.Terminal.ShellPath != "/bin/bash" ||
		*second.Terminal.CommandTemplate != "{{command}} 2>&1" || *second.Terminal.Encoding != "gbk" ||
		*second.Terminal.TimeoutMS != 25000 || !*second.Terminal.WrapLines || *second.Terminal.Cwd != "/var/www" {
		t.Fatalf("merged terminal prefs = %+v", second.Terminal)
	}
	if second.Diagnostics == nil || *second.Diagnostics.ActiveTab != "env" {
		t.Fatalf("preserved diagnostics prefs = %+v", second.Diagnostics)
	}

	linuxAudit, err := s.PatchSiteWorkspacePreferences(ctx, "site-pref-1", SiteWorkspacePreferences{
		Diagnostics: &SiteDiagnosticsPreferences{
			ActiveTab: new("linux_audit"),
		},
	})
	if err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(linux_audit): %v", err)
	}
	if linuxAudit.Diagnostics == nil || linuxAudit.Diagnostics.ActiveTab == nil || *linuxAudit.Diagnostics.ActiveTab != "linux_audit" {
		t.Fatalf("linux_audit diagnostics prefs = %+v", linuxAudit.Diagnostics)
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
		Terminal: &SiteTerminalPreferences{ShellPath: new("bin/bash")},
	}); err == nil {
		t.Fatal("expected relative terminal.shell_path to fail validation")
	}
	if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-pref-1", SiteWorkspacePreferences{
		Terminal: &SiteTerminalPreferences{CommandTemplate: new("echo no-placeholder")},
	}); err == nil {
		t.Fatal("expected terminal.command_template without placeholder to fail validation")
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

func TestSiteConnectionPreferencesValidationAndRoundTrip(t *testing.T) {
	valid := SiteConnectionPreferences{
		OperationURLs:     []string{"https://a.example/x.jsp", "https://b.example/x.jsp:8443"},
		UploadURLs:        []string{"https://u.example/x.jsp"},
		Strategy:          SiteConnectionStrategyRoundRob,
		PayloadSplitBytes: 65536,
	}
	if err := ValidateSiteConnectionPreferences(valid); err != nil {
		t.Fatalf("valid connection preferences rejected: %v", err)
	}
	invalid := []SiteConnectionPreferences{
		{OperationURLs: []string{"ftp://a.example/x"}},
		{OperationURLs: []string{"https://a.example/x?a=1"}},
		{OperationURLs: []string{"https://user:pass@a.example/x"}},
		{UploadURLs: []string{"https://a.example/x", "https://a.example/x"}},
		{Strategy: "sequential"},
		{PayloadSplitBytes: 512},
		{PayloadSplitBytes: 2 * 1024 * 1024},
	}
	for i, candidate := range invalid {
		if err := ValidateSiteConnectionPreferences(candidate); err == nil {
			t.Fatalf("invalid connection case %d accepted: %+v", i, candidate)
		}
	}

	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "routing.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	if err := s.CreateSite(ctx, Site{
		ID: "routing-site", Name: "Routing Site", Runtime: "java",
		PSKHex: strings.Repeat("22", 32), CredentialRef: "routing-key", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	saved, err := s.PatchSiteWorkspacePreferences(ctx, "routing-site", SiteWorkspacePreferences{Connection: &valid})
	if err != nil {
		t.Fatalf("patch connection preferences: %v", err)
	}
	if saved.Connection == nil || len(saved.Connection.OperationURLs) != 2 || saved.Connection.Strategy != SiteConnectionStrategyRoundRob || saved.Connection.PayloadSplitBytes != 65536 {
		t.Fatalf("saved connection preferences = %+v", saved.Connection)
	}
	loaded, err := s.GetSiteWorkspacePreferences(ctx, "routing-site")
	if err != nil {
		t.Fatalf("get preferences: %v", err)
	}
	if loaded.Connection == nil || len(loaded.Connection.UploadURLs) != 1 || loaded.Connection.UploadURLs[0] != "https://u.example/x.jsp" {
		t.Fatalf("loaded connection preferences = %+v", loaded.Connection)
	}
	// A later unrelated patch must preserve the connection block.
	preserved, err := s.PatchSiteWorkspacePreferences(ctx, "routing-site", SiteWorkspacePreferences{
		Files: &SiteFilesPreferences{PageSize: new(100)},
	})
	if err != nil {
		t.Fatalf("preserve patch: %v", err)
	}
	if preserved.Connection == nil || preserved.Connection.PayloadSplitBytes != 65536 {
		t.Fatalf("connection block lost after partial patch: %+v", preserved.Connection)
	}
	if _, err := s.PatchSiteWorkspacePreferences(ctx, "routing-site", SiteWorkspacePreferences{
		Connection: &SiteConnectionPreferences{OperationURLs: []string{"invalid-url"}},
	}); err == nil {
		t.Fatal("expected invalid connection patch rejection")
	}
}

func TestSiteConnectionPreferencesDubboURLValidationAndFamilyBinding(t *testing.T) {
	valid := SiteConnectionPreferences{
		OperationURLs: []string{
			"dubbo://127.0.0.1:20880",
			"dubbo://[::1]:20881/",
		},
		UploadURLs: []string{"dubbo://127.0.0.1:20882"},
		Strategy:   SiteConnectionStrategyRoundRob,
	}
	if err := ValidateSiteConnectionPreferences(valid); err != nil {
		t.Fatalf("valid Dubbo connection preferences rejected: %v", err)
	}
	if err := ValidateSiteConnectionPreferencesForEndpoint(valid, "dubbo://127.0.0.1:20880"); err != nil {
		t.Fatalf("Dubbo endpoint rejected matching Dubbo pool: %v", err)
	}
	if err := ValidateSiteConnectionPreferencesForEndpoint(
		SiteConnectionPreferences{OperationURLs: []string{"http://127.0.0.1:20880"}},
		"dubbo://127.0.0.1:20880",
	); err == nil {
		t.Fatal("Dubbo endpoint accepted HTTP pool")
	}

	invalid := []SiteConnectionPreferences{
		{OperationURLs: []string{"http://127.0.0.1:20880", "dubbo://127.0.0.1:20881"}},
		{OperationURLs: []string{"dubbo://127.0.0.1"}},
		{OperationURLs: []string{"dubbo://127.0.0.1:0"}},
		{OperationURLs: []string{"dubbo://127.0.0.1:65536"}},
		{OperationURLs: []string{"dubbo://127.0.0.1:20880/service"}},
		{OperationURLs: []string{"dubbo://127.0.0.1:20880?group=a"}},
		{OperationURLs: []string{"dubbo://127.0.0.1:20880#fragment"}},
		{OperationURLs: []string{"dubbo://user:pass@127.0.0.1:20880"}},
	}
	for index, preferences := range invalid {
		if err := ValidateSiteConnectionPreferences(preferences); err == nil {
			t.Fatalf("invalid Dubbo connection case %d accepted: %+v", index, preferences)
		}
	}
}

func TestListAllSiteConnectionPreferences(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "batch-prefs.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	// Empty table should return empty non-nil map without error.
	empty, err := s.ListAllSiteConnectionPreferences(ctx)
	if err != nil {
		t.Fatalf("ListAllSiteConnectionPreferences(empty): %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty prefs = %+v, want empty map", empty)
	}

	siteIDs := []string{"site-conn", "site-other-only", "site-no-row", "site-empty-json", "site-corrupt-json"}
	for _, id := range siteIDs {
		if err := s.CreateSite(ctx, Site{
			ID: id, Name: id, Runtime: "php",
			PSKHex: strings.Repeat("44", 32), CredentialRef: id + "-key", CreatedAt: "2026-01-01T00:00:00Z",
		}); err != nil {
			t.Fatalf("CreateSite(%s): %v", id, err)
		}
	}

	wantConn := SiteConnectionPreferences{
		OperationURLs:     []string{"https://op.example/a.php"},
		UploadURLs:        []string{"https://up.example/a.php"},
		Strategy:          SiteConnectionStrategyRoundRob,
		PayloadSplitBytes: 32768,
	}
	if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-conn", SiteWorkspacePreferences{
		Connection: &wantConn,
	}); err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(site-conn): %v", err)
	}
	if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-other-only", SiteWorkspacePreferences{
		Files: &SiteFilesPreferences{PageSize: new(50)},
	}); err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(site-other-only): %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO site_workspace_preferences (site_id, preferences_json, updated_at) VALUES (?, ?, ?)`,
		"site-empty-json", "   ", "2026-01-01T00:00:00Z",
	); err != nil {
		t.Fatalf("insert empty json row: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO site_workspace_preferences (site_id, preferences_json, updated_at) VALUES (?, ?, ?)`,
		"site-corrupt-json", "{bad-json", "2026-01-01T00:00:00Z",
	); err != nil {
		t.Fatalf("insert corrupt json row: %v", err)
	}

	got, err := s.ListAllSiteConnectionPreferences(ctx)
	if err != nil {
		t.Fatalf("ListAllSiteConnectionPreferences: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(got) = %d (%+v), want 1", len(got), got)
	}
	conn, ok := got["site-conn"]
	if !ok {
		t.Fatalf("missing site-conn in result: %+v", got)
	}
	if len(conn.OperationURLs) != 1 || conn.OperationURLs[0] != wantConn.OperationURLs[0] ||
		len(conn.UploadURLs) != 1 || conn.UploadURLs[0] != wantConn.UploadURLs[0] ||
		conn.Strategy != wantConn.Strategy || conn.PayloadSplitBytes != wantConn.PayloadSplitBytes {
		t.Fatalf("site-conn = %+v, want %+v", conn, wantConn)
	}
	for _, omitted := range []string{"site-other-only", "site-no-row", "site-empty-json", "site-corrupt-json"} {
		if _, exists := got[omitted]; exists {
			t.Errorf("expected %s to be omitted (fallback to empty), got %+v", omitted, got[omitted])
		}
	}
}

func TestSiteDatabasePerConnectionContextPreferences(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "dbprefs.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if err := s.CreateSite(ctx, Site{
		ID: "site-db-ctx", Name: "DB Context Site", Runtime: "java",
		PSKHex: strings.Repeat("33", 32), CredentialRef: "db-ctx-key", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	first, err := s.PatchSiteWorkspacePreferences(ctx, "site-db-ctx", SiteWorkspacePreferences{
		Database: &SiteDatabasePreferences{
			ActiveConnectionID: new("conn_pg"),
			SelectedDatabase:   new("app"),
			SelectedSchema:     new("public"),
			ConnectionContexts: map[string]SiteDatabaseConnContext{
				"conn_pg": {Database: "app", Schema: "public"},
			},
		},
	})
	if err != nil {
		t.Fatalf("patch first connection context: %v", err)
	}
	if first.Database == nil || first.Database.ConnectionContexts["conn_pg"].Schema != "public" {
		t.Fatalf("first database prefs = %+v", first.Database)
	}

	// Patching a second connection merges into ConnectionContexts while preserving conn_pg.
	second, err := s.PatchSiteWorkspacePreferences(ctx, "site-db-ctx", SiteWorkspacePreferences{
		Database: &SiteDatabasePreferences{
			ActiveConnectionID: new("conn_derby"),
			ConnectionContexts: map[string]SiteDatabaseConnContext{
				"conn_derby": {Database: "testdb", Schema: "APP"},
			},
		},
	})
	if err != nil {
		t.Fatalf("patch second connection context: %v", err)
	}
	if second.Database.ConnectionContexts["conn_pg"].Database != "app" ||
		second.Database.ConnectionContexts["conn_derby"].Schema != "APP" {
		t.Fatalf("merged connection contexts = %+v", second.Database.ConnectionContexts)
	}

	// Clearing a single connection's context removes only that key.
	cleared, err := s.PatchSiteWorkspacePreferences(ctx, "site-db-ctx", SiteWorkspacePreferences{
		Database: &SiteDatabasePreferences{
			ConnectionContexts: map[string]SiteDatabaseConnContext{
				"conn_derby": {Database: "", Schema: ""},
			},
		},
	})
	if err != nil {
		t.Fatalf("clear derby context: %v", err)
	}
	if _, exists := cleared.Database.ConnectionContexts["conn_derby"]; exists {
		t.Fatalf("expected conn_derby context cleared, got %+v", cleared.Database.ConnectionContexts)
	}
	if cleared.Database.ConnectionContexts["conn_pg"].Schema != "public" {
		t.Fatalf("expected conn_pg preserved, got %+v", cleared.Database.ConnectionContexts)
	}

	// Validation rejects empty keys and oversized schema values.
	if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-db-ctx", SiteWorkspacePreferences{
		Database: &SiteDatabasePreferences{
			ConnectionContexts: map[string]SiteDatabaseConnContext{
				"   ": {Database: "x"},
			},
		},
	}); err == nil {
		t.Fatal("expected blank connection_contexts key to fail validation")
	}
	if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-db-ctx", SiteWorkspacePreferences{
		Database: &SiteDatabasePreferences{
			ConnectionContexts: map[string]SiteDatabaseConnContext{
				"conn_pg": {Schema: strings.Repeat("a", 257)},
			},
		},
	}); err == nil {
		t.Fatal("expected oversized schema to fail validation")
	}
}

func TestSiteTransferPreferencesValidationMergeAndConcurrency(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "xferprefs.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if err := s.CreateSite(ctx, Site{
		ID: "site-xfer-1", Name: "Xfer Site 1", Runtime: "java",
		PSKHex: strings.Repeat("44", 32), CredentialRef: "xfer-key-1", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// Valid full patch persists and merges cleanly.
	saved, err := s.PatchSiteWorkspacePreferences(ctx, "site-xfer-1", SiteWorkspacePreferences{
		Files: &SiteFilesPreferences{
			Transfer: &SiteTransferPreferences{
				Enabled:                new(true),
				RandomChunkSize:        new(true),
				MinChunkSizeKiB:        new(16),
				MaxChunkSizeKiB:        new(64),
				DelayEnabled:           new(true),
				MinDelayMS:             new(50),
				MaxDelayMS:             new(200),
				TransportMode:          new("force_unary"),
				MaxConcurrentTransfers: new(5),
				ConflictPolicy:         new("rename"),
				RemoteStagingMode:      new("target_dir"),
				PreserveMtime:          new(true),
				PersistPartOnRestart:   new(true),
			},
		},
	})
	if err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences: %v", err)
	}
	if saved.Files == nil || saved.Files.Transfer == nil || *saved.Files.Transfer.MaxConcurrentTransfers != 5 {
		t.Fatalf("unexpected saved transfer prefs: %+v", saved.Files)
	}

	// Partial merge preserves untouched fields.
	merged, err := s.PatchSiteWorkspacePreferences(ctx, "site-xfer-1", SiteWorkspacePreferences{
		Files: &SiteFilesPreferences{
			Transfer: &SiteTransferPreferences{
				VerifyPerChunk: new(true),
			},
		},
	})
	if err != nil {
		t.Fatalf("partial PatchSiteWorkspacePreferences: %v", err)
	}
	if !*merged.Files.Transfer.VerifyPerChunk || *merged.Files.Transfer.MaxChunkSizeKiB != 64 {
		t.Fatalf("expected merged transfer prefs to keep max_chunk_size_kib=64: %+v", merged.Files.Transfer)
	}

	// Concurrency batch query returns enabled site concurrency.
	concMap, err := s.ListAllSiteTransferConcurrency(ctx)
	if err != nil {
		t.Fatalf("ListAllSiteTransferConcurrency: %v", err)
	}
	if concMap["site-xfer-1"] != 5 {
		t.Fatalf("concurrency map = %+v, want site-xfer-1=5", concMap)
	}

	// Invalid bounds rejected.
	invalidPatches := []*SiteTransferPreferences{
		{MinChunkSizeKiB: new(128), MaxChunkSizeKiB: new(64)},
		{MinDelayMS: new(500), MaxDelayMS: new(100)},
		{MaxConcurrentTransfers: new(9)},
		{RemoteTempDir: new("/tmp/../escape")},
		{ConflictPolicy: new("invalid_mode")},
	}
	for i, bad := range invalidPatches {
		if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-xfer-1", SiteWorkspacePreferences{
			Files: &SiteFilesPreferences{Transfer: bad},
		}); err == nil {
			t.Fatalf("invalid transfer patch %d unexpectedly succeeded", i)
		}
	}
}
