package dbmanager

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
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
	AllowedRoots    []string
	Invoke          func(ctx context.Context, args map[string]any, opts InvokeOptions) (*InvokeResponse, error)
}

const (
	defaultSessionExecWaitTimeout = 5 * time.Second
	defaultCatalogLimit           = 500
)

type ActiveSession struct {
	SessionID        string
	SiteID           string
	ConnectionID     string
	ConfigHash       string
	RemoteSID        string
	Mode             string // stateful | stateless
	EndpointID       [envelope.EndpointIDSize]byte
	BootInstanceID   string
	Transaction      string // none | active | failed
	ReadOnly         bool
	TxReadOnly       bool
	BorrowedFromPool bool
	Ephemeral        bool
	Database         string
	Schema           string
	Flavor           string
	Server           *ServerInfo
	Capabilities     Capabilities
	ActiveBusy       bool
	Cursors          map[string]time.Time
	CreatedAt        time.Time
	LastUsedAt       time.Time

	execSem  chan struct{}
	closedCh chan struct{}
	closed   bool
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

	sessionExecWaitTimeout time.Duration

	mu                  sync.Mutex
	closed              bool
	siteGen             map[string]uint64
	connGen             map[string]uint64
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
		store:                  st,
		workspaceDir:           workspaceDir,
		sessionExecWaitTimeout: defaultSessionExecWaitTimeout,
		siteGen:                make(map[string]uint64),
		connGen:                make(map[string]uint64),
		sessions:               make(map[string]*ActiveSession),
		probeCache:             make(map[string]*CachedProbe),
		exports:                make(map[string]*activeExportState),
		exportQueues:           make(map[string][]string),
		runningExportBySite:    make(map[string]string),
		exportConnByJob:        make(map[string]*Connection),
	}
}

func connGenKey(siteID, connID string) string {
	return siteID + "|" + connID
}

func closeSessionClosedChLocked(sess *ActiveSession) {
	if sess != nil && !sess.closed && sess.closedCh != nil {
		sess.closed = true
		close(sess.closedCh)
	}
}

// Close cancels all running export goroutines, clears sessions, and waits for exports to drain.
func (m *Manager) Close() {
	_ = m.CloseWithSessions()
}

// CloseWithSessions cancels all active/queued exports, drains workers, clears local sessions,
// and returns the previously active sessions so the caller can perform bounded remote closes.
func (m *Manager) CloseWithSessions() []ActiveSession {
	m.mu.Lock()
	m.closed = true
	var cancels []context.CancelFunc
	var queuedToPersist []*activeExportState
	now := nowTimestamp()
	for id, st := range m.exports {
		if st.cancel != nil {
			cancels = append(cancels, st.cancel)
		}
		if !st.started {
			if !isTerminalExportStatus(st.job.Status) {
				st.job.Status = "cancelled"
				st.job.ErrorCode = CodeExportCancelled
				st.job.ErrorMessage = "database manager is closing"
				st.job.UpdatedAt = now
				fin := now
				st.job.FinishedAt = &fin
			}
			st.markDoneLocked()
			delete(m.exports, id)
			delete(m.exportConnByJob, id)
			queuedToPersist = append(queuedToPersist, st)
		}
	}
	clear(m.exportQueues)
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	for _, st := range queuedToPersist {
		m.persistExportSnapshot(st, st.job)
	}
	m.exportWG.Wait()

	m.mu.Lock()
	var dropped []ActiveSession
	for _, sess := range m.sessions {
		dropped = append(dropped, *sess)
		closeSessionClosedChLocked(sess)
	}
	clear(m.sessions)
	clear(m.probeCache)
	m.mu.Unlock()
	return dropped
}

