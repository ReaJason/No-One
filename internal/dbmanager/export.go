package dbmanager

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"noone/internal/store"
)

const (
	exportProgressFlushInterval = 1500 * time.Millisecond
	maxJSSafeInt                = int64((1 << 53) - 1)
	minJSSafeInt                = -maxJSSafeInt
)

type activeExportState struct {
	job               ExportJob
	generatedTableSQL bool
	runCtx            context.Context
	cancel            context.CancelFunc
	done              chan struct{}
	doneClosed        bool
	started           bool
	siteCtxFunc       func(ctx context.Context) (*SiteContext, error)
	dbMu              sync.Mutex
}

func (s *activeExportState) markDoneLocked() {
	if s != nil && !s.doneClosed && s.done != nil {
		s.doneClosed = true
		close(s.done)
	}
}

func isTerminalExportStatus(status string) bool {
	return status == "succeeded" || status == "failed" || status == "cancelled"
}

func exportExtension(format string) string {
	switch format {
	case "csv":
		return ".csv"
	case "json":
		return ".json"
	case "jsonl":
		return ".jsonl"
	case "sql", "ddl":
		return ".sql"
	default:
		return ".txt"
	}
}

func validateExportFormat(format string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	switch f {
	case "csv", "json", "jsonl", "sql", "ddl":
		return f, nil
	default:
		return "", NewError(CodeInvalidArgument, "export format must be csv, json, jsonl, sql, or ddl")
	}
}

func buildExportFileName(job ExportJob) string {
	base := sanitizeExportFileName(job.ConnectionName)
	if job.TableRef != nil && strings.TrimSpace(job.TableRef.Table) != "" {
		base += "_" + sanitizeExportFileName(job.TableRef.Table)
	}
	return base + "_" + job.ID + exportExtension(job.Format)
}

func exportJobFromRecord(rec store.DatabaseExportJobRecord) ExportJob {
	job := ExportJob{
		ID:             rec.ID,
		SiteID:         rec.SiteID,
		ConnectionID:   rec.ConnectionID,
		ConnectionName: rec.ConnectionName,
		Engine:         rec.Engine,
		Format:         rec.Format,
		SourceSQL:      rec.SourceSQL,
		Status:         rec.Status,
		RowsWritten:    rec.RowsWritten,
		BytesWritten:   rec.BytesWritten,
		TruncatedCells: rec.TruncatedCells,
		ArtifactPath:   rec.ArtifactPath,
		ErrorCode:      rec.ErrorCode,
		ErrorMessage:   rec.ErrorMessage,
		CreatedAt:      rec.CreatedAt,
		UpdatedAt:      rec.UpdatedAt,
		FinishedAt:     rec.FinishedAt,
	}
	if len(rec.TableRefJSON) > 0 {
		var tr ExportTableRef
		if json.Unmarshal(rec.TableRefJSON, &tr) == nil {
			job.TableRef = &tr
		}
	}
	if len(rec.OptionsJSON) > 0 {
		var opts ExportOptions
		if json.Unmarshal(rec.OptionsJSON, &opts) == nil {
			job.Options = &opts
		}
	}
	job.FileName = buildExportFileName(job)
	return job
}

func exportRecordFromJob(job ExportJob) store.DatabaseExportJobRecord {
	rec := store.DatabaseExportJobRecord{
		ID:             job.ID,
		SiteID:         job.SiteID,
		ConnectionID:   job.ConnectionID,
		ConnectionName: job.ConnectionName,
		Engine:         job.Engine,
		Format:         job.Format,
		SourceSQL:      job.SourceSQL,
		Status:         job.Status,
		RowsWritten:    job.RowsWritten,
		BytesWritten:   job.BytesWritten,
		TruncatedCells: job.TruncatedCells,
		ArtifactPath:   job.ArtifactPath,
		ErrorCode:      job.ErrorCode,
		ErrorMessage:   job.ErrorMessage,
		CreatedAt:      job.CreatedAt,
		UpdatedAt:      job.UpdatedAt,
		FinishedAt:     job.FinishedAt,
	}
	if job.TableRef != nil {
		if b, err := json.Marshal(job.TableRef); err == nil {
			rec.TableRefJSON = b
		}
	}
	if job.Options != nil {
		if b, err := json.Marshal(job.Options); err == nil {
			rec.OptionsJSON = b
		}
	}
	return rec
}

