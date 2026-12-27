package dbmanager

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
)

type PlannedMutation struct {
	SQL        string
	PreviewSQL string
	Params     []BindParam
	MinAff     *int64
	MaxAff     *int64
}

func BuildMutationPlan(runtime, engine, schema, table string, ops []MutateOperation) ([]PlannedMutation, error) {
	return BuildMutationPlanForFamily(runtime, FamilyForEngine(engine), schema, table, ops)
}

func BuildMutationPlanForFamily(runtime, family, schema, table string, ops []MutateOperation) ([]PlannedMutation, error) {
	topSchema := strings.TrimSpace(schema)
	topTable := strings.TrimSpace(table)
	if topTable == "" {
		return nil, NewError(CodeInvalidArgument, "table is required for mutate")
	}
	if len(ops) == 0 {
		return nil, NewError(CodeInvalidArgument, "at least one mutation operation is required")
	}
	for idx, op := range ops {
		if opTable := strings.TrimSpace(op.Table); opTable != "" && opTable != topTable {
			return nil, NewError(CodeInvalidArgument, fmt.Sprintf("operations[%d]: target table %q does not match batch table %q", idx, opTable, topTable))
		}
		if opSchema := strings.TrimSpace(op.Schema); opSchema != "" && opSchema != topSchema {
			return nil, NewError(CodeInvalidArgument, fmt.Sprintf("operations[%d]: target schema %q does not match batch schema %q", idx, opSchema, topSchema))
		}
	}
	if !IsValidDialectFamily(family) {
		family = FamilyPostgreSQL
	}
	qualified := QualifyTable(family, topSchema, topTable)
	plan := make([]PlannedMutation, 0, len(ops))

	for idx, op := range ops {
		kind := strings.ToLower(strings.TrimSpace(op.Op))
		switch kind {
		case "insert":
			if len(op.Values) == 0 {
				return nil, NewError(CodeInvalidArgument, fmt.Sprintf("operations[%d]: insert requires non-empty values", idx))
			}
			cols := sortedAnyMapKeys(op.Values)
			quotedCols := make([]string, len(cols))
			placeholders := make([]string, len(cols))
			previewVals := make([]string, len(cols))
			params := make([]BindParam, 0, len(cols))
			for i, col := range cols {
				quotedCols[i] = QuoteIdent(family, col)
				bp, previewLit, valErr := valueToBindParam(family, col, op.Values[col], lookupColumnKind(op.ColumnTypes, col))
				if valErr != nil {
					return nil, valErr
				}
				params = append(params, bp)
				placeholders[i] = PlaceholderForFamily(runtime, family, len(params))
				previewVals[i] = previewLit
			}
			one := int64(1)
			plan = append(plan, PlannedMutation{
				SQL:        fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", qualified, strings.Join(quotedCols, ", "), strings.Join(placeholders, ", ")),
				PreviewSQL: fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", qualified, strings.Join(quotedCols, ", "), strings.Join(previewVals, ", ")),
				Params:     params,
				MinAff:     &one,
				MaxAff:     &one,
			})

		case "update":
			if len(op.Keys) == 0 {
				return nil, NewError(CodeInvalidArgument, fmt.Sprintf("operations[%d]: update requires non-empty primary/unique keys", idx))
			}
			if len(op.Values) == 0 {
				return nil, NewError(CodeInvalidArgument, fmt.Sprintf("operations[%d]: update requires non-empty values", idx))
			}
			valCols := sortedAnyMapKeys(op.Values)
			keyCols := sortedAnyMapKeys(op.Keys)
			var setParts, previewSetParts []string
			var whereParts, previewWhereParts []string
			var params []BindParam
			for _, col := range valCols {
				bp, previewLit, valErr := valueToBindParam(family, col, op.Values[col], lookupColumnKind(op.ColumnTypes, col))
				if valErr != nil {
					return nil, valErr
				}
				params = append(params, bp)
				setParts = append(setParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), PlaceholderForFamily(runtime, family, len(params))))
				previewSetParts = append(previewSetParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), previewLit))
			}
			for _, col := range keyCols {
				v := op.Keys[col]
				if v == nil {
					whereParts = append(whereParts, QuoteIdent(family, col)+" IS NULL")
					previewWhereParts = append(previewWhereParts, QuoteIdent(family, col)+" IS NULL")
					continue
				}
				bp, previewLit, valErr := valueToBindParam(family, col, v, lookupColumnKind(op.ColumnTypes, col))
				if valErr != nil {
					return nil, valErr
				}
				params = append(params, bp)
				whereParts = append(whereParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), PlaceholderForFamily(runtime, family, len(params))))
				previewWhereParts = append(previewWhereParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), previewLit))
			}
			one := int64(1)
			plan = append(plan, PlannedMutation{
				SQL:        fmt.Sprintf("UPDATE %s SET %s WHERE %s", qualified, strings.Join(setParts, ", "), strings.Join(whereParts, " AND ")),
				PreviewSQL: fmt.Sprintf("UPDATE %s SET %s WHERE %s", qualified, strings.Join(previewSetParts, ", "), strings.Join(previewWhereParts, " AND ")),
				Params:     params,
				MaxAff:     &one,
			})

		case "delete":
			if len(op.Keys) == 0 {
				return nil, NewError(CodeInvalidArgument, fmt.Sprintf("operations[%d]: delete requires non-empty primary/unique keys", idx))
			}
			keyCols := sortedAnyMapKeys(op.Keys)
			var whereParts, previewWhereParts []string
			var params []BindParam
			for _, col := range keyCols {
				v := op.Keys[col]
				if v == nil {
					whereParts = append(whereParts, QuoteIdent(family, col)+" IS NULL")
					previewWhereParts = append(previewWhereParts, QuoteIdent(family, col)+" IS NULL")
					continue
				}
				bp, previewLit, valErr := valueToBindParam(family, col, v, lookupColumnKind(op.ColumnTypes, col))
				if valErr != nil {
					return nil, valErr
				}
				params = append(params, bp)
				whereParts = append(whereParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), PlaceholderForFamily(runtime, family, len(params))))
				previewWhereParts = append(previewWhereParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), previewLit))
			}
			one := int64(1)
			plan = append(plan, PlannedMutation{
				SQL:        fmt.Sprintf("DELETE FROM %s WHERE %s", qualified, strings.Join(whereParts, " AND ")),
				PreviewSQL: fmt.Sprintf("DELETE FROM %s WHERE %s", qualified, strings.Join(previewWhereParts, " AND ")),
				Params:     params,
				MinAff:     &one,
				MaxAff:     &one,
			})

		default:
			return nil, NewError(CodeInvalidArgument, fmt.Sprintf("operations[%d]: unsupported op %q (must be insert, update, or delete)", idx, op.Op))
		}
	}
	return plan, nil
}

