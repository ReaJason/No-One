package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

func marshalActivityDetails(d *ActivityDetails) string {
	if d == nil {
		return ""
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return ""
	}
	return string(raw)
}

func unmarshalActivityDetails(raw string) *ActivityDetails {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var d ActivityDetails
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil
	}
	return &d
}

func escapeLikePattern(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func normalizeSQLiteTimestamp(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	return raw
}

func appendActivityTx(ctx context.Context, tx *sql.Tx, act ActivityEntry) error {
	createdAt := normalizeSQLiteTimestamp(act.CreatedAt)
	detailsJSON := marshalActivityDetails(act.Details)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		act.ID, createdAt, act.ActorType, act.ClientID, act.RequestID, act.Action, act.TargetSiteID, act.TargetPath, act.Decision, act.ResultCode, detailsJSON,
	); err != nil {
		return err
	}
	if _, err := appendCausalAuditTx(ctx, tx, CausalAuditEntry{
		ID:           act.ID,
		TraceID:      traceIDFromRequestID(act.RequestID, act.ID),
		CreatedAt:    createdAt,
		Stage:        "endpoint_exec",
		ActorType:    act.ActorType,
		ClientID:     act.ClientID,
		Action:       act.Action,
		TargetSiteID: act.TargetSiteID,
		TargetPath:   act.TargetPath,
		Decision:     act.Decision,
		ResultCode:   act.ResultCode,
		DetailsJSON:  detailsJSON,
	}); err != nil {
		return err
	}
	return nil
}

func (s *Store) AppendActivity(ctx context.Context, act ActivityEntry) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := appendActivityTx(ctx, tx, act); err != nil {
		return err
	}
	return tx.Commit()
}

type ActivityFilter struct {
	Limit        int
	Offset       int
	Actor        string
	SiteID       string
	Decision     string
	Action       string
	RequestID    string
	Query        string
	HighRiskOnly bool
	From         string
	To           string
}

func buildActivityWhere(f ActivityFilter) (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	if f.Actor != "" {
		where = append(where, "actor_type = ?")
		args = append(args, f.Actor)
	}
	if f.SiteID != "" {
		where = append(where, "target_site_id = ?")
		args = append(args, f.SiteID)
	}
	if f.Decision != "" {
		where = append(where, "decision = ?")
		args = append(args, f.Decision)
	}
	if f.Action != "" {
		if strings.HasSuffix(f.Action, ".*") {
			prefix := strings.TrimSuffix(f.Action, "*")
			where = append(where, `action LIKE ? ESCAPE '\'`)
			args = append(args, escapeLikePattern(prefix)+"%")
		} else {
			where = append(where, "action = ?")
			args = append(args, f.Action)
		}
	}
	if f.RequestID != "" {
		where = append(where, `LOWER(request_id) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLikePattern(strings.ToLower(f.RequestID))+"%")
	}
	if f.Query != "" {
		pat := "%" + escapeLikePattern(strings.ToLower(f.Query)) + "%"
		where = append(where, `(LOWER(request_id) LIKE ? ESCAPE '\' OR LOWER(target_path) LIKE ? ESCAPE '\' OR LOWER(action) LIKE ? ESCAPE '\' OR LOWER(details_json) LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat)
	}
	if f.HighRiskOnly {
		where = append(where, `details_json LIKE '%"high_risk":true%'`)
	}
	if f.From != "" {
		where = append(where, "created_at >= ?")
		args = append(args, normalizeSQLiteTimestamp(f.From))
	}
	if f.To != "" {
		where = append(where, "created_at <= ?")
		args = append(args, normalizeSQLiteTimestamp(f.To))
	}
	return strings.Join(where, " AND "), args
}

func (s *Store) CountActivityFiltered(ctx context.Context, f ActivityFilter) (int, error) {
	whereClause, args := buildActivityWhere(f)
	var total int
	q := `SELECT COUNT(*) FROM activity_log WHERE ` + whereClause
	if err := s.reader().QueryRowContext(ctx, q, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

func scanActivityRows(rows *sql.Rows) ([]ActivityEntry, error) {
	out := []ActivityEntry{}
	for rows.Next() {
		var a ActivityEntry
		var detailsJSON string
		if err := rows.Scan(&a.ID, &a.CreatedAt, &a.ActorType, &a.ClientID, &a.RequestID, &a.Action, &a.TargetSiteID, &a.TargetPath, &a.Decision, &a.ResultCode, &detailsJSON); err != nil {
			return nil, err
		}
		a.Details = unmarshalActivityDetails(detailsJSON)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) queryActivityFiltered(ctx context.Context, f ActivityFilter, limit, offset int) ([]ActivityEntry, error) {
	whereClause, args := buildActivityWhere(f)
	args = append(args, limit, offset)
	q := `SELECT id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json
		 FROM activity_log WHERE ` + whereClause + ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`
	rows, err := s.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanActivityRows(rows)
}

func (s *Store) ListActivityFiltered(ctx context.Context, f ActivityFilter) ([]ActivityEntry, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	return s.queryActivityFiltered(ctx, f, limit, max(f.Offset, 0))
}

func (s *Store) ListActivityExport(ctx context.Context, f ActivityFilter, maxRows int) ([]ActivityEntry, bool, error) {
	if maxRows <= 0 {
		maxRows = 10000
	}
	items, err := s.queryActivityFiltered(ctx, f, maxRows+1, 0)
	if err != nil {
		return nil, false, err
	}
	if len(items) > maxRows {
		return items[:maxRows], true, nil
	}
	return items, false, nil
}

func (s *Store) ListActivityActions(ctx context.Context) ([]string, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT DISTINCT action FROM activity_log ORDER BY action ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			return nil, err
		}
		if action != "" {
			out = append(out, action)
		}
	}
	return out, rows.Err()
}
