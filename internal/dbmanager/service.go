package dbmanager

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
	"noone/internal/store"
)

type InvokeOptions struct {
	ForceUnary bool
	TimeoutMS  uint32
}

type InvokeResponse struct {
	Data           map[string]any
	EndpointID     [envelope.EndpointIDSize]byte
	BootInstanceID string
	DurationMS     int64
}

type SiteContext struct {
	SiteID          string
	Runtime         string
	VariantID       string
	PluginVer       string
	NativeWebSocket bool
	StreamUpgraded  bool
	TrafficProfile  *traffic.TrafficProfile
	Invoke          func(ctx context.Context, args map[string]any, opts InvokeOptions) (*InvokeResponse, error)
}

type ActiveSession struct {
	SessionID      string
	SiteID         string
	ConnectionID   string
	ConfigHash     string
	RemoteSID      string
	Mode           string // stateful | stateless
	EndpointID     [envelope.EndpointIDSize]byte
	BootInstanceID string
	Transaction    string // none | active | failed
	ReadOnly       bool
	Database       string
	Schema         string
	Flavor         string
	Server         *ServerInfo
	Capabilities   Capabilities
	ActiveBusy     bool
	Cursors        map[string]time.Time
	CreatedAt      time.Time
	LastUsedAt     time.Time
}

type CachedProbe struct {
	Key          string
	SiteID       string
	ConnectionID string
	Flavor       string
	Server       *ServerInfo
	Capabilities Capabilities
	Catalogs     map[string]*CatalogResult
	UpdatedAt    time.Time
}

type Manager struct {
	store        *store.Store
	workspaceDir string

	mu                  sync.Mutex
	closed              bool
	sessions            map[string]*ActiveSession
	probeCache          map[string]*CachedProbe
	exports             map[string]*activeExportState
	exportQueues        map[string][]string
	runningExportBySite map[string]string
	exportConnByJob     map[string]*Connection
	exportWG            sync.WaitGroup
}

func NewManager(st *store.Store, workspaceDir string) *Manager {
	return &Manager{
		store:               st,
		workspaceDir:        workspaceDir,
		sessions:            make(map[string]*ActiveSession),
		probeCache:          make(map[string]*CachedProbe),
		exports:             make(map[string]*activeExportState),
		exportQueues:        make(map[string][]string),
		runningExportBySite: make(map[string]string),
		exportConnByJob:     make(map[string]*Connection),
	}
}

// Close cancels all running export goroutines, clears sessions, and waits for exports to drain.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	var cancels []context.CancelFunc
	for _, st := range m.exports {
		if st.cancel != nil {
			cancels = append(cancels, st.cancel)
		}
	}
	clear(m.exportQueues)
	clear(m.sessions)
	clear(m.probeCache)
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	m.exportWG.Wait()
}

// CleanupSite cancels active exports, drops sessions, and invalidates cached probes for one site.
func (m *Manager) CleanupSite(siteID string) []ActiveSession {
	m.CancelExportsForSite(siteID)

	m.mu.Lock()
	var dropped []ActiveSession
	for id, sess := range m.sessions {
		if sess.SiteID == siteID {
			dropped = append(dropped, *sess)
			delete(m.sessions, id)
		}
	}
	for k, p := range m.probeCache {
		if p.SiteID == siteID {
			delete(m.probeCache, k)
		}
	}
	m.mu.Unlock()
	return dropped
}

