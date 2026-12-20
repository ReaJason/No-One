package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

type SavedQueryInput struct {
	ConnectionID string `json:"connection_id,omitempty"`
	Name         string `json:"name"`
	SQLText      string `json:"sql_text"`
}

type DatabaseExportArtifact struct {
	Path        string
	FileName    string
	SizeBytes   int64
	ContentType string
}

func dbErrorResultDetails(err error) map[string]any {
	if err == nil {
		return nil
	}
	out := map[string]any{
		"error_code":    errorCodeOf(err),
		"error_message": err.Error(),
	}
	if dbErr, ok := errors.AsType[*dbmanager.Error](err); ok {
		out["error_message"] = dbErr.Message
		if dbErr.SQLState != "" {
			out["sql_state"] = dbErr.SQLState
		}
		if dbErr.VendorCode != "" {
			out["vendor_code"] = dbErr.VendorCode
		}
		if dbErr.FailedIndex != nil {
			out["failed_index"] = *dbErr.FailedIndex
		}
	}
	return out
}

func (s *Service) cleanupSiteDatabase(ctx context.Context, siteID string, removeArtifacts bool) {
	if s.dbMgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dropped := s.dbMgr.CleanupSite(siteID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
	if removeArtifacts {
		_ = os.RemoveAll(filepath.Join(s.workspaceDir, "exports", "database", siteID))
	}
}

// CloseSiteDatabaseSessions closes all active database sessions for a site (e.g. when a site desktop window closes).
func (s *Service) CloseSiteDatabaseSessions(ctx context.Context, siteID string) {
	if s.dbMgr == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	dropped := s.dbMgr.CleanupSite(siteID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
}

func (s *Service) bestEffortCloseRemoteDBSessions(ctx context.Context, siteID string, dropped []dbmanager.ActiveSession) {
	if len(dropped) == 0 {
		return
	}
	hasRemote := false
	for _, d := range dropped {
		if d.Mode == "stateful" && d.RemoteSID != "" {
			hasRemote = true
			break
		}
	}
	if !hasRemote {
		return
	}
	closeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	call, err := s.newRemotePluginClient(closeCtx, siteID, 3*time.Second)
	if err != nil {
		return
	}
	defer call.cancel()
	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(call.ctx, call.site, call.keys, call.sess, dbmanager.PluginID)
	if err != nil {
		return
	}
	forceUnary := !isNativeWebSocketSite(call.site.Endpoint, call.site.Capabilities)
	for _, d := range dropped {
		if d.Mode != "stateful" || d.RemoteSID == "" {
			continue
		}
		_, _ = call.sess.InvokePlugin(call.ctx, session.PluginExecRequest{
			PluginID:   dbmanager.PluginID,
			PluginVer:  pluginVer,
			Payload:    payload,
			Entry:      entry,
			Args:       dbmanager.BuildPluginArgs(dbmanager.ActionParams{Action: "close", SID: d.RemoteSID, TimeoutMS: 3000}),
			TimeoutMS:  3000,
			ForceUnary: forceUnary,
		})
	}
}

func (s *Service) buildDBSiteContext(ctx context.Context, siteID string, timeout time.Duration) (*dbmanager.SiteContext, func(), error) {
	if timeout <= 0 {
		timeout = s.fileTimeout
	}
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		return nil, func() {}, err
	}
	payload, entry, pluginVer, variantID, err := s.resolveBuiltinPluginArtifact(call.ctx, call.site, call.keys, call.sess, dbmanager.PluginID)
	if err != nil {
		call.cancel()
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			return nil, func() {}, dbmanager.NewError(dbmanager.CodeEngineUnsupported, fmt.Sprintf("db.manager plugin is not available for runtime %q", call.site.Runtime))
		}
		return nil, func() {}, err
	}

	activeTr := s.ActiveTransportForSite(call.site.ID)
	streamUpgraded := activeTr != "" && activeTr != string(handshake.TransportUnaryHTTP)
	nativeWS := isNativeWebSocketSite(call.site.Endpoint, call.site.Capabilities)
	tp := call.site.TrafficProfile

	siteCtx := &dbmanager.SiteContext{
		SiteID:          call.site.ID,
		Runtime:         call.site.Runtime,
		VariantID:       variantID,
		PluginVer:       pluginVer,
		NativeWebSocket: nativeWS,
		StreamUpgraded:  streamUpgraded,
		TrafficProfile:  tp,
		Invoke: func(invCtx context.Context, args map[string]any, opts dbmanager.InvokeOptions) (*dbmanager.InvokeResponse, error) {
			resp, invErr := call.sess.InvokePlugin(invCtx, session.PluginExecRequest{
				PluginID:   dbmanager.PluginID,
				PluginVer:  pluginVer,
				Payload:    payload,
				Entry:      entry,
				Args:       args,
				TimeoutMS:  opts.TimeoutMS,
				ForceUnary: opts.ForceUnary,
			})
			if invErr != nil {
				return nil, invErr
			}
			if !resp.OK {
				code := strings.TrimSpace(resp.ErrorCode)
				if code == "" {
					code = dbmanager.CodeExecFailed
				}
				return nil, dbmanager.ClassifyError(code, resp.ErrorMessage, "", "")
			}
			return &dbmanager.InvokeResponse{
				Data:           resp.Data,
				EndpointID:     resp.EndpointID,
				BootInstanceID: resp.BootInstanceID,
				DurationMS:     resp.DurationMS,
			}, nil
		},
	}
	return siteCtx, call.cancel, nil
}

