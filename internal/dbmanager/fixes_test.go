package dbmanager

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"noone/internal/comm/ntlv"
	"noone/internal/store"
)

func TestNodeSQLiteBackendSupportAndConnectionSpec(t *testing.T) {
	// 1. Validate accepts node_sqlite and rejects unknown backend names.
	validCfg := ConnectionConfig{
		Name:   "node-sqlite",
		Engine: EngineSQLite,
		Path:   "/tmp/app.db",
		NodeJS: &NodeJSConnectionOptions{Backend: "node_sqlite"},
	}
	if err := validCfg.Validate(); err != nil {
		t.Fatalf("Validate(node_sqlite) failed: %v", err)
	}
	invalidCfg := validCfg
	invalidCfg.NodeJS = &NodeJSConnectionOptions{Backend: "bogus_backend"}
	if err := invalidCfg.Validate(); err == nil {
		t.Fatal("Validate(bogus_backend) should fail")
	}

	// 2. AllEnginesForRuntime("nodejs") puts node_sqlite ahead of sqlite_cli with RequiresCLIPath=false.
	var sqliteSpec, oracleSpec *EngineSpec
	for _, eng := range AllEnginesForRuntime("nodejs") {
		e := eng
		switch e.ID {
		case EngineSQLite:
			sqliteSpec = &e
		case EngineOracle:
			oracleSpec = &e
		}
	}
	if sqliteSpec == nil || sqliteSpec.RuntimeSupport == nil {
		t.Fatal("missing sqlite engine runtime support for nodejs")
	}
	if !slices.Equal(sqliteSpec.NodeBackends, []string{"node_sqlite", "sqlite_cli"}) {
		t.Fatalf("sqlite NodeBackends = %v, want [node_sqlite sqlite_cli]", sqliteSpec.NodeBackends)
	}
	if sqliteSpec.RuntimeSupport.DefaultBackend != "node_sqlite" {
		t.Fatalf("sqlite DefaultBackend = %q, want node_sqlite", sqliteSpec.RuntimeSupport.DefaultBackend)
	}
	if sqliteSpec.RuntimeSupport.RequiresCLIPath {
		t.Fatal("sqlite RequiresCLIPath should be false when node_sqlite is default")
	}
	if oracleSpec == nil || oracleSpec.RuntimeSupport == nil || !oracleSpec.RuntimeSupport.RequiresCLIPath {
		t.Fatalf("oracle RequiresCLIPath should remain true: %+v", oracleSpec)
	}

	// 3. Auto (empty) SQLite backend leaves PluginConnectionSpec.Backend empty so Node < 22.5 falls back to sqlite_cli.
	autoSpec, err := BuildConnectionSpec("nodejs", ConnectionConfig{
		Name:   "sqlite-auto",
		Engine: EngineSQLite,
		Path:   "/tmp/auto.db",
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(auto): %v", err)
	}
	if autoSpec.Backend != "" {
		t.Fatalf("auto sqlite Backend = %q, want empty for runtime auto-detection", autoSpec.Backend)
	}

	explicitSpec, err := BuildConnectionSpec("nodejs", validCfg)
	if err != nil {
		t.Fatalf("BuildConnectionSpec(explicit node_sqlite): %v", err)
	}
	if explicitSpec.Backend != "node_sqlite" {
		t.Fatalf("explicit sqlite Backend = %q, want node_sqlite", explicitSpec.Backend)
	}
}

func TestJavaDriverExplicitFlagInSpecAndMap(t *testing.T) {
	defaultSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "pg-default-driver",
		Engine:   EnginePostgreSQL,
		Host:     "127.0.0.1",
		Database: "app",
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(default): %v", err)
	}
	if defaultSpec.Driver == "" {
		t.Fatal("expected default Java driver to be populated")
	}
	if defaultSpec.DriverExplicit {
		t.Fatal("default Java driver must have DriverExplicit=false")
	}
	defaultMap := defaultSpec.ToMap()
	val, exists := defaultMap["driver_explicit"]
	if !exists || val != false {
		t.Fatalf("default ToMap()[driver_explicit] = (%v, %t), want (false, true)", val, exists)
	}

	explicitSpec, err := BuildConnectionSpec("java", ConnectionConfig{
		Name:     "pg-explicit-driver",
		Engine:   EnginePostgreSQL,
		Host:     "127.0.0.1",
		Database: "app",
		Java:     &JavaConnectionOptions{DriverClass: "org.postgresql.Driver"},
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec(explicit): %v", err)
	}
	if !explicitSpec.DriverExplicit {
		t.Fatal("explicit Java driver must have DriverExplicit=true")
	}
	explicitMap := explicitSpec.ToMap()
	val, exists = explicitMap["driver_explicit"]
	if !exists || val != true {
		t.Fatalf("explicit ToMap()[driver_explicit] = (%v, %t), want (true, true)", val, exists)
	}
}

func TestInMemorySQLiteExportRequiresActiveSession(t *testing.T) {
	cases := []struct {
		name string
		cfg  ConnectionConfig
		want bool
	}{
		{"colon memory path", ConnectionConfig{Engine: EngineSQLite, Path: ":memory:"}, true},
		{"jdbc memory url", ConnectionConfig{Engine: EngineSQLite, URLOverride: "jdbc:sqlite::memory:"}, true},
		{"dotnet memory connstr", ConnectionConfig{Engine: EngineSQLite, ConnectionStringOverride: "Data Source=:memory:;Version=3;"}, true},
		{"file sqlite path", ConnectionConfig{Engine: EngineSQLite, Path: "/tmp/app.db"}, false},
		{"non sqlite engine", ConnectionConfig{Engine: EnginePostgreSQL, Database: ":memory:"}, false},
	}
	for _, tc := range cases {
		conn := &Connection{ConnectionConfig: tc.cfg}
		if got := isInMemorySQLite(conn); got != tc.want {
			t.Fatalf("isInMemorySQLite(%s) = %t, want %t", tc.name, got, tc.want)
		}
	}

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "dbmgr.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	if err := st.CreateSite(ctx, store.Site{
		ID:            "site-mem-sqlite",
		Name:          "Mem SQLite Site",
		Runtime:       "java",
		PSKHex:        "0000000000000000000000000000000000000000000000000000000000000001",
		CredentialRef: "site-mem-sqlite-key",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mgr := NewManager(st, t.TempDir())
	defer mgr.Close()

	conn, err := mgr.CreateConnection(ctx, "site-mem-sqlite", ConnectionConfig{
		Name:   "mem-db",
		Engine: EngineSQLite,
		Path:   ":memory:",
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	var exportedWithSID string
	siteCtx := &SiteContext{
		SiteID:  "site-mem-sqlite",
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			if sid := ntlv.ScalarString(args["sid"]); sid != "" {
				exportedWithSID = sid
			}
			return &InvokeResponse{
				Data: map[string]any{
					"ok":   "1",
					"mode": "stateful",
					"sid":  "remote-mem-1",
					"rj":   `{"kind":"rows","columns":[{"name":"v","label":"v","kind":"int"}],"rows":[[1]],"row_count":1,"has_more":false}`,
				},
			}, nil
		},
	}

	// 1. Missing session_id is rejected synchronously before creating any job.
	if _, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "csv",
		SourceSQL:    "SELECT 1",
	}); err == nil {
		t.Fatal("expected in-memory SQLite export without session_id to fail")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeInvalidArgument {
		t.Fatalf("missing session_id err = %v, want invalid_argument", err)
	}

	// 2. Unknown session_id is rejected synchronously.
	if _, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "csv",
		SourceSQL:    "SELECT 1",
		Options:      &ExportOptions{SessionID: "sess-nonexistent"},
	}); err == nil {
		t.Fatal("expected in-memory SQLite export with unknown session_id to fail")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeInvalidArgument {
		t.Fatalf("unknown session_id err = %v, want invalid_argument", err)
	}

	// 3. Active matching session allows StartExport, binds session_id in pipeline, and succeeds.
	mgr.mu.Lock()
	mgr.sessions["sess-live-mem"] = &ActiveSession{
		SessionID:    "sess-live-mem",
		RemoteSID:    "remote-mem-1",
		SiteID:       siteCtx.SiteID,
		ConnectionID: conn.ID,
		Mode:         "stateful",
		ConfigHash:   conn.ConfigHash(),
		CreatedAt:    time.Now(),
		LastUsedAt:   time.Now(),
		execSem:      make(chan struct{}, 1),
	}
	mgr.mu.Unlock()

	job, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "csv",
		SessionID:    "sess-live-mem",
		SourceSQL:    "SELECT 1",
	})
	if err != nil {
		t.Fatalf("StartExport(with active session) unexpected error: %v", err)
	}
	if job.Options == nil || job.Options.SessionID != "sess-live-mem" {
		t.Fatalf("job.Options.SessionID = %+v, want sess-live-mem", job.Options)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, getErr := mgr.GetExport(ctx, siteCtx.SiteID, job.ID)
		if getErr != nil {
			t.Fatalf("GetExport: %v", getErr)
		}
		if cur.Status == "succeeded" {
			if cur.RowsWritten != 1 {
				t.Fatalf("RowsWritten = %d, want 1", cur.RowsWritten)
			}
			if exportedWithSID != "remote-mem-1" {
				t.Fatalf("export pipeline invoked sid = %q, want remote-mem-1", exportedWithSID)
			}
			return
		}
		if cur.Status == "failed" || cur.Status == "cancelled" {
			t.Fatalf("export job ended with status=%s code=%s msg=%s", cur.Status, cur.ErrorCode, cur.ErrorMessage)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for in-memory SQLite export job %s", job.ID)
}