func (m *Manager) InvalidateConnectionCache(siteID, connID string) {
	m.mu.Lock()
	for k, p := range m.probeCache {
		if p.SiteID == siteID && p.ConnectionID == connID {
			delete(m.probeCache, k)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) CloseConnectionSessions(siteID, connID string) []ActiveSession {
	m.CancelExportsForConnection(siteID, connID)
	m.InvalidateConnectionCache(siteID, connID)

	m.mu.Lock()
	var dropped []ActiveSession
	for id, sess := range m.sessions {
		if sess.SiteID == siteID && sess.ConnectionID == connID {
			dropped = append(dropped, *sess)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()
	return dropped
}

func (m *Manager) getSession(sessionID string) *ActiveSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[sessionID]; ok {
		cp := *s
		return &cp
	}
	return nil
}

func (m *Manager) acquireSessionExec(sessionID string) (*ActiveSession, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[sessionID]
	if !ok {
		return nil, NewError(CodeSessionNotFound, "database session not found: "+sessionID)
	}
	if sess.Mode == "stateful" && sess.ActiveBusy {
		return nil, NewError(CodeTransactionStateError, "concurrent statement execution on the same stateful session is not allowed")
	}
	if sess.Mode == "stateful" {
		sess.ActiveBusy = true
	}
	sess.LastUsedAt = time.Now()
	cp := *sess
	return &cp, nil
}

func (m *Manager) releaseSessionExec(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	m.mu.Lock()
	if sess, ok := m.sessions[sessionID]; ok {
		sess.ActiveBusy = false
		sess.LastUsedAt = time.Now()
	}
	m.mu.Unlock()
}

func (m *Manager) checkWorkerAffinity(sess *ActiveSession, resp *InvokeResponse) error {
	if sess == nil || sess.Mode != "stateful" || resp == nil {
		return nil
	}
	epMismatch := sess.EndpointID != [envelope.EndpointIDSize]byte{} &&
		resp.EndpointID != [envelope.EndpointIDSize]byte{} &&
		sess.EndpointID != resp.EndpointID
	bootMismatch := sess.BootInstanceID != "" &&
		resp.BootInstanceID != "" &&
		sess.BootInstanceID != resp.BootInstanceID
	if epMismatch || bootMismatch {
		m.mu.Lock()
		delete(m.sessions, sess.SessionID)
		m.mu.Unlock()
		return NewError(
			CodeWorkerAffinityLost,
			"stateful database session routed to a different target worker instance; switch to atomic batch mode or upgrade to a persistent stream",
		)
	}
	return nil
}

// Connection CRUD helpers using store.Store.

func connectionFromRecord(rec store.DatabaseConnectionRecord) (*Connection, error) {
	var cfg ConnectionConfig
	if err := json.Unmarshal([]byte(rec.ConfigJSON), &cfg); err != nil {
		return nil, fmt.Errorf("decode database connection %s: %w", rec.ID, err)
	}
	cfg.Name = rec.Name
	cfg.Engine = rec.Engine
	return &Connection{
		ID:               rec.ID,
		SiteID:           rec.SiteID,
		ConnectionConfig: cfg,
		CreatedAt:        rec.CreatedAt,
		UpdatedAt:        rec.UpdatedAt,
	}, nil
}

func (m *Manager) ListConnections(ctx context.Context, siteID string) ([]Connection, error) {
	recs, err := m.store.ListDatabaseConnections(ctx, siteID)
	if err != nil {
		return nil, err
	}
	out := make([]Connection, 0, len(recs))
	for _, rec := range recs {
		c, err := connectionFromRecord(rec)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, nil
}

func (m *Manager) GetConnection(ctx context.Context, siteID, connID string) (*Connection, error) {
	rec, err := m.store.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, NewError(CodeConnectionNotFound, "database connection not found: "+connID)
		}
		return nil, err
	}
	return connectionFromRecord(*rec)
}

func (m *Manager) CreateConnection(ctx context.Context, siteID string, cfg ConnectionConfig) (*Connection, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	norm := cfg.Normalized()
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, err
	}
	rec, err := m.store.CreateDatabaseConnection(ctx, store.DatabaseConnectionRecord{
		ID:         newDBID("dbconn"),
		SiteID:     siteID,
		Name:       norm.Name,
		Engine:     norm.Engine,
		ConfigJSON: string(raw),
	})
	if err != nil {
		return nil, err
	}
	return connectionFromRecord(*rec)
}

func (m *Manager) UpdateConnection(ctx context.Context, siteID, connID string, cfg ConnectionConfig) (*Connection, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	norm := cfg.Normalized()
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, err
	}
	rec, err := m.store.UpdateDatabaseConnection(ctx, store.DatabaseConnectionRecord{
		ID:         connID,
		SiteID:     siteID,
		Name:       norm.Name,
		Engine:     norm.Engine,
		ConfigJSON: string(raw),
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, NewError(CodeConnectionNotFound, "database connection not found: "+connID)
		}
		return nil, err
	}
	m.InvalidateConnectionCache(siteID, connID)
	return connectionFromRecord(*rec)
}

func (m *Manager) DeleteConnection(ctx context.Context, siteID, connID string) error {
	m.CloseConnectionSessions(siteID, connID)
	if err := m.store.DeleteDatabaseConnection(ctx, siteID, connID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return NewError(CodeConnectionNotFound, "database connection not found: "+connID)
		}
		return err
	}
	return nil
}

// ==================== Remote Plugin Execution ====================

func (m *Manager) invokePlugin(
	ctx context.Context,
	siteCtx *SiteContext,
	params ActionParams,
	forceUnary bool,
	sess *ActiveSession,
) (*DecodedPluginResponse, *InvokeResponse, error) {
	args := BuildPluginArgs(params)
	if err := EnforceCarrierBudget(args, siteCtx.TrafficProfile, siteCtx.StreamUpgraded); err != nil {
		return nil, nil, err
	}
	timeoutMS := uint32(params.TimeoutMS)
	if timeoutMS == 0 {
		timeoutMS = DefaultQueryTimeoutMS
	}
	if timeoutMS > MaxTimeoutMS {
		timeoutMS = MaxTimeoutMS
	}

	rawResp, err := siteCtx.Invoke(ctx, args, InvokeOptions{
		ForceUnary: forceUnary && !siteCtx.NativeWebSocket,
		TimeoutMS:  timeoutMS,
	})
	if err != nil {
		return nil, rawResp, err
	}

	decoded, decErr := DecodePluginResponse(rawResp.Data)
	if decErr != nil {
		// Check if session_not_found is actually worker_affinity_lost due to endpoint/boot drift.
		if dbErr, ok := errors.AsType[*Error](decErr); ok && dbErr.Code == CodeSessionNotFound {
			if affErr := m.checkWorkerAffinity(sess, rawResp); affErr != nil {
				return nil, rawResp, affErr
			}
		}
		return nil, rawResp, decErr
	}

	if affErr := m.checkWorkerAffinity(sess, rawResp); affErr != nil {
		return nil, rawResp, affErr
	}

	// Native ws:// / wss:// endpoints lack an independent HTTP unary channel for concurrent cancel.
	if siteCtx.NativeWebSocket && decoded.Result != nil && decoded.Result.Capabilities != nil {
		decoded.Result.Capabilities.Cancel = false
	}

	return decoded, rawResp, nil
}