// buildPersistentDBSiteContext builds a SiteContext that acquires a fresh per-call session on each invocation,
// suitable for long-running background export goroutines whose lifetime exceeds the HTTP request.
func (s *Service) buildPersistentDBSiteContext(ctx context.Context, siteID string) (*dbmanager.SiteContext, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if site.ArchivedAt != nil {
		return nil, ErrSiteArchived
	}
	activeTr := s.ActiveTransportForSite(site.ID)
	streamUpgraded := activeTr != "" && activeTr != string(handshake.TransportUnaryHTTP)
	nativeWS := isNativeWebSocketSite(site.Endpoint, site.Capabilities)
	return &dbmanager.SiteContext{
		SiteID:          site.ID,
		Runtime:         site.Runtime,
		PluginVer:       dbmanager.PluginVer,
		NativeWebSocket: nativeWS,
		StreamUpgraded:  streamUpgraded,
		TrafficProfile:  site.TrafficProfile,
		Invoke: func(invCtx context.Context, args map[string]any, opts dbmanager.InvokeOptions) (*dbmanager.InvokeResponse, error) {
			t := max(s.fileTimeout, time.Duration(opts.TimeoutMS)*time.Millisecond+5*time.Second)
			sc, cleanup, err := s.buildDBSiteContext(invCtx, siteID, t)
			if err != nil {
				return nil, err
			}
			defer cleanup()
			return sc.Invoke(invCtx, args, opts)
		},
	}, nil
}

// checkDBConnectionAllowedRoots enforces MCP allowed_roots against SQLite database path and target driver/CLI paths.
func checkDBConnectionAllowedRoots(conn *dbmanager.Connection, allowedRoots []string) error {
	if len(allowedRoots) == 0 || conn == nil {
		return nil
	}
	checkPath := func(p, label string) error {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || strings.EqualFold(trimmed, ":memory:") {
			return nil
		}
		if err := fsmanager.CheckAllowedRoots(trimmed, allowedRoots); err != nil {
			return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s %q is outside site allowed_roots", label, trimmed))
		}
		return nil
	}
	if conn.Engine == dbmanager.EngineSQLite {
		target := conn.Path
		if target == "" {
			target = conn.Database
		}
		if err := checkPath(target, "sqlite path"); err != nil {
			return err
		}
	}
	if conn.Java != nil {
		for _, lib := range conn.Java.DriverLibs {
			if err := checkPath(lib, "java driver_lib"); err != nil {
				return err
			}
		}
	}
	if conn.DotNet != nil {
		for _, lib := range conn.DotNet.ProviderPaths {
			if err := checkPath(lib, "dotnet provider_path"); err != nil {
				return err
			}
		}
	}
	if conn.NodeJS != nil && strings.TrimSpace(conn.NodeJS.CLIPath) != "" {
		if err := checkPath(conn.NodeJS.CLIPath, "nodejs cli_path"); err != nil {
			return err
		}
	}
	return nil
}

// ==================== Connection CRUD ====================

func (s *Service) ListDatabaseConnections(ctx context.Context, siteID string) ([]dbmanager.Connection, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.ListConnections(ctx, siteID)
}

