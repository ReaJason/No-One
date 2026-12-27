package dbmanager

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func isPostgreSQLFamilyEngine(engine string) bool {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
		return true
	default:
		return false
	}
}

func isTransactionAbortSQLState(sqlState string) bool {
	switch strings.ToUpper(strings.TrimSpace(sqlState)) {
	case "25P02", "40001", "40P01":
		return true
	default:
		return false
	}
}

func isTransactionAbortError(engine string, err error) bool {
	if err == nil {
		return false
	}
	if dbErr, ok := errors.AsType[*Error](err); ok {
		switch dbErr.Code {
		case CodeConnectionLost, CodeSessionNotFound, CodeSessionExpired, CodeWorkerAffinityLost, CodePayloadExceedsCarrier:
			return false
		}
		if isTransactionAbortSQLState(dbErr.SQLState) {
			return true
		}
	}
	return isPostgreSQLFamilyEngine(engine)
}

func (m *Manager) markSessionTxFailedIfActive(sess *ActiveSession, engine string, err error) {
	if sess == nil || sess.Mode != "stateful" || sess.Transaction != "active" {
		return
	}
	if !isTransactionAbortError(engine, err) {
		return
	}
	m.mu.Lock()
	if live := m.sessions[sess.SessionID]; live != nil && live.Transaction == "active" {
		live.Transaction = "failed"
	}
	m.mu.Unlock()
}

func (m *Manager) syncSessionFromResult(sess *ActiveSession, conn *Connection, qr *QueryResult) {
	if sess == nil || sess.Mode != "stateful" || qr == nil {
		return
	}
	reportedTx := ""
	if qr.Session != nil {
		tx := strings.ToLower(strings.TrimSpace(qr.Session.Transaction))
		if tx == "none" || tx == "active" || tx == "failed" {
			reportedTx = tx
		}
	}

	batchAborted := false
	if conn != nil && len(qr.Results) > 0 && reportedTx != "none" {
		for _, sr := range qr.Results {
			if sr.ErrorCode != "" || strings.EqualFold(sr.Kind, "error") {
				if isTransactionAbortSQLState(sr.SQLState) || isPostgreSQLFamilyEngine(conn.Engine) {
					batchAborted = true
					break
				}
			}
		}
	}

	var snapshot SessionState
	m.mu.Lock()
	if live := m.sessions[sess.SessionID]; live != nil {
		if reportedTx != "" {
			live.Transaction = reportedTx
			if reportedTx == "none" {
				live.TxReadOnly = false
			}
		}
		if batchAborted && live.Transaction == "active" {
			live.Transaction = "failed"
		}
		snapshot = SessionState{
			SessionID:        live.SessionID,
			Mode:             live.Mode,
			Transaction:      live.Transaction,
			ReadOnly:         live.ReadOnly || live.TxReadOnly,
			BorrowedFromPool: live.BorrowedFromPool,
			Database:         live.Database,
			Schema:           live.Schema,
		}
	} else {
		snapshot = SessionState{
			SessionID:        sess.SessionID,
			Mode:             sess.Mode,
			Transaction:      sess.Transaction,
			ReadOnly:         sess.ReadOnly || sess.TxReadOnly,
			BorrowedFromPool: sess.BorrowedFromPool,
			Database:         sess.Database,
			Schema:           sess.Schema,
		}
		if reportedTx != "" {
			snapshot.Transaction = reportedTx
		}
	}
	m.mu.Unlock()

	if qr.Session == nil {
		qr.Session = &snapshot
	} else {
		qr.Session.SessionID = snapshot.SessionID
		qr.Session.Mode = snapshot.Mode
		qr.Session.Transaction = snapshot.Transaction
		qr.Session.ReadOnly = snapshot.ReadOnly
		if qr.Session.Database == "" {
			qr.Session.Database = snapshot.Database
		}
		if qr.Session.Schema == "" {
			qr.Session.Schema = snapshot.Schema
		}
	}
}