func (m *Manager) StartExport(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req StartExportRequest,
) (*ExportJob, error) {
	format, err := validateExportFormat(req.Format)
	if err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, NewError(CodeConnectionNotFound, "database connection not found")
	}

	// Pre-flight non-body carrier check: refuse export if non-body profile without persistent stream.
	if siteCtx != nil && !siteCtx.StreamUpgraded && IsNonBodyTrafficProfile(siteCtx.TrafficProfile) {
		return nil, NewError(CodePayloadExceedsCarrier, "background export is unavailable on non-body traffic profile without persistent stream")
	}

	// Normalize flat table fields and option aliases into canonical structures.
	if req.TableRef == nil && (strings.TrimSpace(req.Database) != "" || strings.TrimSpace(req.Schema) != "" || strings.TrimSpace(req.Table) != "") {
		req.TableRef = &ExportTableRef{
			Database: strings.TrimSpace(req.Database),
			Schema:   strings.TrimSpace(req.Schema),
			Table:    strings.TrimSpace(req.Table),
		}
	}
	if req.Options != nil {
		if req.Options.BOM && !req.Options.IncludeBOM {
			req.Options.IncludeBOM = true
		}
		if req.TableRef != nil && len(req.TableRef.OrderCols) == 0 && len(req.Options.OrderBy) > 0 {
			req.TableRef.OrderCols = append([]string(nil), req.Options.OrderBy...)
		}
	}

	sourceSQL := strings.TrimSpace(req.SourceSQL)
	generatedTableSQL := false
	if format == "ddl" {
		if req.TableRef == nil || strings.TrimSpace(req.TableRef.Table) == "" {
			return nil, NewError(CodeInvalidArgument, "table_ref.table is required for ddl export")
		}
	} else {
		exportSessID := ""
		if req.Options != nil {
			exportSessID = req.Options.SessionID
		}
		fam := m.ResolveConnectionFamily(conn, exportSessID)
		if sourceSQL == "" {
			if req.TableRef == nil || strings.TrimSpace(req.TableRef.Table) == "" {
				return nil, NewError(CodeInvalidArgument, "source_sql or table_ref.table is required")
			}
			if w := strings.TrimSpace(req.TableRef.Where); w != "" {
				if wErr := validateExportWhereClause(fam, w); wErr != nil {
					return nil, wErr
				}
			}
			sourceSQL = buildTableSelectSQL(fam, req.TableRef)
			generatedTableSQL = true
			if ro := ClassifyReadOnly(fam, sourceSQL); !ro.Allowed {
				return nil, NewError(CodeReadOnlyViolation, "export table filter must be read-only: "+ro.Reason)
			}
		} else {
			stmts, sErr := SplitStatements(fam, sourceSQL)
			if sErr != nil {
				return nil, sErr
			}
			if len(stmts) != 1 {
				return nil, NewError(CodeInvalidArgument, "export source_sql must be a single SELECT statement")
			}
			sourceSQL = stmts[0].Text
			if ro := ClassifyReadOnly(fam, sourceSQL); !ro.Allowed {
				return nil, NewError(CodeReadOnlyViolation, "export source_sql must be read-only: "+ro.Reason)
			}
		}
	}

	jobID := newDBID("dbexp")
	artifactDir := filepath.Join(m.workspaceDir, "exports", "database", siteCtx.SiteID)
	if err := os.MkdirAll(artifactDir, 0o700); err != nil {
		return nil, NewError(CodeExportFailed, "create export directory: "+err.Error())
	}
	artifactPath := filepath.Join(artifactDir, jobID+exportExtension(format))

	now := nowTimestamp()
	job := ExportJob{
		ID:             jobID,
		SiteID:         siteCtx.SiteID,
		ConnectionID:   conn.ID,
		ConnectionName: conn.Name,
		Engine:         conn.Engine,
		Format:         format,
		SourceSQL:      sourceSQL,
		TableRef:       req.TableRef,
		Options:        req.Options,
		Status:         "queued",
		ArtifactPath:   artifactPath,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	job.FileName = buildExportFileName(job)

	if _, err := m.store.CreateDatabaseExportJob(ctx, exportRecordFromJob(job)); err != nil {
		return nil, err
	}

	runCtx, cancel := context.WithCancel(context.Background())
	state := &activeExportState{
		job:               job,
		generatedTableSQL: generatedTableSQL,
		runCtx:            runCtx,
		cancel:            cancel,
		done:              make(chan struct{}),
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		nowClosed := nowTimestamp()
		job.Status = "cancelled"
		job.ErrorCode = CodeExportCancelled
		job.ErrorMessage = "database manager is closing"
		job.UpdatedAt = nowClosed
		job.FinishedAt = &nowClosed
		m.persistExportSnapshot(state, job)
		return nil, NewError(CodeExportCancelled, "database manager is closing")
	}
	m.exports[jobID] = state
	m.exportQueues[siteCtx.SiteID] = append(m.exportQueues[siteCtx.SiteID], jobID)
	connCopy := *conn
	siteCopy := *siteCtx
	m.startNextExportLocked(siteCtx.SiteID, &siteCopy, &connCopy)
	m.mu.Unlock()

	return &job, nil
}

func (m *Manager) startNextExportLocked(siteID string, siteCtx *SiteContext, conn *Connection) {
	if m.runningExportBySite[siteID] != "" {
		// Store runner closure on the queued job so it starts when the active job finishes.
		q := m.exportQueues[siteID]
		if len(q) > 0 {
			lastID := q[len(q)-1]
			if st := m.exports[lastID]; st != nil {
				st.siteCtxFunc = func(_ context.Context) (*SiteContext, error) { return siteCtx, nil }
			}
			m.exportConnByJob[lastID] = conn
		}
		return
	}
	if len(m.exportQueues[siteID]) == 0 {
		return
	}
	jobID := m.exportQueues[siteID][0]
	m.exportQueues[siteID] = m.exportQueues[siteID][1:]
	st := m.exports[jobID]
	if st == nil || isTerminalExportStatus(st.job.Status) {
		return
	}
	st.started = true
	m.runningExportBySite[siteID] = jobID
	m.exportWG.Add(1)
	go m.runExportJob(st.runCtx, st, siteCtx, conn)
}

func (m *Manager) advanceExportQueue(siteID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.runningExportBySite, siteID)
	if m.closed {
		return
	}
	for len(m.exportQueues[siteID]) > 0 {
		nextID := m.exportQueues[siteID][0]
		m.exportQueues[siteID] = m.exportQueues[siteID][1:]
		st := m.exports[nextID]
		if st == nil || isTerminalExportStatus(st.job.Status) || (st.runCtx != nil && st.runCtx.Err() != nil) {
			if st != nil {
				st.markDoneLocked()
				delete(m.exports, nextID)
			}
			delete(m.exportConnByJob, nextID)
			continue
		}
		conn := m.exportConnByJob[nextID]
		delete(m.exportConnByJob, nextID)
		var siteCtx *SiteContext
		if st.siteCtxFunc != nil {
			siteCtx, _ = st.siteCtxFunc(context.Background())
		}
		if siteCtx == nil || conn == nil {
			st.markDoneLocked()
			delete(m.exports, nextID)
			continue
		}
		st.started = true
		m.runningExportBySite[siteID] = nextID
		m.exportWG.Add(1)
		go m.runExportJob(st.runCtx, st, siteCtx, conn)
		return
	}
}

func (m *Manager) runExportJob(ctx context.Context, state *activeExportState, siteCtx *SiteContext, conn *Connection) {
	defer m.exportWG.Done()
	defer func() {
		m.mu.Lock()
		state.markDoneLocked()
		delete(m.exports, state.job.ID)
		m.mu.Unlock()
		m.advanceExportQueue(siteCtx.SiteID)
	}()

	if !m.updateExportState(state, "running", 0, 0, 0, "", "", true) {
		return
	}

	err := m.executeExportPipeline(ctx, state, siteCtx, conn)

	m.mu.Lock()
	rows := state.job.RowsWritten
	bytesWritten := state.job.BytesWritten
	truncated := state.job.TruncatedCells
	artifactPath := state.job.ArtifactPath
	alreadyTerminal := isTerminalExportStatus(state.job.Status)
	m.mu.Unlock()

	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			if !m.updateExportState(state, "cancelled", rows, bytesWritten, truncated, CodeExportCancelled, "export cancelled", true) {
				m.persistExportSnapshot(state, state.job)
			}
		} else {
			code := CodeExportFailed
			msg := err.Error()
			if dbErr, ok := errors.AsType[*Error](err); ok {
				code = dbErr.Code
				msg = dbErr.Message
			}
			if !m.updateExportState(state, "failed", rows, bytesWritten, truncated, code, msg, true) {
				m.persistExportSnapshot(state, state.job)
			}
		}
		if artifactPath != "" {
			_ = os.Remove(artifactPath)
		}
		return
	}

	if alreadyTerminal || ctx.Err() != nil {
		if artifactPath != "" {
			_ = os.Remove(artifactPath)
		}
		if !m.updateExportState(state, "cancelled", rows, bytesWritten, truncated, CodeExportCancelled, "export cancelled", true) {
			m.persistExportSnapshot(state, state.job)
		}
		return
	}

	if !m.updateExportState(state, "succeeded", rows, bytesWritten, truncated, "", "", true) {
		if artifactPath != "" {
			_ = os.Remove(artifactPath)
		}
		m.persistExportSnapshot(state, state.job)
	}
}