func (s *Service) MCPListDatabaseConnections(ctx context.Context, actor Actor, siteID string) ([]dbmanager.Connection, error) {
	conns, err := s.ListDatabaseConnections(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.connections.list", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to list database connections",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.connections.list", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Listed database connections",
		Result:  map[string]any{"count": len(conns)},
	})
	return conns, nil
}

func (s *Service) GetDatabaseConnection(ctx context.Context, siteID, connID string) (*dbmanager.Connection, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.GetConnection(ctx, siteID, connID)
}

func (s *Service) CreateDatabaseConnection(ctx context.Context, actor Actor, siteID string, cfg dbmanager.ConnectionConfig) (*dbmanager.Connection, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.connection.create", siteID, cfg.Name, "deny", errorCodeOf(err))
		return nil, err
	}
	conn, err := s.dbMgr.CreateConnection(ctx, siteID, cfg)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.connection.create", siteID, cfg.Name, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to create database connection",
			Params:  map[string]any{"name": cfg.Name, "engine": cfg.Engine},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.connection.create", siteID, conn.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Created database connection",
		Params:  map[string]any{"connection_id": conn.ID, "name": conn.Name, "engine": conn.Engine},
	})
	return conn, nil
}

func (s *Service) UpdateDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string, cfg dbmanager.ConnectionConfig) (*dbmanager.Connection, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.connection.update", siteID, connID, "deny", errorCodeOf(err))
		return nil, err
	}
	conn, err := s.dbMgr.UpdateConnection(ctx, siteID, connID, cfg)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.connection.update", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to update database connection",
			Params:  map[string]any{"connection_id": connID, "name": cfg.Name, "engine": cfg.Engine},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.connection.update", siteID, conn.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Updated database connection",
		Params:  map[string]any{"connection_id": conn.ID, "name": conn.Name, "engine": conn.Engine},
	})
	return conn, nil
}

func (s *Service) DeleteDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.connection.delete", siteID, connID, "deny", errorCodeOf(err))
		return err
	}
	dropped := s.dbMgr.CloseConnectionSessions(siteID, connID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
	if err := s.dbMgr.DeleteConnection(ctx, siteID, connID); err != nil {
		s.logActivityWithDetails(ctx, actor, "database.connection.delete", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to delete database connection",
			Result:  dbErrorResultDetails(err),
		})
		return err
	}
	s.logActivityWithDetails(ctx, actor, "database.connection.delete", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted database connection",
		Params:  map[string]any{"connection_id": connID},
	})
	return nil
}

// ==================== Remote Database Operations ====================

func (s *Service) TestDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string) (*dbmanager.SessionResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.test", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, max(s.fileTimeout, time.Duration(conn.ConnectTimeoutMS)*time.Millisecond+5*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.test", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.TestConnection(ctx, siteCtx, conn)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.test", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test returned error",
			Params:  map[string]any{"connection_id": connID, "engine": conn.Engine},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.test", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Database connection test succeeded",
		Params:  map[string]any{"connection_id": connID, "engine": conn.Engine},
		Result:  map[string]any{"mode": res.Mode, "latency_ms": res.LatencyMS, "flavor": res.Flavor},
	})
	return res, nil
}

func (s *Service) OpenDatabaseSession(ctx context.Context, actor Actor, siteID, connID string, readOnly bool) (*dbmanager.SessionResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.open", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database open failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, max(s.fileTimeout, time.Duration(conn.ConnectTimeoutMS)*time.Millisecond+5*time.Second))
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.open", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database open failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.OpenSession(ctx, siteCtx, conn, readOnly)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.open", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database session open returned error",
			Params:  map[string]any{"connection_id": connID, "engine": conn.Engine, "read_only": readOnly},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.open", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Opened database session",
		Params:  map[string]any{"connection_id": connID, "engine": conn.Engine, "read_only": readOnly},
		Result:  map[string]any{"mode": res.Mode, "session_id": res.SessionID, "flavor": res.Flavor},
	})
	return res, nil
}