func (m *Manager) TestConnection(ctx context.Context, siteCtx *SiteContext, conn *Connection) (*SessionResult, error) {
	spec, err := BuildConnectionSpec(siteCtx.Runtime, conn.ConnectionConfig)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	decoded, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "test",
		ConnSpec:  spec,
		TimeoutMS: conn.ConnectTimeoutMS,
		ReadOnly:  conn.ReadOnly,
	}, false, nil)
	if err != nil {
		return nil, err
	}
	latency := time.Since(started).Milliseconds()
	res := buildSessionResult(conn.Engine, decoded, latency, siteCtx.NativeWebSocket)
	return res, nil
}

func (m *Manager) OpenSession(ctx context.Context, siteCtx *SiteContext, conn *Connection, readOnly bool) (*SessionResult, error) {
	cfg := conn.ConnectionConfig
	if readOnly {
		cfg.ReadOnly = true
	}
	spec, err := BuildConnectionSpec(siteCtx.Runtime, cfg)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	decoded, rawResp, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "open",
		ConnSpec:  spec,
		TimeoutMS: conn.ConnectTimeoutMS,
		ReadOnly:  cfg.ReadOnly,
	}, false, nil)
	if err != nil {
		return nil, err
	}
	latency := time.Since(started).Milliseconds()
	res := buildSessionResult(conn.Engine, decoded, latency, siteCtx.NativeWebSocket)

	mode := decoded.Mode
	if mode == "" {
		if decoded.SID != "" {
			mode = "stateful"
		} else {
			mode = "stateless"
		}
	}
	res.Mode = mode

	if mode == "stateful" && decoded.SID != "" {
		localID := newDBID("dbsess")
		sess := &ActiveSession{
			SessionID:      localID,
			SiteID:         siteCtx.SiteID,
			ConnectionID:   conn.ID,
			ConfigHash:     conn.ConfigHash(),
			RemoteSID:      decoded.SID,
			Mode:           "stateful",
			EndpointID:     rawResp.EndpointID,
			BootInstanceID: rawResp.BootInstanceID,
			Transaction:    "none",
			ReadOnly:       cfg.ReadOnly,
			Database:       conn.Database,
			Schema:         conn.Schema,
			Flavor:         res.Flavor,
			Server:         res.Server,
			Capabilities:   res.Capabilities,
			Cursors:        make(map[string]time.Time),
			CreatedAt:      time.Now(),
			LastUsedAt:     time.Now(),
		}
		m.mu.Lock()
		m.sessions[localID] = sess
		m.mu.Unlock()
		res.SessionID = localID
		res.Session = &SessionState{
			SessionID:   localID,
			Mode:        "stateful",
			Transaction: "none",
			ReadOnly:    cfg.ReadOnly,
			Database:    conn.Database,
			Schema:      conn.Schema,
		}
	} else {
		res.SessionID = ""
		res.Session = &SessionState{
			Mode:        "stateless",
			Transaction: "none",
			ReadOnly:    cfg.ReadOnly,
			Database:    conn.Database,
			Schema:      conn.Schema,
		}
	}

	// Cache probe metadata keyed by site+conn+hash+runtime+variant+pluginVer+endpoint+boot.
	cacheKey := m.probeCacheKey(siteCtx, conn, rawResp.EndpointID, rawResp.BootInstanceID)
	m.mu.Lock()
	m.probeCache[cacheKey] = &CachedProbe{
		Key:          cacheKey,
		SiteID:       siteCtx.SiteID,
		ConnectionID: conn.ID,
		Flavor:       res.Flavor,
		Server:       res.Server,
		Capabilities: res.Capabilities,
		Catalogs:     make(map[string]*CatalogResult),
		UpdatedAt:    time.Now(),
	}
	m.mu.Unlock()

	return res, nil
}

func (m *Manager) CloseSession(ctx context.Context, siteCtx *SiteContext, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	m.mu.Lock()
	sess, ok := m.sessions[sessionID]
	delete(m.sessions, sessionID)
	m.mu.Unlock()
	if !ok || sess.Mode != "stateful" || sess.RemoteSID == "" {
		return nil
	}
	_, _, _ = m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "close",
		SID:       sess.RemoteSID,
		TimeoutMS: 5000,
	}, true, nil)
	return nil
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

	sess, err := m.acquireSessionExec(req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(req.SessionID)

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
		if !req.SkipHistory {
			m.recordQueryHistory(ctx, siteCtx.SiteID, conn, req.SQL, "query", nil, err, elapsed)
		}
		return nil, err
	}

	qr := decoded.Result
	if qr.ElapsedMS == 0 {
		qr.ElapsedMS = elapsed
	}
	if sess != nil {
		qr.SessionID = sess.SessionID
		if qr.CursorID != "" {
			m.mu.Lock()
			if live := m.sessions[sess.SessionID]; live != nil {
				live.Cursors[qr.CursorID] = time.Now()
			}
			m.mu.Unlock()
		}
	}
	if !req.SkipHistory {
		qr.HistoryID = m.recordQueryHistory(ctx, siteCtx.SiteID, conn, req.SQL, qr.Kind, qr, nil, qr.ElapsedMS)
	}
	return qr, nil
}