// CleanupSite cancels active exports, drops sessions, and invalidates cached probes for one site.
func (m *Manager) CleanupSite(siteID string) []ActiveSession {
	m.CancelExportsForSite(siteID)

	m.mu.Lock()
	m.siteGen[siteID]++
	var dropped []ActiveSession
	for id, sess := range m.sessions {
		if sess.SiteID == siteID {
			dropped = append(dropped, *sess)
			closeSessionClosedChLocked(sess)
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
	m.connGen[connGenKey(siteID, connID)]++
	var dropped []ActiveSession
	for id, sess := range m.sessions {
		if sess.SiteID == siteID && sess.ConnectionID == connID {
			dropped = append(dropped, *sess)
			closeSessionClosedChLocked(sess)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()
	return dropped
}

// DropLocalSession removes only the specified session from local memory when it matches (siteID, connID).
func (m *Manager) DropLocalSession(siteID, connID, sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	m.mu.Lock()
	if sess, ok := m.sessions[sessionID]; ok {
		if (siteID == "" || sess.SiteID == siteID) && (connID == "" || sess.ConnectionID == connID) {
			closeSessionClosedChLocked(sess)
			delete(m.sessions, sessionID)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) evictSession(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	m.mu.Lock()
	if sess, ok := m.sessions[sessionID]; ok {
		closeSessionClosedChLocked(sess)
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()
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

// InspectSessionForReadOnly validates that a session belongs to (siteID, connID, configHash)
// and returns a copy so callers (such as MCP db_query) can enforce read-only session policies.
func (m *Manager) InspectSessionForReadOnly(siteID, connID, configHash, sessionID string) (*ActiveSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[sessionID]
	if !ok {
		return nil, NewError(CodeSessionNotFound, "database session not found: "+sessionID)
	}
	if siteID != "" && sess.SiteID != siteID {
		return nil, NewError(CodeSessionNotFound, "database session does not belong to site "+siteID)
	}
	if connID != "" && sess.ConnectionID != connID {
		return nil, NewError(CodeSessionNotFound, "database session does not belong to connection "+connID)
	}
	if configHash != "" && sess.ConfigHash != "" && sess.ConfigHash != configHash {
		return nil, NewError(CodeSessionExpired, "database connection configuration changed; reopen the session")
	}
	cp := *sess
	return &cp, nil
}

// MarkSessionEphemeral marks an auto-opened session so it is closed automatically once its cursors drain.
func (m *Manager) MarkSessionEphemeral(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	m.mu.Lock()
	if sess, ok := m.sessions[sessionID]; ok {
		sess.Ephemeral = true
	}
	m.mu.Unlock()
}

func validateSessionOwnershipLocked(sess *ActiveSession, siteID string, conn *Connection) error {
	if siteID != "" && sess.SiteID != siteID {
		return NewError(CodeSessionNotFound, "database session does not belong to site "+siteID)
	}
	if conn != nil {
		if sess.ConnectionID != conn.ID {
			return NewError(CodeSessionNotFound, "database session does not belong to connection "+conn.ID)
		}
		if sess.ConfigHash != "" && sess.ConfigHash != conn.ConfigHash() {
			return NewError(CodeSessionExpired, "database connection configuration changed; reopen the session")
		}
	}
	return nil
}

func validateSessionDatabaseContext(sess *ActiveSession, engine, reqDatabase string) error {
	if sess == nil || sess.Mode != "stateful" || engine == EngineSQLite {
		return nil
	}
	reqDB := strings.TrimSpace(reqDatabase)
	if reqDB == "" {
		return nil
	}
	if !strings.EqualFold(reqDB, strings.TrimSpace(sess.Database)) {
		return NewError(
			CodeTransactionStateError,
			fmt.Sprintf("stateful session %s is bound to database %q, not %q; reopen the session for the target database", sess.SessionID, sess.Database, reqDB),
		)
	}
	return nil
}

func (m *Manager) acquireSessionExec(ctx context.Context, siteID string, conn *Connection, sessionID string) (*ActiveSession, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	m.mu.Lock()
	sess, ok := m.sessions[sessionID]
	if !ok {
		m.mu.Unlock()
		return nil, NewError(CodeSessionNotFound, "database session not found: "+sessionID)
	}
	if err := validateSessionOwnershipLocked(sess, siteID, conn); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if sess.Mode != "stateful" {
		sess.LastUsedAt = time.Now()
		cp := *sess
		m.mu.Unlock()
		return &cp, nil
	}
	sem := sess.execSem
	closedCh := sess.closedCh
	waitLimit := m.sessionExecWaitTimeout
	if waitLimit <= 0 {
		waitLimit = defaultSessionExecWaitTimeout
	}
	m.mu.Unlock()

	if sem != nil {
		timer := time.NewTimer(waitLimit)
		defer timer.Stop()
		select {
		case sem <- struct{}{}:
		case <-closedCh:
			return nil, NewError(CodeSessionNotFound, "database session was closed: "+sessionID)
		case <-ctx.Done():
			return nil, NewError(CodeCancelled, "cancelled while waiting for database session: "+ctx.Err().Error())
		case <-timer.C:
			return nil, NewError(CodeTransactionStateError, "concurrent statement execution on the same stateful session timed out waiting for previous statement")
		}
	}

	m.mu.Lock()
	live, ok := m.sessions[sessionID]
	if !ok || live != sess {
		m.mu.Unlock()
		if sem != nil {
			<-sem
		}
		return nil, NewError(CodeSessionNotFound, "database session not found: "+sessionID)
	}
	if err := validateSessionOwnershipLocked(live, siteID, conn); err != nil {
		m.mu.Unlock()
		if sem != nil {
			<-sem
		}
		return nil, err
	}
	live.ActiveBusy = true
	live.LastUsedAt = time.Now()
	cp := *live
	m.mu.Unlock()
	return &cp, nil
}

func (m *Manager) releaseSessionExec(sess *ActiveSession) {
	if sess == nil || sess.Mode != "stateful" {
		return
	}
	m.mu.Lock()
	if live, ok := m.sessions[sess.SessionID]; ok {
		live.ActiveBusy = false
		live.LastUsedAt = time.Now()
	}
	m.mu.Unlock()
	if sess.execSem != nil {
		select {
		case <-sess.execSem:
		default:
		}
	}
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
		m.evictSession(sess.SessionID)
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
	conn, _, err := m.UpdateConnectionWithDropped(ctx, siteID, connID, cfg)
	return conn, err
}

func (m *Manager) UpdateConnectionWithDropped(ctx context.Context, siteID, connID string, cfg ConnectionConfig) (*Connection, []ActiveSession, error) {
	if err := cfg.Validate(); err != nil {
		return nil, nil, err
	}
	norm := cfg.Normalized()
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, nil, err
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
			return nil, nil, NewError(CodeConnectionNotFound, "database connection not found: "+connID)
		}
		return nil, nil, err
	}
	dropped := m.CloseConnectionSessions(siteID, connID)
	conn, err := connectionFromRecord(*rec)
	if err != nil {
		return nil, dropped, err
	}
	return conn, dropped, nil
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
	if len(params.AllowedRoots) == 0 && len(siteCtx.AllowedRoots) > 0 && params.ConnSpec != nil && params.ConnSpec.BorrowFromPool {
		params.AllowedRoots = siteCtx.AllowedRoots
	}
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
		if sess != nil && sess.Mode == "stateful" && sess.RemoteSID != "" {
			if ctx.Err() != nil && params.Action != "cancel" && params.Action != "close" && !siteCtx.NativeWebSocket {
				cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_, _ = siteCtx.Invoke(cancelCtx, BuildPluginArgs(ActionParams{
					Action:    "cancel",
					SID:       sess.RemoteSID,
					TimeoutMS: 3000,
				}), InvokeOptions{ForceUnary: true, TimeoutMS: 3000})
				cancel()
			}
			if dbErr, ok := errors.AsType[*Error](err); ok {
				if dbErr.Code == CodeConnectionLost || dbErr.Code == CodeSessionNotFound || dbErr.Code == CodeSessionExpired {
					m.evictSession(sess.SessionID)
				}
			}
		}
		return nil, rawResp, err
	}

	decoded, decErr := DecodePluginResponse(rawResp.Data)
	if decErr != nil {
		if dbErr, ok := errors.AsType[*Error](decErr); ok {
			// Check if session_not_found is actually worker_affinity_lost due to endpoint/boot drift.
			if dbErr.Code == CodeSessionNotFound {
				if affErr := m.checkWorkerAffinity(sess, rawResp); affErr != nil {
					return nil, rawResp, affErr
				}
			}
			if sess != nil && sess.Mode == "stateful" &&
				(dbErr.Code == CodeConnectionLost || dbErr.Code == CodeSessionNotFound || dbErr.Code == CodeSessionExpired) {
				m.evictSession(sess.SessionID)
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

func (m *Manager) OpenSession(ctx context.Context, siteCtx *SiteContext, conn *Connection, readOnly bool, opts ...OpenSessionOptions) (*SessionResult, error) {
	cfg := conn.ConnectionConfig
	if len(opts) > 0 {
		if db := strings.TrimSpace(opts[0].Database); db != "" && cfg.Engine != EngineSQLite {
			cfg.Database = db
		}
		if sch := strings.TrimSpace(opts[0].Schema); sch != "" {
			cfg.Schema = sch
		}
	}
	if readOnly {
		cfg.ReadOnly = true
	}
	spec, err := BuildConnectionSpec(siteCtx.Runtime, cfg)
	if err != nil {
		return nil, err
	}

	cKey := connGenKey(siteCtx.SiteID, conn.ID)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, NewError(CodeSessionExpired, "database manager is closing")
	}
	startSiteGen := m.siteGen[siteCtx.SiteID]
	startConnGen := m.connGen[cKey]
	m.mu.Unlock()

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

	effectiveDB := cfg.Database
	if effectiveDB == "" && decoded.Result != nil && decoded.Result.Session != nil {
		effectiveDB = decoded.Result.Session.Database
	}
	effectiveSchema := cfg.Schema
	if effectiveSchema == "" && decoded.Result != nil && decoded.Result.Session != nil {
		effectiveSchema = decoded.Result.Session.Schema
	}

	cacheKey := m.probeCacheKey(siteCtx, conn, rawResp.EndpointID, rawResp.BootInstanceID)

	m.mu.Lock()
	if m.closed || m.siteGen[siteCtx.SiteID] != startSiteGen || m.connGen[cKey] != startConnGen {
		m.mu.Unlock()
		if mode == "stateful" && decoded.SID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, _, _ = m.invokePlugin(closeCtx, siteCtx, ActionParams{
				Action:    "close",
				SID:       decoded.SID,
				TimeoutMS: 3000,
			}, true, nil)
			cancel()
		}
		return nil, NewError(CodeSessionExpired, "database connection or site changed while opening session")
	}

	if mode == "stateful" && decoded.SID != "" {
		borrowed := cfg.Java != nil && cfg.Java.BorrowFromPool
		if !borrowed && decoded.Result != nil && decoded.Result.Session != nil && decoded.Result.Session.BorrowedFromPool {
			borrowed = true
		}
		localID := newDBID("dbsess")
		sess := &ActiveSession{
			SessionID:        localID,
			SiteID:           siteCtx.SiteID,
			ConnectionID:     conn.ID,
			ConfigHash:       conn.ConfigHash(),
			RemoteSID:        decoded.SID,
			Mode:             "stateful",
			EndpointID:       rawResp.EndpointID,
			BootInstanceID:   rawResp.BootInstanceID,
			Transaction:      "none",
			ReadOnly:         cfg.ReadOnly,
			BorrowedFromPool: borrowed,
			Database:         effectiveDB,
			Schema:           effectiveSchema,
			Flavor:           res.Flavor,
			Server:           res.Server,
			Capabilities:     res.Capabilities,
			Cursors:          make(map[string]time.Time),
			CreatedAt:        time.Now(),
			LastUsedAt:       time.Now(),
			execSem:          make(chan struct{}, 1),
			closedCh:         make(chan struct{}),
		}
		m.sessions[localID] = sess
		res.SessionID = localID
		res.Session = &SessionState{
			SessionID:        localID,
			Mode:             "stateful",
			Transaction:      "none",
			ReadOnly:         cfg.ReadOnly,
			BorrowedFromPool: borrowed,
			Database:         effectiveDB,
			Schema:           effectiveSchema,
		}
	} else {
		borrowed := cfg.Java != nil && cfg.Java.BorrowFromPool
		res.SessionID = ""
		res.Session = &SessionState{
			Mode:             "stateless",
			Transaction:      "none",
			ReadOnly:         cfg.ReadOnly,
			BorrowedFromPool: borrowed,
			Database:         effectiveDB,
			Schema:           effectiveSchema,
		}
	}

	// Cache probe metadata keyed by site+conn+hash+runtime+variant+pluginVer+endpoint+boot.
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
	return m.CloseSessionForConnection(ctx, siteCtx, "", "", sessionID)
}

func (m *Manager) CloseSessionForConnection(ctx context.Context, siteCtx *SiteContext, siteID, connID, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	m.mu.Lock()
	sess, ok := m.sessions[sessionID]
	if ok {
		if (siteID != "" && sess.SiteID != siteID) || (connID != "" && sess.ConnectionID != connID) {
			m.mu.Unlock()
			return NewError(CodeSessionNotFound, "database session does not belong to this connection")
		}
		closeSessionClosedChLocked(sess)
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()
	if !ok || sess.Mode != "stateful" || sess.RemoteSID == "" {
		return nil
	}
	_, _, err := m.invokePlugin(ctx, siteCtx, ActionParams{
		Action:    "close",
		SID:       sess.RemoteSID,
		TimeoutMS: 5000,
	}, true, nil)
	if err != nil {
		if dbErr, ok := errors.AsType[*Error](err); ok && (dbErr.Code == CodeSessionNotFound || dbErr.Code == CodeSessionExpired) {
			return nil
		}
		return err
	}
	return nil
}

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

func (m *Manager) ResolveConnectionFamily(conn *Connection, sessionID string) string {
	if conn == nil {
		return FamilyPostgreSQL
	}
	fam, _, _ := m.resolveConnectionFamily(conn, m.getSession(sessionID))
	return fam
}

func (m *Manager) resolveConnectionFamily(conn *Connection, sess *ActiveSession) (family, flavor string, resolved bool) {
	if conn == nil {
		return FamilyPostgreSQL, "", false
	}
	eng := NormalizeEngineID(conn.Engine)
	if eng != EngineGeneric {
		fl := eng
		if sess != nil && sess.Flavor != "" {
			fl = sess.Flavor
		}
		return FamilyForEngine(eng), fl, true
	}
	flavor = EngineGeneric
	var srv *ServerInfo
	if sess != nil {
		if sess.Flavor != "" {
			flavor = sess.Flavor
		}
		if sess.Server != nil {
			srv = sess.Server
		}
	}
	if flavor == EngineGeneric || srv == nil {
		m.mu.Lock()
		for _, p := range m.probeCache {
			if p.ConnectionID == conn.ID && (conn.SiteID == "" || p.SiteID == conn.SiteID) {
				if flavor == EngineGeneric && p.Flavor != "" {
					flavor = p.Flavor
				}
				if srv == nil && p.Server != nil {
					srv = p.Server
				}
				break
			}
		}
		m.mu.Unlock()
	}
	if df := strings.ToLower(strings.TrimSpace(conn.DialectFamily)); IsValidDialectFamily(df) {
		return df, flavor, true
	}
	if fam, ok := FamilyForFlavor(flavor); ok {
		return fam, flavor, true
	}
	if srv != nil {
		if fl := NormalizeFlavor(eng, srv); fl != "" && fl != EngineGeneric {
			flavor = fl
			if fam, ok := FamilyForFlavor(fl); ok {
				return fam, flavor, true
			}
		}
	}
	if fam, ok := InferDialectFamilyFromConfig(conn.ConnectionConfig); ok {
		return fam, flavor, true
	}
	return FamilyPostgreSQL, flavor, false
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

	// Stateful session: batch multi-row mutations into one atomic exec RPC when eligible;
	// otherwise fall back to parameterized statements inside a transaction (or savepoint).
	if sess != nil && sess.Mode == "stateful" {
		if sess.Transaction == "failed" {
			return nil, NewError(CodeTransactionStateError, "current transaction is aborted; roll back the transaction before applying mutations")
		}
		family, _, _ = m.resolveConnectionFamily(conn, sess)

		if len(plan) > 1 && !planRequiresParameterizedExec(family, plan) && batchSQLBytes(previewSQLs) <= MaxBatchSQLBytes {
			batchParams := ActionParams{
				Action:          "exec",
				SID:             sess.RemoteSID,
				Statements:      previewSQLs,
				StatementBounds: buildStatementBounds(plan),
				Atomic:          true,
				TimeoutMS:       req.TimeoutMS,
			}
			if EnforceCarrierBudget(BuildPluginArgs(batchParams), siteCtx.TrafficProfile, siteCtx.StreamUpgraded) == nil {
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
					}, nil
				}
				dbErr, ok := errors.AsType[*Error](execErr)
				if !ok || sess.Transaction != "active" || dbErr.Code != CodeCapabilityUnsupported {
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
					}, dbErr
				}
				// Remote plugin cannot create a savepoint via driver API; fall through to
				// explicit SQL savepoint + sequential parameterized execution.
			}
		}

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
				rolledBack := false
				cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
				if startedTx {
					if _, _, rbErr := m.invokePlugin(cleanCtx, siteCtx, ActionParams{
						Action:    "tx",
						SID:       sess.RemoteSID,
						Op:        "rollback",
						TimeoutMS: 5000,
					}, true, sess); rbErr == nil {
						rolledBack = true
					} else {
						m.evictAndBestEffortClose(cleanCtx, siteCtx, sess)
					}
				} else if usedSavepoint {
					if _, _, rbErr := m.invokePlugin(cleanCtx, siteCtx, ActionParams{
						Action:    "exec",
						SID:       sess.RemoteSID,
						SQL:       spRollbackSQL,
						TimeoutMS: 5000,
					}, true, sess); rbErr == nil {
						rolledBack = true
						if spReleaseSQL != "" {
							_, _, _ = m.invokePlugin(cleanCtx, siteCtx, ActionParams{
								Action:    "exec",
								SID:       sess.RemoteSID,
								SQL:       spReleaseSQL,
								TimeoutMS: 5000,
							}, true, sess)
						}
					} else {
						m.evictAndBestEffortClose(cleanCtx, siteCtx, sess)
					}
				}
				cleanCancel()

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
				m.recordQueryHistory(siteCtx.SiteID, conn, strings.Join(previewSQLs, ";\n"), "update", nil, dbErr, time.Since(started).Milliseconds())
				return &MutateResult{
					OK:           false,
					AffectedRows: reportedAff,
					Applied:      reportedApplied,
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

	// Stateless path: single operation uses parameterized exec with min_aff/max_aff;
	// multi-operation uses atomic batch exec with dialect-escaped statements and per-statement bounds.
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

	sess := m.getSession(req.SessionID)
	family, flavor, resolvedFamily := m.resolveConnectionFamily(conn, sess)
	var epID [envelope.EndpointIDSize]byte
	var bootID string
	if sess != nil {
		epID = sess.EndpointID
		bootID = sess.BootInstanceID
	}
	if flavor == EngineGeneric {
		urlLower := strings.ToLower(strings.TrimSpace(conn.URLOverride))
		switch {
		case strings.HasPrefix(urlLower, "jdbc:h2:"):
			flavor = "h2"
		case strings.HasPrefix(urlLower, "jdbc:hsqldb:"):
			flavor = "hsqldb"
		case strings.HasPrefix(urlLower, "jdbc:derby:"):
			flavor = "derby"
		}
	}
	isEmbeddedFlavor := flavor == "h2" || flavor == "hsqldb" || flavor == "derby"
	isGenericOrEmbedded := isEmbeddedFlavor || (conn.Engine == EngineGeneric && !resolvedFamily)

	effectiveLimit := req.Limit
	if effectiveLimit <= 0 || effectiveLimit > MaxRowsLimit {
		effectiveLimit = defaultCatalogLimit
	}

	probeKey := m.probeCacheKey(siteCtx, conn, epID, bootID)
	cacheSubKey := fmt.Sprintf("%s|%s|%s|%s|%s|%d", action, req.Database, req.Schema, req.Table, req.NamePattern, effectiveLimit)
	if !req.Refresh {
		if cached := m.lookupCatalogCache(probeKey, cacheSubKey); cached != nil {
			cp := *cached
			cp.Cached = true
			cp.Source = "cache"
			return &cp, nil
		}
	}

	canMetaFallback := siteCtx.Runtime == "java" || siteCtx.Runtime == "dotnet"

	// Generic connections whose dialect family cannot be resolved on runtimes without driver metadata fallback
	// must not blindly execute PostgreSQL pg_catalog queries.
	if conn.Engine == EngineGeneric && !resolvedFamily && !canMetaFallback && action != "ddl" {
		return nil, NewError(CodeCapabilityUnsupported, "generic connection dialect_family is unknown on runtime "+siteCtx.Runtime+"; configure dialect_family (mysql, postgresql, oracle, sqlite, or sqlserver) to load catalog metadata")
	}

	// Generic / Embedded JDBC engines (H2, HSQLDB, Derby) must not run PostgreSQL pg_catalog
	// or PostgreSQL information_schema SQL queries.
	if isGenericOrEmbedded {
		switch action {
		case "databases":
			catRes := &CatalogResult{
				Action:    action,
				Database:  req.Database,
				Schema:    req.Schema,
				Table:     req.Table,
				Flavor:    flavor,
				Source:    "meta_fallback",
				Items:     []CatalogItem{},
				Databases: []string{},
			}
			if dbName := strings.TrimSpace(conn.Database); dbName != "" {
				catRes.Items = []CatalogItem{{Name: dbName, Type: "database"}}
				catRes.Databases = []string{dbName}
			}
			m.storeCatalogCache(probeKey, siteCtx.SiteID, conn.ID, cacheSubKey, catRes)
			return catRes, nil
		case "triggers":
			catRes := &CatalogResult{
				Action:   action,
				Database: req.Database,
				Schema:   req.Schema,
				Table:    req.Table,
				Flavor:   flavor,
				Source:   "meta_fallback",
				Triggers: []TriggerMeta{},
			}
			m.storeCatalogCache(probeKey, siteCtx.SiteID, conn.ID, cacheSubKey, catRes)
			return catRes, nil
		case "routines":
			catRes := &CatalogResult{
				Action:   action,
				Database: req.Database,
				Schema:   req.Schema,
				Table:    req.Table,
				Flavor:   flavor,
				Source:   "meta_fallback",
				Routines: []RoutineMeta{},
			}
			m.storeCatalogCache(probeKey, siteCtx.SiteID, conn.ID, cacheSubKey, catRes)
			return catRes, nil
		}
	}

	var queries []string
	if !isGenericOrEmbedded || (!canMetaFallback && action != "ddl") {
		var qErr error
		queries, qErr = CatalogQueries(family, flavor, action, req.Database, req.Schema, req.Table, req.NamePattern, effectiveLimit)
		if qErr != nil {
			return nil, qErr
		}
	} else if (action == "columns" || action == "indexes" || action == "constraints" || action == "foreign_keys" || action == "ddl") && strings.TrimSpace(req.Table) == "" {
		return nil, NewError(CodeInvalidArgument, fmt.Sprintf("table is required for %s catalog", action))
	}

	closeCatalogCursor := func(res *QueryResult) {
		if res != nil && res.CursorID != "" && req.SessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = m.CloseCursor(closeCtx, siteCtx, conn, req.SessionID, res.CursorID)
			cancel()
		}
	}

	var (
		qr      *QueryResult
		lastErr error
		source  = "sql"
	)

	if isGenericOrEmbedded && canMetaFallback && action != "ddl" {
		fbRes, fbErr := m.tryMetaFallback(ctx, siteCtx, conn, req, action)
		if fbErr != nil {
			return nil, fbErr
		}
		qr = fbRes
		source = "meta_fallback"
	} else if !isGenericOrEmbedded || action != "ddl" {
		for _, sqlText := range queries {
			isInternalDMTableDef := strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sqlText)), "CALL SP_TABLEDEF(")
			qr, lastErr = m.Query(ctx, siteCtx, conn, QueryRequest{
				SessionID:   req.SessionID,
				Database:    req.Database,
				Schema:      req.Schema,
				SQL:         sqlText,
				MaxRows:     effectiveLimit,
				TimeoutMS:   conn.QueryTimeoutMS,
				ReadOnly:    !isInternalDMTableDef,
				SkipHistory: true,
			})
			if lastErr == nil && qr != nil {
				closeCatalogCursor(qr)
				break
			}
			if lastErr != nil && !isCatalogFallbackEligibleError(lastErr) {
				return nil, lastErr
			}
		}

		// Fallback to native driver metadata on Java & .NET for eligible catalog SQL errors.
		// For action=="ddl", degrade smoothly to AssembleTableDDL instead of failing when viewdef errors on a table.
		if lastErr != nil && len(queries) > 0 {
			switch {
			case action == "ddl" && isCatalogFallbackEligibleError(lastErr):
				qr = nil
			case isCatalogFallbackEligibleError(lastErr) && canMetaFallback:
				fbRes, fbErr := m.tryMetaFallback(ctx, siteCtx, conn, req, action)
				if fbErr != nil || fbRes == nil {
					if !isGenericOrEmbedded || (action != "triggers" && action != "routines") {
						return nil, lastErr
					}
					qr = &QueryResult{Kind: "meta"}
					source = "meta_fallback"
				} else {
					qr = fbRes
					source = "meta_fallback"
				}
			default:
				return nil, lastErr
			}
		} else if isGenericOrEmbedded && canMetaFallback && action != "ddl" && (qr == nil || len(qr.Rows) == 0) {
			if fbRes, fbErr := m.tryMetaFallback(ctx, siteCtx, conn, req, action); fbErr == nil && fbRes != nil && len(fbRes.Rows) > 0 {
				qr = fbRes
				source = "meta_fallback"
			}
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
		if source == "meta_fallback" {
			items = filterMetaFallbackCatalogItems(items, req.Schema, req.NamePattern, isGenericOrEmbedded)
		}
		catRes.Items = items
		catRes.Objects = items
		if family != FamilySQLite && source != "meta_fallback" {
			if routineQueries := catalogRoutinesSQL(family, req.Schema, effectiveLimit); len(routineQueries) > 0 {
				for _, rSQL := range routineQueries {
					if rQR, rErr := m.Query(ctx, siteCtx, conn, QueryRequest{
						SessionID:   req.SessionID,
						Database:    req.Database,
						Schema:      req.Schema,
						SQL:         rSQL,
						MaxRows:     effectiveLimit,
						TimeoutMS:   conn.QueryTimeoutMS,
						ReadOnly:    true,
						SkipHistory: true,
					}); rErr == nil && rQR != nil {
						closeCatalogCursor(rQR)
						catRes.Routines = parseCatalogRoutines(rQR)
						break
					}
				}
			}
		}
	case "tables":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		if source == "meta_fallback" {
			items = filterMetaFallbackCatalogItems(items, req.Schema, req.NamePattern, isGenericOrEmbedded)
		}
		catRes.Items = items
		catRes.Objects = items
		catRes.Tables = items
	case "views":
		items := parseCatalogItems(action, qr, family, req.Database, req.Schema)
		if source == "meta_fallback" {
			items = filterMetaFallbackCatalogItems(items, req.Schema, req.NamePattern, isGenericOrEmbedded)
		}
		catRes.Items = items
		catRes.Objects = items
		catRes.Views = items
	case "columns":
		catRes.Columns = parseCatalogColumns(qr, family, req.Schema, req.Table)
	case "indexes":
		idxs := parseCatalogIndexes(qr, family)
		if family == FamilySQLite && len(idxs) > 0 {
			prefix := ""
			if isSQLiteAttachedDB(req.Database) {
				prefix = QuoteIdent(family, req.Database) + "."
			}
			for i := range idxs {
				if len(idxs[i].Columns) > 0 || idxs[i].Name == "" {
					continue
				}
				infoSQL := fmt.Sprintf(`PRAGMA %sindex_info(%s)`, prefix, QuoteStringLiteral(family, idxs[i].Name))
				if infoQR, infoErr := m.Query(ctx, siteCtx, conn, QueryRequest{
					SessionID:   req.SessionID,
					Database:    req.Database,
					Schema:      req.Schema,
					SQL:         infoSQL,
					MaxRows:     effectiveLimit,
					TimeoutMS:   conn.QueryTimeoutMS,
					ReadOnly:    true,
					SkipHistory: true,
				}); infoErr == nil && infoQR != nil {
					closeCatalogCursor(infoQR)
					infoIdx := colIndexMap(infoQR.Columns)
					for _, row := range infoQR.Rows {
						colName := rowCellByKey(row, infoIdx, "name")
						if colName == "" && len(row) > 2 {
							colName = cellStr(row[2])
						}
						if colName != "" {
							idxs[i].Columns = append(idxs[i].Columns, colName)
						}
					}
				}
			}
		}
		catRes.Indexes = idxs
	case "constraints":
		cons := parseCatalogConstraints(qr, family)
		if family == FamilySQLite {
			cons = m.enrichSQLiteConstraints(ctx, siteCtx, conn, req, effectiveLimit, closeCatalogCursor, cons)
		}
		catRes.Constraints = cons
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
		if family == FamilySQLite && strings.TrimSpace(ddlText) != "" {
			ddlText = m.appendSQLiteAssociatedDDL(ctx, siteCtx, conn, req, effectiveLimit, closeCatalogCursor, ddlText)
		}
		if strings.TrimSpace(ddlText) == "" {
			colsRes, colsErr := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
				SessionID: req.SessionID, Action: "columns", Database: req.Database, Schema: req.Schema, Table: req.Table, Refresh: req.Refresh,
			})
			if colsErr != nil {
				return nil, colsErr
			}
			if colsRes == nil || len(colsRes.Columns) == 0 {
				if lastErr != nil {
					return nil, lastErr
				}
				return nil, NewError(CodeObjectNotFound, fmt.Sprintf("table %q not found or has no columns", req.Table))
			}
			idxRes, idxErr := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
				SessionID: req.SessionID, Action: "indexes", Database: req.Database, Schema: req.Schema, Table: req.Table, Refresh: req.Refresh,
			})
			if idxErr != nil && !isCatalogFallbackEligibleError(idxErr) {
				return nil, idxErr
			}
			conRes, conErr := m.LoadCatalog(ctx, siteCtx, conn, CatalogRequest{
				SessionID: req.SessionID, Action: "constraints", Database: req.Database, Schema: req.Schema, Table: req.Table, Refresh: req.Refresh,
			})
			if conErr != nil && !isCatalogFallbackEligibleError(conErr) {
				return nil, conErr
			}
			var idxs []IndexMeta
			var cons []ConstraintMeta
			if idxRes != nil {
				idxs = idxRes.Indexes
			}
			if conRes != nil {
				cons = conRes.Constraints
			}
			cols := append([]ColumnMeta(nil), colsRes.Columns...)
			hasPK := false
			for _, col := range cols {
				if col.PrimaryKey {
					hasPK = true
					break
				}
			}
			if !hasPK && len(idxs) > 0 {
				pkSet := make(map[string]bool)
				for _, idx := range idxs {
					if idx.Primary {
						for _, c := range idx.Columns {
							pkSet[strings.ToLower(strings.TrimSpace(c))] = true
						}
					}
				}
				for i := range cols {
					if pkSet[strings.ToLower(strings.TrimSpace(cols[i].Name))] {
						cols[i].PrimaryKey = true
					}
				}
			}
			ddlText = AssembleTableDDL(family, req.Schema, req.Table, cols, idxs, cons)
			if colsRes.Source == "meta_fallback" {
				catRes.Source = "meta_fallback"
			}
		}
		catRes.DDL = ddlText
	}

	m.storeCatalogCache(probeKey, siteCtx.SiteID, conn.ID, cacheSubKey, catRes)
	return catRes, nil
}

