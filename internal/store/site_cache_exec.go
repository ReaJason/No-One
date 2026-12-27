package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func (s *Store) AppendJavaExecHistory(ctx context.Context, entry JavaExecHistoryEntry, maxPerSite int) (*JavaExecHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("java exec history id and site_id are required")
	}
	if len(entry.Request) > 0 && !json.Valid(entry.Request) {
		return nil, fmt.Errorf("java exec history request must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("java exec history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxJavaExecHistoryLimit {
		maxPerSite = DefaultJavaExecHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Source) == "" {
		entry.Source = "java_exec"
	}
	if strings.TrimSpace(entry.Status) == "" {
		if entry.ErrorCode != "" || entry.ErrorMessage != "" {
			entry.Status = "error"
		} else {
			entry.Status = "ok"
		}
	}
	cacheHitInt := 0
	if entry.CacheHit {
		cacheHitInt = 1
	}
	truncInt := 0
	if entry.Truncated {
		truncInt = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_java_exec_history
		 (id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
		  run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
		  error_code, error_message, request_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Panel, entry.Action, entry.Source,
		entry.PluginID, entry.LayerID, entry.PluginVer, entry.RunID, entry.HostID, entry.Status,
		entry.TargetSummary, cacheHitInt, entry.DurationMS, truncInt,
		entry.ErrorCode, entry.ErrorMessage, string(entry.Request), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_java_exec_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_java_exec_history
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

func (s *Store) ListJavaExecHistory(ctx context.Context, siteID string, q JavaExecHistoryQuery) ([]JavaExecHistoryEntry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultJavaExecHistoryLimit
	}
	if limit > MaxJavaExecHistoryLimit {
		limit = MaxJavaExecHistoryLimit
	}
	inc := strings.ToLower(strings.TrimSpace(q.IncludeResponse))
	if inc == "" {
		inc = "all"
	}
	panel := strings.ToLower(strings.TrimSpace(q.Panel))

	var (
		rows *sql.Rows
		err  error
	)
	if panel != "" {
		rows, err = s.reader().QueryContext(ctx,
			`SELECT id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
			        run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
			        error_code, error_message, request_json, response_json
			 FROM site_java_exec_history
			 WHERE site_id = ? AND panel = ?
			 ORDER BY created_at DESC, id DESC
			 LIMIT ?`,
			siteID, panel, limit,
		)
	} else {
		rows, err = s.reader().QueryContext(ctx,
			`SELECT id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
			        run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
			        error_code, error_message, request_json, response_json
			 FROM site_java_exec_history
			 WHERE site_id = ?
			 ORDER BY created_at DESC, id DESC
			 LIMIT ?`,
			siteID, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaExecHistoryEntry{}
	idx := 0
	for rows.Next() {
		var (
			item        JavaExecHistoryEntry
			cacheHitInt int
			truncInt    int
			reqJSON     string
			respJSON    string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Panel, &item.Action, &item.Source,
			&item.PluginID, &item.LayerID, &item.PluginVer, &item.RunID, &item.HostID, &item.Status,
			&item.TargetSummary, &cacheHitInt, &item.DurationMS, &truncInt,
			&item.ErrorCode, &item.ErrorMessage, &reqJSON, &respJSON,
		); err != nil {
			return nil, err
		}
		item.CacheHit = cacheHitInt != 0
		item.Truncated = truncInt != 0
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_java_exec_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		includeThisResp := inc == "all" || (inc == "latest" && idx == 0)
		if includeThisResp && respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_java_exec_history response_json for %s", item.ID)
			}
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
		idx++
	}
	return out, rows.Err()
}

// ==================== .NET Code Exec History (append-only) ====================

func (s *Store) AppendDotNetExecHistory(ctx context.Context, entry DotNetExecHistoryEntry, maxPerSite int) (*DotNetExecHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("dotnet exec history id and site_id are required")
	}
	if len(entry.Request) > 0 && !json.Valid(entry.Request) {
		return nil, fmt.Errorf("dotnet exec history request must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("dotnet exec history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxDotNetExecHistoryLimit {
		maxPerSite = DefaultDotNetExecHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Source) == "" {
		entry.Source = "dotnet_exec"
	}
	if strings.TrimSpace(entry.Status) == "" {
		if entry.ErrorCode != "" || entry.ErrorMessage != "" {
			entry.Status = "error"
		} else {
			entry.Status = "ok"
		}
	}
	cacheHitInt := 0
	if entry.CacheHit {
		cacheHitInt = 1
	}
	truncInt := 0
	if entry.Truncated {
		truncInt = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_dotnet_exec_history
		 (id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
		  run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
		  error_code, error_message, request_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Panel, entry.Action, entry.Source,
		entry.PluginID, entry.LayerID, entry.PluginVer, entry.RunID, entry.HostID, entry.Status,
		entry.TargetSummary, cacheHitInt, entry.DurationMS, truncInt,
		entry.ErrorCode, entry.ErrorMessage, string(entry.Request), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_dotnet_exec_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_dotnet_exec_history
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

func (s *Store) ListDotNetExecHistory(ctx context.Context, siteID string, q DotNetExecHistoryQuery) ([]DotNetExecHistoryEntry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultDotNetExecHistoryLimit
	}
	if limit > MaxDotNetExecHistoryLimit {
		limit = MaxDotNetExecHistoryLimit
	}
	inc := strings.ToLower(strings.TrimSpace(q.IncludeResponse))
	if inc == "" {
		inc = "all"
	}
	panel := strings.ToLower(strings.TrimSpace(q.Panel))
	statusFilter := strings.ToLower(strings.TrimSpace(q.Status))
	entryID := strings.TrimSpace(q.EntryID)

	conds := []string{"site_id = ?"}
	args := []any{siteID}
	if entryID != "" {
		conds = append(conds, "id = ?")
		args = append(args, entryID)
	}
	if panel != "" {
		conds = append(conds, "panel = ?")
		args = append(args, panel)
	}
	if statusFilter != "" {
		conds = append(conds, "status = ?")
		args = append(args, statusFilter)
	}
	args = append(args, limit)

	// #nosec G201 -- WHERE clauses are static column checks with bound parameters.
	querySQL := `SELECT id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
	        run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
	        error_code, error_message, request_json, response_json
	 FROM site_dotnet_exec_history
	 WHERE ` + strings.Join(conds, " AND ") + `
	 ORDER BY created_at DESC, id DESC
	 LIMIT ?`

	rows, err := s.reader().QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DotNetExecHistoryEntry{}
	idx := 0
	for rows.Next() {
		var (
			item        DotNetExecHistoryEntry
			cacheHitInt int
			truncInt    int
			reqJSON     string
			respJSON    string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Panel, &item.Action, &item.Source,
			&item.PluginID, &item.LayerID, &item.PluginVer, &item.RunID, &item.HostID, &item.Status,
			&item.TargetSummary, &cacheHitInt, &item.DurationMS, &truncInt,
			&item.ErrorCode, &item.ErrorMessage, &reqJSON, &respJSON,
		); err != nil {
			return nil, err
		}
		item.CacheHit = cacheHitInt != 0
		item.Truncated = truncInt != 0
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_dotnet_exec_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		includeThisResp := entryID != "" || inc == "all" || (inc == "latest" && idx == 0)
		if includeThisResp && respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_dotnet_exec_history response_json for %s", item.ID)
			}
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
		idx++
	}
	return out, rows.Err()
}

// ==================== Java Inspector History (append-only) ====================

func (s *Store) AppendJavaInspectorHistory(ctx context.Context, entry JavaInspectorHistoryEntry, maxPerSite int) (*JavaInspectorHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("java inspector history id and site_id are required")
	}
	if len(entry.Request) > 0 && !json.Valid(entry.Request) {
		return nil, fmt.Errorf("java inspector history request must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("java inspector history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxJavaInspectorHistoryLimit {
		maxPerSite = DefaultJavaInspectorHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Status) == "" {
		if entry.ErrorCode != "" || entry.ErrorMessage != "" {
			entry.Status = "error"
		} else {
			entry.Status = "ok"
		}
	}
	cacheHitInt := 0
	if entry.CacheHit {
		cacheHitInt = 1
	}
	truncInt := 0
	if entry.Truncated {
		truncInt = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_java_inspector_history
		 (id, site_id, created_at, panel, action, plugin_id, layer_id, plugin_ver,
		  run_id, status, target_summary, cache_hit, duration_ms, truncated,
		  truncated_reason, error_code, error_message, request_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Panel, entry.Action,
		entry.PluginID, entry.LayerID, entry.PluginVer, entry.RunID, entry.Status,
		entry.TargetSummary, cacheHitInt, entry.DurationMS, truncInt,
		entry.TruncatedReason, entry.ErrorCode, entry.ErrorMessage,
		string(entry.Request), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_java_inspector_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_java_inspector_history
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

func (s *Store) ListJavaInspectorHistory(ctx context.Context, siteID string, q JavaInspectorHistoryQuery) ([]JavaInspectorHistoryEntry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultJavaInspectorHistoryLimit
	}
	if limit > MaxJavaInspectorHistoryLimit {
		limit = MaxJavaInspectorHistoryLimit
	}
	inc := strings.ToLower(strings.TrimSpace(q.IncludeResponse))
	if inc == "" {
		inc = "all"
	}
	panel := strings.ToLower(strings.TrimSpace(q.Panel))
	action := strings.ToLower(strings.TrimSpace(q.Action))
	entryID := strings.TrimSpace(q.EntryID)

	var conds []string
	args := []any{siteID}
	conds = append(conds, "site_id = ?")
	if entryID != "" {
		conds = append(conds, "id = ?")
		args = append(args, entryID)
	}
	if panel != "" {
		conds = append(conds, "panel = ?")
		args = append(args, panel)
	}
	if action != "" {
		conds = append(conds, "action = ?")
		args = append(args, action)
	}
	args = append(args, limit)
	// #nosec G201 -- WHERE clauses are static column checks with bound parameters.
	query := `SELECT id, site_id, created_at, panel, action, plugin_id, layer_id, plugin_ver,
		        run_id, status, target_summary, cache_hit, duration_ms, truncated,
		        truncated_reason, error_code, error_message, request_json, response_json
		 FROM site_java_inspector_history
		 WHERE ` + strings.Join(conds, " AND ") + `
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`

	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaInspectorHistoryEntry{}
	idx := 0
	for rows.Next() {
		var (
			item        JavaInspectorHistoryEntry
			cacheHitInt int
			truncInt    int
			reqJSON     string
			respJSON    string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Panel, &item.Action,
			&item.PluginID, &item.LayerID, &item.PluginVer, &item.RunID, &item.Status,
			&item.TargetSummary, &cacheHitInt, &item.DurationMS, &truncInt,
			&item.TruncatedReason, &item.ErrorCode, &item.ErrorMessage, &reqJSON, &respJSON,
		); err != nil {
			return nil, err
		}
		item.CacheHit = cacheHitInt != 0
		item.Truncated = truncInt != 0
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_java_inspector_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		includeThisResp := entryID != "" || inc == "all" || (inc == "latest" && idx == 0)
		if includeThisResp && respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_java_inspector_history response_json for %s", item.ID)
			}
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
		idx++
	}
	return out, rows.Err()
}

// ==================== Aggregated Cache Summary ====================
