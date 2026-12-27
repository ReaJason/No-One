package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"noone/internal/portscan"
	"noone/internal/sqlitedb"
)

type PortScanPresetRecord struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	RiskLevel   string `json:"risk_level"`
	Ports       []int  `json:"ports"`
	Builtin     bool   `json:"builtin"`
	SortOrder   int    `json:"sort_order"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func (s *Store) migratePortScanPresets() error {
	var existed int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'port_scan_presets'`).Scan(&existed)
	if err != nil {
		return fmt.Errorf("check port_scan_presets table: %w", err)
	}

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS port_scan_presets (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			risk_level TEXT NOT NULL CHECK(risk_level IN ('critical','high','medium')),
			ports_json TEXT NOT NULL,
			builtin INTEGER NOT NULL DEFAULT 0,
			sort_order INTEGER NOT NULL DEFAULT 100,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_port_scan_presets_name_nocase
			ON port_scan_presets(LOWER(name));`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate port_scan_presets failed: %w", err)
		}
	}
	if existed > 0 {
		return nil
	}
	return s.seedDefaultPortScanPresets()
}

func (s *Store) seedDefaultPortScanPresets() error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, preset := range portscan.DefaultRiskPortPresets() {
		portsJSON, err := json.Marshal(preset.Ports)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(
			`INSERT OR IGNORE INTO port_scan_presets
			 (id, name, description, risk_level, ports_json, builtin, sort_order, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			preset.ID, preset.Name, preset.Description, preset.RiskLevel,
			string(portsJSON), boolToInt(preset.Builtin), preset.SortOrder, now, now,
		); err != nil {
			return fmt.Errorf("seed port_scan_preset %s: %w", preset.ID, err)
		}
	}
	return nil
}

func scanPortScanPreset(sc rowScanner) (*PortScanPresetRecord, error) {
	var rec PortScanPresetRecord
	var portsJSON string
	var builtinInt int
	err := sc.Scan(
		&rec.ID, &rec.Name, &rec.Description, &rec.RiskLevel,
		&portsJSON, &builtinInt, &rec.SortOrder, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rec.Builtin = builtinInt != 0
	if err := json.Unmarshal([]byte(portsJSON), &rec.Ports); err != nil {
		return nil, fmt.Errorf("unmarshal port_scan_preset %s ports: %w", rec.ID, err)
	}
	if rec.Ports == nil {
		rec.Ports = []int{}
	}
	return &rec, nil
}

func (s *Store) ListPortScanPresets(ctx context.Context) ([]PortScanPresetRecord, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, name, description, risk_level, ports_json, builtin, sort_order, created_at, updated_at
		 FROM port_scan_presets
		 ORDER BY sort_order ASC, created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PortScanPresetRecord{}
	for rows.Next() {
		rec, err := scanPortScanPreset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

func (s *Store) GetPortScanPreset(ctx context.Context, id string) (*PortScanPresetRecord, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, name, description, risk_level, ports_json, builtin, sort_order, created_at, updated_at
		 FROM port_scan_presets WHERE id = ?`, id)
	return scanPortScanPreset(row)
}

func (s *Store) CreatePortScanPreset(ctx context.Context, rec PortScanPresetRecord) error {
	portsJSON, err := json.Marshal(rec.Ports)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO port_scan_presets
		 (id, name, description, risk_level, ports_json, builtin, sort_order, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.Name, rec.Description, rec.RiskLevel,
		string(portsJSON), boolToInt(rec.Builtin), rec.SortOrder, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return ErrConflict
		}
		return err
	}
	return nil
}

func (s *Store) UpdatePortScanPreset(ctx context.Context, rec PortScanPresetRecord) error {
	portsJSON, err := json.Marshal(rec.Ports)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE port_scan_presets
		 SET name = ?, description = ?, risk_level = ?, ports_json = ?, sort_order = ?, updated_at = ?
		 WHERE id = ?`,
		rec.Name, rec.Description, rec.RiskLevel, string(portsJSON), rec.SortOrder, rec.UpdatedAt, rec.ID,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return ErrConflict
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeletePortScanPreset(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM port_scan_presets WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ResetBuiltinPortScanPresets(ctx context.Context) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	defaults := portscan.DefaultRiskPortPresets()
	// Remove any built-in rows first so renamed built-in presets cannot collide with canonical names.
	if _, err := tx.ExecContext(ctx, `DELETE FROM port_scan_presets WHERE builtin = 1`); err != nil {
		return err
	}
	for _, preset := range defaults {
		portsJSON, err := json.Marshal(preset.Ports)
		if err != nil {
			return err
		}
		// If a custom preset happened to claim a built-in name, disambiguate its name cleanly rather than failing reset.
		if _, err := tx.ExecContext(ctx,
			`UPDATE port_scan_presets SET name = name || ' (Custom)', updated_at = ?
			 WHERE builtin = 0 AND LOWER(name) = LOWER(?)`,
			now, preset.Name,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO port_scan_presets
			 (id, name, description, risk_level, ports_json, builtin, sort_order, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?)`,
			preset.ID, preset.Name, preset.Description, preset.RiskLevel,
			string(portsJSON), preset.SortOrder, now, now,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}