func isCatalogFallbackEligibleError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	dbErr, ok := errors.AsType[*Error](err)
	if !ok {
		return false
	}
	switch dbErr.Code {
	case CodeSQLSyntaxError, CodeObjectNotFound, CodePermissionDenied, CodeCapabilityUnsupported, CodeExecFailed:
		return true
	default:
		return false
	}
}

func filterMetaFallbackCatalogItems(items []CatalogItem, reqSchema, pattern string, filterSystemSchemas bool) []CatalogItem {
	pat := strings.ToLower(strings.TrimSpace(pattern))
	out := make([]CatalogItem, 0, len(items))
	for _, it := range items {
		if pat != "" && !strings.Contains(strings.ToLower(it.Name), pat) {
			continue
		}
		if filterSystemSchemas && strings.TrimSpace(reqSchema) == "" {
			switch strings.ToUpper(strings.TrimSpace(it.Schema)) {
			case "INFORMATION_SCHEMA", "SYS", "SYSIBM", "SYSCAT", "SYSCS_DIAG", "SYSCS_UTIL", "SYSFUN", "SYSPROC", "SYSSTAT", "SQLJ", "SYSTEM_LOBS":
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func (m *Manager) tryMetaFallback(ctx context.Context, siteCtx *SiteContext, conn *Connection, req CatalogRequest, action string) (*QueryResult, error) {
	if siteCtx.Runtime != "java" && siteCtx.Runtime != "dotnet" {
		return nil, NewError(CodeCapabilityUnsupported, "meta_fallback only supported on java and dotnet")
	}
	fbOp := action
	switch fbOp {
	case "objects", "views":
		fbOp = "tables"
	}
	switch fbOp {
	case "databases", "schemas", "tables", "columns", "indexes", "constraints", "foreign_keys":
	default:
		return nil, NewError(CodeCapabilityUnsupported, "meta_fallback unsupported for "+action)
	}
	res, err := m.invokeMetaFallbackOp(ctx, siteCtx, conn, req, action, fbOp)
	if err != nil && fbOp == "constraints" {
		if dbErr, ok := errors.AsType[*Error](err); ok &&
			(dbErr.Code == CodeCapabilityUnsupported || dbErr.Code == CodeInvalidArgument) {
			return m.invokeMetaFallbackOp(ctx, siteCtx, conn, req, action, "foreign_keys")
		}
	}
	return res, err
}

func (m *Manager) invokeMetaFallbackOp(ctx context.Context, siteCtx *SiteContext, conn *Connection, req CatalogRequest, action, fbOp string) (*QueryResult, error) {
	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	catFilter := map[string]any{
		"action": fbOp,
	}
	if db := strings.TrimSpace(req.Database); db != "" {
		catFilter["catalog"] = db
	}
	if sch := strings.TrimSpace(req.Schema); sch != "" {
		catFilter["schema"] = sch
	}
	if tbl := strings.TrimSpace(req.Table); tbl != "" {
		catFilter["table"] = tbl
	}
	switch action {
	case "objects":
		catFilter["types"] = []any{"TABLE", "VIEW"}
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
	if sess != nil && sess.Mode == "stateful" {
		params.SID = sess.RemoteSID
	} else {
		cfg := conn.ConnectionConfig
		if req.Database != "" && cfg.Engine != EngineSQLite {
			cfg.Database = req.Database
		}
		if req.Schema != "" {
			cfg.Schema = req.Schema
		}
		spec, err := BuildConnectionSpec(siteCtx.Runtime, cfg)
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

func (m *Manager) enrichSQLiteConstraints(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	effectiveLimit int,
	closeCursor func(*QueryResult),
	foreignKeys []ConstraintMeta,
) []ConstraintMeta {
	prefix := ""
	if isSQLiteAttachedDB(req.Database) {
		prefix = QuoteIdent(FamilySQLite, req.Database) + "."
	}
	var out []ConstraintMeta

	// 1. PRIMARY KEY from PRAGMA table_info (columns where pk > 0, sorted by pk position).
	tiSQL := fmt.Sprintf(`PRAGMA %stable_info(%s)`, prefix, QuoteStringLiteral(FamilySQLite, req.Table))
	if tiQR, tiErr := m.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID:   req.SessionID,
		Database:    req.Database,
		Schema:      req.Schema,
		SQL:         tiSQL,
		MaxRows:     effectiveLimit,
		TimeoutMS:   conn.QueryTimeoutMS,
		ReadOnly:    true,
		SkipHistory: true,
	}); tiErr == nil && tiQR != nil {
		closeCursor(tiQR)
		idx := colIndexMap(tiQR.Columns)
		type pkCol struct {
			pos  int
			name string
		}
		var pkCols []pkCol
		for _, row := range tiQR.Rows {
			pkStr := rowCellByKey(row, idx, "pk")
			if pkStr == "" && len(row) > 5 {
				pkStr = cellStr(row[5])
			}
			pos, err := strconv.Atoi(strings.TrimSpace(pkStr))
			if err != nil || pos <= 0 {
				continue
			}
			colName := rowCellByKey(row, idx, "name")
			if colName == "" && len(row) > 1 {
				colName = cellStr(row[1])
			}
			if colName != "" {
				pkCols = append(pkCols, pkCol{pos: pos, name: colName})
			}
		}
		if len(pkCols) > 0 {
			slices.SortFunc(pkCols, func(a, b pkCol) int { return cmp.Compare(a.pos, b.pos) })
			names := make([]string, len(pkCols))
			for i, p := range pkCols {
				names[i] = p.name
			}
			out = append(out, ConstraintMeta{
				Name:    "pk_" + req.Table,
				Type:    "PRIMARY KEY",
				Columns: names,
			})
		}
	}

	// 2. UNIQUE constraints from PRAGMA index_list where unique = 1 and origin != 'pk'.
	ilSQL := fmt.Sprintf(`PRAGMA %sindex_list(%s)`, prefix, QuoteStringLiteral(FamilySQLite, req.Table))
	if ilQR, ilErr := m.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID:   req.SessionID,
		Database:    req.Database,
		Schema:      req.Schema,
		SQL:         ilSQL,
		MaxRows:     effectiveLimit,
		TimeoutMS:   conn.QueryTimeoutMS,
		ReadOnly:    true,
		SkipHistory: true,
	}); ilErr == nil && ilQR != nil {
		closeCursor(ilQR)
		idx := colIndexMap(ilQR.Columns)
		for _, row := range ilQR.Rows {
			uStr := rowCellByKey(row, idx, "unique")
			if uStr == "" && len(row) > 2 {
				uStr = cellStr(row[2])
			}
			if uStr != "1" && !strings.EqualFold(uStr, "true") {
				continue
			}
			origin := rowCellByKey(row, idx, "origin")
			if origin == "" && len(row) > 3 {
				origin = cellStr(row[3])
			}
			if strings.EqualFold(origin, "pk") {
				continue
			}
			idxName := rowCellByKey(row, idx, "name")
			if idxName == "" && len(row) > 1 {
				idxName = cellStr(row[1])
			}
			if idxName == "" {
				continue
			}
			var uCols []string
			infoSQL := fmt.Sprintf(`PRAGMA %sindex_info(%s)`, prefix, QuoteStringLiteral(FamilySQLite, idxName))
			if infoQR, infoErr := m.Query(ctx, siteCtx, conn, QueryRequest{
				SessionID:   req.SessionID,
				Database:    req.Database,
				Schema:      req.Schema,
				SQL:         infoSQL,
				MaxRows:     effectiveLimit,
				TimeoutMS:   conn.QueryTimeoutMS,
				ReadOnly:    true,
				SkipHistory: true,
			}); infoErr == nil && infoQR != nil {
				closeCursor(infoQR)
				infoIdx := colIndexMap(infoQR.Columns)
				for _, iRow := range infoQR.Rows {
					colName := rowCellByKey(iRow, infoIdx, "name")
					if colName == "" && len(iRow) > 2 {
						colName = cellStr(iRow[2])
					}
					if colName != "" {
						uCols = append(uCols, colName)
					}
				}
			}
			out = append(out, ConstraintMeta{
				Name:    idxName,
				Type:    "UNIQUE",
				Columns: uCols,
			})
		}
	}

	// 3. FOREIGN KEY constraints from PRAGMA foreign_key_list.
	out = append(out, foreignKeys...)
	return out
}

func (m *Manager) appendSQLiteAssociatedDDL(
	ctx context.Context,
	siteCtx *SiteContext,
	conn *Connection,
	req CatalogRequest,
	effectiveLimit int,
	closeCursor func(*QueryResult),
	baseDDL string,
) string {
	master := "sqlite_master"
	if isSQLiteAttachedDB(req.Database) {
		master = QuoteIdent(FamilySQLite, req.Database) + ".sqlite_master"
	}
	extraSQL := fmt.Sprintf(
		`SELECT sql FROM %s WHERE tbl_name = %s AND type IN ('index','trigger') AND sql IS NOT NULL ORDER BY CASE type WHEN 'index' THEN 0 ELSE 1 END, name`,
		master, QuoteStringLiteral(FamilySQLite, req.Table),
	)
	extraQR, extraErr := m.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID:   req.SessionID,
		Database:    req.Database,
		Schema:      req.Schema,
		SQL:         extraSQL,
		MaxRows:     effectiveLimit,
		TimeoutMS:   conn.QueryTimeoutMS,
		ReadOnly:    true,
		SkipHistory: true,
	})
	if extraErr != nil || extraQR == nil || len(extraQR.Rows) == 0 {
		return baseDDL
	}
	closeCursor(extraQR)
	var b strings.Builder
	trimmedBase := strings.TrimSpace(baseDDL)
	b.WriteString(trimmedBase)
	if !strings.HasSuffix(trimmedBase, ";") {
		b.WriteByte(';')
	}
	idx := colIndexMap(extraQR.Columns)
	for _, row := range extraQR.Rows {
		stmt := strings.TrimSpace(rowCellByKey(row, idx, "sql"))
		if stmt == "" && len(row) > 0 {
			stmt = strings.TrimSpace(cellStr(row[0]))
		}
		if stmt == "" {
			continue
		}
		b.WriteString("\n")
		b.WriteString(stmt)
		if !strings.HasSuffix(stmt, ";") {
			b.WriteByte(';')
		}
	}
	return b.String()
}

func (m *Manager) probeCacheKey(siteCtx *SiteContext, conn *Connection, epID [envelope.EndpointIDSize]byte, bootID string) string {
	return fmt.Sprintf("%s|%s|%s|%s|%s|%s|%x|%s",
		siteCtx.SiteID, conn.ID, conn.ConfigHash(), siteCtx.Runtime, siteCtx.VariantID, siteCtx.PluginVer, epID, bootID)
}

func (m *Manager) lookupCatalogCache(probeKey, subKey string) *CatalogResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.probeCache[probeKey]; ok {
		if res, exists := p.Catalogs[subKey]; exists {
			return res
		}
	}
	return nil
}

