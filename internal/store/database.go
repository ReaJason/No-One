package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"noone/internal/sqlitedb"
)

const (
	DefaultDatabaseHistoryLimit = 200
	MaxDatabaseHistoryLimit     = 500
	MaxDatabasePreviewBytes     = 256 * 1024
)

type DatabaseConnectionRecord struct {
	ID         string `json:"id"`
	SiteID     string `json:"site_id"`
	Name       string `json:"name"`
	Engine     string `json:"engine"`
	ConfigJSON string `json:"config_json"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type DatabaseSavedQuery struct {
	ID           string `json:"id"`
	SiteID       string `json:"site_id"`
	ConnectionID string `json:"connection_id,omitempty"`
	Name         string `json:"name"`
	SQLText      string `json:"sql_text"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type DatabaseQueryHistoryEntry struct {
	ID                string          `json:"id"`
	SiteID            string          `json:"site_id"`
	ConnectionID      string          `json:"connection_id,omitempty"`
	ConnectionName    string          `json:"connection_name,omitempty"`
	Engine            string          `json:"engine,omitempty"`
	SQLText           string          `json:"sql_text"`
	Kind              string          `json:"kind"`
	Status            string          `json:"status"`
	ErrorCode         string          `json:"error_code,omitempty"`
	ErrorMessage      string          `json:"error_message,omitempty"`
	SQLState          string          `json:"sql_state,omitempty"`
	VendorCode        string          `json:"vendor_code,omitempty"`
	ElapsedMS         int64           `json:"elapsed_ms"`
	RowCount          int             `json:"row_count"`
	AffectedRows      int64           `json:"affected_rows"`
	Truncated         bool            `json:"truncated,omitempty"`
	ResultPreviewJSON json.RawMessage `json:"result_preview,omitempty"`
	ExecutedAt        string          `json:"executed_at"`
}

type DatabaseQueryHistoryFilter struct {
	ConnectionID string
	Status       string
	Limit        int
	Offset       int
}

type DatabaseExportJobRecord struct {
	ID             string          `json:"id"`
	SiteID         string          `json:"site_id"`
	ConnectionID   string          `json:"connection_id,omitempty"`
	ConnectionName string          `json:"connection_name,omitempty"`
	Engine         string          `json:"engine,omitempty"`
	Format         string          `json:"format"`
	SourceSQL      string          `json:"source_sql,omitempty"`
	TableRefJSON   json.RawMessage `json:"table_ref,omitempty"`
	OptionsJSON    json.RawMessage `json:"options,omitempty"`
	Status         string          `json:"status"`
	RowsWritten    int64           `json:"rows_written"`
	BytesWritten   int64           `json:"bytes_written"`
	TruncatedCells int64           `json:"truncated_cells"`
	ArtifactPath   string          `json:"artifact_path,omitempty"`
	ErrorCode      string          `json:"error_code,omitempty"`
	ErrorMessage   string          `json:"error_message,omitempty"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	FinishedAt     *string         `json:"finished_at,omitempty"`
}

func nullableForeignID(id string) sql.NullString {
	trimmed := strings.TrimSpace(id)
	return sql.NullString{String: trimmed, Valid: trimmed != ""}
}

func (s *Store) migrateDatabaseTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS database_connections (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			engine TEXT NOT NULL,
			config_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(site_id, name)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_database_connections_site_updated
			ON database_connections(site_id, updated_at DESC, id ASC);`,
		`CREATE TABLE IF NOT EXISTS database_saved_queries (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			connection_id TEXT REFERENCES database_connections(id) ON DELETE SET NULL,
			name TEXT NOT NULL,
			sql_text TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(site_id, name)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_database_saved_queries_site_updated
			ON database_saved_queries(site_id, updated_at DESC, id ASC);`,
		`CREATE TABLE IF NOT EXISTS database_query_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			connection_id TEXT REFERENCES database_connections(id) ON DELETE SET NULL,
			connection_name TEXT NOT NULL DEFAULT '',
			engine TEXT NOT NULL DEFAULT '',
			sql_text TEXT NOT NULL,
			kind TEXT NOT NULL DEFAULT 'query',
			status TEXT NOT NULL DEFAULT 'succeeded',
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			sql_state TEXT NOT NULL DEFAULT '',
			vendor_code TEXT NOT NULL DEFAULT '',
			elapsed_ms INTEGER NOT NULL DEFAULT 0,
			row_count INTEGER NOT NULL DEFAULT 0,
			affected_rows INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			result_preview_json TEXT NOT NULL DEFAULT '',
			executed_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_database_query_history_site_executed
			ON database_query_history(site_id, executed_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS database_export_jobs (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			connection_id TEXT REFERENCES database_connections(id) ON DELETE SET NULL,
			connection_name TEXT NOT NULL DEFAULT '',
			engine TEXT NOT NULL DEFAULT '',
			format TEXT NOT NULL,
			source_sql TEXT NOT NULL DEFAULT '',
			table_ref_json TEXT NOT NULL DEFAULT '',
			options_json TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL CHECK(status IN ('queued','running','succeeded','failed','cancelled')),
			rows_written INTEGER NOT NULL DEFAULT 0,
			bytes_written INTEGER NOT NULL DEFAULT 0,
			truncated_cells INTEGER NOT NULL DEFAULT 0,
			artifact_path TEXT NOT NULL DEFAULT '',
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			finished_at TEXT
		);`,
		`CREATE INDEX IF NOT EXISTS idx_database_export_jobs_site_created
			ON database_export_jobs(site_id, created_at DESC, id DESC);`,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin database tables migration: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate database tables failed on %q: %w", stmt[:min(48, len(stmt))], err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit database tables migration: %w", err)
	}
	return nil
}

