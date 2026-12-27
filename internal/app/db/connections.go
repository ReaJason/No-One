package db

import (
	"context"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

func (s *Service) ListDatabaseConnections(ctx context.Context, siteID string) ([]dbmanager.Connection, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.h.DBManager().ListConnections(ctx, siteID)
}

func (s *Service) MCPListDatabaseConnections(ctx context.Context, actor hostdeps.Actor, siteID string) ([]dbmanager.Connection, error) {
	conns, err := s.ListDatabaseConnections(ctx, siteID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.connections.list", siteID, "", "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to list database connections",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.connections.list", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Listed database connections",
		Result:  map[string]any{"count": len(conns)},
	})
	return conns, nil
}

func (s *Service) GetDatabaseConnection(ctx context.Context, siteID, connID string) (*dbmanager.Connection, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.h.DBManager().GetConnection(ctx, siteID, connID)
}

func (s *Service) CreateDatabaseConnection(ctx context.Context, actor hostdeps.Actor, siteID string, cfg dbmanager.ConnectionConfig) (*dbmanager.Connection, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.connection.create", siteID, cfg.Name, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	conn, err := s.h.DBManager().CreateConnection(ctx, siteID, cfg)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.connection.create", siteID, cfg.Name, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to create database connection",
			Params:  map[string]any{"name": cfg.Name, "engine": cfg.Engine},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.connection.create", siteID, conn.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Created database connection",
		Params:  map[string]any{"connection_id": conn.ID, "name": conn.Name, "engine": conn.Engine},
	})
	return conn, nil
}

func (s *Service) UpdateDatabaseConnection(ctx context.Context, actor hostdeps.Actor, siteID, connID string, cfg dbmanager.ConnectionConfig) (*dbmanager.Connection, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.connection.update", siteID, connID, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	conn, dropped, err := s.h.DBManager().UpdateConnectionWithDropped(ctx, siteID, connID, cfg)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.connection.update", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to update database connection",
			Params:  map[string]any{"connection_id": connID, "name": cfg.Name, "engine": cfg.Engine},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
	s.h.LogActivityWithDetails(ctx, actor, "database.connection.update", siteID, conn.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Updated database connection",
		Params:  map[string]any{"connection_id": conn.ID, "name": conn.Name, "engine": conn.Engine},
	})
	return conn, nil
}

func (s *Service) DeleteDatabaseConnection(ctx context.Context, actor hostdeps.Actor, siteID, connID string) error {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.connection.delete", siteID, connID, "deny", s.h.ErrorCodeOf(err))
		return err
	}
	dropped := s.h.DBManager().CloseConnectionSessions(siteID, connID)
	s.bestEffortCloseRemoteDBSessions(ctx, siteID, dropped)
	if err := s.h.DBManager().DeleteConnection(ctx, siteID, connID); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.connection.delete", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Failed to delete database connection",
			Result:  s.dbErrorResultDetails(err),
		})
		return err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.connection.delete", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted database connection",
		Params:  map[string]any{"connection_id": connID},
	})
	return nil
}

func (s *Service) TestDatabaseConnection(ctx context.Context, actor hostdeps.Actor, siteID, connID string) (*dbmanager.SessionResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.test", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, max(s.h.FileTimeout(), time.Duration(conn.ConnectTimeoutMS)*time.Millisecond+5*time.Second))
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.test", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.h.DBManager().TestConnection(ctx, siteCtx, conn)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.test", siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection test returned error",
			Params:  map[string]any{"connection_id": connID, "engine": conn.Engine},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.test", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Database connection test succeeded",
		Params:  map[string]any{"connection_id": connID, "engine": conn.Engine},
		Result:  map[string]any{"mode": res.Mode, "latency_ms": res.LatencyMS, "flavor": res.Flavor},
	})
	return res, nil
}

func (s *Service) OpenDatabaseSession(ctx context.Context, actor hostdeps.Actor, siteID, connID string, readOnly bool, opts ...dbmanager.OpenSessionOptions) (*dbmanager.SessionResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.open", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database open failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, max(s.h.FileTimeout(), time.Duration(conn.ConnectTimeoutMS)*time.Millisecond+5*time.Second))
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.open", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database open failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.h.DBManager().OpenSession(ctx, siteCtx, conn, readOnly, opts...)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.open", siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database session open returned error",
			Params:  map[string]any{"connection_id": connID, "engine": conn.Engine, "read_only": readOnly},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.open", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Opened database session",
		Params:  map[string]any{"connection_id": connID, "engine": conn.Engine, "read_only": readOnly},
		Result:  map[string]any{"mode": res.Mode, "session_id": res.SessionID, "flavor": res.Flavor},
	})
	return res, nil
}

func (s *Service) CloseDatabaseSession(ctx context.Context, actor hostdeps.Actor, siteID, connID, sessionID string) error {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.close", siteID, connID, "deny", s.h.ErrorCodeOf(err))
		return err
	}
	if strings.TrimSpace(sessionID) != "" {
		siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, 5*time.Second)
		if err != nil {
			s.h.DBManager().DropLocalSession(siteID, connID, sessionID)
			s.h.LogActivityWithDetails(ctx, actor, "database.close", siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
				Summary: "Failed to close remote database session; dropped local state",
				Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
				Result:  s.dbErrorResultDetails(err),
			})
			return err
		}
		defer cleanup()
		if closeErr := s.h.DBManager().CloseSessionForConnection(ctx, siteCtx, siteID, connID, sessionID); closeErr != nil {
			s.h.LogActivityWithDetails(ctx, actor, "database.close", siteID, connID, "allow", s.h.ErrorCodeOf(closeErr), &store.ActivityDetails{
				Summary: "Close remote database session returned error",
				Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
				Result:  s.dbErrorResultDetails(closeErr),
			})
			return closeErr
		}
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.close", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Closed database session",
		Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
	})
	return nil
}

func (s *Service) ListDatabaseEngines(runtime string) []dbmanager.EngineSpec {
	return dbmanager.AllEnginesForRuntime(runtime)
}

func (s *Service) ListSiteDatabaseEngines(ctx context.Context, siteID string) ([]dbmanager.EngineSpec, error) {
	site, err := s.h.Store().GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	return dbmanager.AllEnginesForRuntime(site.Runtime), nil
}
