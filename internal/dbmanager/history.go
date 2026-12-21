package dbmanager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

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
	var copiedResults []StatementResult
	if len(res.Results) > 0 {
		copiedResults = make([]StatementResult, len(res.Results))
		copy(copiedResults, res.Results)
	}
	preview := struct {
		Kind            string            `json:"kind"`
		Columns         []ColumnMeta      `json:"columns,omitempty"`
		Rows            [][]any           `json:"rows,omitempty"`
		RowCount        int               `json:"row_count"`
		AffectedRows    int64             `json:"affected_rows"`
		HasMore         bool              `json:"has_more,omitempty"`
		Truncated       bool              `json:"truncated,omitempty"`
		BudgetExhausted bool              `json:"budget_exhausted,omitempty"`
		ElapsedMS       int64             `json:"elapsed_ms"`
		RawText         string            `json:"raw_text,omitempty"`
		Results         []StatementResult `json:"results,omitempty"`
	}{
		Kind:            res.Kind,
		Columns:         res.Columns,
		Rows:            res.Rows,
		RowCount:        res.RowCount,
		AffectedRows:    res.AffectedRows,
		HasMore:         res.HasMore,
		Truncated:       res.Truncated,
		BudgetExhausted: res.BudgetExhausted,
		ElapsedMS:       res.ElapsedMS,
		RawText:         res.RawText,
		Results:         copiedResults,
	}

	raw, err := json.Marshal(preview)
	if err == nil && len(raw) <= store.MaxDatabasePreviewBytes {
		return json.RawMessage(raw)
	}

	// Trim top-level rows until preview fits within 256 KiB.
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

	// Trim rows across multi-statement sub-results so each statement keeps a fair bounded slice.
	if len(preview.Results) > 0 {
		maxSubRows := 0
		for _, sub := range preview.Results {
			if len(sub.Rows) > maxSubRows {
				maxSubRows = len(sub.Rows)
			}
		}
		if maxSubRows > 0 {
			lo, hi := 0, maxSubRows
			for lo < hi {
				mid := (lo + hi + 1) / 2
				candidate := preview
				candResults := make([]StatementResult, len(preview.Results))
				for i, sub := range preview.Results {
					candResults[i] = sub
					if len(sub.Rows) > mid {
						candResults[i].Rows = sub.Rows[:mid]
						candResults[i].Truncated = true
					}
				}
				candidate.Results = candResults
				candidate.Truncated = true
				b, mErr := json.Marshal(candidate)
				if mErr == nil && len(b) <= store.MaxDatabasePreviewBytes {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			for i := range preview.Results {
				if len(preview.Results[i].Rows) > lo {
					preview.Results[i].Rows = preview.Results[i].Rows[:lo]
					preview.Results[i].Truncated = true
				}
			}
			preview.Truncated = true
			if b, mErr := json.Marshal(preview); mErr == nil && len(b) <= store.MaxDatabasePreviewBytes {
				return json.RawMessage(b)
			}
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

	// Final fallback: metadata-only preview (keep sub-result metadata without rows if it fits).
	preview.Rows = nil
	preview.RawText = ""
	preview.Truncated = true
	for i := range preview.Results {
		preview.Results[i].Rows = nil
		preview.Results[i].Truncated = true
	}
	if b, mErr := json.Marshal(preview); mErr == nil && len(b) <= store.MaxDatabasePreviewBytes {
		return json.RawMessage(b)
	}
	preview.Results = nil
	if b, mErr := json.Marshal(preview); mErr == nil && len(b) <= store.MaxDatabasePreviewBytes {
		return json.RawMessage(b)
	}
	return nil
}

func (m *Manager) recordQueryHistory(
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
	} else if res != nil && len(res.Results) > 0 {
		var failedCount int
		var firstFail *StatementResult
		for i := range res.Results {
			sr := &res.Results[i]
			if sr.ErrorCode != "" || strings.EqualFold(sr.Kind, "error") {
				failedCount++
				if firstFail == nil {
					firstFail = sr
				}
			}
		}
		if failedCount > 0 {
			if failedCount == len(res.Results) {
				entry.Status = "failed"
			} else {
				entry.Status = "partial_failure"
			}
			entry.ErrorCode = firstFail.ErrorCode
			if entry.ErrorCode == "" {
				entry.ErrorCode = CodeExecFailed
			}
			entry.SQLState = firstFail.SQLState
			entry.VendorCode = firstFail.VendorCode
			firstMsg := strings.TrimSpace(firstFail.ErrorMessage)
			if firstMsg == "" {
				firstMsg = entry.ErrorCode
			}
			if failedCount == 1 && len(res.Results) == 1 {
				entry.ErrorMessage = firstMsg
			} else {
				entry.ErrorMessage = fmt.Sprintf("%d of %d statements failed (statement #%d: %s)", failedCount, len(res.Results), firstFail.Index+1, firstMsg)
			}
		}
	}
	histCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	saved, err := m.store.AppendDatabaseQueryHistory(histCtx, entry, store.DefaultDatabaseHistoryLimit)
	if err != nil {
		log.Printf("dbmanager: append query history failed (site=%s conn=%s): %v", siteID, entry.ConnectionID, err)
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

const maxExportFileNameSegmentBytes = 64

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
	if len(out) > maxExportFileNameSegmentBytes {
		// Truncate on a valid UTF-8 rune boundary so downloaded filenames remain within OS byte limits.
		cut := maxExportFileNameSegmentBytes
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		out = strings.Trim(out[:cut], " ._")
	}
	if out == "" {
		return "export"
	}
	return out
}