func (m *Manager) Query(ctx context.Context, siteCtx *SiteContext, conn *Connection, req QueryRequest) (*QueryResult, error) {
	if len(req.SQL) > MaxSQLBytes {
		return nil, NewError(CodeInvalidArgument, fmt.Sprintf("SQL exceeds %d byte limit", MaxSQLBytes))
	}
	if strings.TrimSpace(req.SQL) == "" && strings.TrimSpace(req.CursorID) == "" {
		return nil, NewError(CodeInvalidArgument, "sql or cursor_id is required")
	}

	if req.CursorID != "" && strings.TrimSpace(req.SQL) == "" {
		return m.FetchCursor(ctx, siteCtx, conn, FetchRequest{
			SessionID:    req.SessionID,
			CursorID:     req.CursorID,
			MaxRows:      req.MaxRows,
			MaxBytes:     req.MaxBytes,
			PreviewBytes: req.PreviewBytes,
			TimeoutMS:    req.TimeoutMS,
		})
	}

	family := m.ResolveConnectionFamily(conn, req.SessionID)
	readOnlyChecked := false
	if (req.ReadOnly || conn.ReadOnly) && strings.TrimSpace(req.SQL) != "" {
		roClass := ClassifyReadOnly(family, req.SQL)
		if !roClass.Allowed {
			return nil, NewError(CodeReadOnlyViolation, "read-only query rejected: "+roClass.Reason)
		}
		readOnlyChecked = true
	}

	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	if err := validateSessionDatabaseContext(sess, conn.Engine, req.Database); err != nil {
		return nil, err
	}

	family, _, _ = m.resolveConnectionFamily(conn, sess)
	if !readOnlyChecked && sess != nil && (sess.ReadOnly || sess.TxReadOnly) && strings.TrimSpace(req.SQL) != "" {
		roClass := ClassifyReadOnly(family, req.SQL)
		if !roClass.Allowed {
			return nil, NewError(CodeReadOnlyViolation, "read-only query rejected: "+roClass.Reason)
		}
	}

	cfg := conn.ConnectionConfig
	if req.Database != "" && cfg.Engine != EngineSQLite {
		cfg.Database = req.Database
	}
	if req.Schema != "" {
		cfg.Schema = req.Schema
	}
	if req.ReadOnly {
		cfg.ReadOnly = true
	}

	params := ActionParams{
		Action:       "query",
		SQL:          req.SQL,
		Params:       req.Params,
		MaxRows:      req.MaxRows,
		MaxBytes:     req.MaxBytes,
		PreviewBytes: req.PreviewBytes,
		TimeoutMS:    req.TimeoutMS,
		ReadOnly:     cfg.ReadOnly,
	}
	if sess != nil && sess.Mode == "stateful" {
		params.SID = sess.RemoteSID
	} else {
		spec, err := BuildConnectionSpec(siteCtx.Runtime, cfg)
		if err != nil {
			return nil, err
		}
		params.ConnSpec = spec
	}

	started := time.Now()
	decoded, _, err := m.invokePlugin(ctx, siteCtx, params, true, sess)
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		m.markSessionTxFailedIfActive(sess, conn.Engine, err)
		if !req.SkipHistory {
			m.recordQueryHistory(siteCtx.SiteID, conn, req.SQL, "query", nil, err, elapsed)
		}
		return nil, err
	}

	qr := decoded.Result
	if qr.ElapsedMS == 0 {
		qr.ElapsedMS = elapsed
	}
	if sess != nil {
		qr.SessionID = sess.SessionID
		m.syncSessionFromResult(sess, conn, qr)
		if qr.CursorID != "" {
			m.mu.Lock()
			if live := m.sessions[sess.SessionID]; live != nil {
				live.Cursors[qr.CursorID] = time.Now()
			}
			m.mu.Unlock()
		}
	}
	if !req.SkipHistory {
		qr.HistoryID = m.recordQueryHistory(siteCtx.SiteID, conn, req.SQL, qr.Kind, qr, nil, qr.ElapsedMS)
	}
	return qr, nil
}

