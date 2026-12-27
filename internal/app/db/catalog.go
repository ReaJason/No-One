package db

import (
	"context"

	"noone/internal/app/hostdeps"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

func (s *Service) LoadDatabaseCatalog(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.CatalogRequest) (*dbmanager.CatalogResult, error) {
	return s.loadDatabaseCatalogInternal(ctx, actor, siteID, connID, req, nil, "database.catalog")
}

func (s *Service) MCPInspectDatabase(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.CatalogRequest, allowedRoots []string) (*dbmanager.CatalogResult, error) {
	return s.loadDatabaseCatalogInternal(ctx, actor, siteID, connID, req, allowedRoots, "database.inspect")
}

func (s *Service) loadDatabaseCatalogInternal(ctx context.Context, actor hostdeps.Actor, siteID, connID string, req dbmanager.CatalogRequest, allowedRoots []string, auditAction string) (*dbmanager.CatalogResult, error) {
	site, err := s.h.Store().GetSite(ctx, siteID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	conn, err := s.h.DBManager().GetConnection(ctx, siteID, connID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	if err := s.checkSiteDBConnectionAllowedRoots(siteID, site.Runtime, conn, allowedRoots); err != nil {
		s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database connection path outside allowed_roots",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()
	if len(allowedRoots) > 0 {
		siteCtx.AllowedRoots = append([]string(nil), allowedRoots...)
	}

	res, err := s.h.DBManager().LoadCatalog(ctx, siteCtx, conn, req)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database catalog load returned error",
			Params:  map[string]any{"connection_id": connID, "action": req.Action, "schema": req.Schema, "table": req.Table},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, auditAction, siteID, connID, "allow", "ok", &store.ActivityDetails{
		Summary: "Loaded database catalog",
		Params:  map[string]any{"connection_id": connID, "action": req.Action, "schema": req.Schema, "table": req.Table},
		Result:  map[string]any{"source": res.Source, "cached": res.Cached},
	})
	return res, nil
}
