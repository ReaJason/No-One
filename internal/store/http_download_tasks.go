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
	DefaultHTTPDownloadTaskLimit = 200
	DefaultHTTPDownloadListLimit = 200
	MaxHTTPDownloadListLimit     = 500
)

type HTTPDownloadTaskRecord struct {
	ID        string          `json:"id"`
	SiteID    string          `json:"site_id"`
	Status    string          `json:"status"`
	DestPath  string          `json:"dest_path"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	Task      json.RawMessage `json:"task"`
}

type HTTPDownloadTaskSummary struct {
	Total       int `json:"total"`
	Active      int `json:"active"`
	Queued      int `json:"queued"`
	Running     int `json:"running"`
	Completed   int `json:"completed"`
	Failed      int `json:"failed"`
	Canceled    int `json:"canceled"`
	Canceling   int `json:"canceling"`
	Interrupted int `json:"interrupted"`
}

func (s *Store) migrateHTTPDownloadTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS site_http_download_tasks (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			status TEXT NOT NULL,
			dest_path TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			task_json TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_http_download_tasks_site_status_created
			ON site_http_download_tasks(site_id, status, created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_site_http_download_tasks_site_created
			ON site_http_download_tasks(site_id, created_at DESC, id DESC);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate http download tables failed on %q: %w", stmt[:min(48, len(stmt))], err)
		}
	}
	return nil
}

func (s *Store) UpsertHTTPDownloadTask(ctx context.Context, rec HTTPDownloadTaskRecord, maxTerminalPerSite int) error {
	rec.ID = strings.TrimSpace(rec.ID)
	rec.SiteID = strings.TrimSpace(rec.SiteID)
	rec.Status = strings.TrimSpace(rec.Status)
	if rec.ID == "" || rec.SiteID == "" || rec.Status == "" {
		return fmt.Errorf("http download task id, site_id and status are required")
	}
	if !json.Valid(rec.Task) {
		return fmt.Errorf("http download task must be valid JSON")
	}
	if maxTerminalPerSite <= 0 {
		maxTerminalPerSite = DefaultHTTPDownloadTaskLimit
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = now
	}
	rec.CreatedAt = normalizeSQLiteTimestamp(rec.CreatedAt)
	rec.UpdatedAt = normalizeSQLiteTimestamp(rec.UpdatedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_http_download_tasks (id, site_id, status, dest_path, created_at, updated_at, task_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		     status = excluded.status,
		     dest_path = excluded.dest_path,
		     updated_at = excluded.updated_at,
		     task_json = excluded.task_json`,
		rec.ID, rec.SiteID, rec.Status, rec.DestPath, rec.CreatedAt, rec.UpdatedAt, string(rec.Task),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_http_download_tasks
		 WHERE site_id = ?
		   AND status IN ('completed','failed','canceled')
		   AND id NOT IN (
		       SELECT id FROM site_http_download_tasks
		       WHERE site_id = ?
		         AND status IN ('completed','failed','canceled')
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		rec.SiteID, rec.SiteID, maxTerminalPerSite,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListAllHTTPDownloadTasks(ctx context.Context) ([]HTTPDownloadTaskRecord, error) {
	return s.queryHTTPDownloadTasks(ctx,
		`SELECT id, site_id, status, dest_path, created_at, updated_at, task_json
		 FROM site_http_download_tasks
		 ORDER BY created_at ASC, id ASC`)
}

func (s *Store) ListHTTPDownloadTasks(ctx context.Context, siteID, status string, limit, offset int) ([]HTTPDownloadTaskRecord, error) {
	return listHTTPDownloadTasksWith(ctx, s.reader(), siteID, status, limit, offset)
}

func (s *Store) ListAndSummarizeHTTPDownloadTasks(ctx context.Context, siteID, status string, limit, offset int) ([]HTTPDownloadTaskRecord, HTTPDownloadTaskSummary, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, HTTPDownloadTaskSummary{}, err
	}
	defer func() { _ = tx.Rollback() }()

	records, err := listHTTPDownloadTasksWith(ctx, tx, siteID, status, limit, offset)
	if err != nil {
		return nil, HTTPDownloadTaskSummary{}, err
	}
	summary, err := summarizeHTTPDownloadTasksWith(ctx, tx, siteID)
	if err != nil {
		return nil, HTTPDownloadTaskSummary{}, err
	}
	if err := tx.Commit(); err != nil {
		return nil, HTTPDownloadTaskSummary{}, err
	}
	return records, summary, nil
}

func listHTTPDownloadTasksWith(ctx context.Context, q httpDownloadTaskQuerier, siteID, status string, limit, offset int) ([]HTTPDownloadTaskRecord, error) {
	if limit <= 0 {
		limit = DefaultHTTPDownloadListLimit
	}
	if limit > MaxHTTPDownloadListLimit {
		limit = MaxHTTPDownloadListLimit
	}
	if offset < 0 {
		offset = 0
	}
	status = strings.TrimSpace(status)
	if status == "" {
		return queryHTTPDownloadTasksWith(ctx, q,
			`SELECT id, site_id, status, dest_path, created_at, updated_at, task_json
			 FROM site_http_download_tasks
			 WHERE site_id = ?
			 ORDER BY created_at DESC, id DESC
			 LIMIT ? OFFSET ?`,
			siteID, limit, offset)
	}
	return queryHTTPDownloadTasksWith(ctx, q,
		`SELECT id, site_id, status, dest_path, created_at, updated_at, task_json
		 FROM site_http_download_tasks
		 WHERE site_id = ? AND status = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ? OFFSET ?`,
		siteID, status, limit, offset)
}

func (s *Store) GetHTTPDownloadTask(ctx context.Context, siteID, taskID string) (*HTTPDownloadTaskRecord, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, status, dest_path, created_at, updated_at, task_json
		 FROM site_http_download_tasks
		 WHERE site_id = ? AND id = ?`,
		siteID, taskID,
	)
	rec, err := scanHTTPDownloadTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Store) SummarizeHTTPDownloadTasks(ctx context.Context, siteID string) (HTTPDownloadTaskSummary, error) {
	return summarizeHTTPDownloadTasksWith(ctx, s.reader(), siteID)
}

func summarizeHTTPDownloadTasksWith(ctx context.Context, q httpDownloadTaskQuerier, siteID string) (HTTPDownloadTaskSummary, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT status, task_json
		 FROM site_http_download_tasks
		 WHERE site_id = ?`,
		siteID,
	)
	if err != nil {
		return HTTPDownloadTaskSummary{}, err
	}
	defer rows.Close()
	var summary HTTPDownloadTaskSummary
	for rows.Next() {
		var status string
		var taskJSON string
		if err := rows.Scan(&status, &taskJSON); err != nil {
			return HTTPDownloadTaskSummary{}, err
		}
		summary.Total++
		switch status {
		case "queued":
			summary.Queued++
		case "running":
			summary.Running++
		case "completed":
			summary.Completed++
		case "failed":
			summary.Failed++
			var taskState struct {
				ErrorCode string `json:"error_code"`
			}
			if json.Unmarshal([]byte(taskJSON), &taskState) == nil && taskState.ErrorCode == "interrupted" {
				summary.Interrupted++
			}
		case "canceled":
			summary.Canceled++
		case "canceling":
			summary.Canceling++
		}
	}
	if err := rows.Err(); err != nil {
		return HTTPDownloadTaskSummary{}, err
	}
	summary.Active = summary.Queued + summary.Running + summary.Canceling
	return summary, nil
}