func (m *Manager) persistExportSnapshot(state *activeExportState, fallback ExportJob) {
	if m.store == nil {
		return
	}
	if state != nil {
		state.dbMu.Lock()
		defer state.dbMu.Unlock()
	}
	snapshot := fallback
	if state != nil {
		m.mu.Lock()
		snapshot = state.job
		m.mu.Unlock()
	}
	rec := exportRecordFromJob(snapshot)
	attempts := 1
	if isTerminalExportStatus(snapshot.Status) {
		attempts = 3
	}
	var lastErr error
	for i := range attempts {
		dbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		lastErr = m.store.UpdateDatabaseExportJob(dbCtx, rec)
		cancel()
		if lastErr == nil || errors.Is(lastErr, store.ErrNotFound) {
			return
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(i+1) * 50 * time.Millisecond)
		}
	}
	log.Printf("dbmanager: failed to persist export job %s status=%s: %v", snapshot.ID, snapshot.Status, lastErr)
}

func (m *Manager) updateExportState(state *activeExportState, status string, rows, bytesWritten, truncated int64, errCode, errMsg string, flushDB bool) bool {
	now := nowTimestamp()
	m.mu.Lock()
	if isTerminalExportStatus(state.job.Status) {
		m.mu.Unlock()
		return false
	}
	state.job.Status = status
	state.job.RowsWritten = rows
	state.job.BytesWritten = bytesWritten
	state.job.TruncatedCells = truncated
	state.job.ErrorCode = errCode
	state.job.ErrorMessage = errMsg
	state.job.UpdatedAt = now
	if isTerminalExportStatus(status) {
		fin := now
		state.job.FinishedAt = &fin
	}
	snapshot := state.job
	m.mu.Unlock()

	if flushDB {
		m.persistExportSnapshot(state, snapshot)
	}
	return true
}

func (m *Manager) executeExportPipeline(ctx context.Context, state *activeExportState, siteCtx *SiteContext, conn *Connection) error {
	partPath := state.job.ArtifactPath + ".partial"
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return NewError(CodeExportFailed, "open export artifact: "+err.Error())
	}
	fileClosed := false
	committed := false
	defer func() {
		if !fileClosed {
			_ = f.Close()
		}
		if !committed {
			_ = os.Remove(partPath)
		}
	}()

	bw := bufio.NewWriterSize(f, 64*1024)
	cw := &countingWriter{w: bw}
	flushBuf := bw.Flush

	var exportDB, exportSchema string
	if state.job.TableRef != nil {
		exportDB = strings.TrimSpace(state.job.TableRef.Database)
		exportSchema = strings.TrimSpace(state.job.TableRef.Schema)
	}

	if state.job.Format == "ddl" {
		catRes, err := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
			Action:   "ddl",
			Database: exportDB,
			Schema:   exportSchema,
			Table:    state.job.TableRef.Table,
			Refresh:  true,
		})
		if err != nil {
			return err
		}
		if _, err := io.WriteString(cw, catRes.DDL+"\n"); err != nil {
			return err
		}
		if err := flushBuf(); err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fileClosed = true
		if err := m.commitExportArtifact(ctx, state, partPath); err != nil {
			return err
		}
		committed = true
		m.updateExportState(state, "running", 1, cw.n, 0, "", "", false)
		return nil
	}

	opts := ExportOptions{}
	if state.job.Options != nil {
		opts = *state.job.Options
	}
	pageSize := opts.PageSize
	if pageSize <= 0 || pageSize > MaxRowsLimit {
		pageSize = MaxRowsLimit
	}
	previewBytes := opts.PreviewBytes
	if previewBytes <= 0 {
		previewBytes = ExportPreviewBytes
	}
	if previewBytes > MaxExportPreviewBytes {
		previewBytes = MaxExportPreviewBytes
	}

	family, flavor, _ := m.resolveConnectionFamily(conn, m.getSession(opts.SessionID))
	writer, err := newExportFormatter(state.job.Format, family, state.job.TableRef, opts, cw)
	if err != nil {
		return err
	}

	var (
		totalRows      int64
		truncatedCells int64
		offset         int
		cursorID       = opts.CursorID
		sessionID      = opts.SessionID
		lastFlush      = time.Now()
		wroteHeader    bool
	)

	// Determine whether we can use stateful cursor pagination or stateless SQL pagination.
	useCursor := false
	if sessionID != "" {
		if sess := m.getSession(sessionID); sess != nil &&
			sess.SiteID == siteCtx.SiteID &&
			sess.ConnectionID == conn.ID &&
			(sess.ConfigHash == "" || sess.ConfigHash == conn.ConfigHash()) {
			if sess.Flavor != "" {
				flavor = sess.Flavor
			}
			dbMatch := exportDB == "" || conn.Engine == EngineSQLite || strings.EqualFold(exportDB, sess.Database)
			if dbMatch && sess.Mode == "stateful" && sess.Capabilities.Cursors {
				useCursor = true
			} else if !dbMatch {
				sessionID = ""
				cursorID = ""
			}
		} else {
			sessionID = ""
			cursorID = ""
		}
	}

	defer func() {
		if cursorID != "" && sessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = m.CloseCursor(closeCtx, siteCtx, conn, sessionID, cursorID)
		}
	}()

	var (
		useKeyset         bool
		keysetCols        []ColumnMeta
		lastKeyVals       []any
		fallbackSourceSQL = state.job.SourceSQL
	)
	if !useCursor && state.job.TableRef != nil && strings.TrimSpace(state.job.TableRef.Table) != "" {
		isGeneratedTable := state.generatedTableSQL || strings.TrimSpace(state.job.SourceSQL) == buildTableSelectSQL(family, state.job.TableRef)
		if isGeneratedTable {
			resolvedCols, err := m.resolveExportKeysetColumns(ctx, siteCtx, conn, sessionID, exportDB, exportSchema, state.job.TableRef)
			if err != nil {
				return err
			}
			if len(resolvedCols) > 0 {
				useKeyset = true
				keysetCols = resolvedCols
				fallbackSourceSQL = buildTableSelectSQLWithOrder(family, state.job.TableRef, keysetCols)
			}
		}
	}

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		var qr *QueryResult
		switch {
		case useCursor && cursorID != "":
			qr, err = m.FetchCursor(ctx, siteCtx, conn, FetchRequest{
				SessionID:    sessionID,
				CursorID:     cursorID,
				MaxRows:      pageSize,
				MaxBytes:     MaxBytesLimit,
				PreviewBytes: previewBytes,
				TimeoutMS:    conn.QueryTimeoutMS,
			})
		case useCursor && offset == 0:
			qr, err = m.Query(ctx, siteCtx, conn, QueryRequest{
				SessionID:    sessionID,
				Database:     exportDB,
				Schema:       exportSchema,
				SQL:          state.job.SourceSQL,
				MaxRows:      pageSize,
				MaxBytes:     MaxBytesLimit,
				PreviewBytes: previewBytes,
				TimeoutMS:    conn.QueryTimeoutMS,
				ReadOnly:     true,
				SkipHistory:  true,
			})
			if err == nil && qr != nil && qr.CursorID != "" {
				cursorID = qr.CursorID
			}
		default:
			var pagedSQL string
			if useKeyset {
				ksSQL, ksErr := BuildKeysetQuery(family, flavor, state.job.TableRef, keysetCols, lastKeyVals, pageSize)
				if ksErr == nil {
					pagedSQL = ksSQL
				} else {
					useKeyset = false
					lastKeyVals = nil
					pagedSQL = buildFallbackPaginatedSQL(family, flavor, fallbackSourceSQL, state.job.TableRef, keysetCols, pageSize, offset)
				}
			} else {
				pagedSQL = buildFallbackPaginatedSQL(family, flavor, fallbackSourceSQL, state.job.TableRef, keysetCols, pageSize, offset)
			}
			qr, err = m.Query(ctx, siteCtx, conn, QueryRequest{
				SessionID:    sessionID,
				Database:     exportDB,
				Schema:       exportSchema,
				SQL:          pagedSQL,
				MaxRows:      pageSize,
				MaxBytes:     MaxBytesLimit,
				PreviewBytes: previewBytes,
				TimeoutMS:    conn.QueryTimeoutMS,
				ReadOnly:     true,
				SkipHistory:  true,
			})
		}
		if err != nil {
			return err
		}

		cols, rows := stripPaginationHelperColumn(family, qr.Columns, qr.Rows)

		if len(rows) == 0 && (qr.HasMore || qr.BudgetExhausted) {
			return NewError(CodeResultTooLarge, "export row exceeds maximum response byte budget and made zero progress")
		}

		if !wroteHeader {
			if err := writer.WriteHeader(cols); err != nil {
				return err
			}
			wroteHeader = true
		}

		for _, row := range rows {
			if opts.MaxRows > 0 && totalRows >= opts.MaxRows {
				break
			}
			for _, cell := range row {
				if mCell, ok := cell.(map[string]any); ok {
					if tr, _ := mCell["truncated"].(bool); tr {
						truncatedCells++
					}
				}
			}
			if err := writer.WriteRow(cols, row); err != nil {
				return err
			}
			totalRows++
		}

		_ = flushBuf()
		shouldFlush := time.Since(lastFlush) >= exportProgressFlushInterval
		m.updateExportState(state, "running", totalRows, cw.n, truncatedCells, "", "", shouldFlush)
		if shouldFlush {
			lastFlush = time.Now()
		}

		if opts.MaxRows > 0 && totalRows >= opts.MaxRows {
			break
		}
		if useCursor {
			if !qr.HasMore {
				break
			}
			if qr.CursorID == "" {
				return NewError(CodeExportFailed, "server reported more rows without a continuation cursor")
			}
			cursorID = qr.CursorID
		} else {
			if len(rows) == 0 {
				break
			}
			offset += len(rows)
			if len(rows) < pageSize && !qr.HasMore && !qr.BudgetExhausted {
				break
			}
			if useKeyset {
				nextVals, updatedKeyCols, ok := extractLastKeysetValues(cols, rows[len(rows)-1], keysetCols)
				if ok {
					keysetCols = updatedKeyCols
					lastKeyVals = nextVals
				} else {
					useKeyset = false
					lastKeyVals = nil
				}
			}
		}
	}

	if err := writer.Close(); err != nil {
		return err
	}
	if err := flushBuf(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fileClosed = true

	if err := m.commitExportArtifact(ctx, state, partPath); err != nil {
		return err
	}
	committed = true
	m.updateExportState(state, "running", totalRows, cw.n, truncatedCells, "", "", false)
	return nil
}