func (m *Manager) storeCatalogCache(probeKey, siteID, connID, subKey string, res *CatalogResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.probeCache[probeKey]
	if !ok {
		p = &CachedProbe{
			Key:          probeKey,
			SiteID:       siteID,
			ConnectionID: connID,
			Catalogs:     make(map[string]*CatalogResult),
		}
		m.probeCache[probeKey] = p
	}
	if p.Catalogs == nil {
		p.Catalogs = make(map[string]*CatalogResult)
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
	slices.Sort(keys)
	return keys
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

func lookupColumnKind(colTypes map[string]string, col string) string {
	if len(colTypes) == 0 {
		return ""
	}
	if k, ok := colTypes[col]; ok {
		return normalizeColKind(k)
	}
	lowerCol := strings.ToLower(strings.TrimSpace(col))
	for name, k := range colTypes {
		if strings.ToLower(strings.TrimSpace(name)) == lowerCol {
			return normalizeColKind(k)
		}
	}
	return ""
}

func normalizeColKind(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	if k == "" || k == "unknown" {
		return ""
	}
	return k
}

func formatBoolPreviewLiteral(family string, b bool) string {
	if family == FamilyOracle || family == FamilySQLServer {
		if b {
			return "1"
		}
		return "0"
	}
	if b {
		return "TRUE"
	}
	return "FALSE"
}

func parseBoolValue(colName string, v any) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case int:
		if x == 0 {
			return false, nil
		}
		if x == 1 {
			return true, nil
		}
	case int64:
		if x == 0 {
			return false, nil
		}
		if x == 1 {
			return true, nil
		}
	case float64:
		if x == 0 {
			return false, nil
		}
		if x == 1 {
			return true, nil
		}
	case json.Number:
		switch strings.TrimSpace(x.String()) {
		case "0":
			return false, nil
		case "1":
			return true, nil
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "t", "yes":
			return true, nil
		case "false", "0", "f", "no":
			return false, nil
		}
	}
	return false, NewError(CodeInvalidArgument, fmt.Sprintf("invalid boolean value %v for column %q", v, colName))
}

