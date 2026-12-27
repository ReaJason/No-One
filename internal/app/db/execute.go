package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

func (s *Service) ExecuteDatabase(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.ExecuteRequest) (*dbmanager.QueryResult, error) {
	return s.executeDatabaseInternal(ctx, actor, siteID, connID, req, nil)
}

func (s *Service) MCPExecuteDatabase(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.ExecuteRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	return s.executeDatabaseInternal(ctx, actor, siteID, connID, req, allowedRoots)
}

func (s *Service) validateReadOnlyExecuteStatements(ctx context.Context, actor hostdeps.Actor, siteID, connID, family string, req dbmanager.ExecuteRequest) error {
	stmts := req.Statements
	if len(stmts) == 0 && strings.TrimSpace(req.SQL) != "" {
		parsed, splitErr := dbmanager.SplitStatements(family, req.SQL)
		if splitErr != nil {
			s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", s.h.ErrorCodeOf(splitErr), &store.ActivityDetails{
				Summary:  "Read-only database execute statement split failed",
				Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
				Result:   s.dbErrorResultDetails(splitErr),
				HighRisk: true,
			})
			return splitErr
		}
		for _, p := range parsed {
			stmts = append(stmts, p.Text)
		}
	}
	for idx, st := range stmts {
		roClass := dbmanager.ClassifyReadOnly(family, st)
		if !roClass.Allowed {
			roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, fmt.Sprintf("read-only connection rejected statement %d: %s", idx+1, roClass.Reason))
			s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
				Summary:  "Read-only SQL classifier rejected execute statement",
				Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
				Result:   s.dbErrorResultDetails(roErr),
				HighRisk: true,
			})
			return roErr
		}
	}
	return nil
}

func (s *Service) executeDatabaseInternal(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.ExecuteRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	site, err := s.h.Store().GetSite(ctx, siteID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute failed",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	conn, err := s.h.DBManager().GetConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute failed",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	if err := s.checkSiteDBConnectionAllowedRoots(siteID, site.Runtime, conn, allowedRoots); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database connection path outside allowed_roots",
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	family := s.h.DBManager().ResolveConnectionFamily(conn, req.SessionID)
	if len(allowedRoots) > 0 && (strings.TrimSpace(req.SQL) != "" || len(req.Statements) > 0) {
		if err := dbmanager.CheckSQLFileAccessAllowedRoots(family, req.SQL, req.Statements, allowedRoots); err != nil {
			s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
				Summary:  "Database execute file target outside allowed_roots",
				Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
				Result:   s.dbErrorResultDetails(err),
				HighRisk: true,
			})
			return nil, err
		}
	}
	if conn.ReadOnly {
		if err := s.validateReadOnlyExecuteStatements(ctx, actor, siteID, connID, family, req); err != nil {
			return nil, err
		}
	}
	timeout := max(s.h.FileTimeout(), time.Duration(req.TimeoutMS)*time.Millisecond+5*time.Second)
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, timeout)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute failed",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()
	if len(allowedRoots) > 0 {
		siteCtx.AllowedRoots = append([]string(nil), allowedRoots...)
	}

	res, err := s.h.DBManager().Execute(ctx, siteCtx, conn, req)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database execute returned error",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.exec", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Executed database statements",
		Params:   map[string]any{"connection_id": connID, "sql": req.SQL, "atomic": req.Atomic},
		Result:   map[string]any{"affected_rows": res.AffectedRows, "row_count": res.RowCount, "elapsed_ms": res.ElapsedMS},
		HighRisk: true,
	})
	return res, nil
}

func (s *Service) FetchDatabaseCursor(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.FetchRequest) (*dbmanager.QueryResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.h.DBManager().FetchCursor(ctx, siteCtx, conn, req)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cursor fetch returned error",
			Params:  map[string]any{"connection_id": connID, "cursor_id": req.CursorID},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.fetch", siteID, connID, "allow", "ok", &store.ActivityDetails{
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
		return s.h.DBManager().CloseCursor(ctx, siteCtx, conn, sessionID, cursorID)
	}
	return nil
}

func (s *Service) CancelDatabaseQuery(ctx context.Context, actor hostdeps.Actor, siteID, connID, sessionID string) (bool, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return false, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, 10*time.Second)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return false, err
	}
	defer cleanup()

	ok, err := s.h.DBManager().CancelQuery(ctx, siteCtx, conn, sessionID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database cancel returned error",
			Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
			Result:  s.dbErrorResultDetails(err),
		})
		return false, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.cancel", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Cancelled database query",
		Params:  map[string]any{"connection_id": connID, "session_id": sessionID},
	})
	return ok, nil
}

func (s *Service) MutateDatabaseRows(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.MutateRequest) (*dbmanager.MutateResult, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation failed",
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	if req.PreviewSQL {
		site, sErr := s.h.Store().GetSite(ctx, siteID)
		if sErr != nil {
			return nil, sErr
		}
		res, mErr := s.h.DBManager().MutateRows(ctx, &dbmanager.SiteContext{SiteID: site.ID, Runtime: site.Runtime}, conn, req)
		s.h.LogActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", s.h.ErrorCodeOf(mErr), &store.ActivityDetails{
			Summary: "Previewed structured row mutation SQL",
			Params:  map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations), "preview_sql": true},
		})
		return res, mErr
	}
	if conn.ReadOnly {
		roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "read-only connection does not permit row mutations")
		s.h.LogActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
			Summary:  "Read-only connection rejected structured row mutation",
			Params:   map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations)},
			Result:   s.dbErrorResultDetails(roErr),
			HighRisk: true,
		})
		return nil, roErr
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation failed",
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.h.DBManager().MutateRows(ctx, siteCtx, conn, req)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database row mutation returned error",
			Params:   map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations)},
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return res, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.mutate", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Committed structured row mutations",
		Params:   map[string]any{"connection_id": connID, "table": req.Table, "op_count": len(req.Operations)},
		Result:   map[string]any{"affected_rows": res.AffectedRows, "applied": res.Applied},
		HighRisk: true,
	})
	return res, nil
}

func (s *Service) DatabaseTransaction(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.TransactionRequest) (*dbmanager.SessionState, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction failed",
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction failed",
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	defer cleanup()

	st, err := s.h.DBManager().Transaction(ctx, siteCtx, conn, req)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database transaction returned error",
			Params:   map[string]any{"connection_id": connID, "session_id": req.SessionID, "op": req.Op},
			Result:   s.dbErrorResultDetails(err),
			HighRisk: true,
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.transaction", siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  "Executed database transaction control",
		Params:   map[string]any{"connection_id": connID, "session_id": req.SessionID, "op": req.Op},
		Result:   map[string]any{"transaction": st.Transaction},
		HighRisk: true,
	})
	return st, nil
}