func (m *Manager) Execute(ctx context.Context, siteCtx *SiteContext, conn *Connection, req ExecuteRequest) (*QueryResult, error) {
	if len(req.SQL) > MaxBatchSQLBytes {
		return nil, NewError(CodeInvalidArgument, fmt.Sprintf("SQL script exceeds %d byte limit", MaxBatchSQLBytes))
	}

	family := m.ResolveConnectionFamily(conn, req.SessionID)
	stmts := req.Statements
	if len(stmts) == 0 {
		if strings.TrimSpace(req.SQL) == "" {
			return nil, NewError(CodeInvalidArgument, "sql or statements is required")
		}
		parsed, err := SplitStatements(family, req.SQL)
		if err != nil {
			return nil, err
		}
		if len(parsed) == 0 {
			return nil, NewError(CodeInvalidArgument, "no executable SQL statements found")
		}
		stmts = make([]string, len(parsed))
		for i, p := range parsed {
			stmts[i] = p.Text
		}
	} else {
		totalLen := 0
		for _, s := range stmts {
			totalLen += len(s)
		}
		if totalLen > MaxBatchSQLBytes {
			return nil, NewError(CodeInvalidArgument, fmt.Sprintf("statements total size exceeds %d byte limit", MaxBatchSQLBytes))
		}
	}

	if conn.ReadOnly {
		for idx, st := range stmts {
			roClass := ClassifyReadOnly(family, st)
			if !roClass.Allowed {
				return nil, NewError(CodeReadOnlyViolation, fmt.Sprintf("read-only connection rejected statement %d: %s", idx+1, roClass.Reason))
			}
		}
	}

	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	if err := validateSessionDatabaseContext(sess, conn.Engine, req.Database); err != nil {
		return nil, err
	}

	family, _, _ = m.resolveConnectionFamily(conn, sess)
	effectiveReadOnly := conn.ReadOnly || (sess != nil && (sess.ReadOnly || sess.TxReadOnly))
	if effectiveReadOnly {
		for idx, st := range stmts {
			roClass := ClassifyReadOnly(family, st)
			if !roClass.Allowed {
				return nil, NewError(CodeReadOnlyViolation, fmt.Sprintf("read-only execute rejected statement %d: %s", idx+1, roClass.Reason))
			}
			if sess != nil && !sess.Capabilities.ReadOnlySession && roClass.HasFunctionCalls {
				return nil, NewError(CodeReadOnlyViolation, fmt.Sprintf("read-only execute rejected statement %d: target backend lacks read_only_session enforcement for function calls", idx+1))
			}
		}
	}

	cfg := conn.ConnectionConfig
	if req.Database != "" && cfg.Engine != EngineSQLite {
		cfg.Database = req.Database
	}
	if req.Schema != "" {
		cfg.Schema = req.Schema
	}
	if effectiveReadOnly {
		cfg.ReadOnly = true
	}

	params := ActionParams{
		Action:       "exec",
		Atomic:       req.Atomic,
		MaxRows:      req.MaxRows,
		MaxBytes:     req.MaxBytes,
		PreviewBytes: req.PreviewBytes,
		TimeoutMS:    req.TimeoutMS,
		ReadOnly:     effectiveReadOnly,
	}
	if len(stmts) == 1 && !req.Atomic {
		params.SQL = stmts[0]
	} else {
		params.Statements = stmts
	}
	if sess != nil && sess.Mode == "stateful" {
		params.SID = sess.RemoteSID
	} else {
		spec, err := BuildConnectionSpec(siteCtx.Runtime, cfg)
		if err != nil {
			return nil, err
		}
		params.ConnSpec = spec
	}

	rawSQLForHist := req.SQL
	if rawSQLForHist == "" {
		rawSQLForHist = strings.Join(stmts, ";\n")
	}

	started := time.Now()
	decoded, _, err := m.invokePlugin(ctx, siteCtx, params, true, sess)
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		m.markSessionTxFailedIfActive(sess, conn.Engine, err)
		m.recordQueryHistory(siteCtx.SiteID, conn, rawSQLForHist, "exec", nil, err, elapsed)
		return nil, err
	}

	qr := decoded.Result
	if qr.ElapsedMS == 0 {
		qr.ElapsedMS = elapsed
	}
	if sess != nil {
		qr.SessionID = sess.SessionID
		m.syncSessionFromResult(sess, conn, qr)
	}
	qr.HistoryID = m.recordQueryHistory(siteCtx.SiteID, conn, rawSQLForHist, qr.Kind, qr, nil, qr.ElapsedMS)
	return qr, nil
}