func savepointSQL(family, name string) (createSQL, rollbackSQL, releaseSQL string) {
	switch family {
	case FamilySQLServer:
		return "SAVE TRANSACTION " + name, "ROLLBACK TRANSACTION " + name, ""
	case FamilyOracle:
		return "SAVEPOINT " + name, "ROLLBACK TO SAVEPOINT " + name, ""
	default:
		return "SAVEPOINT " + name, "ROLLBACK TO SAVEPOINT " + name, "RELEASE SAVEPOINT " + name
	}
}

func (m *Manager) evictAndBestEffortClose(ctx context.Context, siteCtx *SiteContext, sess *ActiveSession) {
	if sess == nil {
		return
	}
	m.evictSession(sess.SessionID)
	if sess.Mode == "stateful" && sess.RemoteSID != "" {
		_, _, _ = m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:    "close",
			SID:       sess.RemoteSID,
			TimeoutMS: 3000,
		}, true, nil)
	}
}

func planRequiresParameterizedExec(family string, plan []PlannedMutation) bool {
	for _, pm := range plan {
		for _, bp := range pm.Params {
			switch bp.Kind {
			case "binary", "date", "time", "timestamp", "timestamp_tz":
				return true
			case "text":
				if family != FamilyMySQL {
					if s, ok := bp.Value.(string); ok && strings.IndexByte(s, 0) >= 0 {
						return true
					}
				}
			}
		}
	}
	return false
}

func batchSQLBytes(stmts []string) int {
	total := 0
	for _, s := range stmts {
		total += len(s)
	}
	return total
}

func buildStatementBounds(plan []PlannedMutation) []AffBounds {
	bounds := make([]AffBounds, len(plan))
	for i, pm := range plan {
		bounds[i] = AffBounds{MinAff: pm.MinAff, MaxAff: pm.MaxAff}
	}
	return bounds
}