func (s *Store) DeleteHTTPDownloadTask(ctx context.Context, siteID, taskID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM site_http_download_tasks WHERE site_id = ? AND id = ?`,
		siteID, taskID,
	)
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

func (s *Store) ClearTerminalHTTPDownloadTasks(ctx context.Context, siteID string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM site_http_download_tasks
		 WHERE site_id = ? AND status IN ('completed','failed','canceled')`,
		siteID,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

type httpDownloadTaskScanner interface {
	Scan(dest ...any) error
}

func scanHTTPDownloadTask(scanner httpDownloadTaskScanner) (HTTPDownloadTaskRecord, error) {
	var rec HTTPDownloadTaskRecord
	var taskJSON string
	if err := scanner.Scan(&rec.ID, &rec.SiteID, &rec.Status, &rec.DestPath, &rec.CreatedAt, &rec.UpdatedAt, &taskJSON); err != nil {
		return HTTPDownloadTaskRecord{}, err
	}
	if !json.Valid([]byte(taskJSON)) {
		return HTTPDownloadTaskRecord{}, fmt.Errorf("invalid site_http_download_tasks task_json for %s", rec.ID)
	}
	rec.Task = json.RawMessage(taskJSON)
	return rec, nil
}

type httpDownloadTaskQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) queryHTTPDownloadTasks(ctx context.Context, query string, args ...any) ([]HTTPDownloadTaskRecord, error) {
	return queryHTTPDownloadTasksWith(ctx, s.reader(), query, args...)
}

func queryHTTPDownloadTasksWith(ctx context.Context, q httpDownloadTaskQuerier, query string, args ...any) ([]HTTPDownloadTaskRecord, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HTTPDownloadTaskRecord{}
	for rows.Next() {
		rec, err := scanHTTPDownloadTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
