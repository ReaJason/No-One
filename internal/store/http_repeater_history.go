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
		item, err := scanHTTPRepeaterHistoryRow(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryHTTPRepeaterHistory(ctx context.Context, siteID string, q HTTPRepeaterHistoryQuery) ([]HTTPRepeaterHistoryEntry, error) {
	return queryHistoryByResponseMode(ctx, historyQueryConfig[HTTPRepeaterHistoryEntry]{
		entryID:      q.EntryID,
		limit:        q.Limit,
		responseMode: string(q.ResponseMode),
		modeLabel:    "http repeater history",
		getByID: func(ctx context.Context, entryID string) ([]HTTPRepeaterHistoryEntry, error) {
			return s.getHTTPRepeaterHistoryByID(ctx, siteID, entryID)
		},
		listAll: func(ctx context.Context, limit int) ([]HTTPRepeaterHistoryEntry, error) {
			return s.ListHTTPRepeaterHistory(ctx, siteID, limit)
		},
		listMetas: func(ctx context.Context, limit int) ([]HTTPRepeaterHistoryEntry, error) {
			return s.listHTTPRepeaterHistoryMetas(ctx, siteID, limit)
		},
		hasResponse: func(item *HTTPRepeaterHistoryEntry) bool { return item.HasResponse },
		entryIDOf:   func(item *HTTPRepeaterHistoryEntry) string { return item.ID },
		loadResponse: func(ctx context.Context, entryID string) (json.RawMessage, error) {
			return s.getHistoryResponseJSON(ctx, historySpecHTTPRepeater, siteID, entryID)
		},
		setResponse: func(item *HTTPRepeaterHistoryEntry, raw json.RawMessage) { item.Response = raw },
	})
}

func (s *Store) getHTTPRepeaterHistoryByID(ctx context.Context, siteID, entryID string) ([]HTTPRepeaterHistoryEntry, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, method, url, status_code, status_text, duration_ms, body_size, error_code, error_message, draft_json, response_json
		 FROM http_repeater_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	)
	item, err := scanHTTPRepeaterHistoryRow(row, false)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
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
		item, err := scanHTTPRepeaterHistoryRow(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanHTTPRepeaterHistoryRow(sc rowScanner, metaOnly bool) (HTTPRepeaterHistoryEntry, error) {
	var (
		item         HTTPRepeaterHistoryEntry
		statusCode   sql.NullInt64
		durationMS   sql.NullInt64
		bodySize     sql.NullInt64
		draftJSON    string
		responseJSON string
		hasRespInt   int
	)
	var tailDest any = &responseJSON
	if metaOnly {
		tailDest = &hasRespInt
	}
	if err := sc.Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Method, &item.URL,
		&statusCode, &item.StatusText, &durationMS, &bodySize, &item.ErrorCode, &item.ErrorMessage, &draftJSON, tailDest,
	); err != nil {
		return HTTPRepeaterHistoryEntry{}, err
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
		return HTTPRepeaterHistoryEntry{}, fmt.Errorf("invalid http_repeater_history draft_json for entry %s", item.ID)
	}
	item.Draft = json.RawMessage(draftJSON)
	if metaOnly {
		item.HasResponse = hasRespInt != 0
		return item, nil
	}
	if responseJSON != "" {
		if !json.Valid([]byte(responseJSON)) {
			return HTTPRepeaterHistoryEntry{}, fmt.Errorf("invalid http_repeater_history response_json for entry %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(responseJSON)
	}
	return item, nil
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

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO http_repeater_history
			 (id, site_id, created_at, method, url, status_code, status_text, duration_ms, body_size, error_code, error_message, draft_json, response_json)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			entry.ID, entry.SiteID, entry.CreatedAt, entry.Method, entry.URL,
			statusVal, entry.StatusText, durVal, sizeVal, entry.ErrorCode, entry.ErrorMessage, string(entry.Draft), string(entry.Response),
		); err != nil {
			return err
		}
		return pruneSiteHistoryTx(ctx, tx, historySpecHTTPRepeater, entry.SiteID, maxPerSite)
	}); err != nil {
		return nil, err
	}
	return &entry, nil
}
