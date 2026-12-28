package dbmanager

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

type exportPipelineState struct {
	state             *activeExportState
	siteCtx           *SiteContext
	conn              *Connection
	opts              ExportOptions
	exportDB          string
	exportSchema      string
	family            string
	flavor            string
	pageSize          int
	previewBytes      int
	useCursor         bool
	sessionID         string
	cursorID          string
	useKeyset         bool
	keysetCols        []ColumnMeta
	lastKeyVals       []any
	fallbackSourceSQL string
	offset            int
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

	var exportDB, exportSchema string
	if state.job.TableRef != nil {
		exportDB = strings.TrimSpace(state.job.TableRef.Database)
		exportSchema = strings.TrimSpace(state.job.TableRef.Schema)
	}

	if state.job.Format == "ddl" {
		if err := m.writeExportDDL(ctx, state, siteCtx, conn, exportDB, exportSchema, cw); err != nil {
			return err
		}
		if err := bw.Flush(); err != nil {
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

	p, err := m.initExportPipelineState(ctx, state, siteCtx, conn, exportDB, exportSchema)
	if err != nil {
		return err
	}
	defer func() {
		if p.cursorID != "" && p.sessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = m.CloseCursor(closeCtx, siteCtx, conn, p.sessionID, p.cursorID)
		}
	}()

	writer, err := newExportFormatter(state.job.Format, p.family, state.job.TableRef, p.opts, cw)
	if err != nil {
		return err
	}

	totalRows, truncatedCells, err := m.streamExportPages(ctx, p, writer, cw, bw.Flush)
	if err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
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

func (m *Manager) writeExportDDL(ctx context.Context, state *activeExportState, siteCtx *SiteContext, conn *Connection, exportDB, exportSchema string, cw io.Writer) error {
	sessionID := ""
	if state.job.Options != nil {
		sessionID = strings.TrimSpace(state.job.Options.SessionID)
	}
	catRes, err := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
		SessionID: sessionID,
		Action:    "ddl",
		Database:  exportDB,
		Schema:    exportSchema,
		Table:     state.job.TableRef.Table,
		Refresh:   true,
	})
	if err != nil {
		return err
	}
	_, err = io.WriteString(cw, catRes.DDL+"\n")
	return err
}

func (m *Manager) initExportPipelineState(ctx context.Context, state *activeExportState, siteCtx *SiteContext, conn *Connection, exportDB, exportSchema string) (*exportPipelineState, error) {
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
	p := &exportPipelineState{
		state:             state,
		siteCtx:           siteCtx,
		conn:              conn,
		opts:              opts,
		exportDB:          exportDB,
		exportSchema:      exportSchema,
		family:            family,
		flavor:            flavor,
		pageSize:          pageSize,
		previewBytes:      previewBytes,
		sessionID:         opts.SessionID,
		cursorID:          opts.CursorID,
		fallbackSourceSQL: state.job.SourceSQL,
	}

	if p.sessionID != "" {
		if sess := m.getSession(p.sessionID); sess != nil &&
			sess.SiteID == siteCtx.SiteID &&
			sess.ConnectionID == conn.ID &&
			(sess.ConfigHash == "" || sess.ConfigHash == conn.ConfigHash()) {
			if sess.Flavor != "" {
				p.flavor = sess.Flavor
			}
			dbMatch := exportDB == "" || conn.Engine == EngineSQLite || strings.EqualFold(exportDB, sess.Database)
			if dbMatch && sess.Mode == "stateful" && sess.Capabilities.Cursors {
				p.useCursor = true
			} else if !dbMatch {
				p.sessionID = ""
				p.cursorID = ""
			}
		} else {
			p.sessionID = ""
			p.cursorID = ""
		}
	}
	if isInMemorySQLite(conn) && p.sessionID == "" {
		return nil, NewError(CodeSessionNotFound, "in-memory SQLite export requires an active database session")
	}

	if !p.useCursor && state.job.TableRef != nil && strings.TrimSpace(state.job.TableRef.Table) != "" {
		isGeneratedTable := state.generatedTableSQL || strings.TrimSpace(state.job.SourceSQL) == buildTableSelectSQL(p.family, state.job.TableRef)
		if isGeneratedTable {
			resolvedCols, err := m.resolveExportKeysetColumns(ctx, siteCtx, conn, p.sessionID, exportDB, exportSchema, state.job.TableRef)
			if err != nil {
				return nil, err
			}
			if len(resolvedCols) > 0 {
				p.useKeyset = true
				p.keysetCols = resolvedCols
				p.fallbackSourceSQL = buildTableSelectSQLWithOrder(p.family, state.job.TableRef, p.keysetCols)
			}
		}
	}
	return p, nil
}