func (s *Service) CloseDatabaseSession(ctx context.Context, actor Actor, siteID, connID, sessionID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.close", siteID, connID, "deny", errorCodeOf(err))
		return err
	}
	if strings.TrimSpace(sessionID) != "" {
		if siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, 5*time.Second); err == nil {
			defer cleanup()
			_ = s.dbMgr.CloseSession(ctx, siteCtx, sessionID)
		} else {
			s.dbMgr.CloseConnectionSessions(siteID, connID)
		}
	}
	s.logActivityWithDetails(ctx, actor, "database.close", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Closed database session",
		Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
	})
	return nil
}

func (s *Service) LoadDatabaseCatalog(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.CatalogRequest) (*dbmanager.CatalogResult, error) {
	return s.loadDatabaseCatalogInternal(ctx, actor, siteID, connID, req, nil, "database.catalog")
}

func (s *Service) MCPInspectDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.CatalogRequest, allowedRoots []string) (*dbmanager.CatalogResult, error) {
	return s.loadDatabaseCatalogInternal(ctx, actor, siteID, connID, req, allowedRoots, "database.inspect")
}

func (s *Service) loadDatabaseCatalogInternal(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.CatalogRequest, allowedRoots []string, auditAction string) (*dbmanager.CatalogResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	if err := checkDBConnectionAllowedRoots(conn, allowedRoots); err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection path outside allowed_roots",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.LoadCatalog(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load returned error",
			Params:  map[string]any{"connection_id": connID, "action": req.Action, "schema": req.Schema, "table": req.Table},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Loaded database catalog",
		Params:  map[string]any{"connection_id": connID, "action": req.Action, "schema": req.Schema, "table": req.Table},
		Result:  map[string]any{"source": res.Source, "cached": res.Cached},
	})
	return res, nil
}

func (s *Service) QueryDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.QueryRequest) (*dbmanager.QueryResult, error) {
	return s.queryDatabaseInternal(ctx, actor, siteID, connID, req, nil, false)
}

func (s *Service) MCPQueryDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.QueryRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	req.ReadOnly = true
	return s.queryDatabaseInternal(ctx, actor, siteID, connID, req, allowedRoots, true)
}

func (s *Service) queryDatabaseInternal(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.QueryRequest, allowedRoots []string, enforceReadOnly bool) (*dbmanager.QueryResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query failed",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	if err := checkDBConnectionAllowedRoots(conn, allowedRoots); err != nil {
		s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection path outside allowed_roots",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}

	var roClass dbmanager.ReadOnlyClassification
	if (enforceReadOnly || req.ReadOnly) && strings.TrimSpace(req.SQL) != "" {
		roClass = dbmanager.ClassifyReadOnly(dbmanager.FamilyForEngine(conn.Engine), req.SQL)
		if !roClass.Allowed {
			roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "read-only query rejected: "+roClass.Reason)
			s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
				Summary: "Read-only SQL classifier rejected statement",
				Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
				Result:  dbErrorResultDetails(roErr),
			})
			return nil, roErr
		}
	}

	timeout := max(s.fileTimeout, time.Duration(req.TimeoutMS)*time.Millisecond+5*time.Second)
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query failed",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	// MCP db_query opens a read-only session for stateful runtimes if no session_id is supplied,
	// and enforces the strict no-function-call fallback when capabilities.read_only_session == false.
	if enforceReadOnly && strings.TrimSpace(req.SessionID) == "" && strings.TrimSpace(req.CursorID) == "" {
		if opened, openErr := s.dbMgr.OpenSession(ctx, siteCtx, conn, true); openErr == nil && opened != nil {
			if !opened.Capabilities.ReadOnlySession && roClass.HasFunctionCalls {
				if opened.SessionID != "" {
					_ = s.dbMgr.CloseSession(ctx, siteCtx, opened.SessionID)
				}
				roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "target backend lacks read_only_session enforcement; queries with function calls require db_execute")
				s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
					Summary: "MCP read-only fallback rejected function call",
					Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
					Result:  dbErrorResultDetails(roErr),
				})
				return nil, roErr
			}
			if opened.SessionID != "" {
				req.SessionID = opened.SessionID
			}
		}
	}

	res, err := s.dbMgr.Query(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query returned error",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.query", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Executed database query",
		Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
		Result:  map[string]any{"row_count": res.RowCount, "elapsed_ms": res.ElapsedMS, "has_more": res.HasMore},
	})
	return res, nil
}