func (m *Manager) Execute(ctx context.Context, siteCtx *SiteContext, conn *Connection, req ExecuteRequest) (*QueryResult, error) {
	if len(req.SQL) > MaxBatchSQLBytes {
		return nil, NewError(CodeInvalidArgument, fmt.Sprintf("SQL script exceeds %d byte limit", MaxBatchSQLBytes))
	}

	family := FamilyForEngine(conn.Engine)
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

	sess, err := m.acquireSessionExec(req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(req.SessionID)

	cfg := conn.ConnectionConfig
	if req.Database != "" && cfg.Engine != EngineSQLite {
		cfg.Database = req.Database
	}
	if req.Schema != "" {
		cfg.Schema = req.Schema
	}

	params := ActionParams{
		Action:       "exec",
		Atomic:       req.Atomic,
		MaxRows:      req.MaxRows,
		MaxBytes:     req.MaxBytes,
		PreviewBytes: req.PreviewBytes,
		TimeoutMS:    req.TimeoutMS,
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
		m.recordQueryHistory(ctx, siteCtx.SiteID, conn, rawSQLForHist, "exec", nil, err, elapsed)
		return nil, err
	}

	qr := decoded.Result
	if qr.ElapsedMS == 0 {
		qr.ElapsedMS = elapsed
	}
	if sess != nil {
		qr.SessionID = sess.SessionID
	}
	qr.HistoryID = m.recordQueryHistory(ctx, siteCtx.SiteID, conn, rawSQLForHist, qr.Kind, qr, nil, qr.ElapsedMS)
	return qr, nil
}

func (m *Manager) FetchCursor(ctx context.Context, siteCtx *SiteContext, conn *Connection, req FetchRequest) (*QueryResult, error) {
	if strings.TrimSpace(req.CursorID) == "" {
		return nil, NewError(CodeInvalidArgument, "cursor_id is required")
	}
	sess, err := m.acquireSessionExec(req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(req.SessionID)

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
		}
		m.mu.Unlock()
	}
	return qr, nil
}

func (m *Manager) CloseCursor(ctx context.Context, siteCtx *SiteContext, _ *Connection, sessionID, cursorID string) error {
	if strings.TrimSpace(cursorID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	sess := m.getSession(sessionID)
	if sess == nil || sess.Mode != "stateful" {
		return nil
	}
	m.mu.Lock()
	if live := m.sessions[sessionID]; live != nil {
		delete(live.Cursors, cursorID)
	}
	m.mu.Unlock()

	_, _, _ = m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "close_cursor",
		SID:       sess.RemoteSID,
		CursorID:  cursorID,
		TimeoutMS: 5000,
	}, true, nil)
	return nil
}

func (m *Manager) CancelQuery(ctx context.Context, siteCtx *SiteContext, sessionID string) (bool, error) {
	if siteCtx.NativeWebSocket {
		return false, NewError(CodeCapabilityUnsupported, "concurrent cancel is unsupported over native WebSocket endpoint")
	}
	if strings.TrimSpace(sessionID) == "" {
		return false, NewError(CodeCapabilityUnsupported, "cancel requires an active stateful session")
	}
	sess := m.getSession(sessionID)
	if sess == nil {
		return false, NewError(CodeSessionNotFound, "database session not found: "+sessionID)
	}
	if sess.Mode != "stateful" {
		return false, NewError(CodeCapabilityUnsupported, "stateless runtime does not support concurrent query cancel")
	}
	_, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "cancel",
		SID:       sess.RemoteSID,
		TimeoutMS: 5000,
	}, true, sess)
	if err != nil {
		return false, err
	}
	return true, nil
}

func (m *Manager) Transaction(ctx context.Context, siteCtx *SiteContext, req TransactionRequest) (*SessionState, error) {
	op := strings.ToLower(strings.TrimSpace(req.Op))
	if op != "begin" && op != "commit" && op != "rollback" {
		return nil, NewError(CodeInvalidArgument, "transaction op must be begin, commit, or rollback")
	}
	sess, err := m.acquireSessionExec(req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(req.SessionID)

	if sess == nil || sess.Mode != "stateful" {
		return nil, NewError(CodeCapabilityUnsupported, "interactive transactions require an active stateful session")
	}
	decoded, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "tx",
		SID:       sess.RemoteSID,
		Op:        op,
		ReadOnly:  req.ReadOnly,
		TimeoutMS: 10000,
	}, true, sess)
	if err != nil {
		return nil, err
	}

	nextTx := "none"
	if op == "begin" {
		nextTx = "active"
	}
	if decoded.Result != nil && decoded.Result.Session != nil && decoded.Result.Session.Transaction != "" {
		nextTx = decoded.Result.Session.Transaction
	}

	m.mu.Lock()
	if live := m.sessions[sess.SessionID]; live != nil {
		live.Transaction = nextTx
		if req.ReadOnly && op == "begin" {
			live.ReadOnly = true
		}
	}
	m.mu.Unlock()

	return &SessionState{
		SessionID:   sess.SessionID,
		Mode:        sess.Mode,
		Transaction: nextTx,
		ReadOnly:    sess.ReadOnly || (req.ReadOnly && op == "begin"),
		Database:    sess.Database,
		Schema:      sess.Schema,
	}, nil
}

