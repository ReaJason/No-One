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
	"os"
	"path/filepath"
	"strings"
	"time"

	"noone/internal/store"
)

const exportProgressFlushInterval = 1500 * time.Millisecond

type activeExportState struct {
	job         ExportJob
	cancel      context.CancelFunc
	siteCtxFunc func(ctx context.Context) (*SiteContext, error)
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
	if format == "ddl" {
		if req.TableRef == nil || strings.TrimSpace(req.TableRef.Table) == "" {
			return nil, NewError(CodeInvalidArgument, "table_ref.table is required for ddl export")
		}
	} else {
		if sourceSQL == "" {
			if req.TableRef == nil || strings.TrimSpace(req.TableRef.Table) == "" {
				return nil, NewError(CodeInvalidArgument, "source_sql or table_ref.table is required")
			}
			fam := FamilyForEngine(conn.Engine)
			sourceSQL = buildTableSelectSQL(fam, req.TableRef)
		} else {
			stmts, sErr := SplitStatements(FamilyForEngine(conn.Engine), sourceSQL)
			if sErr != nil {
				return nil, sErr
			}
			if len(stmts) != 1 {
				return nil, NewError(CodeInvalidArgument, "export source_sql must be a single SELECT statement")
			}
			sourceSQL = stmts[0].Text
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
		job:    job,
		cancel: cancel,
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return nil, NewError(CodeExportCancelled, "database manager is closing")
	}
	m.exports[jobID] = state
	m.exportQueues[siteCtx.SiteID] = append(m.exportQueues[siteCtx.SiteID], jobID)
	connCopy := *conn
	siteCopy := *siteCtx
	m.startNextExportLocked(runCtx, siteCtx.SiteID, &siteCopy, &connCopy)
	m.mu.Unlock()

	return &job, nil
}

func (m *Manager) startNextExportLocked(runCtx context.Context, siteID string, siteCtx *SiteContext, conn *Connection) {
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
	if st == nil {
		return
	}
	m.runningExportBySite[siteID] = jobID
	m.exportWG.Add(1)
	go m.runExportJob(runCtx, st, siteCtx, conn)
}

func (m *Manager) advanceExportQueue(siteID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.runningExportBySite, siteID)
	for len(m.exportQueues[siteID]) > 0 {
		nextID := m.exportQueues[siteID][0]
		m.exportQueues[siteID] = m.exportQueues[siteID][1:]
		st := m.exports[nextID]
		if st == nil || st.job.Status == "cancelled" {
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
			continue
		}
		runCtx, cancel := context.WithCancel(context.Background())
		st.cancel = cancel
		m.runningExportBySite[siteID] = nextID
		m.exportWG.Add(1)
		go m.runExportJob(runCtx, st, siteCtx, conn)
		return
	}
}

func (m *Manager) runExportJob(ctx context.Context, state *activeExportState, siteCtx *SiteContext, conn *Connection) {
	defer m.exportWG.Done()
	defer m.advanceExportQueue(siteCtx.SiteID)

	m.updateExportState(state, "running", 0, 0, 0, "", "", true)

	err := m.executeExportPipeline(ctx, state, siteCtx, conn)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			m.updateExportState(state, "cancelled", state.job.RowsWritten, state.job.BytesWritten, state.job.TruncatedCells, CodeExportCancelled, "export cancelled", true)
		} else {
			code := CodeExportFailed
			msg := err.Error()
			if dbErr, ok := errors.AsType[*Error](err); ok {
				code = dbErr.Code
				msg = dbErr.Message
			}
			m.updateExportState(state, "failed", state.job.RowsWritten, state.job.BytesWritten, state.job.TruncatedCells, code, msg, true)
		}
	} else {
		m.updateExportState(state, "succeeded", state.job.RowsWritten, state.job.BytesWritten, state.job.TruncatedCells, "", "", true)
	}

	m.mu.Lock()
	delete(m.exports, state.job.ID)
	m.mu.Unlock()
}

func (m *Manager) updateExportState(state *activeExportState, status string, rows, bytesWritten, truncated int64, errCode, errMsg string, flushDB bool) {
	now := nowTimestamp()
	m.mu.Lock()
	state.job.Status = status
	state.job.RowsWritten = rows
	state.job.BytesWritten = bytesWritten
	state.job.TruncatedCells = truncated
	state.job.ErrorCode = errCode
	state.job.ErrorMessage = errMsg
	state.job.UpdatedAt = now
	if status == "succeeded" || status == "failed" || status == "cancelled" {
		fin := now
		state.job.FinishedAt = &fin
	}
	snapshot := state.job
	m.mu.Unlock()

	if flushDB && m.store != nil {
		_ = m.store.UpdateDatabaseExportJob(context.Background(), exportRecordFromJob(snapshot))
	}
}

