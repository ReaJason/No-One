package db

import (
	"context"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

func (s *Service) ListDatabaseHistory(ctx context.Context, siteID string, filter store.DatabaseQueryHistoryFilter) ([]store.DatabaseQueryHistoryEntry, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.h.DBManager().ListHistory(ctx, siteID, filter)
}

func (s *Service) DeleteDatabaseHistoryEntry(ctx context.Context, siteID, entryID string) error {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		return err
	}
	return s.h.DBManager().DeleteHistoryEntry(ctx, siteID, entryID)
}

func (s *Service) ClearDatabaseHistory(ctx context.Context, actor hostdeps.Actor, siteID string) (int64, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.history.clear", siteID, "", "deny", s.h.ErrorCodeOf(err))
		return 0, err
	}
	removed, err := s.h.DBManager().ClearHistory(ctx, siteID)
	if err != nil {
		s.h.LogActivity(ctx, actor, "database.history.clear", siteID, "", "allow", s.h.ErrorCodeOf(err))
		return 0, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.history.clear", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Cleared database query history",
		Result:  map[string]any{"removed_count": removed},
	})
	return removed, nil
}

func (s *Service) ListDatabaseSavedQueries(ctx context.Context, siteID string) ([]store.DatabaseSavedQuery, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.h.Store().ListDatabaseSavedQueries(ctx, siteID)
}

func (s *Service) CreateDatabaseSavedQuery(ctx context.Context, actor hostdeps.Actor, siteID string, in SavedQueryInput) (*store.DatabaseSavedQuery, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.saved_query.create", siteID, in.Name, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "saved query name is required")
		s.h.LogActivity(ctx, actor, "database.saved_query.create", siteID, "", "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	if len(in.SQLText) > dbmanager.MaxBatchSQLBytes {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "sql_text exceeds size limit")
		s.h.LogActivity(ctx, actor, "database.saved_query.create", siteID, name, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	q, err := s.h.Store().CreateDatabaseSavedQuery(ctx, store.DatabaseSavedQuery{
		ID:           hostdeps.NewID("dbsq"),
		SiteID:       siteID,
		ConnectionID: strings.TrimSpace(in.ConnectionID),
		Name:         name,
		SQLText:      in.SQLText,
	})
	if err != nil {
		s.h.LogActivity(ctx, actor, "database.saved_query.create", siteID, name, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.saved_query.create", siteID, q.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Saved database query",
		Params:  map[string]any{"query_id": q.ID, "name": q.Name},
	})
	return q, nil
}

func (s *Service) UpdateDatabaseSavedQuery(ctx context.Context, actor hostdeps.Actor, siteID, queryID string, in SavedQueryInput) (*store.DatabaseSavedQuery, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "saved query name is required")
		s.h.LogActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	if len(in.SQLText) > dbmanager.MaxBatchSQLBytes {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, "sql_text exceeds size limit")
		s.h.LogActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	q, err := s.h.Store().UpdateDatabaseSavedQuery(ctx, store.DatabaseSavedQuery{
		ID:           queryID,
		SiteID:       siteID,
		ConnectionID: strings.TrimSpace(in.ConnectionID),
		Name:         name,
		SQLText:      in.SQLText,
	})
	if err != nil {
		s.h.LogActivity(ctx, actor, "database.saved_query.update", siteID, queryID, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.saved_query.update", siteID, q.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Updated saved database query",
		Params:  map[string]any{"query_id": q.ID, "name": q.Name},
	})
	return q, nil
}

func (s *Service) DeleteDatabaseSavedQuery(ctx context.Context, actor hostdeps.Actor, siteID, queryID string) error {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.saved_query.delete", siteID, queryID, "deny", s.h.ErrorCodeOf(err))
		return err
	}
	if err := s.h.Store().DeleteDatabaseSavedQuery(ctx, siteID, queryID); err != nil {
		s.h.LogActivity(ctx, actor, "database.saved_query.delete", siteID, queryID, "deny", s.h.ErrorCodeOf(err))
		return err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.saved_query.delete", siteID, queryID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted saved database query",
		Params:  map[string]any{"query_id": queryID},
	})
	return nil
}