// ==================== Structured Row Mutations ====================

type PlannedMutation struct {
	SQL        string
	PreviewSQL string
	Params     []BindParam
	MinAff     *int64
	MaxAff     *int64
}

func BuildMutationPlan(runtime, engine, schema, table string, ops []MutateOperation) ([]PlannedMutation, error) {
	if strings.TrimSpace(table) == "" {
		return nil, NewError(CodeInvalidArgument, "table is required for mutate")
	}
	if len(ops) == 0 {
		return nil, NewError(CodeInvalidArgument, "at least one mutation operation is required")
	}
	family := FamilyForEngine(engine)
	qualified := QualifyTable(family, schema, table)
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
				bp, previewLit := valueToBindParam(family, op.Values[col])
				params = append(params, bp)
				placeholders[i] = Placeholder(runtime, engine, len(params))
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
				bp, previewLit := valueToBindParam(family, op.Values[col])
				params = append(params, bp)
				setParts = append(setParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), Placeholder(runtime, engine, len(params))))
				previewSetParts = append(previewSetParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), previewLit))
			}
			for _, col := range keyCols {
				v := op.Keys[col]
				if v == nil {
					whereParts = append(whereParts, QuoteIdent(family, col)+" IS NULL")
					previewWhereParts = append(previewWhereParts, QuoteIdent(family, col)+" IS NULL")
					continue
				}
				bp, previewLit := valueToBindParam(family, v)
				params = append(params, bp)
				whereParts = append(whereParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), Placeholder(runtime, engine, len(params))))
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
				bp, previewLit := valueToBindParam(family, v)
				params = append(params, bp)
				whereParts = append(whereParts, fmt.Sprintf("%s = %s", QuoteIdent(family, col), Placeholder(runtime, engine, len(params))))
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