func (s *Service) ExecuteDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.ExecuteRequest) (*dbmanager.QueryResult, error) {
	return s.executeDatabaseInternal(ctx, actor, siteID, connID, req, nil)
}

func (s *Service) MCPExecuteDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.ExecuteRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	return s.executeDatabaseInternal(ctx, actor, siteID, connID, req, allowedRoots)
}

func (s *Service) executeDatabaseInternal(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.ExecuteRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute failed",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	if err := checkDBConnectionAllowedRoots(conn, allowedRoots); err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database connection path outside allowed_roots",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	timeout := max(s.fileTimeout, time.Duration(req.TimeoutMS)*time.Millisecond+5*time.Second)
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute failed",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.Execute(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute returned error",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Executed database statements",
		Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
		Result:   map[string]any{"affected_rows": res.AffectedRows, "row_count": res.RowCount, "elapsed_ms": res.ElapsedMS},
		HighRisk: true,
	})
	return res, nil
}

func (s *Service) FetchDatabaseCursor(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.FetchRequest) (*dbmanager.QueryResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.FetchCursor(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch returned error",
			Params:  map[string]any{"connection_id": connID, "cursor_id": req.CursorID},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Fetched database cursor page",
		Params:  map[string]any{"connection_id": connID, "cursor_id": req.CursorID},
		Result:  map[string]any{"row_count": res.RowCount, "has_more": res.HasMore},
	})
	return res, nil
}

func (s *Service) CloseDatabaseCursor(ctx context.Context, siteID, connID, sessionID, cursorID string) error {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		return err
	}
	if siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, 5*time.Second); err == nil {
		defer cleanup()
		return s.dbMgr.CloseCursor(ctx, siteCtx, conn, sessionID, cursorID)
	}
	return nil
}

func (s *Service) CancelDatabaseQuery(ctx context.Context, actor Actor, siteID, connID, sessionID string) (bool, error) {
	if _, err := s.GetDatabaseConnection(ctx, siteID, connID); err != nil {
		s.logActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel failed",
			Result:  dbErrorResultDetails(err),
		})
		return false, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, 10*time.Second)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel failed",
			Result:  dbErrorResultDetails(err),
		})
		return false, err
	}
	defer cleanup()

	ok, err := s.dbMgr.CancelQuery(ctx, siteCtx, sessionID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel returned error",
			Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
			Result:  dbErrorResultDetails(err),
		})
		return false, err
	}
	s.logActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Cancelled database query",
		Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
	})
	return ok, nil
}

func (s *Service) MutateDatabaseRows(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.MutateRequest) (*dbmanager.MutateResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation failed",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	if req.PreviewSQL {
		site, sErr := s.store.GetSite(ctx, siteID)
		if sErr != nil {
			return nil, sErr
		}
		res, mErr := s.dbMgr.MutateRows(ctx, &dbmanager.SiteContext{SiteID: site.ID, Runtime: site.Runtime}, conn, req)
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", errorCodeOf(mErr), &store.ActivityDetails{
			Summary: "Previewed structured row mutation SQL",
			Params:  map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations), "preview_sql": true},
		})
		return res, mErr
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation failed",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.MutateRows(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation returned error",
			Params:   map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations)},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return res, err
	}
	s.logActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Committed structured row mutations",
		Params:   map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations)},
		Result:   map[string]any{"affected_rows": res.AffectedRows, "applied": res.Applied},
		HighRisk: true,
	})
	return res, nil
}

func (s *Service) DatabaseTransaction(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.TransactionRequest) (*dbmanager.SessionState, error) {
	if _, err := s.GetDatabaseConnection(ctx, siteID, connID); err != nil {
		s.logActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction failed",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction failed",
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()

	st, err := s.dbMgr.Transaction(ctx, siteCtx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction returned error",
			Params:   map[string]any{"connection_id": connID, "session_id": req.SessionID, "op": req.Op},
			Result:   dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Executed database transaction control",
		Params:   map[string]any{"connection_id": connID, "session_id": req.SessionID, "op": req.Op},
		Result:   map[string]any{"transaction": st.Transaction},
		HighRisk: true,
	})
	return st, nil
}

