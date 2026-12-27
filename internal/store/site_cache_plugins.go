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

func (s *Store) UpsertPluginSnapshotCache(ctx context.Context, entry PluginSnapshotCacheEntry) error {
	if strings.TrimSpace(entry.SiteID) == "" {
		return fmt.Errorf("plugin snapshot cache site_id is required")
	}
	if !json.Valid(entry.Snapshot) {
		return fmt.Errorf("plugin snapshot cache must be valid JSON")
	}
	if strings.TrimSpace(entry.CachedAt) == "" {
		entry.CachedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CachedAt = normalizeSQLiteTimestamp(entry.CachedAt)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO site_plugin_snapshots (site_id, cached_at, snapshot_json)
		 VALUES (?, ?, ?)
		 ON CONFLICT(site_id) DO UPDATE SET
		     cached_at = excluded.cached_at,
		     snapshot_json = excluded.snapshot_json`,
		entry.SiteID, entry.CachedAt, string(entry.Snapshot),
	)
	return err
}

func (s *Store) GetPluginSnapshotCache(ctx context.Context, siteID string) (*PluginSnapshotCacheEntry, error) {
	var (
		item     PluginSnapshotCacheEntry
		snapJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT site_id, cached_at, snapshot_json
		 FROM site_plugin_snapshots
		 WHERE site_id = ?`,
		siteID,
	).Scan(&item.SiteID, &item.CachedAt, &snapJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(snapJSON)) {
		return nil, fmt.Errorf("invalid site_plugin_snapshots snapshot_json for %s", siteID)
	}
	item.Snapshot = json.RawMessage(snapJSON)
	return &item, nil
}