func (m *Manager) MutateRows(ctx context.Context, siteCtx *SiteContext, conn *Connection, req MutateRequest) (*MutateResult, error) {
	if strings.TrimSpace(req.Table) == "" && len(req.Operations) > 0 {
		req.Table = strings.TrimSpace(req.Operations[0].Table)
	}
	if strings.TrimSpace(req.Schema) == "" && len(req.Operations) > 0 {
		req.Schema = strings.TrimSpace(req.Operations[0].Schema)
	}
	if !req.PreviewSQL && conn.ReadOnly {
		return nil, NewError(CodeReadOnlyViolation, "read-only connection does not permit row mutations")
	}
	family := m.ResolveConnectionFamily(conn, req.SessionID)
	ops := m.enrichMutationColumnTypes(ctx, siteCtx, conn, req)
	plan, err := BuildMutationPlanForFamily(siteCtx.Runtime, family, req.Schema, req.Table, ops)
	if err != nil {
		return nil, err
	}

	previewSQLs := make([]string, len(plan))
	for i, p := range plan {
		previewSQLs[i] = p.PreviewSQL
	}
	if req.PreviewSQL {
		return &MutateResult{
			OK:         true,
			PreviewSQL: previewSQLs,
		}, nil
	}

	started := time.Now()
	cfg := conn.ConnectionConfig
	if req.Database != "" && cfg.Engine != EngineSQLite {
		cfg.Database = req.Database
	}
	if req.Schema != "" {
		cfg.Schema = req.Schema
	}

	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	if err := validateSessionDatabaseContext(sess, conn.Engine, req.Database); err != nil {
		return nil, err
	}
	if conn.ReadOnly || (sess != nil && (sess.ReadOnly || sess.TxReadOnly)) {
		return nil, NewError(CodeReadOnlyViolation, "read-only session does not permit row mutations")
	}

	if sess != nil && sess.Mode == "stateful" {
		return m.mutateRowsStateful(ctx, siteCtx, conn, sess, req, plan, previewSQLs, started)
	}
	return m.mutateRowsStateless(ctx, siteCtx, conn, cfg, req, plan, previewSQLs, started)
}

func (m *Manager) mutateRowsStateful(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	sess *ActiveSession,
	req MutateRequest,
	plan []PlannedMutation,
	previewSQLs []string,
	started time.Time,
) (*MutateResult, error) {
	if sess.Transaction == "failed" {
		return nil, NewError(CodeTransactionStateError, "current transaction is aborted; roll back the transaction before applying mutations")
	}
	family, _, _ := m.resolveConnectionFamily(conn, sess)

	if res, handled, err := m.tryStatefulBatchMutate(ctx, siteCtx, conn, sess, family, req, plan, previewSQLs, started); handled {
		return res, err
	}
	return m.mutateRowsStatefulSequential(ctx, siteCtx, conn, sess, family, req, plan, previewSQLs, started)
}

func (m *Manager) tryStatefulBatchMutate(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	sess *ActiveSession,
	family string,
	req MutateRequest,
	plan []PlannedMutation,
	previewSQLs []string,
	started time.Time,
) (*MutateResult, bool, error) {
	if len(plan) <= 1 || planRequiresParameterizedExec(family, plan) || batchSQLBytes(previewSQLs) > MaxBatchSQLBytes {
		return nil, false, nil
	}
	batchParams := ActionParams{
		Action:          "exec",
		SID:             sess.RemoteSID,
		Statements:      previewSQLs,
		StatementBounds: buildStatementBounds(plan),
		Atomic:          true,
		TimeoutMS:       req.TimeoutMS,
	}
	withinCarrierBudget := EnforceCarrierBudget(BuildPluginArgs(batchParams), siteCtx.TrafficProfile, siteCtx.StreamUpgraded) == nil
	if !withinCarrierBudget {
		return nil, false, nil
	}
	decoded, _, execErr := m.invokePlugin(ctx, siteCtx, batchParams, true, sess)
	if execErr == nil {
		var totalAff int64
		var results []StatementResult
		if decoded != nil && decoded.Result != nil {
			totalAff = decoded.Result.AffectedRows
			results = decoded.Result.Results
			if totalAff == 0 && len(results) > 0 {
				for _, r := range results {
					totalAff += r.AffectedRows
				}
			}
			for i := range results {
				if results[i].SQL == "" && results[i].Index >= 0 && results[i].Index < len(previewSQLs) {
					results[i].SQL = previewSQLs[results[i].Index]
				}
			}
			m.syncSessionFromResult(sess, conn, decoded.Result)
		}
		elapsed := time.Since(started).Milliseconds()
		m.recordQueryHistory(siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", &QueryResult{
			Kind:         "update",
			AffectedRows: totalAff,
			ElapsedMS:    elapsed,
		}, nil, elapsed)
		return &MutateResult{
			OK:           true,
			AffectedRows: totalAff,
			Applied:      len(plan),
			ElapsedMS:    elapsed,
			PreviewSQL:   previewSQLs,
			Results:      results,
		}, true, nil
	}

	dbErr, ok := errors.AsType[*Error](execErr)
	if ok && sess.Transaction == "active" && dbErr.Code == CodeCapabilityUnsupported {
		// Remote plugin cannot create a savepoint via driver API; fall through to
		// explicit SQL savepoint + sequential parameterized execution.
		return nil, false, nil
	}
	if !ok {
		dbErr = NewError(CodeExecFailed, execErr.Error())
	}
	if sess.Transaction == "active" && dbErr.Code == CodeTransactionStateError {
		m.mu.Lock()
		if live := m.sessions[sess.SessionID]; live != nil && live.Transaction == "active" {
			live.Transaction = "failed"
		}
		m.mu.Unlock()
	}
	elapsed := time.Since(started).Milliseconds()
	m.recordQueryHistory(siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", nil, dbErr, elapsed)
	return &MutateResult{
		OK:           false,
		AffectedRows: 0,
		Applied:      0,
		FailedIndex:  dbErr.FailedIndex,
		ErrorCode:    dbErr.Code,
		ErrorMessage: dbErr.Message,
		SQLState:     dbErr.SQLState,
		VendorCode:   dbErr.VendorCode,
		ElapsedMS:    elapsed,
		PreviewSQL:   previewSQLs,
	}, true, dbErr
}