func (m *Manager) commitExportArtifact(ctx context.Context, state *activeExportState, partPath string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.mu.Lock()
	cancelled := isTerminalExportStatus(state.job.Status)
	destPath := state.job.ArtifactPath
	m.mu.Unlock()
	if cancelled {
		return context.Canceled
	}
	if err := os.Rename(partPath, destPath); err != nil {
		return NewError(CodeExportFailed, "finalize export artifact: "+err.Error())
	}
	return nil
}

func stripPaginationHelperColumn(family string, cols []ColumnMeta, rows [][]any) ([]ColumnMeta, [][]any) {
	if family != FamilyOracle || len(cols) == 0 {
		return cols, rows
	}
	last := len(cols) - 1
	name := strings.ToLower(strings.TrimSpace(cols[last].Label))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(cols[last].Name))
	}
	if name != "_rn" && name != "noone_rn" {
		return cols, rows
	}
	trimmedCols := cols[:last]
	trimmedRows := make([][]any, len(rows))
	for i, r := range rows {
		if len(r) > last {
			trimmedRows[i] = r[:last]
		} else {
			trimmedRows[i] = r
		}
	}
	return trimmedCols, trimmedRows
}

func validateExportWhereClause(family, whereClause string) error {
	stmts, err := SplitStatements(family, whereClause)
	if err != nil {
		return err
	}
	if len(stmts) != 1 {
		return NewError(CodeReadOnlyViolation, "export where clause must not contain multiple statements")
	}
	tokens, err := tokenizeSQL(family, stmts[0].Text)
	if err != nil {
		return err
	}
	for idx, tok := range tokens {
		if tok.kind == tokExecutableComment {
			return NewError(CodeReadOnlyViolation, "export where clause must not contain executable comments")
		}
		if tok.kind == tokPunct && tok.text == ";" {
			return NewError(CodeReadOnlyViolation, "export where clause must not contain statement terminators")
		}
		if isDMLKeywordAt(tokens, idx) {
			return NewError(CodeReadOnlyViolation, fmt.Sprintf("export where clause contains forbidden write keyword %q", tok.upper))
		}
	}
	return nil
}

func buildTableSelectSQL(family string, ref *ExportTableRef) string {
	tbl := QualifyTable(family, ref.Schema, ref.Table)
	sql := "SELECT * FROM " + tbl
	if w := strings.TrimSpace(ref.Where); w != "" {
		sql += " WHERE " + w
	}
	if len(ref.OrderCols) > 0 {
		quoted := make([]string, len(ref.OrderCols))
		for i, c := range ref.OrderCols {
			quoted[i] = QuoteIdent(family, c)
		}
		sql += " ORDER BY " + strings.Join(quoted, ", ")
	}
	return sql
}

