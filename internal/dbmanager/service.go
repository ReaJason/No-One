package dbmanager

import (
	"context"
	"errors"
	"fmt"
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

func normalizeBackends(backends []BackendInfo) {
	for i := range backends {
		if backends[i].Name == "" && backends[i].Backend != "" {
			backends[i].Name = backends[i].Backend
		} else if backends[i].Backend == "" && backends[i].Name != "" {
			backends[i].Backend = backends[i].Name
		}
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
