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

const dotNetContainerHistoryColumns = `id, site_id, created_at, action, target_summary,
	container_type, server_info, total_count, http_module_count, http_handler_count,
	http_handler_factory_count, mvc_route_count, mvc_controller_count, mvc_action_count,
	mvc_filter_count, virtual_path_provider_count, middleware_count, endpoint_count,
	startup_filter_count, suspicious_count`

func (s *Store) AppendDotNetContainerHistory(
	ctx context.Context,
	entry DotNetContainerHistoryEntry,
	maxPerSite int,
) (*DotNetContainerHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("dotnet container history id and site_id are required")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("dotnet container history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxDotNetContainerHistoryLimit {
		maxPerSite = DefaultDotNetContainerHistoryLimit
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
		`INSERT INTO site_dotnet_container_history
		 (id, site_id, created_at, action, target_summary, container_type, server_info,
		  total_count, http_module_count, http_handler_count, http_handler_factory_count,
		  mvc_route_count, mvc_controller_count, mvc_action_count, mvc_filter_count,
		  virtual_path_provider_count, middleware_count, endpoint_count, startup_filter_count,
		  suspicious_count, duration_ms, error_message, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Action, entry.TargetSummary,
		entry.ContainerType, entry.ServerInfo, entry.TotalCount, entry.HTTPModuleCount,
		entry.HTTPHandlerCount, entry.HTTPHandlerFactoryCount, entry.MVCRouteCount,
		entry.MVCControllerCount, entry.MVCActionCount, entry.MVCFilterCount,
		entry.VirtualPathProviderCount, entry.MiddlewareCount, entry.EndpointCount,
		entry.StartupFilterCount, entry.SuspiciousCount, entry.DurationMS,
		entry.ErrorMessage, string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_dotnet_container_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_dotnet_container_history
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

func (s *Store) ListDotNetContainerHistory(
	ctx context.Context,
	siteID string,
	limit int,
) ([]DotNetContainerHistoryEntry, error) {
	if limit <= 0 || limit > MaxDotNetContainerHistoryLimit {
		limit = DefaultDotNetContainerHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+dotNetContainerHistoryColumns+`,
		        duration_ms, error_message, response_json
		 FROM site_dotnet_container_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DotNetContainerHistoryEntry{}
	for rows.Next() {
		item, responseJSON, err := scanDotNetContainerHistory(rows)
		if err != nil {
			return nil, err
		}
		if err := assignDotNetContainerResponse(&item, responseJSON); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryDotNetContainerHistory(
	ctx context.Context,
	siteID string,
	q DotNetContainerHistoryQuery,
) ([]DotNetContainerHistoryEntry, error) {
	if entryID := strings.TrimSpace(q.EntryID); entryID != "" {
		return s.getDotNetContainerHistoryByID(ctx, siteID, entryID)
	}
	switch q.ResponseMode {
	case "", DotNetContainerHistoryResponseAll:
		return s.ListDotNetContainerHistory(ctx, siteID, q.Limit)
	case DotNetContainerHistoryResponseNone:
		return s.listDotNetContainerHistoryMetas(ctx, siteID, q.Limit)
	case DotNetContainerHistoryResponseLatest:
		entries, err := s.listDotNetContainerHistoryMetas(ctx, siteID, q.Limit)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if !entries[i].HasResponse {
				continue
			}
			raw, err := s.getDotNetContainerHistoryResponseJSON(ctx, siteID, entries[i].ID)
			if err != nil {
				return nil, err
			}
			entries[i].Response = raw
			break
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported dotnet container history response mode %q", q.ResponseMode)
	}
}

func (s *Store) getDotNetContainerHistoryByID(
	ctx context.Context,
	siteID, entryID string,
) ([]DotNetContainerHistoryEntry, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT `+dotNetContainerHistoryColumns+`,
		        duration_ms, error_message, response_json
		 FROM site_dotnet_container_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	)
	item, responseJSON, err := scanDotNetContainerHistory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := assignDotNetContainerResponse(&item, responseJSON); err != nil {
		return nil, err
	}
	return []DotNetContainerHistoryEntry{item}, nil
}

func (s *Store) listDotNetContainerHistoryMetas(
	ctx context.Context,
	siteID string,
	limit int,
) ([]DotNetContainerHistoryEntry, error) {
	if limit <= 0 || limit > MaxDotNetContainerHistoryLimit {
		limit = DefaultDotNetContainerHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+dotNetContainerHistoryColumns+`,
		        duration_ms, error_message, CASE WHEN response_json != '' THEN 1 ELSE 0 END
		 FROM site_dotnet_container_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DotNetContainerHistoryEntry{}
	for rows.Next() {
		var item DotNetContainerHistoryEntry
		var hasResponse int
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.TargetSummary,
			&item.ContainerType, &item.ServerInfo, &item.TotalCount, &item.HTTPModuleCount,
			&item.HTTPHandlerCount, &item.HTTPHandlerFactoryCount, &item.MVCRouteCount,
			&item.MVCControllerCount, &item.MVCActionCount, &item.MVCFilterCount,
			&item.VirtualPathProviderCount, &item.MiddlewareCount, &item.EndpointCount,
			&item.StartupFilterCount, &item.SuspiciousCount, &item.DurationMS,
			&item.ErrorMessage, &hasResponse,
		); err != nil {
			return nil, err
		}
		item.HasResponse = hasResponse != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) getDotNetContainerHistoryResponseJSON(
	ctx context.Context,
	siteID, entryID string,
) (json.RawMessage, error) {
	var responseJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM site_dotnet_container_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(&responseJSON)
	if err != nil {
		return nil, err
	}
	if responseJSON == "" {
		return nil, nil
	}
	if !json.Valid([]byte(responseJSON)) {
		return nil, fmt.Errorf("invalid site_dotnet_container_history response_json for %s", entryID)
	}
	return json.RawMessage(responseJSON), nil
}

func scanDotNetContainerHistory(scanner rowScanner) (DotNetContainerHistoryEntry, string, error) {
	var item DotNetContainerHistoryEntry
	var responseJSON string
	err := scanner.Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.TargetSummary,
		&item.ContainerType, &item.ServerInfo, &item.TotalCount, &item.HTTPModuleCount,
		&item.HTTPHandlerCount, &item.HTTPHandlerFactoryCount, &item.MVCRouteCount,
		&item.MVCControllerCount, &item.MVCActionCount, &item.MVCFilterCount,
		&item.VirtualPathProviderCount, &item.MiddlewareCount, &item.EndpointCount,
		&item.StartupFilterCount, &item.SuspiciousCount, &item.DurationMS,
		&item.ErrorMessage, &responseJSON,
	)
	return item, responseJSON, err
}

func assignDotNetContainerResponse(item *DotNetContainerHistoryEntry, raw string) error {
	if raw == "" {
		return nil
	}
	if !json.Valid([]byte(raw)) {
		return fmt.Errorf("invalid site_dotnet_container_history response_json for %s", item.ID)
	}
	item.HasResponse = true
	item.Response = json.RawMessage(raw)
	return nil
}