func (m *Manager) rollbackStatefulMutation(
	siteCtx *SiteContext,
	sess *ActiveSession,
	startedTx, usedSavepoint bool,
	spRollbackSQL, spReleaseSQL string,
) bool {
	cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cleanCancel()

	if startedTx {
		if _, _, rbErr := m.invokePlugin(cleanCtx, siteCtx, ActionParams{
			Action:    "tx",
			SID:       sess.RemoteSID,
			Op:        "rollback",
			TimeoutMS: 5000,
		}, true, sess); rbErr == nil {
			return true
		}
		m.evictAndBestEffortClose(cleanCtx, siteCtx, sess)
		return false
	}
	if !usedSavepoint {
		return false
	}
	if _, _, rbErr := m.invokePlugin(cleanCtx, siteCtx, ActionParams{
		Action:    "exec",
		SID:       sess.RemoteSID,
		SQL:       spRollbackSQL,
		TimeoutMS: 5000,
	}, true, sess); rbErr == nil {
		if spReleaseSQL != "" {
			_, _, _ = m.invokePlugin(cleanCtx, siteCtx, ActionParams{
				Action:    "exec",
				SID:       sess.RemoteSID,
				SQL:       spReleaseSQL,
				TimeoutMS: 5000,
			}, true, sess)
		}
		return true
	}
	m.evictAndBestEffortClose(cleanCtx, siteCtx, sess)
	return false
}

