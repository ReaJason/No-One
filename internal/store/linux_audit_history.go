package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultLinuxAuditHistoryLimit = 20
	MaxLinuxAuditHistoryLimit     = 200
)

type LinuxPrivAuditHistoryEntry struct {
	ID         string          `json:"id"`
	SiteID     string          `json:"site_id"`
	Action     string          `json:"action"`
	CreatedAt  string          `json:"created_at"`
	DurationMS int64           `json:"duration_ms"`
	Summary    json.RawMessage `json:"summary,omitempty"`
	Findings   json.RawMessage `json:"findings,omitempty"`
	Report     json.RawMessage `json:"report,omitempty"`
	RawJSON    string          `json:"raw_json,omitempty"`
}

func (s *Store) migrateLinuxAuditHistoryTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS linux_priv_audit_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			action TEXT NOT NULL,
			summary_json TEXT NOT NULL DEFAULT '{}',
			findings_json TEXT NOT NULL DEFAULT '[]',
			raw_json TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_linux_priv_audit_site_created
			ON linux_priv_audit_history(site_id, created_at DESC, id DESC);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate linux_priv_audit_history failed: %w", err)
		}
	}
	return nil
}

func (s *Store) AppendLinuxPrivAuditHistory(
	ctx context.Context,
	entry LinuxPrivAuditHistoryEntry,
	maxPerSite int,
) (*LinuxPrivAuditHistoryEntry, error) {
	entry.ID = strings.TrimSpace(entry.ID)
	entry.SiteID = strings.TrimSpace(entry.SiteID)
	if entry.ID == "" || entry.SiteID == "" {
		return nil, fmt.Errorf("store: linux audit history id and site_id are required")
	}
	if maxPerSite <= 0 || maxPerSite > MaxLinuxAuditHistoryLimit {
		maxPerSite = DefaultLinuxAuditHistoryLimit
	}
	entry.Action = strings.TrimSpace(entry.Action)
	if entry.Action == "" {
		entry.Action = "all"
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)

	summaryJSON := strings.TrimSpace(string(entry.Summary))
	if summaryJSON == "" {
		summaryJSON = "{}"
	}
	if !json.Valid([]byte(summaryJSON)) {
		return nil, fmt.Errorf("store: linux audit summary_json must be valid JSON")
	}
	findingsJSON := strings.TrimSpace(string(entry.Findings))
	if findingsJSON == "" {
		findingsJSON = "[]"
	}
	if !json.Valid([]byte(findingsJSON)) {
		return nil, fmt.Errorf("store: linux audit findings_json must be valid JSON")
	}
	rawJSON := strings.TrimSpace(entry.RawJSON)
	if rawJSON == "" && len(entry.Report) > 0 {
		rawJSON = string(entry.Report)
	}
	if rawJSON != "" && !json.Valid([]byte(rawJSON)) {
		return nil, fmt.Errorf("store: linux audit raw_json must be valid JSON")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO linux_priv_audit_history
		 (id, site_id, action, summary_json, findings_json, raw_json, duration_ms, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.Action, summaryJSON, findingsJSON, rawJSON, entry.DurationMS, entry.CreatedAt,
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM linux_priv_audit_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM linux_priv_audit_history
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	entry.Summary = json.RawMessage(summaryJSON)
	entry.Findings = json.RawMessage(findingsJSON)
	entry.RawJSON = rawJSON
	if rawJSON != "" {
		entry.Report = json.RawMessage(rawJSON)
	}
	return &entry, nil
}

func (s *Store) ListLinuxPrivAuditHistory(ctx context.Context, siteID string, limit int) ([]LinuxPrivAuditHistoryEntry, error) {
	if limit <= 0 || limit > MaxLinuxAuditHistoryLimit {
		limit = DefaultLinuxAuditHistoryLimit
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, site_id, action, summary_json, findings_json, raw_json, duration_ms, created_at
		 FROM linux_priv_audit_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		strings.TrimSpace(siteID), limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []LinuxPrivAuditHistoryEntry{}
	for rows.Next() {
		var item LinuxPrivAuditHistoryEntry
		var summaryStr, findingsStr, rawStr string
		if err := rows.Scan(
			&item.ID,
			&item.SiteID,
			&item.Action,
			&summaryStr,
			&findingsStr,
			&rawStr,
			&item.DurationMS,
			&item.CreatedAt,
		); err != nil {
			return nil, err
		}
		item.CreatedAt = normalizeSQLiteTimestamp(item.CreatedAt)
		if strings.TrimSpace(summaryStr) != "" {
			item.Summary = json.RawMessage(summaryStr)
		}
		if strings.TrimSpace(findingsStr) != "" {
			item.Findings = json.RawMessage(findingsStr)
		}
		if strings.TrimSpace(rawStr) != "" {
			item.RawJSON = rawStr
			item.Report = json.RawMessage(rawStr)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetLinuxPrivAuditHistory(ctx context.Context, siteID, entryID string) (*LinuxPrivAuditHistoryEntry, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, site_id, action, summary_json, findings_json, raw_json, duration_ms, created_at
		 FROM linux_priv_audit_history
		 WHERE site_id = ? AND id = ?`,
		strings.TrimSpace(siteID), strings.TrimSpace(entryID),
	)
	var item LinuxPrivAuditHistoryEntry
	var summaryStr, findingsStr, rawStr string
	err := row.Scan(
		&item.ID,
		&item.SiteID,
		&item.Action,
		&summaryStr,
		&findingsStr,
		&rawStr,
		&item.DurationMS,
		&item.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	item.CreatedAt = normalizeSQLiteTimestamp(item.CreatedAt)
	if strings.TrimSpace(summaryStr) != "" {
		item.Summary = json.RawMessage(summaryStr)
	}
	if strings.TrimSpace(findingsStr) != "" {
		item.Findings = json.RawMessage(findingsStr)
	}
	if strings.TrimSpace(rawStr) != "" {
		item.RawJSON = rawStr
		item.Report = json.RawMessage(rawStr)
	}
	return &item, nil
}

func (s *Store) DeleteLinuxPrivAuditHistory(ctx context.Context, siteID, entryID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM linux_priv_audit_history WHERE site_id = ? AND id = ?`,
		strings.TrimSpace(siteID), strings.TrimSpace(entryID),
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