func (s *Service) InspectDatabaseDrivers(ctx context.Context, actor Actor, siteID, engine string, libs []string) (*dbmanager.InspectionResult, error) {
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database driver inspection failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.dbMgr.InspectDrivers(ctx, siteCtx, engine, libs)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database driver inspection returned error",
			Params:  map[string]any{"engine": engine, "libs": libs},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "allow", "ok", &store.ActivityDetails{
		Summary: "Inspected target database drivers",
		Params:  map[string]any{"engine": engine, "libs": libs},
	})
	return res, nil
}

// ==================== History & Saved Queries ====================

func (s *Service) ListDatabaseHistory(ctx context.Context, siteID string, filter store.DatabaseQueryHistoryFilter) ([]store.DatabaseQueryHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.ListHistory(ctx, siteID, filter)
}

func (s *Service) DeleteDatabaseHistoryEntry(ctx context.Context, siteID, entryID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return err
	}
	return s.dbMgr.DeleteHistoryEntry(ctx, siteID, entryID)
}

func (s *Service) ClearDatabaseHistory(ctx context.Context, actor Actor, siteID string) (int64, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.history.clear", siteID, "", "deny", errorCodeOf(err))
		return 0, err
	}
	removed, err := s.dbMgr.ClearHistory(ctx, siteID)
	if err != nil {
		s.logActivity(ctx, actor, "database.history.clear", siteID, "", "allow", errorCodeOf(err))
		return 0, err
	}
	s.logActivityWithDetails(ctx, actor, "database.history.clear", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Cleared database query history",
		Result:  map[string]any{"removed_count": removed},
	})
	return removed, nil
}

func (s *Service) ListDatabaseSavedQueries(ctx context.Context, siteID string) ([]store.DatabaseSavedQuery, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListDatabaseSavedQueries(ctx, siteID)
}

func (s *Service) CreateDatabaseSavedQuery(ctx context.Context, actor Actor, siteID string, in SavedQueryInput) (*store.DatabaseSavedQuery, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.saved_query.create", siteID, in.Name, "deny", errorCodeOf(err))
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "saved query name is required")
		s.logActivity(ctx, actor, "database.saved_query.create", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	if len(in.SQLText) > dbmanager.MaxBatchSQLBytes {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "sql_text exceeds size limit")
		s.logActivity(ctx, actor, "database.saved_query.create", siteID, name, "deny", errorCodeOf(err))
		return nil, err
	}
	q, err := s.store.CreateDatabaseSavedQuery(ctx, store.DatabaseSavedQuery{
		ID:           newID("dbsq"),
		SiteID:       siteID,
		ConnectionID: strings.TrimSpace(in.ConnectionID),
		Name:         name,
		SQLText:      in.SQLText,
	})
	if err != nil {
		s.logActivity(ctx, actor, "database.saved_query.create", siteID, name, "deny", errorCodeOf(err))
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.saved_query.create", siteID, q.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Saved database query",
		Params:  map[string]any{"query_id": q.ID, "name": q.Name},
	})
	return q, nil
}

func (s *Service) UpdateDatabaseSavedQuery(ctx context.Context, actor Actor, siteID, queryID string, in SavedQueryInput) (*store.DatabaseSavedQuery, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", errorCodeOf(err))
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "saved query name is required")
		s.logActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", errorCodeOf(err))
		return nil, err
	}
	if len(in.SQLText) > dbmanager.MaxBatchSQLBytes {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "sql_text exceeds size limit")
		s.logActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", errorCodeOf(err))
		return nil, err
	}
	q, err := s.store.UpdateDatabaseSavedQuery(ctx, store.DatabaseSavedQuery{
		ID:           queryID,
		SiteID:       siteID,
		ConnectionID: strings.TrimSpace(in.ConnectionID),
		Name:         name,
		SQLText:      in.SQLText,
	})
	if err != nil {
		s.logActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", errorCodeOf(err))
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.saved_query.update", siteID, q.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Updated saved database query",
		Params:  map[string]any{"query_id": q.ID, "name": q.Name},
	})
	return q, nil
}

func (s *Service) DeleteDatabaseSavedQuery(ctx context.Context, actor Actor, siteID, queryID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.saved_query.delete", siteID, queryID, "deny", errorCodeOf(err))
		return err
	}
	if err := s.store.DeleteDatabaseSavedQuery(ctx, siteID, queryID); err != nil {
		s.logActivity(ctx, actor, "database.saved_query.delete", siteID, queryID, "deny", errorCodeOf(err))
		return err
	}
	s.logActivityWithDetails(ctx, actor, "database.saved_query.delete", siteID, queryID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted saved database query",
		Params:  map[string]any{"query_id": queryID},
	})
	return nil
}