func (m *Manager) FetchCursor(ctx context.Context, siteCtx *SiteContext, conn *Connection, req FetchRequest) (*QueryResult, error) {
	if strings.TrimSpace(req.CursorID) == "" {
		return nil, NewError(CodeInvalidArgument, "cursor_id is required")
	}
	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	autoCloseSessionID := ""
	defer func() {
		m.releaseSessionExec(sess)
		if autoCloseSessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = m.CloseSession(closeCtx, siteCtx, autoCloseSessionID)
			cancel()
		}
	}()

	if sess == nil || sess.Mode != "stateful" {
		return nil, NewError(CodeCapabilityUnsupported, "cursors require an active stateful session")
	}
	decoded, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:       "fetch",
		SID:          sess.RemoteSID,
		CursorID:     req.CursorID,
		MaxRows:      req.MaxRows,
		MaxBytes:     req.MaxBytes,
		PreviewBytes: req.PreviewBytes,
		TimeoutMS:    req.TimeoutMS,
	}, true, sess)
	if err != nil {
		return nil, err
	}
	qr := decoded.Result
	qr.SessionID = sess.SessionID
	if !qr.HasMore {
		m.mu.Lock()
		if live := m.sessions[sess.SessionID]; live != nil {
			delete(live.Cursors, req.CursorID)
			if live.Ephemeral && len(live.Cursors) == 0 {
				autoCloseSessionID = live.SessionID
			}
		}
		m.mu.Unlock()
		if autoCloseSessionID != "" {
			qr.SessionID = ""
		}
	}
	return qr, nil
}

func (m *Manager) CloseCursor(ctx context.Context, siteCtx *SiteContext, conn *Connection, sessionID, cursorID string) error {
	if strings.TrimSpace(cursorID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, sessionID)
	if err != nil {
		if dbErr, ok := errors.AsType[*Error](err); ok && (dbErr.Code == CodeSessionNotFound || dbErr.Code == CodeSessionExpired) {
			return nil
		}
		return err
	}
	autoCloseSessionID := ""
	defer func() {
		m.releaseSessionExec(sess)
		if autoCloseSessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = m.CloseSession(closeCtx, siteCtx, autoCloseSessionID)
			cancel()
		}
	}()
	if sess == nil || sess.Mode != "stateful" {
		return nil
	}

	_, _, closeErr := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "close_cursor",
		SID:       sess.RemoteSID,
		CursorID:  cursorID,
		TimeoutMS: 5000,
	}, true, sess)
	if closeErr != nil {
		dbErr, ok := errors.AsType[*Error](closeErr)
		if !ok || (dbErr.Code != CodeCursorNotFound && dbErr.Code != CodeCursorExpired && dbErr.Code != CodeSessionNotFound && dbErr.Code != CodeSessionExpired) {
			return closeErr
		}
	}

	m.mu.Lock()
	if live := m.sessions[sessionID]; live != nil {
		delete(live.Cursors, cursorID)
		if live.Ephemeral && len(live.Cursors) == 0 {
			autoCloseSessionID = live.SessionID
		}
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) CancelQuery(ctx context.Context, siteCtx *SiteContext, conn *Connection, sessionID string) (bool, error) {
	if siteCtx.NativeWebSocket {
		return false, NewError(CodeCapabilityUnsupported, "concurrent cancel is unsupported over native WebSocket endpoint")
	}
	if strings.TrimSpace(sessionID) == "" {
		return false, NewError(CodeCapabilityUnsupported, "cancel requires an active stateful session")
	}
	m.mu.Lock()
	live, ok := m.sessions[sessionID]
	if !ok {
		m.mu.Unlock()
		return false, NewError(CodeSessionNotFound, "database session not found: "+sessionID)
	}
	if err := validateSessionOwnershipLocked(live, siteCtx.SiteID, conn); err != nil {
		m.mu.Unlock()
		return false, err
	}
	sess := *live
	m.mu.Unlock()

	if sess.Mode != "stateful" {
		return false, NewError(CodeCapabilityUnsupported, "stateless runtime does not support concurrent query cancel")
	}
	_, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "cancel",
		SID:       sess.RemoteSID,
		TimeoutMS: 5000,
	}, true, &sess)
	if err != nil {
		if dbErr, ok := errors.AsType[*Error](err); ok && dbErr.Code == CodeCapabilityUnsupported {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 3*time.Second)
			m.evictAndBestEffortClose(cleanCtx, siteCtx, &sess)
			cleanCancel()
		}
		return false, err
	}
	m.mu.Lock()
	if current := m.sessions[sessionID]; current != nil {
		clear(current.Cursors)
	}
	m.mu.Unlock()
	return true, nil
}

