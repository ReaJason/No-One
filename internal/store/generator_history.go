package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultGeneratorHistoryLimit = 50
	MaxGeneratorHistoryLimit     = 100
)

type GeneratorHistoryEntry struct {
	ID                 string          `json:"id"`
	CreatedAt          string          `json:"created_at"`
	Runtime            string          `json:"runtime"`
	Mode               string          `json:"mode"`
	ProfileID          string          `json:"profile_id,omitempty"`
	TrafficProfileID   string          `json:"traffic_profile_id,omitempty"`
	TrafficProfileName string          `json:"traffic_profile_name,omitempty"`
	TrafficProfileHash string          `json:"traffic_profile_hash,omitempty"`
	Filename           string          `json:"filename"`
	SHA256             string          `json:"sha256"`
	ByteSize           int             `json:"byte_size"`
	JavaOptions        json.RawMessage `json:"java_options,omitempty"`
	DotNetOptions      json.RawMessage `json:"dotnet_options,omitempty"`
	Script             json.RawMessage `json:"script"`
}

func (s *Store) migrateGeneratorHistoryTable() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS generator_history (
			id TEXT PRIMARY KEY,
			created_at TEXT NOT NULL,
			runtime TEXT NOT NULL CHECK(runtime IN ('java','php','dotnet','nodejs','asp')),
			mode TEXT NOT NULL CHECK(mode IN ('builtin','javagen','dotnetgen')),
			profile_id TEXT NOT NULL DEFAULT '',
			traffic_profile_id TEXT NOT NULL DEFAULT '',
			traffic_profile_name TEXT NOT NULL DEFAULT '',
			traffic_profile_hash TEXT NOT NULL DEFAULT '',
			filename TEXT NOT NULL,
			sha256 TEXT NOT NULL,
			byte_size INTEGER NOT NULL DEFAULT 0,
			java_options_json TEXT NOT NULL DEFAULT '',
			dotnet_options_json TEXT NOT NULL DEFAULT '',
			script_json TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_generator_history_created
			ON generator_history(created_at DESC, id DESC);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate generator_history failed: %w", err)
		}
	}
	if err := s.ensureColumn("generator_history", "dotnet_options_json", `TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	return s.migrateGeneratorHistoryModeConstraint()
}

func (s *Store) migrateGeneratorHistoryModeConstraint() error {
	var tableSQL string
	if err := s.db.QueryRow(`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = 'generator_history'`).Scan(&tableSQL); err != nil {
		return err
	}
	if strings.Contains(tableSQL, "'dotnetgen'") {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	statements := []string{
		`DROP TABLE IF EXISTS generator_history_migration`,
		`CREATE TABLE generator_history_migration (
			id TEXT PRIMARY KEY,
			created_at TEXT NOT NULL,
			runtime TEXT NOT NULL CHECK(runtime IN ('java','php','dotnet','nodejs','asp')),
			mode TEXT NOT NULL CHECK(mode IN ('builtin','javagen','dotnetgen')),
			profile_id TEXT NOT NULL DEFAULT '',
			traffic_profile_id TEXT NOT NULL DEFAULT '',
			traffic_profile_name TEXT NOT NULL DEFAULT '',
			traffic_profile_hash TEXT NOT NULL DEFAULT '',
			filename TEXT NOT NULL,
			sha256 TEXT NOT NULL,
			byte_size INTEGER NOT NULL DEFAULT 0,
			java_options_json TEXT NOT NULL DEFAULT '',
			dotnet_options_json TEXT NOT NULL DEFAULT '',
			script_json TEXT NOT NULL
		)`,
		`INSERT INTO generator_history_migration
		 (id, created_at, runtime, mode, profile_id, traffic_profile_id, traffic_profile_name, traffic_profile_hash, filename, sha256, byte_size, java_options_json, dotnet_options_json, script_json)
		 SELECT id, created_at, runtime, mode, profile_id, traffic_profile_id, traffic_profile_name, traffic_profile_hash, filename, sha256, byte_size, java_options_json, dotnet_options_json, script_json
		 FROM generator_history`,
		`DROP TABLE generator_history`,
		`ALTER TABLE generator_history_migration RENAME TO generator_history`,
		`CREATE INDEX IF NOT EXISTS idx_generator_history_created
			ON generator_history(created_at DESC, id DESC)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return fmt.Errorf("migrate generator_history mode constraint: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit generator_history mode migration: %w", err)
	}
	return nil
}

func isValidGeneratorRuntime(rt string) bool {
	switch rt {
	case "java", "php", "dotnet", "nodejs", "asp":
		return true
	default:
		return false
	}
}

func isValidGeneratorMode(mode string) bool {
	return mode == "builtin" || mode == "javagen" || mode == "dotnetgen"
}