func (m *Manager) MutateRows(ctx context.Context, siteCtx *SiteContext, conn *Connection, req MutateRequest) (*MutateResult, error) {
	if strings.TrimSpace(req.Table) == "" && len(req.Operations) > 0 {
		req.Table = strings.TrimSpace(req.Operations[0].Table)
	}
	if strings.TrimSpace(req.Schema) == "" && len(req.Operations) > 0 {
		req.Schema = strings.TrimSpace(req.Operations[0].Schema)
	}
	plan, err := BuildMutationPlan(siteCtx.Runtime, conn.Engine, req.Schema, req.Table, req.Operations)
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

	sess, err := m.acquireSessionExec(req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(req.SessionID)

	// Stateful session: run parameterized statements inside a transaction.
	if sess != nil && sess.Mode == "stateful" {
		startedTx := false
		if sess.Transaction != "active" {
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
				if startedTx {
					_, _, _ = m.invokePlugin(ctx, siteCtx, ActionParams{
						Action:    "tx",
						SID:       sess.RemoteSID,
						Op:        "rollback",
						TimeoutMS: 5000,
					}, true, sess)
				}
				failedIdx := i
				dbErr, ok := errors.AsType[*Error](execErr)
				if !ok {
					dbErr = NewError(CodeExecFailed, execErr.Error())
				}
				dbErr.FailedIndex = &failedIdx
				return &MutateResult{
					OK:           false,
					AffectedRows: totalAff,
					Applied:      i,
					FailedIndex:  &failedIdx,
					ErrorCode:    dbErr.Code,
					ErrorMessage: dbErr.Message,
					SQLState:     dbErr.SQLState,
					VendorCode:   dbErr.VendorCode,
					ElapsedMS:    time.Since(started).Milliseconds(),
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
				return nil, commitErr
			}
		}

		elapsed := time.Since(started).Milliseconds()
		m.recordQueryHistory(ctx, siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", &QueryResult{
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

	// Stateless path: single operation uses parameterized exec with min_aff/max_aff;
	// multi-operation uses atomic batch exec with dialect-escaped statements.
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
			Action:     "exec",
			ConnSpec:   spec,
			Statements: previewSQLs,
			Atomic:     true,
			TimeoutMS:  req.TimeoutMS,
		}, true, nil)
	}
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		failedIdx := 0
		dbErr, ok := errors.AsType[*Error](err)
		if !ok {
			dbErr = NewError(CodeExecFailed, err.Error())
		}
		dbErr.FailedIndex = &failedIdx
		m.recordQueryHistory(ctx, siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", nil, dbErr, elapsed)
		return &MutateResult{
			OK:           false,
			FailedIndex:  &failedIdx,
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
	m.recordQueryHistory(ctx, siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", &QueryResult{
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

// ==================== Catalog & Drivers ====================

func (m *Manager) InspectDrivers(ctx context.Context, siteCtx *SiteContext, engine string, libs []string) (*InspectionResult, error) {
	decoded, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action: "drivers",
		ConnSpec: &PluginConnectionSpec{
			Engine: engine,
			Family: FamilyForEngine(engine),
			Libs:   libs,
		},
		Libs:      libs,
		TimeoutMS: 15000,
	}, true, nil)
	if err != nil {
		return nil, err
	}
	if decoded.Inspection != nil {
		insp := decoded.Inspection
		if insp.Engine == "" {
			insp.Engine = engine
		}
		if insp.Runtime.Language == "" {
			insp.Runtime.Language = siteCtx.Runtime
		}
		normalizeBackends(insp.Backends)
		for i := range insp.Candidates {
			if insp.Candidates[i].Notes == "" && insp.Candidates[i].Error != "" {
				insp.Candidates[i].Notes = insp.Candidates[i].Error
			} else if insp.Candidates[i].Error == "" && insp.Candidates[i].Notes != "" {
				insp.Candidates[i].Error = insp.Candidates[i].Notes
			}
		}
		return insp, nil
	}
	backends := decoded.Result.Backends
	normalizeBackends(backends)
	return &InspectionResult{
		Runtime:  DriverRuntimeInfo{Language: siteCtx.Runtime},
		Engine:   engine,
		Backends: backends,
		Warnings: decoded.Result.Warnings,
	}, nil
}

func (m *Manager) LoadCatalog(ctx context.Context, siteCtx *SiteContext, conn *Connection, req CatalogRequest) (*CatalogResult, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "objects"
	}
	if req.Params != nil {
		if req.Database == "" {
			req.Database, _ = req.Params["database"].(string)
		}
		if req.Schema == "" {
			req.Schema, _ = req.Params["schema"].(string)
		}
		if req.Table == "" {
			req.Table, _ = req.Params["table"].(string)
		}
		if req.NamePattern == "" {
			req.NamePattern, _ = req.Params["name_pattern"].(string)
		}
	}

	if action == "drivers" {
		var libs []string
		switch {
		case conn.Java != nil:
			libs = conn.Java.DriverLibs
		case conn.DotNet != nil:
			libs = conn.DotNet.ProviderPaths
		case conn.NodeJS != nil && conn.NodeJS.CLIPath != "":
			libs = []string{conn.NodeJS.CLIPath}
		}
		insp, err := m.InspectDrivers(ctx, siteCtx, conn.Engine, libs)
		if err != nil {
			return nil, err
		}
		return &CatalogResult{Action: "drivers", Drivers: insp, Source: "sql"}, nil
	}

	if action == "capabilities" {
		res, err := m.TestConnection(ctx, siteCtx, conn)
		if err != nil {
			return nil, err
		}
		caps := res.Capabilities
		return &CatalogResult{
			Action:       "capabilities",
			Flavor:       res.Flavor,
			Server:       res.Server,
			Capabilities: &caps,
			Source:       "sql",
		}, nil
	}

	family := FamilyForEngine(conn.Engine)
	flavor := conn.Engine
	if sess := m.getSession(req.SessionID); sess != nil && sess.Flavor != "" {
		flavor = sess.Flavor
	}

	cacheSubKey := fmt.Sprintf("%s|%s|%s|%s|%s|%d", action, req.Database, req.Schema, req.Table, req.NamePattern, req.Limit)
	if !req.Refresh {
		if cached := m.lookupCatalogCache(siteCtx.SiteID, conn.ID, cacheSubKey); cached != nil {
			cp := *cached
			cp.Cached = true
			cp.Source = "cache"
			return &cp, nil
		}
	}

	queries, err := CatalogQueries(family, flavor, action, req.Database, req.Schema, req.Table, req.NamePattern, req.Limit)
	if err != nil {
		return nil, err
	}

	var (
		qr        *QueryResult
		lastErr   error
		attempted []string
	)
	for _, sqlText := range queries {
		attempted = append(attempted, sqlText)
		qr, lastErr = m.Query(ctx, siteCtx, conn, QueryRequest{
			SessionID:   req.SessionID,
			Database:    req.Database,
			Schema:      req.Schema,
			SQL:         sqlText,
			MaxRows:     max(req.Limit, DefaultMaxRows),
			TimeoutMS:   conn.QueryTimeoutMS,
			ReadOnly:    true,
			SkipHistory: true,
		})
		if lastErr == nil && qr != nil {
			break
		}
	}

	// Fallback to native driver metadata on Java & .NET if all SQL catalog queries failed.
	source := "sql"
	if lastErr != nil && len(queries) > 0 {
		fbRes, fbErr := m.tryMetaFallback(ctx, siteCtx, conn, req, action)
		switch {
		case fbErr == nil && fbRes != nil:
			qr = fbRes
			source = "meta_fallback"
		case siteCtx.Runtime != "java" && siteCtx.Runtime != "dotnet":
			return nil, &Error{
				Code:    CodeCapabilityUnsupported,
				Message: fmt.Sprintf("catalog %q failed on %s: %v", action, siteCtx.Runtime, lastErr),
				Details: map[string]any{"attempted_queries": attempted},
			}
		default:
			return nil, lastErr
		}
	}

	catRes := &CatalogResult{
		Action:   action,
		Database: req.Database,
		Schema:   req.Schema,
		Table:    req.Table,
		Flavor:   flavor,
		Source:   source,
	}

	switch action {
	case "databases":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		catRes.Items = items
		names := make([]string, 0, len(items))
		for _, it := range items {
			names = append(names, it.Name)
		}
		catRes.Databases = names
	case "schemas":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		catRes.Items = items
		names := make([]string, 0, len(items))
		for _, it := range items {
			names = append(names, it.Name)
		}
		catRes.Schemas = names
	case "objects":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		catRes.Items = items
		catRes.Objects = items
		if family != FamilySQLite {
			if routineQueries := catalogRoutinesSQL(family, req.Schema, max(req.Limit, DefaultMaxRows)); len(routineQueries) > 0 {
				for _, rSQL := range routineQueries {
					if rQR, rErr := m.Query(ctx, siteCtx, conn, QueryRequest{
						SessionID:   req.SessionID,
						Database:    req.Database,
						Schema:      req.Schema,
						SQL:         rSQL,
						MaxRows:     max(req.Limit, DefaultMaxRows),
						TimeoutMS:   conn.QueryTimeoutMS,
						ReadOnly:    true,
						SkipHistory: true,
					}); rErr == nil && rQR != nil {
						catRes.Routines = parseCatalogRoutines(rQR)
						break
					}
				}
			}
		}
	case "tables":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		catRes.Items = items
		catRes.Objects = items
		catRes.Tables = items
	case "views":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		catRes.Items = items
		catRes.Objects = items
		catRes.Views = items
	case "columns":
		catRes.Columns = parseCatalogColumns(qr, family, req.Schema, req.Table)
	case "indexes":
		catRes.Indexes = parseCatalogIndexes(qr, family)
	case "constraints":
		catRes.Constraints = parseCatalogConstraints(qr, family)
	case "foreign_keys":
		catRes.ForeignKeys = parseCatalogConstraints(qr, family)
	case "triggers":
		catRes.Triggers = parseCatalogTriggers(qr)
	case "routines":
		catRes.Routines = parseCatalogRoutines(qr)
	case "ddl":
		ddlText := ""
		if qr != nil && len(qr.Rows) > 0 {
			idx := colIndexMap(qr.Columns)
			ddlText = rowCellByKey(qr.Rows[0], idx, "create table", "create view", "ddl", "sql")
			if ddlText == "" {
				lastCol := len(qr.Rows[0]) - 1
				if lastCol >= 0 {
					ddlText = cellStr(qr.Rows[0][lastCol])
				}
			}
		}
		if strings.TrimSpace(ddlText) == "" {
			colsRes, _ := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
				SessionID: req.SessionID, Action: "columns", Database: req.Database, Schema: req.Schema, Table: req.Table,
			})
			idxRes, _ := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
				SessionID: req.SessionID, Action: "indexes", Database: req.Database, Schema: req.Schema, Table: req.Table,
			})
			conRes, _ := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
				SessionID: req.SessionID, Action: "constraints", Database: req.Database, Schema: req.Schema, Table: req.Table,
			})
			var cols []ColumnMeta
			var idxs []IndexMeta
			var cons []ConstraintMeta
			if colsRes != nil {
				cols = colsRes.Columns
			}
			if idxRes != nil {
				idxs = idxRes.Indexes
			}
			if conRes != nil {
				cons = conRes.Constraints
			}
			ddlText = AssembleTableDDL(family, req.Schema, req.Table, cols, idxs, cons)
		}
		catRes.DDL = ddlText
	}

	m.storeCatalogCache(siteCtx.SiteID, conn.ID, cacheSubKey, catRes)
	return catRes, nil
}