func (m *Manager) fetchNextExportPage(ctx context.Context, p *exportPipelineState) (*QueryResult, error) {
	switch {
	case p.useCursor && p.cursorID != "":
		return m.FetchCursor(ctx, p.siteCtx, p.conn, FetchRequest{
			SessionID:    p.sessionID,
			CursorID:     p.cursorID,
			MaxRows:      p.pageSize,
			MaxBytes:     MaxBytesLimit,
			PreviewBytes: p.previewBytes,
			TimeoutMS:    p.conn.QueryTimeoutMS,
		})
	case p.useCursor && p.offset == 0:
		qr, err := m.Query(ctx, p.siteCtx, p.conn, QueryRequest{
			SessionID:    p.sessionID,
			Database:     p.exportDB,
			Schema:       p.exportSchema,
			SQL:          p.state.job.SourceSQL,
			MaxRows:      p.pageSize,
			MaxBytes:     MaxBytesLimit,
			PreviewBytes: p.previewBytes,
			TimeoutMS:    p.conn.QueryTimeoutMS,
			ReadOnly:     true,
			SkipHistory:  true,
		})
		if err == nil && qr != nil && qr.CursorID != "" {
			p.cursorID = qr.CursorID
		}
		return qr, err
	default:
		var pagedSQL string
		if p.useKeyset {
			ksSQL, ksErr := BuildKeysetQuery(p.family, p.flavor, p.state.job.TableRef, p.keysetCols, p.lastKeyVals, p.pageSize)
			if ksErr == nil {
				pagedSQL = ksSQL
			} else {
				p.useKeyset = false
				p.lastKeyVals = nil
				pagedSQL = buildFallbackPaginatedSQL(p.family, p.flavor, p.fallbackSourceSQL, p.state.job.TableRef, p.keysetCols, p.pageSize, p.offset)
			}
		} else {
			pagedSQL = buildFallbackPaginatedSQL(p.family, p.flavor, p.fallbackSourceSQL, p.state.job.TableRef, p.keysetCols, p.pageSize, p.offset)
		}
		return m.Query(ctx, p.siteCtx, p.conn, QueryRequest{
			SessionID:    p.sessionID,
			Database:     p.exportDB,
			Schema:       p.exportSchema,
			SQL:          pagedSQL,
			MaxRows:      p.pageSize,
			MaxBytes:     MaxBytesLimit,
			PreviewBytes: p.previewBytes,
			TimeoutMS:    p.conn.QueryTimeoutMS,
			ReadOnly:     true,
			SkipHistory:  true,
		})
	}
}

func (m *Manager) streamExportPages(ctx context.Context, p *exportPipelineState, writer exportFormatter, cw *countingWriter, flushBuf func() error) (int64, int64, error) {
	var (
		totalRows      int64
		truncatedCells int64
		wroteHeader    bool
		lastFlush      = time.Now()
	)
	for {
		if ctx.Err() != nil {
			return totalRows, truncatedCells, ctx.Err()
		}
		qr, err := m.fetchNextExportPage(ctx, p)
		if err != nil {
			return totalRows, truncatedCells, err
		}
		cols, rows := stripPaginationHelperColumn(p.family, qr.Columns, qr.Rows)
		if len(rows) == 0 && (qr.HasMore || qr.BudgetExhausted) {
			return totalRows, truncatedCells, NewError(CodeResultTooLarge, "export row exceeds maximum response byte budget and made zero progress")
		}
		if !wroteHeader {
			if err := writer.WriteHeader(cols); err != nil {
				return totalRows, truncatedCells, err
			}
			wroteHeader = true
		}
		for _, row := range rows {
			if p.opts.MaxRows > 0 && totalRows >= p.opts.MaxRows {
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
				return totalRows, truncatedCells, err
			}
			totalRows++
		}

		_ = flushBuf()
		shouldFlush := time.Since(lastFlush) >= exportProgressFlushInterval
		m.updateExportState(p.state, "running", totalRows, cw.n, truncatedCells, "", "", shouldFlush)
		if shouldFlush {
			lastFlush = time.Now()
		}

		if p.opts.MaxRows > 0 && totalRows >= p.opts.MaxRows {
			break
		}
		if p.useCursor {
			if !qr.HasMore {
				break
			}
			if qr.CursorID == "" {
				return totalRows, truncatedCells, NewError(CodeExportFailed, "server reported more rows without a continuation cursor")
			}
			p.cursorID = qr.CursorID
			continue
		}
		if len(rows) == 0 {
			break
		}
		p.offset += len(rows)
		if len(rows) < p.pageSize && !qr.HasMore && !qr.BudgetExhausted {
			break
		}
		if p.useKeyset {
			nextVals, updatedKeyCols, ok := extractLastKeysetValues(cols, rows[len(rows)-1], p.keysetCols)
			if ok {
				p.keysetCols = updatedKeyCols
				p.lastKeyVals = nextVals
			} else {
				p.useKeyset = false
				p.lastKeyVals = nil
			}
		}
	}
	return totalRows, truncatedCells, nil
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