func (m *Manager) mutateRowsStatefulSequential(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	sess *ActiveSession,
	family string,
	req MutateRequest,
	plan []PlannedMutation,
	previewSQLs []string,
	started time.Time,
) (*MutateResult, error) {
	startedTx := false
	usedSavepoint := false
	const spName = "sp_mut_batch"
	spCreateSQL, spRollbackSQL, spReleaseSQL := savepointSQL(family, spName)

	if sess.Transaction == "active" {
		if _, _, spErr := m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:    "exec",
			SID:       sess.RemoteSID,
			SQL:       spCreateSQL,
			TimeoutMS: 5000,
		}, true, sess); spErr != nil {
			return nil, spErr
		}
		usedSavepoint = true
	} else {
		if _, _, txErr := m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:    "tx",
			SID:       sess.RemoteSID,
			Op:        "begin",
			TimeoutMS: 10000,
		}, true, sess); txErr != nil {
			return nil, txErr
		}
		startedTx = true
	}

	var totalAff int64
	var results []StatementResult
	for i, pm := range plan {
		decoded, _, execErr := m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:    "exec",
			SID:       sess.RemoteSID,
			SQL:       pm.SQL,
			Params:    pm.Params,
			MinAff:    pm.MinAff,
			MaxAff:    pm.MaxAff,
			TimeoutMS: req.TimeoutMS,
		}, true, sess)
		if execErr != nil {
			rolledBack := m.rollbackStatefulMutation(siteCtx, sess, startedTx, usedSavepoint, spRollbackSQL, spReleaseSQL)
			failedIdx := i
			dbErr, ok := errors.AsType[*Error](execErr)
			if !ok {
				dbErr = NewError(CodeExecFailed, execErr.Error())
			}
			dbErr.FailedIndex = &failedIdx
			reportedAff := totalAff
			reportedApplied := i
			if rolledBack {
				reportedAff = 0
				reportedApplied = 0
			} else {
				if dbErr.Details == nil {
					dbErr.Details = map[string]any{}
				}
				dbErr.Details["rollback_failed"] = true
			}
			elapsed := time.Since(started).Milliseconds()
			m.recordQueryHistory(siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", nil, dbErr, elapsed)
			return &MutateResult{
				OK:           false,
				AffectedRows: reportedAff,
				Applied:      reportedApplied,
				FailedIndex:  &failedIdx,
				ErrorCode:    dbErr.Code,
				ErrorMessage: dbErr.Message,
				SQLState:     dbErr.SQLState,
				VendorCode:   dbErr.VendorCode,
				ElapsedMS:    elapsed,
				PreviewSQL:   previewSQLs,
				Results:      results,
			}, dbErr
		}
		aff := decoded.Result.AffectedRows
		totalAff += aff
		results = append(results, StatementResult{
			Index:        i,
			SQL:          pm.PreviewSQL,
			Kind:         "update",
			AffectedRows: aff,
			ElapsedMS:    decoded.Result.ElapsedMS,
		})
	}

	if startedTx {
		if _, _, commitErr := m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:    "tx",
			SID:       sess.RemoteSID,
			Op:        "commit",
			TimeoutMS: 10000,
		}, true, sess); commitErr != nil {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _, _ = m.invokePlugin(cleanCtx, siteCtx, ActionParams{
				Action:    "tx",
				SID:       sess.RemoteSID,
				Op:        "rollback",
				TimeoutMS: 5000,
			}, true, sess)
			m.evictAndBestEffortClose(cleanCtx, siteCtx, sess)
			cleanCancel()
			return nil, commitErr
		}
	} else if usedSavepoint && spReleaseSQL != "" {
		if _, _, relErr := m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:    "exec",
			SID:       sess.RemoteSID,
			SQL:       spReleaseSQL,
			TimeoutMS: 5000,
		}, true, sess); relErr != nil {
			return nil, relErr
		}
	}

	elapsed := time.Since(started).Milliseconds()
	m.recordQueryHistory(siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", &QueryResult{
		Kind:         "update",
		AffectedRows: totalAff,
		ElapsedMS:    elapsed,
	}, nil, elapsed)

	return &MutateResult{
		OK:           true,
		AffectedRows: totalAff,
		Applied:      len(plan),
		ElapsedMS:    elapsed,
		PreviewSQL:   previewSQLs,
		Results:      results,
	}, nil
}

func (m *Manager) mutateRowsStateless(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	cfg ConnectionConfig,
	req MutateRequest,
	plan []PlannedMutation,
	previewSQLs []string,
	started time.Time,
) (*MutateResult, error) {
	spec, err := BuildConnectionSpec(siteCtx.Runtime, cfg)
	if err != nil {
		return nil, err
	}
	var decoded *DecodedPluginResponse
	if len(plan) == 1 {
		decoded, _, err = m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:    "exec",
			ConnSpec:  spec,
			SQL:       plan[0].SQL,
			Params:    plan[0].Params,
			MinAff:    plan[0].MinAff,
			MaxAff:    plan[0].MaxAff,
			TimeoutMS: req.TimeoutMS,
		}, true, nil)
	} else {
		decoded, _, err = m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:          "exec",
			ConnSpec:        spec,
			Statements:      previewSQLs,
			StatementBounds: buildStatementBounds(plan),
			Atomic:          true,
			TimeoutMS:       req.TimeoutMS,
		}, true, nil)
	}
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		dbErr, ok := errors.AsType[*Error](err)
		if !ok {
			dbErr = NewError(CodeExecFailed, err.Error())
		}
		if dbErr.FailedIndex == nil && len(plan) == 1 {
			zero := 0
			dbErr.FailedIndex = &zero
		}
		m.recordQueryHistory(siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", nil, dbErr, elapsed)
		return &MutateResult{
			OK:           false,
			FailedIndex:  dbErr.FailedIndex,
			ErrorCode:    dbErr.Code,
			ErrorMessage: dbErr.Message,
			SQLState:     dbErr.SQLState,
			VendorCode:   dbErr.VendorCode,
			ElapsedMS:    elapsed,
			PreviewSQL:   previewSQLs,
		}, dbErr
	}

	totalAff := decoded.Result.AffectedRows
	if totalAff == 0 && len(decoded.Result.Results) > 0 {
		for _, r := range decoded.Result.Results {
			totalAff += r.AffectedRows
		}
	}
	m.recordQueryHistory(siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", &QueryResult{
		Kind:         "update",
		AffectedRows: totalAff,
		ElapsedMS:    elapsed,
	}, nil, elapsed)

	return &MutateResult{
		OK:           true,
		AffectedRows: totalAff,
		Applied:      len(plan),
		ElapsedMS:    elapsed,
		PreviewSQL:   previewSQLs,
		Results:      decoded.Result.Results,
	}, nil
}