func (s *Store) ListGeneratorHistory(ctx context.Context, limit int) ([]GeneratorHistoryEntry, error) {
	if limit <= 0 || limit > MaxGeneratorHistoryLimit {
		limit = DefaultGeneratorHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, created_at, runtime, mode, profile_id, traffic_profile_id, traffic_profile_name, traffic_profile_hash, filename, sha256, byte_size, java_options_json, dotnet_options_json, script_json
		 FROM generator_history
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []GeneratorHistoryEntry{}
	for rows.Next() {
		var (
			item              GeneratorHistoryEntry
			javaOptionsJSON   string
			dotnetOptionsJSON string
			scriptJSON        string
		)
		if err := rows.Scan(
			&item.ID,
			&item.CreatedAt,
			&item.Runtime,
			&item.Mode,
			&item.ProfileID,
			&item.TrafficProfileID,
			&item.TrafficProfileName,
			&item.TrafficProfileHash,
			&item.Filename,
			&item.SHA256,
			&item.ByteSize,
			&javaOptionsJSON,
			&dotnetOptionsJSON,
			&scriptJSON,
		); err != nil {
			return nil, err
		}
		if javaOptionsJSON != "" {
			if !json.Valid([]byte(javaOptionsJSON)) {
				return nil, fmt.Errorf("invalid generator_history java_options_json for entry %s", item.ID)
			}
			item.JavaOptions = json.RawMessage(javaOptionsJSON)
		}
		if dotnetOptionsJSON != "" {
			if !json.Valid([]byte(dotnetOptionsJSON)) {
				return nil, fmt.Errorf("invalid generator_history dotnet_options_json for entry %s", item.ID)
			}
			item.DotNetOptions = json.RawMessage(dotnetOptionsJSON)
		}
		if !json.Valid([]byte(scriptJSON)) {
			return nil, fmt.Errorf("invalid generator_history script_json for entry %s", item.ID)
		}
		item.Script = json.RawMessage(scriptJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) AppendGeneratorHistory(ctx context.Context, entry GeneratorHistoryEntry, maxEntries int) (*GeneratorHistoryEntry, error) {
	entry.ID = strings.TrimSpace(entry.ID)
	entry.Runtime = strings.ToLower(strings.TrimSpace(entry.Runtime))
	entry.Mode = strings.ToLower(strings.TrimSpace(entry.Mode))
	entry.ProfileID = strings.TrimSpace(entry.ProfileID)
	entry.TrafficProfileID = strings.TrimSpace(entry.TrafficProfileID)
	entry.TrafficProfileName = strings.TrimSpace(entry.TrafficProfileName)
	entry.TrafficProfileHash = strings.TrimSpace(entry.TrafficProfileHash)
	entry.Filename = strings.TrimSpace(entry.Filename)
	entry.SHA256 = strings.ToLower(strings.TrimSpace(entry.SHA256))

	if entry.ID == "" {
		return nil, fmt.Errorf("generator history entry id is required")
	}
	if !isValidGeneratorRuntime(entry.Runtime) {
		return nil, fmt.Errorf("invalid generator history runtime %q", entry.Runtime)
	}
	if !isValidGeneratorMode(entry.Mode) {
		return nil, fmt.Errorf("invalid generator history mode %q", entry.Mode)
	}
	if entry.Filename == "" || entry.SHA256 == "" {
		return nil, fmt.Errorf("generator history filename and sha256 are required")
	}
	if len(entry.Script) == 0 || !json.Valid(entry.Script) {
		return nil, fmt.Errorf("generator history script must be valid JSON")
	}
	if len(entry.JavaOptions) > 0 && !json.Valid(entry.JavaOptions) {
		return nil, fmt.Errorf("generator history java_options must be valid JSON")
	}
	if len(entry.DotNetOptions) > 0 && !json.Valid(entry.DotNetOptions) {
		return nil, fmt.Errorf("generator history dotnet_options must be valid JSON")
	}
	if entry.ByteSize < 0 {
		entry.ByteSize = 0
	}
	if maxEntries <= 0 || maxEntries > MaxGeneratorHistoryLimit {
		maxEntries = DefaultGeneratorHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM generator_history
		 WHERE runtime = ? AND mode = ? AND profile_id = ? AND traffic_profile_id = ? AND sha256 = ?`,
		entry.Runtime, entry.Mode, entry.ProfileID, entry.TrafficProfileID, entry.SHA256,
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO generator_history
		 (id, created_at, runtime, mode, profile_id, traffic_profile_id, traffic_profile_name, traffic_profile_hash, filename, sha256, byte_size, java_options_json, dotnet_options_json, script_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID,
		entry.CreatedAt,
		entry.Runtime,
		entry.Mode,
		entry.ProfileID,
		entry.TrafficProfileID,
		entry.TrafficProfileName,
		entry.TrafficProfileHash,
		entry.Filename,
		entry.SHA256,
		entry.ByteSize,
		string(entry.JavaOptions),
		string(entry.DotNetOptions),
		string(entry.Script),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM generator_history
		 WHERE id NOT IN (
		     SELECT id FROM generator_history
		     ORDER BY created_at DESC, id DESC
		     LIMIT ?
		 )`,
		maxEntries,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *Store) DeleteGeneratorHistory(ctx context.Context, entryID string) error {
	trimmed := strings.TrimSpace(entryID)
	if trimmed == "" {
		return ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM generator_history WHERE id = ?`, trimmed)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}
