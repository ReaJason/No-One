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

const (
	defaultSessionExecWaitTimeout = 5 * time.Second
	defaultCatalogLimit           = 500
)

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
	TxReadOnly     bool
	Ephemeral      bool
	Database       string
	Schema         string
	Flavor         string
	Server         *ServerInfo
	Capabilities   Capabilities
	ActiveBusy     bool
	Cursors        map[string]time.Time
	CreatedAt      time.Time
	LastUsedAt     time.Time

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
			Database:       effectiveDB,
			Schema:         effectiveSchema,
			Flavor:         res.Flavor,
			Server:         res.Server,
			Capabilities:   res.Capabilities,
			Cursors:        make(map[string]time.Time),
			CreatedAt:      time.Now(),
			LastUsedAt:     time.Now(),
			execSem:        make(chan struct{}, 1),
			closedCh:       make(chan struct{}),
		}
		m.sessions[localID] = sess
		res.SessionID = localID
		res.Session = &SessionState{
			SessionID:   localID,
			Mode:        "stateful",
			Transaction: "none",
			ReadOnly:    cfg.ReadOnly,
			Database:    effectiveDB,
			Schema:      effectiveSchema,
		}
	} else {
		res.SessionID = ""
		res.Session = &SessionState{
			Mode:        "stateless",
			Transaction: "none",
			ReadOnly:    cfg.ReadOnly,
			Database:    effectiveDB,
			Schema:      effectiveSchema,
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

	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	if err := validateSessionDatabaseContext(sess, conn.Engine, req.Database); err != nil {
		return nil, err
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

	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	if err := validateSessionDatabaseContext(sess, conn.Engine, req.Database); err != nil {
		return nil, err
	}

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
		m.recordQueryHistory(siteCtx.SiteID, conn, rawSQLForHist, "exec", nil, err, elapsed)
		return nil, err
	}

	qr := decoded.Result
	if qr.ElapsedMS == 0 {
		qr.ElapsedMS = elapsed
	}
	if sess != nil {
		qr.SessionID = sess.SessionID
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
	if op == "begin" && sess.Transaction == "active" {
		return nil, NewError(CodeTransactionStateError, "a transaction is already active on this session")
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
	family := FamilyForEngine(engine)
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

	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	if err := validateSessionDatabaseContext(sess, conn.Engine, req.Database); err != nil {
		return nil, err
	}

	// Stateful session: run parameterized statements inside a transaction (or savepoint when already in an active tx).
	if sess != nil && sess.Mode == "stateful" {
		family := FamilyForEngine(conn.Engine)
		startedTx := false
		usedSavepoint := false
		const spName = "noone_mutate_batch"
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
		bounds := make([]AffBounds, len(plan))
		for i, pm := range plan {
			bounds[i] = AffBounds{MinAff: pm.MinAff, MaxAff: pm.MaxAff}
		}
		decoded, _, err = m.invokePlugin(ctx, siteCtx, ActionParams{
			Action:          "exec",
			ConnSpec:        spec,
			Statements:      previewSQLs,
			StatementBounds: bounds,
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

	family := FamilyForEngine(conn.Engine)
	flavor := conn.Engine
	var epID [envelope.EndpointIDSize]byte
	var bootID string
	if sess := m.getSession(req.SessionID); sess != nil {
		if sess.Flavor != "" {
			flavor = sess.Flavor
		}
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
	isGenericOrEmbedded := conn.Engine == EngineGeneric || flavor == "h2" || flavor == "hsqldb" || flavor == "derby"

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

	queries, err := CatalogQueries(family, flavor, action, req.Database, req.Schema, req.Table, req.NamePattern, effectiveLimit)
	if err != nil {
		return nil, err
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
	)
	for _, sqlText := range queries {
		qr, lastErr = m.Query(ctx, siteCtx, conn, QueryRequest{
			SessionID:   req.SessionID,
			Database:    req.Database,
			Schema:      req.Schema,
			SQL:         sqlText,
			MaxRows:     effectiveLimit,
			TimeoutMS:   conn.QueryTimeoutMS,
			ReadOnly:    true,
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

	// Fallback to native driver metadata on Java & .NET for eligible catalog SQL errors,
	// and for generic/embedded JDBC databases (H2, HSQLDB, Derby) when SQL queries fail or return empty.
	// For action=="ddl", degrade smoothly to AssembleTableDDL instead of failing when viewdef errors on a table.
	source := "sql"
	canMetaFallback := siteCtx.Runtime == "java" || siteCtx.Runtime == "dotnet"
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
	case "constraints":
		fbOp = "foreign_keys"
	}
	switch fbOp {
	case "databases", "schemas", "tables", "columns", "indexes", "foreign_keys":
	default:
		return nil, NewError(CodeCapabilityUnsupported, "meta_fallback unsupported for "+action)
	}
	sess, err := m.acquireSessionExec(ctx, siteCtx.SiteID, conn, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer m.releaseSessionExec(sess)

	catFilter := map[string]any{}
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
		s := strconv.FormatFloat(x, 'f', -1, 64)
		return BindParam{Kind: "float", Value: s}, s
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
