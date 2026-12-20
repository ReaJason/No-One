package dbmanager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"noone/internal/store"
)

func newDBID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func nowTimestamp() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// BuildResultPreviewJSON serializes a bounded (<= 256 KiB) preview of a QueryResult for offline replay.
func BuildResultPreviewJSON(res *QueryResult) json.RawMessage {
	if res == nil {
		return nil
	}
	preview := struct {
		Kind         string            `json:"kind"`
		Columns      []ColumnMeta      `json:"columns,omitempty"`
		Rows         [][]any           `json:"rows,omitempty"`
		RowCount     int               `json:"row_count"`
		AffectedRows int64             `json:"affected_rows"`
		Truncated    bool              `json:"truncated,omitempty"`
		ElapsedMS    int64             `json:"elapsed_ms"`
		RawText      string            `json:"raw_text,omitempty"`
		Results      []StatementResult `json:"results,omitempty"`
	}{
		Kind:         res.Kind,
		Columns:      res.Columns,
		Rows:         res.Rows,
		RowCount:     res.RowCount,
		AffectedRows: res.AffectedRows,
		Truncated:    res.Truncated,
		ElapsedMS:    res.ElapsedMS,
		RawText:      res.RawText,
	}

	raw, err := json.Marshal(preview)
	if err == nil && len(raw) <= store.MaxDatabasePreviewBytes {
		return json.RawMessage(raw)
	}

	// Trim rows until preview fits within 256 KiB.
	if len(preview.Rows) > 0 {
		lo, hi := 0, len(preview.Rows)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			candidate := preview
			candidate.Rows = preview.Rows[:mid]
			candidate.Truncated = true
			b, mErr := json.Marshal(candidate)
			if mErr == nil && len(b) <= store.MaxDatabasePreviewBytes {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		preview.Rows = preview.Rows[:lo]
		preview.Truncated = true
		if b, mErr := json.Marshal(preview); mErr == nil && len(b) <= store.MaxDatabasePreviewBytes {
			return json.RawMessage(b)
		}
	}

	// Trim raw text if needed.
	if len(preview.RawText) > 32768 {
		preview.RawText = preview.RawText[:32768]
		preview.Truncated = true
		if b, mErr := json.Marshal(preview); mErr == nil && len(b) <= store.MaxDatabasePreviewBytes {
			return json.RawMessage(b)
		}
	}

	// Final fallback: metadata-only preview.
	preview.Rows = nil
	preview.RawText = ""
	preview.Truncated = true
	if b, mErr := json.Marshal(preview); mErr == nil && len(b) <= store.MaxDatabasePreviewBytes {
		return json.RawMessage(b)
	}
	return nil
}

func (m *Manager) recordQueryHistory(
	ctx context.Context,
	siteID string,
	conn *Connection,
	sqlText string,
	kind string,
	res *QueryResult,
	execErr error,
	elapsedMS int64,
) string {
	if m.store == nil {
		return ""
	}
	entry := store.DatabaseQueryHistoryEntry{
		ID:         newDBID("dbhist"),
		SiteID:     siteID,
		SQLText:    sqlText,
		Kind:       kind,
		Status:     "succeeded",
		ElapsedMS:  elapsedMS,
		ExecutedAt: nowTimestamp(),
	}
	if conn != nil {
		entry.ConnectionID = conn.ID
		entry.ConnectionName = conn.Name
		entry.Engine = conn.Engine
	}
	if res != nil {
		if res.Kind != "" {
			entry.Kind = res.Kind
		}
		entry.RowCount = res.RowCount
		entry.AffectedRows = res.AffectedRows
		entry.Truncated = res.Truncated
		if res.ElapsedMS > 0 {
			entry.ElapsedMS = res.ElapsedMS
		}
		entry.ResultPreviewJSON = BuildResultPreviewJSON(res)
	}
	if execErr != nil {
		entry.Status = "failed"
		if dbErr, ok := errors.AsType[*Error](execErr); ok {
			entry.ErrorCode = dbErr.Code
			entry.ErrorMessage = dbErr.Message
			entry.SQLState = dbErr.SQLState
			entry.VendorCode = dbErr.VendorCode
		} else {
			entry.ErrorCode = CodeExecFailed
			entry.ErrorMessage = execErr.Error()
		}
	}
	saved, err := m.store.AppendDatabaseQueryHistory(ctx, entry, store.DefaultDatabaseHistoryLimit)
	if err != nil {
		return ""
	}
	return saved.ID
}

func (m *Manager) ListHistory(ctx context.Context, siteID string, filter store.DatabaseQueryHistoryFilter) ([]store.DatabaseQueryHistoryEntry, error) {
	return m.store.ListDatabaseQueryHistory(ctx, siteID, filter)
}

func (m *Manager) DeleteHistoryEntry(ctx context.Context, siteID, entryID string) error {
	return m.store.DeleteDatabaseQueryHistoryEntry(ctx, siteID, entryID)
}

func (m *Manager) ClearHistory(ctx context.Context, siteID string) (int64, error) {
	return m.store.ClearDatabaseQueryHistory(ctx, siteID)
}

func sanitizeExportFileName(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " ._")
	if out == "" {
		return "export"
	}
	return out
}
