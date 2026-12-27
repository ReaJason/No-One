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

const DefaultHTTPRepeaterHistoryLimit = 50

type HTTPRepeaterHistoryResponseMode string

const (
	HTTPRepeaterHistoryResponseAll    HTTPRepeaterHistoryResponseMode = "all"
	HTTPRepeaterHistoryResponseLatest HTTPRepeaterHistoryResponseMode = "latest"
	HTTPRepeaterHistoryResponseNone   HTTPRepeaterHistoryResponseMode = "none"
)

type HTTPRepeaterHistoryQuery struct {
	Limit        int
	EntryID      string
	ResponseMode HTTPRepeaterHistoryResponseMode
}

type HTTPRepeaterHistoryEntry struct {
	ID           string          `json:"id"`
	SiteID       string          `json:"site_id"`
	CreatedAt    string          `json:"created_at"`
	Method       string          `json:"method"`
	URL          string          `json:"url"`
	StatusCode   *int            `json:"status_code,omitempty"`
	StatusText   string          `json:"status_text,omitempty"`
	DurationMS   *int64          `json:"duration_ms,omitempty"`
	BodySize     *int            `json:"body_size,omitempty"`
	ErrorCode    string          `json:"error_code,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
	Draft        json.RawMessage `json:"draft"`
	HasResponse  bool            `json:"has_response"`
	Response     json.RawMessage `json:"response,omitempty"`
}

func (s *Store) ListHTTPRepeaterHistory(ctx context.Context, siteID string, limit int) ([]HTTPRepeaterHistoryEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = DefaultHTTPRepeaterHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, method, url, status_code, status_text, duration_ms, body_size, error_code, error_message, draft_json, response_json
		 FROM http_repeater_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []HTTPRepeaterHistoryEntry{}
	for rows.Next() {
		var (
			item         HTTPRepeaterHistoryEntry
			statusCode   sql.NullInt64
			durationMS   sql.NullInt64
			bodySize     sql.NullInt64
			draftJSON    string
			responseJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Method, &item.URL,
			&statusCode, &item.StatusText, &durationMS, &bodySize, &item.ErrorCode, &item.ErrorMessage, &draftJSON, &responseJSON,
		); err != nil {
			return nil, err
		}
		if statusCode.Valid {
			v := int(statusCode.Int64)
			item.StatusCode = &v
		}
		if durationMS.Valid {
			v := durationMS.Int64
			item.DurationMS = &v
		}
		if bodySize.Valid {
			v := int(bodySize.Int64)
			item.BodySize = &v
		}
		if !json.Valid([]byte(draftJSON)) {
			return nil, fmt.Errorf("invalid http_repeater_history draft_json for entry %s", item.ID)
		}
		item.Draft = json.RawMessage(draftJSON)
		if responseJSON != "" {
			if !json.Valid([]byte(responseJSON)) {
				return nil, fmt.Errorf("invalid http_repeater_history response_json for entry %s", item.ID)
			}
			item.HasResponse = true
			item.Response = json.RawMessage(responseJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryHTTPRepeaterHistory(ctx context.Context, siteID string, q HTTPRepeaterHistoryQuery) ([]HTTPRepeaterHistoryEntry, error) {
	entryID := strings.TrimSpace(q.EntryID)
	if entryID != "" {
		return s.getHTTPRepeaterHistoryByID(ctx, siteID, entryID)
	}
	switch q.ResponseMode {
	case "", HTTPRepeaterHistoryResponseAll:
		return s.ListHTTPRepeaterHistory(ctx, siteID, q.Limit)
	case HTTPRepeaterHistoryResponseNone:
		return s.listHTTPRepeaterHistoryMetas(ctx, siteID, q.Limit)
	case HTTPRepeaterHistoryResponseLatest:
		entries, err := s.listHTTPRepeaterHistoryMetas(ctx, siteID, q.Limit)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if !entries[i].HasResponse {
				continue
			}
			raw, rErr := s.getHTTPRepeaterHistoryResponseJSON(ctx, siteID, entries[i].ID)
			if rErr != nil {
				return nil, rErr
			}
			entries[i].Response = raw
			break
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported http repeater history response mode %q", q.ResponseMode)
	}
}

func (s *Store) getHTTPRepeaterHistoryByID(ctx context.Context, siteID, entryID string) ([]HTTPRepeaterHistoryEntry, error) {
	var (
		item         HTTPRepeaterHistoryEntry
		statusCode   sql.NullInt64
		durationMS   sql.NullInt64
		bodySize     sql.NullInt64
		draftJSON    string
		responseJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, method, url, status_code, status_text, duration_ms, body_size, error_code, error_message, draft_json, response_json
		 FROM http_repeater_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Method, &item.URL,
		&statusCode, &item.StatusText, &durationMS, &bodySize, &item.ErrorCode, &item.ErrorMessage, &draftJSON, &responseJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if statusCode.Valid {
		v := int(statusCode.Int64)
		item.StatusCode = &v
	}
	if durationMS.Valid {
		v := durationMS.Int64
		item.DurationMS = &v
	}
	if bodySize.Valid {
		v := int(bodySize.Int64)
		item.BodySize = &v
	}
	if !json.Valid([]byte(draftJSON)) {
		return nil, fmt.Errorf("invalid http_repeater_history draft_json for entry %s", item.ID)
	}
	item.Draft = json.RawMessage(draftJSON)
	if responseJSON != "" {
		if !json.Valid([]byte(responseJSON)) {
			return nil, fmt.Errorf("invalid http_repeater_history response_json for entry %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(responseJSON)
	}
	return []HTTPRepeaterHistoryEntry{item}, nil
}

func (s *Store) listHTTPRepeaterHistoryMetas(ctx context.Context, siteID string, limit int) ([]HTTPRepeaterHistoryEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = DefaultHTTPRepeaterHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, method, url, status_code, status_text, duration_ms, body_size, error_code, error_message, draft_json, CASE WHEN response_json != '' THEN 1 ELSE 0 END
		 FROM http_repeater_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []HTTPRepeaterHistoryEntry{}
	for rows.Next() {
		var (
			item       HTTPRepeaterHistoryEntry
			statusCode sql.NullInt64
			durationMS sql.NullInt64
			bodySize   sql.NullInt64
			draftJSON  string
			hasRespInt int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Method, &item.URL,
			&statusCode, &item.StatusText, &durationMS, &bodySize, &item.ErrorCode, &item.ErrorMessage, &draftJSON, &hasRespInt,
		); err != nil {
			return nil, err
		}
		if statusCode.Valid {
			v := int(statusCode.Int64)
			item.StatusCode = &v
		}
		if durationMS.Valid {
			v := durationMS.Int64
			item.DurationMS = &v
		}
		if bodySize.Valid {
			v := int(bodySize.Int64)
			item.BodySize = &v
		}
		if !json.Valid([]byte(draftJSON)) {
			return nil, fmt.Errorf("invalid http_repeater_history draft_json for entry %s", item.ID)
		}
		item.Draft = json.RawMessage(draftJSON)
		item.HasResponse = hasRespInt != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) getHTTPRepeaterHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var responseJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM http_repeater_history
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
		return nil, fmt.Errorf("invalid http_repeater_history response_json for entry %s", entryID)
	}
	return json.RawMessage(responseJSON), nil
}

func (s *Store) AppendHTTPRepeaterHistory(ctx context.Context, entry HTTPRepeaterHistoryEntry, maxPerSite int) (*HTTPRepeaterHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" {
		return nil, fmt.Errorf("http repeater history entry id is required")
	}
	if strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("http repeater history site_id is required")
	}
	if !json.Valid(entry.Draft) {
		return nil, fmt.Errorf("http repeater history draft must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("http repeater history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > 200 {
		maxPerSite = DefaultHTTPRepeaterHistoryLimit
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

	var statusVal any
	if entry.StatusCode != nil {
		statusVal = *entry.StatusCode
	}
	var durVal any
	if entry.DurationMS != nil {
		durVal = *entry.DurationMS
	}
	var sizeVal any
	if entry.BodySize != nil {
		sizeVal = *entry.BodySize
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO http_repeater_history
		 (id, site_id, created_at, method, url, status_code, status_text, duration_ms, body_size, error_code, error_message, draft_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Method, entry.URL,
		statusVal, entry.StatusText, durVal, sizeVal, entry.ErrorCode, entry.ErrorMessage, string(entry.Draft), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM http_repeater_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM http_repeater_history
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
