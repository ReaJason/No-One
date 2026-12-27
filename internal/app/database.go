package app

import (
	"context"

	appdb "noone/internal/app/db"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

type SavedQueryInput = appdb.SavedQueryInput

type DatabaseExportArtifact = appdb.DatabaseExportArtifact

func (s *Service) cleanupSiteDatabase(ctx context.Context, siteID string) {
	if s.dbSvc != nil {
		s.dbSvc.CleanupSiteDatabase(ctx, siteID)
	}
}

func (s *Service) cleanupSiteDatabaseLocal(siteID string) {
	if s.dbSvc != nil {
		s.dbSvc.CleanupSiteDatabaseLocal(siteID)
	}
}

func (s *Service) closeRemoteSiteDatabaseSessions(ctx context.Context, siteID string) {
	if s.dbSvc != nil {
		s.dbSvc.CloseRemoteSiteDatabaseSessions(ctx, siteID)
	}
}

func (s *Service) bestEffortCloseRemoteDBSessionsMultiSite(ctx context.Context, dropped []dbmanager.ActiveSession) {
	if s.dbSvc != nil {
		s.dbSvc.BestEffortCloseRemoteDBSessionsMultiSite(ctx, dropped)
	}
}

func checkDBConnectionAllowedRoots(runtime string, conn *dbmanager.Connection, allowedRoots []string) error {
	return appdb.CheckDBConnectionAllowedRoots(runtime, conn, allowedRoots)
}

func filterSiteInspectionByAllowedRoots(runtime string, res *dbmanager.SiteInspectionResult, allowedRoots []string) {
	appdb.FilterSiteInspectionByAllowedRoots(runtime, res, allowedRoots)
}

// CloseSiteDatabaseSessions closes all active database sessions for a site (e.g. when a site desktop window closes).
func (s *Service) CloseSiteDatabaseSessions(ctx context.Context, siteID string) {
	if s.dbSvc != nil {
		s.dbSvc.CloseSiteDatabaseSessions(ctx, siteID)
	}
}

func (s *Service) ListDatabaseConnections(ctx context.Context, siteID string) ([]dbmanager.Connection, error) {
	return s.dbSvc.ListDatabaseConnections(ctx, siteID)
}

func (s *Service) MCPListDatabaseConnections(ctx context.Context, actor Actor, siteID string) ([]dbmanager.Connection, error) {
	return s.dbSvc.MCPListDatabaseConnections(ctx, actor, siteID)
}

func (s *Service) GetDatabaseConnection(ctx context.Context, siteID, connID string) (*dbmanager.Connection, error) {
	return s.dbSvc.GetDatabaseConnection(ctx, siteID, connID)
}

func (s *Service) CreateDatabaseConnection(ctx context.Context, actor Actor, siteID string, cfg dbmanager.ConnectionConfig) (*dbmanager.Connection, error) {
	return s.dbSvc.CreateDatabaseConnection(ctx, actor, siteID, cfg)
}

func (s *Service) UpdateDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string, cfg dbmanager.ConnectionConfig) (*dbmanager.Connection, error) {
	return s.dbSvc.UpdateDatabaseConnection(ctx, actor, siteID, connID, cfg)
}

func (s *Service) DeleteDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string) error {
	return s.dbSvc.DeleteDatabaseConnection(ctx, actor, siteID, connID)
}

func (s *Service) TestDatabaseConnection(ctx context.Context, actor Actor, siteID, connID string) (*dbmanager.SessionResult, error) {
	return s.dbSvc.TestDatabaseConnection(ctx, actor, siteID, connID)
}

func (s *Service) OpenDatabaseSession(ctx context.Context, actor Actor, siteID, connID string, readOnly bool, opts ...dbmanager.OpenSessionOptions) (*dbmanager.SessionResult, error) {
	return s.dbSvc.OpenDatabaseSession(ctx, actor, siteID, connID, readOnly, opts...)
}

func (s *Service) CloseDatabaseSession(ctx context.Context, actor Actor, siteID, connID, sessionID string) error {
	return s.dbSvc.CloseDatabaseSession(ctx, actor, siteID, connID, sessionID)
}

func (s *Service) LoadDatabaseCatalog(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.CatalogRequest) (*dbmanager.CatalogResult, error) {
	return s.dbSvc.LoadDatabaseCatalog(ctx, actor, siteID, connID, req)
}

func (s *Service) MCPInspectDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.CatalogRequest, allowedRoots []string) (*dbmanager.CatalogResult, error) {
	return s.dbSvc.MCPInspectDatabase(ctx, actor, siteID, connID, req, allowedRoots)
}

func (s *Service) ListDatabaseEngines(runtime string) []dbmanager.EngineSpec {
	return s.dbSvc.ListDatabaseEngines(runtime)
}

func (s *Service) ListSiteDatabaseEngines(ctx context.Context, siteID string) ([]dbmanager.EngineSpec, error) {
	return s.dbSvc.ListSiteDatabaseEngines(ctx, siteID)
}

func (s *Service) QueryDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.QueryRequest) (*dbmanager.QueryResult, error) {
	return s.dbSvc.QueryDatabase(ctx, actor, siteID, connID, req)
}

func (s *Service) MCPQueryDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.QueryRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	return s.dbSvc.MCPQueryDatabase(ctx, actor, siteID, connID, req, allowedRoots)
}

func (s *Service) ExecuteDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.ExecuteRequest) (*dbmanager.QueryResult, error) {
	return s.dbSvc.ExecuteDatabase(ctx, actor, siteID, connID, req)
}