func parseInt64Value(colName string, v any) (int64, error) {
	switch x := v.(type) {
	case int:
		return int64(x), nil
	case int64:
		return x, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < math.MinInt64 || x > math.MaxInt64 {
			return 0, NewError(CodeInvalidArgument, fmt.Sprintf("invalid integer value %v for column %q", v, colName))
		}
		return int64(x), nil
	case json.Number:
		s := strings.TrimSpace(x.String())
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, NewError(CodeInvalidArgument, fmt.Sprintf("invalid integer value %q for column %q", s, colName))
		}
		return n, nil
	case string:
		s := strings.TrimSpace(x)
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, NewError(CodeInvalidArgument, fmt.Sprintf("invalid integer value %q for column %q", x, colName))
		}
		return n, nil
	default:
		return 0, NewError(CodeInvalidArgument, fmt.Sprintf("invalid integer value %v for column %q", v, colName))
	}
}

func isStrictDecimalLiteral(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '+' || s[i] == '-' {
		i++
		if i >= len(s) {
			return false
		}
	}
	intDigits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		intDigits++
		i++
	}
	fracDigits := 0
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			fracDigits++
			i++
		}
	}
	if intDigits == 0 && fracDigits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			expDigits++
			i++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(s)
}

func parseDecimalStringValue(colName string, v any) (string, error) {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid numeric value %v for column %q", v, colName))
		}
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	case json.Number:
		s := strings.TrimSpace(x.String())
		if !isStrictDecimalLiteral(s) {
			return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid numeric value %q for column %q", s, colName))
		}
		return strings.TrimPrefix(s, "+"), nil
	case string:
		s := strings.TrimSpace(x)
		if !isStrictDecimalLiteral(s) {
			return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid numeric value %q for column %q", x, colName))
		}
		return strings.TrimPrefix(s, "+"), nil
	default:
		return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid numeric value %v for column %q", v, colName))
	}
}