func (m *Manager) executeExportPipeline(ctx context.Context, state *activeExportState, siteCtx *SiteContext, conn *Connection) error {
	f, err := os.OpenFile(state.job.ArtifactPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return NewError(CodeExportFailed, "open export artifact: "+err.Error())
	}
	defer f.Close()

	bw := bufio.NewWriterSize(f, 64*1024)
	cw := &countingWriter{w: bw}
	flushBuf := bw.Flush

	if state.job.Format == "ddl" {
		catRes, err := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
			Action:   "ddl",
			Database: state.job.TableRef.Database,
			Schema:   state.job.TableRef.Schema,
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
		m.updateExportState(state, "running", 1, cw.n, 0, "", "", false)
		return nil
	}

	opts := ExportOptions{}
	if state.job.Options != nil {
		opts = *state.job.Options
	}
	pageSize := opts.PageSize
	if pageSize <= 0 || pageSize > MaxRowsLimit {
		pageSize = DefaultMaxRows
	}
	previewBytes := opts.PreviewBytes
	if previewBytes <= 0 {
		previewBytes = ExportPreviewBytes
	}
	if previewBytes > MaxExportPreviewBytes {
		previewBytes = MaxExportPreviewBytes
	}

	family := FamilyForEngine(conn.Engine)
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
		if sess := m.getSession(sessionID); sess != nil && sess.Mode == "stateful" && sess.Capabilities.Cursors {
			useCursor = true
		}
	}

	defer func() {
		if cursorID != "" && sessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = m.CloseCursor(closeCtx, siteCtx, conn, sessionID, cursorID)
		}
	}()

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
				SQL:          state.job.SourceSQL,
				MaxRows:      pageSize,
				MaxBytes:     MaxBytesLimit,
				PreviewBytes: previewBytes,
				TimeoutMS:    conn.QueryTimeoutMS,
				SkipHistory:  true,
			})
			if err == nil && qr != nil && qr.CursorID != "" {
				cursorID = qr.CursorID
			}
		default:
			pagedSQL := WrapPagination(family, "", state.job.SourceSQL, pageSize, offset)
			qr, err = m.Query(ctx, siteCtx, conn, QueryRequest{
				SessionID:    sessionID,
				SQL:          pagedSQL,
				MaxRows:      pageSize,
				MaxBytes:     MaxBytesLimit,
				PreviewBytes: previewBytes,
				TimeoutMS:    conn.QueryTimeoutMS,
				SkipHistory:  true,
			})
		}
		if err != nil {
			return err
		}

		if !wroteHeader {
			if err := writer.WriteHeader(qr.Columns); err != nil {
				return err
			}
			wroteHeader = true
		}

		for _, row := range qr.Rows {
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
			if err := writer.WriteRow(qr.Columns, row); err != nil {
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
			if !qr.HasMore || qr.CursorID == "" {
				break
			}
			cursorID = qr.CursorID
		} else {
			if len(qr.Rows) < pageSize {
				break
			}
			offset += len(qr.Rows)
		}
	}

	if err := writer.Close(); err != nil {
		return err
	}
	if err := flushBuf(); err != nil {
		return err
	}
	m.updateExportState(state, "running", totalRows, cw.n, truncatedCells, "", "", false)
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

func (m *Manager) CancelExport(ctx context.Context, siteID, jobID string) (*ExportJob, error) {
	m.mu.Lock()
	st, ok := m.exports[jobID]
	if ok && st.job.SiteID == siteID {
		cancelFn := st.cancel
		st.job.Status = "cancelled"
		st.job.ErrorCode = CodeExportCancelled
		st.job.ErrorMessage = "export cancelled by user"
		now := nowTimestamp()
		st.job.UpdatedAt = now
		st.job.FinishedAt = &now
		cp := st.job
		m.mu.Unlock()
		if cancelFn != nil {
			cancelFn()
		}
		_ = m.store.UpdateDatabaseExportJob(ctx, exportRecordFromJob(cp))
		return &cp, nil
	}
	m.mu.Unlock()

	rec, err := m.store.GetDatabaseExportJob(ctx, siteID, jobID)
	if err != nil {
		return nil, err
	}
	job := exportJobFromRecord(*rec)
	if job.Status == "queued" || job.Status == "running" {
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
	_, _ = m.CancelExport(ctx, siteID, jobID)
	rec, err := m.store.GetDatabaseExportJob(ctx, siteID, jobID)
	if err != nil {
		return err
	}
	if rec.ArtifactPath != "" {
		_ = os.Remove(rec.ArtifactPath)
	}
	return m.store.DeleteDatabaseExportJob(ctx, siteID, jobID)
}

func (m *Manager) CancelExportsForConnection(siteID, connID string) {
	m.mu.Lock()
	var cancels []context.CancelFunc
	for _, st := range m.exports {
		if st.job.SiteID == siteID && st.job.ConnectionID == connID && st.cancel != nil {
			cancels = append(cancels, st.cancel)
		}
	}
	m.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

func (m *Manager) CancelExportsForSite(siteID string) {
	m.mu.Lock()
	var cancels []context.CancelFunc
	for _, st := range m.exports {
		if st.job.SiteID == siteID && st.cancel != nil {
			cancels = append(cancels, st.cancel)
		}
	}
	delete(m.exportQueues, siteID)
	m.mu.Unlock()
	for _, fn := range cancels {
		fn()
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

func (f *jsonExportFormatter) WriteRow(_ []ColumnMeta, row []any) error {
	if f.rowIdx > 0 {
		if _, err := io.WriteString(f.w, ","); err != nil {
			return err
		}
	}
	b, err := json.Marshal(row)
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
	w io.Writer
}

func (f *jsonlExportFormatter) WriteHeader(_ []ColumnMeta) error { return nil }

func (f *jsonlExportFormatter) WriteRow(cols []ColumnMeta, row []any) error {
	obj := make(map[string]any, len(cols))
	for i, c := range cols {
		key := c.Label
		if key == "" {
			key = c.Name
		}
		if i < len(row) {
			obj[key] = row[i]
		} else {
			obj[key] = nil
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