func (m *Manager) tryMetaFallback(ctx context.Context, siteCtx *SiteContext, conn *Connection, req CatalogRequest, action string) (*QueryResult, error) {
	if siteCtx.Runtime != "java" && siteCtx.Runtime != "dotnet" {
		return nil, NewError(CodeCapabilityUnsupported, "meta_fallback only supported on java and dotnet")
	}
	fbOp := action
	if fbOp == "objects" || fbOp == "views" {
		fbOp = "tables"
	}
	switch fbOp {
	case "databases", "schemas", "tables", "columns", "indexes", "foreign_keys":
	default:
		return nil, NewError(CodeCapabilityUnsupported, "meta_fallback unsupported for "+action)
	}
	catFilter := map[string]any{
		"catalog": req.Database,
		"schema":  req.Schema,
		"table":   req.Table,
	}
	switch action {
	case "views":
		catFilter["types"] = []any{"VIEW"}
	case "tables":
		catFilter["types"] = []any{"TABLE"}
	}
	params := ActionParams{
		Action:    "meta_fallback",
		Op:        fbOp,
		Cat:       catFilter,
		TimeoutMS: conn.QueryTimeoutMS,
	}
	sess := m.getSession(req.SessionID)
	if sess != nil && sess.Mode == "stateful" {
		params.SID = sess.RemoteSID
	} else {
		spec, err := BuildConnectionSpec(siteCtx.Runtime, conn.ConnectionConfig)
		if err != nil {
			return nil, err
		}
		params.ConnSpec = spec
	}
	decoded, _, err := m.invokePlugin(ctx, siteCtx, params, true, sess)
	if err != nil {
		return nil, err
	}
	return decoded.Result, nil
}

