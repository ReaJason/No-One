package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SiteListFilter scopes site list, snapshot summary, and latest run queries in SQL.
type SiteListFilter struct {
	GroupID         string
	IncludeArchived bool
}

func resolveSiteListFilter(filters []SiteListFilter) SiteListFilter {
	if len(filters) == 0 {
		return SiteListFilter{IncludeArchived: true}
	}
	f := filters[0]
	f.GroupID = strings.TrimSpace(f.GroupID)
	return f
}

func buildSiteWhereClause(alias string, f SiteListFilter) (string, []any) {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	var conds []string
	var args []any
	if f.GroupID != "" {
		conds = append(conds, prefix+"group_id = ?")
		args = append(args, f.GroupID)
	}
	if !f.IncludeArchived {
		conds = append(conds, prefix+"archived_at IS NULL")
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func (s *Store) migrateSiteSnapshotSummaries() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS site_snapshot_summaries (
			site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
			snapshot_count INTEGER NOT NULL DEFAULT 0,
			latest_received_at TEXT NOT NULL DEFAULT '',
			latest_run_id TEXT NOT NULL DEFAULT '',
			has_host_os INTEGER NOT NULL DEFAULT 0,
			os_family TEXT NOT NULL DEFAULT '',
			os_name TEXT NOT NULL DEFAULT '',
			os_version TEXT NOT NULL DEFAULT '',
			kernel_version TEXT NOT NULL DEFAULT '',
			arch TEXT NOT NULL DEFAULT '',
			is_container INTEGER NOT NULL DEFAULT 0,
			container_runtime TEXT NOT NULL DEFAULT '',
			k8s_detected INTEGER NOT NULL DEFAULT 0,
			has_runtime_info INTEGER NOT NULL DEFAULT 0,
			runtime_version TEXT NOT NULL DEFAULT '',
			runtime_container TEXT NOT NULL DEFAULT '',
			runtime_sapi_or_host TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE TRIGGER IF NOT EXISTS trg_snapshots_after_delete
		 AFTER DELETE ON snapshots
		 BEGIN
			DELETE FROM site_snapshot_summaries
			WHERE site_id = OLD.site_id AND snapshot_count <= 1;
			UPDATE site_snapshot_summaries
			SET snapshot_count = snapshot_count - 1
			WHERE site_id = OLD.site_id AND snapshot_count > 1;
		 END;`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate site_snapshot_summaries failed: %w", err)
		}
	}
	return s.backfillSiteSnapshotSummaries()
}

type snapshotSummaryBackfillRow struct {
	siteID    string
	count     int
	latestAt  string
	latestRun string
	bodyJSON  string
}

func (s *Store) queryPendingSnapshotSummaryBackfill() ([]snapshotSummaryBackfillRow, error) {
	rows, err := s.db.Query(
		`SELECT agg.site_id, agg.cnt, agg.latest_at, latest.run_id, COALESCE(latest.body_json, '')
		 FROM (
			SELECT sn.site_id, COUNT(*) AS cnt, MAX(sn.received_at) AS latest_at
			FROM snapshots sn
			WHERE EXISTS (SELECT 1 FROM sites st WHERE st.id = sn.site_id)
			  AND NOT EXISTS (SELECT 1 FROM site_snapshot_summaries ss WHERE ss.site_id = sn.site_id)
			GROUP BY sn.site_id
		 ) agg
		 JOIN snapshots latest
		   ON latest.run_id = (
			SELECT s2.run_id
			FROM snapshots s2
			WHERE s2.site_id = agg.site_id
			ORDER BY s2.received_at DESC, s2.run_id DESC
			LIMIT 1
		   )`,
	)
	if err != nil {
		return nil, fmt.Errorf("query site_snapshot_summaries backfill: %w", err)
	}
	defer rows.Close()

	var pending []snapshotSummaryBackfillRow
	for rows.Next() {
		var r snapshotSummaryBackfillRow
		var latestAt sql.NullString
		if err := rows.Scan(&r.siteID, &r.count, &latestAt, &r.latestRun, &r.bodyJSON); err != nil {
			return nil, fmt.Errorf("scan site_snapshot_summaries backfill: %w", err)
		}
		r.latestAt = latestAt.String
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate site_snapshot_summaries backfill: %w", err)
	}
	return pending, nil
}

// backfillSiteSnapshotSummaries idempotently populates site_snapshot_summaries for any site
// that has rows in snapshots without a corresponding summary row. It reads body_json only for
// the single latest snapshot per site via idx_snapshots_site_received.
func (s *Store) backfillSiteSnapshotSummaries() error {
	pending, err := s.queryPendingSnapshotSummaryBackfill()
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin site_snapshot_summaries backfill tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(
		`INSERT OR IGNORE INTO site_snapshot_summaries (
			site_id, snapshot_count, latest_received_at, latest_run_id,
			has_host_os, os_family, os_name, os_version, kernel_version, arch,
			is_container, container_runtime, k8s_detected,
			has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
	)
	if err != nil {
		return fmt.Errorf("prepare site_snapshot_summaries backfill: %w", err)
	}
	defer stmt.Close()

	for _, r := range pending {
		hostOS, runtimeInfo, err := extractSnapshotSummaryFromBody(r.bodyJSON)
		if err != nil {
			// Legacy databases may contain malformed body_json; backfill counts and timestamps safely.
			hostOS = nil
			runtimeInfo = nil
		}
		args := summaryInsertArgs(r.siteID, r.count, r.latestAt, r.latestRun, hostOS, runtimeInfo)
		if _, err := stmt.Exec(args...); err != nil {
			return fmt.Errorf("insert site_snapshot_summaries backfill for %s: %w", r.siteID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit site_snapshot_summaries backfill: %w", err)
	}
	return nil
}

func summaryInsertArgs(siteID string, count int, latestAt, latestRunID string, hostOS *SiteHostOS, runtimeInfo *SiteRuntimeInfo) []any {
	var (
		hasHostOS        int
		osFamily         string
		osName           string
		osVersion        string
		kernelVersion    string
		arch             string
		isContainer      int
		containerRuntime string
		k8sDetected      int
	)
	if hostOS != nil {
		hasHostOS = 1
		osFamily = hostOS.OSFamily
		osName = hostOS.OSName
		osVersion = hostOS.OSVersion
		kernelVersion = hostOS.KernelVersion
		arch = hostOS.Arch
		isContainer = boolToInt(hostOS.IsContainer)
		containerRuntime = hostOS.ContainerRuntime
		k8sDetected = boolToInt(hostOS.K8sDetected)
	}
	var (
		hasRuntimeInfo    int
		runtimeVersion    string
		runtimeContainer  string
		runtimeSAPIOrHost string
	)
	if runtimeInfo != nil {
		hasRuntimeInfo = 1
		runtimeVersion = runtimeInfo.Version
		runtimeContainer = runtimeInfo.Container
		runtimeSAPIOrHost = runtimeInfo.SAPIOrHost
	}
	return []any{
		siteID, count, latestAt, latestRunID,
		hasHostOS, osFamily, osName, osVersion, kernelVersion, arch,
		isContainer, containerRuntime, k8sDetected,
		hasRuntimeInfo, runtimeVersion, runtimeContainer, runtimeSAPIOrHost,
	}
}

func upsertSiteSnapshotSummaryTx(ctx context.Context, tx *sql.Tx, snap Snapshot, hostOS *SiteHostOS, runtimeInfo *SiteRuntimeInfo) error {
	args := summaryInsertArgs(snap.SiteID, 1, snap.ReceivedAt, snap.RunID, hostOS, runtimeInfo)
	const newerCond = `excluded.latest_received_at > site_snapshot_summaries.latest_received_at
		OR (excluded.latest_received_at = site_snapshot_summaries.latest_received_at AND excluded.latest_run_id >= site_snapshot_summaries.latest_run_id)`
	_, err := tx.ExecContext(ctx,
		`INSERT INTO site_snapshot_summaries (
			site_id, snapshot_count, latest_received_at, latest_run_id,
			has_host_os, os_family, os_name, os_version, kernel_version, arch,
			is_container, container_runtime, k8s_detected,
			has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET
			snapshot_count = site_snapshot_summaries.snapshot_count + 1,
			latest_received_at = CASE WHEN `+newerCond+` THEN excluded.latest_received_at ELSE site_snapshot_summaries.latest_received_at END,
			latest_run_id = CASE WHEN `+newerCond+` THEN excluded.latest_run_id ELSE site_snapshot_summaries.latest_run_id END,
			has_host_os = CASE WHEN `+newerCond+` THEN excluded.has_host_os ELSE site_snapshot_summaries.has_host_os END,
			os_family = CASE WHEN `+newerCond+` THEN excluded.os_family ELSE site_snapshot_summaries.os_family END,
			os_name = CASE WHEN `+newerCond+` THEN excluded.os_name ELSE site_snapshot_summaries.os_name END,
			os_version = CASE WHEN `+newerCond+` THEN excluded.os_version ELSE site_snapshot_summaries.os_version END,
			kernel_version = CASE WHEN `+newerCond+` THEN excluded.kernel_version ELSE site_snapshot_summaries.kernel_version END,
			arch = CASE WHEN `+newerCond+` THEN excluded.arch ELSE site_snapshot_summaries.arch END,
			is_container = CASE WHEN `+newerCond+` THEN excluded.is_container ELSE site_snapshot_summaries.is_container END,
			container_runtime = CASE WHEN `+newerCond+` THEN excluded.container_runtime ELSE site_snapshot_summaries.container_runtime END,
			k8s_detected = CASE WHEN `+newerCond+` THEN excluded.k8s_detected ELSE site_snapshot_summaries.k8s_detected END,
			has_runtime_info = CASE WHEN `+newerCond+` THEN excluded.has_runtime_info ELSE site_snapshot_summaries.has_runtime_info END,
			runtime_version = CASE WHEN `+newerCond+` THEN excluded.runtime_version ELSE site_snapshot_summaries.runtime_version END,
			runtime_container = CASE WHEN `+newerCond+` THEN excluded.runtime_container ELSE site_snapshot_summaries.runtime_container END,
			runtime_sapi_or_host = CASE WHEN `+newerCond+` THEN excluded.runtime_sapi_or_host ELSE site_snapshot_summaries.runtime_sapi_or_host END`,
		args...,
	)
	return err
}

func rebuildSiteSnapshotSummaryTx(ctx context.Context, tx *sql.Tx, siteID string) error {
	var cnt int
	var latestAt sql.NullString
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*), MAX(received_at) FROM snapshots WHERE site_id = ?`, siteID,
	).Scan(&cnt, &latestAt); err != nil {
		return err
	}
	if cnt == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM site_snapshot_summaries WHERE site_id = ?`, siteID)
		return err
	}
	var latestRunID, bodyJSON string
	if err := tx.QueryRowContext(ctx,
		`SELECT run_id, body_json
		 FROM snapshots
		 WHERE site_id = ?
		 ORDER BY received_at DESC, run_id DESC
		 LIMIT 1`, siteID,
	).Scan(&latestRunID, &bodyJSON); err != nil {
		return err
	}
	hostOS, runtimeInfo, err := extractSnapshotSummaryFromBody(bodyJSON)
	if err != nil {
		return err
	}
	args := summaryInsertArgs(siteID, cnt, latestAt.String, latestRunID, hostOS, runtimeInfo)
	_, err = tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO site_snapshot_summaries (
			site_id, snapshot_count, latest_received_at, latest_run_id,
			has_host_os, os_family, os_name, os_version, kernel_version, arch,
			is_container, container_runtime, k8s_detected,
			has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		args...,
	)
	return err
}

// DeleteSnapshot deletes a single snapshot by run_id and synchronizes the site's materialized summary.
func (s *Store) DeleteSnapshot(ctx context.Context, runID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var siteID string
	err = tx.QueryRowContext(ctx, `SELECT site_id FROM snapshots WHERE run_id = ?`, runID).Scan(&siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM snapshots WHERE run_id = ?`, runID); err != nil {
		return err
	}
	if err := rebuildSiteSnapshotSummaryTx(ctx, tx, siteID); err != nil {
		return err
	}
	return tx.Commit()
}

// PruneSiteSnapshots removes older snapshots for a site, retaining at most keepLatest newest rows,
// and synchronizes the site's materialized summary.
func (s *Store) PruneSiteSnapshots(ctx context.Context, siteID string, keepLatest int) (int64, error) {
	if keepLatest < 0 {
		keepLatest = 0
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var res sql.Result
	if keepLatest == 0 {
		res, err = tx.ExecContext(ctx, `DELETE FROM snapshots WHERE site_id = ?`, siteID)
	} else {
		res, err = tx.ExecContext(ctx,
			`DELETE FROM snapshots
			 WHERE site_id = ?
			   AND run_id NOT IN (
				SELECT run_id FROM snapshots
				WHERE site_id = ?
				ORDER BY received_at DESC, run_id DESC
				LIMIT ?
			   )`,
			siteID, siteID, keepLatest,
		)
	}
	if err != nil {
		return 0, err
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if deleted > 0 {
		if err := rebuildSiteSnapshotSummaryTx(ctx, tx, siteID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

func scanSiteSnapshotSummaryStat(sc rowScanner) (SiteSnapshotStat, error) {
	var (
		stat              SiteSnapshotStat
		hasHostOS         int
		osFamily          string
		osName            string
		osVersion         string
		kernelVersion     string
		arch              string
		isContainer       int
		containerRuntime  string
		k8sDetected       int
		hasRuntimeInfo    int
		runtimeVersion    string
		runtimeContainer  string
		runtimeSAPIOrHost string
	)
	if err := sc.Scan(
		&stat.Count,
		&stat.LatestAt,
		&hasHostOS,
		&osFamily,
		&osName,
		&osVersion,
		&kernelVersion,
		&arch,
		&isContainer,
		&containerRuntime,
		&k8sDetected,
		&hasRuntimeInfo,
		&runtimeVersion,
		&runtimeContainer,
		&runtimeSAPIOrHost,
	); err != nil {
		return SiteSnapshotStat{}, err
	}
	if hasHostOS != 0 {
		stat.HostOS = &SiteHostOS{
			OSFamily:         osFamily,
			OSName:           osName,
			OSVersion:        osVersion,
			KernelVersion:    kernelVersion,
			Arch:             arch,
			IsContainer:      isContainer != 0,
			ContainerRuntime: containerRuntime,
			K8sDetected:      k8sDetected != 0,
		}
	}
	if hasRuntimeInfo != 0 {
		stat.RuntimeInfo = &SiteRuntimeInfo{
			Version:    runtimeVersion,
			Container:  runtimeContainer,
			SAPIOrHost: runtimeSAPIOrHost,
		}
	}
	return stat, nil
}

func scanSiteSnapshotSummaryWithSiteID(sc rowScanner) (string, SiteSnapshotStat, error) {
	var (
		siteID            string
		stat              SiteSnapshotStat
		hasHostOS         int
		osFamily          string
		osName            string
		osVersion         string
		kernelVersion     string
		arch              string
		isContainer       int
		containerRuntime  string
		k8sDetected       int
		hasRuntimeInfo    int
		runtimeVersion    string
		runtimeContainer  string
		runtimeSAPIOrHost string
	)
	if err := sc.Scan(
		&siteID,
		&stat.Count,
		&stat.LatestAt,
		&hasHostOS,
		&osFamily,
		&osName,
		&osVersion,
		&kernelVersion,
		&arch,
		&isContainer,
		&containerRuntime,
		&k8sDetected,
		&hasRuntimeInfo,
		&runtimeVersion,
		&runtimeContainer,
		&runtimeSAPIOrHost,
	); err != nil {
		return "", SiteSnapshotStat{}, err
	}
	if hasHostOS != 0 {
		stat.HostOS = &SiteHostOS{
			OSFamily:         osFamily,
			OSName:           osName,
			OSVersion:        osVersion,
			KernelVersion:    kernelVersion,
			Arch:             arch,
			IsContainer:      isContainer != 0,
			ContainerRuntime: containerRuntime,
			K8sDetected:      k8sDetected != 0,
		}
	}
	if hasRuntimeInfo != 0 {
		stat.RuntimeInfo = &SiteRuntimeInfo{
			Version:    runtimeVersion,
			Container:  runtimeContainer,
			SAPIOrHost: runtimeSAPIOrHost,
		}
	}
	return siteID, stat, nil
}
