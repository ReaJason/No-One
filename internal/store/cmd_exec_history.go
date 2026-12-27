package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultCmdExecHistoryLimit = 200
	MaxCmdExecHistoryLimit     = 500
)

type CmdExecHistoryEntry struct {
	ID           string          `json:"id"`
	SiteID       string          `json:"site_id"`
	CreatedAt    string          `json:"created_at"`
	Cmd          string          `json:"cmd"`
	CwdBefore    string          `json:"cwd_before"`
	CwdAfter     string          `json:"cwd_after,omitempty"`
	Shell        string          `json:"shell,omitempty"`
	Encoding     string          `json:"encoding,omitempty"`
	ExitCode     *int            `json:"exit_code,omitempty"`
	Stdout       string          `json:"stdout,omitempty"`
	Stderr       string          `json:"stderr,omitempty"`
	Backend      string          `json:"backend,omitempty"`
	DurationMS   *int64          `json:"duration_ms,omitempty"`
	Truncated    bool            `json:"truncated,omitempty"`
	TimedOut     bool            `json:"timed_out,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
	Privilege    json.RawMessage `json:"privilege,omitempty"`
}

// ListCmdExecHistory returns up to limit most recent command executions for siteID
// ordered chronologically (oldest first, newest last) for terminal transcript rendering.
func (s *Store) ListCmdExecHistory(ctx context.Context, siteID string, limit int) ([]CmdExecHistoryEntry, error) {
	if limit <= 0 || limit > MaxCmdExecHistoryLimit {
		limit = DefaultCmdExecHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, cmd, cwd_before, cwd_after, shell, encoding,
		        exit_code, stdout, stderr, backend, duration_ms, truncated, timed_out, error_message, privilege_json
		 FROM (
		     SELECT id, site_id, created_at, cmd, cwd_before, cwd_after, shell, encoding,
		            exit_code, stdout, stderr, backend, duration_ms, truncated, timed_out, error_message, privilege_json
		     FROM cmd_exec_history
		     WHERE site_id = ?
		     ORDER BY created_at DESC, id DESC
		     LIMIT ?
		 )
		 ORDER BY created_at ASC, id ASC`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CmdExecHistoryEntry{}
	for rows.Next() {
		var (
			item       CmdExecHistoryEntry
			exitCode   sql.NullInt64
			durationMS sql.NullInt64
			truncated  int
			timedOut   int
			privilege  string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Cmd, &item.CwdBefore, &item.CwdAfter,
			&item.Shell, &item.Encoding, &exitCode, &item.Stdout, &item.Stderr, &item.Backend,
			&durationMS, &truncated, &timedOut, &item.ErrorMessage, &privilege,
		); err != nil {
			return nil, err
		}
		if exitCode.Valid {
			v := int(exitCode.Int64)
			item.ExitCode = &v
		}
		if durationMS.Valid {
			v := durationMS.Int64
			item.DurationMS = &v
		}
		item.Truncated = truncated != 0
		item.TimedOut = timedOut != 0
		if trimmed := strings.TrimSpace(privilege); trimmed != "" && trimmed != "{}" {
			if !json.Valid([]byte(trimmed)) {
				return nil, fmt.Errorf("cmd exec history %s has invalid privilege_json", item.ID)
			}
			item.Privilege = json.RawMessage(trimmed)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) AppendCmdExecHistory(ctx context.Context, entry CmdExecHistoryEntry, maxPerSite int) (*CmdExecHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" {
		return nil, fmt.Errorf("cmd exec history entry id is required")
	}
	if strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("cmd exec history site_id is required")
	}
	if strings.TrimSpace(entry.Cmd) == "" {
		return nil, fmt.Errorf("cmd exec history cmd is required")
	}
	if maxPerSite <= 0 || maxPerSite > MaxCmdExecHistoryLimit {
		maxPerSite = DefaultCmdExecHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)

	privilegeJSON, err := normalizePrivilegeJSON(entry.Privilege)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var exitCodeVal any
	if entry.ExitCode != nil {
		exitCodeVal = *entry.ExitCode
	}
	var durVal any
	if entry.DurationMS != nil {
		durVal = *entry.DurationMS
	}
	truncVal := 0
	if entry.Truncated {
		truncVal = 1
	}
	timedOutVal := 0
	if entry.TimedOut {
		timedOutVal = 1
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO cmd_exec_history
		 (id, site_id, created_at, cmd, cwd_before, cwd_after, shell, encoding,
		  exit_code, stdout, stderr, backend, duration_ms, truncated, timed_out, error_message, privilege_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Cmd, entry.CwdBefore, entry.CwdAfter,
		entry.Shell, entry.Encoding, exitCodeVal, entry.Stdout, entry.Stderr, entry.Backend,
		durVal, truncVal, timedOutVal, entry.ErrorMessage, privilegeJSON,
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM cmd_exec_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM cmd_exec_history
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
	return &entry, nil
}

func normalizePrivilegeJSON(raw json.RawMessage) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "{}", nil
	}
	if !json.Valid([]byte(trimmed)) {
		return "", fmt.Errorf("cmd exec history privilege_json is invalid JSON")
	}
	return trimmed, nil
}