func (s *Store) AppendPluginActionHistory(ctx context.Context, entry PluginActionHistoryEntry, maxPerSite int) (*PluginActionHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("plugin action history id and site_id are required")
	}
	if len(entry.Request) > 0 && !json.Valid(entry.Request) {
		return nil, fmt.Errorf("plugin action history request must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("plugin action history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxPluginHistoryLimit {
		maxPerSite = DefaultPluginHistoryLimit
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
		`INSERT INTO site_plugin_history
		 (id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Action, entry.PluginID, entry.PluginVer,
		entry.DurationMS, entry.ErrorMessage, string(entry.Request), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_plugin_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_plugin_history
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

const pluginHistorySummarySelectColumns = `
		        CASE WHEN response_json != '' AND json_valid(response_json) THEN COALESCE(CAST(json_extract(response_json, '$.result.ok') AS TEXT), '') ELSE '' END,
		        CASE WHEN response_json != '' AND json_valid(response_json) THEN COALESCE(CAST(json_extract(response_json, '$.result.status') AS TEXT), '') ELSE '' END,
		        CASE WHEN response_json != '' AND json_valid(response_json) THEN COALESCE(CAST(json_extract(response_json, '$.result.error_code') AS TEXT), '') ELSE '' END,
		        CASE WHEN response_json != '' AND json_valid(response_json) THEN COALESCE(CAST(json_extract(response_json, '$.result.error_message') AS TEXT), CAST(json_extract(response_json, '$.result.error') AS TEXT), '') ELSE '' END`

func (s *Store) ListPluginActionHistory(ctx context.Context, siteID string, limit int) ([]PluginActionHistoryEntry, error) {
	if limit <= 0 || limit > MaxPluginHistoryLimit {
		limit = DefaultPluginHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json, response_json,`+pluginHistorySummarySelectColumns+`
		 FROM site_plugin_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PluginActionHistoryEntry{}
	for rows.Next() {
		var (
			item     PluginActionHistoryEntry
			reqJSON  string
			respJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.PluginID,
			&item.PluginVer, &item.DurationMS, &item.ErrorMessage, &reqJSON, &respJSON,
			&item.ResultOK, &item.ResultStatus, &item.ResultErrorCode, &item.ResultErrorMessage,
		); err != nil {
			return nil, err
		}
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_plugin_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		if respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_plugin_history response_json for %s", item.ID)
			}
			item.HasResponse = true
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryPluginActionHistory(ctx context.Context, siteID string, q PluginActionHistoryQuery) ([]PluginActionHistoryEntry, error) {
	entryID := strings.TrimSpace(q.EntryID)
	if entryID != "" {
		return s.getPluginActionHistoryByID(ctx, siteID, entryID)
	}
	switch q.ResponseMode {
	case "", PluginHistoryResponseAll:
		return s.ListPluginActionHistory(ctx, siteID, q.Limit)
	case PluginHistoryResponseNone:
		return s.listPluginActionHistoryMetas(ctx, siteID, q.Limit)
	case PluginHistoryResponseLatest:
		entries, err := s.listPluginActionHistoryMetas(ctx, siteID, q.Limit)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if !entries[i].HasResponse {
				continue
			}
			raw, err := s.getPluginActionHistoryResponseJSON(ctx, siteID, entries[i].ID)
			if err != nil {
				return nil, err
			}
			entries[i].Response = raw
			break
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported plugin history response mode %q", q.ResponseMode)
	}
}

func (s *Store) getPluginActionHistoryByID(ctx context.Context, siteID, entryID string) ([]PluginActionHistoryEntry, error) {
	var (
		item     PluginActionHistoryEntry
		reqJSON  string
		respJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json, response_json,`+pluginHistorySummarySelectColumns+`
		 FROM site_plugin_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.PluginID,
		&item.PluginVer, &item.DurationMS, &item.ErrorMessage, &reqJSON, &respJSON,
		&item.ResultOK, &item.ResultStatus, &item.ResultErrorCode, &item.ResultErrorMessage,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if reqJSON != "" {
		if !json.Valid([]byte(reqJSON)) {
			return nil, fmt.Errorf("invalid site_plugin_history request_json for %s", item.ID)
		}
		item.Request = json.RawMessage(reqJSON)
	}
	if respJSON != "" {
		if !json.Valid([]byte(respJSON)) {
			return nil, fmt.Errorf("invalid site_plugin_history response_json for %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(respJSON)
	}
	return []PluginActionHistoryEntry{item}, nil
}

func (s *Store) listPluginActionHistoryMetas(ctx context.Context, siteID string, limit int) ([]PluginActionHistoryEntry, error) {
	if limit <= 0 || limit > MaxPluginHistoryLimit {
		limit = DefaultPluginHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json,
		        CASE WHEN response_json != '' THEN 1 ELSE 0 END,`+pluginHistorySummarySelectColumns+`
		 FROM site_plugin_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PluginActionHistoryEntry{}
	for rows.Next() {
		var (
			item       PluginActionHistoryEntry
			reqJSON    string
			hasRespInt int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.PluginID,
			&item.PluginVer, &item.DurationMS, &item.ErrorMessage, &reqJSON, &hasRespInt,
			&item.ResultOK, &item.ResultStatus, &item.ResultErrorCode, &item.ResultErrorMessage,
		); err != nil {
			return nil, err
		}
		item.HasResponse = hasRespInt != 0
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_plugin_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) getPluginActionHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var respJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM site_plugin_history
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
		return nil, fmt.Errorf("invalid site_plugin_history response_json for %s", entryID)
	}
	return json.RawMessage(respJSON), nil
}

// ==================== Java Container History ====================

func (s *Store) AppendJavaContainerHistory(ctx context.Context, entry JavaContainerHistoryEntry, maxPerSite int) (*JavaContainerHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("java container history id and site_id are required")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("java container history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxJavaContainerHistoryLimit {
		maxPerSite = DefaultJavaContainerHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Action) == "" {
		entry.Action = "list"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_java_container_history
		 (id, site_id, created_at, action, target_summary, container_type, server_info,
		  total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count,
		  duration_ms, error_message, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Action, entry.TargetSummary, entry.ContainerType, entry.ServerInfo,
		entry.TotalCount, entry.ServletCount, entry.FilterCount, entry.ListenerCount, entry.ValveCount, entry.SuspiciousCount,
		entry.DurationMS, entry.ErrorMessage, string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_java_container_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_java_container_history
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

func (s *Store) ListJavaContainerHistory(ctx context.Context, siteID string, limit int) ([]JavaContainerHistoryEntry, error) {
	if limit <= 0 || limit > MaxJavaContainerHistoryLimit {
		limit = DefaultJavaContainerHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, action, target_summary, container_type, server_info,
		        total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count,
		        duration_ms, error_message, response_json
		 FROM site_java_container_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaContainerHistoryEntry{}
	for rows.Next() {
		var (
			item     JavaContainerHistoryEntry
			respJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.TargetSummary, &item.ContainerType, &item.ServerInfo,
			&item.TotalCount, &item.ServletCount, &item.FilterCount, &item.ListenerCount, &item.ValveCount, &item.SuspiciousCount,
			&item.DurationMS, &item.ErrorMessage, &respJSON,
		); err != nil {
			return nil, err
		}
		if respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_java_container_history response_json for %s", item.ID)
			}
			item.HasResponse = true
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryJavaContainerHistory(ctx context.Context, siteID string, q JavaContainerHistoryQuery) ([]JavaContainerHistoryEntry, error) {
	entryID := strings.TrimSpace(q.EntryID)
	if entryID != "" {
		return s.getJavaContainerHistoryByID(ctx, siteID, entryID)
	}
	switch q.ResponseMode {
	case "", JavaContainerHistoryResponseAll:
		return s.ListJavaContainerHistory(ctx, siteID, q.Limit)
	case JavaContainerHistoryResponseNone:
		return s.listJavaContainerHistoryMetas(ctx, siteID, q.Limit)
	case JavaContainerHistoryResponseLatest:
		entries, err := s.listJavaContainerHistoryMetas(ctx, siteID, q.Limit)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if !entries[i].HasResponse {
				continue
			}
			raw, rErr := s.getJavaContainerHistoryResponseJSON(ctx, siteID, entries[i].ID)
			if rErr != nil {
				return nil, rErr
			}
			entries[i].Response = raw
			break
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported java container history response mode %q", q.ResponseMode)
	}
}

func (s *Store) getJavaContainerHistoryByID(ctx context.Context, siteID, entryID string) ([]JavaContainerHistoryEntry, error) {
	var (
		item     JavaContainerHistoryEntry
		respJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, action, target_summary, container_type, server_info,
		        total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count,
		        duration_ms, error_message, response_json
		 FROM site_java_container_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.TargetSummary, &item.ContainerType, &item.ServerInfo,
		&item.TotalCount, &item.ServletCount, &item.FilterCount, &item.ListenerCount, &item.ValveCount, &item.SuspiciousCount,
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
			return nil, fmt.Errorf("invalid site_java_container_history response_json for %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(respJSON)
	}
	return []JavaContainerHistoryEntry{item}, nil
}

func (s *Store) listJavaContainerHistoryMetas(ctx context.Context, siteID string, limit int) ([]JavaContainerHistoryEntry, error) {
	if limit <= 0 || limit > MaxJavaContainerHistoryLimit {
		limit = DefaultJavaContainerHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, action, target_summary, container_type, server_info,
		        total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count,
		        duration_ms, error_message, CASE WHEN response_json != '' THEN 1 ELSE 0 END
		 FROM site_java_container_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaContainerHistoryEntry{}
	for rows.Next() {
		var (
			item       JavaContainerHistoryEntry
			hasRespInt int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.TargetSummary, &item.ContainerType, &item.ServerInfo,
			&item.TotalCount, &item.ServletCount, &item.FilterCount, &item.ListenerCount, &item.ValveCount, &item.SuspiciousCount,
			&item.DurationMS, &item.ErrorMessage, &hasRespInt,
		); err != nil {
			return nil, err
		}
		item.HasResponse = hasRespInt != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) getJavaContainerHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var respJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM site_java_container_history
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
		return nil, fmt.Errorf("invalid site_java_container_history response_json for %s", entryID)
	}
	return json.RawMessage(respJSON), nil
}

// ==================== Java Code Exec History (append-only) ====================
