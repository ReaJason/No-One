package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"noone/internal/sqlitedb"
)

func (s *Store) StartCollectionRun(ctx context.Context, run CollectionRun) (*CollectionRun, bool, error) {
	// Check idempotency key first if provided
	if run.IdempotencyKey != "" {
		existing, err := s.GetRunByIdempotencyKey(ctx, run.ClientID, run.IdempotencyKey)
		if err == nil {
			if existing.SiteID != run.SiteID || (run.ParamsHash != "" && existing.ParamsHash != "" && existing.ParamsHash != run.ParamsHash) {
				return nil, false, ErrIdempotencyClash
			}
			return existing, true, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, false, err
		}
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO collection_runs (id, site_id, client_id, idempotency_key, params_hash, status, started_at, error_code, error_detail)
		 VALUES (?, ?, ?, ?, ?, 'running', ?, '', '')`,
		run.ID, run.SiteID, run.ClientID, run.IdempotencyKey, run.ParamsHash, run.StartedAt,
	)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			if run.IdempotencyKey != "" {
				if existing, gerr := s.GetRunByIdempotencyKey(ctx, run.ClientID, run.IdempotencyKey); gerr == nil {
					if existing.SiteID != run.SiteID || (run.ParamsHash != "" && existing.ParamsHash != "" && existing.ParamsHash != run.ParamsHash) {
						return nil, false, ErrIdempotencyClash
					}
					return existing, true, nil
				}
			}
			if _, gerr := s.GetRunningRunForSite(ctx, run.SiteID); gerr == nil {
				return nil, false, ErrAlreadyRunning
			}
		}
		return nil, false, err
	}
	run.Status = "running"
	return &run, false, nil
}

func (s *Store) GetRunByIdempotencyKey(ctx context.Context, clientID, key string) (*CollectionRun, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, client_id, idempotency_key, params_hash, status, started_at, finished_at, error_code, error_detail
		 FROM collection_runs WHERE client_id = ? AND idempotency_key = ?`, clientID, key)
	return scanRun(row)
}

func (s *Store) GetRunningRunForSite(ctx context.Context, siteID string) (*CollectionRun, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, client_id, idempotency_key, params_hash, status, started_at, finished_at, error_code, error_detail
		 FROM collection_runs WHERE site_id = ? AND status = 'running'`, siteID)
	return scanRun(row)
}

func (s *Store) GetRun(ctx context.Context, id string) (*CollectionRun, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, client_id, idempotency_key, params_hash, status, started_at, finished_at, error_code, error_detail
		 FROM collection_runs WHERE id = ?`, id)
	return scanRun(row)
}

func (s *Store) ListRuns(ctx context.Context, siteID string, limit int) ([]CollectionRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, client_id, idempotency_key, params_hash, status, started_at, finished_at, error_code, error_detail
		 FROM collection_runs WHERE site_id = ? ORDER BY started_at DESC, id DESC LIMIT ?`, siteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionRun{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func scanRun(sc rowScanner) (*CollectionRun, error) {
	var r CollectionRun
	var finished sql.NullString
	err := sc.Scan(&r.ID, &r.SiteID, &r.ClientID, &r.IdempotencyKey, &r.ParamsHash, &r.Status, &r.StartedAt, &finished, &r.ErrorCode, &r.ErrorDetail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if finished.Valid {
		v := finished.String
		r.FinishedAt = &v
	}
	return &r, nil
}

// CompleteCollectionRun atomically marks a run succeeded, inserts the snapshot, updates the site's
// materialized snapshot summary, updates site last_connected_at, and writes activity_log.
func (s *Store) CompleteCollectionRun(ctx context.Context, snap Snapshot, act ActivityEntry) error {
	hostOS, runtimeInfo, err := extractSnapshotSummaryFromBody(snap.BodyJSON)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`UPDATE collection_runs SET status = 'succeeded', finished_at = ?, error_code = '', error_detail = '' WHERE id = ?`,
		snap.ReceivedAt, snap.RunID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO snapshots (run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		snap.RunID, snap.SiteID, snap.ObservedAt, snap.ReceivedAt, snap.SchemaVersion, snap.CollectorVersion, snap.Runtime, snap.SummaryText, snap.BodyJSON,
	); err != nil {
		return err
	}
	if err := upsertSiteSnapshotSummaryTx(ctx, tx, snap, hostOS, runtimeInfo); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sites SET last_connected_at = ?, last_error = '' WHERE id = ?`,
		snap.ReceivedAt, snap.SiteID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		act.ID, act.CreatedAt, act.ActorType, act.ClientID, act.RequestID, act.Action, act.TargetSiteID, act.TargetPath, act.Decision, act.ResultCode, marshalActivityDetails(act.Details),
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FailCollectionRun(ctx context.Context, runID, siteID, errCode, errDetail string, act ActivityEntry) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx,
		`UPDATE collection_runs SET status = 'failed', finished_at = ?, error_code = ?, error_detail = ? WHERE id = ?`,
		now, errCode, errDetail, runID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sites SET last_error = ? WHERE id = ?`,
		errCode, siteID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		act.ID, act.CreatedAt, act.ActorType, act.ClientID, act.RequestID, act.Action, act.TargetSiteID, act.TargetPath, act.Decision, act.ResultCode, marshalActivityDetails(act.Details),
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetSnapshot(ctx context.Context, runID string) (*Snapshot, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json
		 FROM snapshots WHERE run_id = ?`, runID)
	return scanSnapshot(row)
}

func (s *Store) GetLatestSnapshot(ctx context.Context, siteID string) (*Snapshot, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json
		 FROM snapshots WHERE site_id = ? ORDER BY received_at DESC, run_id DESC LIMIT 1`, siteID)
	return scanSnapshot(row)
}

// ListSnapshotMetas returns snapshot metadata and summary_text without loading body_json.
func (s *Store) ListSnapshotMetas(ctx context.Context, siteID string, limit int) ([]Snapshot, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text
		 FROM snapshots WHERE site_id = ? ORDER BY received_at DESC, run_id DESC LIMIT ?`, siteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		var sn Snapshot
		if err := rows.Scan(&sn.RunID, &sn.SiteID, &sn.ObservedAt, &sn.ReceivedAt, &sn.SchemaVersion, &sn.CollectorVersion, &sn.Runtime, &sn.SummaryText); err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}

func (s *Store) ListSnapshots(ctx context.Context, siteID string, limit int) ([]Snapshot, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json
		 FROM snapshots WHERE site_id = ? ORDER BY received_at DESC, run_id DESC LIMIT ?`, siteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		sn, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sn)
	}
	return out, rows.Err()
}

func scanSnapshot(sc rowScanner) (*Snapshot, error) {
	var sn Snapshot
	err := sc.Scan(&sn.RunID, &sn.SiteID, &sn.ObservedAt, &sn.ReceivedAt, &sn.SchemaVersion, &sn.CollectorVersion, &sn.Runtime, &sn.SummaryText, &sn.BodyJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sn, nil
}

// ==================== Platform MCP Config & Site Permissions ====================