func (s *Service) MCPExecuteDatabase(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.ExecuteRequest, allowedRoots []string) (*dbmanager.QueryResult, error) {
	return s.dbSvc.MCPExecuteDatabase(ctx, actor, siteID, connID, req, allowedRoots)
}

func (s *Service) FetchDatabaseCursor(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.FetchRequest) (*dbmanager.QueryResult, error) {
	return s.dbSvc.FetchDatabaseCursor(ctx, actor, siteID, connID, req)
}

func (s *Service) CloseDatabaseCursor(ctx context.Context, siteID, connID, sessionID, cursorID string) error {
	return s.dbSvc.CloseDatabaseCursor(ctx, siteID, connID, sessionID, cursorID)
}

func (s *Service) CancelDatabaseQuery(ctx context.Context, actor Actor, siteID, connID, sessionID string) (bool, error) {
	return s.dbSvc.CancelDatabaseQuery(ctx, actor, siteID, connID, sessionID)
}

func (s *Service) MutateDatabaseRows(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.MutateRequest) (*dbmanager.MutateResult, error) {
	return s.dbSvc.MutateDatabaseRows(ctx, actor, siteID, connID, req)
}

func (s *Service) DatabaseTransaction(ctx context.Context, actor Actor, siteID, connID string, req dbmanager.TransactionRequest) (*dbmanager.SessionState, error) {
	return s.dbSvc.DatabaseTransaction(ctx, actor, siteID, connID, req)
}

func (s *Service) InspectDatabaseDrivers(ctx context.Context, actor Actor, siteID, engine string, libs []string) (*dbmanager.InspectionResult, error) {
	return s.dbSvc.InspectDatabaseDrivers(ctx, actor, siteID, engine, libs)
}

func (s *Service) InspectSiteDatabases(ctx context.Context, actor Actor, siteID string, req dbmanager.SiteInspectionRequest) (*dbmanager.SiteInspectionResult, error) {
	return s.dbSvc.InspectSiteDatabases(ctx, actor, siteID, req)
}

func (s *Service) MCPInspectSiteDatabases(ctx context.Context, actor Actor, siteID string, allowedRoots []string) (*dbmanager.SiteInspectionResult, error) {
	return s.dbSvc.MCPInspectSiteDatabases(ctx, actor, siteID, allowedRoots)
}

func (s *Service) ListDatabaseHistory(ctx context.Context, siteID string, filter store.DatabaseQueryHistoryFilter) ([]store.DatabaseQueryHistoryEntry, error) {
	return s.dbSvc.ListDatabaseHistory(ctx, siteID, filter)
}

func (s *Service) DeleteDatabaseHistoryEntry(ctx context.Context, siteID, entryID string) error {
	return s.dbSvc.DeleteDatabaseHistoryEntry(ctx, siteID, entryID)
}

func (s *Service) ClearDatabaseHistory(ctx context.Context, actor Actor, siteID string) (int64, error) {
	return s.dbSvc.ClearDatabaseHistory(ctx, actor, siteID)
}

func (s *Service) ListDatabaseSavedQueries(ctx context.Context, siteID string) ([]store.DatabaseSavedQuery, error) {
	return s.dbSvc.ListDatabaseSavedQueries(ctx, siteID)
}

func (s *Service) CreateDatabaseSavedQuery(ctx context.Context, actor Actor, siteID string, in SavedQueryInput) (*store.DatabaseSavedQuery, error) {
	return s.dbSvc.CreateDatabaseSavedQuery(ctx, actor, siteID, in)
}

func (s *Service) UpdateDatabaseSavedQuery(ctx context.Context, actor Actor, siteID, queryID string, in SavedQueryInput) (*store.DatabaseSavedQuery, error) {
	return s.dbSvc.UpdateDatabaseSavedQuery(ctx, actor, siteID, queryID, in)
}

func (s *Service) DeleteDatabaseSavedQuery(ctx context.Context, actor Actor, siteID, queryID string) error {
	return s.dbSvc.DeleteDatabaseSavedQuery(ctx, actor, siteID, queryID)
}

func (s *Service) StartDatabaseExport(ctx context.Context, actor Actor, siteID string, req dbmanager.StartExportRequest) (*dbmanager.ExportJob, error) {
	return s.dbSvc.StartDatabaseExport(ctx, actor, siteID, req)
}

func (s *Service) ListDatabaseExports(ctx context.Context, siteID string) ([]dbmanager.ExportJob, error) {
	return s.dbSvc.ListDatabaseExports(ctx, siteID)
}

func (s *Service) GetDatabaseExport(ctx context.Context, siteID, jobID string) (*dbmanager.ExportJob, error) {
	return s.dbSvc.GetDatabaseExport(ctx, siteID, jobID)
}

func (s *Service) CancelDatabaseExport(ctx context.Context, actor Actor, siteID, jobID string) (*dbmanager.ExportJob, error) {
	return s.dbSvc.CancelDatabaseExport(ctx, actor, siteID, jobID)
}

func (s *Service) DeleteDatabaseExport(ctx context.Context, actor Actor, siteID, jobID string) error {
	return s.dbSvc.DeleteDatabaseExport(ctx, actor, siteID, jobID)
}

func (s *Service) GetDatabaseExportArtifact(ctx context.Context, actor Actor, siteID, jobID string, recordAudit bool) (*DatabaseExportArtifact, error) {
	return s.dbSvc.GetDatabaseExportArtifact(ctx, actor, siteID, jobID, recordAudit)
}