func buildTableSelectSQLWithOrder(family string, ref *ExportTableRef, keyCols []ColumnMeta) string {
	if ref == nil || len(keyCols) == 0 {
		return buildTableSelectSQL(family, ref)
	}
	cp := *ref
	cp.OrderCols = make([]string, len(keyCols))
	for i, c := range keyCols {
		cp.OrderCols[i] = c.Name
	}
	return buildTableSelectSQL(family, &cp)
}

func buildFallbackPaginatedSQL(family, flavor, fallbackSourceSQL string, ref *ExportTableRef, keyCols []ColumnMeta, limit, offset int) string {
	// SQL Server rejects ORDER BY inside a derived table without TOP/OFFSET (Msg 1033).
	// For table-ref exports with an explicit or keyset-derived ordering, emit an outer
	// ORDER BY ... OFFSET n ROWS FETCH NEXT m ROWS ONLY directly instead of wrapping.
	if family == FamilySQLServer && ref != nil && strings.TrimSpace(ref.Table) != "" {
		if len(keyCols) > 0 || len(ref.OrderCols) > 0 {
			if limit <= 0 {
				limit = DefaultMaxRows
			}
			if offset < 0 {
				offset = 0
			}
			baseSQL := buildTableSelectSQL(family, ref)
			if len(keyCols) > 0 {
				baseSQL = buildTableSelectSQLWithOrder(family, ref, keyCols)
			}
			if strings.TrimSpace(fallbackSourceSQL) == baseSQL {
				return fmt.Sprintf("%s OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", baseSQL, offset, limit)
			}
		}
	}
	return WrapPagination(family, flavor, fallbackSourceSQL, limit, offset)
}

func (m *Manager) resolveExportKeysetColumns(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	sessionID, database, schema string,
	ref *ExportTableRef,
) ([]ColumnMeta, error) {
	if ref == nil || strings.TrimSpace(ref.Table) == "" {
		return nil, nil
	}
	colsRes, err := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
		SessionID: sessionID,
		Action:    "columns",
		Database:  database,
		Schema:    schema,
		Table:     ref.Table,
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, nil
	}
	if colsRes == nil || len(colsRes.Columns) == 0 {
		return nil, nil
	}

	// Fast path: single non-nullable PK column with no custom OrderCols avoids extra catalog RPCs.
	if len(ref.OrderCols) == 0 {
		var pkCols []ColumnMeta
		for _, c := range colsRes.Columns {
			if c.PrimaryKey {
				pkCols = append(pkCols, c)
			}
		}
		if len(pkCols) == 1 && !pkCols[0].Nullable {
			return pkCols, nil
		}
	}

	var indexes []IndexMeta
	if idxRes, idxErr := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
		SessionID: sessionID,
		Action:    "indexes",
		Database:  database,
		Schema:    schema,
		Table:     ref.Table,
	}); idxErr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	} else if idxRes != nil {
		indexes = idxRes.Indexes
	}

	if selected := selectKeysetColumns(colsRes.Columns, indexes, nil, ref.OrderCols); len(selected) > 0 {
		return selected, nil
	}

	var constraints []ConstraintMeta
	if conRes, conErr := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
		SessionID: sessionID,
		Action:    "constraints",
		Database:  database,
		Schema:    schema,
		Table:     ref.Table,
	}); conErr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	} else if conRes != nil {
		constraints = conRes.Constraints
	}

	return selectKeysetColumns(colsRes.Columns, indexes, constraints, ref.OrderCols), nil
}

// selectKeysetColumns selects a verified non-nullable key ordering for keyset seek pagination.
// If orderCols is empty, it prefers a non-nullable PRIMARY KEY (preserving index/constraint column order
// when available) and falls back to the shortest non-nullable UNIQUE key.
// If orderCols is non-empty, all columns in orderCols must exist, be distinct, be non-nullable,
// and end in a verified non-nullable unique key.
func selectKeysetColumns(cols []ColumnMeta, indexes []IndexMeta, constraints []ConstraintMeta, orderCols []string) []ColumnMeta {
	if len(cols) == 0 {
		return nil
	}
	colByLower := make(map[string]ColumnMeta, len(cols))
	for _, c := range cols {
		key := strings.ToLower(strings.TrimSpace(c.Name))
		if key != "" {
			colByLower[key] = c
		}
	}

	resolveNonNullableTuple := func(names []string) ([]ColumnMeta, bool) {
		if len(names) == 0 {
			return nil, false
		}
		seen := make(map[string]bool, len(names))
		resolved := make([]ColumnMeta, 0, len(names))
		for _, raw := range names {
			key := strings.ToLower(strings.TrimSpace(raw))
			if key == "" || seen[key] {
				return nil, false
			}
			cm, ok := colByLower[key]
			if !ok || cm.Nullable {
				return nil, false
			}
			seen[key] = true
			resolved = append(resolved, cm)
		}
		return resolved, true
	}

	var primaryCandidates [][]ColumnMeta
	var uniqueCandidates [][]ColumnMeta

	for _, idx := range indexes {
		if len(idx.Columns) == 0 {
			continue
		}
		// Partial unique indexes (WHERE ...) do not guarantee uniqueness across the full table.
		if isPartialIndexDDL(idx.DDL) || isPartialIndexDDL(idx.Definition) {
			continue
		}
		if idx.Primary {
			if tuple, ok := resolveNonNullableTuple(idx.Columns); ok {
				primaryCandidates = append(primaryCandidates, tuple)
			}
		} else if idx.Unique {
			if tuple, ok := resolveNonNullableTuple(idx.Columns); ok {
				uniqueCandidates = append(uniqueCandidates, tuple)
			}
		}
	}

	for _, con := range constraints {
		if len(con.Columns) == 0 {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(con.Type)) {
		case "PRIMARY KEY":
			if tuple, ok := resolveNonNullableTuple(con.Columns); ok {
				primaryCandidates = append(primaryCandidates, tuple)
			}
		case "UNIQUE":
			if tuple, ok := resolveNonNullableTuple(con.Columns); ok {
				uniqueCandidates = append(uniqueCandidates, tuple)
			}
		}
	}

	// Fallback to PrimaryKey flags on ColumnMeta (e.g. SQLite where index_list omits column names).
	var colPKNames []string
	for _, c := range cols {
		if c.PrimaryKey {
			colPKNames = append(colPKNames, c.Name)
		}
	}
	if len(colPKNames) > 0 {
		if tuple, ok := resolveNonNullableTuple(colPKNames); ok {
			primaryCandidates = append(primaryCandidates, tuple)
		}
	}

	allUniqueKeys := make([][]ColumnMeta, 0, len(primaryCandidates)+len(uniqueCandidates))
	allUniqueKeys = append(allUniqueKeys, primaryCandidates...)
	allUniqueKeys = append(allUniqueKeys, uniqueCandidates...)
	if len(allUniqueKeys) == 0 {
		return nil
	}

	if len(orderCols) == 0 {
		if len(primaryCandidates) > 0 {
			return primaryCandidates[0]
		}
		best := uniqueCandidates[0]
		for _, cand := range uniqueCandidates[1:] {
			if len(cand) < len(best) {
				best = cand
			}
		}
		return best
	}

	resolvedOrder, ok := resolveNonNullableTuple(orderCols)
	if !ok {
		return nil
	}
	for _, uk := range allUniqueKeys {
		if orderEndsWithKey(resolvedOrder, uk) {
			return resolvedOrder
		}
	}
	return nil
}