func (m *Manager) probeCacheKey(siteCtx *SiteContext, conn *Connection, epID [envelope.EndpointIDSize]byte, bootID string) string {
	return fmt.Sprintf("%s|%s|%s|%s|%s|%s|%x|%s",
		siteCtx.SiteID, conn.ID, conn.ConfigHash(), siteCtx.Runtime, siteCtx.VariantID, siteCtx.PluginVer, epID, bootID)
}

func (m *Manager) lookupCatalogCache(siteID, connID, subKey string) *CatalogResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.probeCache {
		if p.SiteID == siteID && p.ConnectionID == connID {
			if res, ok := p.Catalogs[subKey]; ok {
				return res
			}
		}
	}
	return nil
}

func (m *Manager) storeCatalogCache(siteID, connID, subKey string, res *CatalogResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.probeCache {
		if p.SiteID == siteID && p.ConnectionID == connID {
			if p.Catalogs == nil {
				p.Catalogs = make(map[string]*CatalogResult)
			}
			cp := *res
			p.Catalogs[subKey] = &cp
			return
		}
	}
	fallbackKey := siteID + "|" + connID
	p, ok := m.probeCache[fallbackKey]
	if !ok {
		p = &CachedProbe{
			Key:          fallbackKey,
			SiteID:       siteID,
			ConnectionID: connID,
			Catalogs:     make(map[string]*CatalogResult),
		}
		m.probeCache[fallbackKey] = p
	}
	cp := *res
	p.Catalogs[subKey] = &cp
	p.UpdatedAt = time.Now()
}

func normalizeBackends(backends []BackendInfo) {
	for i := range backends {
		if backends[i].Reason == "" && backends[i].Detail != "" {
			backends[i].Reason = backends[i].Detail
		} else if backends[i].Detail == "" && backends[i].Reason != "" {
			backends[i].Detail = backends[i].Reason
		}
	}
}

func buildSessionResult(engine string, decoded *DecodedPluginResponse, latencyMS int64, nativeWS bool) *SessionResult {
	res := &SessionResult{
		OK:        true,
		Mode:      decoded.Mode,
		SessionID: decoded.SID,
		LatencyMS: latencyMS,
		ElapsedMS: latencyMS,
	}
	if decoded.Result != nil {
		res.Server = decoded.Result.Server
		res.Session = decoded.Result.Session
		res.Backends = decoded.Result.Backends
		normalizeBackends(res.Backends)
		res.Warnings = decoded.Result.Warnings
		if decoded.Result.Capabilities != nil {
			res.Capabilities = *decoded.Result.Capabilities
		}
		for _, b := range res.Backends {
			if !b.Available {
				res.MissingBackends = append(res.MissingBackends, b.Name)
			}
		}
	}
	if nativeWS {
		res.Capabilities.Cancel = false
	}
	res.Flavor = NormalizeFlavor(engine, res.Server)
	return res
}

func sortedAnyMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func valueToBindParam(family string, v any) (BindParam, string) {
	switch x := v.(type) {
	case nil:
		return BindParam{Kind: "null", Value: nil}, "NULL"
	case bool:
		return BindParam{Kind: "bool", Value: x}, strings.ToUpper(strconv.FormatBool(x))
	case int:
		return BindParam{Kind: "int", Value: int64(x)}, strconv.Itoa(x)
	case int64:
		return BindParam{Kind: "int", Value: x}, strconv.FormatInt(x, 10)
	case float64:
		if float64(int64(x)) == x {
			return BindParam{Kind: "int", Value: int64(x)}, strconv.FormatInt(int64(x), 10)
		}
		return BindParam{Kind: "float", Value: x}, strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		s := x.String()
		if _, err := strconv.ParseInt(s, 10, 64); err == nil {
			return BindParam{Kind: "int", Value: s}, s
		}
		return BindParam{Kind: "decimal", Value: s}, s
	case map[string]any:
		if b64, ok := x["$bin"].(string); ok {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err == nil {
				return BindParam{Kind: "binary", Value: b64}, FormatBinaryLiteral(family, raw)
			}
			return BindParam{Kind: "binary", Value: b64}, QuoteStringLiteral(family, b64)
		}
		raw, _ := json.Marshal(x)
		return BindParam{Kind: "text", Value: string(raw)}, QuoteStringLiteral(family, string(raw))
	case string:
		return BindParam{Kind: "text", Value: x}, QuoteStringLiteral(family, x)
	default:
		s := fmt.Sprint(x)
		return BindParam{Kind: "text", Value: s}, QuoteStringLiteral(family, s)
	}
}
