package db

import (
	"context"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

func (s *Service) InspectDatabaseDrivers(ctx context.Context, actor hostdeps.Actor, siteID, engine string, libs []string) (*dbmanager.InspectionResult, error) {
	siteCtx, cleanup, err := s.buildDBSiteContext(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database driver inspection failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	res, err := s.h.DBManager().InspectDrivers(ctx, siteCtx, engine, libs)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database driver inspection returned error",
			Params:  map[string]any{"engine": engine, "libs": libs},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.drivers.inspect", siteID, engine, "allow", "ok", &store.ActivityDetails{
		Summary: "Inspected target database drivers",
		Params:  map[string]any{"engine": engine, "libs": libs},
	})
	return res, nil
}

func (s *Service) InspectSiteDatabases(ctx context.Context, actor hostdeps.Actor, siteID string, req dbmanager.SiteInspectionRequest) (*dbmanager.SiteInspectionResult, error) {
	return s.inspectSiteDatabasesInternal(ctx, actor, siteID, req, nil)
}

func (s *Service) MCPInspectSiteDatabases(ctx context.Context, actor hostdeps.Actor, siteID string, allowedRoots []string) (*dbmanager.SiteInspectionResult, error) {
	req := dbmanager.SiteInspectionRequest{}
	if len(allowedRoots) > 0 {
		req.Roots = append([]string(nil), allowedRoots...)
	}
	return s.inspectSiteDatabasesInternal(ctx, actor, siteID, req, allowedRoots)
}

func (s *Service) inspectSiteDatabasesInternal(
	ctx context.Context,
	actor hostdeps.Actor,
	siteID string,
	req dbmanager.SiteInspectionRequest,
	allowedRoots []string,
) (*dbmanager.SiteInspectionResult, error) {
	if len(allowedRoots) > 0 {
		req.Roots = append([]string(nil), allowedRoots...)
	}
	siteCtx, cleanup, err := s.buildDBInspectorSiteContext(ctx, siteID, max(s.h.FileTimeout(), 30*time.Second))
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.site_inspect", siteID, "", "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Site database discovery failed",
			Params:  map[string]any{"roots": req.Roots, "max_files": req.MaxFiles},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	defer cleanup()

	existingConns, err := s.h.DBManager().ListConnections(ctx, siteID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.site_inspect", siteID, "", "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Site database discovery failed while loading existing connections",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}

	res, err := s.h.DBManager().InspectSite(ctx, siteCtx, req, existingConns)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.site_inspect", siteID, "", "allow", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Site database discovery returned error",
			Params:  map[string]any{"roots": req.Roots, "max_files": req.MaxFiles},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	if len(allowedRoots) > 0 {
		FilterSiteInspectionByAllowedRoots(siteCtx.Runtime, res, allowedRoots)
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.site_inspect", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Discovered site database configurations and drivers",
		Params:  map[string]any{"roots": req.Roots, "max_files": req.MaxFiles},
		Result: map[string]any{
			"candidates": len(res.Candidates),
			"drivers":    len(res.AvailableDrivers),
			"elapsed_ms": res.ElapsedMS,
		},
	})
	return res, nil
}