func isPartialIndexDDL(ddl string) bool {
	if strings.TrimSpace(ddl) == "" {
		return false
	}
	tokens, err := tokenizeSQL(FamilySQLServer, ddl)
	if err != nil {
		return slices.Contains(strings.Fields(strings.ToUpper(ddl)), "WHERE")
	}
	depth := 0
	for _, tok := range tokens {
		if tok.kind == tokPunct {
			switch tok.text {
			case "(":
				depth++
			case ")":
				if depth > 0 {
					depth--
				}
			}
			continue
		}
		if depth == 0 && tok.kind == tokWord && tok.upper == "WHERE" {
			return true
		}
	}
	return false
}

func orderEndsWithKey(orderCols, keyCols []ColumnMeta) bool {
	if len(keyCols) == 0 || len(orderCols) < len(keyCols) {
		return false
	}
	suffix := orderCols[len(orderCols)-len(keyCols):]
	suffixSet := make(map[string]bool, len(suffix))
	for _, c := range suffix {
		suffixSet[strings.ToLower(strings.TrimSpace(c.Name))] = true
	}
	for _, kc := range keyCols {
		if !suffixSet[strings.ToLower(strings.TrimSpace(kc.Name))] {
			return false
		}
	}
	return true
}

func extractLastKeysetValues(cols []ColumnMeta, lastRow []any, keyCols []ColumnMeta) ([]any, []ColumnMeta, bool) {
	if len(keyCols) == 0 || len(cols) == 0 || len(lastRow) == 0 {
		return nil, nil, false
	}
	idxByName := make(map[string]int, len(cols)*2)
	for i, c := range cols {
		if n := strings.ToLower(strings.TrimSpace(c.Name)); n != "" {
			if _, exists := idxByName[n]; !exists {
				idxByName[n] = i
			}
		}
		if l := strings.ToLower(strings.TrimSpace(c.Label)); l != "" {
			if _, exists := idxByName[l]; !exists {
				idxByName[l] = i
			}
		}
	}

	vals := make([]any, len(keyCols))
	updated := make([]ColumnMeta, len(keyCols))
	for i, kc := range keyCols {
		colIdx, ok := idxByName[strings.ToLower(strings.TrimSpace(kc.Name))]
		if !ok || colIdx >= len(lastRow) {
			return nil, nil, false
		}
		cell := lastRow[colIdx]
		if cell == nil {
			return nil, nil, false
		}
		switch v := cell.(type) {
		case map[string]any:
			if tr, _ := v["truncated"].(bool); tr {
				return nil, nil, false
			}
		case BinaryCell:
			if v.Truncated {
				return nil, nil, false
			}
		case *BinaryCell:
			if v == nil || v.Truncated {
				return nil, nil, false
			}
		}
		cm := kc
		if (cm.Kind == "" || cm.Kind == "unknown") && cols[colIdx].Kind != "" && cols[colIdx].Kind != "unknown" {
			cm.Kind = cols[colIdx].Kind
		}
		updated[i] = cm
		vals[i] = cell
	}
	return vals, updated, true
}

func (m *Manager) ListExports(ctx context.Context, siteID string) ([]ExportJob, error) {
	recs, err := m.store.ListDatabaseExportJobs(ctx, siteID, store.DefaultDatabaseHistoryLimit)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	live := make(map[string]ExportJob, len(m.exports))
	for id, st := range m.exports {
		if st.job.SiteID == siteID {
			live[id] = st.job
		}
	}
	m.mu.Unlock()

	out := make([]ExportJob, 0, len(recs))
	for _, rec := range recs {
		if liveJob, ok := live[rec.ID]; ok {
			out = append(out, liveJob)
		} else {
			out = append(out, exportJobFromRecord(rec))
		}
	}
	return out, nil
}

func (m *Manager) GetExport(ctx context.Context, siteID, jobID string) (*ExportJob, error) {
	m.mu.Lock()
	if st, ok := m.exports[jobID]; ok && st.job.SiteID == siteID {
		cp := st.job
		m.mu.Unlock()
		return &cp, nil
	}
	m.mu.Unlock()

	rec, err := m.store.GetDatabaseExportJob(ctx, siteID, jobID)
	if err != nil {
		return nil, err
	}
	job := exportJobFromRecord(*rec)
	return &job, nil
}

func removeFromQueue(queue []string, target string) []string {
	out := queue[:0]
	for _, id := range queue {
		if id != target {
			out = append(out, id)
		}
	}
	return out
}

func (m *Manager) CancelExport(ctx context.Context, siteID, jobID string) (*ExportJob, error) {
	m.mu.Lock()
	st, ok := m.exports[jobID]
	if ok && st.job.SiteID == siteID {
		if isTerminalExportStatus(st.job.Status) {
			cp := st.job
			m.mu.Unlock()
			return &cp, nil
		}
		cancelFn := st.cancel
		st.job.Status = "cancelled"
		st.job.ErrorCode = CodeExportCancelled
		st.job.ErrorMessage = "export cancelled by user"
		now := nowTimestamp()
		st.job.UpdatedAt = now
		st.job.FinishedAt = &now
		if !st.started {
			m.exportQueues[siteID] = removeFromQueue(m.exportQueues[siteID], jobID)
			delete(m.exportConnByJob, jobID)
			delete(m.exports, jobID)
			st.markDoneLocked()
		}
		cp := st.job
		m.mu.Unlock()
		if cancelFn != nil {
			cancelFn()
		}
		m.persistExportSnapshot(st, cp)
		return &cp, nil
	}
	m.mu.Unlock()

	rec, err := m.store.GetDatabaseExportJob(ctx, siteID, jobID)
	if err != nil {
		return nil, err
	}
	job := exportJobFromRecord(*rec)
	if !isTerminalExportStatus(job.Status) {
		job.Status = "cancelled"
		job.ErrorCode = CodeExportCancelled
		job.ErrorMessage = "export cancelled by user"
		now := nowTimestamp()
		job.UpdatedAt = now
		job.FinishedAt = &now
		_ = m.store.UpdateDatabaseExportJob(ctx, exportRecordFromJob(job))
	}
	return &job, nil
}

