package db

import (
	"context"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

func (s *Service) QueryDatabase(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.QueryRequest) (*dbmanager.QueryResult, error) {
	return s.queryDatabaseInternal(ctx, actor, siteID, connID, req, nil, false)
}

func (s *Service) MCPQueryDatabase(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.QueryRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	req.ReadOnly = true
	return s.queryDatabaseInternal(ctx, actor, siteID, connID, req, allowedRoots, true)
}

func (s *Service) ensureMCPReadOnlySession(
	ctx context.Context,
	actor hostdeps.Actor,
	siteID, connID string,
	siteCtx *dbmanager.SiteContext,
	conn *dbmanager.Connection,
	req *dbmanager.QueryRequest,
	roClass dbmanager.ReadOnlyClassification,
) (autoOpenedSessionID string, err error) {
	if strings.TrimSpace(req.SessionID) == "" && strings.TrimSpace(req.CursorID) == "" {
		opened, openErr := s.h.DBManager().OpenSession(ctx, siteCtx, conn, true, dbmanager.OpenSessionOptions{
			Database: req.Database,
			Schema:   req.Schema,
		})
		if openErr != nil {
			s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "allow", s.h.ErrorCodeOf(openErr), &store.ActivityDetails{
				Summary: "MCP read-only session open failed",
				Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
				Result:  s.dbErrorResultDetails(openErr),
			})
			return "", openErr
		}
		if opened.SessionID != "" {
			autoOpenedSessionID = opened.SessionID
			req.SessionID = opened.SessionID
		}
		if !opened.Capabilities.ReadOnlySession && roClass.HasFunctionCalls {
			roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "target backend lacks read_only_session enforcement; queries with function calls require db_execute")
			s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
				Summary: "MCP read-only fallback rejected function call",
				Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
				Result:  s.dbErrorResultDetails(roErr),
			})
			return autoOpenedSessionID, roErr
		}
		return autoOpenedSessionID, nil
	}
	if strings.TrimSpace(req.SessionID) == "" {
		return "", nil
	}
	sess, inspectErr := s.h.DBManager().InspectSessionForReadOnly(siteID, conn.ID, conn.ConfigHash(), req.SessionID)
	if inspectErr != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", s.h.ErrorCodeOf(inspectErr), &store.ActivityDetails{
			Summary: "MCP read-only session validation failed",
			Params:  map[string]any{"connection_id": connID, "session_id": req.SessionID},
			Result:  s.dbErrorResultDetails(inspectErr),
		})
		return "", inspectErr
	}
	if sess.Mode == "stateful" {
		if !sess.ReadOnly && !sess.TxReadOnly {
			roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "MCP db_query requires a read-only session; omit session_id or open a read-only session")
			s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
				Summary: "MCP db_query rejected non-read-only session",
				Params:  map[string]any{"connection_id": connID, "session_id": req.SessionID},
				Result:  s.dbErrorResultDetails(roErr),
			})
			return "", roErr
		}
		if !sess.Capabilities.ReadOnlySession && roClass.HasFunctionCalls {
			roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "target backend lacks read_only_session enforcement; queries with function calls require db_execute")
			s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
				Summary: "MCP read-only fallback rejected function call on reused session",
				Params:  map[string]any{"connection_id": connID, "session_id": req.SessionID, "sql": req.SQL},
				Result:  s.dbErrorResultDetails(roErr),
			})
			return "", roErr
		}
	}
	return "", nil
}

func (s *Service) queryDatabaseInternal(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.QueryRequest, allowedRoots []string, enforceReadOnly bool) (*dbmanager.QueryResult, error) {
	site, err := s.h.Store().GetSite(ctx, siteID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query failed",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	conn, err := s.h.DBManager().GetConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query failed",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	if err := s.checkSiteDBConnectionAllowedRoots(siteID, site.Runtime, conn, allowedRoots); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection path outside allowed_roots",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	family := s.h.DBManager().ResolveConnectionFamily(conn, req.SessionID)
	if len(allowedRoots) > 0 && strings.TrimSpace(req.SQL) != "" {
		if err := dbmanager.CheckSQLFileAccessAllowedRoots(family, req.SQL, nil, allowedRoots); err != nil {
			s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
				Summary: "Database query file target outside allowed_roots",
				Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
				Result:  s.dbErrorResultDetails(err),
			})
			return nil, err
		}
	}

	var roClass dbmanager.ReadOnlyClassification
	auditAction := "database.query"
	auditHighRisk := false
	if strings.TrimSpace(req.SQL) != "" {
		roClass = dbmanager.ClassifyReadOnly(family, req.SQL)
		if !roClass.Allowed {
			auditAction = "database.exec"
			auditHighRisk = true
		}
	}
	if (enforceReadOnly || req.ReadOnly || conn.ReadOnly) && strings.TrimSpace(req.SQL) != "" {
		if !roClass.Allowed {
			roErr := dbmanager.NewError(dbmanager.CodeReadOnlyViolation, "read-only query rejected: "+roClass.Reason)
			s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", roErr.Code, &store.ActivityDetails{
				Summary:  "Read-only SQL classifier rejected statement",
				Params:   map[string]any{"connection_id": connID, "sql": req.SQL},
				Result:   s.dbErrorResultDetails(roErr),
				HighRisk: auditHighRisk,
			})
			return nil, roErr
		}
	}

	timeout := max(s.h.FileTimeout(), time.Duration(req.TimeoutMS)*time.Millisecond+5*time.Second)
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, timeout)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.query", siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database query failed",
			Params:  map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()
	if len(allowedRoots) > 0 {
		siteCtx.AllowedRoots = append([]string(nil), allowedRoots...)
	}

	var autoOpenedSessionID string
	defer func() {
		if autoOpenedSessionID != "" {
			closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = s.h.DBManager().CloseSession(closeCtx, siteCtx, autoOpenedSessionID)
			cancel()
		}
	}()

	if enforceReadOnly {
		autoOpenedSessionID, err = s.ensureMCPReadOnlySession(ctx, actor, siteID, connID, siteCtx, conn, &req, roClass)
		if err != nil {
			return nil, err
		}
	}

	res, err := s.h.DBManager().Query(ctx, siteCtx, conn, req)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:  "Database query returned error",
			Params:   map[string]any{"connection_id": connID, "sql": req.SQL},
			Result:   s.dbErrorResultDetails(err),
			HighRisk: auditHighRisk,
		})
		return nil, err
	}
	if autoOpenedSessionID != "" {
		if res.CursorID != "" && res.HasMore {
			s.h.DBManager().MarkSessionEphemeral(autoOpenedSessionID)
			autoOpenedSessionID = ""
		} else {
			res.SessionID = ""
		}
	}
	auditSummary := "Executed database query"
	if auditHighRisk {
		auditSummary = "Executed database write statement via query endpoint"
	}
	s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary:  auditSummary,
		Params:   map[string]any{"connection_id": connID, "sql": req.SQL},
		Result:   map[string]any{"row_count": res.RowCount, "affected_rows": res.AffectedRows, "elapsed_ms": res.ElapsedMS, "has_more": res.HasMore},
		HighRisk: auditHighRisk,
	})
	return res, nil
}