func (m *Manager) Transaction(ctx context.Context, siteCtx *SiteContext, conn *Connection, req TransactionRequest) (*SessionState, error) {
	op := strings.ToLower(strings.TrimSpace(req.Op))
	if op != "begin" && op != "commit" && op != "rollback" {
		return nil, NewError(CodeInvalidArgument, "transaction op must be begin, commit, or rollback")
	}
	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	if sess == nil || sess.Mode != "stateful" {
		return nil, NewError(CodeCapabilityUnsupported, "interactive transactions require an active stateful session")
	}
	if op == "begin" && (sess.Transaction == "active" || sess.Transaction == "failed") {
		return nil, NewError(CodeTransactionStateError, "a transaction is already open on this session")
	}
	if op == "commit" && sess.Transaction == "failed" {
		rbCtx, rbCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _, rbErr := m.invokePlugin(rbCtx, siteCtx, ActionParams{
			Action:    "tx",
			SID:       sess.RemoteSID,
			Op:        "rollback",
			TimeoutMS: 5000,
		}, true, sess)
		if rbErr == nil {
			m.mu.Lock()
			if live := m.sessions[sess.SessionID]; live != nil {
				live.Transaction = "none"
				live.TxReadOnly = false
			}
			m.mu.Unlock()
		} else {
			m.evictAndBestEffortClose(rbCtx, siteCtx, sess)
		}
		rbCancel()
		return nil, NewError(CodeTransactionStateError, "transaction was aborted by an earlier error and was rolled back")
	}
	decoded, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "tx",
		SID:       sess.RemoteSID,
		Op:        op,
		ReadOnly:  req.ReadOnly,
		TimeoutMS: 10000,
	}, true, sess)
	if err != nil {
		if op == "commit" {
			if dbErr, ok := errors.AsType[*Error](err); ok && dbErr.Code == CodeTransactionStateError &&
				strings.Contains(strings.ToLower(dbErr.Message), "rolled back") {
				m.mu.Lock()
				if live := m.sessions[sess.SessionID]; live != nil {
					live.Transaction = "none"
					live.TxReadOnly = false
				}
				m.mu.Unlock()
			}
		}
		return nil, err
	}

	nextTx := "none"
	if op == "begin" {
		nextTx = "active"
	}
	if decoded.Result != nil && decoded.Result.Session != nil {
		if tx := strings.ToLower(strings.TrimSpace(decoded.Result.Session.Transaction)); tx == "none" || tx == "active" || tx == "failed" {
			nextTx = tx
		}
	}

	effectiveRO := sess.ReadOnly
	m.mu.Lock()
	if live := m.sessions[sess.SessionID]; live != nil {
		live.Transaction = nextTx
		if op == "begin" && nextTx == "active" {
			live.TxReadOnly = req.ReadOnly
		} else if nextTx == "none" || op == "commit" || op == "rollback" {
			live.TxReadOnly = false
		}
		effectiveRO = live.ReadOnly || live.TxReadOnly
	}
	m.mu.Unlock()

	return &SessionState{
		SessionID:   sess.SessionID,
		Mode:        sess.Mode,
		Transaction: nextTx,
		ReadOnly:    effectiveRO,
		Database:    sess.Database,
		Schema:      sess.Schema,
	}, nil
}

// ==================== Structured Row Mutations ====================