func (m *Manager) enrichMutationColumnTypes(ctx context.Context, siteCtx *SiteContext, conn *Connection, req MutateRequest) []MutateOperation {
	if len(req.Operations) == 0 || strings.TrimSpace(req.Table) == "" {
		return req.Operations
	}
	needsCatalog := false
	for _, op := range req.Operations {
		for col := range op.Keys {
			if lookupColumnKind(op.ColumnTypes, col) == "" {
				needsCatalog = true
				break
			}
		}
		if !needsCatalog {
			for col := range op.Values {
				if lookupColumnKind(op.ColumnTypes, col) == "" {
					needsCatalog = true
					break
				}
			}
		}
		if needsCatalog {
			break
		}
	}
	if !needsCatalog {
		return req.Operations
	}

	var catalogCols []ColumnMeta
	if siteCtx != nil && conn != nil {
		catalogCols = m.lookupCachedTableColumns(siteCtx.SiteID, conn.ID, req.Database, req.Schema, req.Table)
	}
	if len(catalogCols) == 0 && siteCtx != nil && siteCtx.Invoke != nil {
		catSessionID := req.SessionID
		if catSessionID != "" {
			if sess := m.getSession(catSessionID); sess != nil && sess.Mode == "stateful" && sess.Transaction != "none" {
				// Avoid sending catalog probe SQL over a session with an open transaction so a fallback error cannot abort it.
				catSessionID = ""
			}
		}
		if colsRes, err := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
			SessionID: catSessionID,
			Action:    "columns",
			Database:  req.Database,
			Schema:    req.Schema,
			Table:     req.Table,
		}); err == nil && colsRes != nil {
			catalogCols = colsRes.Columns
		}
	}
	if len(catalogCols) == 0 {
		return req.Operations
	}

	colKinds := make(map[string]string, len(catalogCols))
	for _, c := range catalogCols {
		kind := strings.ToLower(strings.TrimSpace(c.Kind))
		if kind == "" || kind == "unknown" {
			kind = inferColumnKind(c.NativeType)
		}
		if kind != "" && kind != "unknown" {
			colKinds[strings.ToLower(strings.TrimSpace(c.Name))] = kind
		}
	}
	if len(colKinds) == 0 {
		return req.Operations
	}

	out := make([]MutateOperation, len(req.Operations))
	for i, op := range req.Operations {
		cloned := op
		merged := make(map[string]string, len(op.ColumnTypes)+len(colKinds))
		maps.Copy(merged, op.ColumnTypes)
		for col := range op.Keys {
			if lookupColumnKind(merged, col) == "" {
				if k, ok := colKinds[strings.ToLower(strings.TrimSpace(col))]; ok {
					merged[col] = k
				}
			}
		}
		for col := range op.Values {
			if lookupColumnKind(merged, col) == "" {
				if k, ok := colKinds[strings.ToLower(strings.TrimSpace(col))]; ok {
					merged[col] = k
				}
			}
		}
		cloned.ColumnTypes = merged
		out[i] = cloned
	}
	return out
}

func (m *Manager) lookupCachedTableColumns(siteID, connID, database, schema, table string) []ColumnMeta {
	prefix := fmt.Sprintf("columns|%s|%s|%s|", database, schema, table)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, probe := range m.probeCache {
		if probe.SiteID != siteID || probe.ConnectionID != connID {
			continue
		}
		for subKey, res := range probe.Catalogs {
			if strings.HasPrefix(subKey, prefix) && res != nil && len(res.Columns) > 0 {
				return res.Columns
			}
		}
	}
	return nil
}
