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

func (s *Store) AppendPortScanHistory(ctx context.Context, entry PortScanHistoryEntry, maxPerSite int) (*PortScanHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("port scan history id and site_id are required")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("port scan history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxPortScanHistoryLimit {
		maxPerSite = DefaultPortScanHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	inc := 0
	if entry.IncludeCommon {
		inc = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	enhanced := 0
	if entry.Enhanced {
		enhanced = 1
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_port_scan_history
		 (id, site_id, created_at, target_ip, target_cidr, task_id, ports_expr, include_common, timeout_ms, concurrency,
		  open_count, checked_count, duration_ms, enhanced, banner_count, fingerprint_count,
		  udp_probe_count, udp_responded_count, error_message, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.TargetIP, entry.TargetCIDR, entry.TaskID, entry.PortsExpr, inc,
		entry.TimeoutMS, entry.Concurrency, entry.OpenCount, entry.CheckedCount,
		entry.DurationMS, enhanced, entry.BannerCount, entry.FingerprintCount,
		entry.UDPProbeCount, entry.UDPRespondedCount, entry.ErrorMessage, string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_port_scan_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_port_scan_history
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

const portScanHistorySelectColumns = `id, site_id, created_at, target_ip, target_cidr, task_id, ports_expr, include_common,
	timeout_ms, concurrency, open_count, checked_count, duration_ms, enhanced, banner_count,
	fingerprint_count, udp_probe_count, udp_responded_count, error_message, response_json`

const portScanHistoryMetaSelectColumns = `id, site_id, created_at, target_ip, target_cidr, task_id, ports_expr, include_common,
	timeout_ms, concurrency, open_count, checked_count, duration_ms, enhanced, banner_count,
	fingerprint_count, udp_probe_count, udp_responded_count, error_message, CASE WHEN response_json != '' THEN 1 ELSE 0 END`

func scanPortScanHistoryRow(rows *sql.Rows) (PortScanHistoryEntry, error) {
	var (
		item     PortScanHistoryEntry
		inc      int
		enhanced int
		respJSON string
	)
	if err := rows.Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.TargetIP, &item.TargetCIDR, &item.TaskID,
		&item.PortsExpr, &inc, &item.TimeoutMS, &item.Concurrency, &item.OpenCount,
		&item.CheckedCount, &item.DurationMS, &enhanced, &item.BannerCount,
		&item.FingerprintCount, &item.UDPProbeCount, &item.UDPRespondedCount,
		&item.ErrorMessage, &respJSON,
	); err != nil {
		return PortScanHistoryEntry{}, err
	}
	item.IncludeCommon = inc != 0
	item.Enhanced = enhanced != 0
	if respJSON != "" {
		if !json.Valid([]byte(respJSON)) {
			return PortScanHistoryEntry{}, fmt.Errorf("invalid site_port_scan_history response_json for %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(respJSON)
	}
	return item, nil
}

func scanPortScanHistoryMetaRow(rows *sql.Rows) (PortScanHistoryEntry, error) {
	var (
		item       PortScanHistoryEntry
		inc        int
		enhanced   int
		hasRespInt int
	)
	if err := rows.Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.TargetIP, &item.TargetCIDR, &item.TaskID,
		&item.PortsExpr, &inc, &item.TimeoutMS, &item.Concurrency, &item.OpenCount,
		&item.CheckedCount, &item.DurationMS, &enhanced, &item.BannerCount,
		&item.FingerprintCount, &item.UDPProbeCount, &item.UDPRespondedCount,
		&item.ErrorMessage, &hasRespInt,
	); err != nil {
		return PortScanHistoryEntry{}, err
	}
	item.IncludeCommon = inc != 0
	item.Enhanced = enhanced != 0
	item.HasResponse = hasRespInt != 0
	return item, nil
}

func (s *Store) getPortScanHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var respJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json FROM site_port_scan_history WHERE site_id = ? AND id = ? LIMIT 1`,
		siteID, entryID,
	).Scan(&respJSON)
	if err != nil {
		return nil, err
	}
	if respJSON == "" {
		return nil, nil
	}
	if !json.Valid([]byte(respJSON)) {
		return nil, fmt.Errorf("invalid site_port_scan_history response_json for %s", entryID)
	}
	return json.RawMessage(respJSON), nil
}

func (s *Store) ListPortScanHistory(ctx context.Context, siteID string, limit int) ([]PortScanHistoryEntry, error) {
	if limit <= 0 || limit > MaxPortScanHistoryLimit {
		limit = DefaultPortScanHistoryLimit
	}
	return s.ListPortScanHistoryFiltered(ctx, siteID, PortScanHistoryFilter{Limit: limit})
}

func (s *Store) ListPortScanHistoryFiltered(ctx context.Context, siteID string, filter PortScanHistoryFilter) ([]PortScanHistoryEntry, error) {
	limit := filter.Limit
	if limit <= 0 || limit > MaxPortScanHistoryLimit {
		limit = DefaultPortScanHistoryLimit
	}
	offset := max(filter.Offset, 0)
	var conds []string
	args := []any{siteID}
	conds = append(conds, "site_id = ?")
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + q + "%"
		conds = append(conds, "(id LIKE ? OR task_id LIKE ? OR target_ip LIKE ? OR target_cidr LIKE ? OR ports_expr LIKE ? OR error_message LIKE ?)")
		args = append(args, like, like, like, like, like, like)
	}
	switch strings.ToLower(strings.TrimSpace(filter.Status)) {
	case "success", "ok":
		conds = append(conds, "TRIM(error_message) = ''")
	case "error", "failed":
		conds = append(conds, "TRIM(error_message) <> ''")
	}
	switch strings.ToLower(strings.TrimSpace(filter.Mode)) {
	case "cidr", "task":
		conds = append(conds, "(TRIM(target_cidr) <> '' OR TRIM(task_id) <> '')")
	case "single", "host":
		conds = append(conds, "TRIM(target_cidr) = '' AND TRIM(task_id) = ''")
	case "enhanced":
		conds = append(conds, "enhanced <> 0")
	case "basic":
		conds = append(conds, "enhanced = 0")
	}
	if taskID := strings.TrimSpace(filter.TaskID); taskID != "" {
		conds = append(conds, "task_id = ?")
		args = append(args, taskID)
	}
	if from := strings.TrimSpace(filter.From); from != "" {
		conds = append(conds, "created_at >= ?")
		args = append(args, normalizeSQLiteTimestamp(from))
	}
	if to := strings.TrimSpace(filter.To); to != "" {
		conds = append(conds, "created_at <= ?")
		args = append(args, normalizeSQLiteTimestamp(to))
	}
	includeMode := strings.ToLower(strings.TrimSpace(filter.IncludeResponse))
	selectCols := portScanHistorySelectColumns
	metaOnly := includeMode == "none" || includeMode == "latest"
	if metaOnly {
		selectCols = portScanHistoryMetaSelectColumns
	}
	query := `SELECT ` + selectCols + `
		 FROM site_port_scan_history
		 WHERE ` + strings.Join(conds, " AND ") + `
		 ORDER BY created_at DESC, id DESC
		 LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PortScanHistoryEntry{}
	for rows.Next() {
		var (
			item    PortScanHistoryEntry
			scanErr error
		)
		if metaOnly {
			item, scanErr = scanPortScanHistoryMetaRow(rows)
		} else {
			item, scanErr = scanPortScanHistoryRow(rows)
		}
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if includeMode == "latest" {
		for i := range out {
			if !out[i].HasResponse {
				continue
			}
			raw, rErr := s.getPortScanHistoryResponseJSON(ctx, siteID, out[i].ID)
			if rErr != nil {
				return nil, rErr
			}
			out[i].Response = raw
			break
		}
	}
	return out, nil
}

func (s *Store) GetPortScanHistoryByTaskID(ctx context.Context, siteID, taskID string) (*PortScanHistoryEntry, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+portScanHistorySelectColumns+`
		 FROM site_port_scan_history
		 WHERE site_id = ? AND task_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`,
		siteID, taskID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	item, err := scanPortScanHistoryRow(rows)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) GetPortScanHistory(ctx context.Context, siteID, entryID string) (*PortScanHistoryEntry, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+portScanHistorySelectColumns+`
		 FROM site_port_scan_history
		 WHERE site_id = ? AND id = ?`,
		siteID, entryID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	item, err := scanPortScanHistoryRow(rows)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ==================== ProcNet History ====================

func (s *Store) AppendProcNetHistory(ctx context.Context, entry ProcNetHistoryEntry, maxPerSite int) (*ProcNetHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("procnet history id and site_id are required")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("procnet history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxProcNetHistoryLimit {
		maxPerSite = DefaultProcNetHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Mode) == "" {
		entry.Mode = "all"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_proc_net_history
		 (id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		  listening_count, established_count, duration_ms, error_message, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Mode, entry.OSName, entry.Backend,
		entry.ProcessCount, entry.PortCount, entry.ListeningCount, entry.EstablishedCount,
		entry.DurationMS, entry.ErrorMessage, string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_proc_net_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_proc_net_history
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

func (s *Store) ListProcNetHistory(ctx context.Context, siteID string, limit int) ([]ProcNetHistoryEntry, error) {
	if limit <= 0 || limit > MaxProcNetHistoryLimit {
		limit = DefaultProcNetHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		        listening_count, established_count, duration_ms, error_message, response_json
		 FROM site_proc_net_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProcNetHistoryEntry{}
	for rows.Next() {
		var (
			item     ProcNetHistoryEntry
			respJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Mode, &item.OSName, &item.Backend,
			&item.ProcessCount, &item.PortCount, &item.ListeningCount, &item.EstablishedCount,
			&item.DurationMS, &item.ErrorMessage, &respJSON,
		); err != nil {
			return nil, err
		}
		if respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_proc_net_history response_json for %s", item.ID)
			}
			item.HasResponse = true
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryProcNetHistory(ctx context.Context, siteID string, q ProcNetHistoryQuery) ([]ProcNetHistoryEntry, error) {
	entryID := strings.TrimSpace(q.EntryID)
	if entryID != "" {
		return s.getProcNetHistoryByID(ctx, siteID, entryID)
	}
	switch q.ResponseMode {
	case "", ProcNetHistoryResponseAll:
		return s.ListProcNetHistory(ctx, siteID, q.Limit)
	case ProcNetHistoryResponseNone:
		return s.listProcNetHistoryMetas(ctx, siteID, q.Limit)
	case ProcNetHistoryResponseLatest, ProcNetHistoryResponseLatestPair:
		entries, err := s.listProcNetHistoryMetas(ctx, siteID, q.Limit)
		if err != nil {
			return nil, err
		}
		want := 1
		if q.ResponseMode == ProcNetHistoryResponseLatestPair {
			want = 2
		}
		loaded := 0
		for i := range entries {
			if !entries[i].HasResponse {
				continue
			}
			raw, rErr := s.getProcNetHistoryResponseJSON(ctx, siteID, entries[i].ID)
			if rErr != nil {
				return nil, rErr
			}
			entries[i].Response = raw
			loaded++
			if loaded >= want {
				break
			}
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported procnet history response mode %q", q.ResponseMode)
	}
}

func (s *Store) getProcNetHistoryByID(ctx context.Context, siteID, entryID string) ([]ProcNetHistoryEntry, error) {
	var (
		item     ProcNetHistoryEntry
		respJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		        listening_count, established_count, duration_ms, error_message, response_json
		 FROM site_proc_net_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Mode, &item.OSName, &item.Backend,
		&item.ProcessCount, &item.PortCount, &item.ListeningCount, &item.EstablishedCount,
		&item.DurationMS, &item.ErrorMessage, &respJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if respJSON != "" {
		if !json.Valid([]byte(respJSON)) {
			return nil, fmt.Errorf("invalid site_proc_net_history response_json for %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(respJSON)
	}
	return []ProcNetHistoryEntry{item}, nil
}

func (s *Store) listProcNetHistoryMetas(ctx context.Context, siteID string, limit int) ([]ProcNetHistoryEntry, error) {
	if limit <= 0 || limit > MaxProcNetHistoryLimit {
		limit = DefaultProcNetHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		        listening_count, established_count, duration_ms, error_message, CASE WHEN response_json != '' THEN 1 ELSE 0 END
		 FROM site_proc_net_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProcNetHistoryEntry{}
	for rows.Next() {
		var (
			item       ProcNetHistoryEntry
			hasRespInt int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Mode, &item.OSName, &item.Backend,
			&item.ProcessCount, &item.PortCount, &item.ListeningCount, &item.EstablishedCount,
			&item.DurationMS, &item.ErrorMessage, &hasRespInt,
		); err != nil {
			return nil, err
		}
		item.HasResponse = hasRespInt != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) getProcNetHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var respJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM site_proc_net_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(&respJSON)
	if err != nil {
		return nil, err
	}
	if respJSON == "" {
		return nil, nil
	}
	if !json.Valid([]byte(respJSON)) {
		return nil, fmt.Errorf("invalid site_proc_net_history response_json for %s", entryID)
	}
	return json.RawMessage(respJSON), nil
}

func (s *Store) GetLatestSuccessfulProcNetHistory(ctx context.Context, siteID string) (*ProcNetHistoryEntry, error) {
	var (
		item     ProcNetHistoryEntry
		respJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		        listening_count, established_count, duration_ms, error_message, response_json
		 FROM site_proc_net_history
		 WHERE site_id = ? AND error_message = '' AND response_json <> ''
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`,
		siteID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Mode, &item.OSName, &item.Backend,
		&item.ProcessCount, &item.PortCount, &item.ListeningCount, &item.EstablishedCount,
		&item.DurationMS, &item.ErrorMessage, &respJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(respJSON)) {
		return nil, fmt.Errorf("invalid site_proc_net_history response_json for %s", item.ID)
	}
	item.HasResponse = true
	item.Response = json.RawMessage(respJSON)
	return &item, nil
}

func (s *Store) DeleteProcNetHistory(ctx context.Context, siteID, entryID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM site_proc_net_history WHERE site_id = ? AND id = ?`,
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

// ==================== Plugins Snapshot & Action History ====================