// ==================== Database Connections ====================

func (s *Store) CreateDatabaseConnection(ctx context.Context, rec DatabaseConnectionRecord) (*DatabaseConnectionRecord, error) {
	if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.SiteID) == "" {
		return nil, fmt.Errorf("database connection id and site_id are required")
	}
	rec.Name = strings.TrimSpace(rec.Name)
	rec.Engine = strings.TrimSpace(rec.Engine)
	if rec.Name == "" || rec.Engine == "" {
		return nil, fmt.Errorf("database connection name and engine are required")
	}
	if !json.Valid([]byte(rec.ConfigJSON)) {
		return nil, fmt.Errorf("database connection config_json must be valid JSON")
	}
	now := normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	} else {
		rec.CreatedAt = normalizeSQLiteTimestamp(rec.CreatedAt)
	}
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = now
	} else {
		rec.UpdatedAt = normalizeSQLiteTimestamp(rec.UpdatedAt)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO database_connections (id, site_id, name, engine, config_json, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.SiteID, rec.Name, rec.Engine, rec.ConfigJSON, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return nil, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return nil, err
	}
	return &rec, nil
}

func (s *Store) GetDatabaseConnection(ctx context.Context, siteID, connID string) (*DatabaseConnectionRecord, error) {
	var rec DatabaseConnectionRecord
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, name, engine, config_json, created_at, updated_at
		 FROM database_connections
		 WHERE site_id = ? AND id = ?`,
		siteID, connID,
	).Scan(&rec.ID, &rec.SiteID, &rec.Name, &rec.Engine, &rec.ConfigJSON, &rec.CreatedAt, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Store) ListDatabaseConnections(ctx context.Context, siteID string) ([]DatabaseConnectionRecord, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, name, engine, config_json, created_at, updated_at
		 FROM database_connections
		 WHERE site_id = ?
		 ORDER BY name ASC, created_at ASC, id ASC`,
		siteID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DatabaseConnectionRecord{}
	for rows.Next() {
		var rec DatabaseConnectionRecord
		if err := rows.Scan(&rec.ID, &rec.SiteID, &rec.Name, &rec.Engine, &rec.ConfigJSON, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDatabaseConnection(ctx context.Context, rec DatabaseConnectionRecord) (*DatabaseConnectionRecord, error) {
	rec.Name = strings.TrimSpace(rec.Name)
	rec.Engine = strings.TrimSpace(rec.Engine)
	if rec.Name == "" || rec.Engine == "" {
		return nil, fmt.Errorf("database connection name and engine are required")
	}
	if !json.Valid([]byte(rec.ConfigJSON)) {
		return nil, fmt.Errorf("database connection config_json must be valid JSON")
	}
	rec.UpdatedAt = normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	res, err := s.db.ExecContext(ctx,
		`UPDATE database_connections
		 SET name = ?, engine = ?, config_json = ?, updated_at = ?
		 WHERE site_id = ? AND id = ?`,
		rec.Name, rec.Engine, rec.ConfigJSON, rec.UpdatedAt, rec.SiteID, rec.ID,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return nil, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.GetDatabaseConnection(ctx, rec.SiteID, rec.ID)
}

func (s *Store) DeleteDatabaseConnection(ctx context.Context, siteID, connID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM database_connections WHERE site_id = ? AND id = ?`,
		siteID, connID,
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

// ==================== Saved Queries ====================

func (s *Store) CreateDatabaseSavedQuery(ctx context.Context, q DatabaseSavedQuery) (*DatabaseSavedQuery, error) {
	if strings.TrimSpace(q.ID) == "" || strings.TrimSpace(q.SiteID) == "" {
		return nil, fmt.Errorf("saved query id and site_id are required")
	}
	q.Name = strings.TrimSpace(q.Name)
	if q.Name == "" {
		return nil, fmt.Errorf("saved query name is required")
	}
	now := normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	if strings.TrimSpace(q.CreatedAt) == "" {
		q.CreatedAt = now
	} else {
		q.CreatedAt = normalizeSQLiteTimestamp(q.CreatedAt)
	}
	if strings.TrimSpace(q.UpdatedAt) == "" {
		q.UpdatedAt = now
	} else {
		q.UpdatedAt = normalizeSQLiteTimestamp(q.UpdatedAt)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO database_saved_queries (id, site_id, connection_id, name, sql_text, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		q.ID, q.SiteID, nullableForeignID(q.ConnectionID), q.Name, q.SQLText, q.CreatedAt, q.UpdatedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return nil, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return nil, err
	}
	return &q, nil
}

func (s *Store) GetDatabaseSavedQuery(ctx context.Context, siteID, queryID string) (*DatabaseSavedQuery, error) {
	var (
		q      DatabaseSavedQuery
		connID sql.NullString
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, connection_id, name, sql_text, created_at, updated_at
		 FROM database_saved_queries
		 WHERE site_id = ? AND id = ?`,
		siteID, queryID,
	).Scan(&q.ID, &q.SiteID, &connID, &q.Name, &q.SQLText, &q.CreatedAt, &q.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	q.ConnectionID = connID.String
	return &q, nil
}

func (s *Store) ListDatabaseSavedQueries(ctx context.Context, siteID string) ([]DatabaseSavedQuery, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, connection_id, name, sql_text, created_at, updated_at
		 FROM database_saved_queries
		 WHERE site_id = ?
		 ORDER BY name ASC, updated_at DESC, id ASC`,
		siteID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DatabaseSavedQuery{}
	for rows.Next() {
		var (
			q      DatabaseSavedQuery
			connID sql.NullString
		)
		if err := rows.Scan(&q.ID, &q.SiteID, &connID, &q.Name, &q.SQLText, &q.CreatedAt, &q.UpdatedAt); err != nil {
			return nil, err
		}
		q.ConnectionID = connID.String
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDatabaseSavedQuery(ctx context.Context, q DatabaseSavedQuery) (*DatabaseSavedQuery, error) {
	q.Name = strings.TrimSpace(q.Name)
	if q.Name == "" {
		return nil, fmt.Errorf("saved query name is required")
	}
	q.UpdatedAt = normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	res, err := s.db.ExecContext(ctx,
		`UPDATE database_saved_queries
		 SET connection_id = ?, name = ?, sql_text = ?, updated_at = ?
		 WHERE site_id = ? AND id = ?`,
		nullableForeignID(q.ConnectionID), q.Name, q.SQLText, q.UpdatedAt, q.SiteID, q.ID,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return nil, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.GetDatabaseSavedQuery(ctx, q.SiteID, q.ID)
}

func (s *Store) DeleteDatabaseSavedQuery(ctx context.Context, siteID, queryID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM database_saved_queries WHERE site_id = ? AND id = ?`,
		siteID, queryID,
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

// ==================== Query History ====================

func (s *Store) AppendDatabaseQueryHistory(ctx context.Context, entry DatabaseQueryHistoryEntry, maxPerSite int) (*DatabaseQueryHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("database query history id and site_id are required")
	}
	if len(entry.ResultPreviewJSON) > MaxDatabasePreviewBytes {
		return nil, fmt.Errorf("database query history preview exceeds %d bytes", MaxDatabasePreviewBytes)
	}
	if len(entry.ResultPreviewJSON) > 0 && !json.Valid(entry.ResultPreviewJSON) {
		return nil, fmt.Errorf("database query history preview must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxDatabaseHistoryLimit {
		maxPerSite = DefaultDatabaseHistoryLimit
	}
	if strings.TrimSpace(entry.Kind) == "" {
		entry.Kind = "query"
	}
	if strings.TrimSpace(entry.Status) == "" {
		entry.Status = "succeeded"
	}
	if strings.TrimSpace(entry.ExecutedAt) == "" {
		entry.ExecutedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.ExecutedAt = normalizeSQLiteTimestamp(entry.ExecutedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO database_query_history
		 (id, site_id, connection_id, connection_name, engine, sql_text, kind, status,
		  error_code, error_message, sql_state, vendor_code, elapsed_ms, row_count,
		  affected_rows, truncated, result_preview_json, executed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, nullableForeignID(entry.ConnectionID), entry.ConnectionName,
		entry.Engine, entry.SQLText, entry.Kind, entry.Status, entry.ErrorCode,
		entry.ErrorMessage, entry.SQLState, entry.VendorCode, entry.ElapsedMS,
		entry.RowCount, entry.AffectedRows, boolToInt(entry.Truncated),
		string(entry.ResultPreviewJSON), entry.ExecutedAt,
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM database_query_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM database_query_history
		       WHERE site_id = ?
		       ORDER BY executed_at DESC, id DESC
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

func (s *Store) ListDatabaseQueryHistory(ctx context.Context, siteID string, filter DatabaseQueryHistoryFilter) ([]DatabaseQueryHistoryEntry, error) {
	limit := filter.Limit
	if limit <= 0 || limit > MaxDatabaseHistoryLimit {
		limit = DefaultDatabaseHistoryLimit
	}
	offset := max(filter.Offset, 0)

	var (
		clauses = []string{"site_id = ?"}
		args    = []any{siteID}
	)
	if cid := strings.TrimSpace(filter.ConnectionID); cid != "" {
		clauses = append(clauses, "connection_id = ?")
		args = append(args, cid)
	}
	if st := strings.TrimSpace(filter.Status); st != "" {
		clauses = append(clauses, "status = ?")
		args = append(args, st)
	}
	args = append(args, limit, offset)

	query := `SELECT id, site_id, connection_id, connection_name, engine, sql_text, kind, status,
	                 error_code, error_message, sql_state, vendor_code, elapsed_ms, row_count,
	                 affected_rows, truncated, result_preview_json, executed_at
	          FROM database_query_history
	          WHERE ` + strings.Join(clauses, " AND ") + `
	          ORDER BY executed_at DESC, id DESC
	          LIMIT ? OFFSET ?`

	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DatabaseQueryHistoryEntry{}
	for rows.Next() {
		var (
			item        DatabaseQueryHistoryEntry
			connID      sql.NullString
			truncInt    int
			previewJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &connID, &item.ConnectionName, &item.Engine,
			&item.SQLText, &item.Kind, &item.Status, &item.ErrorCode, &item.ErrorMessage,
			&item.SQLState, &item.VendorCode, &item.ElapsedMS, &item.RowCount,
			&item.AffectedRows, &truncInt, &previewJSON, &item.ExecutedAt,
		); err != nil {
			return nil, err
		}
		item.ConnectionID = connID.String
		item.Truncated = truncInt != 0
		if previewJSON != "" {
			if !json.Valid([]byte(previewJSON)) {
				return nil, fmt.Errorf("invalid database_query_history result_preview_json for %s", item.ID)
			}
			item.ResultPreviewJSON = json.RawMessage(previewJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) DeleteDatabaseQueryHistoryEntry(ctx context.Context, siteID, entryID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM database_query_history WHERE site_id = ? AND id = ?`,
		siteID, entryID,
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

func (s *Store) ClearDatabaseQueryHistory(ctx context.Context, siteID string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM database_query_history WHERE site_id = ?`,
		siteID,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ==================== Export Jobs ====================

func (s *Store) CreateDatabaseExportJob(ctx context.Context, job DatabaseExportJobRecord) (*DatabaseExportJobRecord, error) {
	if strings.TrimSpace(job.ID) == "" || strings.TrimSpace(job.SiteID) == "" {
		return nil, fmt.Errorf("database export job id and site_id are required")
	}
	if strings.TrimSpace(job.Format) == "" {
		return nil, fmt.Errorf("database export job format is required")
	}
	if strings.TrimSpace(job.Status) == "" {
		job.Status = "queued"
	}
	if len(job.TableRefJSON) > 0 && !json.Valid(job.TableRefJSON) {
		return nil, fmt.Errorf("database export job table_ref_json must be valid JSON")
	}
	if len(job.OptionsJSON) > 0 && !json.Valid(job.OptionsJSON) {
		return nil, fmt.Errorf("database export job options_json must be valid JSON")
	}
	now := normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	if strings.TrimSpace(job.CreatedAt) == "" {
		job.CreatedAt = now
	} else {
		job.CreatedAt = normalizeSQLiteTimestamp(job.CreatedAt)
	}
	if strings.TrimSpace(job.UpdatedAt) == "" {
		job.UpdatedAt = now
	} else {
		job.UpdatedAt = normalizeSQLiteTimestamp(job.UpdatedAt)
	}
	var fin sql.NullString
	if job.FinishedAt != nil && strings.TrimSpace(*job.FinishedAt) != "" {
		norm := normalizeSQLiteTimestamp(*job.FinishedAt)
		job.FinishedAt = &norm
		fin = sql.NullString{String: norm, Valid: true}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO database_export_jobs
		 (id, site_id, connection_id, connection_name, engine, format, source_sql,
		  table_ref_json, options_json, status, rows_written, bytes_written,
		  truncated_cells, artifact_path, error_code, error_message, created_at, updated_at, finished_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.SiteID, nullableForeignID(job.ConnectionID), job.ConnectionName,
		job.Engine, job.Format, job.SourceSQL, string(job.TableRefJSON), string(job.OptionsJSON),
		job.Status, job.RowsWritten, job.BytesWritten, job.TruncatedCells,
		job.ArtifactPath, job.ErrorCode, job.ErrorMessage, job.CreatedAt, job.UpdatedAt, fin,
	)
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func scanDatabaseExportJob(scan func(dest ...any) error) (*DatabaseExportJobRecord, error) {
	var (
		job       DatabaseExportJobRecord
		connID    sql.NullString
		tableJSON string
		optsJSON  string
		fin       sql.NullString
	)
	if err := scan(
		&job.ID, &job.SiteID, &connID, &job.ConnectionName, &job.Engine,
		&job.Format, &job.SourceSQL, &tableJSON, &optsJSON, &job.Status,
		&job.RowsWritten, &job.BytesWritten, &job.TruncatedCells,
		&job.ArtifactPath, &job.ErrorCode, &job.ErrorMessage,
		&job.CreatedAt, &job.UpdatedAt, &fin,
	); err != nil {
		return nil, err
	}
	job.ConnectionID = connID.String
	if tableJSON != "" {
		job.TableRefJSON = json.RawMessage(tableJSON)
	}
	if optsJSON != "" {
		job.OptionsJSON = json.RawMessage(optsJSON)
	}
	if fin.Valid {
		v := fin.String
		job.FinishedAt = &v
	}
	return &job, nil
}

func (s *Store) GetDatabaseExportJob(ctx context.Context, siteID, jobID string) (*DatabaseExportJobRecord, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, connection_id, connection_name, engine, format, source_sql,
		        table_ref_json, options_json, status, rows_written, bytes_written,
		        truncated_cells, artifact_path, error_code, error_message, created_at, updated_at, finished_at
		 FROM database_export_jobs
		 WHERE site_id = ? AND id = ?`,
		siteID, jobID,
	)
	job, err := scanDatabaseExportJob(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

func (s *Store) ListDatabaseExportJobs(ctx context.Context, siteID string, limit int) ([]DatabaseExportJobRecord, error) {
	if limit <= 0 || limit > MaxDatabaseHistoryLimit {
		limit = DefaultDatabaseHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, connection_id, connection_name, engine, format, source_sql,
		        table_ref_json, options_json, status, rows_written, bytes_written,
		        truncated_cells, artifact_path, error_code, error_message, created_at, updated_at, finished_at
		 FROM database_export_jobs
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DatabaseExportJobRecord{}
	for rows.Next() {
		job, err := scanDatabaseExportJob(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *job)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDatabaseExportJob(ctx context.Context, job DatabaseExportJobRecord) error {
	job.UpdatedAt = normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	var fin sql.NullString
	if job.FinishedAt != nil && strings.TrimSpace(*job.FinishedAt) != "" {
		fin = sql.NullString{String: normalizeSQLiteTimestamp(*job.FinishedAt), Valid: true}
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE database_export_jobs
		 SET status = ?, rows_written = ?, bytes_written = ?, truncated_cells = ?,
		     artifact_path = ?, error_code = ?, error_message = ?, updated_at = ?, finished_at = ?
		 WHERE site_id = ? AND id = ?`,
		job.Status, job.RowsWritten, job.BytesWritten, job.TruncatedCells,
		job.ArtifactPath, job.ErrorCode, job.ErrorMessage, job.UpdatedAt, fin,
		job.SiteID, job.ID,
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

func (s *Store) DeleteDatabaseExportJob(ctx context.Context, siteID, jobID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM database_export_jobs WHERE site_id = ? AND id = ?`,
		siteID, jobID,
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

func (s *Store) RecoverInterruptedDatabaseExportJobs(ctx context.Context) (int64, error) {
	now := normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))
	res, err := s.db.ExecContext(ctx,
		`UPDATE database_export_jobs
		 SET status = 'failed',
		     error_code = 'interrupted',
		     error_message = 'export interrupted by process restart',
		     updated_at = ?,
		     finished_at = COALESCE(finished_at, ?)
		 WHERE status IN ('queued', 'running')`,
		now, now,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