func (m *Manager) DeleteExport(ctx context.Context, siteID, jobID string) error {
	m.mu.Lock()
	var doneCh chan struct{}
	if st, ok := m.exports[jobID]; ok && st.job.SiteID == siteID {
		doneCh = st.done
	}
	m.mu.Unlock()

	_, _ = m.CancelExport(ctx, siteID, jobID)

	if doneCh != nil {
		select {
		case <-doneCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	rec, err := m.store.GetDatabaseExportJob(ctx, siteID, jobID)
	if err != nil {
		return err
	}
	if rec.ArtifactPath != "" {
		if rmErr := os.Remove(rec.ArtifactPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return NewError(CodeExportFailed, "remove export artifact: "+rmErr.Error())
		}
		_ = os.Remove(rec.ArtifactPath + ".partial")
	}
	return m.store.DeleteDatabaseExportJob(ctx, siteID, jobID)
}

func (m *Manager) CancelExportsForConnection(siteID, connID string) {
	now := nowTimestamp()
	m.mu.Lock()
	var cancels []context.CancelFunc
	var queuedToPersist []*activeExportState
	var removedQueued map[string]bool
	for id, st := range m.exports {
		if st.job.SiteID != siteID || st.job.ConnectionID != connID {
			continue
		}
		if !isTerminalExportStatus(st.job.Status) {
			st.job.Status = "cancelled"
			st.job.ErrorCode = CodeExportCancelled
			st.job.ErrorMessage = "export cancelled because connection was updated or deleted"
			st.job.UpdatedAt = now
			fin := now
			st.job.FinishedAt = &fin
		}
		if st.cancel != nil {
			cancels = append(cancels, st.cancel)
		}
		if !st.started {
			if removedQueued == nil {
				removedQueued = make(map[string]bool)
			}
			removedQueued[id] = true
			delete(m.exportConnByJob, id)
			delete(m.exports, id)
			st.markDoneLocked()
			queuedToPersist = append(queuedToPersist, st)
		}
	}
	if len(removedQueued) > 0 {
		q := m.exportQueues[siteID]
		filtered := q[:0]
		for _, id := range q {
			if !removedQueued[id] {
				filtered = append(filtered, id)
			}
		}
		m.exportQueues[siteID] = filtered
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	for _, st := range queuedToPersist {
		m.persistExportSnapshot(st, st.job)
	}
}

func (m *Manager) CancelExportsForSite(siteID string) {
	now := nowTimestamp()
	m.mu.Lock()
	var cancels []context.CancelFunc
	var queuedToPersist []*activeExportState
	for id, st := range m.exports {
		if st.job.SiteID != siteID {
			continue
		}
		if !isTerminalExportStatus(st.job.Status) {
			st.job.Status = "cancelled"
			st.job.ErrorCode = CodeExportCancelled
			st.job.ErrorMessage = "export cancelled because site was cleaned up"
			st.job.UpdatedAt = now
			fin := now
			st.job.FinishedAt = &fin
		}
		if st.cancel != nil {
			cancels = append(cancels, st.cancel)
		}
		if !st.started {
			delete(m.exportConnByJob, id)
			delete(m.exports, id)
			st.markDoneLocked()
			queuedToPersist = append(queuedToPersist, st)
		}
	}
	delete(m.exportQueues, siteID)
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	for _, st := range queuedToPersist {
		m.persistExportSnapshot(st, st.job)
	}
}

// ==================== Formatters ====================

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type exportFormatter interface {
	WriteHeader(cols []ColumnMeta) error
	WriteRow(cols []ColumnMeta, row []any) error
	Close() error
}

func newExportFormatter(format, family string, ref *ExportTableRef, opts ExportOptions, w io.Writer) (exportFormatter, error) {
	switch format {
	case "csv":
		return newCSVExportFormatter(opts, w), nil
	case "json":
		return &jsonExportFormatter{w: w}, nil
	case "jsonl":
		return &jsonlExportFormatter{w: w}, nil
	case "sql":
		return &sqlExportFormatter{family: family, ref: ref, opts: opts, w: w}, nil
	default:
		return nil, NewError(CodeInvalidArgument, "unsupported export format: "+format)
	}
}

type csvExportFormatter struct {
	w          io.Writer
	cw         *csv.Writer
	opts       ExportOptions
	includeHdr bool
}

func newCSVExportFormatter(opts ExportOptions, w io.Writer) *csvExportFormatter {
	cw := csv.NewWriter(w)
	if len(opts.Delimiter) == 1 {
		cw.Comma = rune(opts.Delimiter[0])
	}
	if opts.LineEnding == "\r\n" || strings.EqualFold(opts.LineEnding, "crlf") {
		cw.UseCRLF = true
	}
	incHdr := true
	if opts.IncludeHeader != nil {
		incHdr = *opts.IncludeHeader
	}
	return &csvExportFormatter{w: w, cw: cw, opts: opts, includeHdr: incHdr}
}

func (f *csvExportFormatter) WriteHeader(cols []ColumnMeta) error {
	if f.opts.IncludeBOM {
		if _, err := f.w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
			return err
		}
	}
	if !f.includeHdr {
		return nil
	}
	hdr := make([]string, len(cols))
	for i, c := range cols {
		if c.Label != "" {
			hdr[i] = c.Label
		} else {
			hdr[i] = c.Name
		}
	}
	return f.cw.Write(hdr)
}

func (f *csvExportFormatter) WriteRow(_ []ColumnMeta, row []any) error {
	rec := make([]string, len(row))
	for i, cell := range row {
		if cell == nil {
			rec[i] = f.opts.NullMarker
			continue
		}
		if mCell, ok := cell.(map[string]any); ok {
			if b64, hasBin := mCell["$bin"].(string); hasBin {
				rec[i] = b64
				continue
			}
		}
		rec[i] = fmt.Sprint(cell)
	}
	return f.cw.Write(rec)
}

func (f *csvExportFormatter) Close() error {
	f.cw.Flush()
	return f.cw.Error()
}

type jsonExportFormatter struct {
	w       io.Writer
	rowIdx  int
	started bool
}

func (f *jsonExportFormatter) WriteHeader(cols []ColumnMeta) error {
	colsBytes, err := json.Marshal(cols)
	if err != nil {
		return err
	}
	f.started = true
	_, err = fmt.Fprintf(f.w, `{"columns":%s,"rows":[`, string(colsBytes))
	return err
}

func formatCellJSON(col ColumnMeta, cell any) any {
	if cell == nil {
		return nil
	}
	switch v := cell.(type) {
	case bool:
		return v
	case map[string]any:
		return v
	case string:
		trimmed := strings.TrimSpace(v)
		switch col.Kind {
		case "bool":
			lower := strings.ToLower(trimmed)
			if lower == "true" || lower == "t" || lower == "1" {
				return true
			}
			if lower == "false" || lower == "f" || lower == "0" {
				return false
			}
		case "int":
			if iv, err := strconv.ParseInt(trimmed, 10, 64); err == nil && iv >= minJSSafeInt && iv <= maxJSSafeInt {
				return iv
			}
		case "float":
			if fv, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
				return fv
			}
		case "decimal":
			if isValidJSONNumber(trimmed) && countSignificantDigits(trimmed) <= 15 {
				if fv, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
					return json.Number(trimmed)
				}
			}
		}
		return v
	default:
		return v
	}
}

