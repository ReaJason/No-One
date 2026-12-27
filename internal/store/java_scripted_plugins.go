package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/sqlitedb"
)

type JavaScriptedPluginRecord struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Source         string `json:"source"`
	Method         string `json:"method"`
	ParentSpecJSON string `json:"parent_spec_json"`
	TargetRelease  int    `json:"target_release"`
	ArgsSchemaJSON string `json:"args_schema_json"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

func (s *Store) migrateJavaScriptedPlugins() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS java_scripted_plugins (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL,
			method TEXT NOT NULL DEFAULT '',
			parent_spec_json TEXT NOT NULL DEFAULT '{"kind":"tccl"}',
			target_release INTEGER NOT NULL DEFAULT 0,
			args_schema_json TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_java_scripted_plugins_updated_at
			ON java_scripted_plugins(updated_at DESC, name ASC);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate java_scripted_plugins failed: %w", err)
		}
	}
	return nil
}

func scanJavaScriptedPlugin(sc rowScanner) (*JavaScriptedPluginRecord, error) {
	var rec JavaScriptedPluginRecord
	err := sc.Scan(
		&rec.ID,
		&rec.Name,
		&rec.Description,
		&rec.Source,
		&rec.Method,
		&rec.ParentSpecJSON,
		&rec.TargetRelease,
		&rec.ArgsSchemaJSON,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(rec.ParentSpecJSON) == "" {
		rec.ParentSpecJSON = `{"kind":"tccl"}`
	}
	if strings.TrimSpace(rec.ArgsSchemaJSON) == "" {
		rec.ArgsSchemaJSON = `[]`
	}
	return &rec, nil
}

func (s *Store) ListJavaScriptedPlugins(ctx context.Context) ([]JavaScriptedPluginRecord, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, name, description, source, method, parent_spec_json, target_release, args_schema_json, created_at, updated_at
		 FROM java_scripted_plugins
		 ORDER BY updated_at DESC, name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaScriptedPluginRecord{}
	for rows.Next() {
		rec, err := scanJavaScriptedPlugin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

func (s *Store) GetJavaScriptedPlugin(ctx context.Context, id string) (*JavaScriptedPluginRecord, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, name, description, source, method, parent_spec_json, target_release, args_schema_json, created_at, updated_at
		 FROM java_scripted_plugins WHERE id = ?`, id)
	return scanJavaScriptedPlugin(row)
}

func (s *Store) CreateJavaScriptedPlugin(ctx context.Context, rec JavaScriptedPluginRecord) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = rec.CreatedAt
	}
	if strings.TrimSpace(rec.ParentSpecJSON) == "" {
		rec.ParentSpecJSON = `{"kind":"tccl"}`
	}
	if strings.TrimSpace(rec.ArgsSchemaJSON) == "" {
		rec.ArgsSchemaJSON = `[]`
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO java_scripted_plugins
		 (id, name, description, source, method, parent_spec_json, target_release, args_schema_json, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.Name, rec.Description, rec.Source, rec.Method,
		rec.ParentSpecJSON, rec.TargetRelease, rec.ArgsSchemaJSON, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return ErrConflict
		}
		return err
	}
	return nil
}

func (s *Store) UpdateJavaScriptedPlugin(ctx context.Context, rec JavaScriptedPluginRecord) error {
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(rec.ParentSpecJSON) == "" {
		rec.ParentSpecJSON = `{"kind":"tccl"}`
	}
	if strings.TrimSpace(rec.ArgsSchemaJSON) == "" {
		rec.ArgsSchemaJSON = `[]`
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE java_scripted_plugins
		 SET name = ?, description = ?, source = ?, method = ?, parent_spec_json = ?, target_release = ?, args_schema_json = ?, updated_at = ?
		 WHERE id = ?`,
		rec.Name, rec.Description, rec.Source, rec.Method,
		rec.ParentSpecJSON, rec.TargetRelease, rec.ArgsSchemaJSON, rec.UpdatedAt, rec.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ImportJavaScriptedPlugins(ctx context.Context, records []JavaScriptedPluginRecord) (int, int, error) {
	imported, _, existing, err := s.ImportJavaScriptedPluginsOpt(ctx, records, false)
	return imported, existing, err
}

func (s *Store) ImportJavaScriptedPluginsOpt(ctx context.Context, records []JavaScriptedPluginRecord, overwrite bool) (imported, updated, existing int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, rec := range records {
		if strings.TrimSpace(rec.CreatedAt) == "" {
			rec.CreatedAt = now
		}
		if strings.TrimSpace(rec.UpdatedAt) == "" {
			rec.UpdatedAt = rec.CreatedAt
		}
		if strings.TrimSpace(rec.ParentSpecJSON) == "" {
			rec.ParentSpecJSON = `{"kind":"tccl"}`
		}
		if strings.TrimSpace(rec.ArgsSchemaJSON) == "" {
			rec.ArgsSchemaJSON = `[]`
		}
		if !overwrite {
			res, execErr := tx.ExecContext(ctx,
				`INSERT INTO java_scripted_plugins
				 (id, name, description, source, method, parent_spec_json, target_release, args_schema_json, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				 ON CONFLICT(id) DO NOTHING`,
				rec.ID, rec.Name, rec.Description, rec.Source, rec.Method,
				rec.ParentSpecJSON, rec.TargetRelease, rec.ArgsSchemaJSON, rec.CreatedAt, rec.UpdatedAt,
			)
			if execErr != nil {
				return 0, 0, 0, execErr
			}
			n, _ := res.RowsAffected()
			if n > 0 {
				imported++
			} else {
				existing++
			}
			continue
		}

		var marker int
		qErr := tx.QueryRowContext(ctx, `SELECT 1 FROM java_scripted_plugins WHERE id = ?`, rec.ID).Scan(&marker)
		switch {
		case errors.Is(qErr, sql.ErrNoRows):
			if _, execErr := tx.ExecContext(ctx,
				`INSERT INTO java_scripted_plugins
				 (id, name, description, source, method, parent_spec_json, target_release, args_schema_json, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				rec.ID, rec.Name, rec.Description, rec.Source, rec.Method,
				rec.ParentSpecJSON, rec.TargetRelease, rec.ArgsSchemaJSON, rec.CreatedAt, rec.UpdatedAt,
			); execErr != nil {
				return 0, 0, 0, execErr
			}
			imported++
		case qErr == nil:
			if _, execErr := tx.ExecContext(ctx,
				`UPDATE java_scripted_plugins
				 SET name = ?, description = ?, source = ?, method = ?, parent_spec_json = ?, target_release = ?, args_schema_json = ?, updated_at = ?
				 WHERE id = ?`,
				rec.Name, rec.Description, rec.Source, rec.Method,
				rec.ParentSpecJSON, rec.TargetRelease, rec.ArgsSchemaJSON, rec.UpdatedAt, rec.ID,
			); execErr != nil {
				return 0, 0, 0, execErr
			}
			updated++
		default:
			return 0, 0, 0, qErr
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, err
	}
	return imported, updated, existing, nil
}

func (s *Store) DeleteJavaScriptedPlugin(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM java_scripted_plugins WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
