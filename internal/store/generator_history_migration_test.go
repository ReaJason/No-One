package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

const legacyGeneratorHistoryDDL = `CREATE TABLE generator_history (
	id TEXT PRIMARY KEY,
	created_at TEXT NOT NULL,
	runtime TEXT NOT NULL CHECK(runtime IN ('java','php','dotnet','nodejs','asp')),
	mode TEXT NOT NULL CHECK(mode IN ('builtin','javagen')),
	profile_id TEXT NOT NULL DEFAULT '',
	traffic_profile_id TEXT NOT NULL DEFAULT '',
	traffic_profile_name TEXT NOT NULL DEFAULT '',
	traffic_profile_hash TEXT NOT NULL DEFAULT '',
	filename TEXT NOT NULL,
	sha256 TEXT NOT NULL,
	byte_size INTEGER NOT NULL DEFAULT 0,
	java_options_json TEXT NOT NULL DEFAULT '',
	script_json TEXT NOT NULL
)`

func TestGeneratorHistorySchema13To14MigrationPreservesRowsAndEnablesDotNetGen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v13.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	if _, err := s.db.Exec(`DROP TABLE generator_history`); err != nil {
		t.Fatalf("drop current generator_history: %v", err)
	}
	if _, err := s.db.Exec(legacyGeneratorHistoryDDL); err != nil {
		t.Fatalf("create legacy generator_history: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO generator_history
		(id, created_at, runtime, mode, profile_id, filename, sha256, byte_size, script_json)
		VALUES
		('legacy-builtin', '2026-01-01T00:00:00Z', 'dotnet', 'builtin', 'iis-ashx', 'connector.ashx', '1111', 64, '{"runtime":"dotnet","filename":"connector.ashx"}'),
		('legacy-java', '2026-01-01T01:00:00Z', 'java', 'javagen', 'tomcat/filter/DefaultBase64', 'filter.b64', '2222', 128, '{"runtime":"java","filename":"filter.b64"}')`); err != nil {
		t.Fatalf("insert legacy history: %v", err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 13`); err != nil {
		t.Fatalf("set schema 13: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close schema 13 store: %v", err)
	}

	migrated, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open schema 13 database: %v", err)
	}
	defer migrated.Close()

	version, err := migrated.UserVersion()
	if err != nil || version != SchemaVersion {
		t.Fatalf("user_version = %d err=%v, want %d", version, err, SchemaVersion)
	}
	backups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", dbPath, SchemaVersion))
	if err != nil || len(backups) != 1 {
		t.Fatalf("schema%d backup = %v err=%v, want 1", SchemaVersion, backups, err)
	}
	var backupVersion int
	backupDB := openSQLiteReadOnly(t, backups[0])
	if err := backupDB.QueryRow(`PRAGMA user_version`).Scan(&backupVersion); err != nil || backupVersion != 13 {
		_ = backupDB.Close()
		t.Fatalf("backup user_version = %d err=%v, want 13", backupVersion, err)
	}
	_ = backupDB.Close()

	var tableSQL string
	if err := migrated.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='generator_history'`).Scan(&tableSQL); err != nil {
		t.Fatalf("read migrated generator_history DDL: %v", err)
	}
	if !strings.Contains(tableSQL, "'dotnetgen'") || !strings.Contains(tableSQL, "dotnet_options_json") {
		t.Fatalf("migrated generator_history DDL lacks dotnetgen support: %s", tableSQL)
	}
	preserved, err := migrated.ListGeneratorHistory(ctx, 10)
	if err != nil || len(preserved) != 2 || preserved[0].ID != "legacy-java" || preserved[1].ID != "legacy-builtin" {
		t.Fatalf("preserved history = %+v err=%v", preserved, err)
	}

	options := json.RawMessage(`{"mode":"advanced","container":"aspnet_core","component":"middleware","target_version":"net8","namespace":"Lab.Host","class_name":"ConnectorMiddleware","assembly_name":"Lab.Host","route_pattern":"/api/{*path}","http_methods":["POST","PUT"]}`)
	script := json.RawMessage(`{"runtime":"dotnet","profile":"dotnetgen:aspnet_core/middleware","artifacts":[{"filename":"ConnectorMiddleware.cs","content":"public sealed class ConnectorMiddleware {}"}]}`)
	if _, err := migrated.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
		ID:            "dotnetgen-1",
		CreatedAt:     "2026-01-01T02:00:00Z",
		Runtime:       "dotnet",
		Mode:          "dotnetgen",
		ProfileID:     "aspnet_core/middleware",
		Filename:      "ConnectorMiddleware.cs",
		SHA256:        "3333",
		ByteSize:      256,
		DotNetOptions: options,
		Script:        script,
	}, 2); err != nil {
		t.Fatalf("AppendGeneratorHistory(dotnetgen-1): %v", err)
	}
	if _, err := migrated.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
		ID:            "dotnetgen-2",
		CreatedAt:     "2026-01-01T03:00:00Z",
		Runtime:       "dotnet",
		Mode:          "dotnetgen",
		ProfileID:     "aspnet_core/middleware",
		Filename:      "ConnectorMiddleware.cs",
		SHA256:        "3333",
		ByteSize:      256,
		DotNetOptions: options,
		Script:        script,
	}, 2); err != nil {
		t.Fatalf("AppendGeneratorHistory(dotnetgen-2): %v", err)
	}
	finalHistory, err := migrated.ListGeneratorHistory(ctx, 10)
	if err != nil {
		t.Fatalf("ListGeneratorHistory final: %v", err)
	}
	if len(finalHistory) != 2 || finalHistory[0].ID != "dotnetgen-2" || finalHistory[1].ID != "legacy-java" {
		t.Fatalf("final history = %+v, want deduplicated dotnetgen-2 plus legacy-java", finalHistory)
	}
	if finalHistory[0].Mode != "dotnetgen" || string(finalHistory[0].DotNetOptions) != string(options) {
		t.Fatalf("migrated dotnetgen entry = %+v", finalHistory[0])
	}
}

func TestGeneratorHistorySchema13MigrationFailureRestoresSchema13(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v13-fail.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	if _, err := s.db.Exec(`DROP TABLE generator_history`); err != nil {
		t.Fatalf("drop current generator_history: %v", err)
	}
	if _, err := s.db.Exec(strings.Replace(
		legacyGeneratorHistoryDDL,
		"mode TEXT NOT NULL CHECK(mode IN ('builtin','javagen'))",
		"mode TEXT NOT NULL",
		1,
	)); err != nil {
		t.Fatalf("create unconstrained legacy generator_history: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO generator_history
		(id, created_at, runtime, mode, filename, sha256, script_json)
		VALUES ('future-entry', '2026-01-01T00:00:00Z', 'dotnet', 'future_mode', 'future.cs', '4444', '{"runtime":"dotnet"}')`); err != nil {
		t.Fatalf("insert future-mode history: %v", err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 13`); err != nil {
		t.Fatalf("set schema 13: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close schema 13 store: %v", err)
	}

	reopened, err := Open(dbPath)
	if err == nil {
		_ = reopened.Close()
		t.Fatal("expected migration to fail on an unsupported generator history mode")
	}
	if !strings.Contains(err.Error(), "migrate generator_history mode constraint") {
		t.Fatalf("Open error = %v, want generator history mode migration failure", err)
	}
	backups, backupErr := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", dbPath, SchemaVersion))
	if backupErr != nil || len(backups) != 1 {
		t.Fatalf("retained schema%d backup = %v err=%v, want 1", SchemaVersion, backups, backupErr)
	}
	restored := openSQLiteReadOnly(t, dbPath)
	defer restored.Close()
	var restoredVersion int
	if err := restored.QueryRow(`PRAGMA user_version`).Scan(&restoredVersion); err != nil || restoredVersion != 13 {
		t.Fatalf("restored user_version = %d err=%v, want 13", restoredVersion, err)
	}
	var restoredID, restoredMode string
	if err := restored.QueryRow(`SELECT id, mode FROM generator_history WHERE id='future-entry'`).Scan(&restoredID, &restoredMode); err != nil {
		t.Fatalf("query restored legacy row: %v", err)
	}
	if restoredID != "future-entry" || restoredMode != "future_mode" {
		t.Fatalf("restored row = %s/%s, want future-entry/future_mode", restoredID, restoredMode)
	}
}