func isValidJSONNumber(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '-' {
		i++
		if i >= len(s) {
			return false
		}
	}
	switch {
	case s[i] == '0':
		i++
		if i < len(s) && s[i] >= '0' && s[i] <= '9' {
			return false
		}
	case s[i] >= '1' && s[i] <= '9':
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	default:
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		if i >= len(s) || s[i] < '0' || s[i] > '9' {
			return false
		}
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if i >= len(s) || s[i] < '0' || s[i] > '9' {
			return false
		}
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	return i == len(s)
}

func countSignificantDigits(s string) int {
	digits := 0
	started := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 'e' || c == 'E' {
			break
		}
		if c >= '0' && c <= '9' {
			if c != '0' || started {
				started = true
				digits++
			}
		}
	}
	return digits
}

func dedupeColumnKeys(cols []ColumnMeta) []string {
	used := make(map[string]int, len(cols))
	keys := make([]string, len(cols))
	for i, c := range cols {
		base := c.Label
		if base == "" {
			base = c.Name
		}
		if base == "" {
			base = fmt.Sprintf("col_%d", i+1)
		}
		if used[base] == 0 {
			used[base] = 1
			keys[i] = base
			continue
		}
		n := used[base] + 1
		for {
			cand := fmt.Sprintf("%s_%d", base, n)
			if used[cand] == 0 {
				used[base] = n
				used[cand] = 1
				keys[i] = cand
				break
			}
			n++
		}
	}
	return keys
}

func (f *jsonExportFormatter) WriteRow(cols []ColumnMeta, row []any) error {
	if f.rowIdx > 0 {
		if _, err := io.WriteString(f.w, ","); err != nil {
			return err
		}
	}
	typed := make([]any, len(row))
	for i, cell := range row {
		if i < len(cols) {
			typed[i] = formatCellJSON(cols[i], cell)
		} else {
			typed[i] = cell
		}
	}
	b, err := json.Marshal(typed)
	if err != nil {
		return err
	}
	f.rowIdx++
	_, err = f.w.Write(b)
	return err
}

func (f *jsonExportFormatter) Close() error {
	if !f.started {
		_, err := io.WriteString(f.w, `{"columns":[],"rows":[]}`+"\n")
		return err
	}
	_, err := io.WriteString(f.w, "]}\n")
	return err
}

type jsonlExportFormatter struct {
	w    io.Writer
	keys []string
}

func (f *jsonlExportFormatter) WriteHeader(cols []ColumnMeta) error {
	f.keys = dedupeColumnKeys(cols)
	return nil
}

func (f *jsonlExportFormatter) WriteRow(cols []ColumnMeta, row []any) error {
	keys := f.keys
	if len(keys) != len(cols) {
		keys = dedupeColumnKeys(cols)
	}
	obj := make(map[string]any, len(cols))
	for i, c := range cols {
		if i < len(row) {
			obj[keys[i]] = formatCellJSON(c, row[i])
		} else {
			obj[keys[i]] = nil
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	if _, err := f.w.Write(b); err != nil {
		return err
	}
	_, err = io.WriteString(f.w, "\n")
	return err
}

func (f *jsonlExportFormatter) Close() error { return nil }

type sqlExportFormatter struct {
	family    string
	ref       *ExportTableRef
	opts      ExportOptions
	w         io.Writer
	tableName string
	colList   string
	batch     []string
}

func (f *sqlExportFormatter) WriteHeader(cols []ColumnMeta) error {
	if f.ref != nil && strings.TrimSpace(f.ref.Table) != "" {
		f.tableName = QualifyTable(f.family, f.ref.Schema, f.ref.Table)
	} else {
		f.tableName = QuoteIdent(f.family, "exported_rows")
	}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		name := c.Name
		if name == "" {
			name = c.Label
		}
		quoted[i] = QuoteIdent(f.family, name)
	}
	f.colList = strings.Join(quoted, ", ")
	return nil
}

func (f *sqlExportFormatter) formatCellSQL(col ColumnMeta, cell any) string {
	if cell == nil {
		return "NULL"
	}
	if mCell, ok := cell.(map[string]any); ok {
		if b64, hasBin := mCell["$bin"].(string); hasBin {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err == nil {
				return FormatBinaryLiteral(f.family, raw)
			}
			return QuoteStringLiteral(f.family, b64)
		}
	}
	str := fmt.Sprint(cell)
	switch col.Kind {
	case "int", "float", "decimal":
		if isNumericLiteral(str) {
			return str
		}
	case "bool":
		lower := strings.ToLower(str)
		if lower == "true" || lower == "false" {
			return strings.ToUpper(lower)
		}
	}
	return QuoteStringLiteral(f.family, str)
}

func isNumericLiteral(s string) bool {
	if s == "" {
		return false
	}
	start := 0
	if s[0] == '-' || s[0] == '+' {
		start = 1
	}
	if start >= len(s) {
		return false
	}
	dotSeen := false
	for i := start; i < len(s); i++ {
		if s[i] == '.' {
			if dotSeen {
				return false
			}
			dotSeen = true
		} else if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (f *sqlExportFormatter) WriteRow(cols []ColumnMeta, row []any) error {
	vals := make([]string, len(cols))
	for i, c := range cols {
		var cell any
		if i < len(row) {
			cell = row[i]
		}
		vals[i] = f.formatCellSQL(c, cell)
	}
	tuple := "(" + strings.Join(vals, ", ") + ")"
	if f.opts.MultiRowInsert {
		batchSize := f.opts.BatchSize
		if batchSize <= 0 || batchSize > 500 {
			batchSize = 100
		}
		f.batch = append(f.batch, tuple)
		if len(f.batch) >= batchSize {
			return f.flushBatch()
		}
		return nil
	}
	_, err := fmt.Fprintf(f.w, "INSERT INTO %s (%s) VALUES %s;\n", f.tableName, f.colList, tuple)
	return err
}

func (f *sqlExportFormatter) flushBatch() error {
	if len(f.batch) == 0 {
		return nil
	}
	_, err := fmt.Fprintf(f.w, "INSERT INTO %s (%s) VALUES\n  %s;\n", f.tableName, f.colList, strings.Join(f.batch, ",\n  "))
	f.batch = f.batch[:0]
	return err
}

func (f *sqlExportFormatter) Close() error {
	return f.flushBatch()
}