// ==================== Background Exports ====================

func (s *Service) StartDatabaseExport(ctx context.Context, actor Actor, siteID string, req dbmanager.StartExportRequest) (*dbmanager.ExportJob, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, req.ConnectionID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, err := s.buildPersistentDBSiteContext(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	job, err := s.dbMgr.StartExport(ctx, siteCtx, conn, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Params:  map[string]any{"connection_id": req.ConnectionID, "format": req.Format},
			Result:  dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.export.start", siteID, job.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Started database export job",
		Params:  map[string]any{"job_id": job.ID, "connection_id": conn.ID, "format": job.Format},
	})
	return job, nil
}

func (s *Service) ListDatabaseExports(ctx context.Context, siteID string) ([]dbmanager.ExportJob, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.ListExports(ctx, siteID)
}

func (s *Service) GetDatabaseExport(ctx context.Context, siteID, jobID string) (*dbmanager.ExportJob, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.dbMgr.GetExport(ctx, siteID, jobID)
}

func (s *Service) CancelDatabaseExport(ctx context.Context, actor Actor, siteID, jobID string) (*dbmanager.ExportJob, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.export.cancel", siteID, jobID, "deny", errorCodeOf(err))
		return nil, err
	}
	job, err := s.dbMgr.CancelExport(ctx, siteID, jobID)
	if err != nil {
		s.logActivity(ctx, actor, "database.export.cancel", siteID, jobID, "deny", errorCodeOf(err))
		return nil, err
	}
	s.logActivityWithDetails(ctx, actor, "database.export.cancel", siteID, jobID, "allow", "ok", &store.ActivityDetails{
		Summary: "Cancelled database export job",
		Params:  map[string]any{"job_id": jobID},
	})
	return job, nil
}

func (s *Service) DeleteDatabaseExport(ctx context.Context, actor Actor, siteID, jobID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivity(ctx, actor, "database.export.delete", siteID, jobID, "deny", errorCodeOf(err))
		return err
	}
	if err := s.dbMgr.DeleteExport(ctx, siteID, jobID); err != nil {
		s.logActivity(ctx, actor, "database.export.delete", siteID, jobID, "deny", errorCodeOf(err))
		return err
	}
	s.logActivityWithDetails(ctx, actor, "database.export.delete", siteID, jobID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted database export job",
		Params:  map[string]any{"job_id": jobID},
	})
	return nil
}

func (s *Service) GetDatabaseExportArtifact(ctx context.Context, actor Actor, siteID, jobID string, recordAudit bool) (*DatabaseExportArtifact, error) {
	job, err := s.GetDatabaseExport(ctx, siteID, jobID)
	if err != nil {
		if recordAudit {
			s.logActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", errorCodeOf(err))
		}
		return nil, err
	}
	if strings.TrimSpace(job.ArtifactPath) == "" {
		err := store.ErrNotFound
		if recordAudit {
			s.logActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", errorCodeOf(err))
		}
		return nil, err
	}
	st, err := os.Stat(job.ArtifactPath)
	if err != nil {
		if recordAudit {
			s.logActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", errorCodeOf(err))
		}
		return nil, err
	}
	contentType := "application/octet-stream"
	switch job.Format {
	case "csv":
		contentType = "text/csv; charset=utf-8"
	case "json":
		contentType = "application/json; charset=utf-8"
	case "jsonl":
		contentType = "application/x-ndjson; charset=utf-8"
	case "sql", "ddl":
		contentType = "application/sql; charset=utf-8"
	}
	if recordAudit {
		s.logActivityWithDetails(ctx, actor, "database.export.download", siteID, jobID, "allow", "ok", &store.ActivityDetails{
			Summary: "Downloaded database export artifact",
			Params:  map[string]any{"job_id": jobID, "file_name": job.FileName, "size_bytes": st.Size()},
		})
	}
	return &DatabaseExportArtifact{
		Path:        job.ArtifactPath,
		FileName:    job.FileName,
		SizeBytes:   st.Size(),
		ContentType: contentType,
	}, nil
}
