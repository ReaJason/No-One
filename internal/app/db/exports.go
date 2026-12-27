package db

import (
	"context"
	"fmt"
	"os"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/dbmanager"
	"noone/internal/store"
)

func (s *Service) StartDatabaseExport(ctx context.Context, actor hostdeps.Actor, siteID string, req dbmanager.StartExportRequest) (*dbmanager.ExportJob, error) {
	conn, err := s.GetDatabaseConnection(ctx, siteID, req.ConnectionID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	siteCtx, err := s.buildPersistentDBSiteContext(ctx, siteID)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	job, err := s.h.DBManager().StartExport(ctx, siteCtx, conn, req)
	if err != nil {
		s.h.LogActivityWithDetails(ctx, actor, "database.export.start", siteID, req.ConnectionID, "deny", s.h.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Database export start failed",
			Params:  map[string]any{"connection_id": req.ConnectionID, "format": req.Format},
			Result:  s.dbErrorResultDetails(err),
		})
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.export.start", siteID, job.ID, "allow", "ok", &store.ActivityDetails{
		Summary: "Started database export job",
		Params:  map[string]any{"job_id": job.ID, "connection_id": conn.ID, "format": job.Format},
	})
	return job, nil
}

func (s *Service) ListDatabaseExports(ctx context.Context, siteID string) ([]dbmanager.ExportJob, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.h.DBManager().ListExports(ctx, siteID)
}

func (s *Service) GetDatabaseExport(ctx context.Context, siteID, jobID string) (*dbmanager.ExportJob, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.h.DBManager().GetExport(ctx, siteID, jobID)
}

func (s *Service) CancelDatabaseExport(ctx context.Context, actor hostdeps.Actor, siteID, jobID string) (*dbmanager.ExportJob, error) {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.export.cancel", siteID, jobID, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	job, err := s.h.DBManager().CancelExport(ctx, siteID, jobID)
	if err != nil {
		s.h.LogActivity(ctx, actor, "database.export.cancel", siteID, jobID, "deny", s.h.ErrorCodeOf(err))
		return nil, err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.export.cancel", siteID, jobID, "allow", "ok", &store.ActivityDetails{
		Summary: "Cancelled database export job",
		Params:  map[string]any{"job_id": jobID},
	})
	return job, nil
}

func (s *Service) DeleteDatabaseExport(ctx context.Context, actor hostdeps.Actor, siteID, jobID string) error {
	if _, err := s.h.Store().GetSite(ctx, siteID); err != nil {
		s.h.LogActivity(ctx, actor, "database.export.delete", siteID, jobID, "deny", s.h.ErrorCodeOf(err))
		return err
	}
	if err := s.h.DBManager().DeleteExport(ctx, siteID, jobID); err != nil {
		s.h.LogActivity(ctx, actor, "database.export.delete", siteID, jobID, "deny", s.h.ErrorCodeOf(err))
		return err
	}
	s.h.LogActivityWithDetails(ctx, actor, "database.export.delete", siteID, jobID, "allow", "ok", &store.ActivityDetails{
		Summary: "Deleted database export job",
		Params:  map[string]any{"job_id": jobID},
	})
	return nil
}

func (s *Service) GetDatabaseExportArtifact(ctx context.Context, actor hostdeps.Actor, siteID, jobID string, recordAudit bool) (*DatabaseExportArtifact, error) {
	job, err := s.GetDatabaseExport(ctx, siteID, jobID)
	if err != nil {
		if recordAudit {
			s.h.LogActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", s.h.ErrorCodeOf(err))
		}
		return nil, err
	}
	if job.Status != "succeeded" {
		err := dbmanager.NewError(dbmanager.CodeInvalidArgument, fmt.Sprintf("export job %s is not ready for download (status: %s)", job.ID, job.Status))
		if recordAudit {
			s.h.LogActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", s.h.ErrorCodeOf(err))
		}
		return nil, err
	}
	if strings.TrimSpace(job.ArtifactPath) == "" {
		err := store.ErrNotFound
		if recordAudit {
			s.h.LogActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", s.h.ErrorCodeOf(err))
		}
		return nil, err
	}
	st, err := os.Stat(job.ArtifactPath)
	if err != nil {
		if recordAudit {
			s.h.LogActivity(ctx, actor, "database.export.download", siteID, jobID, "deny", s.h.ErrorCodeOf(err))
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
		s.h.LogActivityWithDetails(ctx, actor, "database.export.download", siteID, jobID, "allow", "ok", &store.ActivityDetails{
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