func valueToBindParam(family, colName string, v any, colKind string) (BindParam, string, error) {
	if v == nil {
		return BindParam{Kind: "null", Value: nil}, "NULL", nil
	}

	kind := normalizeColKind(colKind)
	switch kind {
	case "bool", "boolean":
		b, err := parseBoolValue(colName, v)
		if err != nil {
			return BindParam{}, "", err
		}
		return BindParam{Kind: "bool", Value: b}, formatBoolPreviewLiteral(family, b), nil

	case "int", "integer", "bigint", "smallint", "tinyint":
		n, err := parseInt64Value(colName, v)
		if err != nil {
			return BindParam{}, "", err
		}
		return BindParam{Kind: "int", Value: n}, strconv.FormatInt(n, 10), nil

	case "float", "decimal", "numeric", "double", "real":
		s, err := parseDecimalStringValue(colName, v)
		if err != nil {
			return BindParam{}, "", err
		}
		return BindParam{Kind: "decimal", Value: s}, s, nil

	case "date", "time", "timestamp", "timestamp_tz":
		bindKind := kind
		if bindKind == "timestamp_tz" {
			bindKind = "timestamp"
		}
		s, ok := v.(string)
		if !ok {
			s = fmt.Sprint(v)
		}
		return BindParam{Kind: bindKind, Value: s}, QuoteStringLiteral(family, s), nil

	case "binary":
		if mVal, ok := v.(map[string]any); ok {
			if b64, ok := mVal["$bin"].(string); ok {
				raw, err := base64.StdEncoding.DecodeString(b64)
				if err == nil {
					return BindParam{Kind: "binary", Value: b64}, FormatBinaryLiteral(family, raw), nil
				}
				return BindParam{Kind: "binary", Value: b64}, QuoteStringLiteral(family, b64), nil
			}
		}
		if s, ok := v.(string); ok {
			if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
				return BindParam{Kind: "binary", Value: s}, FormatBinaryLiteral(family, raw), nil
			}
			return BindParam{Kind: "binary", Value: s}, QuoteStringLiteral(family, s), nil
		}
	}

	// Untyped or text/json/uuid fallback preserves existing behavior.
	switch x := v.(type) {
	case bool:
		return BindParam{Kind: "bool", Value: x}, formatBoolPreviewLiteral(family, x), nil
	case int:
		return BindParam{Kind: "int", Value: int64(x)}, strconv.Itoa(x), nil
	case int64:
		return BindParam{Kind: "int", Value: x}, strconv.FormatInt(x, 10), nil
	case float64:
		if float64(int64(x)) == x {
			return BindParam{Kind: "int", Value: int64(x)}, strconv.FormatInt(int64(x), 10), nil
		}
		s := strconv.FormatFloat(x, 'f', -1, 64)
		return BindParam{Kind: "float", Value: s}, s, nil
	case json.Number:
		s := x.String()
		if _, err := strconv.ParseInt(s, 10, 64); err == nil {
			return BindParam{Kind: "int", Value: s}, s, nil
		}
		return BindParam{Kind: "decimal", Value: s}, s, nil
	case map[string]any:
		if b64, ok := x["$bin"].(string); ok {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err == nil {
				return BindParam{Kind: "binary", Value: b64}, FormatBinaryLiteral(family, raw), nil
			}
			return BindParam{Kind: "binary", Value: b64}, QuoteStringLiteral(family, b64), nil
		}
		raw, _ := json.Marshal(x)
		return BindParam{Kind: "text", Value: string(raw)}, QuoteStringLiteral(family, string(raw)), nil
	case string:
		return BindParam{Kind: "text", Value: x}, QuoteStringLiteral(family, x), nil
	default:
		s := fmt.Sprint(x)
		return BindParam{Kind: "text", Value: s}, QuoteStringLiteral(family, s), nil
	}
}
